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
  info)
    fmt="${3:-}"
    case "$fmt" in
      *OSType*)          [ -f "$STATE/daemon_ostype" ] && cat "$STATE/daemon_ostype" || echo "linux" ;;
      *OperatingSystem*) [ -f "$STATE/daemon_os" ] && cat "$STATE/daemon_os" || echo "Linux" ;;
    esac
    exit 0 ;;
  run)
    if [ -f "$STATE/gateway_probe_exit" ]; then
      exit "$(cat "$STATE/gateway_probe_exit")"
    fi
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
      ref="${!#}"
      k="$(norm_key "$ref")"
      if [ -f "$STATE/images/$k" ]; then
        cat "$STATE/images/$k"
        exit 0
      fi
      exit 1
    fi ;;
  inspect)
    fmt="$3"; cid="$4"
    case "$cid:$fmt" in
      cid-artex:*Config.Image*) cat "$STATE/artex_image_ref" ;;
      cid-artex:*.Image*)       cat "$STATE/artex_image_id" ;;
      cid-artex:*State.Status*) echo "running" ;;
      cid-gw:*Config.Image*)    echo "ruoji6/artex-gateway:latest" ;;
      cid-gw:*.Image*)          echo "sha256:old0332gw" ;;
      cid-pg:*State.Running*)   echo "true" ;;
    esac
    exit 0 ;;
  exec)
    shift
    has_stdin=0
    [ "${1:-}" = "-i" ] && { has_stdin=1; shift; }
    shift # cid
    cmd="${1:-}"
    if [ "$cmd" = "pg_dump" ]; then
      echo "-- mock pg_dump snapshot"
      echo "CREATE TABLE test_ok(id int);"
    elif [ "$cmd" = "psql" ] && [ "$has_stdin" -eq 1 ]; then
      cat >/dev/null || true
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
mode="$(cat "$STATE/health_mode")"
if [ "$mode" = "fail-once" ]; then
  printf 'ok\n' > "$STATE/health_mode"
  exit 22
fi
[ "$mode" = "ok" ] && { echo '{"ok":true}'; exit 0; }
exit 22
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

# 8. macOS (Darwin) interactive install, Docker Desktop adaptation, gateway fallback & BSD subnet detection
MAC_BIN="$TMP_DIR/mac-bin"
mkdir -p "$MAC_BIN"
cat > "$MAC_BIN/uname" <<'STUB'
#!/usr/bin/env bash
echo "Darwin"
STUB
chmod +x "$MAC_BIN/uname"

# 8a. Interactive ./install.sh on Darwin + OrbStack succeeds without cancellation prompt
MAC_ORB="$TMP_DIR/mac-orb"
mkdir -p "$MAC_ORB/scripts"
cp "$REPO_ROOT/install.sh" "$REPO_ROOT/.env.example" "$REPO_ROOT/docker-compose.yml" "$MAC_ORB/"
cp "$REPO_ROOT/scripts/deploy-lib.sh" "$REPO_ROOT/scripts/artex-sandbox-firewall.sh" "$MAC_ORB/scripts/"
chmod +x "$MAC_ORB/install.sh" "$MAC_ORB/scripts/deploy-lib.sh" "$MAC_ORB/scripts/artex-sandbox-firewall.sh"
printf 'linux\n' > "$STATE_STUB/daemon_ostype"
printf 'OrbStack\n' > "$STATE_STUB/daemon_os"
printf 'sha256:gwlatest\n' > "$STATE_STUB/images/ruoji6_artex-gateway_latest"
rm -f "$STATE_STUB/gateway_probe_exit"
printf 'ok\n' > "$STATE_STUB/health_mode"
# Simulate user typing "1" (Docker deploy), Enter (random PG password), Enter (empty API key)
printf '1\n\n\n' | ( cd "$MAC_ORB" && PATH="$MAC_BIN:$PATH" ARTEX_LANG=zh ./install.sh ) >"$TMP_DIR/mac-orb.out" 2>&1
assert_contains "$TMP_DIR/mac-orb.out" "OrbStack" "Darwin install detects OrbStack Linux runtime"
assert_eq "$(cd "$MAC_ORB" && . ./scripts/deploy-lib.sh && env_get ARTEX_SANDBOX_MODE .env)" "docker" "Darwin interactive install sets ARTEX_SANDBOX_MODE=docker"
assert_eq "$(cd "$MAC_ORB" && . ./scripts/deploy-lib.sh && env_get ARTEX_SANDBOX_TRANSPARENT .env)" "true" "OrbStack keeps ARTEX_SANDBOX_TRANSPARENT=true"

# 8b. Darwin + Docker Desktop auto-configures host.docker.internal gateway endpoints
MAC_DD="$TMP_DIR/mac-dd"
mkdir -p "$MAC_DD/scripts"
cp "$REPO_ROOT/install.sh" "$REPO_ROOT/update.sh" "$REPO_ROOT/.env.example" "$REPO_ROOT/docker-compose.yml" "$MAC_DD/"
cp "$REPO_ROOT/scripts/deploy-lib.sh" "$REPO_ROOT/scripts/artex-sandbox-firewall.sh" "$MAC_DD/scripts/"
chmod +x "$MAC_DD/install.sh" "$MAC_DD/update.sh" "$MAC_DD/scripts/deploy-lib.sh"
printf 'Docker Desktop\n' > "$STATE_STUB/daemon_os"
( cd "$MAC_DD" && PATH="$MAC_BIN:$PATH" ARTEX_LANG=zh ./install.sh --docker --yes ) >"$TMP_DIR/mac-dd.out" 2>&1
assert_eq "$(cd "$MAC_DD" && . ./scripts/deploy-lib.sh && env_get ARTEX_GATEWAY_CONTROL_URL .env)" "http://host.docker.internal:8787" "Docker Desktop sets ARTEX_GATEWAY_CONTROL_URL"
assert_eq "$(cd "$MAC_DD" && . ./scripts/deploy-lib.sh && env_get ARTEX_GATEWAY_MITM_ADDR .env)" "host.docker.internal:8788" "Docker Desktop sets ARTEX_GATEWAY_MITM_ADDR"

# 8c. Gateway probe failure (e.g. Docker Desktop L4 hostnet or missing TUN) falls back cleanly, and recovers when fixed
printf '2\n' > "$STATE_STUB/gateway_probe_exit"
: > "$STATE_STUB/docker.log"
MAC_FB="$TMP_DIR/mac-fb"
mkdir -p "$MAC_FB/scripts"
cp "$REPO_ROOT/install.sh" "$REPO_ROOT/update.sh" "$REPO_ROOT/.env.example" "$REPO_ROOT/docker-compose.yml" "$MAC_FB/"
cp "$REPO_ROOT/scripts/deploy-lib.sh" "$REPO_ROOT/scripts/artex-sandbox-firewall.sh" "$MAC_FB/scripts/"
chmod +x "$MAC_FB/install.sh" "$MAC_FB/update.sh" "$MAC_FB/scripts/deploy-lib.sh"
( cd "$MAC_FB" && PATH="$MAC_BIN:$PATH" ARTEX_LANG=zh ./install.sh --docker --yes ) >"$TMP_DIR/mac-fb.out" 2>&1
assert_eq "$(cd "$MAC_FB" && . ./scripts/deploy-lib.sh && env_get ARTEX_SANDBOX_TRANSPARENT .env)" "false" "failed gateway probe disables ARTEX_SANDBOX_TRANSPARENT"
assert_eq "$(cd "$MAC_FB" && . ./scripts/deploy-lib.sh && env_get ARTEX_GATEWAY_AUTO_DISABLED .env)" "1" "marks ARTEX_GATEWAY_AUTO_DISABLED=1"
assert_contains "$STATE_STUB/docker.log" "compose -f docker-compose.yml up -d --remove-orphans postgres docker-socket-proxy artex" "starts compose without artex-gateway on probe fallback"

# Recover when gateway capability becomes available on subsequent upgrade
rm -f "$STATE_STUB/gateway_probe_exit"
: > "$STATE_STUB/docker.log"
( cd "$MAC_FB" && PATH="$MAC_BIN:$PATH" ./update.sh --upgrade --tag latest --skip-git-pull --yes ) >/dev/null 2>&1
assert_eq "$(cd "$MAC_FB" && . ./scripts/deploy-lib.sh && env_get ARTEX_SANDBOX_TRANSPARENT .env)" "true" "restores ARTEX_SANDBOX_TRANSPARENT=true once probe passes"
assert_contains "$STATE_STUB/docker.log" "compose -f docker-compose.yml up -d --remove-orphans" "starts full compose stack after recovery"

# 8d. Non-Linux container OS (e.g. Windows native containers) fails fast
printf 'windows\n' > "$STATE_STUB/daemon_ostype"
if ( cd "$MAC_DD" && PATH="$MAC_BIN:$PATH" ARTEX_LANG=zh ./install.sh --docker --yes 2>"$TMP_DIR/win-ct.err" ); then
  fail "Windows container mode should be rejected"
fi
assert_contains "$TMP_DIR/win-ct.err" "Linux 容器模式" "rejects non-Linux Docker container OS"
printf 'linux\n' > "$STATE_STUB/daemon_ostype"
printf 'Linux\n' > "$STATE_STUB/daemon_os"

# 8e. BSD / macOS ifconfig + netstat CIDR extraction detects LAN & VPN subnet conflicts
BSD_BIN="$TMP_DIR/bsd-bin"
mkdir -p "$BSD_BIN"
cat > "$BSD_BIN/ip" <<'STUB'
#!/usr/bin/env bash
exit 1
STUB
cat > "$BSD_BIN/ifconfig" <<'STUB'
#!/usr/bin/env bash
cat <<'OUT'
lo0: flags=8049<UP,LOOPBACK,RUNNING,MULTICAST> mtu 16384
	inet 127.0.0.1 netmask 0xff000000
en0: flags=8863<UP,BROADCAST,SMART,RUNNING,SIMPLEX,MULTICAST> mtu 1500
	inet 172.30.5.12 netmask 0xffff0000 broadcast 172.30.255.255
OUT
STUB
cat > "$BSD_BIN/netstat" <<'STUB'
#!/usr/bin/env bash
cat <<'OUT'
Routing tables

Internet:
Destination        Gateway            Flags               Netif Expire
default            172.30.0.1         UGScg                 en0
10.230/16          utun3              USc                 utun3
192.168.5          link#12            UCS                   en0
OUT
STUB
chmod +x "$BSD_BIN/ip" "$BSD_BIN/ifconfig" "$BSD_BIN/netstat"
BSD_DIR="$TMP_DIR/bsd-sub"
mkdir -p "$BSD_DIR"
rm -f "$STATE_STUB/networks"
( cd "$BSD_DIR" && export PATH="$BSD_BIN:$PATH" && . "$REPO_ROOT/scripts/deploy-lib.sh" && ensure_sandbox_subnet .env ) 2>/dev/null
assert_eq "$(cd "$BSD_DIR" && . "$REPO_ROOT/scripts/deploy-lib.sh" && env_get ARTEX_SANDBOX_SUBNET .env)" "10.231.0.0/16" "BSD ifconfig/netstat skips 172.30/16 LAN and 10.230/16 VPN"
assert_eq "$(cd "$BSD_DIR" && . "$REPO_ROOT/scripts/deploy-lib.sh" && env_get ARTEX_SANDBOX_GATEWAY .env)" "10.231.0.1" "BSD subnet conflict sets matching gateway"
pass "macOS/Darwin interactive install, Docker Desktop adaptation, gateway fallback & BSD subnet detection"

echo "ALL DEPLOY/UPGRADE/ROLLBACK TESTS PASSED"
