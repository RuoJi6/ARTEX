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
    [ "${1:-}" = "-i" ] && shift
    shift # cid
    cmd="${1:-}"
    if [ "$cmd" = "pg_dump" ]; then
      echo "-- mock pg_dump snapshot"
      echo "CREATE TABLE test_ok(id int);"
    elif [ "$cmd" = "psql" ]; then
      cat >/dev/null || true
    fi
    exit 0 ;;
esac
exit 0
STUB
chmod +x "$BIN_STUB/docker"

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

echo "ALL DEPLOY/UPGRADE/ROLLBACK TESTS PASSED"
