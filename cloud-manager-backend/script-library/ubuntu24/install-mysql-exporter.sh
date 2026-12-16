#!/bin/bash
# MySQL Exporter 安装 + Prometheus 注册 / 注销（独立脚本，只处理 MySQL）
#   - 普通节点：安装 mysqld_exporter（监听 9104）
#   - Prometheus 节点不需要选中：批量完成后由后端连接 PROM_NODE 自动写 mysql_targets.yml
#   - 只写 mysql_targets.yml，不影响 node/redis/memcached targets
#   - release 标签：后端写 targets 时从 hostnames.txt 读取 IP->主机名映射，找不到则用 IP
# ACTION=install|uninstall，uninstall 只从 Prometheus 注销，不在目标机卸载 exporter。
set -o pipefail

ACTION="{{ACTION}}"
NETWORK="{{NETWORK}}"
PROM_NODE="{{PROM_NODE}}"
MYSQL_USER="{{MYSQL_USER}}"
MYSQL_PASSWORD="{{MYSQL_PASSWORD}}"

# ===== 固定配置（按需在此修改，不作为执行选项）=====
SRC_DIR="/usr/local/src"
MYSQL_EXPORTER_VERSION="0.17.2"
MYSQL_PORT=3306
MYSQL_EXPORTER_PORT=9104
# =====================================================

fail() { echo "Error: $1"; exit 1; }
log()  { echo "[mysql-exporter] $*"; }

[ "$(id -u)" -eq 0 ] || fail "请用 root 凭证执行本脚本"

ARCH="$(uname -m)"
case "$ARCH" in
  x86_64)        ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) fail "未识别架构 $(uname -m)" ;;
esac

validate_params() {
  [ "$ACTION" = "install" ] || [ "$ACTION" = "uninstall" ] || fail "ACTION 只能是 install 或 uninstall"
  [ "$NETWORK" = "public" ] || [ "$NETWORK" = "private" ] || fail "NETWORK 只能是 public 或 private"
  [ -n "$MYSQL_USER" ] || fail "MYSQL_USER 不能为空"
  [ -n "$MYSQL_PASSWORD" ] || fail "MYSQL_PASSWORD 不能为空"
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

install_mysql_exporter() {
  fetch_exporter "mysqld_exporter" "$MYSQL_EXPORTER_VERSION" \
    "mysqld_exporter-${MYSQL_EXPORTER_VERSION}.linux-${ARCH}.tar.gz" \
    "https://github.com/prometheus/mysqld_exporter/releases/download/v${MYSQL_EXPORTER_VERSION}/mysqld_exporter-${MYSQL_EXPORTER_VERSION}.linux-${ARCH}.tar.gz"

  local cnf="/etc/mysqld_exporter.my.cnf"
  cat > "$cnf" <<EOF
[client]
user=${MYSQL_USER}
password=${MYSQL_PASSWORD}
host=127.0.0.1
port=${MYSQL_PORT}
EOF
  chmod 600 "$cnf" || fail "设置 ${cnf} 权限失败"

  cat > /etc/systemd/system/mysqld_exporter.service <<EOF
[Unit]
Description=Prometheus MySQL Exporter
After=network-online.target mysqld.service
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/mysqld_exporter/mysqld_exporter --config.my-cnf=${cnf} --web.listen-address=:${MYSQL_EXPORTER_PORT}
Restart=always
RestartSec=10

[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload || fail "daemon-reload 失败"
  systemctl enable --now mysqld_exporter.service >/dev/null || fail "启动 mysqld_exporter 失败"
  log "mysqld_exporter 已就绪（端口 ${MYSQL_EXPORTER_PORT}）"
}

# ---------- 主流程 ----------
validate_params
log "ACTION=$ACTION NETWORK=$NETWORK PROM_NODE=$PROM_NODE"
if [ "$ACTION" = "install" ]; then
  install_mysql_exporter
  log "完成：mysqld_exporter 已就绪（mysql_targets.yml 由后台任务写入 ${PROM_NODE}）"
else
  log "跳过：卸载只从 Prometheus 注销（mysql_targets.yml 由后台任务处理），不在目标机卸载 exporter"
fi
