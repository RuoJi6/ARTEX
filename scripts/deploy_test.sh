#!/usr/bin/env bash
# Automated regression tests for Docker deployment, upgrade from legacy .env,
# snapshot creation, manual rollback, DB restore, post-rollback upstream unpinning,
# and automatic rollback on failed health check.
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TMP_DIR="$(mktemp -d)"
trap 'chmod -R u+w "$TMP_DIR" 2>/dev/null || true; rm -rf "$TMP_DIR"' EXIT

pass() { printf 'PASS: %s\n' "$*"; }
fail() { printf 'FAIL: %s\n' "$*" >&2; exit 1; }
assert_eq() {
  local got="$1" want="$2" msg="$3"
  [ "$got" = "$want" ] || fail "${msg}: got='${got}' want='${want}'"
}
assert_contains() {
  local file="$1" needle="$2" msg="$3"
  grep -Fq -- "$needle" "$file" || fail "${msg}: '${needle}' not found in ${file}"
}

# 1. Syntax check all shell scripts
bash -n "$REPO_ROOT/scripts/deploy-lib.sh"
bash -n "$REPO_ROOT/install.sh"
bash -n "$REPO_ROOT/update.sh"
bash -n "$REPO_ROOT/build.sh"
bash -n "$REPO_ROOT/dev.sh"
bash -n "$REPO_ROOT/reset-password.sh"
sh -n "$REPO_ROOT/start.sh"
sh -n "$REPO_ROOT/scripts/artex-sandbox-firewall.sh"
pass "shell syntax checks"

# 2. Unit-test tag normalization & env helpers
(
  cd "$TMP_DIR"
  # shellcheck source=scripts/deploy-lib.sh
  . "$REPO_ROOT/scripts/deploy-lib.sh"
  assert_eq "$(normalize_tag "")" "latest" "empty tag -> latest"
  assert_eq "$(normalize_tag "standalone")" "latest" "legacy standalone -> latest"
  assert_eq "$(normalize_tag "v0.3.33-standalone")" "v0.3.33" "strips legacy -standalone suffix"
  assert_eq "$(normalize_tag "v0.3.33")" "v0.3.33" "keeps semver tag"

  env_set FOO "/a/b|c&d" "$TMP_DIR/t.env"
  assert_eq "$(env_get FOO "$TMP_DIR/t.env")" "/a/b|c&d" "env_set/get preserves special chars"
  env_set FOO "second" "$TMP_DIR/t.env"
  assert_eq "$(env_get FOO "$TMP_DIR/t.env")" "second" "env_set updates idempotently"
  assert_eq "$(grep -c '^FOO=' "$TMP_DIR/t.env")" "1" "env_set writes single key"
)
pass "tag normalization and env helpers"

# 2b. Unit-test timezone-based language detection & script output switching
(
  # shellcheck source=scripts/deploy-lib.sh
  . "$REPO_ROOT/scripts/deploy-lib.sh"
  assert_eq "$(ARTEX_LANG= TZ=Asia/Shanghai detect_script_lang)" "zh" "Asia/Shanghai -> zh"
  assert_eq "$(ARTEX_LANG= TZ=:Asia/Hong_Kong detect_script_lang)" "zh" ":Asia/Hong_Kong -> zh"
  assert_eq "$(ARTEX_LANG= TZ=Asia/Taipei detect_script_lang)" "zh" "Asia/Taipei -> zh"
  assert_eq "$(ARTEX_LANG= TZ=Asia/Macau detect_script_lang)" "zh" "Asia/Macau -> zh"
  assert_eq "$(ARTEX_LANG= TZ=Asia/Urumqi detect_script_lang)" "zh" "Asia/Urumqi -> zh"
  assert_eq "$(ARTEX_LANG= TZ=CST-8 detect_script_lang)" "zh" "CST-8 -> zh"
  assert_eq "$(ARTEX_LANG= TZ=UTC detect_script_lang)" "en" "UTC -> en"
  assert_eq "$(ARTEX_LANG= TZ=America/New_York detect_script_lang)" "en" "America/New_York -> en"
  assert_eq "$(ARTEX_LANG= TZ=Europe/London detect_script_lang)" "en" "Europe/London -> en"
  assert_eq "$(ARTEX_LANG= TZ=Asia/Tokyo detect_script_lang)" "en" "Asia/Tokyo -> en"
  assert_eq "$(ARTEX_LANG= TZ=Asia/Singapore detect_script_lang)" "en" "Asia/Singapore -> en"
  assert_eq "$(ARTEX_LANG= TZ=CST6CDT detect_script_lang)" "en" "US CST6CDT -> en"
  assert_eq "$(ARTEX_LANG=en TZ=Asia/Shanghai detect_script_lang)" "en" "ARTEX_LANG=en overrides zh timezone"
  assert_eq "$(ARTEX_LANG=zh TZ=UTC detect_script_lang)" "zh" "ARTEX_LANG=zh overrides en timezone"

  # Verify script CLI help switches language by TZ
  ARTEX_LANG= TZ=Asia/Shanghai "$REPO_ROOT/update.sh" --help > "$TMP_DIR/update-zh.out"
  ARTEX_LANG= TZ=America/New_York "$REPO_ROOT/update.sh" --help > "$TMP_DIR/update-en.out"
  assert_contains "$TMP_DIR/update-zh.out" "用法: ./update.sh" "update.sh --help outputs zh for Asia/Shanghai"
  assert_contains "$TMP_DIR/update-en.out" "Usage: ./update.sh" "update.sh --help outputs en for America/New_York"

  ARTEX_LANG= TZ=Asia/Shanghai "$REPO_ROOT/install.sh" --help > "$TMP_DIR/install-zh.out"
  ARTEX_LANG= TZ=UTC "$REPO_ROOT/install.sh" --help > "$TMP_DIR/install-en.out"
  assert_contains "$TMP_DIR/install-zh.out" "用法: ./install.sh" "install.sh --help outputs zh for Asia/Shanghai"
  assert_contains "$TMP_DIR/install-en.out" "Usage: ./install.sh" "install.sh --help outputs en for UTC"

  ARTEX_LANG= TZ=Asia/Shanghai "$REPO_ROOT/build.sh" --help > "$TMP_DIR/build-zh.out"
  ARTEX_LANG= TZ=UTC "$REPO_ROOT/build.sh" --help > "$TMP_DIR/build-en.out"
  assert_contains "$TMP_DIR/build-zh.out" "用法：" "build.sh --help outputs zh for Asia/Shanghai"
  assert_contains "$TMP_DIR/build-en.out" "Usage:" "build.sh --help outputs en for UTC"

  ARTEX_LANG= TZ=Asia/Shanghai "$REPO_ROOT/reset-password.sh" --help > "$TMP_DIR/reset-zh.out"
  ARTEX_LANG= TZ=UTC "$REPO_ROOT/reset-password.sh" --help > "$TMP_DIR/reset-en.out"
  assert_contains "$TMP_DIR/reset-zh.out" "ARTEX 管理员密码重置脚本" "reset-password.sh --help outputs zh for Asia/Shanghai"
  assert_contains "$TMP_DIR/reset-en.out" "ARTEX Admin Password Reset Script" "reset-password.sh --help outputs en for UTC"

  mkdir -p "$TMP_DIR/start-check"
  cp "$REPO_ROOT/start.sh" "$TMP_DIR/start-check/start.sh"
  chmod +x "$TMP_DIR/start-check/start.sh"
  ( ARTEX_LANG= TZ=Asia/Shanghai "$TMP_DIR/start-check/start.sh" 2>"$TMP_DIR/start-zh.err" || true )
  ( ARTEX_LANG= TZ=UTC "$TMP_DIR/start-check/start.sh" 2>"$TMP_DIR/start-en.err" || true )
  assert_contains "$TMP_DIR/start-zh.err" "找不到可执行文件" "start.sh outputs zh error for Asia/Shanghai"
  assert_contains "$TMP_DIR/start-en.err" "Executable not found" "start.sh outputs en error for UTC"
)
pass "timezone-based zh/en language switching"

# 3. End-to-end workflow test with stubbed docker & curl in isolated workspace
WORK="$TMP_DIR/work"
BIN_STUB="$TMP_DIR/bin"
STATE_STUB="$TMP_DIR/stub-state"
mkdir -p "$WORK/scripts" "$BIN_STUB" "$STATE_STUB/images"
cp "$REPO_ROOT/install.sh" "$REPO_ROOT/update.sh" "$REPO_ROOT/.env.example" \
   "$REPO_ROOT/docker-compose.yml" "$WORK/"
cp "$REPO_ROOT/scripts/deploy-lib.sh" "$REPO_ROOT/scripts/artex-sandbox-firewall.sh" "$WORK/scripts/"
chmod +x "$WORK/install.sh" "$WORK/update.sh" "$WORK/scripts/deploy-lib.sh" "$WORK/scripts/artex-sandbox-firewall.sh"

# Seed mock docker image store (existing installation before upgrade)
printf 'sha256:old0332artex\n' > "$STATE_STUB/images/sha256_old0332artex"
printf 'sha256:old0332artex\n' > "$STATE_STUB/images/ruoji6_artex_v0.3.32"
printf 'sha256:old0332gw\n' > "$STATE_STUB/images/sha256_old0332gw"
printf 'sha256:old0332gw\n' > "$STATE_STUB/images/ruoji6_artex-gateway_latest"
printf 'sha256:old0332sbx\n' > "$STATE_STUB/images/sha256_old0332sbx"
printf 'sha256:old0332sbx\n' > "$STATE_STUB/images/ruoji6_artex-sandbox_latest"
printf 'ruoji6/artex:v0.3.32\n' > "$STATE_STUB/artex_image_ref"
printf 'sha256:old0332artex\n' > "$STATE_STUB/artex_image_id"
printf 'ok\n' > "$STATE_STUB/health_mode"

cat > "$BIN_STUB/docker" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
STATE="$ARTEX_TEST_STUB_STATE"
LOG="$STATE/docker.log"
printf '%s\n' "$*" >> "$LOG"

norm_key() { printf '%s' "$1" | tr '/:' '__'; }

case "${1:-}" in
  compose)
    shift
    cfile=""
    if [ "${1:-}" = "-f" ]; then cfile="$2"; shift 2; fi
    sub="${1:-}"; shift || true
    case "$sub" in
      version) echo "Docker Compose version v2.29.0"; exit 0 ;;
      config)
        if [ "${1:-}" = "--images" ]; then
          if [ -f "$STATE/compose_images" ]; then
            cat "$STATE/compose_images"
            exit 0
          fi
          artex_img="ruoji6/artex"; gw_img="ruoji6/artex-gateway"; artex_tag="latest"
          if [ -f .env ]; then
            v="$(grep -E '^ARTEX_IMAGE=' .env | tail -n 1 | cut -d= -f2- || true)"; [ -n "$v" ] && artex_img="$v"
            v="$(grep -E '^ARTEX_GATEWAY_IMAGE=' .env | tail -n 1 | cut -d= -f2- || true)"; [ -n "$v" ] && gw_img="$v"
            v="$(grep -E '^ARTEX_TAG=' .env | tail -n 1 | cut -d= -f2- || true)"; [ -n "$v" ] && artex_tag="$v"
          fi
          printf 'postgres:16-alpine\n%s:%s\n%s:%s\n%s:%s\n' "$artex_img" "$artex_tag" "$artex_img" "$artex_tag" "$gw_img" "$artex_tag"
          exit 0
        fi ;;
      ps)
        svc="${!#}"
        case "$svc" in
          artex) echo "cid-artex" ;;
          postgres) echo "cid-pg" ;;
          artex-gateway) echo "cid-gw" ;;
          docker-socket-proxy) echo "cid-dsp" ;;
        esac
        exit 0 ;;
      pull)
        exit 0 ;;
      stop)
        exit 0 ;;
      up)
        if [ "$cfile" = "docker-compose.yml" ]; then
          printf 'ruoji6/artex:latest\n' > "$STATE/artex_image_ref"
          printf 'sha256:new0333artex\n' > "$STATE/artex_image_id"
          printf 'sha256:new0333artex\n' > "$STATE/images/sha256_new0333artex"
          printf 'sha256:new0333gw\n' > "$STATE/images/sha256_new0333gw"
          printf 'sha256:new0333sbx\n' > "$STATE/images/ruoji6_artex-sandbox_latest"
        fi
        exit 0 ;;
    esac ;;
  version)
    echo "linux/amd64"
    exit 0 ;;
  buildx)
    if [ "${2:-}" = "imagetools" ] && [ "${3:-}" = "inspect" ]; then
      [ -f "$STATE/disable_buildx" ] && exit 1
      ref="${!#}"
      k="$(norm_key "$ref")"
      if [ -f "$STATE/remote_imagetools/$k" ]; then
        cat "$STATE/remote_imagetools/$k"
        exit 0
      fi
      if [ -f "$STATE/remote_digests/$k" ]; then
        d="$(cat "$STATE/remote_digests/$k")"
        printf 'Name:      %s\nMediaType: application/vnd.oci.image.index.v1+json\nDigest:    %s\n' "$ref" "$d"
        exit 0
      fi
      exit 1
    fi
    exit 1 ;;
  manifest)
    if [ "${2:-}" = "inspect" ]; then
      ref="${!#}"
      k="$(norm_key "$ref")"
      if [ -f "$STATE/remote_manifest/$k" ]; then
        cat "$STATE/remote_manifest/$k"
        exit 0
      fi
      exit 1
    fi
    exit 1 ;;
  network)
    # $STATE/networks lines: "<id> <name> <subnet> <gateway>"
    sub="${2:-}"; shift 2 || true
    case "$sub" in
      ls) [ -f "$STATE/networks" ] && awk '{print $1}' "$STATE/networks"; exit 0 ;;
      inspect)
        fmt=""
        if [ "${1:-}" = "-f" ] || [ "${1:-}" = "--format" ]; then fmt="$2"; shift 2; fi
        key="${1:-}"
        if [ "${2:-}" = "--format" ]; then fmt="$3"; fi
        line="$( [ -f "$STATE/networks" ] && awk -v k="$key" '$1==k || $2==k' "$STATE/networks" | head -n 1 || true)"
        [ -n "$line" ] || exit 1
        set -- $line
        case "$fmt" in
          *Gateway*) printf '%s|%s \n' "$3" "$4" ;;
          *.Name*)   printf '%s\n' "$2" ;;
          *.Id*)     printf '%s\n' "$1" ;;
          *Subnet*)  printf '%s \n' "$3" ;;
        esac
        exit 0 ;;
    esac
    exit 0 ;;
  images)
    exit 0 ;;
  ps)
    echo "cid-sbx-1"
    exit 0 ;;
  stop|pull|rmi)
    exit 0 ;;
  tag)
    src="$2"; dst="$3"
    sk="$(norm_key "$src")"; dk="$(norm_key "$dst")"
    if [ -f "$STATE/images/$sk" ]; then
      cp "$STATE/images/$sk" "$STATE/images/$dk"
      exit 0
    fi
    exit 1 ;;
  image)
    if [ "${2:-}" = "inspect" ]; then
      fmt=""
      if [ "${3:-}" = "--format" ] || [ "${3:-}" = "-f" ]; then fmt="${4:-}"; fi
      ref="${!#}"
      k="$(norm_key "$ref")"
      if [ ! -f "$STATE/images/$k" ]; then
        exit 1
      fi
      case "$fmt" in
        *RepoDigests*)
          [ -f "$STATE/repo_digests/$k" ] && cat "$STATE/repo_digests/$k"
          exit 0 ;;
        *)
          cat "$STATE/images/$k"
          exit 0 ;;
      esac
    fi ;;
  inspect)
    fmt="$3"; cid="$4"
    case "$cid:$fmt" in
      cid-artex:*Config.Image*) cat "$STATE/artex_image_ref" ;;
      cid-artex:*.Image*)       cat "$STATE/artex_image_id" ;;
      cid-artex:*State.Status*) echo "running" ;;
      cid-artex:*NetworkSettings.Networks*) [ -f "$STATE/artex_nets" ] && cat "$STATE/artex_nets" || echo "artex-internal artex-sandbox " ;;
      cid-gw:*Config.Image*)    echo "ruoji6/artex-gateway:latest" ;;
      cid-gw:*.Image*)          echo "sha256:old0332gw" ;;
      cid-pg:*State.Running*)   echo "true" ;;
      cid-pg:*NetworkSettings.Networks*) [ -f "$STATE/pg_nets" ] && cat "$STATE/pg_nets" || echo "artex-internal " ;;
      cid-dsp:*Config.Image*)   [ -f "$STATE/dsp_image_ref" ] && cat "$STATE/dsp_image_ref" || echo "ruoji6/artex:latest" ;;
      cid-dsp:*State.Status*)   [ -f "$STATE/dsp_status" ] && cat "$STATE/dsp_status" || echo "running" ;;
      cid-dsp:*Aliases*)        [ -f "$STATE/dsp_aliases" ] && cat "$STATE/dsp_aliases" || echo "artex-docker-socket-proxy-1 docker-socket-proxy " ;;
      cid-dsp:*NetworkSettings.Networks*) [ -f "$STATE/dsp_nets" ] && cat "$STATE/dsp_nets" || echo "artex-internal " ;;
    esac
    exit 0 ;;
  exec)
    shift
    [ "${1:-}" = "-i" ] && shift
    shift # cid
    cmd="${1:-}"
    if [ "$cmd" = "pg_dump" ]; then
      echo "-- mock pg_dump snapshot"
      echo "CREATE TABLE test_ok(id int);"
    elif [ "$cmd" = "psql" ]; then
      cat >/dev/null || true
    elif [ "$cmd" = "curl" ]; then
      mode="ok"
      [ -f "$STATE/dsp_ping_mode" ] && mode="$(cat "$STATE/dsp_ping_mode")"
      if [ "$mode" = "fail-once" ]; then
        printf 'ok\n' > "$STATE/dsp_ping_mode"
        printf '000'
      elif [ "$mode" = "fail" ]; then
        printf '000'
      else
        printf '200'
      fi
    fi
    exit 0 ;;
esac
exit 0
STUB
chmod +x "$BIN_STUB/docker"

cat > "$BIN_STUB/ip" <<'STUB'
#!/usr/bin/env bash
STATE="$ARTEX_TEST_STUB_STATE"
case "$*" in
  *addr*)  [ -f "$STATE/ip_addr" ] && cat "$STATE/ip_addr" ;;
  *route*) [ -f "$STATE/ip_route" ] && cat "$STATE/ip_route" ;;
esac
exit 0
STUB
chmod +x "$BIN_STUB/ip"

cat > "$BIN_STUB/curl" <<'STUB'
#!/usr/bin/env bash
STATE="$ARTEX_TEST_STUB_STATE"
printf '%s\n' "$*" >> "$STATE/curl.log"
# Simulate real curl behavior: if proxy env is set and caller forgot --noproxy '*', fail!
has_noproxy=0
prev=""
for arg in "$@"; do
  if [ "$prev" = "--noproxy" ] && [ "$arg" = "*" ]; then
    has_noproxy=1
  fi
  prev="$arg"
done
if [ -n "${http_proxy:-}${HTTP_PROXY:-}${all_proxy:-}${ALL_PROXY:-}" ] && [ "$has_noproxy" -ne 1 ]; then
  exit 28
fi
mode="$(cat "$STATE/health_mode")"
if [ "$mode" = "fail-once" ]; then
  printf 'ok\n' > "$STATE/health_mode"
  printf '503'
  exit 0
fi
case "$mode" in
  ok)  printf '200'; exit 0 ;;
  401) printf '401'; exit 0 ;;
  403) printf '403'; exit 0 ;;
  500) printf '500'; exit 0 ;;
  *)   printf '000'; exit 7 ;;
esac
STUB
chmod +x "$BIN_STUB/curl"

# Create legacy .env (no ARTEX_HOST_DATA_DIR, no ARTEX_GATEWAY_TOKEN)
cat > "$WORK/.env" <<'ENV'
ARTEX_IMAGE=ruoji6/artex
ARTEX_TAG=v0.3.32
POSTGRES_USER=artex
POSTGRES_PASSWORD=legacy-secret-pw
POSTGRES_DB=artex
ENV

# Create simulated legacy workspace with read-only file + external symlink target
OUTSIDE_FILE="$TMP_DIR/outside-secret.txt"
echo "secret" > "$OUTSIDE_FILE"
chmod 0400 "$OUTSIDE_FILE"
mkdir -p "$WORK/data/tasks/5/findings"
echo "old finding" > "$WORK/data/tasks/5/findings/note.txt"
chmod 0555 "$WORK/data/tasks/5/findings"
chmod 0444 "$WORK/data/tasks/5/findings/note.txt"
ln -s "$OUTSIDE_FILE" "$WORK/data/tasks/5/escape-link"

export PATH="$BIN_STUB:$PATH"
export ARTEX_TEST_STUB_STATE="$STATE_STUB"
export ARTEX_HEALTH_TIMEOUT=2

# 3a. Upgrade legacy .env -> current Docker topology
(
  cd "$WORK"
  ./update.sh --upgrade --tag v0.3.33 --skip-git-pull --yes
)
assert_eq "$(cd "$WORK" && . ./scripts/deploy-lib.sh && env_get ARTEX_TAG .env)" "v0.3.33" "ARTEX_TAG updated"
assert_eq "$(cd "$WORK" && . ./scripts/deploy-lib.sh && env_get ARTEX_SANDBOX_MODE .env)" "docker" "ARTEX_SANDBOX_MODE set to docker"
assert_eq "$(cd "$WORK" && . ./scripts/deploy-lib.sh && env_get ARTEX_HOST_DATA_DIR .env)" "$WORK/data" "ARTEX_HOST_DATA_DIR populated"
[ -n "$(cd "$WORK" && . ./scripts/deploy-lib.sh && env_get ARTEX_GATEWAY_TOKEN .env)" ] || fail "ARTEX_GATEWAY_TOKEN not generated"
[ -n "$(cd "$WORK" && . ./scripts/deploy-lib.sh && env_get ARTEX_DOCKER_PROXY_TOKEN .env)" ] || fail "ARTEX_DOCKER_PROXY_TOKEN not generated"
[ -w "$WORK/data/tasks/5/findings/note.txt" ] || fail "migrated task file not writable"
# Outside symlink target must still be 0400
outside_perm="$(stat -f '%Lp' "$OUTSIDE_FILE" 2>/dev/null || stat -c '%a' "$OUTSIDE_FILE")"
assert_eq "$outside_perm" "400" "symlink target permissions must not be modified"
snap_upg="$(cat "$WORK/.artex-deploy/latest")"
assert_contains "$WORK/.artex-deploy/snapshots/$snap_upg/meta.env" "ARTEX_IMAGE_REF=ruoji6/artex:v0.3.32" "upgrade snapshot records v0.3.32 image"
assert_contains "$WORK/.artex-deploy/snapshots/$snap_upg/meta.env" "HAS_PG_DUMP=1" "upgrade snapshot includes PG dump"
assert_contains "$STATE_STUB/docker.log" "compose -f docker-compose.yml up -d --remove-orphans" "started compose"
pass "upgrade + legacy workspace permission migration"

# 3b. Manual rollback (including --restore-db)
(
  cd "$WORK"
  ./update.sh --rollback "$snap_upg" --restore-db --yes
)
assert_eq "$(cd "$WORK" && . ./scripts/deploy-lib.sh && env_get ARTEX_IMAGE .env)" "artex-rollback/artex" "rollback pinned local image repo"
assert_eq "$(cd "$WORK" && . ./scripts/deploy-lib.sh && env_get ARTEX_TAG .env)" "$snap_upg" "rollback pinned local image tag"
assert_eq "$(cd "$WORK" && . ./scripts/deploy-lib.sh && env_get ARTEX_GATEWAY_IMAGE .env)" "artex-rollback/gateway" "rollback pinned local gateway repo"
assert_contains "$STATE_STUB/docker.log" "stop -t 10 cid-sbx-1" "stopped running sandbox container on rollback"
assert_contains "$STATE_STUB/docker.log" "compose -f docker-compose.yml stop -t 15 artex-gateway" "gracefully stopped artex-gateway on rollback"
assert_contains "$STATE_STUB/docker.log" "exec -i cid-pg psql" "restored PG dump when --restore-db passed"
pass "manual rollback + DB restore"

# 3c. Post-rollback upgrade unpins artex-rollback/* back to upstream
printf 'ok\n' > "$STATE_STUB/health_mode"
(
  cd "$WORK"
  ./update.sh --upgrade --tag v0.3.34 --skip-git-pull --yes
)
assert_eq "$(cd "$WORK" && . ./scripts/deploy-lib.sh && env_get ARTEX_IMAGE .env)" "ruoji6/artex" "post-rollback upgrade unpinned artex-rollback/* image"
assert_eq "$(cd "$WORK" && . ./scripts/deploy-lib.sh && env_get ARTEX_GATEWAY_IMAGE .env)" "ruoji6/artex-gateway" "post-rollback upgrade unpinned gateway image"
assert_eq "$(cd "$WORK" && . ./scripts/deploy-lib.sh && env_get ARTEX_TAG .env)" "v0.3.34" "post-rollback upgrade applied requested tag"
pass "post-rollback upstream unpinning"

# 3d. Failed upgrade triggers automatic rollback
printf 'fail-once\n' > "$STATE_STUB/health_mode"
if ( cd "$WORK" && ./update.sh --upgrade --tag v0.3.35 --skip-git-pull --yes ); then
  fail "upgrade with failing health check should exit non-zero after auto-rollback"
fi
snap_auto="$(cat "$WORK/.artex-deploy/latest")"
assert_eq "$(cd "$WORK" && . ./scripts/deploy-lib.sh && env_get ARTEX_IMAGE .env)" "artex-rollback/artex" "auto-rollback pinned previous image"
assert_eq "$(cd "$WORK" && . ./scripts/deploy-lib.sh && env_get ARTEX_TAG .env)" "$snap_auto" "auto-rollback pinned snapshot tag"
pass "auto-rollback on failed upgrade health check"

# 3e. Fresh install
FRESH="$TMP_DIR/fresh"
mkdir -p "$FRESH/scripts"
cp "$REPO_ROOT/install.sh" "$REPO_ROOT/.env.example" "$REPO_ROOT/docker-compose.yml" "$FRESH/"
cp "$REPO_ROOT/scripts/deploy-lib.sh" "$REPO_ROOT/scripts/artex-sandbox-firewall.sh" "$FRESH/scripts/"
chmod +x "$FRESH/install.sh" "$FRESH/scripts/deploy-lib.sh"
printf 'ok\n' > "$STATE_STUB/health_mode"
( cd "$FRESH" && ./install.sh --docker --yes )
assert_eq "$(cd "$FRESH" && . ./scripts/deploy-lib.sh && env_get ARTEX_SANDBOX_MODE .env)" "docker" "fresh install sets ARTEX_SANDBOX_MODE=docker"
assert_eq "$(cd "$FRESH" && . ./scripts/deploy-lib.sh && env_get ARTEX_HOST_DATA_DIR .env)" "$FRESH/data" "fresh install sets ARTEX_HOST_DATA_DIR"
[ -n "$(cd "$FRESH" && . ./scripts/deploy-lib.sh && env_get ARTEX_GATEWAY_TOKEN .env)" ] || fail "fresh install sets ARTEX_GATEWAY_TOKEN"
pass "fresh install.sh"

# 3f. Outdated 2-service docker-compose.yml must be rejected (and snapshot backs up compose file)
[ -f "$WORK/.artex-deploy/snapshots/$snap_upg/docker-compose.yml" ] || fail "upgrade snapshot did not back up docker-compose.yml"
LEGACY_COMPOSE="$TMP_DIR/legacy-compose"
mkdir -p "$LEGACY_COMPOSE/scripts"
cp "$REPO_ROOT/update.sh" "$REPO_ROOT/install.sh" "$LEGACY_COMPOSE/"
cp "$REPO_ROOT/scripts/deploy-lib.sh" "$LEGACY_COMPOSE/scripts/"
chmod +x "$LEGACY_COMPOSE/update.sh" "$LEGACY_COMPOSE/install.sh" "$LEGACY_COMPOSE/scripts/deploy-lib.sh"
cat > "$LEGACY_COMPOSE/.env" <<'ENV'
POSTGRES_PASSWORD=testpass
ENV
cat > "$LEGACY_COMPOSE/docker-compose.yml" <<'YML'
services:
  postgres:
    image: postgres:16-alpine
  artex:
    image: ruoji6/artex:v0.3.32
YML
if ( cd "$LEGACY_COMPOSE" && ARTEX_LANG= TZ=Asia/Shanghai ./update.sh --upgrade --tag v0.3.35 --skip-git-pull --yes 2>"$TMP_DIR/legacy-zh.err" ); then
  fail "legacy 2-service docker-compose.yml should be rejected (zh)"
fi
assert_contains "$TMP_DIR/legacy-zh.err" "旧版单容器编排" "zh error mentions legacy compose"
assert_contains "$TMP_DIR/legacy-zh.err" "RuoJi6/ARTEX/v0.3.35/docker-compose.yml" "zh error includes exact sync URL"
if ( cd "$LEGACY_COMPOSE" && ARTEX_LANG= TZ=UTC ./update.sh --upgrade --tag v0.3.35 --skip-git-pull --yes 2>"$TMP_DIR/legacy-en.err" ); then
  fail "legacy 2-service docker-compose.yml should be rejected (en)"
fi
assert_contains "$TMP_DIR/legacy-en.err" "Detected legacy single-container" "en error mentions legacy compose"
assert_contains "$TMP_DIR/legacy-en.err" "RuoJi6/ARTEX/v0.3.35/docker-compose.yml" "en error includes exact sync URL"
pass "legacy docker-compose.yml rejection + compose snapshot backup"

# 4. Sandbox subnet auto-selection (no manual .env editing required)
(
  # shellcheck source=scripts/deploy-lib.sh
  . "$REPO_ROOT/scripts/deploy-lib.sh"
  cidr_overlaps 172.30.0.0/16 172.30.5.0/24 || fail "172.30/16 should overlap 172.30.5/24"
  cidr_overlaps 172.30.0.0/16 10.0.0.0/8 && fail "172.30/16 must not overlap 10/8"
  cidr_overlaps 10.230.0.0/16 10.0.0.0/8 || fail "10.230/16 should overlap 10/8"
  cidr_overlaps 172.30.0.0/16 172.30.9.9 || fail "host route /32 inside subnet should overlap"
  cidr_overlaps 172.30.0.0/16 fd00::/64 && fail "IPv6 entries must be ignored"
  assert_eq "$(cidr_first_host 192.168.50.0/24)" "192.168.50.1" "first host of /24"
  assert_eq "$(cidr_first_host 10.230.0.0/16)" "10.230.0.1" "first host of /16"
)

SUBNET_DIR="$TMP_DIR/subnet"
mkdir -p "$SUBNET_DIR"
reset_net_state() { rm -f "$STATE_STUB/networks" "$STATE_STUB/ip_addr" "$STATE_STUB/ip_route"; : > "$SUBNET_DIR/.env"; }
subnet_of() { (cd "$SUBNET_DIR" && . "$REPO_ROOT/scripts/deploy-lib.sh" && env_get "$1" .env); }
run_ensure() { (cd "$SUBNET_DIR" && . "$REPO_ROOT/scripts/deploy-lib.sh" && ensure_sandbox_subnet .env) 2>"$TMP_DIR/subnet.err"; }

# 4a. No conflict -> keep default, .env untouched
reset_net_state
printf '2: eth2    inet 127.0.0.1/8 scope global eth2\n3: eth3    inet 10.211.55.18/24 scope global eth3\n' > "$STATE_STUB/ip_addr"
printf 'default via 10.211.55.1 dev eth0\n10.211.55.0/24 dev eth0 proto kernel\nlocal 127.0.0.1 dev lo table local\n' > "$STATE_STUB/ip_route"
printf 'n1 bridge 172.17.0.0/16 172.17.0.1\n' > "$STATE_STUB/networks"
run_ensure
assert_eq "$(subnet_of ARTEX_SANDBOX_SUBNET)" "" "no conflict keeps default subnet (no .env entry)"

# 4b. Host LAN uses 172.30.x -> auto switch to 10.230.0.0/16
reset_net_state
printf '2: eth2    inet 192.168.1.20/24 scope global eth2\n3: eth3    inet 172.30.8.15/16 scope global eth3\n' > "$STATE_STUB/ip_addr"
run_ensure
assert_eq "$(subnet_of ARTEX_SANDBOX_SUBNET)" "10.230.0.0/16" "LAN conflict switches subnet"
assert_eq "$(subnet_of ARTEX_SANDBOX_GATEWAY)" "10.230.0.1" "LAN conflict sets matching gateway"
assert_contains "$TMP_DIR/subnet.err" "10.230.0.0/16" "subnet switch is reported to the user"

# 4c. Another Docker project owns 172.30 and a VPN route covers 10.230/16 -> skip both
reset_net_state
printf 'n1 other_net 172.30.0.0/16 172.30.0.1\n' > "$STATE_STUB/networks"
printf '10.230.0.0/16 dev tun0\n' > "$STATE_STUB/ip_route"
run_ensure
assert_eq "$(subnet_of ARTEX_SANDBOX_SUBNET)" "10.231.0.0/16" "skips Docker network and VPN route conflicts"

# 4d. Existing artex-sandbox network -> reuse its subnet, never renumber on upgrade
reset_net_state
printf 'nsbx artex-sandbox 10.233.0.0/16 10.233.0.1\n' > "$STATE_STUB/networks"
printf '10.233.0.0/16 dev br-x proto kernel\n' > "$STATE_STUB/ip_route"
run_ensure
assert_eq "$(subnet_of ARTEX_SANDBOX_SUBNET)" "10.233.0.0/16" "reuses existing sandbox network subnet"
assert_eq "$(subnet_of ARTEX_SANDBOX_GATEWAY)" "10.233.0.1" "reuses existing sandbox network gateway"
reset_net_state
printf 'nsbx artex-sandbox 172.30.0.0/16 172.30.0.1\n' > "$STATE_STUB/networks"
printf '172.30.0.0/16 dev br-x proto kernel\n' > "$STATE_STUB/ip_route"
run_ensure
assert_eq "$(subnet_of ARTEX_SANDBOX_SUBNET)" "" "existing default sandbox network keeps .env untouched"

# 4e. User-specified subnet is respected; missing gateway is filled in
reset_net_state
printf 'ARTEX_SANDBOX_SUBNET=192.168.77.0/24\n' > "$SUBNET_DIR/.env"
printf '2: eth2    inet 192.168.77.5/24 scope global eth2\n' > "$STATE_STUB/ip_addr"
run_ensure
assert_eq "$(subnet_of ARTEX_SANDBOX_SUBNET)" "192.168.77.0/24" "user subnet is kept"
assert_eq "$(subnet_of ARTEX_SANDBOX_GATEWAY)" "192.168.77.1" "missing gateway derived from user subnet"
reset_net_state
pass "sandbox subnet auto-selection"

# 5. Rollback when the snapshot has no gateway image (upgrade from a pre-gateway deployment)
RB="$TMP_DIR/rb-nogw"
mkdir -p "$RB"
snap="20261205-020108-upgrade"
printf 'sha256:rbartex\n' > "$STATE_STUB/images/artex-rollback_artex_${snap}"
printf 'sha256:gw0335\n' > "$STATE_STUB/images/ruoji6_artex-gateway_v0.3.35"
rm -f "$STATE_STUB/images/ruoji6_artex-gateway_latest"
printf 'ARTEX_IMAGE=ruoji6/artex\nARTEX_TAG=v0.3.35\nARTEX_GATEWAY_IMAGE=ruoji6/artex-gateway\n' > "$RB/.env"
cat > "$RB/meta.env" <<META
ARTEX_IMAGE_REF=ruoji6/artex:v0.3.34
ARTEX_ROLLBACK_TAG=artex-rollback/artex:${snap}
GATEWAY_IMAGE_REF=
GATEWAY_ROLLBACK_TAG=
SANDBOX_IMAGE_REF=
SANDBOX_ROLLBACK_TAG=
META
(cd "$RB" && . "$REPO_ROOT/scripts/deploy-lib.sh" && restore_snapshot_images meta.env) >/dev/null 2>&1
assert_eq "$(cd "$RB" && . "$REPO_ROOT/scripts/deploy-lib.sh" && env_get ARTEX_TAG .env)" "$snap" "rollback pins snapshot tag"
assert_eq "$(cd "$RB" && . "$REPO_ROOT/scripts/deploy-lib.sh" && env_get ARTEX_GATEWAY_IMAGE .env)" "artex-rollback/gateway" "gateway repo pinned to local rollback image"
assert_eq "$(cat "$STATE_STUB/images/artex-rollback_gateway_${snap}" 2>/dev/null)" "sha256:gw0335" "gateway rollback tag points at local v0.3.35 image (not :latest)"
grep -q 'up -d --remove-orphans --no-build' "$REPO_ROOT/scripts/deploy-lib.sh" || fail "rollback compose up must use --no-build"
pass "rollback without gateway snapshot falls back to local target-version gateway"

# 6. Internal network has a fixed name that sorts before the sandbox network
#    (Docker picks the default route / published-port target by network name order).
awk '/^networks:/{n=1} n && /^  artex-internal:/{f=1} f && /name: artex-internal/{ok=1} END{exit !ok}' "$REPO_ROOT/docker-compose.yml" \
  || fail "docker-compose.yml must pin networks.artex-internal.name: artex-internal"
first="$(printf 'artex-sandbox\nartex-internal\n' | LC_ALL=C sort | head -n 1)"
assert_eq "$first" "artex-internal" "artex-internal sorts before default sandbox network name"
WARN_DIR="$TMP_DIR/netname"; mkdir -p "$WARN_DIR"
printf 'ARTEX_SANDBOX_NETWORK=aaa-sandbox\nPOSTGRES_PASSWORD=x\n' > "$WARN_DIR/.env"
(cd "$WARN_DIR" && . "$REPO_ROOT/scripts/deploy-lib.sh" && prepare_env_for_docker v0.3.35 .env) >/dev/null 2>"$TMP_DIR/netname.err" || true
assert_contains "$TMP_DIR/netname.err" "aaa-sandbox" "warns when custom sandbox network sorts before artex-internal"
pass "fixed internal network name keeps :8787 off the sandbox bridge"

# 7. git pull that updates the upgrade scripts re-executes update.sh with the new version (once)
UPSTREAM="$TMP_DIR/upstream"; CLONE="$TMP_DIR/clone"
mkdir -p "$UPSTREAM/scripts"
cp "$REPO_ROOT/update.sh" "$REPO_ROOT/install.sh" "$REPO_ROOT/.env.example" "$REPO_ROOT/docker-compose.yml" "$UPSTREAM/"
cp "$REPO_ROOT/scripts/deploy-lib.sh" "$REPO_ROOT/scripts/artex-sandbox-firewall.sh" "$UPSTREAM/scripts/"
(
  cd "$UPSTREAM" && git init -q -b main && git config user.email t@t && git config user.name t
  git add -A && git commit -qm base
)
git clone -q "$UPSTREAM" "$CLONE"
cat > "$CLONE/.env" <<'ENV'
ARTEX_IMAGE=ruoji6/artex
ARTEX_TAG=v0.3.32
POSTGRES_PASSWORD=pw
ENV
mkdir -p "$CLONE/data"
(
  cd "$UPSTREAM"
  printf '\nprintf "REEXEC_NEW_LIB_LOADED\\n" >&2\n' >> scripts/deploy-lib.sh
  git commit -qam "new deploy-lib"
)
printf 'ok\n' > "$STATE_STUB/health_mode"
( cd "$CLONE" && ARTEX_LANG=en ./update.sh --upgrade --tag v0.3.35 --yes ) >"$TMP_DIR/reexec.out" 2>&1 || { cat "$TMP_DIR/reexec.out"; fail "update.sh with self re-exec failed"; }
assert_contains "$TMP_DIR/reexec.out" "Upgrade scripts changed; re-running" "update.sh announces re-exec after git pull"
assert_eq "$(grep -c REEXEC_NEW_LIB_LOADED "$TMP_DIR/reexec.out")" "1" "new deploy-lib loaded exactly once (re-exec, no loop)"
assert_eq "$(cd "$CLONE" && . ./scripts/deploy-lib.sh 2>/dev/null && env_get ARTEX_TAG .env)" "v0.3.35" "re-executed run still applies requested tag"
# No script changes upstream -> no re-exec
( cd "$UPSTREAM" && echo "doc" > NOTES.md && git add NOTES.md && git commit -qm docs )
( cd "$CLONE" && ARTEX_LANG=en ./update.sh --upgrade --tag v0.3.35 --yes ) >"$TMP_DIR/reexec2.out" 2>&1 || { cat "$TMP_DIR/reexec2.out"; fail "update.sh second run failed"; }
grep -q "re-running" "$TMP_DIR/reexec2.out" && fail "must not re-exec when scripts are unchanged"
pass "update.sh re-executes itself once when git pull updates the upgrade scripts"

# 8. Hardened docker-socket-proxy compose invariants & guardrails
grep -Fq 'tecnativa/docker-socket-proxy' "$REPO_ROOT/docker-compose.yml" \
  && fail "docker-compose.yml must not use unauthenticated tecnativa/docker-socket-proxy"
assert_contains "$REPO_ROOT/docker-compose.yml" "ARTEX_DOCKER_PROXY_TOKEN" "docker-compose.yml must require ARTEX_DOCKER_PROXY_TOKEN"
assert_contains "$REPO_ROOT/docker-compose.yml" 'command: ["docker-proxy"]' "docker-compose.yml must run built-in docker-proxy"
if awk '
  /^  docker-socket-proxy:[[:space:]]*$/ { in_dsp=1; next }
  in_dsp && (/^  [a-zA-Z0-9_-]+:[[:space:]]*$/ || /^[a-zA-Z0-9_-]+:[[:space:]]*$/) { in_dsp=0 }
  in_dsp && /^[[:space:]]+ports:[[:space:]]*$/ { bad=1 }
  in_dsp && /^[[:space:]]*-[[:space:]]*artex-sandbox[[:space:]]*$/ { bad=1 }
  END { exit(bad ? 0 : 1) }
' "$REPO_ROOT/docker-compose.yml"; then
  fail "docker-socket-proxy in docker-compose.yml must not expose ports or join artex-sandbox"
fi

BAD_COMPOSE_DIR="$TMP_DIR/bad-compose"
mkdir -p "$BAD_COMPOSE_DIR"
cat > "$BAD_COMPOSE_DIR/old-tecnativa.yml" <<'YAML'
services:
  docker-socket-proxy:
    image: tecnativa/docker-socket-proxy:latest
  artex:
    environment:
      ARTEX_SANDBOX_MODE: docker
  artex-gateway:
    image: ruoji6/artex-gateway:latest
YAML
if ( cd "$BAD_COMPOSE_DIR" && . "$REPO_ROOT/scripts/deploy-lib.sh" && validate_sandbox_compose old-tecnativa.yml v0.3.36 ) >/dev/null 2>&1; then
  fail "validate_sandbox_compose must reject legacy tecnativa/docker-socket-proxy compose"
fi

cat > "$BAD_COMPOSE_DIR/exposed-proxy.yml" <<'YAML'
services:
  docker-socket-proxy:
    image: ruoji6/artex:latest
    environment:
      ARTEX_DOCKER_PROXY_TOKEN: tok
    ports:
      - "2375:2375"
    networks:
      - artex-internal
  artex:
    environment:
      ARTEX_SANDBOX_MODE: docker
  artex-gateway:
    image: ruoji6/artex-gateway:latest
YAML
if ( cd "$BAD_COMPOSE_DIR" && . "$REPO_ROOT/scripts/deploy-lib.sh" && validate_sandbox_compose exposed-proxy.yml v0.3.36 ) >/dev/null 2>&1; then
  fail "validate_sandbox_compose must reject docker-socket-proxy with published ports"
fi

cat > "$BAD_COMPOSE_DIR/sandbox-proxy.yml" <<'YAML'
services:
  docker-socket-proxy:
    image: ruoji6/artex:latest
    environment:
      ARTEX_DOCKER_PROXY_TOKEN: tok
    networks:
      - artex-internal
      - artex-sandbox
  artex:
    environment:
      ARTEX_SANDBOX_MODE: docker
  artex-gateway:
    image: ruoji6/artex-gateway:latest
YAML
if ( cd "$BAD_COMPOSE_DIR" && . "$REPO_ROOT/scripts/deploy-lib.sh" && validate_sandbox_compose sandbox-proxy.yml v0.3.36 ) >/dev/null 2>&1; then
  fail "validate_sandbox_compose must reject docker-socket-proxy attached to artex-sandbox"
fi
pass "hardened docker-socket-proxy compose invariants and upgrade guards"

# 6. wait_for_health must bypass http_proxy/all_proxy via --noproxy '*'
(
  cd "$WORK"
  printf 'ok\n' > "$STATE_STUB/health_mode"
  http_proxy="http://192.0.2.1:5330" https_proxy="http://192.0.2.1:5330" all_proxy="socks5://192.0.2.1:5330" \
    PATH="$BIN_STUB:$PATH" ARTEX_TEST_STUB_STATE="$STATE_STUB" \
    bash -c '. ./scripts/deploy-lib.sh && wait_for_health docker-compose.yml 6 http://127.0.0.1:8787/api/health'
) >/dev/null
assert_contains "$STATE_STUB/curl.log" "--noproxy *" "wait_for_health must pass --noproxy '*' to curl"
pass "wait_for_health bypasses shell proxy env vars with --noproxy '*'"

# 7. create_deploy_snapshot preserves docker-compose.yml.bak when upgrading from legacy tecnativa proxy
(
  cd "$WORK"
  printf 'tecnativa/docker-socket-proxy:latest\n' > "$STATE_STUB/dsp_image_ref"
  cat > docker-compose.yml.bak <<'YAML'
services:
  docker-socket-proxy:
    image: tecnativa/docker-socket-proxy:latest
YAML
  snap_legacy="$(PATH="$BIN_STUB:$PATH" ARTEX_TEST_STUB_STATE="$STATE_STUB" \
    bash -c '. ./scripts/deploy-lib.sh && create_deploy_snapshot upgrade 1')"
  assert_contains ".artex-deploy/snapshots/${snap_legacy}/docker-compose.yml" "tecnativa/docker-socket-proxy" \
    "snapshot must keep legacy compose from .bak while legacy tecnativa container is still running"
  rm -f docker-compose.yml.bak "$STATE_STUB/dsp_image_ref"
)
pass "create_deploy_snapshot preserves matching legacy compose for safe rollback"

# 8. wait_for_health treats HTTP 401 (Basic Auth enabled) as healthy, but rejects 403/500
(
  cd "$WORK"
  printf '401\n' > "$STATE_STUB/health_mode"
  PATH="$BIN_STUB:$PATH" ARTEX_TEST_STUB_STATE="$STATE_STUB" \
    bash -c '. ./scripts/deploy-lib.sh && wait_for_health docker-compose.yml 4 http://127.0.0.1:8787/api/health'
) >/dev/null
for bad_code in 403 500; do
  printf '%s\n' "$bad_code" > "$STATE_STUB/health_mode"
  if (
    cd "$WORK"
    PATH="$BIN_STUB:$PATH" ARTEX_TEST_STUB_STATE="$STATE_STUB" \
      bash -c '. ./scripts/deploy-lib.sh && wait_for_health docker-compose.yml 2 http://127.0.0.1:8787/api/health'
  ) >/dev/null 2>&1; then
    fail "wait_for_health must reject HTTP ${bad_code}"
  fi
done
printf 'ok\n' > "$STATE_STUB/health_mode"
pass "wait_for_health accepts HTTP 401 (Basic Auth) and rejects 403/500"

# 9. needs_internal_network_recreate catches drifted docker-socket-proxy even when postgres is already on artex-internal
(
  cd "$WORK"
  printf 'artex-internal \n' > "$STATE_STUB/pg_nets"
  printf 'artex_artex-internal \n' > "$STATE_STUB/dsp_nets"
  PATH="$BIN_STUB:$PATH" ARTEX_TEST_STUB_STATE="$STATE_STUB" \
    bash -c '. ./scripts/deploy-lib.sh && needs_internal_network_recreate docker-compose.yml' \
    || fail "needs_internal_network_recreate must trigger when docker-socket-proxy is still on legacy *_artex-internal"
  printf 'artex_default \n' > "$STATE_STUB/dsp_nets"
  PATH="$BIN_STUB:$PATH" ARTEX_TEST_STUB_STATE="$STATE_STUB" \
    bash -c '. ./scripts/deploy-lib.sh && needs_internal_network_recreate docker-compose.yml' \
    || fail "needs_internal_network_recreate must trigger when docker-socket-proxy is missing artex-internal"
  printf 'artex-internal \n' > "$STATE_STUB/dsp_nets"
  rm -f "$STATE_STUB/pg_nets" "$STATE_STUB/dsp_nets"
)
pass "needs_internal_network_recreate detects docker-socket-proxy network drift"

# 10. prepare_env_for_docker upgrades stale pinned ARTEX_TAG (<v0.3.36) to latest when compose uses built-in docker-proxy
(
  cd "$WORK"
  env_tmp="$TMP_DIR/stale-tag.env"
  cat > "$env_tmp" <<'ENV'
ARTEX_IMAGE=ruoji6/artex
ARTEX_TAG=v0.3.35
POSTGRES_PASSWORD=pw
ENV
  PATH="$BIN_STUB:$PATH" ARTEX_TEST_STUB_STATE="$STATE_STUB" \
    bash -c '. ./scripts/deploy-lib.sh && prepare_env_for_docker "" "'"$env_tmp"'"' >/dev/null 2>&1
  got_tag="$(. "$REPO_ROOT/scripts/deploy-lib.sh" && env_get ARTEX_TAG "$env_tmp")"
  assert_eq "$got_tag" "latest" "stale ARTEX_TAG=v0.3.35 must auto-upgrade to latest for built-in docker-proxy compose"
)
pass "prepare_env_for_docker auto-upgrades stale pre-v0.3.36 pinned tag"

# 11. verify_sandbox_proxy_network auto-repairs failed docker-socket-proxy DNS/ping via force-recreate
(
  cd "$WORK"
  printf 'ok\n' > "$STATE_STUB/health_mode"
  printf 'fail-once\n' > "$STATE_STUB/dsp_ping_mode"
  : > "$STATE_STUB/docker.log"
  PATH="$BIN_STUB:$PATH" ARTEX_TEST_STUB_STATE="$STATE_STUB" \
    bash -c '. ./scripts/deploy-lib.sh && ARTEX_SKIP_PULL=1 ARTEX_SKIP_FIREWALL=1 deploy_with_rollback ""' >/dev/null 2>&1
  assert_contains "$STATE_STUB/docker.log" "--force-recreate docker-socket-proxy artex" \
    "deploy_with_rollback must auto-recreate docker-socket-proxy and artex when proxy ping fails"
  rm -f "$STATE_STUB/dsp_ping_mode"
)
pass "deploy_with_rollback auto-repairs broken docker-socket-proxy DNS/network"

# 12. Digest-aware pull_docker_images skips unchanged images and pulls only changed ones
(
  DIG_DIR="$TMP_DIR/digest-check"
  mkdir -p "$DIG_DIR/scripts" "$STATE_STUB/repo_digests" "$STATE_STUB/remote_digests" "$STATE_STUB/remote_manifest"
  cp "$REPO_ROOT/docker-compose.yml" "$REPO_ROOT/update.sh" "$DIG_DIR/"
  cp "$REPO_ROOT/scripts/deploy-lib.sh" "$REPO_ROOT/scripts/artex-sandbox-firewall.sh" "$DIG_DIR/scripts/"
  cat > "$DIG_DIR/.env" <<'ENV'
POSTGRES_PASSWORD=pw
ARTEX_IMAGE=ruoji6/artex
ARTEX_GATEWAY_IMAGE=ruoji6/artex-gateway
ARTEX_SANDBOX_IMAGE=ruoji6/artex-sandbox:latest
ARTEX_TAG=latest
ARTEX_HOST_DATA_DIR=/tmp/artex-digest-data
ARTEX_GATEWAY_TOKEN=tok-gw
ARTEX_DOCKER_PROXY_TOKEN=tok-dsp
ENV

  seed_image() {
    local ref="$1" img_id="$2" local_dig="$3" remote_dig="$4"
    local k repo
    k="$(printf '%s' "$ref" | tr '/:' '__')"
    repo="${ref%:*}"
    printf '%s\n' "$img_id" > "$STATE_STUB/images/$k"
    printf '%s@%s\n' "$repo" "$local_dig" > "$STATE_STUB/repo_digests/$k"
    printf '%s\n' "$remote_dig" > "$STATE_STUB/remote_digests/$k"
  }

  d_pg="sha256:1111111111111111111111111111111111111111111111111111111111111111"
  d_artex="sha256:2222222222222222222222222222222222222222222222222222222222222222"
  d_artex_new="sha256:2222222222222222222222222222222222222222222222222222222222222299"
  d_gw="sha256:3333333333333333333333333333333333333333333333333333333333333333"
  d_sbx="sha256:4444444444444444444444444444444444444444444444444444444444444444"
  d_sbx_new="sha256:4444444444444444444444444444444444444444444444444444444444444499"
  d_pg_new="sha256:1111111111111111111111111111111111111111111111111111111111111199"

  # 12a. All four image digests match -> skip all pulls, still run compose up (config/compose-only upgrade)
  seed_image "postgres:16-alpine" "sha256:idpg" "$d_pg" "$d_pg"
  seed_image "ruoji6/artex:latest" "sha256:idartex" "$d_artex" "$d_artex"
  seed_image "ruoji6/artex-gateway:latest" "sha256:idgw" "$d_gw" "$d_gw"
  seed_image "ruoji6/artex-sandbox:latest" "sha256:idsbx" "$d_sbx" "$d_sbx"
  : > "$STATE_STUB/docker.log"
  printf 'ok\n' > "$STATE_STUB/health_mode"
  ( cd "$DIG_DIR" && ARTEX_LANG=en ARTEX_SKIP_FIREWALL=1 bash -c '. ./scripts/deploy-lib.sh && deploy_with_rollback ""' ) >"$TMP_DIR/dig-same.out" 2>&1
  if grep -Eq '^pull |^compose .* pull' "$STATE_STUB/docker.log"; then
    cat "$STATE_STUB/docker.log" >&2
    fail "unchanged digests must skip all docker pulls"
  fi
  assert_contains "$STATE_STUB/docker.log" "compose -f docker-compose.yml up -d --remove-orphans" \
    "compose up must still run when images are skipped so compose/env changes recreate containers"
  assert_contains "$TMP_DIR/dig-same.out" "skipping pull: postgres:16-alpine" "logs skip for postgres"
  assert_contains "$TMP_DIR/dig-same.out" "skipping pull: ruoji6/artex:latest" "logs skip for artex"
  assert_contains "$TMP_DIR/dig-same.out" "skipping pull: ruoji6/artex-gateway:latest" "logs skip for artex-gateway"
  assert_contains "$TMP_DIR/dig-same.out" "skipping pull: ruoji6/artex-sandbox:latest" "logs skip for artex-sandbox"

  # 12b. Only artex, postgres, and sandbox digests changed -> pull ONLY those three, skip artex-gateway
  seed_image "postgres:16-alpine" "sha256:idpg" "$d_pg" "$d_pg_new"
  seed_image "ruoji6/artex:latest" "sha256:idartex" "$d_artex" "$d_artex_new"
  seed_image "ruoji6/artex-gateway:latest" "sha256:idgw" "$d_gw" "$d_gw"
  seed_image "ruoji6/artex-sandbox:latest" "sha256:idsbx" "$d_sbx" "$d_sbx_new"
  : > "$STATE_STUB/docker.log"
  ( cd "$DIG_DIR" && ARTEX_LANG=en bash -c '. ./scripts/deploy-lib.sh && pull_docker_images' ) >"$TMP_DIR/dig-diff.out" 2>&1
  assert_contains "$STATE_STUB/docker.log" "pull postgres:16-alpine" "changed postgres digest must pull"
  assert_contains "$STATE_STUB/docker.log" "pull ruoji6/artex:latest" "changed artex digest must pull"
  assert_contains "$STATE_STUB/docker.log" "pull ruoji6/artex-sandbox:latest" "changed sandbox digest must pull"
  if grep -Fq "pull ruoji6/artex-gateway:latest" "$STATE_STUB/docker.log"; then
    fail "unchanged artex-gateway digest must not be pulled"
  fi

  # 12c. --skip-pull (ARTEX_SKIP_PULL=1) skips remote digest inspection and pull completely
  : > "$STATE_STUB/docker.log"
  ( cd "$DIG_DIR" && ARTEX_LANG=en ARTEX_SKIP_PULL=1 bash -c '. ./scripts/deploy-lib.sh && pull_docker_images' ) >"$TMP_DIR/dig-skip.out" 2>&1
  if grep -Eq 'imagetools|manifest|^pull ' "$STATE_STUB/docker.log"; then
    cat "$STATE_STUB/docker.log" >&2
    fail "ARTEX_SKIP_PULL=1 must skip remote digest checks and pulls"
  fi

  # 12d. Fallback to docker manifest inspect -v when buildx is unavailable
  touch "$STATE_STUB/disable_buildx"
  cat > "$STATE_STUB/remote_manifest/ruoji6_artex_latest" <<JSON
[
  {
    "Ref": "docker.io/ruoji6/artex:latest@sha256:aaaa",
    "Descriptor": {
      "digest": "${d_artex}",
      "platform": { "architecture": "amd64", "os": "linux" }
    },
    "SchemaV2Manifest": {
      "config": { "digest": "sha256:idartex" }
    }
  }
]
JSON
  seed_image "ruoji6/artex:latest" "sha256:idartex" "$d_artex" "$d_artex"
  : > "$STATE_STUB/docker.log"
  ( cd "$DIG_DIR" && ARTEX_LANG=en bash -c '. ./scripts/deploy-lib.sh && pull_image_if_changed ruoji6/artex:latest' ) >"$TMP_DIR/dig-fb.out" 2>&1
  if grep -Fq "pull ruoji6/artex:latest" "$STATE_STUB/docker.log"; then
    fail "manifest inspect fallback must skip pull when digest matches"
  fi
  # When remote inspection fails completely, fail-safe and pull
  rm -f "$STATE_STUB/remote_manifest/ruoji6_artex_latest"
  : > "$STATE_STUB/docker.log"
  ( cd "$DIG_DIR" && ARTEX_LANG=en bash -c '. ./scripts/deploy-lib.sh && pull_image_if_changed ruoji6/artex:latest' ) >"$TMP_DIR/dig-fail.out" 2>&1
  assert_contains "$STATE_STUB/docker.log" "pull ruoji6/artex:latest" "failed remote inspect must conservatively fall back to docker pull"
  rm -f "$STATE_STUB/disable_buildx"
)
pass "digest-aware image pull skipping (same skips, changed pulls, --skip-pull, manifest fallback)"

# 13. git pull conflict auto-backup & overwrite for managed deploy scripts/compose only
(
  # 13a. Managed tracked edits (docker-compose.yml, update.sh) + untracked collisions (scripts/*)
  UP13="$TMP_DIR/up13"; CL13="$TMP_DIR/cl13"
  mkdir -p "$UP13/server"
  cp "$REPO_ROOT/update.sh" "$REPO_ROOT/install.sh" "$REPO_ROOT/.env.example" "$REPO_ROOT/docker-compose.yml" "$UP13/"
  printf 'package server\n// base\n' > "$UP13/server/foo.go"
  (
    cd "$UP13" && git init -q -b main && git config user.email t@t && git config user.name t
    git add -A && git commit -qm "legacy base without scripts/"
  )
  git clone -q "$UP13" "$CL13"
  cat > "$CL13/.env" <<'ENV'
ARTEX_IMAGE=ruoji6/artex
ARTEX_TAG=v0.3.32
POSTGRES_PASSWORD=pw
ENV
  mkdir -p "$CL13/data" "$CL13/scripts"
  # Upstream adds scripts/deploy-lib.sh & scripts/artex-sandbox-firewall.sh and updates compose + update.sh
  mkdir -p "$UP13/scripts"
  cp "$REPO_ROOT/scripts/deploy-lib.sh" "$REPO_ROOT/scripts/artex-sandbox-firewall.sh" "$UP13/scripts/"
  printf '\nprintf "RECOVERED_NEW_LIB_LOADED\\n" >&2\n' >> "$UP13/scripts/deploy-lib.sh"
  printf '\n# upstream-compose-update\n' >> "$UP13/docker-compose.yml"
  printf '\n# upstream-update-script\n' >> "$UP13/update.sh"
  ( cd "$UP13" && git add -A && git commit -qm "add scripts and update compose/update.sh" )

  # Clone has local edits on tracked docker-compose.yml & update.sh, plus untracked scripts/*
  printf '\n# custom-port-marker\n' >> "$CL13/docker-compose.yml"
  printf '\n# local-update-edit\n' >> "$CL13/update.sh"
  cp "$REPO_ROOT/scripts/deploy-lib.sh" "$CL13/scripts/deploy-lib.sh"
  printf '\n# stale-untracked-lib\n' >> "$CL13/scripts/deploy-lib.sh"
  printf '#!/bin/sh\n# stale-untracked-fw\n' > "$CL13/scripts/artex-sandbox-firewall.sh"

  printf 'ok\n' > "$STATE_STUB/health_mode"
  ( cd "$CL13" && ARTEX_LANG=en ./update.sh --upgrade --tag v0.3.39 --yes ) >"$TMP_DIR/rec13a.out" 2>&1 \
    || { cat "$TMP_DIR/rec13a.out"; fail "13a: update.sh conflict recovery failed"; }

  assert_eq "$(cd "$CL13" && git rev-parse HEAD)" "$(cd "$UP13" && git rev-parse HEAD)" \
    "13a: HEAD must fast-forward to upstream after overwriting managed conflicts"
  assert_eq "$(cd "$CL13" && git status --porcelain --untracked-files=no)" "" \
    "13a: tracked working tree must be clean after recovery"
  assert_contains "$TMP_DIR/rec13a.out" "RECOVERED_NEW_LIB_LOADED" "13a: must re-exec with new deploy-lib"
  assert_contains "$TMP_DIR/rec13a.out" "Backed up overwritten files to .artex-deploy/pull-backups/" "13a: logs backup path"
  assert_contains "$TMP_DIR/rec13a.out" "If you customized host ports or mounts in docker-compose.yml" "13a: reminds user about compose backup"
  bak_dir="$(ls -1dt "$CL13/.artex-deploy/pull-backups"/*/ | head -n 1)"
  assert_contains "${bak_dir}/docker-compose.yml" "# custom-port-marker" "13a: backed up local docker-compose.yml"
  assert_contains "${bak_dir}/update.sh" "# local-update-edit" "13a: backed up local update.sh"
  assert_contains "${bak_dir}/scripts/deploy-lib.sh" "# stale-untracked-lib" "13a: backed up untracked deploy-lib.sh"
  assert_contains "${bak_dir}/scripts/artex-sandbox-firewall.sh" "# stale-untracked-fw" "13a: backed up untracked firewall script"

  # 13b. Non-deployment source file conflict must NOT be auto-overwritten
  printf 'package server\n// upstream-change\n' > "$UP13/server/foo.go"
  printf '\n# upstream-update-2\n' >> "$UP13/update.sh"
  ( cd "$UP13" && git commit -qam "upstream source + update.sh change" )
  before_13b="$(cd "$CL13" && git rev-parse HEAD)"
  printf 'package server\n// local-dev-change\n' > "$CL13/server/foo.go"
  printf '\n# local-update-edit-2\n' >> "$CL13/update.sh"
  ( cd "$CL13" && ARTEX_LANG=en ./update.sh --upgrade --tag v0.3.39 --yes ) >"$TMP_DIR/rec13b.out" 2>&1 \
    || { cat "$TMP_DIR/rec13b.out"; fail "13b: update.sh should still continue with warning on non-deploy conflict"; }
  assert_eq "$(cd "$CL13" && git rev-parse HEAD)" "$before_13b" "13b: HEAD must not move when source file conflicts"
  assert_contains "$CL13/server/foo.go" "// local-dev-change" "13b: local source file edit must be preserved"
  assert_contains "$TMP_DIR/rec13b.out" "Refusing to auto-overwrite non-deployment local changes/conflicts: server/foo.go" \
    "13b: warns about refused non-deployment file"

  # 13c. Diverged local commit must NOT be reset
  ( cd "$CL13" && git checkout -- server/foo.go update.sh && git pull -q --ff-only )
  ( cd "$CL13" && printf '\n# local-commit\n' >> update.sh && git commit -qam "local diverged commit" )
  local_commit_13c="$(cd "$CL13" && git rev-parse HEAD)"
  ( cd "$UP13" && printf '\n# upstream-diverged\n' >> update.sh && git commit -qam "upstream diverged commit" )
  ( cd "$CL13" && ARTEX_LANG=en ./update.sh --upgrade --tag v0.3.39 --yes ) >"$TMP_DIR/rec13c.out" 2>&1 \
    || { cat "$TMP_DIR/rec13c.out"; fail "13c: update.sh should continue with warning on diverged branch"; }
  assert_eq "$(cd "$CL13" && git rev-parse HEAD)" "$local_commit_13c" "13c: diverged local commit must not be reset"
  assert_contains "$TMP_DIR/rec13c.out" "git pull could not fast-forward" "13c: warns about diverged branch"
)
pass "git pull conflict auto-backup and overwrite for managed deploy scripts (preserving source & diverged commits)"

# 14. artex-perms and artex capability / isolation invariants (#291)
(
  compose_service_block() {
    awk -v svc="$1" '
      /^services:[[:space:]]*$/ { in_services=1; next }
      in_services && /^[a-zA-Z0-9_-]+:[[:space:]]*$/ { in_services=0; in_svc=0 }
      in_services && $0 ~ ("^  " svc ":[[:space:]]*$") { in_svc=1; next }
      in_svc && /^  [a-zA-Z0-9_-]+:[[:space:]]*$/ { in_svc=0 }
      in_svc { print }
    ' "$REPO_ROOT/docker-compose.yml"
  }
  compose_service_list() {
    compose_service_block "$1" | awk -v key="$2" '
      $0 ~ ("^    " key ":[[:space:]]*$") { in_key=1; next }
      in_key && /^    [a-zA-Z0-9_-]+:/ { in_key=0 }
      in_key && /^[[:space:]]*-[[:space:]]+/ {
        line=$0
        sub(/^[[:space:]]*-[[:space:]]+/, "", line)
        sub(/[[:space:]]*#.*$/, "", line)
        sub(/[[:space:]]+$/, "", line)
        print line
      }
    '
  }

  perms_cap_drop="$(compose_service_list artex-perms cap_drop)"
  assert_eq "$perms_cap_drop" "ALL" "artex-perms must retain cap_drop: [ALL]"

  perms_cap_add="$(compose_service_list artex-perms cap_add | LC_ALL=C sort | tr '\n' ',' | sed 's/,$//')"
  assert_eq "$perms_cap_add" "CHOWN,DAC_OVERRIDE,DAC_READ_SEARCH" \
    "artex-perms must add only CHOWN, DAC_OVERRIDE, and DAC_READ_SEARCH"

  perms_volumes="$(compose_service_list artex-perms volumes | tr '\n' ',' | sed 's/,$//')"
  assert_eq "$perms_volumes" "./data:/app/data,./skills:/app/skills" \
    "artex-perms must keep minimal ./data and ./skills mounts"

  compose_service_block artex-perms | grep -Eq '^    network_mode:[[:space:]]*none[[:space:]]*$' \
    || fail "artex-perms must keep network_mode: none"

  artex_cap_drop="$(compose_service_list artex cap_drop)"
  assert_eq "$artex_cap_drop" "ALL" "artex must retain cap_drop: [ALL]"

  artex_cap_add="$(compose_service_list artex cap_add)"
  assert_eq "$artex_cap_add" "" "artex must not add capabilities (including DAC_OVERRIDE)"

  compose_service_block artex | grep -Fq 'DAC_OVERRIDE' \
    && fail "artex must not reference DAC_OVERRIDE"
  compose_service_block artex | grep -Eq '^      - no-new-privileges:true[[:space:]]*$' \
    || fail "artex must retain no-new-privileges:true"
)
pass "artex-perms DAC_OVERRIDE capability and artex cap_drop isolation invariants"

# 15. Recording proxy binding invariant (#273): :8788 must not be published on 0.0.0.0.
(
  assert_contains "$REPO_ROOT/docker-compose.yml" '- "8787:8787"' \
    "web UI :8787 stays published as-is"
  assert_contains "$REPO_ROOT/docker-compose.yml" '- "${ARTEX_SANDBOX_GATEWAY:-172.30.0.1}:8788:8788"' \
    "artex must publish :8788 only on the sandbox bridge gateway"
  if grep -Eq '^[[:space:]]*-[[:space:]]+"8788:8788"[[:space:]]*$' "$REPO_ROOT/docker-compose.yml"; then
    fail "artex must not publish :8788 on 0.0.0.0 (open proxy, #273)"
  fi
  assert_contains "$REPO_ROOT/docker-compose.yml" \
    'ARTEX_GATEWAY_MITM_ADDR: ${ARTEX_SANDBOX_GATEWAY:-172.30.0.1}:8788' \
    "artex-gateway MITM address must follow the sandbox bridge gateway"
)
pass "recording proxy :8788 binds to the sandbox bridge gateway, not 0.0.0.0 (#273)"

echo "ALL DEPLOY/UPGRADE/ROLLBACK TESTS PASSED"
