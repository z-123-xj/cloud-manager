#!/bin/bash
# Memcached 1.6.45 编译安装（Ubuntu 24.04），云管平台脚本库下发，经 stdin 交给 bash -s
# 每个端口一个 systemd unit（Type=simple 前台运行，绑内网 IP）；
# 只有 3 个参数由脚本库注入，其余固定写死。
set -o pipefail

# ===== 参数（由脚本库渲染注入）=====
MEMCACHED_INITIALIZE_NUMBER="{{memcached_initialize_number}}"
MEMCACHED_START_PORT="{{memcached_start_port}}"
MEMCACHED_MEM_SIZE="{{memcached_mem_size}}"
# ==================================

# ===== 固定配置（无需修改）=====
MEMCACHED_VERSION='1.6.45'
MEMCACHED_USER='memcached'
MEMCACHED_INSTALL_DIR='/usr/local/memcached'
MEMCACHED_THREADS=8
MEMCACHED_MAX_CONN=50000
SRC_DIR='/usr/local/src'
LOG='/var/log/cloud-manager-memcached-install.log'

check_ok() {
    if [ $? -ne 0 ]; then
        echo "Error: $1"
        [ -f "${LOG}" ] && tail -n 30 "${LOG}"
        exit 1
    fi
}

apt-get() { command apt-get -o DPkg::Lock::Timeout=300 "$@"; }

# ---------- 步骤 1：环境检查与监听地址探测 ----------
step_check_env() {
    if [ "$(id -u)" -ne 0 ]; then
        echo "请用 root 凭证执行本脚本"
        exit 1
    fi
    if [ -z "${MEMCACHED_INITIALIZE_NUMBER}" ] || [ -z "${MEMCACHED_START_PORT}" ] || \
       [ -z "${MEMCACHED_MEM_SIZE}" ]; then
        echo 'Error: 参数不完整（实例数量 / 起始端口 / 单实例内存 均不能为空）'
        exit 1
    fi
    [[ "${MEMCACHED_START_PORT}" =~ ^[0-9]+$ ]] || { echo 'Error: 起始端口必须是数字'; exit 1; }
    [[ "${MEMCACHED_INITIALIZE_NUMBER}" =~ ^[0-9]+$ ]] || { echo 'Error: 实例数量必须是数字'; exit 1; }
    [[ "${MEMCACHED_MEM_SIZE}" =~ ^[0-9]+$ ]] || { echo 'Error: 内存大小(MB)必须是数字'; exit 1; }
    if [ "${MEMCACHED_START_PORT}" -lt 1024 ] || [ "${MEMCACHED_START_PORT}" -gt 65535 ]; then
        echo 'Error: 起始端口需在 1024-65535'; exit 1
    fi
    if [ "${MEMCACHED_INITIALIZE_NUMBER}" -lt 1 ] || [ "${MEMCACHED_INITIALIZE_NUMBER}" -gt 64 ]; then
        echo 'Error: 实例数量需在 1-64'; exit 1
    fi
    MEMCACHED_END_PORT=$((MEMCACHED_START_PORT + MEMCACHED_INITIALIZE_NUMBER - 1))
    if [ "${MEMCACHED_END_PORT}" -gt 65535 ]; then
        echo "Error: 起始端口 + 实例数量超出 65535（结束端口 ${MEMCACHED_END_PORT}）"
        exit 1
    fi

    # 绑内网 IP，避免 0.0.0.0 暴露到所有网卡；取默认路由出口 IP
    MEMCACHED_LISTEN_IP=$(ip -4 route get 8.8.8.8 2>/dev/null \
        | awk '{for(i=1;i<=NF;i++) if($i=="src"){print $(i+1); exit}}')
    MEMCACHED_LISTEN_IP=${MEMCACHED_LISTEN_IP:-127.0.0.1}
    echo "memcached 监听地址：${MEMCACHED_LISTEN_IP}"
    echo "==> Memcached ${MEMCACHED_VERSION} 安装开始：${MEMCACHED_START_PORT}-${MEMCACHED_END_PORT} 共 ${MEMCACHED_INITIALIZE_NUMBER} 个实例，每实例 ${MEMCACHED_MEM_SIZE}MB"
}

# ---------- 步骤 2：编译依赖 ----------
step_install_deps() {
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -qq
    check_ok 'apt-get update'
    apt-get install -y gcc make libevent-dev pkg-config >> "${LOG}" 2>&1
    check_ok 'apt-get install build deps'
    id -u "${MEMCACHED_USER}" >/dev/null 2>&1 || useradd -r -s /usr/sbin/nologin "${MEMCACHED_USER}"
}

# ---------- 步骤 3：编译安装（已装则跳过）----------
step_compile_install() {
    if [ -x "${MEMCACHED_INSTALL_DIR}/bin/memcached" ]; then
        echo "[SKIP] ${MEMCACHED_INSTALL_DIR}/bin/memcached 已存在，跳过编译"
        return 0
    fi
    cd "${SRC_DIR}" || exit 1
    [ -f "memcached-${MEMCACHED_VERSION}.tar.gz" ] || \
        wget -q -c "http://www.memcached.org/files/memcached-${MEMCACHED_VERSION}.tar.gz"
    check_ok 'download memcached'
    [ -d "memcached-${MEMCACHED_VERSION}" ] || tar -zxf "memcached-${MEMCACHED_VERSION}.tar.gz"
    cd "memcached-${MEMCACHED_VERSION}" || exit 1
    ./configure --prefix="${MEMCACHED_INSTALL_DIR}" >> "${LOG}" 2>&1
    check_ok './configure'
    make >> "${LOG}" 2>&1
    check_ok 'make'
    make install >> "${LOG}" 2>&1
    check_ok 'make install'
    [ -x "${MEMCACHED_INSTALL_DIR}/bin/memcached" ] || {
        echo "Error: memcached 未安装到 ${MEMCACHED_INSTALL_DIR}/bin"; exit 1; }
}

# 生成单个实例的 systemd 单元
gen_memcached_unit() {
    local port=$1
    cat > "/etc/systemd/system/memcached-${port}.service" <<EOF
[Unit]
Description=Memcached (port ${port})
After=network.target

[Service]
Type=simple
User=${MEMCACHED_USER}
Group=${MEMCACHED_USER}
ExecStart=${MEMCACHED_INSTALL_DIR}/bin/memcached \\
    -l ${MEMCACHED_LISTEN_IP} \\
    -p ${port} \\
    -u ${MEMCACHED_USER} \\
    -t ${MEMCACHED_THREADS} \\
    -m ${MEMCACHED_MEM_SIZE} \\
    -c ${MEMCACHED_MAX_CONN}
ExecReload=/bin/kill -HUP \$MAINPID
Restart=on-failure
RestartSec=2s
LimitNOFILE=100000

[Install]
WantedBy=multi-user.target
EOF
}

# ---------- 步骤 4：生成并启动全部实例 ----------
step_instances() {
    mkdir -p "${MEMCACHED_INSTALL_DIR}/logs"
    chown -R "${MEMCACHED_USER}:${MEMCACHED_USER}" "${MEMCACHED_INSTALL_DIR}"

    local p
    for p in $(seq "${MEMCACHED_START_PORT}" "${MEMCACHED_END_PORT}"); do
        gen_memcached_unit "${p}"
    done

    systemctl daemon-reload
    # unit 内容变化后 daemon-reload 只影响下次启动，用 restart 保证新参数生效
    for p in $(seq "${MEMCACHED_START_PORT}" "${MEMCACHED_END_PORT}"); do
        systemctl enable --now "memcached-${p}.service"
        systemctl restart "memcached-${p}.service"
        check_ok "restart memcached-${p}"
    done
}

# ---------- 步骤 5：收尾验证 ----------
step_verify() {
    pgrep -x memcached >/dev/null 2>&1 || { echo 'Error: memcached 未运行'; exit 1; }
    local p
    for p in $(seq "${MEMCACHED_START_PORT}" "${MEMCACHED_END_PORT}"); do
        systemctl is-active --quiet "memcached-${p}" || { echo "Error: memcached-${p} 未正常运行"; exit 1; }
    done
    echo "===== memcached 状态 ====="
    ss -tlnp 2>/dev/null | grep -F 'memcached' || true
    echo "==> Memcached 安装完成 | 端口 ${MEMCACHED_START_PORT}-${MEMCACHED_END_PORT} | 实例 ${MEMCACHED_INITIALIZE_NUMBER} 个 | 每实例 ${MEMCACHED_MEM_SIZE}MB | 监听 ${MEMCACHED_LISTEN_IP}"
}

# ============================================================
# 统一调用：顺序即安装流程（stdin 下发，必须直接调用，不做 source 守卫）
# ============================================================
step_check_env
step_install_deps
step_compile_install
step_instances
step_verify
