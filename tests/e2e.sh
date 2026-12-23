#!/usr/bin/env bash
# @@License : WTFPL
set -euo pipefail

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
if [ -z "$INTERNAL_NAME" ]; then
  INTERNAL_NAME="$PROJECT_NAME"
fi
TMP_ROOT="${TMPDIR:-$HOME/.local/tmp}"
PROJECT_TMP_DIR="${PROJECT_TMP_DIR:-${TMP_ROOT}/${PROJECT_ORG}/${INTERNAL_NAME}}"
RUNS_DIR="$PROJECT_TMP_DIR/runs"
GO_CACHE="${GO_CACHE:-$PROJECT_TMP_DIR/go/mod}"
CANONICAL_CACHE_DIR="$PROJECT_TMP_DIR/go/build"
mkdir -p "$RUNS_DIR" "$GO_CACHE" "$CANONICAL_CACHE_DIR"
chmod 700 "$PROJECT_TMP_DIR" "$RUNS_DIR"
TEMP_DIR=$(mktemp -d "$RUNS_DIR/${INTERNAL_NAME}-XXXXXX")
chmod 700 "$TEMP_DIR"
reject_cache_path() {
  printf 'E2E cache must be the project Go build cache at %s\n' "$CANONICAL_CACHE_DIR" >&2
  rm -r -- "$TEMP_DIR"
  exit 2
}
if [ -n "${PROJECT_E2E_CACHE_DIR:-}" ] && [ "$PROJECT_E2E_CACHE_DIR" != "$CANONICAL_CACHE_DIR" ]; then
  reject_cache_path
fi
if [ -L "$CANONICAL_CACHE_DIR" ] || [ ! -d "$CANONICAL_CACHE_DIR" ]; then
  reject_cache_path
fi
CONTAINER_TEMP_DIR="/tmp/${PROJECT_ORG}/$(basename "$TEMP_DIR")"
CONTAINER_CACHE_DIR="/tmp/${PROJECT_ORG}/go/build"
CONTAINER_NAME="${PROJECT_NAME}-$(od -An -N4 -tx1 /dev/urandom | tr -d ' \n')"
NETWORK_NAME="${PROJECT_NAME}-test-${CONTAINER_NAME##*-}"
DOCKER_MEM="${DOCKER_MEM:-4g}"
DOCKER_CPUS="${DOCKER_CPUS:-2}"
DOCKER_CPU_SHARES="${DOCKER_CPU_SHARES:-256}"
DOCKER_TIMEOUT="${DOCKER_TIMEOUT:-3600}"
DOCKER_TEST_SUBNET="${DOCKER_TEST_SUBNET:-}"
NETWORK_CREATED=0
cleanup() {
  result=$?
  docker rm -f "$CONTAINER_NAME" >/dev/null 2>&1 || true
  if ((NETWORK_CREATED)); then
    docker network rm "$NETWORK_NAME" >/dev/null 2>&1 || true
  fi
  if ((result == 0)); then
    rm -r -- "$TEMP_DIR"
  else
    printf 'E2E artifacts retained at %s\n' "$TEMP_DIR" >&2
  fi
  return "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

E2E_IMAGE="${PROJECT_E2E_IMAGE:-casjaysdev/go:latest}"
DOCKER_VOLUMES=(--volume "$PROJECT_DIR:/app:ro" --volume "$GO_CACHE:/usr/local/share/go/pkg/mod:rw" --volume "$TEMP_DIR:$CONTAINER_TEMP_DIR:rw" --volume "$CANONICAL_CACHE_DIR:$CONTAINER_CACHE_DIR:rw")

if [ -n "$DOCKER_TEST_SUBNET" ]; then
  docker network create --subnet "$DOCKER_TEST_SUBNET" "$NETWORK_NAME" >/dev/null
else
  docker network create "$NETWORK_NAME" >/dev/null
fi
NETWORK_CREATED=1

# The script body expands inside the container shell, not on the host.
# shellcheck disable=SC2016
timeout -k 30 "$DOCKER_TIMEOUT" docker run --rm --no-healthcheck \
  --name "$CONTAINER_NAME" \
  --memory="$DOCKER_MEM" \
  --cpus="$DOCKER_CPUS" \
  --cpu-shares="$DOCKER_CPU_SHARES" \
  --network "$NETWORK_NAME" \
  "${DOCKER_VOLUMES[@]}" \
  --workdir /app \
  --env PROJECT_E2E_TMP="$CONTAINER_TEMP_DIR" \
  --env PROJECT_E2E_CACHE_DIR="$CONTAINER_CACHE_DIR" \
  --env TMPDIR="$CONTAINER_TEMP_DIR" \
  --env PROJECT_E2E_TEST_FILTER="${PROJECT_E2E_TEST_FILTER:-}" \
  "$E2E_IMAGE" sh -ec '
    if ! command -v chromium-browser >/dev/null 2>&1 && ! command -v chromium >/dev/null 2>&1; then
      apk add --no-cache --force-overwrite chromium su-exec >/dev/null
    fi
    CACHE_HOME="$PROJECT_E2E_TMP/home"
    CACHE_GOTMP="$PROJECT_E2E_TMP/go-tmp"
    CACHE_GOCACHE="$PROJECT_E2E_CACHE_DIR"
    for path in "$PROJECT_E2E_CACHE_DIR" "$CACHE_HOME" "$CACHE_GOTMP"; do
      if [ -L "$path" ]; then
        echo "E2E cache path must not contain symlinks: $path" >&2
        exit 2
      fi
    done
    mkdir -p "$CACHE_HOME" "$CACHE_GOTMP"
    adduser -D -h "$PROJECT_E2E_TMP/home" gitignore
    chown -R gitignore:gitignore "$PROJECT_E2E_TMP" "$PROJECT_E2E_CACHE_DIR"
    HOME="$PROJECT_E2E_TMP/home"
    GOCACHE="$CACHE_GOCACHE"
    GOMODCACHE=/usr/local/share/go/pkg/mod
    GOTMPDIR="$CACHE_GOTMP"
    GOFLAGS="-p=2 -buildvcs=false"
    GOMAXPROCS=2
    su-exec gitignore:gitignore env HOME="$HOME" GOCACHE="$GOCACHE" GOMODCACHE="$GOMODCACHE" GOTMPDIR="$GOTMPDIR" GOFLAGS="$GOFLAGS" GOMAXPROCS="$GOMAXPROCS" go mod download
    su-exec gitignore:gitignore env HOME="$HOME" GOCACHE="$GOCACHE" GOMODCACHE="$GOMODCACHE" GOTMPDIR="$GOTMPDIR" GOFLAGS="$GOFLAGS" GOMAXPROCS="$GOMAXPROCS" go build -trimpath -o "$PROJECT_E2E_TMP/gitignore-server" ./src
    if [ -n "$PROJECT_E2E_TEST_FILTER" ]; then
      set -- -run "$PROJECT_E2E_TEST_FILTER" ./tests/e2e/...
    else
      set -- ./tests/e2e/...
    fi
    exec su-exec gitignore:gitignore env HOME="$HOME" TMPDIR="$TMPDIR" GOCACHE="$GOCACHE" GOMODCACHE="$GOMODCACHE" GOTMPDIR="$GOTMPDIR" GOFLAGS="$GOFLAGS" GOMAXPROCS="$GOMAXPROCS" PROJECT_E2E_SERVER_BINARY="$PROJECT_E2E_TMP/gitignore-server" GOPROXY=off HTTP_PROXY=http://127.0.0.1:1 HTTPS_PROXY=http://127.0.0.1:1 ALL_PROXY=http://127.0.0.1:1 http_proxy=http://127.0.0.1:1 https_proxy=http://127.0.0.1:1 all_proxy=http://127.0.0.1:1 NO_PROXY=127.0.0.1,localhost no_proxy=127.0.0.1,localhost go test -tags e2e -count=1 "$@"
  '
