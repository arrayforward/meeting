#!/usr/bin/env python3
# 诊断 TightScreen 上行语音：Hook 页面 WebSocket.send，统计二进制帧数量。
# 用法：
#   python3 scripts/diag-uplink.py hook   # 安装 hook 并清零计数
#   python3 scripts/diag-uplink.py read   # 读取当前计数
import json
import sys
import urllib.request

MCP = "http://127.0.0.1:8765/mcp"
TOKEN = open("/mnt/d/agent/meeting/token.txt").read().strip()

HOOK_JS = """(()=>{
  if (!window.__hk2) {
    window.__hk2 = true;
    const o = Worker.prototype.postMessage;
    Worker.prototype.postMessage = function(m, t) {
      try {
        if (m && m.t === 'mic') window.__mic = (window.__mic||0)+1;
        window.__all = (window.__all||0)+1;
      } catch(e){}
      return o.apply(this, arguments);
    };
  }
  window.__mic = 0; window.__all = 0;
  return 'hooked2';
})()"""

READ_JS = "'mic='+String(window.__mic||0)+' all='+String(window.__all||0)"


def mcp_eval(script: str) -> str:
    body = json.dumps({
        "jsonrpc": "2.0", "id": 1, "method": "tools/call",
        "params": {"name": "evaluate", "arguments": {"script": script}},
    }).encode()
    req = urllib.request.Request(MCP, data=body, headers={
        "Authorization": f"Bearer {TOKEN}",
        "Content-Type": "application/json",
        "Accept": "application/json, text/event-stream",
    })
    raw = urllib.request.urlopen(req, timeout=15).read().decode()
    # SSE 格式：data: {...}，取 content[0].text
    for line in raw.splitlines():
        if line.startswith("data:"):
            msg = json.loads(line[5:])
            return msg["result"]["content"][0]["text"]
    return raw


if __name__ == "__main__":
    cmd = sys.argv[1] if len(sys.argv) > 1 else "read"
    if cmd == "hook":
        print(mcp_eval(HOOK_JS))
    else:
        print(mcp_eval(READ_JS))
