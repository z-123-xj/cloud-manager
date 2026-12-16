#!/bin/bash
# Redis 8 编译安装（Ubuntu 24.04），云管平台脚本库下发，经 stdin 交给 bash -s
# 每个端口一个 systemd unit；只有 3 个参数由脚本库注入，其余固定写死。
set -o pipefail

# ===== 参数（由脚本库渲染注入）=====
REDIS_START_PORT="{{redis_start_port}}"
REDIS_INITIALIZE_NUMBER="{{redis_initialize_number}}"
MEM_SIZE="{{mem_size}}"
# ==================================

# ===== 固定配置（无需修改）=====
REDIS_VERSION='8.0.2'
REDIS_USER='redis'
REDIS_INSTALL='/usr/local/redis'
DB_ADDR='0.0.0.0'
REDIS_PS=''                 # 不启用 requirepass
SRC_DIR='/usr/local/src'
LOG='/var/log/cloud-manager-redis-install.log'

check_ok() {
    if [ $? -ne 0 ]; then
        echo "Error: $1"
        [ -f "${LOG}" ] && tail -n 30 "${LOG}"
        exit 1
    fi
}

apt-get() { command apt-get -o DPkg::Lock::Timeout=300 "$@"; }

# ---------- 步骤 1：环境检查 ----------
step_check_env() {
    if [ "$(id -u)" -ne 0 ]; then
        echo "请用 root 凭证执行本脚本"
        exit 1
    fi
    if [ -z "${REDIS_START_PORT}" ] || [ -z "${REDIS_INITIALIZE_NUMBER}" ] || \
       [ -z "${MEM_SIZE}" ]; then
        echo 'Error: 参数不完整（起始端口 / 实例数量 / 最大内存 均不能为空）'
        exit 1
    fi
    [[ "${REDIS_START_PORT}" =~ ^[0-9]+$ ]] || { echo 'Error: 起始端口必须是数字'; exit 1; }
    [[ "${REDIS_INITIALIZE_NUMBER}" =~ ^[0-9]+$ ]] || { echo 'Error: 实例数量必须是数字'; exit 1; }
    if [ "${REDIS_START_PORT}" -lt 1024 ] || [ "${REDIS_START_PORT}" -gt 65535 ]; then
        echo 'Error: 起始端口需在 1024-65535'; exit 1
    fi
    if [ "${REDIS_INITIALIZE_NUMBER}" -lt 1 ] || [ "${REDIS_INITIALIZE_NUMBER}" -gt 64 ]; then
        echo 'Error: 实例数量需在 1-64'; exit 1
    fi
    REDIS_INSTALL_DIR="${REDIS_INSTALL}_${REDIS_START_PORT}"
    REDIS_END_PORT=$((REDIS_START_PORT + REDIS_INITIALIZE_NUMBER - 1))
    if [ "${REDIS_END_PORT}" -gt 65535 ]; then
        echo "Error: 起始端口 + 实例数量超出 65535（结束端口 ${REDIS_END_PORT}）"
        exit 1
    fi
    echo "==> Redis ${REDIS_VERSION} 安装开始：${REDIS_START_PORT}-${REDIS_END_PORT} 共 ${REDIS_INITIALIZE_NUMBER} 个实例，maxmemory=${MEM_SIZE}"
}

# ---------- 步骤 2：编译依赖 ----------
step_install_deps() {
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -qq
    check_ok 'apt-get update'
    apt-get install -y gcc make pkg-config >> "${LOG}" 2>&1
    check_ok 'apt-get install build deps'
    id -u "${REDIS_USER}" >/dev/null 2>&1 || useradd -r -s /usr/sbin/nologin "${REDIS_USER}"
}

# ---------- 步骤 3：编译安装 ----------
step_compile_install() {
    cd "${SRC_DIR}" || exit 1
    [ -f "redis-${REDIS_VERSION}.tar.gz" ] || wget -q -c "http://download.redis.io/releases/redis-${REDIS_VERSION}.tar.gz"
    check_ok 'download redis'
    [ -d "redis-${REDIS_VERSION}" ] || tar zxf "redis-${REDIS_VERSION}.tar.gz"
    cd "redis-${REDIS_VERSION}" || exit 1
    make BUILD_TLS=no >> "${LOG}" 2>&1
    check_ok 'make'
    [ -d "${REDIS_INSTALL_DIR}" ] && mv "${REDIS_INSTALL_DIR}" "${REDIS_INSTALL_DIR}_$(date +%s)"
    make install PREFIX="${REDIS_INSTALL_DIR}" >> "${LOG}" 2>&1
    check_ok 'make install'
    mkdir -p "${REDIS_INSTALL_DIR}/etc" "${REDIS_INSTALL_DIR}/var"
    chown -R "${REDIS_USER}:${REDIS_USER}" "${REDIS_INSTALL_DIR}/var"
    chmod 755 "${REDIS_INSTALL_DIR}/var"
}

# 生成单个实例的配置与 systemd 单元
# 参数：$1=实例目录  $2=端口
gen_redis_instance() {
    local inst_dir=$1
    local port=$2
    local conf="${inst_dir}/etc/redis_${port}.conf"
    local unit="/etc/systemd/system/redis-${port}.service"

    cat > "${conf}" <<EOF
bind ${DB_ADDR}
protected-mode no
port ${port}
tcp-backlog 511
timeout 0
tcp-keepalive 300
daemonize no
supervised no
pidfile ${inst_dir}/var/redis_${port}.pid
logfile ${inst_dir}/var/redis_${port}.log
databases 16
dir ${inst_dir}/var
maxmemory ${MEM_SIZE}
maxmemory-policy allkeys-lru
appendonly no
EOF
    if [ -n "${REDIS_PS}" ]; then
        echo "requirepass ${REDIS_PS}" >> "${conf}"
    fi

    cat > "${unit}" <<EOF
[Unit]
Description=Redis (port ${port})
After=network.target

[Service]
Type=simple
User=${REDIS_USER}
Group=${REDIS_USER}
ExecStart=${inst_dir}/bin/redis-server ${conf}
ExecStop=${inst_dir}/bin/redis-cli -p ${port} shutdown nosave
Restart=on-failure
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF
}

# ---------- 步骤 4：生成并启动全部实例 ----------
step_instances() {
    gen_redis_instance "${REDIS_INSTALL_DIR}" "${REDIS_START_PORT}"
    local p
    if [ "${REDIS_INITIALIZE_NUMBER}" -gt 1 ]; then
        for p in $(seq $((REDIS_START_PORT + 1)) "${REDIS_END_PORT}"); do
            cp -a "${REDIS_INSTALL_DIR}" "${REDIS_INSTALL}_${p}"
            gen_redis_instance "${REDIS_INSTALL}_${p}" "${p}"
        done
    fi

    systemctl daemon-reload
    for p in $(seq "${REDIS_START_PORT}" "${REDIS_END_PORT}"); do
        systemctl enable --now "redis-${p}.service"
        check_ok "start redis-${p}"
    done

    grep -qF "${REDIS_INSTALL_DIR}/bin" /etc/profile.d/path.sh 2>/dev/null || \
        echo "export PATH=\$PATH:${REDIS_INSTALL_DIR}/bin" >> /etc/profile.d/path.sh
}

# ---------- 步骤 5：收尾验证 ----------
step_verify() {
    local p
    for p in $(seq "${REDIS_START_PORT}" "${REDIS_END_PORT}"); do
        systemctl is-active --quiet "redis-${p}" || { echo "Error: redis-${p} 未正常运行"; exit 1; }
    done
    echo "===== redis 状态 ====="
    ss -tlnp 2>/dev/null | grep -F 'redis-server' || true
    echo "==> Redis 安装完成 | 端口 ${REDIS_START_PORT}-${REDIS_END_PORT} | 实例 ${REDIS_INITIALIZE_NUMBER} 个 | maxmemory ${MEM_SIZE}"
}

# ============================================================
# 统一调用：顺序即安装流程（stdin 下发，必须直接调用，不做 source 守卫）
# ============================================================
step_check_env
step_install_deps
step_compile_install
step_instances
step_verify
