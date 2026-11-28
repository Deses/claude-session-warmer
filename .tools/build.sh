#!/usr/bin/env bash
# Builds the plugin for linux/amd64 from Windows (Git Bash) or Linux.
# Needs Go and zig on PATH; zig is the C cross-compiler for cgo.
# Usage: .tools/build.sh [version]   (default 0.1.0)
set -euo pipefail

version="${1:-0.1.0}"
root="$(cd "$(dirname "$0")/.." && pwd)"
out="$root/dist/claude-session-warmer-v$version.so"

cd "$root"
CGO_ENABLED=0 go test ./internal/...
mkdir -p dist
# glibc 2.31 keeps the library loadable on older Debian/Ubuntu hosts too.
CGO_ENABLED=1 GOOS=linux GOARCH=amd64 CC="zig cc -target x86_64-linux-gnu.2.31" \
	go build -buildmode=c-shared -trimpath -ldflags "-s -w -X main.pluginVersion=$version" -o "$out" .
echo "$out"
