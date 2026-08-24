#!/usr/bin/env bash
# 生成 asr/tts 的 Go gRPC 桩（离线，利用 feino 的模块缓存）
# 用法: bash scripts/gen-stubs.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
FEINO=/mnt/d/agent/feino
GO_BIN="$FEINO/.tools/go/bin"
GOPATH="$FEINO/.gopath"
TOOLS="$ROOT/.tools"
PLUGIN_BIN="$TOOLS/bin"

export PATH="$GO_BIN:$PLUGIN_BIN:$PATH"
export GOPATH
export GOFLAGS=-mod=mod
export GOSUMDB=off
export GOPROXY=off

mkdir -p "$PLUGIN_BIN" "$ROOT/gen/asrv1" "$ROOT/gen/ttsv1"

# --- 1. 离线构建 protoc 插件（缓存中源码就绪，重复运行跳过） ---
if [[ ! -x "$PLUGIN_BIN/protoc-gen-go" ]]; then
    rm -rf /tmp/pb
    cp -r "$GOPATH/pkg/mod/google.golang.org/protobuf@v1.36.6" /tmp/pb
    chmod -R u+w /tmp/pb
    (cd /tmp/pb/cmd/protoc-gen-go && go build -o "$PLUGIN_BIN/protoc-gen-go" .)
fi

if [[ ! -x "$PLUGIN_BIN/protoc-gen-go-grpc" ]]; then
    rm -rf /tmp/pggen-grpc
    cp -r "$GOPATH/pkg/mod/google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1" /tmp/pggen-grpc
    chmod -R u+w /tmp/pggen-grpc
    cat > /tmp/pggen-grpc/go.mod <<'EOF'
module google.golang.org/grpc/cmd/protoc-gen-go-grpc

go 1.21

require (
	google.golang.org/grpc v1.73.0
	google.golang.org/protobuf v1.36.6
)
EOF
    (cd /tmp/pggen-grpc && go build -o "$PLUGIN_BIN/protoc-gen-go-grpc" .)
fi

# --- 2. protoc 选型：优先 WSL protoc；若 < 3.19 则跨调 Windows protoc ---
PROTOC="$(command -v protoc || true)"
if [[ -z "$PROTOC" ]]; then
    WIN_PROTOC="/mnt/c/Users/hubinix/AppData/Local/Microsoft/WinGet/Packages/Google.Protobuf_Microsoft.Winget.Source_8wekyb3d8bbwe/bin/protoc.exe"
    [[ -f "$WIN_PROTOC" ]] && PROTOC="$WIN_PROTOC"
fi
if [[ -z "$PROTOC" ]]; then
    echo "ERROR: no protoc found" >&2
    exit 1
fi

# --- 3. 生成桩 ---
cd "$ROOT"
"$PROTOC" --proto_path=proto \
  --go_out=gen --go_opt=module=meeting/gen \
  --go_opt=Masr.proto=meeting/gen/asrv1 \
  --go_opt=Mtts.proto=meeting/gen/ttsv1 \
  --go-grpc_out=gen --go-grpc_opt=module=meeting/gen \
  --go-grpc_opt=Masr.proto=meeting/gen/asrv1 \
  --go-grpc_opt=Mtts.proto=meeting/gen/ttsv1 \
  proto/asr.proto proto/tts.proto

echo "OK: $(ls gen/asrv1 gen/ttsv1)"
