package bastion

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"cloud-manager-backend/internal/models"
	"cloud-manager-backend/pkg/logger"
)

// writePrometheusTargetsForBatch 批量任务完成后，用资产记忆的凭证连接 PROM_NODE，
// 把本次选中资产的 IP 写入对应的 targets 文件。
func writePrometheusTargetsForBatch(hook *batchTargetsPromHook) error {
	ips := selectedIPsForTargets(hook.EcsIDs, hook.Network)
	if len(ips) == 0 {
		return fmt.Errorf("本次选中资产没有可用 IP")
	}

	var prom models.EcsInstance
	err := models.DB.Where("public_ip_address = ? OR eip_address = ? OR private_ip_address = ?",
		hook.PromNode, hook.PromNode, hook.PromNode).First(&prom).Error
	if err != nil {
		return fmt.Errorf("Prometheus 节点 %s 不在资产库中，请先添加并连接一次该资产", hook.PromNode)
	}

	promID := int(prom.ID)
	// 凭证来自资产表自身记录的“上次连接凭证”（由 ECS 列表连接会话写入）。
	// 仅当这条记忆属于当前用户（或历史 0 值/管理员）时才复用，避免多用户互相覆盖；
	// 没有可用记忆则回退到 resolveSSHSpec 的默认凭证选择逻辑。
	promCredID := int(prom.LastCredentialID)
	if promCredID > 0 && hook.Role != "admin" {
		// 记忆属于其它用户 → 不复用；凭证已被收回用户组授权 → 也不复用
		authorized := prom.LastCredentialUserID == 0 || prom.LastCredentialUserID == hook.UID
		if authorized {
			var groupIDs []uint
			models.DB.Model(&models.UserGroupMember{}).Where("user_id = ?", hook.UID).Pluck("group_id", &groupIDs)
			var cnt int64
			if len(groupIDs) > 0 {
				models.DB.Model(&models.BastionGroupCredential{}).
					Where("credential_id = ? AND group_id IN ?", promCredID, groupIDs).Count(&cnt)
			}
			authorized = cnt > 0
		}
		if !authorized {
			promCredID = 0
		}
	}
	spec, err := resolveSSHSpec(hook.UID, hook.Role, promID, "public", promCredID)
	if err != nil {
		return fmt.Errorf("解析 Prometheus 节点连接信息失败: %w", err)
	}
	client, err := spec.dial()
	if err != nil {
		return fmt.Errorf("连接 Prometheus 节点 %s 失败: %w", hook.PromNode, err)
	}
	defer client.Close()

	script := buildPrometheusTargetsScript(ips, hook.Params, hook.ScriptID)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	_, stderr, err := runRemoteCtx(ctx, client, script, "bash -s", 85*time.Second)
	if err != nil {
		return fmt.Errorf("写入 targets 失败: %v; stderr=%s", err, truncateBytes(stderr, 500))
	}
	logger.Info("bastion", "Prometheus targets 已写入", "prom_node", hook.PromNode, "ips", len(ips))
	return nil
}

// selectedIPsForTargets 按批量任务的网络类型取本次资产的 IP
func selectedIPsForTargets(ids []int, network string) []string {
	if len(ids) == 0 {
		return nil
	}
	var assets []models.EcsInstance
	if err := models.DB.Select("id", "public_ip_address", "eip_address", "private_ip_address").
		Where("id IN ?", ids).Find(&assets).Error; err != nil {
		return nil
	}
	out := make([]string, 0, len(assets))
	seen := map[string]bool{}
	for _, a := range assets {
		ip := strings.TrimSpace(a.PublicIpAddress)
		if network == "eip" && strings.TrimSpace(a.EipAddress) != "" {
			ip = strings.TrimSpace(a.EipAddress)
		} else if network == "private" && strings.TrimSpace(a.PrivateIpAddress) != "" {
			ip = strings.TrimSpace(a.PrivateIpAddress)
		}
		if ip == "" {
			ip = strings.TrimSpace(a.EipAddress)
		}
		if ip == "" {
			ip = strings.TrimSpace(a.PrivateIpAddress)
		}
		if net.ParseIP(ip) == nil || seen[ip] {
			continue
		}
		seen[ip] = true
		out = append(out, ip)
	}
	return out
}

func intParam(params map[string]string, key string, def int) int {
	if params == nil || params[key] == "" {
		return def
	}
	v, err := strconv.Atoi(params[key])
	if err != nil || v <= 0 {
		return def
	}
	return v
}

func enabledParam(params map[string]string, key string) bool {
	return params != nil && params[key] != "" && params[key] != "no" && params[key] != "false"
}

// targetsKindFromScriptID 按脚本 ID 精确判定这次只写哪个 targets 文件（三个脚本互不干扰）。
// 返回 "" 表示 node_exporter；未识别时回退到 params 开关（兼容历史脚本）。
func targetsKindFromScriptID(scriptID string) string {
	id := strings.ToLower(scriptID)
	switch {
	case strings.Contains(id, "mysql-exporter"):
		return "mysql"
	case strings.Contains(id, "redis-exporter"):
		return "redis"
	case strings.Contains(id, "memcached-exporter"):
		return "memcached"
	case strings.Contains(id, "node-exporter"):
		return "node"
	}
	return ""
}

// buildPrometheusTargetsScript 生成在 Prometheus 节点上执行的 bash 脚本，复刻原 exporter 安装脚本的 targets 格式。
func buildPrometheusTargetsScript(ips []string, params map[string]string, scriptID string) string {
	// 优先按脚本 ID 决定写哪个 targets（每个脚本只写自己那份，互不干扰）
	kind := targetsKindFromScriptID(scriptID)
	if kind == "" {
		// 未识别脚本 ID（如历史自定义脚本）时回退到 params 开关判断
		if params != nil && (params["MYSQL_ENABLED"] != "" || params["REDIS_ENABLED"] != "" || params["MEMCACHED_ENABLED"] != "") {
			switch {
			case enabledParam(params, "MYSQL_ENABLED"):
				kind = "mysql"
			case enabledParam(params, "REDIS_ENABLED"):
				kind = "redis"
			case enabledParam(params, "MEMCACHED_ENABLED"):
				kind = "memcached"
			}
		}
	}
	redisStart := intParam(params, "REDIS_START_PORT", 4601)
	redisCount := intParam(params, "REDIS_COUNT", 8)
	memStart := intParam(params, "MEMCACHED_START_PORT", 11211)
	memCount := intParam(params, "MEMCACHED_COUNT", 6)
	if redisCount > 64 {
		redisCount = 64
	}
	if memCount > 64 {
		memCount = 64
	}

	action := "install"
	if params != nil && strings.EqualFold(strings.TrimSpace(params["ACTION"]), "uninstall") {
		action = "uninstall"
	}
	var sb strings.Builder
	sb.WriteString("set -e\n")
	sb.WriteString("IPS='" + strings.Join(ips, " ") + "'\n")
	sb.WriteString("ACTION='" + action + "'\n")
	sb.WriteString("RELEASE_MAP=/usr/local/prometheus/targets/hostnames.txt\n")
	sb.WriteString(`
release_label() {
  local ip="$1" name=""
  if [ -f "$RELEASE_MAP" ]; then
    name=$(awk -v ip="$ip" '
      {
        line = $0; gsub(/\r/, "", line)
        if (line ~ /^#/ || line == "") next
        if (substr(line, 1, length(ip)) == ip) {
          rest = substr(line, length(ip) + 1); sub(/^[ \t=:]+/, "", rest)
          if (rest != "") { print rest; exit }
        }
      }
    ' "$RELEASE_MAP")
  fi
  name=$(printf '%s' "$name" | sed 's/^[[:space:]]*//; s/[[:space:]]*$//' | tr -d "'")
  if [ -n "$name" ]; then printf '%s' "$name"; else printf '%s' "$ip"; fi
}

# 块是否存在：必须以 BEGIN/END 标记对同时匹配才算存在（避免半截块误判）
block_exists() {
  local targets="$1" marker="$2" ip="$3"
  [ -f "$targets" ] || return 1
  awk -v m="$marker" -v ip="$ip" '
    BEGIN { pbeg="# BEGIN " m " TARGET - " ip; pend="# END " m " TARGET - " ip; b=0; e=0 }
    $0 == pbeg { b=1 }
    $0 == pend { e=1 }
    END { exit (b && e) ? 0 : 1 }
  ' "$targets"
}

# 按 BEGIN/END 标记切块重建：install 时本次 IP 的完整块原样保留（手动改的 release 不动）、半截块丢弃；uninstall 时本次 IP 的块整块删除
rebuild_targets() {
  local targets="$1" marker="$2"
  mkdir -p "$(dirname "$targets")"
  [ -f "$targets" ] || : > "$targets"
  local tmp="${targets}.tmp.$$"
  awk -v ips="$IPS" -v marker="$marker" -v action="$ACTION" '
    BEGIN {
      n = split(ips, a, /[[:space:]]+/)
      for (i = 1; i <= n; i++) { if (a[i] != "") drop[a[i]] = 1 }
      pbeg = "# BEGIN " marker " TARGET - "
      pend = "# END " marker " TARGET - "
      inblk = 0; complete = 0; blockip = ""; buf = ""
    }
    function flush() {
      if (!inblk) return
      # 非本次IP：原样保留；本次IP且install且块完整：保留（不动手动值）；其余（半截块/uninstall）丢弃
      if (!(blockip in drop) || (action != "uninstall" && complete)) printf "%s", buf
      inblk = 0; complete = 0; blockip = ""; buf = ""
    }
    {
      if (index($0, pbeg) == 1) {
        flush()
        inblk = 1; complete = 0
        blockip = substr($0, length(pbeg) + 1)
        buf = $0 "\n"
        next
      }
      if (inblk) {
        buf = buf $0 "\n"
        if (index($0, pend) == 1) { complete = 1; flush() }
        next
      }
      print
    }
    END { flush() }
  ' "$targets" > "$tmp"
  echo "$tmp"
}

write_targets() {
  local targets="$1" marker="$2" appender="$3"
  local tmp
  tmp=$(rebuild_targets "$targets" "$marker")
  if [ "$ACTION" != "uninstall" ]; then
    "$appender" "$tmp"
  fi
  mv -f "$tmp" "$targets"
}

append_node() {
  local tmp="$1" ip rel
  for ip in $IPS; do
    block_exists "$tmp" NODE_EXPORTER "$ip" && continue
    rel=$(release_label "$ip")
    cat >> "$tmp" <<EOF
# BEGIN NODE_EXPORTER TARGET - ${ip}
- targets:
  - '${ip}:9100'
  labels:
    instance: '${ip}'
    env: 'production'
    release: '${rel}'
# END NODE_EXPORTER TARGET - ${ip}
EOF
  done
}

append_mysql() {
  local tmp="$1" ip rel
  for ip in $IPS; do
    block_exists "$tmp" MYSQL_EXPORTER "$ip" && continue
    rel=$(release_label "$ip")
    cat >> "$tmp" <<EOF
# BEGIN MYSQL_EXPORTER TARGET - ${ip}
- targets:
  - '${ip}:9104'
  labels:
    instance: '${ip}'
    env: 'production'
    release: '${rel}'
# END MYSQL_EXPORTER TARGET - ${ip}
EOF
  done
}

append_redis() {
  local tmp="$1" ip rel p exp idx
  for ip in $IPS; do
    block_exists "$tmp" REDIS_EXPORTER "$ip" && continue
    rel=$(release_label "$ip")
    idx=0
    cat >> "$tmp" <<EOF
# BEGIN REDIS_EXPORTER TARGET - ${ip}
EOF
    for p in $(seq `)

	sb.WriteString(fmt.Sprintf("%d %d", redisStart, redisStart+redisCount-1))
	sb.WriteString(`); do
      exp=$((9121 + idx))
      cat >> "$tmp" <<EOF
- targets:
  - '${ip}:${exp}'
  labels:
    instance: '${ip}:${p}'
    env: 'production'
    release: '${rel}'
EOF
      idx=$((idx + 1))
    done
    cat >> "$tmp" <<EOF
# END REDIS_EXPORTER TARGET - ${ip}
EOF
  done
}

append_memcached() {
  local tmp="$1" ip rel p exp idx
  for ip in $IPS; do
    block_exists "$tmp" MEMCACHED_EXPORTER "$ip" && continue
    rel=$(release_label "$ip")
    idx=0
    cat >> "$tmp" <<EOF
# BEGIN MEMCACHED_EXPORTER TARGET - ${ip}
EOF
    for p in $(seq `)

	sb.WriteString(fmt.Sprintf("%d %d", memStart, memStart+memCount-1))
	sb.WriteString(`); do
      exp=$((9150 + idx))
      cat >> "$tmp" <<EOF
- targets:
  - '${ip}:${exp}'
  labels:
    instance: '${ip}:${p}'
    env: 'production'
    release: '${rel}'
EOF
      idx=$((idx + 1))
    done
    cat >> "$tmp" <<EOF
# END MEMCACHED_EXPORTER TARGET - ${ip}
EOF
  done
}

mkdir -p /usr/local/prometheus/targets
`)
	switch kind {
	case "mysql":
		sb.WriteString("write_targets /usr/local/prometheus/targets/mysql_targets.yml MYSQL_EXPORTER append_mysql\n")
	case "redis":
		sb.WriteString("write_targets /usr/local/prometheus/targets/redis_targets.yml REDIS_EXPORTER append_redis\n")
	case "memcached":
		sb.WriteString("write_targets /usr/local/prometheus/targets/memcached_targets.yml MEMCACHED_EXPORTER append_memcached\n")
	default:
		sb.WriteString("write_targets /usr/local/prometheus/targets/node_targets.yml NODE_EXPORTER append_node\n")
	}
	sb.WriteString("if [ \"$ACTION\" = \"uninstall\" ]; then echo 'prometheus targets removed'; else echo 'prometheus targets written'; fi\n")
	return sb.String()
}
