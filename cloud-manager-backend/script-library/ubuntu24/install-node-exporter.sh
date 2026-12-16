#!/bin/bash
# Node Exporter 安装 + Prometheus 注册 / 注销
# 由云管平台脚本库下发，在选中的 Ubuntu 目标机以 root 执行（经 stdin 交给 bash -s）。
#
# 设计：批量执行时把所有目标（含 Prometheus 节点 47.57.237.221）一起选中。
#   - 后端会把本次选中资产的公网/内网 IP 清单注入为 CM_BATCH_NODE_IPS_PUB / CM_BATCH_NODE_IPS_PRIV。
#   - 每台目标机执行同一份脚本：普通节点只装/启 node_exporter；脚本识别到本机 IP 等于 PROM_NODE
#     的节点才在【本机】写 targets 文件（无需目标机 SSH 到 Prometheus），并触发 reload。
#   - 未把 Prometheus 节点加入本次选择（清单里没有 PROM_NODE）则跳过注册，只装 exporter。
# 只有三个选项：ACTION=install|uninstall，NETWORK=public|private，PROM_NODE=节点IP。
set -o pipefail

ACTION="{{ACTION}}"
NETWORK="{{NETWORK}}"
PROM_NODE="{{PROM_NODE}}"

# ===== 固定配置（按需在此修改，不作为执行选项）=====
PROM_TARGETS="/usr/local/prometheus/targets/node_targets.yml"
INSTALL_MARKER="/var/lib/node_exporter/.managed_by_script"

VERSION="1.11.1"
DOWNLOAD_BASE="https://github.com/prometheus/node_exporter/releases/download"
ENABLE_TEXTFILE="yes"
# =====================================================

fail() { echo "Error: $1"; exit 1; }
log()  { echo "[node-exporter] $*"; }

[ "$(id -u)" -eq 0 ] || fail "请用 root 凭证执行本脚本"

# 选中资产的 IP 清单（后端注入；未注入时脚本里出现该字符串仅为声明标记，变量为空）
IPS_PUB="${CM_BATCH_NODE_IPS_PUB:-}"
IPS_PRIV="${CM_BATCH_NODE_IPS_PRIV:-}"
# CM_BATCH_NODE_IPS 声明标记（供后端识别是否需要注入，勿删除）
: "${CM_BATCH_NODE_IPS:=1}"

# 按 NETWORK 取本次要写入 targets 的 IP 清单
if [ "$NETWORK" = "private" ]; then
  TARGET_IPS="$IPS_PRIV"
else
  TARGET_IPS="$IPS_PUB"
fi

# 收集本机所有 IP（含 lo 之外）
local_ips() {
  ip -4 -o addr show 2>/dev/null | awk '{print $4}' | cut -d/ -f1 | tr '\n' ' '
}

# 本机公网 IP：EIP/NAT 场景下网卡上只有内网 IP，需查 metadata 或外部服务
public_ip() {
  local ip
  ip=$(curl -fsS --max-time 3 http://169.254.169.254/latest/meta-data/public-ipv4 2>/dev/null)
  [ -n "$ip" ] || ip=$(curl -fsS --max-time 5 https://api.ipify.org 2>/dev/null)
  [ -n "$ip" ] || ip=$(curl -fsS --max-time 5 http://ifconfig.me/ip 2>/dev/null)
  echo "$ip"
}

# 本机是否为 Prometheus 节点：PROM_NODE 通常是公网 IP，而网卡多为内网 IP，
# 所以同时匹配「本机网卡 IP」和「本机公网 IP」。
is_prom_node() {
  [ -n "$PROM_NODE" ] || return 1
  case " $(local_ips) " in
    *" $PROM_NODE "*) return 0 ;;
  esac
  [ "$(public_ip)" = "$PROM_NODE" ] && return 0
  return 1
}

# ---------- Prometheus 节点：本地写 targets ----------
# 只操作"本次选中 IP"对应的块：历史录入的其它机器原样保留，不删除。
# mode=install : 删除本次 IP 的旧块后重新写入（幂等去重，不会重复）
# mode=uninstall: 仅删除本次 IP 的块，不写入
write_targets() {
  local mode="$1"
  local targets="$PROM_TARGETS"
  [ -n "$TARGET_IPS" ] || { log "未注入选中资产 IP 清单，跳过 targets 操作"; return 0; }

  mkdir -p "$(dirname "$targets")" || fail "创建 targets 目录失败"
  [ -f "$targets" ] || : > "$targets"

  local tmp="${targets}.tmp.$$"

  # 用逗号分隔的本次 IP 作为 awk 的删除集合，只跳过这些 IP 的托管块，其余内容全部保留
  awk -v ips="$TARGET_IPS" '
    BEGIN {
      n = split(ips, a, ",");
      for (i = 1; i <= n; i++) { g = a[i]; gsub(/[[:space:]]/, "", g); if (g != "") drop[g] = 1 }
    }
    /^# BEGIN NODE_EXPORTER TARGET - / {
      ip = $0; sub(/^# BEGIN NODE_EXPORTER TARGET - /, "", ip);
      if (ip in drop) { skip = 1; next }
    }
    /^# END NODE_EXPORTER TARGET - / {
      ip = $0; sub(/^# END NODE_EXPORTER TARGET - /, "", ip);
      if (ip in drop) { skip = 0; next }
    }
    !skip { print }
  ' "$targets" > "$tmp" || fail "清理本次 IP 旧块失败"

  local written=0
  if [ "$mode" = "install" ]; then
    local old_ifs="$IFS"
    IFS=','
    for raw in $TARGET_IPS; do
      ip_addr=$(printf '%s' "$raw" | tr -d '[:space:]')
      [ -n "$ip_addr" ] || continue
      # Prometheus 节点本机已通过 localhost 块监控，跳过自己，避免重复写入
      [ "$ip_addr" = "$PROM_NODE" ] && continue
      cat >> "$tmp" <<EOF
# BEGIN NODE_EXPORTER TARGET - ${ip_addr}
- targets:
  - '${ip_addr}:9100'
  labels:
    instance: '${ip_addr}'
    env: 'production'
# END NODE_EXPORTER TARGET - ${ip_addr}
EOF
      written=$((written + 1))
    done
    IFS="$old_ifs"
  fi

  mv -f "$tmp" "$targets" || fail "写入 targets 文件失败"
  if [ "$mode" = "install" ]; then
    log "targets 已更新：本次写入/覆盖 ${written} 个节点（network=$NETWORK），历史其它机器未改动"
  else
    log "targets 已更新：本次注销选中节点，历史其它机器未改动"
  fi
  # Prometheus 的 file_sd 会自动发现文件变化，无需 reload
}

# ---------- 普通节点：安装 node_exporter（已装则跳过）----------
install_exporter() {
  if [ -x /usr/local/node_exporter/node_exporter ]; then
    log "node_exporter 已安装，跳过安装步骤"
  else
    local ARCH
    case "$(uname -m)" in
      x86_64)        ARCH="amd64" ;;
      aarch64|arm64) ARCH="arm64" ;;
      *) fail "未识别架构 $(uname -m)" ;;
    esac
    local PKG="node_exporter-${VERSION}.linux-${ARCH}"
    local SRC_DIR="/usr/local/src"
    local LINK="/usr/local/node_exporter"
    local SERVICE="/etc/systemd/system/node_exporter.service"
    local TEXTFILE_DIR="/var/lib/node_exporter/textfile_collector"
    local URL="${DOWNLOAD_BASE}/v${VERSION}/${PKG}.tar.gz"

    mkdir -p "$SRC_DIR" || fail "创建 ${SRC_DIR} 失败"
    if [ ! -f "${SRC_DIR}/${PKG}.tar.gz" ]; then
      log "下载 ${PKG}.tar.gz"
      curl -fsSL --retry 3 -o "${SRC_DIR}/${PKG}.tar.gz" "$URL" || fail "下载失败: ${URL}"
    fi
    [ -x "${SRC_DIR}/${PKG}/node_exporter" ] || tar -xzf "${SRC_DIR}/${PKG}.tar.gz" -C "$SRC_DIR" || fail "解压失败"
    [ -x "${SRC_DIR}/${PKG}/node_exporter" ] || fail "解压后未找到 node_exporter"

    if [ -d "$LINK" ] && [ ! -L "$LINK" ]; then rm -rf "$LINK" || fail "清理旧目录 ${LINK} 失败"; fi
    ln -sfn "${SRC_DIR}/${PKG}" "$LINK" || fail "更新软链接失败"

    local EXTRA_ARGS=""
    if [ "$ENABLE_TEXTFILE" = "yes" ]; then
      mkdir -p "$TEXTFILE_DIR" || fail "创建 textfile 目录失败"
      EXTRA_ARGS="--collector.textfile.directory=${TEXTFILE_DIR}"
    fi
    cat > "$SERVICE" <<EOF
[Unit]
Description=Prometheus Node Exporter
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=${LINK}/node_exporter ${EXTRA_ARGS}
Restart=always
RestartSec=10
PrivateTmp=true

[Install]
WantedBy=multi-user.target
EOF
    systemctl daemon-reload || fail "daemon-reload 失败"
    mkdir -p "$(dirname "$INSTALL_MARKER")" 2>/dev/null || true
    echo "installed-by-script" > "$INSTALL_MARKER" 2>/dev/null || true
  fi

  systemctl is-active --quiet node_exporter || systemctl enable --now node_exporter || fail "启动 node_exporter 失败"
  sleep 1
  systemctl is-active --quiet node_exporter || fail "node_exporter 服务未运行"
}

# ---------- 主流程 ----------
log "ACTION=$ACTION NETWORK=$NETWORK PROM_NODE=$PROM_NODE 本机IP=[$(local_ips)]"

if is_prom_node; then
  log "本机即 Prometheus 节点，执行 targets 操作（不安装 exporter）"
  if [ "$ACTION" = "install" ]; then
    write_targets install
    log "完成：本次选中节点已写入/覆盖 targets"
  elif [ "$ACTION" = "uninstall" ]; then
    write_targets uninstall
    log "完成：已从 Prometheus 注销本次选中节点（各目标机 exporter 未卸载）"
  else
    fail "ACTION 只能是 install 或 uninstall"
  fi
else
  log "本机为普通目标节点"
  if [ "$ACTION" = "install" ]; then
    install_exporter
    log "完成：node_exporter 已就绪（注册由 Prometheus 节点统一写入）"
  elif [ "$ACTION" = "uninstall" ]; then
    log "跳过：卸载仅从 Prometheus 注销，不在目标机卸载 exporter"
  else
    fail "ACTION 只能是 install 或 uninstall"
  fi
fi
