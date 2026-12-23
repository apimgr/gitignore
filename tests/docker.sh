#!/usr/bin/env bash
# @@License : WTFPL
# GitIgnore API Server - Beta Testing (Docker/Alpine)

set -eo pipefail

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
API_VERSION="v1"
DOCKER_MEM="${DOCKER_MEM:-4g}"
DOCKER_CPUS="${DOCKER_CPUS:-2}"
DOCKER_CPU_SHARES="${DOCKER_CPU_SHARES:-256}"
DOCKER_TIMEOUT="${DOCKER_TIMEOUT:-3600}"
PROJECT_TMP_DIR="${PROJECT_TMP_DIR:-${TMPDIR:-$HOME/.local/tmp}/${PROJECT_ORG}/${INTERNAL_NAME}}"
mkdir -p "$PROJECT_TMP_DIR/runs"
TEST_TEMP_DIR=$(mktemp -d "$PROJECT_TMP_DIR/runs/${INTERNAL_NAME}-XXXXXX")
chmod 700 "$TEST_TEMP_DIR"
BUILD_DIR="$TEST_TEMP_DIR/binaries"
CONTAINER_TEMP_DIR="/tmp/${PROJECT_ORG}/$(basename "$TEST_TEMP_DIR")/runtime"
CONTAINER_NAMES=()
cleanup() {
  status=$?
  local container_name
  for container_name in "${CONTAINER_NAMES[@]}"; do
    timeout 60 docker rm -f "$container_name" >/dev/null 2>&1 || true
  done
  if [ -n "$TEST_TEMP_DIR" ] && [ -d "$TEST_TEMP_DIR" ]; then
    rm -r -- "$TEST_TEMP_DIR"
  fi
  return "$status"
}
trap cleanup EXIT INT TERM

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
mkdir -p "$GO_CACHE" "$GO_BUILD" "$BUILD_DIR" "$TEST_TEMP_DIR/runtime"
echo "Building server and CLI binaries in Docker..."
BUILD_CONTAINER_NAME="${PROJECT_NAME}-$(od -An -N4 -tx1 /dev/urandom | tr -d '[:space:]')"
CONTAINER_NAMES+=("$BUILD_CONTAINER_NAME")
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

echo "Testing in Docker (Alpine)..."
TEST_CONTAINER_NAME="${PROJECT_NAME}-$(od -An -N4 -tx1 /dev/urandom | tr -d '[:space:]')"
CONTAINER_NAMES+=("$TEST_CONTAINER_NAME")
# Guest-side variable expansion in the test container is intentional.
# shellcheck disable=SC2016
timeout -k 30 "$DOCKER_TIMEOUT" docker run --rm --no-healthcheck \
  --name "$TEST_CONTAINER_NAME" \
  --memory="$DOCKER_MEM" --cpus="$DOCKER_CPUS" --cpu-shares="$DOCKER_CPU_SHARES" \
  -v "$BUILD_DIR:/app" \
  -v "$TEST_TEMP_DIR/runtime:$CONTAINER_TEMP_DIR:rw" \
  -e API_VERSION="$API_VERSION" \
  -e PROJECT_NAME="$PROJECT_NAME" \
  -e PROJECT_TEST_TMP="$CONTAINER_TEMP_DIR" \
  -e TMPDIR="$CONTAINER_TEMP_DIR" \
  alpine:latest sh -c '
    set -e

    apk add --no-cache curl bash file jq tor i2pd tzdata ca-certificates >/dev/null

    chmod +x "/app/$PROJECT_NAME"

    echo "=== Version Check ==="
    "/app/$PROJECT_NAME" --version
    "/app/${PROJECT_NAME}-cli" --version

    echo "=== Help Check ==="
    "/app/$PROJECT_NAME" --help
    "/app/${PROJECT_NAME}-cli" --help

    echo "=== Binary Info ==="
    ls -lh "/app/$PROJECT_NAME"
    file "/app/$PROJECT_NAME"

    echo "=== Starting Server for API Tests ==="
    TEST_TMP="$PROJECT_TEST_TMP"
    mkdir -p "$TEST_TMP"
    DATABASE_DIR="$TEST_TMP/database" "/app/$PROJECT_NAME" --debug --config "$TEST_TMP/config" --data "$TEST_TMP/data" --cache "$TEST_TMP/cache" --log "$TEST_TMP/logs" --backup "$TEST_TMP/backup" --port 64580 --address 0.0.0.0 > "$TEST_TMP/server.log" 2>&1 &
    SERVER_PID=$!
    sleep 3
    if ! kill -0 "$SERVER_PID" 2>/dev/null; then
        echo "Server exited before the first request"
        cat "$TEST_TMP/server.log"
        exit 1
    fi
    id gitignore >/dev/null
    [ "$(stat -c %U "$TEST_TMP/data")" = gitignore ]
    [ "$(stat -c %U "$TEST_TMP/database")" = gitignore ]
    echo "PASS: startup creates the fixed service account"

    BASE_URL="http://127.0.0.1:64580"
    FAILED=0

    check() {
        if ! eval "$2" >/dev/null 2>&1; then
            echo "FAILED: $1"
            FAILED=1
            if ! kill -0 "$SERVER_PID" 2>/dev/null; then echo "Server PID $SERVER_PID is no longer running"; fi
            eval "$2" 2>&1 || true
            echo
        else
            echo "PASS: $1"
        fi
    }

    echo "=== Health Endpoint ==="
    check "server --status reports healthy" "/app/$PROJECT_NAME --port 64580 --status | grep OK >/dev/null"
    check "GET /server/healthz" "curl -q -LSsf -H \"Accept: text/plain\" ${BASE_URL}/server/healthz | grep -i Status: >/dev/null"
    check "GET /api/${API_VERSION}/server/healthz" "curl -q -LSsf -A gitignore-cli/1.0 -H \"Accept: application/json\" ${BASE_URL}/api/${API_VERSION}/server/healthz | jq -e .status"
    check "GET /api/${API_VERSION}/server/healthz.txt" "curl -q -LSsf ${BASE_URL}/api/${API_VERSION}/server/healthz.txt"
    check "CLI list command" "/app/${PROJECT_NAME}-cli --server ${BASE_URL} list | grep Go >/dev/null"

    echo "=== Content Negotiation ==="
    check "Accept: application/json /api/${API_VERSION}/" "curl -q -LSsf -H \"Accept: application/json\" ${BASE_URL}/api/${API_VERSION}/ | jq ."
    check "Accept: text/html /" "curl -q -LSsf -H \"Accept: text/html\" ${BASE_URL}/ | grep -i \"<!DOCTYPE html\" >/dev/null"
    check "Accept: text/plain /api/${API_VERSION}/" "curl -q -LSsf -H \"Accept: text/plain\" ${BASE_URL}/api/${API_VERSION}/"

    echo "=== Template API Endpoints ==="
    check "GET /api/${API_VERSION}/list" "curl -q -LSsf -H \"Accept: application/json\" ${BASE_URL}/api/${API_VERSION}/list | jq ."
    check "GET /api/${API_VERSION}/list.txt" "curl -q -LSsf ${BASE_URL}/api/${API_VERSION}/list.txt"
    check "GET /api/${API_VERSION}/templates/go" "curl -q -LSsf ${BASE_URL}/api/${API_VERSION}/templates/go"
    check "GET /api/${API_VERSION}/templates/go.txt" "curl -q -LSsf ${BASE_URL}/api/${API_VERSION}/templates/go.txt"
    check "GET /api/${API_VERSION}/templates/go.json" "curl -q -LSsf ${BASE_URL}/api/${API_VERSION}/templates/go.json | jq ."
    check "GET /api/${API_VERSION}/categories" "curl -q -LSsf -H \"Accept: application/json\" ${BASE_URL}/api/${API_VERSION}/categories | jq ."
    check "GET /api/${API_VERSION}/search?q=go" "curl -q -LSsf -H \"Accept: application/json\" \"${BASE_URL}/api/${API_VERSION}/search?q=go\" | jq ."
    check "GET /api/${API_VERSION}/combine?templates=go,node" "curl -q -LSsf \"${BASE_URL}/api/${API_VERSION}/combine?templates=go,node\""
    check "GET /api/${API_VERSION}/stats" "curl -q -LSsf ${BASE_URL}/api/${API_VERSION}/stats | jq ."

    echo "=== Operator Token Authentication ==="
    SERVER_TOKEN=$(sed -n "/^server:/,/^[^[:space:]]/s/^[[:space:]]*token:[[:space:]]*//p" "$TEST_TMP/config/secrets.yml")
    if [ -z "$SERVER_TOKEN" ]; then
        echo "FAILED: server.token missing from secrets.yml" >&2
        FAILED=1
    else
        OWNER_RESPONSE=$(curl -q -sS -X POST -H "Accept: application/json" "$BASE_URL/api/${API_VERSION}/server/preferences/tokens/primary")
        OWNER_TOKEN=$(printf "%s" "$OWNER_RESPONSE" | jq -er ".data.owner_token" 2>/dev/null || true)
        LINKED_RESPONSE=$(curl -q -sS -X POST -H "Accept: application/json" -H "Content-Type: application/json" -H "Authorization: Bearer $OWNER_TOKEN" --data "{\"name\":\"beta-test\",\"scope\":\"read\",\"expires\":\"never\"}" "$BASE_URL/api/${API_VERSION}/server/preferences/tokens")
        API_TOKEN=$(printf "%s" "$LINKED_RESPONSE" | jq -er ".data.linked_token" 2>/dev/null || true)
        check_operator_status() {
            label="$1"
            expected="$2"
            shift 2
            actual=$(curl -q -sS -o "$TEST_TMP/operator-response" -w "%{http_code}" "$@" "$BASE_URL/debug/error500" || true)
            if [ "$actual" = "$expected" ]; then
                echo "PASS: $label"
            else
                echo "FAILED: $label (HTTP $actual, expected $expected)" >&2
                FAILED=1
            fi
        }
        check_operator_status "operator route rejects missing credentials" 401
        check_operator_status "operator route rejects a wrong token" 401 -H "Authorization: Bearer adm_invalid"
        if [ -n "$OWNER_TOKEN" ]; then
            check_operator_status "operator route rejects an owner token" 403 -H "Authorization: Bearer $OWNER_TOKEN"
        else
            echo "FAILED: could not create owner token for operator authorization check" >&2
            FAILED=1
        fi
        check_operator_status "server.token authenticates the operator route" 500 -H "Authorization: Bearer $SERVER_TOKEN"
        check_operator_status "operator route rejects a query-string token" 401 --get --data-urlencode "token=$SERVER_TOKEN"
    fi

    echo "=== CLI Full Functionality ==="
    if [ -n "${API_TOKEN:-}" ]; then
        "/app/${PROJECT_NAME}-cli" --server "$BASE_URL" --token "$API_TOKEN" status > "$TEST_TMP/cli-status"
        if grep "Server health check passed" "$TEST_TMP/cli-status" >/dev/null; then
            echo "PASS: authenticated CLI status command"
        else
            echo "FAILED: CLI status output did not report a healthy check" >&2
            FAILED=1
        fi
        "/app/${PROJECT_NAME}-cli" --server "$BASE_URL" --token "$API_TOKEN" list > "$TEST_TMP/cli-list"
        grep "Go" "$TEST_TMP/cli-list" >/dev/null
        echo "PASS: authenticated CLI list command"
        "/app/${PROJECT_NAME}-cli" --server "$BASE_URL" --token "$API_TOKEN" search Go > "$TEST_TMP/cli-search"
        grep "Go" "$TEST_TMP/cli-search" >/dev/null
        echo "PASS: authenticated CLI search command"
        if "/app/${PROJECT_NAME}-cli" --server "$BASE_URL" --token "$API_TOKEN" get __missing_template__ > "$TEST_TMP/cli-missing" 2>&1; then
            echo "FAILED: CLI accepted an unknown template" >&2
            FAILED=1
        elif ! grep -Ei "not found|unknown|404|undefined" "$TEST_TMP/cli-missing" >/dev/null; then
            echo "FAILED: CLI unknown-template error was not clear" >&2
            FAILED=1
        else
            echo "PASS: CLI unknown-template failure is clear"
        fi
    fi

    echo "=== gitignore.io Compatibility Layer ==="
    check "GET /api/list" "curl -q -LSsf ${BASE_URL}/api/list"
    check "GET /api/go,node" "curl -q -LSsf ${BASE_URL}/api/go,node | grep \"### Go ###\" >/dev/null"

    echo "=== Frontend Smart Detection ==="
    check "CLI -> plain text list" "curl -q -LSsf ${BASE_URL}/api/${API_VERSION}/list.txt"
    check "Browser -> HTML /categories" "curl -q -LSsf -D - -o /dev/null -H \"Accept: text/html\" ${BASE_URL}/categories | grep -i \"text/html\" >/dev/null"

    echo "=== Well-Known / Special Files ==="
    check "GET /robots.txt" "curl -q -LSsf ${BASE_URL}/robots.txt"
    check "GET /.well-known/security.txt" "curl -q -LSsf ${BASE_URL}/.well-known/security.txt"
    check "GET /manifest.json" "curl -q -LSsf ${BASE_URL}/manifest.json | jq ."

    echo "=== Documentation Endpoints ==="
    check "GET /api/${API_VERSION}/server/swagger" "curl -q -LSsf ${BASE_URL}/api/${API_VERSION}/server/swagger | jq ."
    GRAPHQL_PAYLOAD=$(printf "%s" "{\"query\":\"{ __typename }\"}" | base64)
    check "POST /api/${API_VERSION}/server/graphql" "echo $GRAPHQL_PAYLOAD | base64 -d | curl -q -LSsf -X POST -H \"Content-Type: application/json\" --data-binary @- ${BASE_URL}/api/${API_VERSION}/server/graphql | jq -e .data"
    GRAPHQL_GET_QUERY=$(printf "%s" "{ __typename }" | base64)
    check "GET /api/${API_VERSION}/server/graphql?query=..." "printf %s $GRAPHQL_GET_QUERY | base64 -d | curl -q -LSsf --get --data-urlencode query@- ${BASE_URL}/api/${API_VERSION}/server/graphql | jq -e .data"
    check "GET /api/${API_VERSION}/server/graphql usage" "curl -q -LSsf ${BASE_URL}/api/${API_VERSION}/server/graphql | grep -i parameter >/dev/null"

    echo "=== Binary Rename Test ==="
    cp "/app/$PROJECT_NAME" /app/renamed-server
    chmod +x /app/renamed-server
    /app/renamed-server --help > "$TEST_TMP/renamed-help" 2>&1
    if grep "renamed-server" "$TEST_TMP/renamed-help" >/dev/null; then
        echo "PASS: server binary rename works (--help shows actual name)"
    else
        echo "FAILED: server --help does not show renamed binary name"
        FAILED=1
    fi

    echo "=== Stopping Server ==="
    kill "$SERVER_PID" 2>/dev/null || true
    wait $SERVER_PID 2>/dev/null || true

    if [ "$FAILED" -ne 0 ]; then
        echo "=== Server Log ==="
        cat "$TEST_TMP/server.log"
        echo "=== One or more tests FAILED ==="
        exit 1
    fi

    echo "=== All tests passed ==="
'

echo "Docker tests completed successfully"
