#!/usr/bin/env bash
# 打通 WSL Chrome → Windows 127.0.0.1:18000（adb forward → Android 手机串流）。
#
# 架构（双层隧道）：
#   WSL Chrome ──127.0.0.1:18000──▶ WSL python tunnel（本脚本 WSL 端）
#     ──172.22.16.1:18010──▶ Windows python tunnel（本脚本 Windows 端）
#     ──127.0.0.1:18000──▶ adb forward ──▶ 手机 tcp:8000（TightScreen 串流）
#
# 用法: bash scripts/start-tunnel.sh [--stop]
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TUN="$ROOT/scripts/tunnel.py"
TARGET_PORT=18000
WIN_RELAY_PORT=18010

WSL_IP=$(hostname -I | awk '{print $1}')
WIN_IP=$(ip route show default | awk '{print $3}')
LOG=/tmp/meeting-logs/tunnel.log
mkdir -p /tmp/meeting-logs

stop() {
  pkill -f "tunnel.py" 2>/dev/null || true
  powershell.exe -NoProfile -Command "Get-CimInstance Win32_Process -Filter \"Name='python.exe'\" | Where-Object { \$_.CommandLine -match 'tunnel.py' } | ForEach-Object { Stop-Process -Id \$_.ProcessId -Force }" 2>/dev/null || true
  sleep 1
  echo "tunnels stopped"
}

if [[ "${1:-}" == "--stop" ]]; then
  stop
  exit 0
fi

stop
echo "WSL IP=$WSL_IP  WIN IP=$WIN_IP"

# --- Windows 端：0.0.0.0:$WIN_RELAY_PORT -> 127.0.0.1:$TARGET_PORT ---
TUN_WIN=$(wslpath -w "$TUN")
powershell.exe -NoProfile -Command "
  \$p = Get-CimInstance Win32_Process -Filter \"Name='python.exe'\"
  if (\$p) { \$p | Where-Object { \$_.CommandLine -match 'tunnel.py' } | ForEach-Object { Stop-Process -Id \$_.ProcessId -Force } }
  Start-Process python -ArgumentList @('$TUN_WIN','-L','0.0.0.0:$WIN_RELAY_PORT','-T','127.0.0.1:$TARGET_PORT') -WindowStyle Hidden
" 2>/dev/null || echo "WARN: 启动 Windows 端隧道失败"

# --- WSL 端：127.0.0.1:$TARGET_PORT -> $WIN_IP:$WIN_RELAY_PORT ---
nohup python3 "$TUN" -L "127.0.0.1:$TARGET_PORT" -T "$WIN_IP:$WIN_RELAY_PORT" >"$LOG" 2>&1 &

sleep 2
echo "=== 验证：WSL 访问 http://127.0.0.1:$TARGET_PORT/ ==="
curl -s -m 8 -o /dev/null -w "HTTP %{http_code} size=%{size_download}\n" "http://127.0.0.1:$TARGET_PORT/" || echo "FAIL"
echo "tunnel log: $LOG"
