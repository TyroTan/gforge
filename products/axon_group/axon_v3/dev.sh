#!/usr/bin/env bash
# dev.sh — build frontend + start axon_v3 standalone server
AXON_QUESTION_COUNT=10
AXON_LEVEL_OVERRIDE="medium"
DUMMY_ROLE_MODE="developer"
set -e

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PORT="${1:-3459}"

echo "→ building axon_v3 frontend…"
cd "$SCRIPT_DIR/frontend"
npm run build

echo "→ starting axon_v3 on :$PORT"
cd "$SCRIPT_DIR"
AXON_LEVEL_OVERRIDE="$AXON_LEVEL_OVERRIDE" AXON_QUESTION_COUNT="$AXON_QUESTION_COUNT" \
  DUMMY_ROLE_MODE="$DUMMY_ROLE_MODE" AXON_DIR="$SCRIPT_DIR" PORT="$PORT" go run .
