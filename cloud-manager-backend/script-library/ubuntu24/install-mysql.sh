#!/bin/bash
# MySQL 8.4.4 安装（Ubuntu 24.04 x86_64，官方 glibc2.28 通用二进制）
# 云管平台脚本库下发，经 stdin 交给 bash -s，脚本不落盘；my.cnf 已内联，不依赖本地文件。
# 只有 4 个参数由脚本库注入，其余版本/安装目录/授权网段等固定写死。
set -o pipefail

# ===== 参数（由脚本库渲染注入）=====
MYSQL_ROOT_PWD="{{mysql_root_pwd}}"
MYSQL_BUSINESS_USER="{{mysql_business_user}}"
MYSQL_BUSINESS_PWD="{{mysql_business_pwd}}"
MYSQL_DATA_DIR="{{mysql_data_dir}}"
# ==================================

# ===== 固定配置（无需修改）=====
MYSQL_PKG='mysql-8.4.4-linux-glibc2.28-x86_64'
MYSQL_TAR="${MYSQL_PKG}.tar.xz"
MYSQL_HOME='/usr/local/mysql-8.4.4'
MYSQL_LINK='/usr/local/mysql'
SRC_DIR='/usr/local/src'
MY_CNF='/etc/my.cnf'
LOG='/var/log/cloud-manager-mysql-install.log'
IPS=$(hostname -I | awk '{print $1}' | awk -F. '{print $1"."$2".%.%"}')

check_ok() {
    if [ $? -ne 0 ]; then
        echo "Error: $1"
        [ -f "${LOG}" ] && tail -n 30 "${LOG}"
        exit 1
    fi
}

# 云镜像 unattended-upgrades 会抢 dpkg 前端锁，让 apt 自己等（不要删锁文件）
apt-get() { command apt-get -o DPkg::Lock::Timeout=300 "$@"; }

# ---------- 步骤 1：环境检查（含数据目录保护）----------
step_check_env() {
    if [ "$(id -u)" -ne 0 ]; then
        echo "请用 root 凭证执行本脚本"
        exit 1
    fi
    if [ -z "${MYSQL_ROOT_PWD}" ] || [ -z "${MYSQL_BUSINESS_USER}" ] || \
       [ -z "${MYSQL_BUSINESS_PWD}" ] || [ -z "${MYSQL_DATA_DIR}" ]; then
        echo 'Error: 参数不完整（root 密码 / 业务账号 / 业务密码 / 数据目录 均不能为空）'
        exit 1
    fi
    case "${MYSQL_DATA_DIR}" in
        /*) ;;
        *) echo "Error: 数据目录必须是绝对路径：${MYSQL_DATA_DIR}"; exit 1 ;;
    esac

    # 数据目录非空即视为已有数据：绝不自动清理/备份/覆盖，退出让用户确认
    if [ -d "${MYSQL_DATA_DIR}" ] && [ -n "$(ls -A "${MYSQL_DATA_DIR}" 2>/dev/null)" ]; then
        echo "Error: 数据目录 ${MYSQL_DATA_DIR} 非空（已有数据），已终止安装以避免覆盖。"
        echo "       目录内容（最多 10 项）："
        ls -A "${MYSQL_DATA_DIR}" 2>/dev/null | head -10 | sed 's/^/         /'
        echo "       请确认数据可丢弃后自行清空/备份该目录，或更换「数据目录」参数再执行。"
        exit 1
    fi
    if [ -e "${MYSQL_LINK}" ] && [ ! -L "${MYSQL_LINK}" ]; then
        echo "Error: ${MYSQL_LINK} 已存在且不是软链，请先备份/移除该目录"
        exit 1
    fi
    echo "==> MySQL 8.4.4 安装开始，数据目录 ${MYSQL_DATA_DIR}（已确认为空或不存在）"
}

# ---------- 步骤 2：运行依赖 ----------
step_install_deps() {
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -qq
    check_ok 'apt-get update'
    apt-get install -y libaio1t64 libnuma1 >> "${LOG}" 2>&1
    check_ok 'apt-get install libaio1t64 libnuma1'
    # 24.04 的 libaio1t64 只提供 libaio.so.1t64，补 soname
    [ -e /usr/lib/x86_64-linux-gnu/libaio.so.1 ] || \
        ln -s /usr/lib/x86_64-linux-gnu/libaio.so.1t64 /usr/lib/x86_64-linux-gnu/libaio.so.1
    # 旧 soname 兜底：glibc2.28 包本身用不到，部分裁剪镜像缺 ncurses 时保证客户端能启动
    local lib new old
    for lib in tinfo ncurses; do
        new="/usr/lib/x86_64-linux-gnu/lib${lib}.so.6"
        old="/usr/lib/x86_64-linux-gnu/lib${lib}.so.5"
        if [ ! -e "${old}" ] && [ -e "${new}" ]; then
            ln -s "${new}" "${old}"
        fi
    done
    ldconfig
    id -u mysql >/dev/null 2>&1 || useradd -r -s /usr/sbin/nologin mysql
}

# ---------- 步骤 3：下载与解压 ----------
step_download_extract() {
    cd "${SRC_DIR}" || exit 1
    [ -f "${MYSQL_TAR}" ] || wget -q -c "https://dev.mysql.com/get/Downloads/MySQL-8.4/${MYSQL_TAR}"
    check_ok 'download mysql'
    [ -d "${MYSQL_PKG}" ] || tar xf "${MYSQL_TAR}"
    check_ok 'extract mysql'

    # 幂等：已存在同名安装目录先带时间戳备份，避免 mv 把源码包嵌套进去
    if [ -e "${MYSQL_HOME}" ] && [ ! -L "${MYSQL_HOME}" ]; then
        mv "${MYSQL_HOME}" "${MYSQL_HOME}_bak_$(date +%s)"
    fi
    [ -d "${SRC_DIR}/${MYSQL_PKG}" ] && mv "${SRC_DIR}/${MYSQL_PKG}" "${MYSQL_HOME}"
    rm -rf "${MYSQL_LINK}"
    ln -s "${MYSQL_HOME}" "${MYSQL_LINK}"
    echo "export PATH=${MYSQL_LINK}/bin:\$PATH" > /etc/profile.d/mysql8.4.sh
    source /etc/profile.d/mysql8.4.sh
}

# ---------- 步骤 4：数据目录与 my.cnf（内联，不依赖本地文件）----------
step_prepare_data_and_config() {
    mkdir -p "${MYSQL_DATA_DIR}"
    check_ok "mkdir -p ${MYSQL_DATA_DIR}"
    chown -R mysql:mysql "${MYSQL_DATA_DIR}"

    cat > "${MY_CNF}" <<EOF
[mysqld]
port = 3306
socket = /tmp/mysql.sock
datadir = ${MYSQL_DATA_DIR}
server-id=1

slow_query_log = OFF
# slow_query_log_file = ${MYSQL_DATA_DIR}/slow.log
# long_query_time = 1

max_connections=1000
skip-name-resolve
character-set-server = utf8mb4
collation-server = utf8mb4_unicode_ci
init_connect ='SET NAMES utf8mb4'
max_connect_errors=800
default-storage-engine=INNODB
max_allowed_packet = 200M
mysql_native_password = ON
lower_case_table_names = 1
interactive_timeout = 1800
wait_timeout = 1800
lock_wait_timeout = 3600
tmp_table_size = 64M
max_heap_table_size = 64M
sql_mode=STRICT_TRANS_TABLES,NO_ZERO_IN_DATE,NO_ZERO_DATE,ERROR_FOR_DIVISION_BY_ZERO,NO_ENGINE_SUBSTITUTION

binlog_expire_logs_seconds = 172800
max-binlog-size = 500M
log-bin=${MYSQL_DATA_DIR}/binlog

binlog-ignore-db=mysql
binlog-ignore-db=information_schema
binlog-ignore-db=performance_schema

gtid_mode = ON
enforce_gtid_consistency = ON
log_replica_updates = ON

innodb_buffer_pool_size = 2G
innodb_redo_log_capacity = 1G

[mysql]
default-character-set = utf8mb4

[client]
port = 3306
socket = /tmp/mysql.sock
default-character-set = utf8mb4
EOF
    check_ok '写 /etc/my.cnf'
}

# ---------- 步骤 5：依赖自检 ----------
step_check_libs() {
    local missing
    missing=$( { ldd "${MYSQL_LINK}/bin/mysqld"; ldd "${MYSQL_LINK}/bin/mysql"; ldd "${MYSQL_LINK}/bin/mysqladmin"; } 2>/dev/null | grep 'not found' | sort -u || true)
    if [ -n "${missing}" ]; then
        echo "Error: MySQL 动态库依赖缺失（${MYSQL_PKG}）："
        echo "${missing}"
        exit 1
    fi
    "${MYSQL_LINK}/bin/mysql" --version >/dev/null 2>&1 || {
        echo "Error: mysql 客户端无法启动，请检查 ncurses 库"
        exit 1
    }
}

# ---------- 步骤 6：初始化并启动 ----------
step_init_and_start() {
    "${MYSQL_LINK}/bin/mysqld" --initialize-insecure --user=mysql \
        --basedir="${MYSQL_LINK}" --datadir="${MYSQL_DATA_DIR}"
    check_ok 'mysqld --initialize-insecure'

    cat > /etc/systemd/system/mysqld.service <<EOF
[Unit]
Description=MySQL 8.4

[Service]
Type=simple
User=mysql
Group=mysql
ExecStart=${MYSQL_LINK}/bin/mysqld --defaults-file=${MY_CNF}
LimitNOFILE = 5000

[Install]
WantedBy=multi-user.target
EOF
    sed -i 's/\r$//' /etc/systemd/system/mysqld.service
    systemctl daemon-reload
    systemctl enable --now mysqld.service
    check_ok 'systemctl enable --now mysqld'
    systemctl is-active --quiet mysqld || { echo 'Error: mysqld 服务未正常运行'; exit 1; }
    sleep 3
}

# ---------- 步骤 7：账号与授权 ----------
step_accounts() {
    mysqladmin -uroot password "${MYSQL_ROOT_PWD}"
    check_ok '设置 root 密码'
    mysql -uroot -p"${MYSQL_ROOT_PWD}" -e \
        "CREATE USER '${MYSQL_BUSINESS_USER}'@'${IPS}' IDENTIFIED WITH mysql_native_password BY '${MYSQL_BUSINESS_PWD}';"
    check_ok '创建业务账号'
    mysql -uroot -p"${MYSQL_ROOT_PWD}" -e \
        "GRANT ALL ON *.* TO '${MYSQL_BUSINESS_USER}'@'${IPS}';"
    check_ok '业务账号授权'
    # 复制账号（密码沿用 root 密码，固定逻辑）
    mysql -uroot -p"${MYSQL_ROOT_PWD}" -e \
        "CREATE USER 'master'@'${IPS}' IDENTIFIED WITH caching_sha2_password BY '${MYSQL_ROOT_PWD}';"
    mysql -uroot -p"${MYSQL_ROOT_PWD}" -e \
        "GRANT REPLICATION SLAVE ON *.* TO 'master'@'${IPS}';"
    mysql -uroot -p"${MYSQL_ROOT_PWD}" -e "FLUSH PRIVILEGES;"
    mysql -uroot -p"${MYSQL_ROOT_PWD}" -e "SELECT user,host,plugin FROM mysql.user;"
}

# ---------- 步骤 8：收尾 ----------
step_verify() {
    echo "==> MySQL 8.4.4 安装完成 | datadir=${MYSQL_DATA_DIR} | business_user=${MYSQL_BUSINESS_USER}"
    "${MYSQL_LINK}/bin/mysql" --version
}

# ============================================================
# 统一调用：顺序即安装流程（stdin 下发，必须直接调用，不做 source 守卫）
# ============================================================
step_check_env
step_install_deps
step_download_extract
step_prepare_data_and_config
step_check_libs
step_init_and_start
step_accounts
step_verify
