#!/usr/bin/env bash
# @@License : WTFPL
# Run the project CSS rules with pinned tools outside the repository.

set -euo pipefail

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
PROJECT_DIR=$(cd -- "$SCRIPT_DIR/.." && pwd -P)
PROJECT_ORG=$(awk '/^## Project variables/{inside=1; next} /^## /{inside=0} inside && /^project_org:[[:space:]]*/{sub(/^project_org:[[:space:]]*/, ""); print; exit}' "$PROJECT_DIR/IDEA.md")
INTERNAL_NAME=$(awk '/^## Project variables/{inside=1; next} /^## /{inside=0} inside && /^internal_name:[[:space:]]*/{sub(/^internal_name:[[:space:]]*/, ""); print; exit}' "$PROJECT_DIR/IDEA.md")
if [ -z "$PROJECT_ORG" ] || [ -z "$INTERNAL_NAME" ]; then
  echo "ERROR: project_org and internal_name are required in IDEA.md" >&2
  exit 2
fi

PROJECT_TMP_DIR="${PROJECT_TMP_DIR:-${TMPDIR:-$HOME/.local/tmp}/${PROJECT_ORG}/${INTERNAL_NAME}}"
mkdir -p "$PROJECT_TMP_DIR/runs"
TOOL_DIR=$(mktemp -d "$PROJECT_TMP_DIR/runs/${INTERNAL_NAME}-XXXXXX")
chmod 700 "$TOOL_DIR"
cleanup() {
  result=$?
  rm -r -- "$TOOL_DIR"
  return "$result"
}
trap cleanup EXIT

export NPM_CONFIG_CACHE="$TOOL_DIR/npm-cache"
npm install --prefix "$TOOL_DIR" --no-save --no-package-lock --ignore-scripts --no-audit --no-fund \
  stylelint@17.16.0 stylelint-declaration-strict-value@1.12.1
cp "$PROJECT_DIR/.stylelintrc.json" "$TOOL_DIR/.stylelintrc.json"
"$TOOL_DIR/node_modules/.bin/stylelint" --config "$TOOL_DIR/.stylelintrc.json" \
  "$PROJECT_DIR"/src/server/static/css/*.css
