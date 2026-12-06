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

# 解析 BSD / macOS 的 ifconfig 与 netstat -rn -f inet 输出为 IPv4 CIDR / 主机地址。
list_bsd_used_cidrs(){
  if command -v ifconfig >/dev/null 2>&1; then
    ifconfig -a 2>/dev/null | awk '
      function hex_bits(h,    i, c, b) {
        h = tolower(h); sub(/^0x/, "", h); b = 0
        for (i = 1; i <= length(h); i++) {
          c = substr(h, i, 1)
          if (c == "f") b += 4; else if (c == "e") b += 3; else if (c == "c") b += 2; else if (c == "8") b += 1
        }
        return b
      }
      function dec_bits(m,    n, a, i, o, b) {
        n = split(m, a, "."); if (n != 4) return -1; b = 0
        for (i = 1; i <= 4; i++) {
          o = a[i] + 0
          if (o == 255) b += 8; else if (o == 254) b += 7; else if (o == 252) b += 6; else if (o == 248) b += 5
          else if (o == 240) b += 4; else if (o == 224) b += 3; else if (o == 192) b += 2; else if (o == 128) b += 1
        }
        return b
      }
      $1 == "inet" {
        ip = $2; bits = -1
        for (i = 3; i < NF; i++) {
          if ($i == "netmask") {
            nm = $(i + 1)
            if (nm ~ /^0[xX][0-9a-fA-F]+$/) bits = hex_bits(nm); else bits = dec_bits(nm)
            break
          }
        }
        if (bits >= 0 && bits <= 32) print ip "/" bits
      }
    '
  fi
  if command -v netstat >/dev/null 2>&1; then
    netstat -rn -f inet 2>/dev/null | awk '
      $1 ~ /^[0-9]+(\.[0-9]+){0,3}(\/[0-9]+)?$/ {
        dst = $1; bits = ""
        if (index(dst, "/") > 0) {
          bits = substr(dst, index(dst, "/") + 1)
          dst = substr(dst, 1, index(dst, "/") - 1)
        }
        n = split(dst, a, ".")
        if (bits == "") {
          if (n == 4) { print dst; next }
          bits = n * 8
        }
        while (n < 4) { dst = dst ".0"; n++ }
        print dst "/" bits
      }
    '
  fi
}

# 列出本机已占用的 IPv4 网段：网卡地址、路由表、已有 Docker 网络（排除沙箱网络自身）。
list_host_used_cidrs(){
  local exclude_net="${1:-}" id name subs s
  if command -v ip >/dev/null 2>&1 && ip -4 -o addr show >/dev/null 2>&1; then
    ip -4 -o addr show 2>/dev/null | awk '{print $4}'
    ip -4 route show table all 2>/dev/null | awk '
      $1 ~ /^(local|broadcast|unreachable|blackhole|prohibit|throw|multicast|anycast|nat)$/ { print $2; next }
      $1 != "default" { print $1 }'
  else
    list_bsd_used_cidrs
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

# ── Docker 守护进程环境与透明网关可用性检测 ──────────────────────────────
is_local_docker_host(){
  case "${DOCKER_HOST:-}" in
    ""|unix://*) return 0 ;;
    *) return 1 ;;
  esac
}

docker_daemon_ostype(){
  command -v docker >/dev/null 2>&1 || return 0
  docker info --format '{{.OSType}}' 2>/dev/null | tr '[:upper:]' '[:lower:]' | tr -d ' \t\r\n' || true
}

docker_daemon_os(){
  command -v docker >/dev/null 2>&1 || return 0
  docker info --format '{{.OperatingSystem}}' 2>/dev/null | sed 's/^[[:space:]]*//;s/[[:space:]]*$//' || true
}

is_transparent_enabled(){
  local file="${1:-.env}" raw
  raw="$(printf '%s' "$(env_get ARTEX_SANDBOX_TRANSPARENT "$file")" | tr '[:upper:]' '[:lower:]')"
  case "$raw" in
    0|false|no|off) return 1 ;;
    *) return 0 ;;
  esac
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

prepare_env_for_docker(){
  local tag="${1:-}" file="${2:-.env}" daemon_os
  init_base_env "$file"
  unpin_rollback_env "$file"
  env_ensure ARTEX_IMAGE "ruoji6/artex" "$file"
  env_ensure ARTEX_GATEWAY_IMAGE "ruoji6/artex-gateway" "$file"
  env_ensure ARTEX_SANDBOX_IMAGE "ruoji6/artex-sandbox:latest" "$file"
  env_set ARTEX_SANDBOX_MODE "docker" "$file"
  # 若上次因缺少 /dev/net/tun 或宿主机网桥被脚本自动降级，重新评估当前运行环境。
  if [ "$(env_get ARTEX_GATEWAY_AUTO_DISABLED "$file")" = "1" ]; then
    env_set ARTEX_SANDBOX_TRANSPARENT "true" "$file"
    env_set ARTEX_GATEWAY_AUTO_DISABLED "0" "$file"
  else
    env_ensure ARTEX_SANDBOX_TRANSPARENT "true" "$file"
  fi
  if [ "$(uname -s)" = "Linux" ] && is_local_docker_host && [ ! -e /dev/net/tun ] && is_transparent_enabled "$file"; then
    env_set ARTEX_SANDBOX_TRANSPARENT "false" "$file"
    env_set ARTEX_GATEWAY_AUTO_DISABLED "1" "$file"
  fi
  daemon_os="$(docker_daemon_os)"
  case "$daemon_os" in
    *"Docker Desktop"*)
      # Docker Desktop 的 Linux VM 默认不在 VM 127.0.0.1 上暴露已发布端口，改经 host.docker.internal 访问主控与抓包代理。
      env_ensure ARTEX_GATEWAY_CONTROL_URL "http://host.docker.internal:8787" "$file"
      env_ensure ARTEX_GATEWAY_MITM_ADDR "host.docker.internal:8788" "$file"
      ;;
  esac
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

  if [ -n "$tag" ]; then
    local norm
    norm="$(normalize_tag "$tag")"
    env_set ARTEX_TAG "$norm" "$file"
    ok_l "已将 ARTEX_TAG 设为 ${norm}" "Set ARTEX_TAG=${norm}"
  else
    local cur_tag
    cur_tag="$(env_get ARTEX_TAG "$file")"
    case "$cur_tag" in
      ""|standalone|*-standalone)
        env_set ARTEX_TAG "$(normalize_tag "$cur_tag")" "$file"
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

# Docker 部署环境预检（容器内核类型、Linux VM 兼容模式与 /dev/net/tun 检测）
preflight_docker(){
  local os_name daemon_ostype daemon_os
  os_name="$(uname -s)"
  daemon_ostype="$(docker_daemon_ostype)"
  daemon_os="$(docker_daemon_os)"

  if [ -n "$daemon_ostype" ] && [ "$daemon_ostype" != "linux" ]; then
    die_l "检测到当前 Docker 容器模式为 ${daemon_ostype}（非 Linux 容器）。请先将 Docker 切换为 Linux 容器模式后重试。" \
          "Detected Docker container OS '${daemon_ostype}' (non-Linux). Switch Docker to Linux containers and retry."
  fi

  if [ "$os_name" != "Linux" ]; then
    case "$daemon_os" in
      *"Docker Desktop"*)
        info_l "检测到宿主机为 ${os_name}（${daemon_os} Linux VM）：已启用跨平台兼容模式（自动适配 host.docker.internal 网关通信与 VM 网络栈检测）" \
               "Detected ${os_name} host (${daemon_os} Linux VM): cross-platform mode enabled (auto-configuring host.docker.internal gateway endpoint and VM network stack check)"
        ;;
      *)
        ok_l "检测到宿主机为 ${os_name}，Docker 运行于 Linux 容器环境（${daemon_os:-Linux VM}），透明网关将在 Linux VM 网络栈内运行" \
             "Detected ${os_name} host with Linux Docker runtime (${daemon_os:-Linux VM}); transparent gateway will run inside the Linux VM network stack"
        ;;
    esac
    return 0
  fi

  if is_local_docker_host && [ ! -e /dev/net/tun ]; then
    warn_l "宿主机未发现 /dev/net/tun：将自动回退为显式代理沙箱模式（跳过 artex-gateway，保留容器隔离与 HTTP/HTTPS 抓包代理）。如需全流量透明网关，请加载内核 tun 模块。" \
           "/dev/net/tun not found on host: falling back to explicit-proxy sandbox mode (skipping artex-gateway while keeping container isolation and HTTP/HTTPS MITM proxy). Load the tun kernel module for full transparent gateway."
  fi
}

# 在目标 Docker 守护进程的 host 网络命名空间内探测透明网关所需能力（/dev/net/tun 与宿主机网桥可见性）。
probe_gateway_support(){
  local file="${1:-.env}" gw_repo gw_tag gw_img daemon_os require_bridge=0
  if [ "$(uname -s)" = "Linux" ] && is_local_docker_host && [ ! -e /dev/net/tun ]; then
    return 1
  fi
  gw_repo="$(env_get ARTEX_GATEWAY_IMAGE "$file")"; [ -n "$gw_repo" ] || gw_repo="ruoji6/artex-gateway"
  gw_tag="$(env_get ARTEX_TAG "$file")"; [ -n "$gw_tag" ] || gw_tag="latest"
  gw_img="${gw_repo}:${gw_tag}"
  if ! docker image inspect "$gw_img" >/dev/null 2>&1; then
    return 0
  fi
  daemon_os="$(docker_daemon_os)"
  case "$daemon_os" in
    *"Docker Desktop"*) require_bridge=1 ;;
  esac
  # Docker Desktop 开启 L4 "Enable host networking" 或 ECI 时，--network host 无法看到宿主机 docker0/br-* 网桥或无法挂载 /dev/net/tun。
  if ! docker run --rm --network host --cap-add NET_ADMIN --device /dev/net/tun:/dev/net/tun \
    --entrypoint sh "$gw_img" -c '
      [ -c /dev/net/tun ] || exit 1
      if [ "'"$require_bridge"'" = "1" ]; then
        for d in /sys/class/net/*/bridge; do
          [ -d "$d" ] && exit 0
        done
        exit 2
      fi
      exit 0
    ' >/dev/null 2>&1; then
    return 1
  fi
  return 0
}

configure_gateway_runtime(){
  local file="${1:-.env}"
  is_transparent_enabled "$file" || return 0
  if ! probe_gateway_support "$file"; then
    warn_l "当前 Docker 运行时无法在 host 网络命名空间访问 /dev/net/tun 或宿主机网桥（如 Docker Desktop 开启了 Enable host networking / ECI，或内核未启用 tun），已自动回退为显式代理沙箱模式（跳过 artex-gateway，保留独立沙箱隔离与 HTTP/HTTPS 抓包代理）" \
           "Current Docker runtime cannot access /dev/net/tun or host bridges in host network mode (e.g. Docker Desktop 'Enable host networking' / ECI enabled, or missing tun module); falling back to explicit-proxy sandbox mode (skipping artex-gateway while keeping sandbox isolation and HTTP/HTTPS MITM proxy)"
    env_set ARTEX_SANDBOX_TRANSPARENT "false" "$file"
    env_set ARTEX_GATEWAY_AUTO_DISABLED "1" "$file"
  fi
}

compose_up_services(){
  local file="${1:-$COMPOSE_FILE}" no_build="${2:-}"
  if is_transparent_enabled .env; then
    if [ "$no_build" = "--no-build" ]; then
      docker compose -f "$file" up -d --remove-orphans --no-build
    else
      docker compose -f "$file" up -d --remove-orphans
    fi
  else
    docker compose -f "$file" rm -sf artex-gateway >/dev/null 2>&1 || true
    if [ "$no_build" = "--no-build" ]; then
      docker compose -f "$file" up -d --remove-orphans --no-build postgres docker-socket-proxy artex
    else
      docker compose -f "$file" up -d --remove-orphans postgres docker-socket-proxy artex
    fi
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

  # 兜底清理可能残留的 Linux 宿主机路由/iptables 规则（如网关曾被强制 kill）。
  if [ "$(uname -s)" = "Linux" ] && [ -x scripts/artex-sandbox-firewall.sh ]; then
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

# ── 服务健康检查 ─────────────────────────────────────────────────────────
wait_for_health(){
  local compose_file="$1" timeout_s="${2:-$HEALTH_CHECK_TIMEOUT}" url="${3:-$HEALTH_CHECK_URL}"
  local elapsed=0 cid="" state=""
  if [ "${ARTEX_SKIP_HEALTH:-0}" = "1" ]; then
    return 0
  fi
  info_l "等待服务就绪（${url}，超时 ${timeout_s}s）…" "Waiting for service readiness (${url}, timeout ${timeout_s}s)..."
  while [ "$elapsed" -lt "$timeout_s" ]; do
    if command -v curl >/dev/null 2>&1 && curl -fsS --max-time 3 "$url" >/dev/null 2>&1; then
      ok_l "健康检查通过：${url}" "Health check passed: ${url}"
      return 0
    fi
    cid="$(find_service_cid artex "$compose_file")"
    if [ -n "$cid" ]; then
      state="$(docker inspect --format '{{.State.Status}}' "$cid" 2>/dev/null || true)"
      if [ "$state" = "exited" ] || [ "$state" = "dead" ]; then
        warn_l "artex 容器异常退出（state=${state}）" "artex container exited unexpectedly (state=${state})"
        return 1
      fi
    fi
    sleep 2
    elapsed=$((elapsed + 2))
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
  local ts snap_id snap_dir artex_cid gw_cid pg_cid
  local artex_ref="" artex_id="" artex_rb=""
  local gw_ref="" gw_id="" gw_rb=""
  local sbx_ref="" sbx_id="" sbx_rb=""
  local has_pg_dump="0"

  umask 077
  mkdir -p "$DEPLOY_SNAP_DIR"
  ts="$(date +%Y%m%d-%H%M%S)"
  snap_id="${ts}-${reason}"
  snap_dir="${DEPLOY_SNAP_DIR}/${snap_id}"
  mkdir -p "$snap_dir"

  [ -f .env ] && cp .env "${snap_dir}/dot.env"
  [ -f "$COMPOSE_FILE" ] && cp "$COMPOSE_FILE" "${snap_dir}/docker-compose.yml"

  if command -v docker >/dev/null 2>&1; then
    artex_cid="$(find_service_cid artex)"
    if [ -n "$artex_cid" ]; then
      artex_ref="$(docker inspect --format '{{.Config.Image}}' "$artex_cid" 2>/dev/null || true)"
      artex_id="$(docker inspect --format '{{.Image}}' "$artex_cid" 2>/dev/null || true)"
      if snapshot_tag_image "$artex_id" "artex-rollback/artex:${snap_id}"; then
        artex_rb="artex-rollback/artex:${snap_id}"
      fi
    fi

    gw_cid="$(find_service_cid artex-gateway "$COMPOSE_FILE")"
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
      pg_cid="$(find_service_cid postgres)"
      if [ -n "$pg_cid" ] && [ "$(docker inspect --format '{{.State.Running}}' "$pg_cid" 2>/dev/null || true)" = "true" ]; then
        local pg_user pg_db
        pg_user="$(env_get POSTGRES_USER .env)"; [ -n "$pg_user" ] || pg_user="artex"
        pg_db="$(env_get POSTGRES_DB .env)"; [ -n "$pg_db" ] || pg_db="artex"
        if docker exec "$pg_cid" pg_dump -U "$pg_user" -d "$pg_db" 2>/dev/null | gzip > "${snap_dir}/postgres.sql.gz"; then
          if [ -s "${snap_dir}/postgres.sql.gz" ]; then
            has_pg_dump="1"
          else
            rm -f "${snap_dir}/postgres.sql.gz"
          fi
        else
          rm -f "${snap_dir}/postgres.sql.gz"
        fi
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
  elif is_snapshot_tag "$cur_tag" && is_transparent_enabled .env; then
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
  restore_snapshot_images "$meta"

  if [ "$restore_db" = "1" ]; then
    docker compose -f "$COMPOSE_FILE" up -d postgres
    restore_postgres_dump "${snap_dir}/postgres.sql.gz" "$COMPOSE_FILE"
  fi

  info_l "启动服务（${COMPOSE_FILE} --remove-orphans）…" "Starting services (${COMPOSE_FILE} --remove-orphans)..."
  # 回滚只使用本机已有镜像，不在部署目录里尝试构建（非 git 部署没有 Dockerfile）。
  compose_up_services "$COMPOSE_FILE" --no-build

  if wait_for_health "$COMPOSE_FILE"; then
    ok_l "回滚完成 → http://localhost:8787" "Rollback complete -> http://localhost:8787"
  else
    die_l "回滚后健康检查未通过，请执行 docker compose -f ${COMPOSE_FILE} logs --tail=80 artex 排查" \
          "Health check failed after rollback; check logs: docker compose -f ${COMPOSE_FILE} logs --tail=80 artex"
  fi
}

# ── 拉取并启动服务 ───────────────────────────────────────────────────────
pull_docker_images(){
  local sbx_img
  if [ "${ARTEX_SKIP_PULL:-0}" = "1" ]; then
    info_l "已跳过镜像拉取（ARTEX_SKIP_PULL=1）" "Skipped image pull (ARTEX_SKIP_PULL=1)"
    return 0
  fi
  if is_transparent_enabled .env; then
    info_l "拉取镜像（artex / artex-gateway / docker-socket-proxy / postgres）…" \
           "Pulling images (artex / artex-gateway / docker-socket-proxy / postgres)..."
    docker compose -f "$COMPOSE_FILE" pull
  else
    info_l "拉取镜像（artex / docker-socket-proxy / postgres）…" \
           "Pulling images (artex / docker-socket-proxy / postgres)..."
    docker compose -f "$COMPOSE_FILE" pull postgres docker-socket-proxy artex
  fi
  sbx_img="$(env_get ARTEX_SANDBOX_IMAGE .env)"
  [ -n "$sbx_img" ] || sbx_img="ruoji6/artex-sandbox:latest"
  info_l "拉取沙箱执行镜像（${sbx_img}）…" "Pulling sandbox worker image (${sbx_img})..."
  docker pull "$sbx_img"
}

deploy_with_rollback(){
  local snap_id="${1:-}"

  pull_docker_images
  configure_gateway_runtime .env
  info_l "启动服务（${COMPOSE_FILE}）…" "Starting services (${COMPOSE_FILE})..."
  if ! compose_up_services "$COMPOSE_FILE" || ! wait_for_health "$COMPOSE_FILE"; then
    warn_l "新版本启动或健康检查失败！" "New version failed to start or pass health check!"
    if [ -n "$snap_id" ] && [ -f "${DEPLOY_SNAP_DIR}/${snap_id}/meta.env" ]; then
      warn_l "正在自动回滚到操作前快照 ${snap_id}…" "Automatically rolling back to pre-upgrade snapshot ${snap_id}..."
      rollback_to_snapshot "$snap_id" 0
      die_l "已自动回滚到 ${snap_id}，请排查失败原因后重试" "Automatically rolled back to ${snap_id}; investigate the failure and retry"
    fi
    die_l "启动失败，请查看日志：docker compose -f ${COMPOSE_FILE} logs --tail=80 artex" \
          "Startup failed; check logs: docker compose -f ${COMPOSE_FILE} logs --tail=80 artex"
  fi
}
