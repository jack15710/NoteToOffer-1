#!/usr/bin/env bash
# 交叉编译 Linux 二进制（pure Go SQLite，无需 CGO）
set -euo pipefail
cd "$(dirname "$0")/../server"
source ../goenv.sh 2>/dev/null || true
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" \
  -o ../onekey/pivotpath-server-linux-amd64 ./cmd/pivotpath
echo "built: onekey/pivotpath-server-linux-amd64"
