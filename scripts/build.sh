#!/usr/bin/env bash
# 构建 meeting 编排器与工具
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
export PATH=/mnt/d/agent/feino/.tools/go/bin:$PATH
export GOPATH=/mnt/d/agent/feino/.gopath
export GOFLAGS=-mod=mod
export GOSUMDB=off
export GOPROXY=off

cd "$ROOT"
mkdir -p bin
go build -o bin/orchestrator ./cmd/orchestrator
go build -o bin/gen-speaker ./cmd/gen-speaker
go build -o bin/echo-minutes ./cmd/echo-minutes
echo "OK: bin/orchestrator bin/gen-speaker bin/echo-minutes"
