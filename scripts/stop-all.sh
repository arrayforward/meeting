#!/usr/bin/env bash
# 停止全部四个服务，并等待端口释放
pkill -x browser-mcp 2>/dev/null || true
pkill -x chrome 2>/dev/null || true
pkill -x pulseaudio 2>/dev/null || true
pkill -x feino-server 2>/dev/null || true
pkill -x asr_server 2>/dev/null || true
pkill -x tts_server 2>/dev/null || true

PORTS="8765 50051 50052 50061"
for i in $(seq 1 15); do
  LEFT=""
  for P in $PORTS; do
    if (exec 3<>/dev/tcp/127.0.0.1/$P) 2>/dev/null; then
      exec 3>&-
      LEFT="$LEFT $P"
    fi
  done
  if [[ -z "$LEFT" ]]; then
    echo "all ports free after ${i}s"
    exit 0
  fi
  sleep 1
done
echo "WARN: ports still busy:$LEFT" >&2
exit 1
