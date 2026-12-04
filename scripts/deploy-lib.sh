#!/usr/bin/env bash
# ARTEX Docker 部署、平滑升级与安全回滚公共库。
# 由 install.sh 与 update.sh 加载，兼容 macOS Bash 3.2 与 Linux Bash 4/5。

DEPLOY_STATE_DIR="${ARTEX_DEPLOY_STATE_DIR:-.artex-deploy}"
DEPLOY_SNAP_DIR="${DEPLOY_STATE_DIR}/snapshots"
DEPLOY_MAX_SNAPSHOTS="${ARTEX_DEPLOY_MAX_SNAPSHOTS:-10}"
COMPOSE_FILE="${ARTEX_COMPOSE_FILE:-docker-compose.yml}"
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
    norm="$(normalize_tag "$tag")"
    env_set ARTEX_TAG "$norm" "$file"
    ok "已将 ARTEX_TAG 设为 ${norm}"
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

# Docker 部署环境预检（Linux /dev/net/tun 等）
preflight_docker(){
  local os_name
  os_name="$(uname -s)"
  if [ "$os_name" != "Linux" ]; then
    warn "检测到当前宿主机为 ${os_name}（非 Linux）。透明网关（artex-gateway）需要 Linux 宿主机网络栈与 /dev/net/tun。"
    if [ "${ARTEX_NONINTERACTIVE:-0}" != "1" ]; then
      [ "$(ask '仍继续部署? (y/n)' n)" = "y" ] || die "已取消部署"
    fi
    return 0
  fi
  if [ ! -e /dev/net/tun ]; then
    warn "宿主机未发现 /dev/net/tun：artex-gateway 启动时可能无法开启 TUN 模式（请确认内核加载 tun 模块）。"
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
    if [ -f "$COMPOSE_FILE" ]; then
      local gw_cid
      gw_cid="$(find_service_cid artex-gateway "$COMPOSE_FILE")"
      if [ -n "$gw_cid" ]; then
        info "优雅停止透明代理网关 artex-gateway（自动清理 TUN 与 iptables 规则）…"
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
    info "暂无部署快照（升级前会自动生成）"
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
    printf '  - %s  [镜像: %s]  [DB备份: %s]  [来源: %s]\n' \
      "$snap_id" "${img:-unknown}" "$([ "$pg" = "1" ] && echo "有" || echo "无")" "${reason:-?}"
  done
  if [ "$found" -eq 0 ]; then
    info "暂无部署快照"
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
    ok "已绑定本地精确回滚镜像：${artex_rb}（原镜像：${artex_ref:-unknown}）"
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
    local fallback_gw="${orig_gw:-ruoji6/artex-gateway}:latest"
    if docker image inspect "$fallback_gw" >/dev/null 2>&1; then
      docker tag "$fallback_gw" "artex-rollback/gateway:${cur_tag}" >/dev/null 2>&1 || true
      env_set ARTEX_GATEWAY_IMAGE "artex-rollback/gateway" .env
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

  info "开始回滚到快照 ${snap_id}…"

  stop_sandbox_runtime

  if [ -f .env ]; then
    cp .env "${DEPLOY_STATE_DIR}/env.before-rollback.$(date +%Y%m%d-%H%M%S)" 2>/dev/null || true
  fi
  if [ -f "${snap_dir}/dot.env" ]; then
    cp "${snap_dir}/dot.env" .env
    chmod 600 .env 2>/dev/null || true
  fi

  env_set ARTEX_SANDBOX_MODE "docker" .env
  restore_snapshot_images "$meta"

  if [ "$restore_db" = "1" ]; then
    docker compose -f "$COMPOSE_FILE" up -d postgres
    restore_postgres_dump "${snap_dir}/postgres.sql.gz" "$COMPOSE_FILE"
  fi

  info "启动服务（${COMPOSE_FILE} --remove-orphans）…"
  docker compose -f "$COMPOSE_FILE" up -d --remove-orphans

  if wait_for_health "$COMPOSE_FILE"; then
    ok "回滚完成 → http://localhost:8787"
  else
    die "回滚后健康检查未通过，请执行 docker compose -f ${COMPOSE_FILE} logs --tail=80 artex 排查"
  fi
}

# ── 拉取并启动服务 ───────────────────────────────────────────────────────
pull_docker_images(){
  local sbx_img
  if [ "${ARTEX_SKIP_PULL:-0}" = "1" ]; then
    info "已跳过镜像拉取（ARTEX_SKIP_PULL=1）"
    return 0
  fi
  info "拉取镜像（artex / artex-gateway / docker-socket-proxy / postgres）…"
  docker compose -f "$COMPOSE_FILE" pull
  sbx_img="$(env_get ARTEX_SANDBOX_IMAGE .env)"
  [ -n "$sbx_img" ] || sbx_img="ruoji6/artex-sandbox:latest"
  info "拉取沙箱执行镜像（${sbx_img}）…"
  docker pull "$sbx_img"
}

deploy_with_rollback(){
  local snap_id="${1:-}"

  pull_docker_images
  info "启动服务（${COMPOSE_FILE}）…"
  if ! docker compose -f "$COMPOSE_FILE" up -d --remove-orphans || ! wait_for_health "$COMPOSE_FILE"; then
    warn "新版本启动或健康检查失败！"
    if [ -n "$snap_id" ] && [ -f "${DEPLOY_SNAP_DIR}/${snap_id}/meta.env" ]; then
      warn "正在自动回滚到操作前快照 ${snap_id}…"
      rollback_to_snapshot "$snap_id" 0
      die "已自动回滚到 ${snap_id}，请排查失败原因后重试"
    fi
    die "启动失败，请查看日志：docker compose -f ${COMPOSE_FILE} logs --tail=80 artex"
  fi
}
