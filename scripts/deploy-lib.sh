#!/usr/bin/env bash
# ARTEX 双版本部署（单容器版 standalone / 沙箱隔离版 sandbox）、平滑迁移与安全回滚公共库。
# 由 install.sh 与 update.sh 加载，兼容 macOS Bash 3.2 与 Linux Bash 4/5。

DEPLOY_STATE_DIR="${ARTEX_DEPLOY_STATE_DIR:-.artex-deploy}"
DEPLOY_SNAP_DIR="${DEPLOY_STATE_DIR}/snapshots"
DEPLOY_MAX_SNAPSHOTS="${ARTEX_DEPLOY_MAX_SNAPSHOTS:-10}"
COMPOSE_SANDBOX_FILE="${ARTEX_COMPOSE_SANDBOX_FILE:-docker-compose.yml}"
COMPOSE_STANDALONE_FILE="${ARTEX_COMPOSE_STANDALONE_FILE:-docker-compose.standalone.yml}"
HEALTH_CHECK_URL="${ARTEX_HEALTH_URL:-http://127.0.0.1:8787/api/health}"
HEALTH_CHECK_TIMEOUT="${ARTEX_HEALTH_TIMEOUT:-60}"

info(){ printf '\033[36m[*]\033[0m %s\n' "$*"; }
ok(){   printf '\033[32m[+]\033[0m %s\n' "$*"; }
warn(){ printf '\033[33m[!]\033[0m %s\n' "$*" >&2; }
die(){  printf '\033[31m[x]\033[0m %s\n' "$*" >&2; exit 1; }
ask(){
  local p="$1" d="${2:-}" a=""
  if [ "${ARTEX_NONINTERACTIVE:-0}" = "1" ]; then
    echo "$d"
    return 0
  fi
  read -rp "$p${d:+ [$d]}: " a
  echo "${a:-$d}"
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

# ── 版本标签与部署形态工具函数 ──────────────────────────────────────────
compose_file_for_edition(){
  case "${1:-}" in
    standalone) echo "$COMPOSE_STANDALONE_FILE" ;;
    sandbox)    echo "$COMPOSE_SANDBOX_FILE" ;;
    *)          die "未知部署形态：${1:-<空>}（仅支持 sandbox / standalone）" ;;
  esac
}

edition_label(){
  case "${1:-}" in
    standalone) echo "单容器版 (standalone)" ;;
    sandbox)    echo "沙箱隔离版 (sandbox)" ;;
    *)          echo "未部署 (none)" ;;
  esac
}

# v0.3.32 及之前的正式版没有 *-standalone 独立标签，原 tag 本身就是单容器镜像；
# 之后的新版单容器镜像使用 <tag>-standalone（或 latest -> standalone）。
is_legacy_presplit_tag(){
  local t="${1#v}" maj min pat
  case "$t" in
    *[!0-9.]*) return 1 ;;
  esac
  IFS='.' read -r maj min pat <<EOF
$t
EOF
  [ -n "${maj:-}" ] && [ -n "${min:-}" ] && [ -n "${pat:-}" ] || return 1
  if [ "$maj" -eq 0 ] && [ "$min" -lt 3 ]; then
    return 0
  fi
  if [ "$maj" -eq 0 ] && [ "$min" -eq 3 ] && [ "$pat" -le 32 ]; then
    return 0
  fi
  return 1
}

normalize_standalone_tag(){
  local tag="${1:-}"
  if [ -z "$tag" ] || [ "$tag" = "latest" ] || [ "$tag" = "standalone" ]; then
    echo "standalone"
    return 0
  fi
  case "$tag" in
    *-standalone)
      echo "$tag"
      return 0
      ;;
  esac
  if [ "${ARTEX_RAW_TAG:-0}" = "1" ]; then
    echo "$tag"
    return 0
  fi
  if is_legacy_presplit_tag "$tag"; then
    echo "$tag"
    return 0
  fi
  case "$tag" in
    v[0-9]*.[0-9]*.[0-9]*)
      echo "${tag}-standalone"
      ;;
    *)
      echo "$tag"
      ;;
  esac
}

normalize_sandbox_tag(){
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

# 从指定 compose 文件或两种 compose 文件中查找服务容器 ID。
find_service_cid(){
  local svc="$1" file="${2:-}" cid="" f
  if [ -n "$file" ] && [ -f "$file" ]; then
    cid="$(docker compose -f "$file" ps -a -q "$svc" 2>/dev/null | head -n 1 || true)"
    [ -n "$cid" ] && { echo "$cid"; return 0; }
  fi
  for f in "$COMPOSE_SANDBOX_FILE" "$COMPOSE_STANDALONE_FILE"; do
    [ -f "$f" ] || continue
    cid="$(docker compose -f "$f" ps -a -q "$svc" 2>/dev/null | head -n 1 || true)"
    [ -n "$cid" ] && { echo "$cid"; return 0; }
  done
  return 0
}

# 自动识别当前目录的已部署形态：sandbox / standalone / none
detect_current_edition(){
  local env_file="${1:-.env}" cid="" gw_cid="" proxy_cid="" sbx_mode=""
  if command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then
    gw_cid="$(find_service_cid artex-gateway "$COMPOSE_SANDBOX_FILE")"
    proxy_cid="$(find_service_cid docker-socket-proxy "$COMPOSE_SANDBOX_FILE")"
    if [ -n "$gw_cid" ] || [ -n "$proxy_cid" ]; then
      echo "sandbox"
      return 0
    fi
    cid="$(find_service_cid artex)"
    if [ -n "$cid" ]; then
      sbx_mode="$(docker inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "$cid" 2>/dev/null \
        | awk -F= '$1=="ARTEX_SANDBOX_MODE"{print $2; exit}' || true)"
      case "$sbx_mode" in
        docker) echo "sandbox"; return 0 ;;
        local)  echo "standalone"; return 0 ;;
      esac
    fi
  fi

  if [ -f "$env_file" ]; then
    local ed
    ed="$(env_get ARTEX_DEPLOY_EDITION "$env_file")"
    if [ "$ed" = "sandbox" ] || [ "$ed" = "standalone" ]; then
      echo "$ed"
      return 0
    fi
    local mode host_dir
    mode="$(env_get ARTEX_SANDBOX_MODE "$env_file")"
    host_dir="$(env_get ARTEX_HOST_DATA_DIR "$env_file")"
    if [ "$mode" = "docker" ] && [ -n "$host_dir" ] && [ "$host_dir" != "/path/to/ARTEX/data" ]; then
      echo "sandbox"
      return 0
    fi
    # 兼容旧版 .env（不含 ARTEX_DEPLOY_EDITION / ARTEX_HOST_DATA_DIR）
    echo "standalone"
    return 0
  fi

  echo "none"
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
    pw="$(ask 'Postgres 密码（回车随机生成）' "$(rand 24)")"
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
# ./update.sh --upgrade 或迁移时不会尝试向 Docker Hub 拉取本地 artex-rollback/* 标签。
unpin_rollback_env(){
  local edition="$1" file="${2:-.env}" cur up
  cur="$(env_get ARTEX_IMAGE "$file")"
  if is_rollback_image_ref "$cur"; then
    up="$(env_get ARTEX_UPSTREAM_IMAGE "$file")"
    env_set ARTEX_IMAGE "${up:-ruoji6/artex}" "$file"
  fi
  cur="$(env_get ARTEX_STANDALONE_IMAGE "$file")"
  if is_rollback_image_ref "$cur"; then
    up="$(env_get ARTEX_UPSTREAM_STANDALONE_IMAGE "$file")"
    env_set ARTEX_STANDALONE_IMAGE "${up:-ruoji6/artex}" "$file"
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
  if [ "$edition" = "sandbox" ]; then
    cur="$(env_get ARTEX_TAG "$file")"
    if is_snapshot_tag "$cur"; then
      up="$(env_get ARTEX_UPSTREAM_TAG "$file")"
      env_set ARTEX_TAG "${up:-latest}" "$file"
    fi
  else
    cur="$(env_get ARTEX_STANDALONE_TAG "$file")"
    if is_snapshot_tag "$cur"; then
      up="$(env_get ARTEX_UPSTREAM_STANDALONE_TAG "$file")"
      env_set ARTEX_STANDALONE_TAG "${up:-standalone}" "$file"
    fi
  fi
}

prepare_env_for_sandbox(){
  local tag="${1:-}" file="${2:-.env}"
  init_base_env "$file"
  unpin_rollback_env "sandbox" "$file"
  env_set ARTEX_DEPLOY_EDITION "sandbox" "$file"
  env_ensure ARTEX_IMAGE "ruoji6/artex" "$file"
  env_ensure ARTEX_GATEWAY_IMAGE "ruoji6/artex-gateway" "$file"
  env_ensure ARTEX_SANDBOX_IMAGE "ruoji6/artex-sandbox:latest" "$file"
  env_set ARTEX_SANDBOX_MODE "docker" "$file"
  env_ensure ARTEX_SANDBOX_TRANSPARENT "true" "$file"
  env_ensure ARTEX_SANDBOX_ALLOW_NET_RAW "true" "$file"

  local cur_data abs_data
  cur_data="$(env_get ARTEX_HOST_DATA_DIR "$file")"
  abs_data="$(pwd)/data"
  if [ -z "$cur_data" ] || [ "$cur_data" = "/path/to/ARTEX/data" ]; then
    env_set ARTEX_HOST_DATA_DIR "$abs_data" "$file"
    ok "已设置 ARTEX_HOST_DATA_DIR=${abs_data}"
  fi

  local cur_tok
  cur_tok="$(env_get ARTEX_GATEWAY_TOKEN "$file")"
  if [ -z "$cur_tok" ]; then
    env_set ARTEX_GATEWAY_TOKEN "$(rand 32)" "$file"
    ok "已自动生成 ARTEX_GATEWAY_TOKEN"
  fi

  if [ -n "$tag" ]; then
    local norm
    norm="$(normalize_sandbox_tag "$tag")"
    env_set ARTEX_TAG "$norm" "$file"
    ok "已将沙箱版 ARTEX_TAG 设为 ${norm}"
  else
    local cur_tag
    cur_tag="$(env_get ARTEX_TAG "$file")"
    case "$cur_tag" in
      ""|standalone|*-standalone)
        env_set ARTEX_TAG "$(normalize_sandbox_tag "$cur_tag")" "$file"
        ;;
    esac
  fi
}

prepare_env_for_standalone(){
  local tag="${1:-}" file="${2:-.env}"
  init_base_env "$file"
  unpin_rollback_env "standalone" "$file"
  env_set ARTEX_DEPLOY_EDITION "standalone" "$file"
  env_ensure ARTEX_IMAGE "ruoji6/artex" "$file"
  env_set ARTEX_SANDBOX_MODE "local" "$file"

  if [ -n "$tag" ]; then
    local norm
    norm="$(normalize_standalone_tag "$tag")"
    env_set ARTEX_STANDALONE_TAG "$norm" "$file"
    ok "已将单容器版 ARTEX_STANDALONE_TAG 设为 ${norm}"
  else
    env_ensure ARTEX_STANDALONE_TAG "standalone" "$file"
  fi
}

# 单容器版（root 运行）迁移到沙箱隔离版（uid 1000）时，为既有工作区补足非 root 写权限。
# 严格跳过符号链接，防止符号链接越界修改宿主机文件。
prepare_migrated_workspaces(){
  local data_dir="${1:-./data}" d use_sudo=0
  if [ "$(id -u)" -ne 0 ] && command -v sudo >/dev/null 2>&1 && sudo -n true 2>/dev/null; then
    use_sudo=1
  fi
  for d in "${data_dir}/tasks" "${data_dir}/sessions" "${data_dir}/ephemeral"; do
    [ -d "$d" ] || continue
    info "校准迁移目录写权限（跳过符号链接）：${d}"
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

# 沙箱隔离版环境预检（Linux /dev/net/tun 等）
preflight_sandbox(){
  local os_name
  os_name="$(uname -s)"
  if [ "$os_name" != "Linux" ]; then
    warn "检测到当前宿主机为 ${os_name}（非 Linux）。沙箱透明网关（artex-gateway）需要 Linux 宿主机网络栈与 /dev/net/tun。"
    warn "若在 macOS / Windows Docker Desktop 上运行，建议使用「单容器版 (standalone)」。"
    if [ "${ARTEX_NONINTERACTIVE:-0}" != "1" ]; then
      [ "$(ask '仍继续部署沙箱隔离版? (y/n)' n)" = "y" ] || die "已取消，可改选单容器版 (standalone)"
    fi
    return 0
  fi
  if [ ! -e /dev/net/tun ]; then
    warn "宿主机未发现 /dev/net/tun：artex-gateway 启动时可能无法开启 TUN 模式（请确认内核加载 tun 模块或改用单容器版）。"
  fi
}

# ── 运行态管理：停止沙箱容器、透明网关与清理宿主机规则 ──────────────────
stop_sandbox_runtime(){
  local sbx_cids=""
  if command -v docker >/dev/null 2>&1; then
    sbx_cids="$(docker ps -q --filter "label=artex.sandbox.managed=true" 2>/dev/null || true)"
    if [ -n "$sbx_cids" ]; then
      info "停止运行中的沙箱任务/会话容器…"
      # shellcheck disable=SC2086
      docker stop -t 10 $sbx_cids >/dev/null 2>&1 || true
    fi
    if [ -f "$COMPOSE_SANDBOX_FILE" ]; then
      local gw_cid
      gw_cid="$(find_service_cid artex-gateway "$COMPOSE_SANDBOX_FILE")"
      if [ -n "$gw_cid" ]; then
        info "优雅停止透明代理网关 artex-gateway（自动清理 TUN 与 iptables 规则）…"
        docker compose -f "$COMPOSE_SANDBOX_FILE" stop -t 15 artex-gateway >/dev/null 2>&1 || true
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
      warn "检测到宿主机残留 artex-tun0 / 策略路由，如需清理请执行：sudo ./scripts/artex-sandbox-firewall.sh --cleanup"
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
  info "等待服务就绪（${url}，超时 ${timeout_s}s）…"
  while [ "$elapsed" -lt "$timeout_s" ]; do
    if command -v curl >/dev/null 2>&1 && curl -fsS --max-time 3 "$url" >/dev/null 2>&1; then
      ok "健康检查通过：${url}"
      return 0
    fi
    cid="$(find_service_cid artex "$compose_file")"
    if [ -n "$cid" ]; then
      state="$(docker inspect --format '{{.State.Status}}' "$cid" 2>/dev/null || true)"
      if [ "$state" = "exited" ] || [ "$state" = "dead" ]; then
        warn "artex 容器异常退出（state=${state}）"
        return 1
      fi
    fi
    sleep 2
    elapsed=$((elapsed + 2))
  done
  warn "等待 ${url} 就绪超时（${timeout_s}s）"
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

# 记录当前部署状态（.env、运行镜像精确 ID + 固定回滚标签、部署形态、PG 逻辑备份）
# 仅向 stdout 输出 snapshot ID，便于调用方捕获。
create_deploy_snapshot(){
  local reason="${1:-upgrade}" skip_db="${2:-0}"
  local ts snap_id snap_dir edition artex_cid gw_cid pg_cid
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

  edition="$(detect_current_edition .env)"
  [ -f .env ] && cp .env "${snap_dir}/dot.env"

  if command -v docker >/dev/null 2>&1; then
    artex_cid="$(find_service_cid artex)"
    if [ -n "$artex_cid" ]; then
      artex_ref="$(docker inspect --format '{{.Config.Image}}' "$artex_cid" 2>/dev/null || true)"
      artex_id="$(docker inspect --format '{{.Image}}' "$artex_cid" 2>/dev/null || true)"
      if snapshot_tag_image "$artex_id" "artex-rollback/artex:${snap_id}"; then
        artex_rb="artex-rollback/artex:${snap_id}"
      fi
    fi

    gw_cid="$(find_service_cid artex-gateway "$COMPOSE_SANDBOX_FILE")"
    if [ -n "$gw_cid" ]; then
      gw_ref="$(docker inspect --format '{{.Config.Image}}' "$gw_cid" 2>/dev/null || true)"
      gw_id="$(docker inspect --format '{{.Image}}' "$gw_cid" 2>/dev/null || true)"
      if snapshot_tag_image "$gw_id" "artex-rollback/gateway:${snap_id}"; then
        gw_rb="artex-rollback/gateway:${snap_id}"
      fi
    fi

    sbx_ref="$(env_get ARTEX_SANDBOX_IMAGE .env)"
    [ -n "$sbx_ref" ] || sbx_ref="ruoji6/artex-sandbox:latest"
    if [ "$edition" = "sandbox" ] && docker image inspect "$sbx_ref" >/dev/null 2>&1; then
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
SNAP_EDITION=${edition}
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
    info "暂无部署快照（升级或迁移前会自动生成）"
    return 0
  fi
  local found=0 dir snap_id ed img pg reason
  for dir in $(ls -1dt "${DEPLOY_SNAP_DIR}"/*/ 2>/dev/null || true); do
    [ -f "${dir}/meta.env" ] || continue
    found=1
    snap_id="$(env_get SNAP_ID "${dir}/meta.env")"
    ed="$(env_get SNAP_EDITION "${dir}/meta.env")"
    img="$(env_get ARTEX_IMAGE_REF "${dir}/meta.env")"
    pg="$(env_get HAS_PG_DUMP "${dir}/meta.env")"
    reason="$(env_get SNAP_REASON "${dir}/meta.env")"
    printf '  - %s  [形态: %s]  [镜像: %s]  [DB备份: %s]  [来源: %s]\n' \
      "$snap_id" "${ed:-unknown}" "${img:-unknown}" "$([ "$pg" = "1" ] && echo "有" || echo "无")" "${reason:-?}"
  done
  if [ "$found" -eq 0 ]; then
    info "暂无部署快照"
  fi
}

# 将快照中的本地回滚镜像还原到对应目标标签，确保即便 :latest 已被覆盖或离线也能 100% 精准回滚。
restore_snapshot_images(){
  local meta="$1" edition="$2"
  local artex_rb artex_ref gw_rb gw_ref sbx_rb sbx_ref
  artex_rb="$(env_get ARTEX_ROLLBACK_TAG "$meta")"
  artex_ref="$(env_get ARTEX_IMAGE_REF "$meta")"
  gw_rb="$(env_get GATEWAY_ROLLBACK_TAG "$meta")"
  gw_ref="$(env_get GATEWAY_IMAGE_REF "$meta")"
  sbx_rb="$(env_get SANDBOX_ROLLBACK_TAG "$meta")"
  sbx_ref="$(env_get SANDBOX_IMAGE_REF "$meta")"

  # 先保存非回滚上游仓库与标签，确保回滚后再次执行 ./update.sh --upgrade 能正确切回上游镜像。
  local orig_img orig_tag orig_simg orig_stag orig_gw orig_sbx
  orig_img="$(env_get ARTEX_IMAGE .env)"
  orig_tag="$(env_get ARTEX_TAG .env)"
  orig_simg="$(env_get ARTEX_STANDALONE_IMAGE .env)"
  orig_stag="$(env_get ARTEX_STANDALONE_TAG .env)"
  orig_gw="$(env_get ARTEX_GATEWAY_IMAGE .env)"
  orig_sbx="$(env_get ARTEX_SANDBOX_IMAGE .env)"
  if [ -n "$orig_img" ] && ! is_rollback_image_ref "$orig_img"; then
    env_set ARTEX_UPSTREAM_IMAGE "$orig_img" .env
  fi
  if [ -n "$orig_tag" ] && ! is_snapshot_tag "$orig_tag"; then
    env_set ARTEX_UPSTREAM_TAG "$orig_tag" .env
  fi
  if [ -n "$orig_simg" ] && ! is_rollback_image_ref "$orig_simg"; then
    env_set ARTEX_UPSTREAM_STANDALONE_IMAGE "$orig_simg" .env
  fi
  if [ -n "$orig_stag" ] && ! is_snapshot_tag "$orig_stag"; then
    env_set ARTEX_UPSTREAM_STANDALONE_TAG "$orig_stag" .env
  fi
  if [ -n "$orig_gw" ] && ! is_rollback_image_ref "$orig_gw"; then
    env_set ARTEX_UPSTREAM_GATEWAY_IMAGE "$orig_gw" .env
  fi
  if [ -n "$orig_sbx" ] && ! is_rollback_image_ref "$orig_sbx"; then
    env_set ARTEX_UPSTREAM_SANDBOX_IMAGE "$orig_sbx" .env
  fi

  if [ -n "$artex_rb" ] && docker image inspect "$artex_rb" >/dev/null 2>&1; then
    if [ "$edition" = "standalone" ]; then
      # 直接指向独立回滚 repo:tag，彻底规避旧版 .env 使用 :latest / :v0.3.32 导致的标签漂移。
      env_set ARTEX_STANDALONE_IMAGE "${artex_rb%:*}" .env
      env_set ARTEX_STANDALONE_TAG "${artex_rb##*:}" .env
    else
      if [ -n "$artex_ref" ] && ! is_rollback_image_ref "$artex_ref"; then
        docker tag "$artex_rb" "$artex_ref" >/dev/null 2>&1 || true
      fi
      env_set ARTEX_IMAGE "${artex_rb%:*}" .env
      env_set ARTEX_TAG "${artex_rb##*:}" .env
    fi
    ok "已绑定本地精确回滚镜像：${artex_rb}（原镜像：${artex_ref:-unknown}）"
  elif [ "$edition" = "standalone" ] && [ -n "$artex_ref" ]; then
    # 本地镜像已被 prune 时，用快照记录的精确 repo:tag 拉取还原（支持回滚到 v0.3.32 等历史版本）。
    local repo="${artex_ref%:*}" tag="${artex_ref##*:}"
    if [ "$repo" != "$artex_ref" ] && [ -n "$tag" ]; then
      env_set ARTEX_STANDALONE_IMAGE "$repo" .env
      env_set ARTEX_STANDALONE_TAG "$tag" .env
    fi
  fi

  if [ "$edition" = "sandbox" ]; then
    if [ -n "$gw_rb" ] && docker image inspect "$gw_rb" >/dev/null 2>&1; then
      if [ -n "$gw_ref" ] && ! is_rollback_image_ref "$gw_ref"; then
        docker tag "$gw_rb" "$gw_ref" >/dev/null 2>&1 || true
      fi
      env_set ARTEX_GATEWAY_IMAGE "${gw_rb%:*}" .env
      # artex-rollback/artex 与 artex-rollback/gateway 共享同一个 :<snap_id> 标签，互不冲突。
      local cur_tag
      cur_tag="$(env_get ARTEX_TAG .env)"
      if [ -n "$cur_tag" ] && [ "$cur_tag" != "${gw_rb##*:}" ]; then
        docker tag "$gw_rb" "${gw_rb%:*}:${cur_tag}" >/dev/null 2>&1 || true
      fi
    fi
    if [ -n "$sbx_rb" ] && docker image inspect "$sbx_rb" >/dev/null 2>&1; then
      if [ -n "$sbx_ref" ] && ! is_rollback_image_ref "$sbx_ref"; then
        docker tag "$sbx_rb" "$sbx_ref" >/dev/null 2>&1 || true
      fi
      env_set ARTEX_SANDBOX_IMAGE "$sbx_rb" .env
    fi
  fi
}

restore_postgres_dump(){
  local dump_gz="$1" compose_file="$2"
  [ -f "$dump_gz" ] || die "快照中不存在数据库备份：${dump_gz}"
  local pg_cid pg_user pg_db
  pg_cid="$(find_service_cid postgres "$compose_file")"
  [ -n "$pg_cid" ] || die "未找到运行中的 postgres 容器，无法恢复数据库备份"
  pg_user="$(env_get POSTGRES_USER .env)"; [ -n "$pg_user" ] || pg_user="artex"
  pg_db="$(env_get POSTGRES_DB .env)"; [ -n "$pg_db" ] || pg_db="artex"

  info "停止 artex 并恢复 PostgreSQL 快照（${dump_gz}）…"
  docker compose -f "$compose_file" stop artex >/dev/null 2>&1 || true
  docker exec "$pg_cid" psql -U "$pg_user" -d postgres -v ON_ERROR_STOP=1 \
    -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname='${pg_db}' AND pid <> pg_backend_pid();" >/dev/null 2>&1 || true
  docker exec "$pg_cid" psql -U "$pg_user" -d "$pg_db" -v ON_ERROR_STOP=1 \
    -c "DROP SCHEMA public CASCADE; CREATE SCHEMA public;" >/dev/null
  gzip -dc "$dump_gz" | docker exec -i "$pg_cid" psql -U "$pg_user" -d "$pg_db" -v ON_ERROR_STOP=1 >/dev/null
  ok "PostgreSQL 快照恢复完成"
}

rollback_to_snapshot(){
  local snap_id="${1:-}" restore_db="${2:-0}"
  if [ -z "$snap_id" ]; then
    [ -f "${DEPLOY_STATE_DIR}/latest" ] || die "未找到可回滚的部署快照（${DEPLOY_STATE_DIR}/latest 不存在）"
    snap_id="$(cat "${DEPLOY_STATE_DIR}/latest")"
  fi
  local snap_dir="${DEPLOY_SNAP_DIR}/${snap_id}"
  local meta="${snap_dir}/meta.env"
  [ -f "$meta" ] || die "快照不存在：${snap_id}（可用 ./update.sh --list-snapshots 查看）"

  local target_ed cur_ed target_compose
  target_ed="$(env_get SNAP_EDITION "$meta")"
  if [ "$target_ed" != "sandbox" ] && [ "$target_ed" != "standalone" ]; then
    die "快照 ${snap_id} 未记录有效的部署形态（SNAP_EDITION=${target_ed:-<空>}）"
  fi
  cur_ed="$(detect_current_edition .env)"
  target_compose="$(compose_file_for_edition "$target_ed")"

  info "开始回滚到快照 ${snap_id}（目标形态：$(edition_label "$target_ed")）…"

  # 只要当前在沙箱版且回滚到单容器版（或需要重启网关），都先优雅停止沙箱与网关清理规则。
  if [ "$cur_ed" = "sandbox" ] || [ "$target_ed" = "standalone" ]; then
    stop_sandbox_runtime
  fi

  if [ -f .env ]; then
    cp .env "${DEPLOY_STATE_DIR}/env.before-rollback.$(date +%Y%m%d-%H%M%S)" 2>/dev/null || true
  fi
  if [ -f "${snap_dir}/dot.env" ]; then
    cp "${snap_dir}/dot.env" .env
    chmod 600 .env 2>/dev/null || true
  fi

  env_set ARTEX_DEPLOY_EDITION "$target_ed" .env
  if [ "$target_ed" = "standalone" ]; then
    env_set ARTEX_SANDBOX_MODE "local" .env
  else
    env_set ARTEX_SANDBOX_MODE "docker" .env
  fi

  restore_snapshot_images "$meta" "$target_ed"

  if [ "$restore_db" = "1" ]; then
    docker compose -f "$target_compose" up -d postgres
    restore_postgres_dump "${snap_dir}/postgres.sql.gz" "$target_compose"
  fi

  info "按目标形态启动服务（${target_compose} --remove-orphans）…"
  docker compose -f "$target_compose" up -d --remove-orphans

  if wait_for_health "$target_compose"; then
    ok "回滚完成！当前形态：$(edition_label "$target_ed") → http://localhost:8787"
  else
    die "回滚后健康检查未通过，请执行 docker compose -f ${target_compose} logs --tail=80 artex 排查"
  fi
}

# ── 拉取并启动指定形态 ───────────────────────────────────────────────────
pull_edition_images(){
  local edition="$1" compose_file sbx_img
  compose_file="$(compose_file_for_edition "$edition")"
  if [ "${ARTEX_SKIP_PULL:-0}" = "1" ]; then
    info "已跳过镜像拉取（ARTEX_SKIP_PULL=1）"
    return 0
  fi
  if [ "$edition" = "sandbox" ]; then
    info "拉取沙箱隔离版镜像（artex / artex-gateway / docker-socket-proxy / postgres）…"
    docker compose -f "$compose_file" pull
    sbx_img="$(env_get ARTEX_SANDBOX_IMAGE .env)"
    [ -n "$sbx_img" ] || sbx_img="ruoji6/artex-sandbox:latest"
    info "拉取沙箱执行镜像（${sbx_img}）…"
    docker pull "$sbx_img"
  else
    info "拉取单容器版镜像（artex standalone / postgres）…"
    docker compose -f "$compose_file" pull artex
    local pg_cid
    pg_cid="$(find_service_cid postgres "$compose_file")"
    if [ -z "$pg_cid" ]; then
      docker compose -f "$compose_file" pull postgres
    fi
  fi
}

deploy_edition_with_rollback(){
  local target_ed="$1" snap_id="$2"
  local compose_file
  compose_file="$(compose_file_for_edition "$target_ed")"

  pull_edition_images "$target_ed"
  info "启动 $(edition_label "$target_ed")（${compose_file}）…"
  if ! docker compose -f "$compose_file" up -d --remove-orphans || ! wait_for_health "$compose_file"; then
    warn "新版本启动或健康检查失败！"
    if [ -n "$snap_id" ] && [ -f "${DEPLOY_SNAP_DIR}/${snap_id}/meta.env" ]; then
      warn "正在自动回滚到操作前快照 ${snap_id}…"
      rollback_to_snapshot "$snap_id" 0
      die "已自动回滚到 ${snap_id}，请排查失败原因后重试"
    fi
    die "启动失败，请查看日志：docker compose -f ${compose_file} logs --tail=80 artex"
  fi
}
