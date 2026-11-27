#!/usr/bin/env bash
# Build the web bundle and the Go binary without requiring make.
set -euo pipefail

cd "$(dirname "$0")/.."

if [ ! -d web/node_modules ]; then
  (cd web && npm ci)
fi
(cd web && npm run build)

version="${TODO_VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo 0.4.0-m3)}"
go build -trimpath \
  -ldflags "-s -w -X github.com/cn-maul/todo/internal/buildinfo.Version=${version}" \
  -o bin/todo ./cmd/todo

echo "built bin/todo (${version})"
