#!/usr/bin/env bash
# 一键拉起四个依赖服务（ASR / TTS / feino / browser-mcp）并签发 JWT。
# 用法: bash scripts/start-all.sh [--skip-health]
set -euo pipefail

ASR_DIR=/mnt/d/vit/asr
TTS_DIR=/mnt/d/vit/tts
FEINO_DIR=/mnt/d/agent/feino
BMCP_DIR=/mnt/d/agent/browser-mcp
LOG_DIR=/tmp/meeting-logs
mkdir -p "$LOG_DIR"

wait_port() { # host port name
  for i in $(seq 1 60); do
    if (exec 3<>/dev/tcp/$1/$2) 2>/dev/null; then exec 3>&-; return 0; fi
    sleep 1
  done
  echo "ERROR: $3 ($1:$2) 未在 60s 内就绪" >&2
  return 1
}

# ---------- 1. ASR ----------
if ! (exec 3<>/dev/tcp/127.0.0.1/50051) 2>/dev/null; then
  (cd "$ASR_DIR" && LD_LIBRARY_PATH="$(pwd)/build/deps/sherpa-onnx-v1.13.4-linux-x64-shared/lib" \
    nohup ./build/asr_server \
      --bind 0.0.0.0:50051 \
      --model-dir /home/hubinix/build/models/paraformer-zh \
      --vad /home/hubinix/build/models/silero_vad.onnx \
      --spk-model /home/hubinix/build/models/eres2net/model.onnx \
      --voiceprints /home/hubinix/build/models/voiceprints.db \
      --threads 2 --spk-thresh 0.55 --token "" \
      >"$LOG_DIR/asr.log" 2>&1 &)
  echo "ASR started -> $LOG_DIR/asr.log"
else
  echo "ASR already running"
fi

# ---------- 2. TTS ----------
if ! (exec 3<>/dev/tcp/127.0.0.1/50061) 2>/dev/null; then
  (cd "$TTS_DIR" && \
    TTS_LOCAL_ENABLED=true TTS_LOCAL_BACKEND=sherpa \
    TTS_LOCAL_MODEL_DIR="$(pwd)/models/vits-piper-zh_CN-huayan-medium" \
    LD_LIBRARY_PATH="$(pwd)/deps/sherpa-onnx-v1.13.4/lib:${LD_LIBRARY_PATH:-}" \
    GRPC_BIND=0.0.0.0:50061 GRPC_AUTH_ENABLED=false \
    nohup ./build/tts_server >"$LOG_DIR/tts.log" 2>&1 &)
  echo "TTS started -> $LOG_DIR/tts.log"
else
  echo "TTS already running"
fi

# ---------- 3. feino（GRPC_ADDR 覆盖为 :50052 避开 ASR） ----------
if ! (exec 3<>/dev/tcp/127.0.0.1/50052) 2>/dev/null; then
  (cd "$FEINO_DIR" && \
    source config.env && \
    GRPC_ADDR=:50052 \
    nohup ./bin/feino-server >"$LOG_DIR/feino.log" 2>&1 &)
  echo "feino started -> $LOG_DIR/feino.log"
else
  echo "feino already running"
fi

# ---------- 4. browser-mcp（headless=new，本机已验证音频环回；headed 在 WSLg 上不可靠） ----------
if ! (exec 3<>/dev/tcp/127.0.0.1/8765) 2>/dev/null; then
  (cd "$BMCP_DIR" && \
    nohup ./build/browser-mcp start --port 8765 \
      >"$LOG_DIR/browser.log" 2>&1 &)
  echo "browser-mcp started -> $LOG_DIR/browser.log"
else
  echo "browser-mcp already running"
fi

# ---------- 5. JWT ----------
if [[ ! -s /mnt/d/agent/meeting/token.txt ]]; then
  (cd "$BMCP_DIR" && ./build/browser-mcp token issue --subject meeting --expires 365d \
      --out /mnt/d/agent/meeting/token.txt)
  echo "JWT issued -> /mnt/d/agent/meeting/token.txt"
fi

# ---------- 6. Windows 侧 portproxy（可选；UAC 弹窗确认一次） ----------
# 让 Windows 浏览器可通过 http://127.0.0.1:8080 访问 WSL 里的编排器控制台。
# WSL 重启后 IP 会变，需重跑 scripts/portproxy.sh 刷新。
if [[ "${1:-}" == "--portproxy" ]]; then
  bash /mnt/d/agent/meeting/scripts/portproxy.sh 8080 8765
fi

# ---------- 健康检查 ----------
if [[ "${1:-}" == "--skip-health" ]]; then exit 0; fi
echo "waiting for services..."
wait_port 127.0.0.1 50051 ASR
wait_port 127.0.0.1 50061 TTS
wait_port 127.0.0.1 50052 feino
wait_port 127.0.0.1 8765 browser-mcp
TOKEN="$(cat /mnt/d/agent/meeting/token.txt)"
echo "browser-mcp status:"
curl -s -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8765/api/status || true
echo
echo "ALL SERVICES READY"
