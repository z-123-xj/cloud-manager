#!/bin/bash
# Memcached Exporter 安装 + Prometheus 注册 / 注销（独立脚本，只处理 Memcached）
#   - 普通节点：按起始端口连续安装 memcached_exporter（监听 9150+）
#   - Prometheus 节点不需要选中：批量完成后由后端连接 PROM_NODE 自动写 memcached_targets.yml
#   - 只写 memcached_targets.yml，不影响 node/mysql/redis targets
#   - release 标签：后端写 targets 时从 hostnames.txt 读取 IP->主机名映射，找不到则用 IP
# ACTION=install|uninstall，uninstall 只从 Prometheus 注销，不在目标机卸载 exporter。
set -o pipefail

ACTION="{{ACTION}}"
NETWORK="{{NETWORK}}"
PROM_NODE="{{PROM_NODE}}"
MEMCACHED_START_PORT="{{MEMCACHED_START_PORT}}"
MEMCACHED_COUNT="{{MEMCACHED_COUNT}}"

# ===== 固定配置（按需在此修改，不作为执行选项）=====
SRC_DIR="/usr/local/src"
MEMCACHED_EXPORTER_VERSION="0.15.0"
MEMCACHED_EXPORTER_PORT_BASE=9150
# =====================================================

fail() { echo "Error: $1"; exit 1; }
log()  { echo "[memcached-exporter] $*"; }

[ "$(id -u)" -eq 0 ] || fail "请用 root 凭证执行本脚本"

ARCH="$(uname -m)"
case "$ARCH" in
  x86_64)        ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) fail "未识别架构 $(uname -m)" ;;
esac

check_number() {
  case "$1" in
    ''|*[!0-9]*) fail "$2 必须是整数" ;;
  esac
}

validate_params() {
  [ "$ACTION" = "install" ] || [ "$ACTION" = "uninstall" ] || fail "ACTION 只能是 install 或 uninstall"
  [ "$NETWORK" = "public" ] || [ "$NETWORK" = "private" ] || fail "NETWORK 只能是 public 或 private"
  check_number "$MEMCACHED_START_PORT" "MEMCACHED_START_PORT"
  check_number "$MEMCACHED_COUNT" "MEMCACHED_COUNT"
  [ "$MEMCACHED_COUNT" -ge 1 ] || fail "MEMCACHED_COUNT 至少为 1"
  [ $((MEMCACHED_START_PORT + MEMCACHED_COUNT - 1)) -le 65535 ] || fail "Memcached 端口范围超出 65535"
}

fetch_exporter() {
  local name="$1" version="$2" tarname="$3" url="$4"
  local link="/usr/local/${name}"
  local dest="${SRC_DIR}/${name}-${version}-${ARCH}"

  if [ -x "${link}/${name}" ]; then
    log "${name} 已安装，跳过下载"
    return 0
  fi

  mkdir -p "$SRC_DIR" || fail "创建 ${SRC_DIR} 失败"
  local tar="${SRC_DIR}/${tarname}"
  if [ ! -f "$tar" ]; then
    log "下载 ${tarname}"
    curl -fsSL --retry 3 -o "$tar" "$url" || fail "下载失败: ${url}"
  fi

  local tmp="${SRC_DIR}/.${name}-extract.$$"
  rm -rf "$tmp" || fail "清理临时目录失败"
  mkdir -p "$tmp" || fail "创建临时目录失败"
  tar -xzf "$tar" -C "$tmp" || fail "解压失败: ${tar}"
  local bin
  bin=$(find "$tmp" -type f -name "$name" | head -n 1)
  [ -n "$bin" ] || fail "解压后未找到 ${name} 可执行文件"
  mkdir -p "$dest" || fail "创建 ${dest} 失败"
  cp -f "$bin" "${dest}/${name}" || fail "复制 ${name} 失败"
  chmod 755 "${dest}/${name}" || fail "设置 ${name} 权限失败"
  rm -rf "$tmp" || true

  if [ -d "$link" ] && [ ! -L "$link" ]; then rm -rf "$link" || fail "清理旧目录 ${link} 失败"; fi
  ln -sfn "$dest" "$link" || fail "更新软链接 ${link} 失败"
}

install_memcached_exporters() {
  fetch_exporter "memcached_exporter" "$MEMCACHED_EXPORTER_VERSION" \
    "memcached_exporter-${MEMCACHED_EXPORTER_VERSION}.linux-${ARCH}.tar.gz" \
    "https://github.com/prometheus/memcached_exporter/releases/download/v${MEMCACHED_EXPORTER_VERSION}/memcached_exporter-${MEMCACHED_EXPORTER_VERSION}.linux-${ARCH}.tar.gz"

  local start="$MEMCACHED_START_PORT"
  local end=$((MEMCACHED_START_PORT + MEMCACHED_COUNT - 1))
  local f port idx=0 p exp

  for f in /etc/systemd/system/memcached-exporter-*.service; do
    [ -e "$f" ] || continue
    port="${f##*memcached-exporter-}"
    port="${port%.service}"
    case "$port" in ''|*[!0-9]*) continue ;; esac
    if [ "$port" -lt "$start" ] || [ "$port" -gt "$end" ]; then
      systemctl disable --now "memcached-exporter-${port}.service" >/dev/null 2>&1 || true
      rm -f "$f"
    fi
  done

  for p in $(seq "$start" "$end"); do
    exp=$((MEMCACHED_EXPORTER_PORT_BASE + idx))
    cat > "/etc/systemd/system/memcached-exporter-${p}.service" <<EOF
[Unit]
Description=Prometheus Memcached Exporter (${p})
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/memcached_exporter/memcached_exporter --memcached.address=127.0.0.1:${p} --web.listen-address=:${exp}
Restart=always
RestartSec=10

[Install]
WantedBy=multi-user.target
EOF
    idx=$((idx + 1))
  done

  systemctl daemon-reload || fail "daemon-reload 失败"
  idx=0
  for p in $(seq "$start" "$end"); do
    systemctl enable --now "memcached-exporter-${p}.service" >/dev/null || fail "启动 memcached-exporter-${p} 失败"
    idx=$((idx + 1))
  done
  log "memcached_exporter 已就绪：${MEMCACHED_COUNT} 个实例，端口 ${MEMCACHED_EXPORTER_PORT_BASE}..$((MEMCACHED_EXPORTER_PORT_BASE + MEMCACHED_COUNT - 1))"
}

# ---------- 主流程 ----------
validate_params
log "ACTION=$ACTION NETWORK=$NETWORK PROM_NODE=$PROM_NODE"
if [ "$ACTION" = "install" ]; then
  install_memcached_exporters
  log "完成：memcached_exporter 已就绪（memcached_targets.yml 由后台任务写入 ${PROM_NODE}）"
else
  log "跳过：卸载只从 Prometheus 注销（memcached_targets.yml 由后台任务处理），不在目标机卸载 exporter"
fi
