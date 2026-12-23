#!/usr/bin/env bash
# @@License : WTFPL
# Full system-container integration tests for systemd and OpenRC.

set -euo pipefail

MODE="${1:-all}"
case "$MODE" in
  systemd | openrc) MODES="$MODE" ;;
  all) MODES="systemd openrc" ;;
  *)
    echo "Usage: $0 [systemd|openrc|all]" >&2
    exit 2
    ;;
esac

if ! command -v incus >/dev/null 2>&1; then
  echo "ERROR: Incus is required for tests/incus.sh" >&2
  exit 69
fi

PROJECT_DIR=$(git rev-parse --show-toplevel)
PROJECT_NAME=$(awk '/^## Project variables/{inside=1; next} /^## /{inside=0} inside && /^project_name:[[:space:]]*/{sub(/^project_name:[[:space:]]*/, ""); print; exit}' "$PROJECT_DIR/IDEA.md")
PROJECT_ORG=$(awk '/^## Project variables/{inside=1; next} /^## /{inside=0} inside && /^project_org:[[:space:]]*/{sub(/^project_org:[[:space:]]*/, ""); print; exit}' "$PROJECT_DIR/IDEA.md")
INTERNAL_NAME=$(awk '/^## Project variables/{inside=1; next} /^## /{inside=0} inside && /^internal_name:[[:space:]]*/{sub(/^internal_name:[[:space:]]*/, ""); print; exit}' "$PROJECT_DIR/IDEA.md")
REMOTE=$(git -C "$PROJECT_DIR" remote get-url origin 2>/dev/null || true)
if [ -z "$PROJECT_NAME" ]; then
  PROJECT_NAME=$(printf '%s\n' "$REMOTE" | sed -E 's|.*/([^/]+)(\.git)?$|\1|')
  [ -n "$PROJECT_NAME" ] || PROJECT_NAME=$(basename "$PROJECT_DIR")
fi
if [ -z "$PROJECT_ORG" ]; then
  PROJECT_ORG=$(printf '%s\n' "$REMOTE" | sed -E 's|.*/([^/]+)/[^/]+(\.git)?$|\1|')
  [ -n "$PROJECT_ORG" ] || PROJECT_ORG=$(basename "$(dirname "$PROJECT_DIR")")
fi
if [ -z "$INTERNAL_NAME" ]; then INTERNAL_NAME="$PROJECT_NAME"; fi

API_VERSION="${API_VERSION:-v1}"
INCUS_CPUS="${INCUS_CPUS:-2}"
INCUS_MEM="${INCUS_MEM:-4GiB}"
INCUS_CPU_PRIORITY="${INCUS_CPU_PRIORITY:-2}"
DOCKER_MEM="${DOCKER_MEM:-4g}"
DOCKER_CPUS="${DOCKER_CPUS:-2}"
DOCKER_CPU_SHARES="${DOCKER_CPU_SHARES:-256}"
DOCKER_TIMEOUT="${DOCKER_TIMEOUT:-3600}"
INCUS_OP_TIMEOUT="${INCUS_OP_TIMEOUT:-120}"
INCUS_INSTALL_TIMEOUT="${INCUS_INSTALL_TIMEOUT:-600}"
INCUS_TEST_TIMEOUT="${INCUS_TEST_TIMEOUT:-1800}"
TOR_WAIT="${TOR_WAIT:-300}"
I2P_WAIT="${I2P_WAIT:-600}"
INCUS_DNS_SERVER="${INCUS_DNS_SERVER:-}"
PROJECT_TMP_DIR="${PROJECT_TMP_DIR:-${TMPDIR:-$HOME/.local/tmp}/${PROJECT_ORG}/${INTERNAL_NAME}}"
mkdir -p "$PROJECT_TMP_DIR/runs"
TEST_TEMP_DIR=$(mktemp -d "$PROJECT_TMP_DIR/runs/${INTERNAL_NAME}-XXXXXX")
chmod 700 "$TEST_TEMP_DIR"
BUILD_DIR="$PROJECT_TMP_DIR/go/bin"
CONTAINER_NAME=""
BUILD_CONTAINER_NAME=""
RUN_DIRS=()

cleanup() {
  result=$?
  if [ -n "$BUILD_CONTAINER_NAME" ]; then
    timeout 60 docker rm -f "$BUILD_CONTAINER_NAME" >/dev/null 2>&1 || true
  fi
  if [ -n "$CONTAINER_NAME" ]; then
    timeout 60 incus delete "$CONTAINER_NAME" --force 2>/dev/null || true
  fi
  if [ -d "$TEST_TEMP_DIR" ]; then
    rm -r -- "$TEST_TEMP_DIR"
  fi
  for run_dir in "${RUN_DIRS[@]}"; do
    if [ -d "$run_dir" ]; then
      rm -r -- "$run_dir"
    fi
  done
  return "$result"
}
trap cleanup EXIT INT TERM

incus_exec() {
  local limit="$1"
  shift
  timeout "$limit" incus exec "$CONTAINER_NAME" -- "$@"
}

GO_CACHE="${GO_CACHE:-$PROJECT_TMP_DIR/go/mod}"
GO_BUILD="${GO_BUILD:-$PROJECT_TMP_DIR/go/build}"
BUILD_VERSION="${VERSION:-}"
if [ -z "$BUILD_VERSION" ] && [ -r "$PROJECT_DIR/release.txt" ]; then
  BUILD_VERSION=$(tr -d '[:space:]' <"$PROJECT_DIR/release.txt")
fi
if [ -z "$BUILD_VERSION" ]; then
  BUILD_VERSION=$(git -C "$PROJECT_DIR" rev-parse --short=7 HEAD 2>/dev/null || printf 'devel')
fi
BUILD_COMMIT_ID=$(git -C "$PROJECT_DIR" rev-parse --short=7 HEAD 2>/dev/null || printf 'N/A')
BUILD_EPOCH=$(date -u +%s)
if [ -r "$PROJECT_DIR/site.txt" ]; then
  OFFICIAL_SITE=$(cat "$PROJECT_DIR/site.txt")
else
  OFFICIAL_SITE="${OFFICIAL_SITE:-}"
fi
mkdir -p "$GO_CACHE" "$GO_BUILD" "$BUILD_DIR"
BUILD_CONTAINER_NAME="${PROJECT_NAME}-$(od -An -N4 -tx1 /dev/urandom | tr -d '[:space:]')"
# Guest-side variable expansion inside the one build phase is intentional.
# shellcheck disable=SC2016
timeout -k 30 "$DOCKER_TIMEOUT" docker run --rm --no-healthcheck \
  --name "$BUILD_CONTAINER_NAME" \
  --memory="$DOCKER_MEM" --cpus="$DOCKER_CPUS" --cpu-shares="$DOCKER_CPU_SHARES" \
  -v "$PROJECT_DIR:/app:ro" \
  -v "$BUILD_DIR:/build" \
  -v "$GO_CACHE:/usr/local/share/go/pkg/mod" \
  -v "$GO_BUILD:/usr/local/share/go/cache" \
  -w /app -e CGO_ENABLED=0 -e GOFLAGS=-buildvcs=false \
  -e PROJECT_NAME="$PROJECT_NAME" -e BUILD_VERSION="$BUILD_VERSION" \
  -e BUILD_COMMIT_ID="$BUILD_COMMIT_ID" -e BUILD_EPOCH="$BUILD_EPOCH" \
  -e OFFICIAL_SITE="$OFFICIAL_SITE" \
  casjaysdev/go:latest sh -ec '
    go mod download
    LDFLAGS="-X main.Version=$BUILD_VERSION -X main.CommitID=$BUILD_COMMIT_ID -X main.BuildEpoch=$BUILD_EPOCH -X main.OfficialSite=$OFFICIAL_SITE"
    go build -buildvcs=false -gcflags "all=-N -l" -ldflags "$LDFLAGS" -o "/build/$PROJECT_NAME" ./src
    if [ -d src/client ]; then
      go build -buildvcs=false -gcflags "all=-N -l" -ldflags "$LDFLAGS" -o "/build/$PROJECT_NAME-cli" ./src/client
    fi
  '

random_suffix() {
  od -An -N4 -tx1 /dev/urandom | tr -d ' \n'
}

wait_for_container() {
  local container="$1"
  for _ in $(seq 1 60); do
    if timeout 10 incus exec "$container" -- true >/dev/null 2>&1; then
      return 0
    fi
    sleep 2
  done
  echo "ERROR: Incus container $container did not become ready" >&2
  return 1
}

run_mode() {
  local init="$1" image container
  container="${PROJECT_NAME}-$(random_suffix)"
  CONTAINER_NAME="$container"
  case "$init" in
    systemd) image="images:debian/trixie" ;;
    openrc) image="images:alpine/3.24" ;;
    *)
      echo "ERROR: unsupported init mode $init" >&2
      return 2
      ;;
  esac

  echo "=== [$init] Launching $image as $container ==="
  timeout "$INCUS_INSTALL_TIMEOUT" incus launch "$image" "$container" -c limits.cpu="$INCUS_CPUS" -c limits.memory="$INCUS_MEM" -c limits.cpu.priority="$INCUS_CPU_PRIORITY"
  wait_for_container "$container"

  if [ -n "$INCUS_DNS_SERVER" ]; then
    if [[ ! "$INCUS_DNS_SERVER" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]]; then
      echo "ERROR: INCUS_DNS_SERVER must be an IPv4 address" >&2
      return 2
    fi
    echo "=== [$init] Using temporary resolver $INCUS_DNS_SERVER ==="
    # The guest command intentionally expands its positional resolver at runtime.
    # shellcheck disable=SC2016
    incus_exec "$INCUS_OP_TIMEOUT" sh -ec 'printf "nameserver %s\n" "$1" > /etc/resolv.conf; nslookup dl-cdn.alpinelinux.org >/dev/null' sh "$INCUS_DNS_SERVER"
  fi

  if [ "$init" = systemd ]; then
    incus_exec "$INCUS_INSTALL_TIMEOUT" bash -lc 'apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq bash curl jq file tor i2pd'
    incus_exec "$INCUS_OP_TIMEOUT" bash -lc 'systemctl disable --now tor.service tor@default.service i2pd.service >/dev/null 2>&1 || true'
  else
    incus_exec "$INCUS_INSTALL_TIMEOUT" sh -lc 'apk add --no-cache bash curl jq file tor i2pd tzdata ca-certificates'
    incus_exec "$INCUS_OP_TIMEOUT" sh -lc 'rc-service tor stop >/dev/null 2>&1 || true; rc-service i2pd stop >/dev/null 2>&1 || true; rc-update del tor default >/dev/null 2>&1 || true; rc-update del i2pd default >/dev/null 2>&1 || true'
  fi

  timeout "$INCUS_OP_TIMEOUT" incus file push "$BUILD_DIR/$PROJECT_NAME" "$container/usr/local/bin/"
  timeout "$INCUS_OP_TIMEOUT" incus file push "$BUILD_DIR/$PROJECT_NAME-cli" "$container/usr/local/bin/"
  incus_exec "$INCUS_OP_TIMEOUT" chmod 0755 "/usr/local/bin/$PROJECT_NAME" "/usr/local/bin/$PROJECT_NAME-cli"

  incus_exec "$INCUS_TEST_TIMEOUT" env PROJECT_NAME="$PROJECT_NAME" PROJECT_ORG="$PROJECT_ORG" INTERNAL_NAME="$INTERNAL_NAME" INIT="$init" API_VERSION="$API_VERSION" TOR_WAIT="$TOR_WAIT" I2P_WAIT="$I2P_WAIT" REQUIRE_OVERLAY="${REQUIRE_OVERLAY:-0}" bash -s <<'REMOTE'
set -euo pipefail

fail() {
    echo "FAILED: $*" >&2
    exit 1
}

case "$INIT" in
    systemd)
        [ "$(ps -p 1 -o comm= | tr -d ' ')" = systemd ] || fail "PID 1 is not systemd"
        SERVICE_FILE="/etc/systemd/system/${INTERNAL_NAME}.service"
        service_active() { systemctl is-active --quiet "$INTERNAL_NAME"; }
        service_enabled() { systemctl is-enabled --quiet "$INTERNAL_NAME"; }
        service_pid() { systemctl show -p MainPID --value "$INTERNAL_NAME"; }
        service_restart() { systemctl restart "$INTERNAL_NAME"; }
        service_stop() { systemctl stop "$INTERNAL_NAME"; }
        service_start() { systemctl start "$INTERNAL_NAME"; }
        service_disabled() { ! systemctl is-enabled --quiet "$INTERNAL_NAME"; }
        ;;
    openrc)
        [ -x /sbin/openrc-run ] && [ -d /run/openrc ] || fail "OpenRC is not running"
        case "$(ps -p 1 -o comm= | tr -d ' ')" in init|openrc-init) ;; *) fail "PID 1 is not OpenRC" ;; esac
        SERVICE_FILE="/etc/init.d/${INTERNAL_NAME}"
        service_active() { rc-service "$INTERNAL_NAME" status >/dev/null 2>&1; }
        service_enabled() { rc-update show default | grep -E "(^|[[:space:]])${INTERNAL_NAME}([[:space:]]|$)" >/dev/null; }
        service_pid() { cat "/var/run/${PROJECT_ORG}-${INTERNAL_NAME}.pid"; }
        service_restart() { rc-service "$INTERNAL_NAME" restart; }
        service_stop() { rc-service "$INTERNAL_NAME" stop; }
        service_start() { rc-service "$INTERNAL_NAME" start; }
        service_disabled() { ! service_enabled; }
        ;;
esac

echo "=== [$INIT] Init identity and service installation ==="
"$PROJECT_NAME" --version
"$PROJECT_NAME" --help >/dev/null
"$PROJECT_NAME" --service --install --yes
[ -f "$SERVICE_FILE" ] || fail "service file was not installed"
service_enabled || fail "service is not enabled"
service_active || fail "service is not active after install"

wait_for_health() {
    local attempt port
    port=$(awk '/^[[:space:]]+port:/ {gsub(/[^0-9]/, "", $2); print $2; exit}' "/etc/${PROJECT_ORG}/${INTERNAL_NAME}/server.yml")
    [ -n "$port" ] || fail "server port is missing from server.yml"
    BASE_URL="http://127.0.0.1:${port}"
    for attempt in $(seq 1 60); do
        if curl -q -fsS --max-time 2 "$BASE_URL/api/${API_VERSION}/server/healthz" >/dev/null 2>&1; then
            return 0
        fi
        sleep 1
    done
    echo "Health URL: $BASE_URL/api/${API_VERSION}/server/healthz" >&2
    if [ "$INIT" = systemd ]; then
        systemctl status "$INTERNAL_NAME" --no-pager >&2 || true
        journalctl -u "$INTERNAL_NAME" -n 80 --no-pager >&2 || true
    else
        rc-service "$INTERNAL_NAME" status >&2 || true
        tail -n 80 "/var/log/${PROJECT_ORG}/${INTERNAL_NAME}/server.log" >&2 || true
        tail -n 80 "/var/log/${PROJECT_ORG}/${INTERNAL_NAME}/error.log" >&2 || true
    fi
    ss -lntp >&2 || true
    fail "health endpoint did not become ready"
}

wait_for_health
echo "=== [$INIT] Enable debug routes for operator-token tests ==="
debug_dropin="/etc/${PROJECT_ORG}/${INTERNAL_NAME}/server.d/50-test-debug.yml"
mkdir -p "$(dirname "$debug_dropin")"
printf 'server:\n  mode: debug\n' > "$debug_dropin"
chown "$INTERNAL_NAME:$INTERNAL_NAME" "$debug_dropin"
chmod 0600 "$debug_dropin"
"$PROJECT_NAME" --service restart
service_active || fail "service did not restart with debug routes enabled"
wait_for_health
old_pid=$(service_pid)
"$PROJECT_NAME" --service restart
for attempt in $(seq 1 30); do
    new_pid=$(service_pid 2>/dev/null || true)
    if service_active && [ -n "$new_pid" ] && [ "$new_pid" != "$old_pid" ]; then break; fi
    sleep 1
done
[ "$new_pid" != "$old_pid" ] || fail "service restart did not change MainPID"
wait_for_health

echo "=== [$INIT] Stop and start checks ==="
service_stop
for attempt in $(seq 1 20); do
    service_active || break
    sleep 1
done
! service_active || fail "service remained active after stop"
if curl -q -fsS --max-time 2 "$BASE_URL/api/${API_VERSION}/server/healthz" >/dev/null 2>&1; then
    fail "health endpoint still answered after service stop"
fi
"$PROJECT_NAME" --service start
service_active || fail "service did not start"
wait_for_health

echo "=== [$INIT] API and client smoke checks ==="
TEST_TMP_PARENT="${TMPDIR:-$HOME/.local/tmp}/${PROJECT_ORG}/${INTERNAL_NAME}/runs"
mkdir -p "$TEST_TMP_PARENT"
TEST_TMP=$(mktemp -d "$TEST_TMP_PARENT/${INTERNAL_NAME}-XXXXXX")
RUN_DIRS+=("$TEST_TMP")
curl -q -fsS -H 'Accept: application/json' "$BASE_URL/api/${API_VERSION}/list" | jq -e 'length > 0' >/dev/null
curl -q -fsS "$BASE_URL/api/${API_VERSION}/templates/go" | grep 'Go' >/dev/null
curl -q -fsS "$BASE_URL/api/${API_VERSION}/server/swagger" | jq -e '.openapi' >/dev/null
printf '%s\n' '{"query":"{ __typename }"}' | curl -q -fsS -X POST -H 'Content-Type: application/json' --data-binary @- "$BASE_URL/api/${API_VERSION}/server/graphql" | jq -e '.data' >/dev/null
"${PROJECT_NAME}-cli" --server "$BASE_URL" Go Node > "$TEST_TMP/cli-combine"
grep '### Go ###' "$TEST_TMP/cli-combine" >/dev/null
cp "/usr/local/bin/${PROJECT_NAME}" "$TEST_TMP/renamed-server"
chmod 0755 "$TEST_TMP/renamed-server"
"$TEST_TMP/renamed-server" --help > "$TEST_TMP/renamed-help" 2>&1
grep 'renamed-server' "$TEST_TMP/renamed-help" >/dev/null || fail "renamed binary did not use its actual name"

echo "=== [$INIT] Operator-token authentication ==="
SERVER_TOKEN=$(sed -n "/^server:/,/^[^[:space:]]/s/^[[:space:]]*token:[[:space:]]*//p" "/etc/${PROJECT_ORG}/${INTERNAL_NAME}/secrets.yml")
[ -n "$SERVER_TOKEN" ] || fail "server.token missing from secrets.yml"
OWNER_RESPONSE=$(curl -q -sS -X POST -H 'Accept: application/json' "$BASE_URL/api/${API_VERSION}/server/preferences/tokens/primary")
OWNER_TOKEN=$(printf '%s' "$OWNER_RESPONSE" | jq -er '.data.owner_token' 2>/dev/null) || fail "could not issue owner token"
LINKED_RESPONSE=$(curl -q -sS -X POST -H 'Accept: application/json' -H 'Content-Type: application/json' -H "Authorization: Bearer $OWNER_TOKEN" --data '{"name":"beta-test","scope":"read","expires":"never"}' "$BASE_URL/api/${API_VERSION}/server/preferences/tokens")
API_TOKEN=$(printf '%s' "$LINKED_RESPONSE" | jq -er '.data.linked_token' 2>/dev/null) || fail "could not issue linked API token"
operator_status() {
    local label="$1" expected="$2" actual
    shift 2
    actual=$(curl -q -sS -o "$TEST_TMP/operator-response" -w '%{http_code}' "$@" "$BASE_URL/debug/error500" || true)
    [ "$actual" = "$expected" ] || fail "$label returned HTTP $actual, expected $expected"
}
operator_status "operator route without credentials" 401
operator_status "operator route with wrong token" 401 -H 'Authorization: Bearer adm_invalid'
operator_status "operator route with owner token" 403 -H "Authorization: Bearer $OWNER_TOKEN"
operator_status "operator route with server.token" 500 -H "Authorization: Bearer $SERVER_TOKEN"
operator_status "operator route with token in query string" 401 --get --data-urlencode "token=$SERVER_TOKEN"

echo "=== [$INIT] CLI full functionality ==="
"${PROJECT_NAME}-cli" --server "$BASE_URL" --token "$API_TOKEN" status > "$TEST_TMP/cli-status"
grep 'Server health check passed' "$TEST_TMP/cli-status" >/dev/null || fail "authenticated CLI status output did not report a healthy check"
"${PROJECT_NAME}-cli" --server "$BASE_URL" --token "$API_TOKEN" list > "$TEST_TMP/cli-list"
grep 'Go' "$TEST_TMP/cli-list" >/dev/null || fail "authenticated CLI list output did not contain Go"
"${PROJECT_NAME}-cli" --server "$BASE_URL" --token "$API_TOKEN" search Go > "$TEST_TMP/cli-search"
grep 'Go' "$TEST_TMP/cli-search" >/dev/null || fail "authenticated CLI search output did not contain Go"
if "${PROJECT_NAME}-cli" --server "$BASE_URL" --token "$API_TOKEN" get __missing_template__ > "$TEST_TMP/cli-missing" 2>&1; then
    fail "CLI accepted an unknown template"
elif ! grep -Ei 'not found|unknown|404|undefined' "$TEST_TMP/cli-missing" >/dev/null; then
    fail "CLI unknown-template error was not clear"
fi

echo "=== [$INIT] Tor and I2P default contracts ==="
health=$(curl -q -fsS -H 'Accept: application/json' "$BASE_URL/api/${API_VERSION}/server/healthz")
echo "$health" | jq -e '.features.tor.enabled == true' >/dev/null || fail "Tor binary was not detected"
echo "$health" | jq -e '.features.i2p.enabled == false and (.checks | has("i2p") | not)' >/dev/null || fail "I2P was not disabled by default on a system container"

wait_overlay() {
    local feature="$1" timeout="$2" attempt status
    for attempt in $(seq 1 "$timeout"); do
        health=$(curl -q -sS --max-time 5 -H 'Accept: application/json' "$BASE_URL/api/${API_VERSION}/server/healthz") || fail "health endpoint request failed during $feature overlay startup"
        if echo "$health" | grep -E '/(etc|var|home|config|data)/' >/dev/null; then
            fail "health response leaked a filesystem path"
        fi
        status=$(echo "$health" | jq -r ".features.${feature}.status")
        case "$status" in healthy|unavailable|disabled) break ;; esac
        sleep 1
    done
    echo "$health"
}

tor_health=$(wait_overlay tor "$TOR_WAIT")
tor_status=$(echo "$tor_health" | jq -r '.features.tor.status')
case "$tor_status" in healthy|unavailable) ;; *) fail "invalid Tor status: $tor_status" ;; esac
if [ "$tor_status" = healthy ]; then
    echo "$tor_health" | jq -e '.checks.tor == "ok"' >/dev/null || fail "healthy Tor check was not ok"
    echo "$tor_health" | jq -r '.features.tor.hostname' | grep -E '^[a-z2-7]{56}\.onion$' >/dev/null || fail "Tor hostname format is invalid"
    [ -f "/var/lib/${PROJECT_ORG}/${INTERNAL_NAME}/tor/site/hostname" ] || fail "Tor hostname was not persisted"
    for directory in "/etc/${PROJECT_ORG}/${INTERNAL_NAME}/tor" "/var/lib/${PROJECT_ORG}/${INTERNAL_NAME}/tor" "/var/lib/${PROJECT_ORG}/${INTERNAL_NAME}/tor/site"; do
        [ "$(stat -c '%a' "$directory")" = 700 ] || fail "Tor directory permissions are not 0700: $directory"
    done
elif [ "$REQUIRE_OVERLAY" = 1 ]; then
    fail "Tor did not bootstrap (status $tor_status)"
else
    echo "SKIP: Tor bootstrap unavailable (status $tor_status)"
fi

mkdir -p "/etc/${PROJECT_ORG}/${INTERNAL_NAME}/server.d"
printf 'server:\n  i2p:\n    enabled: true\n' > "/etc/${PROJECT_ORG}/${INTERNAL_NAME}/server.d/50-i2p.yml"
chown "${INTERNAL_NAME}:${INTERNAL_NAME}" "/etc/${PROJECT_ORG}/${INTERNAL_NAME}/server.d/50-i2p.yml"
chmod 0600 "/etc/${PROJECT_ORG}/${INTERNAL_NAME}/server.d/50-i2p.yml"
"$PROJECT_NAME" --service restart
wait_for_health
health=$(curl -q -fsS -H 'Accept: application/json' "$BASE_URL/api/${API_VERSION}/server/healthz")
echo "$health" | jq -e '.features.i2p.enabled == true and .features.i2p.provider == "i2pd"' >/dev/null || fail "I2P provider was not detected after enabling it"
i2p_health=$(wait_overlay i2p "$I2P_WAIT")
i2p_status=$(echo "$i2p_health" | jq -r '.features.i2p.status')
case "$i2p_status" in healthy|unavailable) ;; *) fail "invalid I2P status: $i2p_status" ;; esac
if [ "$i2p_status" = healthy ]; then
    echo "$i2p_health" | jq -e '.checks.i2p == "ok"' >/dev/null || fail "healthy I2P check was not ok"
    echo "$i2p_health" | jq -r '.features.i2p.hostname' | grep -E '^[a-z2-7]{52}\.b32\.i2p$' >/dev/null || fail "I2P hostname format is invalid"
    [ -s "/var/lib/${PROJECT_ORG}/${INTERNAL_NAME}/i2p/site/site-keys.dat" ] || fail "I2P destination key was not persisted"
elif [ "$REQUIRE_OVERLAY" = 1 ]; then
    fail "I2P did not bootstrap (status $i2p_status)"
else
    echo "SKIP: I2P bootstrap unavailable (status $i2p_status)"
fi

"$PROJECT_NAME" --service stop
if [ "$INIT" = systemd ]; then
    apt-get remove -y -qq i2pd >/dev/null
else
    apk del i2pd >/dev/null
fi
"$PROJECT_NAME" --service start
wait_for_health
health=$(curl -q -fsS -H 'Accept: application/json' "$BASE_URL/api/${API_VERSION}/server/healthz")
if echo "$health" | grep -E '/(etc|var|home|config|data)/' >/dev/null; then fail "health response leaked a filesystem path"; fi
echo "$health" | jq -e '.features.i2p.enabled == false and .features.i2p.provider == "none" and (.checks | has("i2p") | not)' >/dev/null || fail "missing i2pd did not disable I2P cleanly"

"$PROJECT_NAME" --service stop
if [ "$INIT" = systemd ]; then
    apt-get remove -y -qq tor >/dev/null
else
    apk del tor >/dev/null
fi
"$PROJECT_NAME" --service start
wait_for_health
health=$(curl -q -fsS -H 'Accept: application/json' "$BASE_URL/api/${API_VERSION}/server/healthz")
if echo "$health" | grep -E '/(etc|var|home|config|data)/' >/dev/null; then fail "health response leaked a filesystem path"; fi
echo "$health" | jq -e '.features.tor.enabled == false and .features.tor.status == "disabled" and .features.tor.hostname == "" and (.checks | has("tor") | not)' >/dev/null || { echo "$health" >&2; command -v tor >&2 || true; fail "missing Tor binary did not disable Tor cleanly"; }

echo "=== [$INIT] Container restart persistence ==="
service_enabled || fail "service lost its enabled state before reboot"
echo "PASS: lifecycle, API, overlay contracts, and binary rename checks"
REMOTE

  echo "=== [$init] Restarting the Incus container ==="
  timeout "$INCUS_OP_TIMEOUT" incus restart "$container"
  wait_for_container "$container"
  incus_exec "$INCUS_OP_TIMEOUT" env PROJECT_NAME="$PROJECT_NAME" PROJECT_ORG="$PROJECT_ORG" INTERNAL_NAME="$INTERNAL_NAME" INIT="$init" API_VERSION="$API_VERSION" bash -s <<'REMOTE'
set -euo pipefail
case "$INIT" in
    systemd)
        for _ in $(seq 1 30); do systemctl show-environment >/dev/null 2>&1 && break; sleep 1; done
        systemctl show-environment >/dev/null 2>&1 || { ps -p 1 -o pid,comm,args >&2 || true; echo "systemd bus did not become ready after reboot" >&2; exit 1; }
        systemctl is-enabled --quiet "$INTERNAL_NAME" || { echo "service is not enabled after reboot" >&2; exit 1; }
        for _ in $(seq 1 30); do systemctl is-active --quiet "$INTERNAL_NAME" && break; sleep 1; done
        systemctl is-active --quiet "$INTERNAL_NAME" || { systemctl status "$INTERNAL_NAME" --no-pager >&2 || true; journalctl -u "$INTERNAL_NAME" -n 80 --no-pager >&2 || true; echo "service is not active after reboot" >&2; exit 1; }
        ;;
    openrc)
        rc-update show default | grep -E "(^|[[:space:]])${INTERNAL_NAME}([[:space:]]|$)" >/dev/null || { echo "service is not enabled after reboot" >&2; exit 1; }
        for _ in $(seq 1 30); do rc-service "$INTERNAL_NAME" status >/dev/null 2>&1 && break; sleep 1; done
        rc-service "$INTERNAL_NAME" status >/dev/null || { rc-service "$INTERNAL_NAME" status >&2 || true; echo "service is not active after reboot" >&2; exit 1; }
        ;;
esac
port=$(awk '/^[[:space:]]+port:/ {gsub(/[^0-9]/, "", $2); print $2; exit}' "/etc/${PROJECT_ORG}/${INTERNAL_NAME}/server.yml")
health=""
for _ in $(seq 1 60); do
    health=$(curl -q -sS --max-time 2 -H 'Accept: application/json' "http://127.0.0.1:${port}/api/${API_VERSION}/server/healthz" 2>/dev/null || true)
    status=$(printf '%s' "$health" | jq -r '.status // empty' 2>/dev/null || true)
    case "$status" in healthy|degraded) break ;; esac
    sleep 1
done
printf '%s' "$health" | jq -e '.status == "healthy" or .status == "degraded"' >/dev/null || { echo "$health" >&2; echo "health endpoint did not recover after container restart" >&2; exit 1; }
"$PROJECT_NAME" --port "$port" --status | grep 'OK' >/dev/null || { echo 'server --status did not report healthy' >&2; exit 1; }
"$PROJECT_NAME" --service --disable
case "$INIT" in
    systemd)
        [ -f "/etc/systemd/system/${INTERNAL_NAME}.service" ] || { echo "disable removed service file" >&2; exit 1; }
        ! systemctl is-enabled --quiet "$INTERNAL_NAME" || { echo "service remains enabled after disable" >&2; exit 1; }
        ! systemctl is-active --quiet "$INTERNAL_NAME" || { echo "service remains active after disable" >&2; exit 1; }
        ;;
    openrc)
        [ -f "/etc/init.d/${INTERNAL_NAME}" ] || { echo "disable removed service file" >&2; exit 1; }
        ! rc-update show default | grep -E "(^|[[:space:]])${INTERNAL_NAME}([[:space:]]|$)" >/dev/null || { echo "service remains enabled after disable" >&2; exit 1; }
        ! rc-service "$INTERNAL_NAME" status >/dev/null 2>&1 || { echo "service remains active after disable" >&2; exit 1; }
        ;;
esac
"$PROJECT_NAME" --service --install --yes
"$PROJECT_NAME" --service --uninstall --yes
case "$INIT" in
    systemd) [ ! -e "/etc/systemd/system/${INTERNAL_NAME}.service" ] || { echo "uninstall left service file" >&2; exit 1; } ;;
    openrc) [ ! -e "/etc/init.d/${INTERNAL_NAME}" ] || { echo "uninstall left service file" >&2; exit 1; } ;;
esac
for path in "/etc/${PROJECT_ORG}/${INTERNAL_NAME}" "/var/lib/${PROJECT_ORG}/${INTERNAL_NAME}" "/var/cache/${PROJECT_ORG}/${INTERNAL_NAME}" "/var/log/${PROJECT_ORG}/${INTERNAL_NAME}" "/var/backups/${PROJECT_ORG}/${INTERNAL_NAME}"; do
    [ ! -e "$path" ] || { echo "uninstall left application data at $path" >&2; exit 1; }
done
echo "PASS: reboot persistence, disable, reinstall, and uninstall"
REMOTE

  timeout "$INCUS_OP_TIMEOUT" incus delete "$container" --force
  CONTAINER_NAME=""
}

for init in $MODES; do
  run_mode "$init"
done

echo "Incus tests completed successfully ($MODES)"
