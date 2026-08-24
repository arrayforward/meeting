#!/usr/bin/env bash
# 在 Windows 侧添加 portproxy：让 Windows 的 http://127.0.0.1:<port> 转发到 WSL。
# 需要管理员权限（UAC 弹窗确认一次）；也可直接访问 http://<WSL_IP>:<port> 免配置。
#
# 用法: bash scripts/portproxy.sh [8080 ...]      # 添加（默认 8080）
#       bash scripts/portproxy.sh remove [8080]   # 删除
set -euo pipefail

ACTION="add"
[[ "${1:-}" == "remove" ]] && { ACTION="remove"; shift; }
PORTS=("$@")
[[ ${#PORTS[@]} -eq 0 ]] && PORTS=(8080)

WSL_IP=$(hostname -I | awk '{print $1}')
[[ -n "$WSL_IP" ]] || { echo "ERROR: 取不到 WSL IP" >&2; exit 1; }

WIN_TMP="/mnt/c/Users/hubinix/AppData/Local/Temp/opencode"
mkdir -p "$WIN_TMP"
PS1="$WIN_TMP/portproxy.ps1"

{
  echo "\$ErrorActionPreference='Stop'"
  for P in "${PORTS[@]}"; do
    echo "netsh interface portproxy delete v4tov4 listenport=$P listenaddress=127.0.0.1 2>\$null"
    if [[ "$ACTION" == "add" ]]; then
      echo "netsh interface portproxy add v4tov4 listenport=$P listenaddress=127.0.0.1 connectport=$P connectaddress=$WSL_IP"
    fi
  done
} > "$PS1"

WIN_PATH=$(wslpath -w "$PS1")
if powershell.exe -NoProfile -Command "Start-Process powershell -Verb RunAs -Wait -ArgumentList '-NoProfile','-ExecutionPolicy','Bypass','-File','$WIN_PATH'" 2>/dev/null; then
  echo "==> 已在 Windows 侧配置 portproxy（UAC 确认后生效）"
  echo "    现在可在 Windows 浏览器访问: http://127.0.0.1:8080"
else
  echo "==> 提权失败（未点确认？），可直接访问: http://$WSL_IP:8080"
fi

echo "=== 当前 Windows portproxy ==="
powershell.exe -NoProfile -Command "netsh interface portproxy show all" 2>/dev/null || true
