#!/usr/bin/env bash
# clone-product.sh — clone an existing product into a new one, swapping all name strings.
#
# Usage:
#   ./scripts/clone-product.sh <source_product> <dest_group/dest_id> <display_name> <backend_port> <frontend_port>
#
# Examples:
#   ./scripts/clone-product.sh products/ceo_group/ceo_for_tech axon_group/axon_v3 "Axon V3" 3459 5177
#   ./scripts/clone-product.sh products/axon_group/axon_v3 axon_group/axon_exp "Axon Exp" 3460 5178
#
# What it does:
#   1. Copies source frontend → products/<dest_group>/<dest_id>/frontend/  (skips node_modules, dist)
#   2. Replaces all product-id strings and display-name strings throughout
#   3. Updates ports in vite.config.ts and dev.sh
#   4. Scaffolds Go main.go + server/server.go + dev.sh
#   5. Writes product.json (the single source of truth for name/ports)
#   6. Appends the new product to shell/frontend/src/registry.ts
#
# Changing the display name later:
#   Edit products/<group>/<id>/product.json → run: ./scripts/rename-product.sh <product_dir> "New Name"

set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

if [[ $# -lt 5 ]]; then
  echo "Usage: $0 <source_product> <dest_group/dest_id> <display_name> <backend_port> <frontend_port>"
  exit 1
fi

SRC_DIR="$ROOT/$1"
DEST_PATH="$2"
DISPLAY_NAME="$3"
BACKEND_PORT="$4"
FRONTEND_PORT="$5"

SRC_ID="$(basename "$SRC_DIR")"
DEST_ID="${DEST_PATH##*/}"
DEST_GROUP="${DEST_PATH%/*}"
DEST_DIR="$ROOT/products/$DEST_PATH"

if [[ ! -d "$SRC_DIR" ]]; then
  echo "Source not found: $SRC_DIR"
  exit 1
fi

if [[ -d "$DEST_DIR" ]]; then
  echo "Destination already exists: $DEST_DIR"
  exit 1
fi

# Read source product.json for its display name and ports (if present)
SRC_DISPLAY_NAME="Axon"
SRC_BACKEND_PORT="3457"
SRC_FRONTEND_PORT="5174"
if [[ -f "$SRC_DIR/product.json" ]]; then
  SRC_DISPLAY_NAME="$(python3 -c "import json,sys; d=json.load(open('$SRC_DIR/product.json')); print(d.get('display_name','Axon'))")"
  SRC_BACKEND_PORT="$(python3 -c "import json,sys; d=json.load(open('$SRC_DIR/product.json')); print(d.get('backend_port','3457'))")"
  SRC_FRONTEND_PORT="$(python3 -c "import json,sys; d=json.load(open('$SRC_DIR/product.json')); print(d.get('frontend_port','5174'))")"
fi

echo "→ cloning $SRC_ID → $DEST_ID"
echo "  display name : $DISPLAY_NAME"
echo "  backend port : $BACKEND_PORT"
echo "  frontend port: $FRONTEND_PORT"

mkdir -p "$DEST_DIR"

# ── 1. Copy frontend (exclude node_modules and dist) ────────────────────────
echo "→ copying frontend…"
rsync -a --exclude='node_modules/' --exclude='dist/' "$SRC_DIR/frontend/" "$DEST_DIR/frontend/"

# ── 2. String replacement in all text files ──────────────────────────────────
echo "→ replacing strings…"
SED_FLAGS=(-i '')
if [[ "$(uname)" == "Linux" ]]; then
  SED_FLAGS=(-i)
fi

find "$DEST_DIR/frontend" -type f \( \
  -name "*.ts" -o -name "*.tsx" -o -name "*.json" \
  -o -name "*.md"  -o -name "*.html" -o -name "*.css" \
\) | while read -r f; do
  # product id swap
  sed "${SED_FLAGS[@]}" "s/${SRC_ID}/${DEST_ID}/g" "$f"
  # display name swap
  sed "${SED_FLAGS[@]}" "s/${SRC_DISPLAY_NAME}/${DISPLAY_NAME}/g" "$f"
  # port swaps
  sed "${SED_FLAGS[@]}" "s/${SRC_BACKEND_PORT}/${BACKEND_PORT}/g" "$f"
  sed "${SED_FLAGS[@]}" "s/${SRC_FRONTEND_PORT}/${FRONTEND_PORT}/g" "$f"
done

# ── 3. product.json ───────────────────────────────────────────────────────────
cat > "$DEST_DIR/product.json" <<EOF
{
  "id":            "$DEST_ID",
  "display_name":  "$DISPLAY_NAME",
  "group":         "$DEST_GROUP",
  "backend_port":  $BACKEND_PORT,
  "frontend_port": $FRONTEND_PORT,
  "cloned_from":   "$SRC_ID"
}
EOF

# ── 4. Go server stub ─────────────────────────────────────────────────────────
echo "→ scaffolding Go backend…"
mkdir -p "$DEST_DIR/server"

cat > "$DEST_DIR/server/server.go" <<EOF
package server

import (
	"github.com/gofiber/fiber/v2"
	axonserver "github.com/tyrohunt/axon/server"
)

type Config = axonserver.Config

func New(cfg Config) *fiber.App { return axonserver.New(cfg) }
EOF

cat > "$DEST_DIR/main.go" <<EOF
package main

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"github.com/tyrohunt/axon/products/${DEST_GROUP}/${DEST_ID}/server"
)

func main() {
	experimentsDir := os.Getenv("AXON_DIR")
	if experimentsDir == "" {
		exe, err := os.Executable()
		if err != nil {
			log.Fatal(err)
		}
		experimentsDir = filepath.Dir(exe)
	}

	distDir := os.Getenv("AXON_DIST_DIR")
	if distDir == "" {
		distDir = filepath.Join(experimentsDir, "web", "dist")
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "$BACKEND_PORT"
	}

	contextTokenLimit := 50_000
	if v := os.Getenv("AXON_CONTEXT_LIMIT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			contextTokenLimit = n
		}
	}
	softTokenLimit := 250_000
	if v := os.Getenv("AXON_SOFT_LIMIT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			softTokenLimit = n
		}
	}
	hardTokenLimit := 300_000
	if v := os.Getenv("AXON_HARD_LIMIT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			hardTokenLimit = n
		}
	}
	questionTarget := 0
	if v := os.Getenv("AXON_QUESTION_COUNT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			questionTarget = n
		}
	}

	claudeCLIPath := os.Getenv("CLAUDE_CLI_PATH")
	if claudeCLIPath == "" {
		if found, err := exec.LookPath("claude"); err == nil {
			claudeCLIPath = found
		}
	}

	dummyRoleMode := os.Getenv("DUMMY_ROLE_MODE")
	if dummyRoleMode == "" {
		dummyRoleMode = "normal"
	}

	maxTenants := 0
	if v := os.Getenv("AXON_MAX_TENANTS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			maxTenants = n
		}
	}

	app := server.New(server.Config{
		ExperimentsDir:    experimentsDir,
		DistDir:           distDir,
		Port:              port,
		AnthropicAPIKey:   os.Getenv("ANTHROPIC_API_KEY"),
		ClaudeCLIPath:     claudeCLIPath,
		DummyRoleMode:     dummyRoleMode,
		MaxTenants:        maxTenants,
		ContextTokenLimit: contextTokenLimit,
		SoftTokenLimit:    softTokenLimit,
		HardTokenLimit:    hardTokenLimit,
		QuestionTarget:    questionTarget,
	})

	log.Printf("${DEST_ID} API on http://localhost:%s", port)
	log.Fatal(app.Listen(":" + port))
}
EOF

# ── 5. dev.sh ─────────────────────────────────────────────────────────────────
cat > "$DEST_DIR/dev.sh" <<EOF
#!/usr/bin/env bash
# dev.sh — build frontend + start ${DEST_ID} standalone server
AXON_QUESTION_COUNT=10
AXON_LEVEL_OVERRIDE="medium"
DUMMY_ROLE_MODE="developer"
set -e

SCRIPT_DIR="\$(cd "\$(dirname "\$0")" && pwd)"
PORT="\${1:-$BACKEND_PORT}"

echo "→ building ${DEST_ID} frontend…"
cd "\$SCRIPT_DIR/frontend"
npm run build

echo "→ starting ${DEST_ID} on :\$PORT"
cd "\$SCRIPT_DIR"
AXON_LEVEL_OVERRIDE="\$AXON_LEVEL_OVERRIDE" AXON_QUESTION_COUNT="\$AXON_QUESTION_COUNT" \\
  DUMMY_ROLE_MODE="\$DUMMY_ROLE_MODE" AXON_DIR="\$SCRIPT_DIR" PORT="\$PORT" go run .
EOF
chmod +x "$DEST_DIR/dev.sh"

# ── 6. CLAUDE.md stub ─────────────────────────────────────────────────────────
cat > "$DEST_DIR/CLAUDE.md" <<EOF
# ${DISPLAY_NAME} — Product Index

Cloned from: \`${SRC_ID}\`
Product ID:  \`${DEST_ID}\`
Ports:       backend :${BACKEND_PORT} · frontend dev :${FRONTEND_PORT}

## Product-local docs (add as the product evolves)

This directory is the root for all documentation specific to ${DISPLAY_NAME}.
Platform-level concerns live in the gradient_forge root CLAUDE.md and PLATFORM_DESIGN.md.

## Architecture

Backend: \`server/server.go\` currently delegates to the root axon server.
Frontend: \`frontend/\` — lib-mode Vite build, lazy-loaded by the shell.

To diverge: copy relevant handlers into \`server/\` and stop delegating.
EOF

# ── 7. Register in shell registry ────────────────────────────────────────────
REGISTRY="$ROOT/shell/frontend/src/registry.ts"
if grep -q "$DEST_ID" "$REGISTRY"; then
  echo "→ shell registry already has $DEST_ID, skipping"
else
  echo "→ registering in shell registry…"
  sed "${SED_FLAGS[@]}" "s|^}|  ${DEST_ID}: productLazy('/assets/products/${DEST_ID}.js'),\n}|" "$REGISTRY"
fi

echo ""
echo "✓ $DEST_ID created at products/$DEST_PATH"
echo ""
echo "Next steps:"
echo "  1. cd products/$DEST_PATH/frontend && npm install"
echo "  2. Add '$DEST_ID' to shell/frontend/src/products.ts PRODUCTS array"
echo "  3. Run ./dev.sh from repo root to rebuild everything"
