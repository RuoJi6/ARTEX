#!/usr/bin/env bash
# ARTEX Docker 部署、平滑升级与安全回滚公共库。
# 由 install.sh 与 update.sh 加载，兼容 macOS Bash 3.2 与 Linux Bash 4/5。

DEPLOY_STATE_DIR="${ARTEX_DEPLOY_STATE_DIR:-.artex-deploy}"
DEPLOY_SNAP_DIR="${DEPLOY_STATE_DIR}/snapshots"
DEPLOY_MAX_SNAPSHOTS="${ARTEX_DEPLOY_MAX_SNAPSHOTS:-10}"
COMPOSE_FILE="${ARTEX_COMPOSE_FILE:-docker-compose.yml}"
HEALTH_CHECK_URL="${ARTEX_HEALTH_URL:-http://127.0.0.1:8787/api/health}"
HEALTH_CHECK_TIMEOUT="${ARTEX_HEALTH_TIMEOUT:-60}"

# ── 按系统时区自动选择脚本语言（zh / en；支持 ARTEX_LANG 显式覆盖）─────
detect_system_timezone(){
  local tz=""
  if [ -n "${TZ:-}" ]; then
    tz="${TZ#:}"
  elif [ -r /etc/timezone ]; then
    tz="$(tr -d ' \t\r\n' < /etc/timezone 2>/dev/null || true)"
  fi
  if [ -z "$tz" ] && [ -L /etc/localtime ]; then
    tz="$(readlink /etc/localtime 2>/dev/null || true)"
  fi
  if [ -z "$tz" ] && command -v timedatectl >/dev/null 2>&1; then
    tz="$(timedatectl show -p Timezone --value 2>/dev/null || true)"
  fi
  case "$tz" in
    *zoneinfo/*) tz="${tz#*zoneinfo/}" ;;
  esac
  printf '%s\n' "$tz"
}

detect_script_lang(){
  local override
  override="$(printf '%s' "${ARTEX_LANG:-}" | tr '[:upper:]' '[:lower:]')"
  case "$override" in
    zh|zh_*|zh-*) printf 'zh\n'; return 0 ;;
    en|en_*|en-*) printf 'en\n'; return 0 ;;
  esac

  local tz tz_lc
  tz="$(detect_system_timezone)"
  tz_lc="$(printf '%s' "$tz" | tr '[:upper:]' '[:lower:]')"
  case "$tz_lc" in
    asia/shanghai|asia/chongqing|asia/chungking|asia/harbin|asia/kashgar|asia/urumqi|\
    asia/hong_kong|asia/macau|asia/macao|asia/taipei|\
    prc|roc|hongkong|etc/gmt-8|cst-8|cst-8:*|hkt|hkt-8*)
      printf 'zh\n'
      return 0
      ;;
    "")
      local abbr offset
      abbr="$(date +%Z 2>/dev/null || true)"
      offset="$(date +%z 2>/dev/null || true)"
      if { [ "$abbr" = "CST" ] && [ "$offset" = "+0800" ]; } || [ "$abbr" = "HKT" ]; then
        printf 'zh\n'
        return 0
      fi
      ;;
  esac
  printf 'en\n'
}

ARTEX_SCRIPT_LANG="$(detect_script_lang)"

msg(){
  if [ "$ARTEX_SCRIPT_LANG" = "zh" ]; then
    printf '%s' "$1"
  else
    printf '%s' "$2"
  fi
}

info(){ printf '\033[36m[*]\033[0m %s\n' "$*"; }
ok(){   printf '\033[32m[+]\033[0m %s\n' "$*"; }
warn(){ printf '\033[33m[!]\033[0m %s\n' "$*" >&2; }
die(){  printf '\033[31m[x]\033[0m %s\n' "$*" >&2; exit 1; }
info_l(){ info "$(msg "$1" "$2")"; }
ok_l(){   ok   "$(msg "$1" "$2")"; }
warn_l(){ warn "$(msg "$1" "$2")"; }
die_l(){  die  "$(msg "$1" "$2")"; }
ask(){
  local p="$1" d="${2:-}" a=""
  if [ "${ARTEX_NONINTERACTIVE:-0}" = "1" ]; then
    echo "$d"
    return 0
  fi
  read -rp "$p${d:+ [$d]}: " a
  echo "${a:-$d}"
}
ask_l(){
  ask "$(msg "$1" "$2")" "${3:-}"
}
is_yes(){
  case "${1:-}" in
    y|Y|yes|YES) return 0 ;;
    *) return 1 ;;
  esac
}
rand(){
  local n="${1:-24}"
  LC_ALL=C tr -dc 'A-Za-z0-9' </dev/urandom | head -c "$n"
}

# ── .env 安全读写（不依赖 sed 分隔符，支持路径/URL/特殊字符）────────────
env_get(){
  local key="$1" file="${2:-.env}"
  [ -f "$file" ] || return 0
  awk -v k="$key" '
    index($0, k "=") == 1 {
      val = substr($0, length(k) + 2)
      sub(/\r$/, "", val)
      found = val
    }
    END {
      if (length(found) >= 2) {
        c1 = substr(found, 1, 1)
        c2 = substr(found, length(found), 1)
        if ((c1 == "\"" && c2 == "\"") || (c1 == "\x27" && c2 == "\x27")) {
          found = substr(found, 2, length(found) - 2)
        }
      }
      print found
    }
  ' "$file"
}

env_set(){
  local key="$1" val="$2" file="${3:-.env}" tmp
  umask 077
  [ -f "$file" ] || : > "$file"
  tmp="${file}.tmp.$$"
  awk -v k="$key" -v v="$val" '
    BEGIN { done = 0 }
    index($0, k "=") == 1 {
      if (!done) {
        print k "=" v
        done = 1
      }
      next
    }
    { print }
    END {
      if (!done) {
        print k "=" v
      }
    }
  ' "$file" > "$tmp"
  mv "$tmp" "$file"
}

env_ensure(){
  local key="$1" def="$2" file="${3:-.env}" cur
  cur="$(env_get "$key" "$file")"
  if [ -z "$cur" ]; then
    env_set "$key" "$def" "$file"
  fi
}

# ── 版本标签与容器查询 ───────────────────────────────────────────────────
normalize_tag(){
  local tag="${1:-}"
  if [ -z "$tag" ] || [ "$tag" = "standalone" ]; then
    echo "latest"
    return 0
  fi
  case "$tag" in
    *-standalone)
      echo "${tag%-standalone}"
      ;;
    *)
      echo "$tag"
      ;;
  esac
}

# 从 compose 文件中查找服务容器 ID。
find_service_cid(){
  local svc="$1" file="${2:-$COMPOSE_FILE}" cid=""
  if [ -n "$file" ] && [ -f "$file" ]; then
    cid="$(docker compose -f "$file" ps -a -q "$svc" 2>/dev/null | head -n 1 || true)"
    [ -n "$cid" ] && { echo "$cid"; return 0; }
  fi
  return 0
}

# 快照专用：优先按 compose label 查容器，避免新 compose 的 ${VAR:?} 变量在旧 .env 下插值失败导致 compose ps 报错返回空。
find_snapshot_cid(){
  local svc="$1" file="${2:-$COMPOSE_FILE}" cid="" dir
  if command -v docker >/dev/null 2>&1; then
    for dir in "$PWD" "$(pwd -P 2>/dev/null || pwd)"; do
      cid="$(docker ps -a -q --filter "label=com.docker.compose.service=${svc}" --filter "label=com.docker.compose.project.working_dir=${dir}" 2>/dev/null | head -n 1 || true)"
      [ -n "$cid" ] && break
    done
  fi
  [ -n "$cid" ] || cid="$(find_service_cid "$svc" "$file")"
  [ -n "$cid" ] && printf '%s\n' "$cid"
  return 0
}

# ── .env 初始化与迁移补齐 ────────────────────────────────────────────────
init_base_env(){
  local file="${1:-.env}"
  umask 077
  if [ ! -f "$file" ]; then
    if [ -f .env.example ]; then
      cp .env.example "$file"
    else
      : > "$file"
    fi
  fi
  local cur_pw
  cur_pw="$(env_get POSTGRES_PASSWORD "$file")"
  if [ -z "$cur_pw" ] || [ "$cur_pw" = "change-me-please" ]; then
    local pw
    pw="$(ask_l 'Postgres 密码（回车随机生成）' 'Postgres password (Enter to auto-generate)' "$(rand 24)")"
    env_set POSTGRES_PASSWORD "$pw" "$file"
  fi
  mkdir -p ./data ./skills
}

is_rollback_image_ref(){
  case "${1:-}" in
    artex-rollback/*) return 0 ;;
    *) return 1 ;;
  esac
}

is_snapshot_tag(){
  case "${1:-}" in
    [0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]-[0-9][0-9][0-9][0-9][0-9][0-9]-*) return 0 ;;
    *) return 1 ;;
  esac
}

# 从回滚固定镜像（artex-rollback/*）恢复为上游镜像仓库/标签，确保回滚后再次执行
# ./update.sh --upgrade 时不会尝试向 Docker Hub 拉取本地 artex-rollback/* 标签。
unpin_rollback_env(){
  local file="${1:-.env}" cur up
  cur="$(env_get ARTEX_IMAGE "$file")"
  if is_rollback_image_ref "$cur"; then
    up="$(env_get ARTEX_UPSTREAM_IMAGE "$file")"
    env_set ARTEX_IMAGE "${up:-ruoji6/artex}" "$file"
  fi
  cur="$(env_get ARTEX_GATEWAY_IMAGE "$file")"
  if is_rollback_image_ref "$cur"; then
    up="$(env_get ARTEX_UPSTREAM_GATEWAY_IMAGE "$file")"
    env_set ARTEX_GATEWAY_IMAGE "${up:-ruoji6/artex-gateway}" "$file"
  fi
  cur="$(env_get ARTEX_SANDBOX_IMAGE "$file")"
  if is_rollback_image_ref "$cur"; then
    up="$(env_get ARTEX_UPSTREAM_SANDBOX_IMAGE "$file")"
    env_set ARTEX_SANDBOX_IMAGE "${up:-ruoji6/artex-sandbox:latest}" "$file"
  fi
  cur="$(env_get ARTEX_TAG "$file")"
  if is_snapshot_tag "$cur"; then
    up="$(env_get ARTEX_UPSTREAM_TAG "$file")"
    env_set ARTEX_TAG "${up:-latest}" "$file"
  fi
}

# ── 沙箱网段自动选择 ─────────────────────────────────────────────────────
# 默认 172.30.0.0/16；若与本机网卡、路由或已有 Docker 网络重叠，自动改用第一个空闲的备选网段。
# 备选网段避开 Docker 默认地址池（172.17-172.31 / 192.168.0.0/16）与 100.64.0.0/10（CGNAT/Tailscale）。
ARTEX_DEFAULT_SANDBOX_SUBNET="172.30.0.0/16"
ARTEX_SANDBOX_SUBNET_CANDIDATES="${ARTEX_SANDBOX_SUBNET_CANDIDATES:-172.30.0.0/16 10.230.0.0/16 10.231.0.0/16 10.232.0.0/16 10.233.0.0/16 10.234.0.0/16 10.235.0.0/16 10.236.0.0/16 10.237.0.0/16 10.238.0.0/16 10.239.0.0/16}"

ipv4_to_int(){
  local o o1 o2 o3 o4 extra
  IFS=. read -r o1 o2 o3 o4 extra <<EOF
$1
EOF
  [ -z "$extra" ] || return 1
  for o in "$o1" "$o2" "$o3" "$o4"; do
    case "$o" in ''|*[!0-9]*) return 1 ;; esac
    [ "$o" -le 255 ] || return 1
  done
  echo $(( (o1 << 24) + (o2 << 16) + (o3 << 8) + o4 ))
}

int_to_ipv4(){
  local n="$1"
  echo "$(( (n >> 24) & 255 )).$(( (n >> 16) & 255 )).$(( (n >> 8) & 255 )).$(( n & 255 ))"
}

# 输出 "起始整数 结束整数"；无前缀长度视为 /32。非 IPv4 返回非零。
cidr_range(){
  local cidr="$1" ip bits start size
  ip="${cidr%/*}"
  bits="${cidr#*/}"
  [ "$bits" != "$cidr" ] || bits=32
  case "$bits" in ''|*[!0-9]*) return 1 ;; esac
  [ "$bits" -le 32 ] || return 1
  start="$(ipv4_to_int "$ip")" || return 1
  size=$(( 1 << (32 - bits) ))
  start=$(( start / size * size ))
  echo "$start $(( start + size - 1 ))"
}

cidr_overlaps(){
  local ra rb a0 a1 b0 b1
  ra="$(cidr_range "$1")" || return 1
  rb="$(cidr_range "$2")" || return 1
  a0="${ra% *}"; a1="${ra#* }"; b0="${rb% *}"; b1="${rb#* }"
  [ "$a0" -le "$b1" ] && [ "$b0" -le "$a1" ]
}

cidr_first_host(){
  local r
  r="$(cidr_range "$1")" || return 1
  int_to_ipv4 $(( ${r% *} + 1 ))
}

# 列出本机已占用的 IPv4 网段：网卡地址、路由表、已有 Docker 网络（排除沙箱网络自身）。
list_host_used_cidrs(){
  local exclude_net="${1:-}" id name subs s
  if command -v ip >/dev/null 2>&1; then
    ip -4 -o addr show 2>/dev/null | awk '{print $4}'
    ip -4 route show table all 2>/dev/null | awk '
      $1 ~ /^(local|broadcast|unreachable|blackhole|prohibit|throw|multicast|anycast|nat)$/ { print $2; next }
      $1 != "default" { print $1 }'
  fi
  if command -v docker >/dev/null 2>&1; then
    for id in $(docker network ls -q 2>/dev/null || true); do
      name="$(docker network inspect -f '{{.Name}}' "$id" 2>/dev/null || true)"
      [ -n "$name" ] && [ "$name" = "$exclude_net" ] && continue
      subs="$(docker network inspect -f '{{range .IPAM.Config}}{{.Subnet}} {{end}}' "$id" 2>/dev/null || true)"
      for s in $subs; do printf '%s\n' "$s"; done
    done
  fi
}

ensure_sandbox_subnet(){
  local file="${1:-.env}" net cur_sub cur_gw existing e sub gw used cand u conflict picked=""
  net="$(env_get ARTEX_SANDBOX_NETWORK "$file")"; [ -n "$net" ] || net="artex-sandbox"

  # 1. 用户已手动指定：尊重用户配置，只补齐缺失的网关地址。
  cur_sub="$(env_get ARTEX_SANDBOX_SUBNET "$file")"
  if [ -n "$cur_sub" ]; then
    cur_gw="$(env_get ARTEX_SANDBOX_GATEWAY "$file")"
    if [ -z "$cur_gw" ] && gw="$(cidr_first_host "$cur_sub")"; then
      env_set ARTEX_SANDBOX_GATEWAY "$gw" "$file"
    fi
    return 0
  fi
  command -v docker >/dev/null 2>&1 || return 0

  # 2. 沙箱网络已存在：沿用现有网段，避免升级时改网段导致网络需要重建。
  existing="$(docker network inspect -f '{{range .IPAM.Config}}{{.Subnet}}|{{.Gateway}} {{end}}' "$net" 2>/dev/null || true)"
  for e in $existing; do
    sub="${e%%|*}"; gw="${e#*|}"
    case "$sub" in *:*|"") continue ;; esac
    cidr_range "$sub" >/dev/null 2>&1 || continue
    [ -n "$gw" ] || gw="$(cidr_first_host "$sub")"
    if [ "$sub" != "$ARTEX_DEFAULT_SANDBOX_SUBNET" ] || [ "$gw" != "$(cidr_first_host "$ARTEX_DEFAULT_SANDBOX_SUBNET")" ]; then
      env_set ARTEX_SANDBOX_SUBNET "$sub" "$file"
      env_set ARTEX_SANDBOX_GATEWAY "$gw" "$file"
      ok_l "沿用已有沙箱网络 ${net} 的网段 ${sub}（网关 ${gw}）" "Reusing existing sandbox network ${net} subnet ${sub} (gateway ${gw})"
    fi
    return 0
  done

  # 3. 全新创建：从备选网段中挑第一个与本机网络不冲突的。
  used="$(list_host_used_cidrs "$net")"
  for cand in $ARTEX_SANDBOX_SUBNET_CANDIDATES; do
    conflict=0
    for u in $used; do
      if cidr_overlaps "$cand" "$u"; then conflict=1; break; fi
    done
    if [ "$conflict" -eq 0 ]; then picked="$cand"; break; fi
  done
  if [ -z "$picked" ]; then
    warn_l "所有备选沙箱网段都与本机网络冲突，将使用默认 ${ARTEX_DEFAULT_SANDBOX_SUBNET}；如启动失败，请在 .env 设置 ARTEX_SANDBOX_SUBNET / ARTEX_SANDBOX_GATEWAY" \
           "All candidate sandbox subnets overlap host networks; falling back to ${ARTEX_DEFAULT_SANDBOX_SUBNET}. If startup fails, set ARTEX_SANDBOX_SUBNET / ARTEX_SANDBOX_GATEWAY in .env"
    return 0
  fi
  if [ "$picked" != "$ARTEX_DEFAULT_SANDBOX_SUBNET" ]; then
    gw="$(cidr_first_host "$picked")"
    env_set ARTEX_SANDBOX_SUBNET "$picked" "$file"
    env_set ARTEX_SANDBOX_GATEWAY "$gw" "$file"
    warn_l "默认沙箱网段 ${ARTEX_DEFAULT_SANDBOX_SUBNET} 与本机已有网络冲突，已自动改用 ${picked}（网关 ${gw}）" \
           "Default sandbox subnet ${ARTEX_DEFAULT_SANDBOX_SUBNET} overlaps an existing host network; switched to ${picked} (gateway ${gw})"
  fi
}

# 判断版本标签是否早于 v0.3.36（内置认证 docker-proxy 引入于 v0.3.36）。
tag_predates_builtin_docker_proxy(){
  local raw="${1#v}" major minor patch
  case "$raw" in
    ""|latest|main|dev|edge) return 1 ;;
  esac
  printf '%s' "$raw" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' || return 1
  IFS=. read -r major minor patch <<EOF
$raw
EOF
  [ "$major" -lt 0 ] && return 0
  [ "$major" -gt 0 ] && return 1
  [ "$minor" -lt 3 ] && return 0
  [ "$minor" -gt 3 ] && return 1
  [ "$patch" -lt 36 ]
}

prepare_env_for_docker(){
  local tag="${1:-}" file="${2:-.env}"
  init_base_env "$file"
  unpin_rollback_env "$file"
  env_ensure ARTEX_IMAGE "ruoji6/artex" "$file"
  env_ensure ARTEX_GATEWAY_IMAGE "ruoji6/artex-gateway" "$file"
  env_ensure ARTEX_SANDBOX_IMAGE "ruoji6/artex-sandbox:latest" "$file"
  env_set ARTEX_SANDBOX_MODE "docker" "$file"
  env_ensure ARTEX_SANDBOX_TRANSPARENT "true" "$file"
  env_ensure ARTEX_SANDBOX_ALLOW_NET_RAW "true" "$file"
  ensure_sandbox_subnet "$file"

  # Docker 按网络名字母顺序选择默认网络与端口发布目标；沙箱网络名必须排在 artex-internal 之后。
  local sbx_net_name
  sbx_net_name="$(env_get ARTEX_SANDBOX_NETWORK "$file")"
  if [ -n "$sbx_net_name" ] && [ "$(printf '%s\nartex-internal\n' "$sbx_net_name" | LC_ALL=C sort | head -n 1)" = "$sbx_net_name" ]; then
    warn_l "ARTEX_SANDBOX_NETWORK=${sbx_net_name} 按字母顺序排在 artex-internal 之前，会导致 8787 端口被转发到沙箱网络、外部无法访问；请改用排在其后的名称（如默认的 artex-sandbox）" \
           "ARTEX_SANDBOX_NETWORK=${sbx_net_name} sorts before artex-internal, which makes Docker publish :8787 via the sandbox network (unreachable from outside); use a name that sorts after it (e.g. the default artex-sandbox)"
  fi

  local cur_data abs_data
  cur_data="$(env_get ARTEX_HOST_DATA_DIR "$file")"
  abs_data="$(pwd)/data"
  if [ -z "$cur_data" ] || [ "$cur_data" = "/path/to/ARTEX/data" ]; then
    env_set ARTEX_HOST_DATA_DIR "$abs_data" "$file"
    ok_l "已设置 ARTEX_HOST_DATA_DIR=${abs_data}" "Set ARTEX_HOST_DATA_DIR=${abs_data}"
  fi

  local cur_tok
  cur_tok="$(env_get ARTEX_GATEWAY_TOKEN "$file")"
  if [ -z "$cur_tok" ]; then
    env_set ARTEX_GATEWAY_TOKEN "$(rand 32)" "$file"
    ok_l "已自动生成 ARTEX_GATEWAY_TOKEN" "Auto-generated ARTEX_GATEWAY_TOKEN"
  fi

  local cur_docker_tok
  cur_docker_tok="$(env_get ARTEX_DOCKER_PROXY_TOKEN "$file")"
  if [ -z "$cur_docker_tok" ]; then
    env_set ARTEX_DOCKER_PROXY_TOKEN "$(rand 32)" "$file"
    ok_l "已自动生成 ARTEX_DOCKER_PROXY_TOKEN" "Auto-generated ARTEX_DOCKER_PROXY_TOKEN"
  fi

  # 控制面使用的非超级用户 Postgres 账号口令（由 compose 的 postgres-roles 创建/同步）。
  local cur_pg_app_pw
  cur_pg_app_pw="$(env_get ARTEX_PG_APP_PASSWORD "$file")"
  if [ -z "$cur_pg_app_pw" ]; then
    env_set ARTEX_PG_APP_PASSWORD "$(rand 32)" "$file"
    ok_l "已自动生成 ARTEX_PG_APP_PASSWORD" "Auto-generated ARTEX_PG_APP_PASSWORD"
  fi

  local compose_uses_builtin_proxy=0
  if [ -f "$COMPOSE_FILE" ] && grep -Eq 'docker-proxy' "$COMPOSE_FILE" 2>/dev/null; then
    compose_uses_builtin_proxy=1
  fi
  if [ -n "$tag" ]; then
    local norm
    norm="$(normalize_tag "$tag")"
    if [ "$compose_uses_builtin_proxy" -eq 1 ] && tag_predates_builtin_docker_proxy "$norm"; then
      warn_l "所选标签 ${norm} 早于 v0.3.36，镜像不含内置 docker-proxy 子命令，可能导致沙箱代理容器无法启动。" \
             "Requested tag ${norm} predates v0.3.36 (lacks built-in docker-proxy subcommand); docker-socket-proxy may fail to start."
    fi
    env_set ARTEX_TAG "$norm" "$file"
    ok_l "已将 ARTEX_TAG 设为 ${norm}" "Set ARTEX_TAG=${norm}"
  else
    local cur_tag
    cur_tag="$(env_get ARTEX_TAG "$file")"
    case "$cur_tag" in
      ""|standalone|*-standalone)
        env_set ARTEX_TAG "$(normalize_tag "$cur_tag")" "$file"
        ;;
      *)
        if [ "$compose_uses_builtin_proxy" -eq 1 ] && tag_predates_builtin_docker_proxy "$cur_tag"; then
          env_set ARTEX_TAG "latest" "$file"
          warn_l "检测到 .env 仍固定旧版本标签 ${cur_tag}（不含内置认证 docker-proxy），已自动切换 ARTEX_TAG=latest 以完成沙箱代理升级。" \
                 "Detected stale pinned ARTEX_TAG=${cur_tag} in .env (lacks built-in hardened docker-proxy); automatically switched ARTEX_TAG=latest."
        fi
        ;;
    esac
  fi
}

# 从旧版 root 容器升级到非 root（uid 1000）沙箱时，为既有工作区补足写权限。
# 严格跳过符号链接，防止符号链接越界修改宿主机文件。
prepare_migrated_workspaces(){
  local data_dir="${1:-./data}" d use_sudo=0
  if [ "$(id -u)" -ne 0 ] && command -v sudo >/dev/null 2>&1 && sudo -n true 2>/dev/null; then
    use_sudo=1
  fi
  for d in "${data_dir}/tasks" "${data_dir}/sessions" "${data_dir}/ephemeral"; do
    [ -d "$d" ] || continue
    info_l "校准迁移目录写权限（跳过符号链接）：${d}" "Fixing migrated workspace permissions (skipping symlinks): ${d}"
    if [ "$use_sudo" -eq 1 ]; then
      sudo find "$d" ! -type l -type d -exec chmod 0777 {} + 2>/dev/null || true
      sudo find "$d" ! -type l -type f -exec chmod a+rw {} + 2>/dev/null || true
      sudo find "$d" ! -type l -exec chown -h 1000:1000 {} + 2>/dev/null || true
    else
      find "$d" ! -type l -type d -exec chmod 0777 {} + 2>/dev/null || true
      find "$d" ! -type l -type f -exec chmod a+rw {} + 2>/dev/null || true
      if [ "$(id -u)" -eq 0 ]; then
        find "$d" ! -type l -exec chown -h 1000:1000 {} + 2>/dev/null || true
      fi
    fi
  done
}

# Docker 部署环境预检（Linux /dev/net/tun 等）
preflight_docker(){
  local os_name
  os_name="$(uname -s)"
  if [ "$os_name" != "Linux" ]; then
    warn_l "检测到当前宿主机为 ${os_name}（非 Linux）。透明网关（artex-gateway）需要 Linux 宿主机网络栈与 /dev/net/tun。" \
           "Detected host OS ${os_name} (non-Linux). The transparent gateway (artex-gateway) requires Linux host networking and /dev/net/tun."
    if [ "${ARTEX_NONINTERACTIVE:-0}" != "1" ]; then
      is_yes "$(ask_l '仍继续部署? (y/n)' 'Continue deployment anyway? (y/n)' n)" || die_l "已取消部署" "Deployment cancelled"
    fi
    return 0
  fi
  if [ ! -e /dev/net/tun ]; then
    warn_l "宿主机未发现 /dev/net/tun：artex-gateway 启动时可能无法开启 TUN 模式（请确认内核加载 tun 模块）。" \
           "/dev/net/tun not found on host: artex-gateway may not enable TUN mode (ensure the tun kernel module is loaded)."
  fi
}

# 校验 docker-compose.yml 是否为新版沙箱隔离拓扑（防止误用旧版 2 服务编排导致静默回退本地模式）
validate_sandbox_compose(){
  local file="${1:-$COMPOSE_FILE}" tag_hint="${2:-main}"
  [ -n "$tag_hint" ] && [ "$tag_hint" != "latest" ] || tag_hint="main"
  if [ ! -f "$file" ]; then
    die_l "未找到编排文件：${file}。请先同步最新 docker-compose.yml 后重试。" \
          "Compose file not found: ${file}. Sync the latest docker-compose.yml first."
  fi
  if ! grep -Eq '^[[:space:]]*docker-socket-proxy:[[:space:]]*$' "$file" \
    || ! grep -Eq '^[[:space:]]*artex-gateway:[[:space:]]*$' "$file" \
    || ! grep -Eq 'ARTEX_SANDBOX_MODE' "$file"; then
    warn_l "检测到当前 ${file} 为旧版单容器编排（缺少 docker-socket-proxy / artex-gateway / ARTEX_SANDBOX_MODE），继续执行会导致升级后仍停留在本地模式。" \
           "Detected legacy single-container ${file} (missing docker-socket-proxy / artex-gateway / ARTEX_SANDBOX_MODE); continuing would leave ARTEX in local mode."
    warn_l "请先更新 ${file} 再重试（git 部署请先执行 git pull --ff-only；非 git 部署可执行）：" \
           "Update ${file} first and retry (run 'git pull --ff-only' for git clones, or for non-git deployments run):"
    printf '  cp %s %s.bak && curl -fsSL https://raw.githubusercontent.com/RuoJi6/ARTEX/%s/docker-compose.yml -o %s\n' \
      "$file" "$file" "$tag_hint" "$file" >&2
    die_l "已中止升级，避免误用旧版编排文件。" "Aborted to prevent running with an outdated compose file."
  fi
  if grep -Eq 'tecnativa/docker-socket-proxy' "$file" \
    || ! grep -Eq 'ARTEX_DOCKER_PROXY_TOKEN' "$file"; then
    warn_l "检测到当前 ${file} 仍使用旧版无认证 docker-socket-proxy 配置，请先同步最新 ${file} 后再升级。" \
           "Detected outdated ${file} using unauthenticated docker-socket-proxy; sync the latest ${file} before upgrading."
    warn_l "请先更新 ${file} 再重试（git 部署请先执行 git pull --ff-only；非 git 部署可执行）：" \
           "Update ${file} first and retry (run 'git pull --ff-only' for git clones, or for non-git deployments run):"
    printf '  cp %s %s.bak && curl -fsSL https://raw.githubusercontent.com/RuoJi6/ARTEX/%s/docker-compose.yml -o %s\n' \
      "$file" "$file" "$tag_hint" "$file" >&2
    die_l "已中止升级，避免沿用不安全的 Docker 代理配置。" "Aborted to avoid running with an unhardened Docker proxy configuration."
  fi
  if awk '
    /^  docker-socket-proxy:[[:space:]]*$/ { in_dsp=1; next }
    in_dsp && (/^  [a-zA-Z0-9_-]+:[[:space:]]*$/ || /^[a-zA-Z0-9_-]+:[[:space:]]*$/) { in_dsp=0 }
    in_dsp && /^[[:space:]]+ports:[[:space:]]*$/ { bad=1 }
    in_dsp && /^[[:space:]]*-[[:space:]]*artex-sandbox[[:space:]]*$/ { bad=1 }
    in_dsp && /^[[:space:]]+artex-sandbox:[[:space:]]*$/ { bad=1 }
    END { exit(bad ? 0 : 1) }
  ' "$file"; then
    die_l "安全校验失败：${file} 中 docker-socket-proxy 不得公布宿主机端口（ports）或加入 artex-sandbox 网络。" \
          "Security check failed: docker-socket-proxy in ${file} must not publish host ports or join artex-sandbox."
  fi
}

# ── 运行态管理：停止沙箱容器、透明网关与清理宿主机规则 ──────────────────
stop_sandbox_runtime(){
  local sbx_cids=""
  if command -v docker >/dev/null 2>&1; then
    sbx_cids="$(docker ps -q --filter "label=artex.sandbox.managed=true" 2>/dev/null || true)"
    if [ -n "$sbx_cids" ]; then
      info_l "停止运行中的沙箱任务/会话容器…" "Stopping running sandbox task/session containers..."
      # shellcheck disable=SC2086
      docker stop -t 10 $sbx_cids >/dev/null 2>&1 || true
    fi
    if [ -f "$COMPOSE_FILE" ]; then
      local gw_cid
      gw_cid="$(find_service_cid artex-gateway "$COMPOSE_FILE")"
      if [ -n "$gw_cid" ]; then
        info_l "优雅停止透明代理网关 artex-gateway（自动清理 TUN 与 iptables 规则）…" \
               "Gracefully stopping transparent gateway artex-gateway (cleaning up TUN & iptables rules)..."
        docker compose -f "$COMPOSE_FILE" stop -t 15 artex-gateway >/dev/null 2>&1 || true
      fi
    fi
  fi

  # 兜底清理可能残留的宿主机路由/iptables 规则（如网关曾被强制 kill）。
  if [ -x scripts/artex-sandbox-firewall.sh ]; then
    if [ "$(id -u)" -eq 0 ]; then
      ./scripts/artex-sandbox-firewall.sh --cleanup >/dev/null 2>&1 || true
    elif command -v sudo >/dev/null 2>&1 && sudo -n true 2>/dev/null; then
      sudo ./scripts/artex-sandbox-firewall.sh --cleanup >/dev/null 2>&1 || true
    elif command -v ip >/dev/null 2>&1 && ip link show artex-tun0 >/dev/null 2>&1; then
      warn_l "检测到宿主机残留 artex-tun0 / 策略路由，如需清理请执行：sudo ./scripts/artex-sandbox-firewall.sh --cleanup" \
             "Residual artex-tun0 / policy routing detected on host; to clean up run: sudo ./scripts/artex-sandbox-firewall.sh --cleanup"
    fi
  fi
}

# 应用宿主机沙箱防火墙规则：阻断 artex-sandbox 到 artex-internal（含 docker-socket-proxy:2375）、
# :8787 管理口和云元数据地址的直连。安装、升级、回滚后均自动调用。
apply_sandbox_firewall(){
  local file="${1:-.env}"
  [ "${ARTEX_SKIP_FIREWALL:-0}" = "1" ] && return 0
  [ "$(uname -s)" = "Linux" ] || return 0
  [ -f scripts/artex-sandbox-firewall.sh ] || return 0
  command -v docker >/dev/null 2>&1 || return 0

  local sbx_net sbx_sub sbx_trans
  sbx_net="$(env_get ARTEX_SANDBOX_NETWORK "$file")"; [ -n "$sbx_net" ] || sbx_net="artex-sandbox"
  sbx_sub="$(env_get ARTEX_SANDBOX_SUBNET "$file")"
  sbx_trans="$(env_get ARTEX_SANDBOX_TRANSPARENT "$file")"; [ -n "$sbx_trans" ] || sbx_trans="true"

  local fw_cmd=(env "ARTEX_SANDBOX_NETWORK=${sbx_net}" "ARTEX_SANDBOX_TRANSPARENT=${sbx_trans}")
  [ -n "$sbx_sub" ] && fw_cmd+=("ARTEX_SANDBOX_SUBNET=${sbx_sub}")
  fw_cmd+=(sh ./scripts/artex-sandbox-firewall.sh)

  info_l "应用沙箱到内部网络的宿主机防火墙隔离规则…" "Applying host firewall isolation rules between sandbox and internal networks..."
  if [ "$(id -u)" -eq 0 ]; then
    if "${fw_cmd[@]}"; then
      ok_l "沙箱防火墙隔离规则已应用" "Sandbox firewall isolation rules applied"
      return 0
    fi
  elif command -v sudo >/dev/null 2>&1 && sudo -n true 2>/dev/null; then
    if sudo "${fw_cmd[@]}"; then
      ok_l "沙箱防火墙隔离规则已应用" "Sandbox firewall isolation rules applied"
      return 0
    fi
  elif command -v sudo >/dev/null 2>&1 && [ "${ARTEX_NONINTERACTIVE:-0}" != "1" ] && [ -t 0 ]; then
    if sudo "${fw_cmd[@]}"; then
      ok_l "沙箱防火墙隔离规则已应用" "Sandbox firewall isolation rules applied"
      return 0
    fi
  else
    warn_l "当前非 root 且无免密 sudo，无法自动写入宿主机防火墙；请手动执行：sudo ARTEX_SANDBOX_TRANSPARENT=${sbx_trans} ./scripts/artex-sandbox-firewall.sh" \
           "Not root and passwordless sudo unavailable; apply host firewall manually: sudo ARTEX_SANDBOX_TRANSPARENT=${sbx_trans} ./scripts/artex-sandbox-firewall.sh"
    return 0
  fi
  warn_l "应用沙箱防火墙规则失败，请手动执行：sudo ARTEX_SANDBOX_TRANSPARENT=${sbx_trans} ./scripts/artex-sandbox-firewall.sh" \
         "Failed to apply sandbox firewall rules; run manually: sudo ARTEX_SANDBOX_TRANSPARENT=${sbx_trans} ./scripts/artex-sandbox-firewall.sh"
}

# ── 服务健康检查 ─────────────────────────────────────────────────────────
wait_for_health(){
  local compose_file="$1" timeout_s="${2:-$HEALTH_CHECK_TIMEOUT}" url="${3:-$HEALTH_CHECK_URL}"
  local start_ts now_ts elapsed=0 cid="" state=""
  if [ "${ARTEX_SKIP_HEALTH:-0}" = "1" ]; then
    return 0
  fi
  start_ts="$(date +%s)"
  info_l "等待服务就绪（${url}，超时 ${timeout_s}s）…" "Waiting for service readiness (${url}, timeout ${timeout_s}s)..."
  local http_code=""
  while [ "$elapsed" -lt "$timeout_s" ]; do
    # 强制 --noproxy '*'：宿主机常配 http_proxy/all_proxy，若不绕过代理，
    # 探测 127.0.0.1:8787 会被发到远端代理超时并误触发自动回滚。
    # 开启 HTTP Basic Auth 时 /api/health 返回 401（进程已正常监听），视为健康；
    # 403/5xx/000 仍视为未就绪，避免掩盖沙箱来源误判或服务端故障。
    if command -v curl >/dev/null 2>&1; then
      http_code="$(curl --noproxy '*' -sS --max-time 3 -o /dev/null -w '%{http_code}' "$url" 2>/dev/null || true)"
      case "$http_code" in
        2??)
          ok_l "健康检查通过：${url}" "Health check passed: ${url}"
          return 0
          ;;
        401)
          ok_l "健康检查通过（已启用认证，HTTP 401）：${url}" "Health check passed (authentication enabled, HTTP 401): ${url}"
          return 0
          ;;
      esac
    fi
    cid="$(find_service_cid artex "$compose_file")"
    if [ -n "$cid" ]; then
      state="$(docker inspect --format '{{.State.Status}}' "$cid" 2>/dev/null || true)"
      if [ "$state" = "exited" ] || [ "$state" = "dead" ]; then
        warn_l "artex 容器异常退出（state=${state}）" "artex container exited unexpectedly (state=${state})"
        return 1
      fi
    fi
    now_ts="$(date +%s)"
    elapsed=$((now_ts - start_ts))
    [ "$elapsed" -lt "$timeout_s" ] || break
    sleep 2
    now_ts="$(date +%s)"
    elapsed=$((now_ts - start_ts))
  done
  warn_l "等待 ${url} 就绪超时（${timeout_s}s）" "Timed out waiting for ${url} (${timeout_s}s)"
  return 1
}

# ── 快照与回滚引擎 ───────────────────────────────────────────────────────
snapshot_tag_image(){
  local img_id="$1" rb_tag="$2"
  [ -n "$img_id" ] || return 1
  if docker image inspect "$img_id" >/dev/null 2>&1; then
    docker tag "$img_id" "$rb_tag" >/dev/null 2>&1 && return 0
  fi
  return 1
}

prune_old_snapshots(){
  local max="${1:-$DEPLOY_MAX_SNAPSHOTS}" count=0 dir="" snap_id=""
  [ -d "$DEPLOY_SNAP_DIR" ] || return 0
  # 按时间倒序保留最新 $max 份，清理更早快照及其本地回滚标签
  for dir in $(ls -1dt "${DEPLOY_SNAP_DIR}"/*/ 2>/dev/null || true); do
    count=$((count + 1))
    if [ "$count" -gt "$max" ]; then
      snap_id="$(basename "$dir")"
      docker rmi "artex-rollback/artex:${snap_id}" "artex-rollback/gateway:${snap_id}" "artex-rollback/sandbox:${snap_id}" >/dev/null 2>&1 || true
      rm -rf "$dir"
    fi
  done
}

# 记录当前部署状态（.env、运行镜像精确 ID + 固定回滚标签、PG 逻辑备份）
# 仅向 stdout 输出 snapshot ID，便于调用方捕获。
create_deploy_snapshot(){
  local reason="${1:-upgrade}" skip_db="${2:-0}"
  local ts snap_id snap_dir artex_cid="" gw_cid pg_cid
  local artex_ref="" artex_id="" artex_rb=""
  local gw_ref="" gw_id="" gw_rb=""
  local sbx_ref="" sbx_id="" sbx_rb=""
  local has_pg_dump="0"

  umask 077
  if command -v docker >/dev/null 2>&1; then
    artex_cid="$(find_snapshot_cid artex)"
    [ -n "$artex_cid" ] || die_l "未找到运行中的 artex 容器，无法创建可靠的升级前快照，已中止升级。" \
                                  "Running artex container not found; cannot create a reliable pre-upgrade snapshot, upgrade aborted."
    artex_ref="$(docker inspect --format '{{.Config.Image}}' "$artex_cid" 2>/dev/null || true)"
    artex_id="$(docker inspect --format '{{.Image}}' "$artex_cid" 2>/dev/null || true)"
    [ -n "$artex_ref" ] || die_l "无法读取运行中 artex 容器的镜像信息，已中止升级。" \
                                  "Cannot read image info from the running artex container; upgrade aborted."
  fi

  mkdir -p "$DEPLOY_SNAP_DIR"
  ts="$(date +%Y%m%d-%H%M%S)"
  snap_id="${ts}-${reason}"
  snap_dir="${DEPLOY_SNAP_DIR}/${snap_id}"
  mkdir -p "$snap_dir"

  [ -f .env ] && cp .env "${snap_dir}/dot.env"
  local snap_compose_src="$COMPOSE_FILE" old_artex_tag="" use_git_compose=0
  # 快照必须保存升级前的编排，否则回滚会用新 compose 启动旧镜像（例如旧镜像无 docker-proxy 子命令）。
  if [ -n "${ARTEX_PRE_PULL_COMPOSE:-}" ] && [ -f "$ARTEX_PRE_PULL_COMPOSE" ]; then
    snap_compose_src="$ARTEX_PRE_PULL_COMPOSE"
  elif [ -f "${COMPOSE_FILE}.bak" ] && [ -f "$COMPOSE_FILE" ] && command -v docker >/dev/null 2>&1; then
    local dsp_cid="" dsp_img=""
    dsp_cid="$(find_snapshot_cid docker-socket-proxy "$COMPOSE_FILE")"
    if [ -n "$dsp_cid" ]; then
      dsp_img="$(docker inspect --format '{{.Config.Image}}' "$dsp_cid" 2>/dev/null || true)"
    fi
    if printf '%s' "$dsp_img" | grep -qi 'tecnativa/docker-socket-proxy' \
       && grep -q 'docker-proxy' "$COMPOSE_FILE" \
       && grep -qi 'tecnativa/docker-socket-proxy' "${COMPOSE_FILE}.bak"; then
      snap_compose_src="${COMPOSE_FILE}.bak"
    fi
  fi
  if [ "$snap_compose_src" = "$COMPOSE_FILE" ] && [ -n "$artex_ref" ]; then
    old_artex_tag="${artex_ref##*:}"
    if [ -n "$old_artex_tag" ] && [ "$old_artex_tag" != "$artex_ref" ] \
       && git rev-parse -q --verify "refs/tags/${old_artex_tag}" >/dev/null 2>&1 \
       && git cat-file -e "refs/tags/${old_artex_tag}:${COMPOSE_FILE}" 2>/dev/null; then
      use_git_compose=1
    fi
  fi
  if [ "$use_git_compose" = "1" ] \
     && git show "refs/tags/${old_artex_tag}:${COMPOSE_FILE}" > "${snap_dir}/docker-compose.yml.tmp" 2>/dev/null \
     && [ -s "${snap_dir}/docker-compose.yml.tmp" ]; then
    mv "${snap_dir}/docker-compose.yml.tmp" "${snap_dir}/docker-compose.yml"
  else
    rm -f "${snap_dir}/docker-compose.yml.tmp"
    [ -f "$snap_compose_src" ] && cp "$snap_compose_src" "${snap_dir}/docker-compose.yml"
  fi
  if [ -n "${ARTEX_PRE_PULL_COMPOSE:-}" ] && [ -f "$ARTEX_PRE_PULL_COMPOSE" ]; then
    case "$ARTEX_PRE_PULL_COMPOSE" in
      "${DEPLOY_STATE_DIR}"/pre-upgrade-compose.*.yml) rm -f "$ARTEX_PRE_PULL_COMPOSE" ;;
    esac
  fi
  if command -v docker >/dev/null 2>&1; then
    if ! snapshot_tag_image "$artex_id" "artex-rollback/artex:${snap_id}"; then
      rm -rf "$snap_dir"
      die_l "无法为当前 artex 镜像创建本地回滚标签（${artex_ref}），已中止升级。" \
            "Cannot tag current artex image for rollback (${artex_ref}); upgrade aborted."
    fi
    artex_rb="artex-rollback/artex:${snap_id}"

    gw_cid="$(find_snapshot_cid artex-gateway "$COMPOSE_FILE")"
    if [ -n "$gw_cid" ]; then
      gw_ref="$(docker inspect --format '{{.Config.Image}}' "$gw_cid" 2>/dev/null || true)"
      gw_id="$(docker inspect --format '{{.Image}}' "$gw_cid" 2>/dev/null || true)"
      if snapshot_tag_image "$gw_id" "artex-rollback/gateway:${snap_id}"; then
        gw_rb="artex-rollback/gateway:${snap_id}"
      fi
    fi

    sbx_ref="$(env_get ARTEX_SANDBOX_IMAGE .env)"
    [ -n "$sbx_ref" ] || sbx_ref="ruoji6/artex-sandbox:latest"
    if docker image inspect "$sbx_ref" >/dev/null 2>&1; then
      sbx_id="$(docker image inspect --format '{{.Id}}' "$sbx_ref" 2>/dev/null || true)"
      if snapshot_tag_image "$sbx_id" "artex-rollback/sandbox:${snap_id}"; then
        sbx_rb="artex-rollback/sandbox:${snap_id}"
      fi
    fi
    if [ "$skip_db" != "1" ]; then
      pg_cid="$(find_snapshot_cid postgres)"
      if [ -n "$pg_cid" ] && [ "$(docker inspect --format '{{.State.Running}}' "$pg_cid" 2>/dev/null || true)" = "true" ]; then
        local pg_user pg_db
        pg_user="$(env_get POSTGRES_USER .env)"; [ -n "$pg_user" ] || pg_user="artex"
        pg_db="$(env_get POSTGRES_DB .env)"; [ -n "$pg_db" ] || pg_db="artex"
        if docker exec "$pg_cid" pg_dump --no-owner --no-privileges -U "$pg_user" -d "$pg_db" 2>/dev/null | gzip > "${snap_dir}/postgres.sql.gz"; then
          if [ -s "${snap_dir}/postgres.sql.gz" ]; then
            has_pg_dump="1"
          else
            rm -f "${snap_dir}/postgres.sql.gz"
          fi
        else
          rm -f "${snap_dir}/postgres.sql.gz"
        fi
      else
        warn_l "未找到运行中的 postgres 容器，本次快照不含数据库备份（镜像回滚不受影响）。" \
               "No running postgres container found; snapshot has no DB backup (image rollback unaffected)."
      fi
    fi
  fi

  cat > "${snap_dir}/meta.env" <<META
SNAP_ID=${snap_id}
SNAP_TIME=${ts}
SNAP_REASON=${reason}
ARTEX_IMAGE_REF=${artex_ref}
ARTEX_IMAGE_ID=${artex_id}
ARTEX_ROLLBACK_TAG=${artex_rb}
GATEWAY_IMAGE_REF=${gw_ref}
GATEWAY_IMAGE_ID=${gw_id}
GATEWAY_ROLLBACK_TAG=${gw_rb}
SANDBOX_IMAGE_REF=${sbx_ref}
SANDBOX_IMAGE_ID=${sbx_id}
SANDBOX_ROLLBACK_TAG=${sbx_rb}
HAS_PG_DUMP=${has_pg_dump}
META
  printf '%s\n' "$snap_id" > "${DEPLOY_STATE_DIR}/latest"
  prune_old_snapshots "$DEPLOY_MAX_SNAPSHOTS"
  echo "$snap_id"
}

list_deploy_snapshots(){
  if [ ! -d "$DEPLOY_SNAP_DIR" ]; then
    info_l "暂无部署快照（升级前会自动生成）" "No deployment snapshots found (created automatically before upgrades)"
    return 0
  fi
  local found=0 dir snap_id img pg reason
  for dir in $(ls -1dt "${DEPLOY_SNAP_DIR}"/*/ 2>/dev/null || true); do
    [ -f "${dir}/meta.env" ] || continue
    found=1
    snap_id="$(env_get SNAP_ID "${dir}/meta.env")"
    img="$(env_get ARTEX_IMAGE_REF "${dir}/meta.env")"
    pg="$(env_get HAS_PG_DUMP "${dir}/meta.env")"
    reason="$(env_get SNAP_REASON "${dir}/meta.env")"
    if [ "$ARTEX_SCRIPT_LANG" = "zh" ]; then
      printf '  - %s  [镜像: %s]  [DB备份: %s]  [来源: %s]\n' \
        "$snap_id" "${img:-unknown}" "$([ "$pg" = "1" ] && echo "有" || echo "无")" "${reason:-?}"
    else
      printf '  - %s  [image: %s]  [DB backup: %s]  [reason: %s]\n' \
        "$snap_id" "${img:-unknown}" "$([ "$pg" = "1" ] && echo "yes" || echo "no")" "${reason:-?}"
    fi
  done
  if [ "$found" -eq 0 ]; then
    info_l "暂无部署快照" "No deployment snapshots found"
  fi
}

# 将快照中的本地回滚镜像还原到对应目标标签，确保即便 :latest 已被覆盖或离线也能 100% 精准回滚。
restore_snapshot_images(){
  local meta="$1"
  local artex_rb artex_ref gw_rb gw_ref sbx_rb sbx_ref
  artex_rb="$(env_get ARTEX_ROLLBACK_TAG "$meta")"
  artex_ref="$(env_get ARTEX_IMAGE_REF "$meta")"
  gw_rb="$(env_get GATEWAY_ROLLBACK_TAG "$meta")"
  gw_ref="$(env_get GATEWAY_IMAGE_REF "$meta")"
  sbx_rb="$(env_get SANDBOX_ROLLBACK_TAG "$meta")"
  sbx_ref="$(env_get SANDBOX_IMAGE_REF "$meta")"

  # 先保存非回滚上游仓库与标签，确保回滚后再次执行 ./update.sh --upgrade 能正确切回上游镜像。
  local orig_img orig_tag orig_gw orig_sbx
  orig_img="$(env_get ARTEX_IMAGE .env)"
  orig_tag="$(env_get ARTEX_TAG .env)"
  orig_gw="$(env_get ARTEX_GATEWAY_IMAGE .env)"
  orig_sbx="$(env_get ARTEX_SANDBOX_IMAGE .env)"
  if [ -n "$orig_img" ] && ! is_rollback_image_ref "$orig_img"; then
    env_set ARTEX_UPSTREAM_IMAGE "$orig_img" .env
  fi
  if [ -n "$orig_tag" ] && ! is_snapshot_tag "$orig_tag"; then
    env_set ARTEX_UPSTREAM_TAG "$orig_tag" .env
  fi
  if [ -n "$orig_gw" ] && ! is_rollback_image_ref "$orig_gw"; then
    env_set ARTEX_UPSTREAM_GATEWAY_IMAGE "$orig_gw" .env
  fi
  if [ -n "$orig_sbx" ] && ! is_rollback_image_ref "$orig_sbx"; then
    env_set ARTEX_UPSTREAM_SANDBOX_IMAGE "$orig_sbx" .env
  fi

  if [ -n "$artex_rb" ] && docker image inspect "$artex_rb" >/dev/null 2>&1; then
    if [ -n "$artex_ref" ] && ! is_rollback_image_ref "$artex_ref"; then
      docker tag "$artex_rb" "$artex_ref" >/dev/null 2>&1 || true
    fi
    env_set ARTEX_IMAGE "${artex_rb%:*}" .env
    env_set ARTEX_TAG "${artex_rb##*:}" .env
    ok_l "已绑定本地精确回滚镜像：${artex_rb}（原镜像：${artex_ref:-unknown}）" \
         "Pinned local rollback image: ${artex_rb} (original: ${artex_ref:-unknown})"
  elif [ -n "$artex_ref" ]; then
    local repo="${artex_ref%:*}" tag="${artex_ref##*:}"
    if [ "$repo" != "$artex_ref" ] && [ -n "$tag" ]; then
      env_set ARTEX_IMAGE "$repo" .env
      env_set ARTEX_TAG "$tag" .env
    fi
  fi

  local cur_tag
  cur_tag="$(env_get ARTEX_TAG .env)"
  if [ -n "$gw_rb" ] && docker image inspect "$gw_rb" >/dev/null 2>&1; then
    if [ -n "$gw_ref" ] && ! is_rollback_image_ref "$gw_ref"; then
      docker tag "$gw_rb" "$gw_ref" >/dev/null 2>&1 || true
    fi
    env_set ARTEX_GATEWAY_IMAGE "${gw_rb%:*}" .env
    # artex-rollback/artex 与 artex-rollback/gateway 共享同一个 :<snap_id> 标签，互不冲突。
    if [ -n "$cur_tag" ] && [ "$cur_tag" != "${gw_rb##*:}" ]; then
      docker tag "$gw_rb" "${gw_rb%:*}:${cur_tag}" >/dev/null 2>&1 || true
    fi
  elif is_snapshot_tag "$cur_tag"; then
    # 快照里没有网关镜像（例如从无网关的旧版本升级失败）：依次尝试本机已有的
    # 当前目标版本、latest、以及任意一个本地网关镜像，避免 compose 去拉取/构建不存在的快照标签。
    local gw_repo="${orig_gw:-ruoji6/artex-gateway}" fallback_gw="" cand
    is_rollback_image_ref "$gw_repo" && gw_repo="ruoji6/artex-gateway"
    for cand in \
      "$( [ -n "$orig_tag" ] && ! is_snapshot_tag "$orig_tag" && printf '%s:%s' "$gw_repo" "$orig_tag" )" \
      "${gw_repo}:latest" \
      "$(docker images --format '{{.Repository}}:{{.Tag}}' "$gw_repo" 2>/dev/null | grep -v ':<none>$' | head -n 1 || true)"; do
      [ -n "$cand" ] || continue
      if docker image inspect "$cand" >/dev/null 2>&1; then fallback_gw="$cand"; break; fi
    done
    if [ -n "$fallback_gw" ]; then
      docker tag "$fallback_gw" "artex-rollback/gateway:${cur_tag}" >/dev/null 2>&1 || true
      env_set ARTEX_GATEWAY_IMAGE "artex-rollback/gateway" .env
      ok_l "快照中无网关镜像，回滚时改用本机已有的 ${fallback_gw}" \
           "Snapshot has no gateway image; using local ${fallback_gw} for rollback"
    else
      warn_l "快照中无网关镜像，且本机找不到可用的 artex-gateway 镜像，网关可能无法启动" \
             "Snapshot has no gateway image and no local artex-gateway image was found; the gateway may fail to start"
    fi
  fi

  if [ -n "$sbx_rb" ] && docker image inspect "$sbx_rb" >/dev/null 2>&1; then
    if [ -n "$sbx_ref" ] && ! is_rollback_image_ref "$sbx_ref"; then
      docker tag "$sbx_rb" "$sbx_ref" >/dev/null 2>&1 || true
    fi
    env_set ARTEX_SANDBOX_IMAGE "$sbx_rb" .env
  fi
}

restore_postgres_dump(){
  local dump_gz="$1" compose_file="$2"
  [ -f "$dump_gz" ] || die_l "快照中不存在数据库备份：${dump_gz}" "Database backup not found in snapshot: ${dump_gz}"
  local pg_cid pg_user pg_db
  pg_cid="$(find_service_cid postgres "$compose_file")"
  [ -n "$pg_cid" ] || die_l "未找到运行中的 postgres 容器，无法恢复数据库备份" "No running postgres container found; cannot restore database backup"
  pg_user="$(env_get POSTGRES_USER .env)"; [ -n "$pg_user" ] || pg_user="artex"
  pg_db="$(env_get POSTGRES_DB .env)"; [ -n "$pg_db" ] || pg_db="artex"

  info_l "停止 artex 并恢复 PostgreSQL 快照（${dump_gz}）…" "Stopping artex and restoring PostgreSQL snapshot (${dump_gz})..."
  docker compose -f "$compose_file" stop artex >/dev/null 2>&1 || true
  docker exec "$pg_cid" psql -U "$pg_user" -d postgres -v ON_ERROR_STOP=1 \
    -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname='${pg_db}' AND pid <> pg_backend_pid();" >/dev/null 2>&1 || true
  docker exec "$pg_cid" psql -U "$pg_user" -d "$pg_db" -v ON_ERROR_STOP=1 \
    -c "DROP SCHEMA public CASCADE; CREATE SCHEMA public;" >/dev/null
  gzip -dc "$dump_gz" | docker exec -i "$pg_cid" psql -U "$pg_user" -d "$pg_db" -v ON_ERROR_STOP=1 >/dev/null
  ok_l "PostgreSQL 快照恢复完成" "PostgreSQL snapshot restored"
}

rollback_to_snapshot(){
  local snap_id="${1:-}" restore_db="${2:-0}"
  if [ -z "$snap_id" ]; then
    [ -f "${DEPLOY_STATE_DIR}/latest" ] || die_l "未找到可回滚的部署快照（${DEPLOY_STATE_DIR}/latest 不存在）" \
                                                 "No rollback snapshot found (${DEPLOY_STATE_DIR}/latest does not exist)"
    snap_id="$(cat "${DEPLOY_STATE_DIR}/latest")"
  fi
  local snap_dir="${DEPLOY_SNAP_DIR}/${snap_id}"
  local meta="${snap_dir}/meta.env"
  [ -f "$meta" ] || die_l "快照不存在：${snap_id}（可用 ./update.sh --list-snapshots 查看）" \
                           "Snapshot not found: ${snap_id} (run ./update.sh --list-snapshots to list snapshots)"
  if [ -z "$(env_get ARTEX_ROLLBACK_TAG "$meta")" ] && [ -z "$(env_get ARTEX_IMAGE_REF "$meta")" ]; then
    die_l "快照 ${snap_id} 未记录升级前的 artex 镜像（旧版不完整快照），已拒绝回滚以免用错编排。" \
          "Snapshot ${snap_id} has no recorded pre-upgrade artex image (legacy incomplete snapshot); refusing rollback."
  fi

  info_l "开始回滚到快照 ${snap_id}…" "Rolling back to snapshot ${snap_id}..."

  stop_sandbox_runtime

  if [ -f .env ]; then
    cp .env "${DEPLOY_STATE_DIR}/env.before-rollback.$(date +%Y%m%d-%H%M%S)" 2>/dev/null || true
  fi
  if [ -f "${snap_dir}/dot.env" ]; then
    cp "${snap_dir}/dot.env" .env
    chmod 600 .env 2>/dev/null || true
  fi
  if [ -f "${snap_dir}/docker-compose.yml" ]; then
    cp "${snap_dir}/docker-compose.yml" "$COMPOSE_FILE"
  fi

  env_set ARTEX_SANDBOX_MODE "docker" .env
  if [ -f "$COMPOSE_FILE" ] && grep -Eq 'ARTEX_DOCKER_PROXY_TOKEN' "$COMPOSE_FILE"; then
    env_ensure ARTEX_DOCKER_PROXY_TOKEN "$(rand 32)" .env
  fi
  if [ -f "$COMPOSE_FILE" ] && grep -Eq 'ARTEX_PG_APP_PASSWORD' "$COMPOSE_FILE"; then
    env_ensure ARTEX_PG_APP_PASSWORD "$(rand 32)" .env
  fi
  if [ -f "$COMPOSE_FILE" ] && grep -Eq 'ARTEX_HOST_DATA_DIR' "$COMPOSE_FILE"; then
    env_ensure ARTEX_HOST_DATA_DIR "$(pwd)/data" .env
  fi
  restore_snapshot_images "$meta"

  if [ "$restore_db" = "1" ]; then
    docker compose -f "$COMPOSE_FILE" up -d postgres
    restore_postgres_dump "${snap_dir}/postgres.sql.gz" "$COMPOSE_FILE"
  fi

  info_l "启动服务（${COMPOSE_FILE} --remove-orphans）…" "Starting services (${COMPOSE_FILE} --remove-orphans)..."
  # 回滚只使用本机已有镜像，不在部署目录里尝试构建（非 git 部署没有 Dockerfile）。
  docker compose -f "$COMPOSE_FILE" up -d --remove-orphans --no-build

  if wait_for_health "$COMPOSE_FILE"; then
    apply_sandbox_firewall .env
    ok_l "回滚完成 → http://localhost:8787" "Rollback complete -> http://localhost:8787"
  else
    die_l "回滚后健康检查未通过，请执行 docker compose -f ${COMPOSE_FILE} logs --tail=80 artex 排查" \
          "Health check failed after rollback; check logs: docker compose -f ${COMPOSE_FILE} logs --tail=80 artex"
  fi
}

# ── 拉取并启动服务 ───────────────────────────────────────────────────────
# 获取本机 Docker daemon 的目标平台（如 linux/amd64、linux/arm64）。
docker_target_platform(){
  local plat arch
  plat="$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}' 2>/dev/null || true)"
  case "$plat" in
    ""|"/"|*"<no value>"*) ;;
    */*) printf '%s\n' "$plat"; return 0 ;;
  esac
  arch="$(uname -m 2>/dev/null || true)"
  case "$arch" in
    x86_64|amd64)  printf 'linux/amd64\n' ;;
    aarch64|arm64) printf 'linux/arm64\n' ;;
    armv7l)        printf 'linux/arm/v7\n' ;;
    *)             printf 'linux/%s\n' "$arch" ;;
  esac
}

# 列出本次部署涉及的全部镜像（compose 服务镜像 + 沙箱镜像），保持顺序去重。
resolve_deploy_images(){
  local compose_file="${1:-$COMPOSE_FILE}" env_file="${2:-.env}"
  local imgs="" sbx_img pg_img artex_img gw_img artex_tag
  if [ -f "$compose_file" ] && command -v docker >/dev/null 2>&1; then
    imgs="$(docker compose -f "$compose_file" config --images 2>/dev/null | sed '/^[[:space:]]*$/d' || true)"
  fi
  if [ -z "$imgs" ]; then
    artex_img="$(env_get ARTEX_IMAGE "$env_file")"; [ -n "$artex_img" ] || artex_img="ruoji6/artex"
    gw_img="$(env_get ARTEX_GATEWAY_IMAGE "$env_file")"; [ -n "$gw_img" ] || gw_img="ruoji6/artex-gateway"
    artex_tag="$(env_get ARTEX_TAG "$env_file")"; [ -n "$artex_tag" ] || artex_tag="latest"
    pg_img=""
    if [ -f "$compose_file" ]; then
      pg_img="$(awk '
        /^services:[[:space:]]*$/ { in_s=1; next }
        in_s && /^[^[:space:]]/ { in_s=0 }
        in_s && /^  postgres:[[:space:]]*$/ { in_pg=1; next }
        in_pg && /^  [^[:space:]]/ { in_pg=0 }
        in_pg && /^[[:space:]]+image:[[:space:]]*/ {
          sub(/^[[:space:]]+image:[[:space:]]*/, "")
          gsub(/["'\''[:space:]]/, "")
          print; exit
        }
      ' "$compose_file" 2>/dev/null || true)"
    fi
    [ -n "$pg_img" ] || pg_img="postgres:16-alpine"
    imgs="$(printf '%s\n%s:%s\n%s:%s\n' "$pg_img" "$artex_img" "$artex_tag" "$gw_img" "$artex_tag")"
  fi
  sbx_img="$(env_get ARTEX_SANDBOX_IMAGE "$env_file")"
  [ -n "$sbx_img" ] || sbx_img="ruoji6/artex-sandbox:latest"
  printf '%s\n%s\n' "$imgs" "$sbx_img" | awk 'NF && !seen[$0]++'
}

# 返回本机镜像的 RepoDigests 中的 sha256:... 摘要（每行一个）。
# 本机不存在该镜像时返回非零。
local_image_repo_digests(){
  local img="$1" raw
  raw="$(docker image inspect --format '{{range .RepoDigests}}{{.}}{{"\n"}}{{end}}' "$img" 2>/dev/null)" || return 1
  printf '%s\n' "$raw" | awk -F'@' 'NF>=2 && $2 ~ /^sha256:[0-9a-fA-F]+$/ { print tolower($2) }' | awk '!seen[$0]++'
}

# 查询远端镜像清单摘要（不拉取镜像层）。
# 输出形如：
#   manifest:sha256:...   （顶层清单列表/OCI Index 摘要，或匹配本机平台的清单摘要）
#   config:sha256:...     （manifest inspect -v 回退时的配置摘要）
# 查不到时返回非零，调用方将保守回退为执行 docker pull。
remote_image_digests(){
  local img="$1" platform out parsed
  platform="$(docker_target_platform)"

  # 优先使用 docker buildx imagetools inspect（非实验特性，直接返回顶层 Index/Manifest Digest 及分平台摘要）。
  if out="$(docker buildx imagetools inspect "$img" 2>/dev/null)" && [ -n "$out" ]; then
    parsed="$(printf '%s\n' "$out" | awk -v target="$platform" '
      /^Digest:[[:space:]]*sha256:[0-9a-fA-F]+/ {
        print "manifest:" tolower($2)
        next
      }
      /^[[:space:]]*$/ {
        cur = ""
        next
      }
      /^[[:space:]]+Name:[[:space:]]*.*@sha256:[0-9a-fA-F]+/ {
        cur = $0
        sub(/^.*@/, "", cur)
        sub(/[[:space:]].*$/, "", cur)
        cur = tolower(cur)
        next
      }
      /^[[:space:]]+Platform:[[:space:]]*/ && cur != "" {
        p = $2
        if (p == target || (target == "linux/arm64" && p == "linux/arm64/v8")) {
          print "manifest:" cur
        }
        cur = ""
        next
      }
    ' | awk '!seen[$0]++')"
    if [ -n "$parsed" ]; then
      printf '%s\n' "$parsed"
      return 0
    fi
  fi

  # 回退：未安装 buildx 插件时尝试 docker manifest inspect -v。
  if out="$(DOCKER_CLI_EXPERIMENTAL=enabled docker manifest inspect -v "$img" 2>/dev/null)" && [ -n "$out" ]; then
    parsed="$(printf '%s\n' "$out" | awk -v target="$platform" '
      function emit() {
        if (desc == "" && cfg == "") return
        if ((os == "" && arch == "") || (os "/" arch) == target) {
          if (desc != "") print "manifest:" tolower(desc)
          if (cfg != "")  print "config:" tolower(cfg)
        }
      }
      /"Ref":[[:space:]]*"/ {
        emit()
        desc=""; cfg=""; os=""; arch=""; sec=""
        next
      }
      /"Descriptor":[[:space:]]*\{/ { sec="desc"; next }
      /"platform":[[:space:]]*\{/   { sec="plat"; next }
      /"config":[[:space:]]*\{/     { sec="cfg";  next }
      /"layers":[[:space:]]*\[/     { sec="other"; next }
      /"digest":[[:space:]]*"sha256:[0-9a-fA-F]+"/ {
        val = $0
        sub(/^.*"digest":[[:space:]]*"/, "", val)
        sub(/".*$/, "", val)
        if (sec == "desc" && desc == "") desc = val
        else if (sec == "cfg" && cfg == "") cfg = val
        next
      }
      sec == "plat" && /"os":[[:space:]]*"/ {
        val = $0; sub(/^.*"os":[[:space:]]*"/, "", val); sub(/".*$/, "", val); os = val; next
      }
      sec == "plat" && /"architecture":[[:space:]]*"/ {
        val = $0; sub(/^.*"architecture":[[:space:]]*"/, "", val); sub(/".*$/, "", val); arch = val; next
      }
      END { emit() }
    ' | awk '!seen[$0]++')"
    if [ -n "$parsed" ]; then
      printf '%s\n' "$parsed"
      return 0
    fi
  fi

  return 1
}

# 判断本机镜像与远端清单摘要是否一致：一致返回 0（可跳过拉取），否则返回 1。
image_is_up_to_date(){
  local img="$1" local_digests local_id remote_entries entry kind val
  local_digests="$(local_image_repo_digests "$img")" || return 1
  [ -n "$local_digests" ] || return 1
  local_id="$(docker image inspect --format '{{.Id}}' "$img" 2>/dev/null | tr '[:upper:]' '[:lower:]' || true)"

  remote_entries="$(remote_image_digests "$img")" || return 1
  [ -n "$remote_entries" ] || return 1

  while IFS= read -r entry; do
    [ -n "$entry" ] || continue
    kind="${entry%%:*}"
    val="${entry#*:}"
    case "$kind" in
      manifest)
        if printf '%s\n' "$local_digests" | grep -Fqx "$val"; then
          return 0
        fi
        ;;
      config)
        if [ -n "$local_id" ] && [ "$local_id" = "$val" ]; then
          return 0
        fi
        ;;
    esac
  done <<EOF
$remote_entries
EOF
  return 1
}

pull_image_if_changed(){
  local img="$1"
  if image_is_up_to_date "$img"; then
    info_l "镜像摘要未变，跳过拉取：${img}" "Image digest unchanged; skipping pull: ${img}"
    return 0
  fi
  info_l "拉取镜像：${img} …" "Pulling image: ${img}..."
  docker pull "$img"
}

pull_docker_images(){
  local images img
  if [ "${ARTEX_SKIP_PULL:-0}" = "1" ]; then
    info_l "已跳过镜像拉取（ARTEX_SKIP_PULL=1）" "Skipped image pull (ARTEX_SKIP_PULL=1)"
    return 0
  fi
  images="$(resolve_deploy_images "$COMPOSE_FILE" .env)"
  while IFS= read -r img; do
    [ -n "$img" ] || continue
    pull_image_if_changed "$img"
  done <<EOF
$images
EOF
}

# 检查内部网络（artex-internal）与核心服务容器网络挂载是否一致：
#   - 任意核心服务（postgres / docker-socket-proxy / artex）仍挂在旧版 *_artex-internal 或 *-artex-internal 网络
#   - 任意核心服务缺少固定名称 artex-internal 网络
#   - docker-socket-proxy 未运行或在 artex-internal 上缺少 docker-socket-proxy DNS 别名
# 任一条件命中时返回 0，提示 compose 使用 --force-recreate 重建容器（数据卷保持不变）。
needs_internal_network_recreate(){
  local file="${1:-$COMPOSE_FILE}" svc cid nets status aliases
  command -v docker >/dev/null 2>&1 || return 1
  grep -Eq '^[[:space:]]*name:[[:space:]]*artex-internal[[:space:]]*$' "$file" 2>/dev/null || return 1
  for svc in postgres docker-socket-proxy artex; do
    cid="$(find_service_cid "$svc" "$file")"
    [ -n "$cid" ] || continue
    nets="$(docker inspect --format '{{range $k, $_ := .NetworkSettings.Networks}}{{$k}} {{end}}' "$cid" 2>/dev/null || true)"
    [ -n "$nets" ] || continue
    case " $nets " in
      *"_artex-internal "*|*"-artex-internal "*) return 0 ;;
    esac
    case " $nets " in
      *" artex-internal "*) ;;
      *) return 0 ;;
    esac
    if [ "$svc" = "docker-socket-proxy" ]; then
      status="$(docker inspect --format '{{.State.Status}}' "$cid" 2>/dev/null || true)"
      if [ -n "$status" ] && [ "$status" != "running" ]; then
        return 0
      fi
      aliases="$(docker inspect --format '{{with index .NetworkSettings.Networks "artex-internal"}}{{range .Aliases}}{{.}} {{end}}{{end}}' "$cid" 2>/dev/null || true)"
      if [ -n "$aliases" ]; then
        case " $aliases " in
          *" docker-socket-proxy "*) ;;
          *) return 0 ;;
        esac
      fi
    fi
  done
  return 1
}

# 校验 artex 容器在 artex-internal 上能够解析并鉴权访问 docker-socket-proxy:2375。
verify_sandbox_proxy_network(){
  local file="${1:-$COMPOSE_FILE}" artex_cid dsp_cid dsp_status dsp_nets artex_nets tok code
  [ "${ARTEX_SKIP_HEALTH:-0}" = "1" ] && return 0
  command -v docker >/dev/null 2>&1 || return 0
  grep -Eq '^[[:space:]]*docker-socket-proxy:[[:space:]]*$' "$file" 2>/dev/null || return 0

  artex_cid="$(find_service_cid artex "$file")"
  dsp_cid="$(find_service_cid docker-socket-proxy "$file")"
  if [ -z "$artex_cid" ] || [ -z "$dsp_cid" ]; then
    warn_l "未找到运行中的 artex 或 docker-socket-proxy 容器" "Missing running artex or docker-socket-proxy container"
    return 1
  fi
  dsp_status="$(docker inspect --format '{{.State.Status}}' "$dsp_cid" 2>/dev/null || true)"
  if [ -n "$dsp_status" ] && [ "$dsp_status" != "running" ]; then
    warn_l "docker-socket-proxy 容器未运行（state=${dsp_status}）" "docker-socket-proxy container is not running (state=${dsp_status})"
    return 1
  fi
  if grep -Eq '^[[:space:]]*name:[[:space:]]*artex-internal[[:space:]]*$' "$file" 2>/dev/null; then
    dsp_nets="$(docker inspect --format '{{range $k, $_ := .NetworkSettings.Networks}}{{$k}} {{end}}' "$dsp_cid" 2>/dev/null || true)"
    artex_nets="$(docker inspect --format '{{range $k, $_ := .NetworkSettings.Networks}}{{$k}} {{end}}' "$artex_cid" 2>/dev/null || true)"
    if [ -n "$dsp_nets" ]; then
      case " $dsp_nets " in
        *" artex-internal "*) ;;
        *)
          warn_l "docker-socket-proxy 未接入 artex-internal 网络（当前：${dsp_nets}）" "docker-socket-proxy is not attached to artex-internal (current: ${dsp_nets})"
          return 1
          ;;
      esac
    fi
    if [ -n "$artex_nets" ]; then
      case " $artex_nets " in
        *" artex-internal "*) ;;
        *)
          warn_l "artex 未接入 artex-internal 网络（当前：${artex_nets}）" "artex is not attached to artex-internal (current: ${artex_nets})"
          return 1
          ;;
      esac
    fi
  fi

  tok="$(env_get ARTEX_DOCKER_PROXY_TOKEN .env)"
  local curl_args=(--noproxy '*' -sS --max-time 3 -o /dev/null -w '%{http_code}')
  if [ -n "$tok" ]; then
    curl_args+=(-H "X-Artex-Docker-Token: ${tok}")
  fi
  code="$(docker exec "$artex_cid" curl "${curl_args[@]}" http://docker-socket-proxy:2375/_ping 2>/dev/null || true)"
  if [ "$code" != "200" ]; then
    warn_l "artex 无法解析或连接 docker-socket-proxy:2375（HTTP ${code:-000}）" \
           "artex cannot resolve or reach docker-socket-proxy:2375 (HTTP ${code:-000})"
    return 1
  fi
  ok_l "沙箱代理网络与 DNS 连通性校验通过（docker-socket-proxy:2375）" \
       "Sandbox proxy DNS & network connectivity verified (docker-socket-proxy:2375)"
  return 0
}

# 清理迁移后不再挂载任何容器的旧版 <project>_artex-internal 孤儿网络。
cleanup_legacy_internal_networks(){
  local net cnt
  command -v docker >/dev/null 2>&1 || return 0
  for net in $(docker network ls --format '{{.Name}}' 2>/dev/null | awk '$0 != "artex-internal" && $0 ~ /[_-]artex-internal$/ {print}'); do
    cnt="$(docker network inspect -f '{{len .Containers}}' "$net" 2>/dev/null || echo 1)"
    if [ "$cnt" = "0" ]; then
      docker network rm "$net" >/dev/null 2>&1 || true
    fi
  done
}

deploy_with_rollback(){
  local snap_id="${1:-}"

  pull_docker_images
  local up_args=(-d --remove-orphans)
  if needs_internal_network_recreate "$COMPOSE_FILE"; then
    info_l "检测到内部网络或 docker-socket-proxy 挂载需要迁移到固定网络 artex-internal，重建服务容器以重新挂载网络（数据卷保持不变）…" \
           "Detected internal network / docker-socket-proxy attachment drift; recreating service containers onto fixed artex-internal (data volumes preserved)..."
    up_args+=(--force-recreate)
  fi
  info_l "启动服务（${COMPOSE_FILE}）…" "Starting services (${COMPOSE_FILE})..."
  local ok_deploy=1
  if ! docker compose -f "$COMPOSE_FILE" up "${up_args[@]}" || ! wait_for_health "$COMPOSE_FILE"; then
    ok_deploy=0
  elif ! verify_sandbox_proxy_network "$COMPOSE_FILE"; then
    warn_l "检测到沙箱代理网络解析异常，尝试强制重建 docker-socket-proxy 与 artex 修复…" \
           "Detected sandbox proxy DNS/network mismatch; recreating docker-socket-proxy and artex to repair..."
    if ! docker compose -f "$COMPOSE_FILE" up -d --remove-orphans --force-recreate docker-socket-proxy artex \
      || ! wait_for_health "$COMPOSE_FILE" \
      || ! verify_sandbox_proxy_network "$COMPOSE_FILE"; then
      ok_deploy=0
    fi
  fi
  if [ "$ok_deploy" -ne 1 ]; then
    if [ -n "$snap_id" ] && [ -f "${DEPLOY_SNAP_DIR}/${snap_id}/meta.env" ]; then
      warn_l "正在自动回滚到操作前快照 ${snap_id}…" "Automatically rolling back to pre-upgrade snapshot ${snap_id}..."
      rollback_to_snapshot "$snap_id" 0
      die_l "已自动回滚到 ${snap_id}，请排查失败原因后重试" "Automatically rolled back to ${snap_id}; investigate the failure and retry"
    fi
    die_l "启动失败，请查看日志：docker compose -f ${COMPOSE_FILE} logs --tail=80 artex" \
          "Startup failed; check logs: docker compose -f ${COMPOSE_FILE} logs --tail=80 artex"
  fi
  cleanup_legacy_internal_networks
  apply_sandbox_firewall .env
}
