#!/usr/bin/env python3
# TightScreen 上行语音旁路：页面内自建 getUserMedia 采集 + 独立 WebSocket
# 直接向手机发送 mic 帧（[0x00, ...16kHz s16le PCM]），绕开 app 失效的采集链路。
#
# 用法：
#   python3 scripts/uplink-own.py probe   # 只探测：能否自建 WS 且不影响主连接
#   python3 scripts/uplink-own.py start   # 启动旁路采集上行
#   python3 scripts/uplink-own.py stat    # 查看已发送帧数/状态
import json
import sys
import urllib.request

MCP = "http://127.0.0.1:8765/mcp"
TOKEN = open("/mnt/d/agent/meeting/token.txt").read().strip()

PROBE_JS = """(async()=>{
  if (window.__upWs && window.__upWs.readyState === 1) return 'already-open';
  const ws = new WebSocket('ws://127.0.0.1:18000');
  ws.binaryType = 'arraybuffer';
  ws.onmessage = ()=>{};   // 下行视频/音频直接丢弃，避免背压
  window.__upWs = ws;
  const st = await new Promise(r=>{
    ws.onopen = ()=>r('open');
    ws.onerror = ()=>r('error');
    ws.onclose = ()=>r('closed');
    setTimeout(()=>r('timeout'), 4000);
  });
  return 'own-ws='+st+' main-status='+((document.querySelector('#status')||{}).textContent||'');
})()"""

START_JS = """(async()=>{
  if (window.__upCap) return 'already-running sent='+window.__upSent;
  if (!window.__upWs || window.__upWs.readyState !== 1) return 'no-ws';
  const ws = window.__upWs;
  // 音源是数字 TTS PCM，不是真麦克风：关掉 AGC/降噪/回声消除，
  // 避免 Chrome 自动增益把持续较响的输入越压越小。
  const stream = await navigator.mediaDevices.getUserMedia({audio:{
    channelCount:1, echoCancellation:false, noiseSuppression:false, autoGainControl:false}});
  const ctx = new AudioContext();
  const src = ctx.createMediaStreamSource(stream);
  const sp = ctx.createScriptProcessor(2048, 1, 1);
  const gain = ctx.createGain(); gain.gain.value = 0;
  // App 端 AudioTrack 固定 48000Hz 且不重采样（screen-app CaptureService.java:637），
  // 所以这里直接上采样到 48kHz 发送，避免 16k 数据被 3 倍速快放。
  const target = 48000, frameLen = 1920;   // 40ms @48k
  let out = new Int16Array(0);
  window.__upSent = 0;
  sp.onaudioprocess = (e)=>{
    const ch = e.inputBuffer.getChannelData(0);
    const step = ctx.sampleRate / target;
    const n = Math.floor(ch.length / step);
    const pcm = new Int16Array(n);
    for (let i=0;i<n;i++){
      let v = ch[Math.floor(i*step)];
      v = v<-1?-1 : v>1?1 : v;
      pcm[i] = (v*0x7fff)|0;
    }
    const merged = new Int16Array(out.length + pcm.length);
    merged.set(out); merged.set(pcm, out.length); out = merged;
    while (out.length >= frameLen) {
      const frame = out.slice(0, frameLen); out = out.slice(frameLen);
      if (ws.readyState === 1) {
        const buf = new Uint8Array(1 + frame.byteLength);
        buf[0] = 0;
        buf.set(new Uint8Array(frame.buffer), 1);
        ws.send(buf);
        window.__upSent++;
      }
    }
  };
  src.connect(sp); sp.connect(gain); gain.connect(ctx.destination);
  window.__upCap = {stream, ctx, sp};
  return 'own capture started ctx='+ctx.state+' rate='+ctx.sampleRate;
})()"""

STAT_JS = "'sent='+String(window.__upSent||0)+' ws='+(window.__upWs?window.__upWs.readyState:'none')+' main-status='+((document.querySelector('#status')||{}).textContent||'')"

STOP_JS = """(async()=>{
  if (!window.__upCap) return 'not-running';
  try { window.__upCap.sp.disconnect(); } catch(e){}
  try { window.__upCap.stream.getTracks().forEach(t=>t.stop()); } catch(e){}
  try { await window.__upCap.ctx.close(); } catch(e){}
  window.__upCap = null;
  return 'stopped';
})()"""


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
    raw = urllib.request.urlopen(req, timeout=30).read().decode()
    for line in raw.splitlines():
        if line.startswith("data:"):
            return json.loads(line[5:])["result"]["content"][0]["text"]
    return raw


if __name__ == "__main__":
    cmd = sys.argv[1] if len(sys.argv) > 1 else "stat"
    js = {"probe": PROBE_JS, "start": START_JS, "stop": STOP_JS, "stat": STAT_JS}[cmd]
    print(mcp_eval(js))
