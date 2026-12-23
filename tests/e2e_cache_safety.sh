#!/usr/bin/env bash
# @@License : WTFPL
set -euo pipefail

PROJECT_DIR=$(git rev-parse --show-toplevel)
PROJECT_ORG=$(awk '/^## Project variables/{inside=1; next} /^## /{inside=0} inside && /^project_org:[[:space:]]*/{sub(/^project_org:[[:space:]]*/, ""); print; exit}' "$PROJECT_DIR/IDEA.md")
INTERNAL_NAME=$(awk '/^## Project variables/{inside=1; next} /^## /{inside=0} inside && /^internal_name:[[:space:]]*/{sub(/^internal_name:[[:space:]]*/, ""); print; exit}' "$PROJECT_DIR/IDEA.md")

TMP_ROOT="${TMPDIR:-$HOME/.local/tmp}"
PROJECT_TMP_DIR="$TMP_ROOT/$PROJECT_ORG/$INTERNAL_NAME"
mkdir -p "$PROJECT_TMP_DIR/runs"
TEST_ROOT=$(mktemp -d "$PROJECT_TMP_DIR/runs/${INTERNAL_NAME}-cache-test-XXXXXX")
trap 'rm -r -- "$TEST_ROOT"' EXIT
TEST_TMP="$TEST_ROOT/tmp"
mkdir -p "$TEST_TMP/$PROJECT_ORG/$INTERNAL_NAME/go"
mkdir -p "$TEST_ROOT/bin"
printf '#!/bin/sh\nexit 99\n' >"$TEST_ROOT/bin/docker"
chmod 700 "$TEST_ROOT/bin/docker"

assert_cache_rejected() {
  local cache_path=$1 output status
  if output=$(cd "$PROJECT_DIR" && PATH="$TEST_ROOT/bin:$PATH" TMPDIR="$TEST_TMP" PROJECT_TMP_DIR="$TEST_TMP/$PROJECT_ORG/$INTERNAL_NAME" PROJECT_E2E_CACHE_DIR="$cache_path" bash ./tests/e2e.sh 2>&1); then
    printf 'unsafe E2E cache path was accepted: %s\n%s\n' "$cache_path" "$output" >&2
    exit 1
  else
    status=$?
  fi
  if [ "$status" -ne 2 ] || [[ "$output" != *'E2E cache must be the project Go build cache'* ]]; then
    printf 'unsafe E2E cache path failed unexpectedly (status %s): %s\n%s\n' "$status" "$cache_path" "$output" >&2
    exit 1
  fi
}

assert_cache_rejected "$TEST_TMP/$PROJECT_ORG/${INTERNAL_NAME}-escape/../../outside"

CANONICAL_CACHE="$TEST_TMP/$PROJECT_ORG/$INTERNAL_NAME/go/build"
if output=$(cd "$PROJECT_DIR" && PATH="$TEST_ROOT/bin:$PATH" TMPDIR="$TEST_TMP" PROJECT_TMP_DIR="$TEST_TMP/$PROJECT_ORG/$INTERNAL_NAME" PROJECT_E2E_CACHE_DIR="$CANONICAL_CACHE" bash ./tests/e2e.sh 2>&1); then
  printf 'canonical E2E cache did not reach the Docker test double\n%s\n' "$output" >&2
  exit 1
else
  status=$?
fi
if [ "$status" -ne 99 ]; then
  printf 'canonical E2E cache failed before Docker (status %s):\n%s\n' "$status" "$output" >&2
  exit 1
fi
rmdir -- "$CANONICAL_CACHE"

SYMLINK_CACHE="$TEST_TMP/$PROJECT_ORG/$INTERNAL_NAME/go/build"
mkdir -p "$(dirname -- "$SYMLINK_CACHE")"
ln -s "$TEST_ROOT" "$SYMLINK_CACHE"
assert_cache_rejected "$SYMLINK_CACHE"
