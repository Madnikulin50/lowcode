#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
VERSION="${VERSION:-2026.09.20}"
BASE_IMAGE="${BASE_IMAGE:-madnikulin50/pnp-lowcode:${VERSION}}"

mkdir -p "$SCRIPT_DIR/data"
TMP_DIR="$(mktemp -d "$SCRIPT_DIR/data/build-XXXXXX")"
trap 'rm -rf "$TMP_DIR"' EXIT

(cd "$REPO_ROOT/server" && go build -o "$TMP_DIR/lowcode-server" ./cmd/corteza)
cat > "$TMP_DIR/Dockerfile" <<EOF
FROM $BASE_IMAGE
COPY lowcode-server /pnp/lowcode-server--linux-amd64
EOF

if [[ -f "$REPO_ROOT/client3/web/compose/dist/index.html" ]]; then
  mkdir -p "$TMP_DIR/webapp-compose"
  cp -r "$REPO_ROOT/client3/web/compose/dist/." "$TMP_DIR/webapp-compose/"
  rm -f "$TMP_DIR/webapp-compose/config.js"
  cat >> "$TMP_DIR/Dockerfile" <<EOF
RUN rm -rf /pnp/webapp/compose/webapp-assets /pnp/webapp/compose/index.html /pnp/webapp/compose/icons /pnp/webapp/compose/maps
COPY webapp-compose/ /pnp/webapp/compose/
EOF
fi

docker build -t "madnikulin50/pnp-lowcode:${VERSION}" "$TMP_DIR"
echo "Built madnikulin50/pnp-lowcode:${VERSION}"
