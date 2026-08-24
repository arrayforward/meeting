# 依赖接口速查（docs/api.md）

> 日期：2026-08-24 · 对应代码版本：`695d647`

本仓库编排器对接的四个外部服务接口契约速查。详细契约以各服务仓库为准：

- browser-mcp：`/mnt/d/agent/browser-mcp/docs/{tools,api,audio}.md`
- feino：`/mnt/d/agent/feino/docs/api.md`、`proto/agent.proto`
- vit/asr：`/mnt/d/vit/asr/docs/API.md`、`proto/asr.proto`
- vit/tts：`/mnt/d/vit/tts/docs/API.md`、`proto/tts.proto`

---

## 1. browser-mcp（HTTP + MCP，`127.0.0.1:8765`）

### 1.1 MCP 调用格式（streamable HTTP）

```
POST /mcp
Authorization: Bearer <JWT>
Content-Type: application/json
Accept: application/json, text/event-stream

{"jsonrpc":"2.0","id":1,"method":"tools/call",
 "params":{"name":"<tool>","arguments":{...}}}
```

- 响应为 SSE（`data: {...}`），`result.content[0].text` 是工具返回 JSON **再序列化一次**
  的字符串——调用方需二次 `json.Unmarshal`（见 `internal/mcp/client.go`）；
- 全部工具鉴权 JWT（HS256），媒体 URL `/media/<id>` 免鉴权（随机 id 即口令）；
- 客户端超时 120s（`internal/mcp` 硬编码）。

### 1.2 本仓库使用的 MCP 工具

| 工具 | arguments（本仓库实际传参） | 返回要点 |
|---|---|---|
| `navigate` | `{url, wait_until:"load", timeout_ms:60000}` | — |
| `click` | `{selector, timeout_ms:5000}` | — |
| `type_text` | `{selector, text, clear:true}` | 原生 value setter + input/change 事件 |
| `wait_ms` | `{ms}` | — |
| `evaluate` | `{script}` | JS 返回值字符串化；**tap、机器校验、上行旁路注入都走它** |
| `screenshot` | `{full_page:false}` | `{base64, url, saved}`，base64 PNG |
| `screenshot`（存档） | `{full_page:false, save:true, name:"joined.png"}` | `{url}`，存服务端媒体目录（orchestrator 入会后留档） |
| `record_browser_audio` | `{duration_s}`（默认配置 4.0） | `{base64, sample_rate:16000, channels:1, duration_ms, bytes}`，base64 内是 **16kHz mono WAV**（44 字节头，送 ASR 前需剥离） |
| `inject_audio` | `{media, wait:true}` | media 支持 http(s) URL / data URL / raw base64 / 服务端路径；本仓库用 `data:audio/wav;base64,...`；`wait:true` 阻塞到播完 |
| `media_upload` | `{path}`（服务端文件绝对路径） | `{url}` → `http://127.0.0.1:8765/media/<id>`（gen-speaker / 自动测试页用） |
| `status` | `{}` | `{devices_ready, browser_running, listening, sample_rate}` |

说明：

- **tap 不是 MCP 工具**：视觉 Agent 的 `tap` 动作由 Go 侧生成 JS、经 `evaluate`
  在 `canvas#screen` 上合成 `PointerEvent`（pointerdown/up）实现
  （`internal/browser/agent.go tapScript`，先打桩 `setPointerCapture` 防合成事件
  pointerId 非活动指针抛异常）；
- 未使用：`get_url/get_title/back/forward/reload/snapshot/press/select_option/`
  `list_pages/new_page/close_page/activate_page/wait_for_selector/get_devices/`
  `audio_stream_url/audio_play_url/speak/start_listening/stop_listening/`
  `get_transcripts/clear_transcripts/listen_for_response/inject_video/`
  `inject_webcam/stop_video/stop_webcam/video_status`。

### 1.3 REST 端点（冒烟 / 调试用）

```
POST /api/media/upload?name=meeting.html     # 上传文件 → {url, media_id}
GET  /media/<id>                              # 免鉴权下载（text/html 由扩展名判定）
GET  /api/browser/screenshot?full_page=1      # 直接拿 PNG 二进制
POST /api/audio/record                        # {"duration_s":3} → 同 record_browser_audio
POST /api/audio/inject                        # {"media":..., "wait":...}
GET  /api/status                              # 健康/就绪
```

编排器与 echo-minutes 均走 MCP 工具面（§1.2）；REST 面主要用于人工调试与冒烟。

### 1.4 JWT

```bash
./build/browser-mcp token issue --subject meeting --expires 365d --out /mnt/d/agent/meeting/token.txt
./build/browser-mcp token verify "$(cat /mnt/d/agent/meeting/token.txt)"
```

`~/.browser-mcp` 被清理后 secret 变化，必须重新签发（`scripts/restart-browser.sh` 自动处理）。

## 2. feino（gRPC，`127.0.0.1:50052`，package `mediator`）

proto：`D:\agent\feino\proto\agent.proto`；Go 桩：`feino/gen/agentv1`（经 go.mod replace 复用）。

### 2.1 LlmService/Generate

```proto
message LlmRequest  { string method = 1; string text = 2; string session_id = 3; }
message LlmResponse { string text = 1; }
```

| method | 本仓库用途 |
|---|---|
| `answer` | 语音闭环的回复生成（唯一使用；`internal/feino.Client.Answer`） |

约定：返回文本已剥离 `<think>` 块可直接送 TTS；`session_id` 稳定则自动累积上下文 + RAG。

### 2.2 BusinessService/Control

```proto
message ControlRequest  { string cmd = 1; string session_id = 2; }
message ControlResponse { string ack = 1; }
```

| cmd | 用途 |
|---|---|
| `start_session` | 进入闭环前清空上下文 |
| `end_session` | 退出时销毁会话（defer，5s 超时） |
| JSON 透传 `{"type":"config_update","body":{"llm_config":{"system_messages":[..]}}}` | 注入会议人设（`SetSystemMessages`，覆盖 feino 默认情感陪伴人设） |

`interrupt` 在客户端注释中预留，当前未调用。

## 3. vit/asr（gRPC，`127.0.0.1:50051`，package `asr.v1`）

proto 副本：`proto/asr.proto`；Go 桩已提交在 `gen/asrv1`。

### 3.1 RecognizeOnce（本仓库唯一使用，unary）

```proto
message AudioChunk    { bytes audio = 1; }              // int16 LE mono PCM
message AudioRequest  { oneof payload { SessionMeta meta=1; AudioChunk audio=2; } }
message RecognitionResult {
  string session_id = 1; bool is_final = 2; bool success = 3; string error = 4;
  repeated Sentence sentences = 5; string full_text = 6; string speaker_id = 7;
  float speaker_score = 8;
}
```

调用：`RecognizeOnce(AudioRequest{Payload: &AudioRequest_Audio{Audio: &AudioChunk{Audio: pcm}}})`
→ 取 `full_text`；`success=false` 按空文本处理（不视为错误），客户端侧 60s 超时。

约束：音频 ≥1s（编排器按 PCM ≥ 32000 字节预过滤）、16kHz、单声道、s16le 裸 PCM（无 WAV 头）；
鉴权 metadata `authorization`（ASR_TOKEN 空则免，start-all.sh 传 `--token ""`）。

## 4. vit/tts（gRPC，`127.0.0.1:50061`，package `tts`）

proto 副本：`proto/tts.proto`；Go 桩已提交在 `gen/ttsv1`。

### 4.1 SynthesizeStream（server streaming，本仓库唯一使用）

```proto
message SynthesizeRequest {
  string text = 1; Model model = 2; VoiceSetting voice = 3; AudioSetting audio = 4;
  PronunciationDict pronunciation = 5; repeated TimbreWeight timbre_weights = 6;
  LanguageBoost language_boost = 7; VoiceModify voice_modify = 8; Backend backend = 9;
}
message AudioSetting { int32 sample_rate = 1; int32 bitrate = 2; AudioFormat format = 3; int32 channel = 4; }
message SynthesizeResponse {
  bytes audio = 1; AudioMeta meta = 2; bool is_final = 3; int64 cumulative_bytes = 4;
  int32 status_code = 5; string status_msg = 6; string trace_id = 7;
}
```

本仓库请求（`internal/tts.Client.Synthesize`，120s 超时）：

```go
&SynthesizeRequest{
  Text:    reply,
  Backend: Backend_BACKEND_LOCAL,
  Audio:   &AudioSetting{SampleRate: 16000, Format: AudioFormat_PCM, Channel: 1},
}
```

读取循环：`stream.Recv()` 累积 `resp.Audio` 直到 `is_final == true`（或 EOF）。
输出 16kHz mono s16le 裸 PCM，送页面前补 44 字节 WAV 头（`internal/audio.PCMDataURL`）。

## 5. 视觉 LLM（HTTP，OpenAI 兼容）

```
POST {VISION_BASE_URL}/chat/completions
Authorization: Bearer {VISION_API_KEY}
{
  "model": "{VISION_MODEL}",
  "temperature": 0,
  "max_tokens": 2048,
  "messages": [
    {"role":"system","content":"<VisionSystemPrompt>"},
    {"role":"user","content":[
       {"type":"text","text":"<第 N 次观察 + 最近 5 轮动作历史>"},
       {"type":"image_url","image_url":{"url":"data:image/png;base64,<png>"}}
    ]}
  ]
}
```

- 默认 `VISION_BASE_URL=https://api.minimaxi.com/v1`、`VISION_MODEL=MiniMax-M3`；
- 实现用 feino 同款 `eino-ext/components/model/openai`（`internal/browser/vision.go`）；
- `max_tokens=2048`：evaluate 动作内嵌 JS 较长，512 会被截断；
- 输出解析：先剥 `<think>…</think>`（未闭合则从 `<think>` 起全弃），再按引号感知的
  大括号配对提取第一个完整 JSON；动作集 `click/type/tap/evaluate/wait/done`
  （schema 见 `docs/architecture.md` §5）。

## 6. 编排器 HTTP 控制接口（本仓库自研，默认 `:8080`）

`--url` CLI 模式下不起 HTTP；无 `--url` 时启动。控制网页在 `GET /`
（内嵌 `control.html`，无鉴权，仅本机使用，2s 轮询状态）。

| 方法 | 路径 | Body | 说明 |
|---|---|---|---|
| GET | `/` | — | 控制网页（输入网址、开始/停止、事件日志） |
| GET | `/api/status` | — | `{url, phase, running, since, error?, events[]}`（events 取最近 50 条） |
| POST | `/api/meeting` | `{"url":"..."}` | 设置会议网址；**空串=自动生成测试会议页**（合成模拟参会人语音并上传） |
| POST | `/api/meeting/start` | — | 后台开始会议（立即返回 `{"status":"started"}`）；已在运行返回 409 |
| POST | `/api/meeting/stop` | — | 取消运行（语音闭环优雅退出）→ `{"status":"stopping"}` |

`phase` 取值：`idle / preparing / joining / in_meeting / stopped / error`。

```bash
# 完整调用序列
curl -X POST -H "Content-Type: application/json" -d '{"url":"http://127.0.0.1:18000/"}' http://127.0.0.1:8080/api/meeting
curl -X POST http://127.0.0.1:8080/api/meeting/start
curl -s http://127.0.0.1:8080/api/status
curl -X POST http://127.0.0.1:8080/api/meeting/stop
```

## 7. 上行语音旁路协议（TightScreen WebSocket）

串流页场景下，编排器在入会后向页面注入旁路脚本（`agent.go uplinkBypassJS`），
自建 WebSocket（`location.origin` 推导 ws 地址）直连手机，按 App 协议发二进制帧。
协议属外部项目 TightScreen App（`D:\ai-app\screen-app`），此处只记本仓库用到的部分：

- 所有消息为**二进制帧，首字节是类型**：

| 首字节 | 含义 |
|---|---|
| `0x00` | 上行 mic PCM：**48kHz s16le mono**，1920 采样/帧（40ms），旁路脚本持续发送（含静音帧） |
| `0x01` | cmd / 下行音频（旁路直接丢弃下行，避免背压） |
| `0x07` | 解码器配置 |
| `0x09` | 手机分辨率 |
| `[1, 8]` | 关键帧请求 |
| `[1, 255]` | 心跳 |

- App 端收到 `0x00` 帧 → `AudioTrack(USAGE_MEDIA, 48000Hz)` 直接播放，**不重采样**——
  所以旁路在页面内把采集重采样到 48kHz 再发（16k 数据会被 3 倍速快放）；
- 页面内验证计数器：`window.__upSent`（每发一帧 +1），`window.__upCap` 为采集句柄；
  编排器安装后读两次（间隔 1200ms）确认递增，最多 3 次重试；
- 手工诊断：`python3 scripts/uplink-own.py probe|start|stat|stop`
  （独立 WS + 同款采集脚本，不经过编排器）；`python3 scripts/diag-uplink.py hook|read`
  hook 页面 `Worker.postMessage` 验证自带采集链路 0 帧。

## 8. 编排器配置（config.env）

以 `internal/config/config.go` 为准（环境变量优先，空值用默认）：

```bash
# --- 依赖服务 ---
BROWSER_MCP_URL=http://127.0.0.1:8765
BROWSER_MCP_TOKEN_FILE=/mnt/d/agent/meeting/token.txt   # 或 BROWSER_MCP_TOKEN 直接给值
ASR_ADDR=127.0.0.1:50051
TTS_ADDR=127.0.0.1:50061
FEINO_ADDR=127.0.0.1:50052

# --- 视觉模型 ---
VISION_BASE_URL=https://api.minimaxi.com/v1
VISION_API_KEY=sk-...
VISION_MODEL=MiniMax-M3          # 不支持图片时换视觉模型，接口不变
VISION_MAX_STEPS=12
VISION_MIN_INTERVAL_MS=3000      # 视觉循环每轮最小间隔（截图频率=LLM 调用频率，调大省 LLM）

# --- 会话 ---
SESSION_ID=meeting:test1

# --- 语音闭环 ---
RECORD_SECONDS=4.0
IDLE_RECORD_GAP_MS=800
MIN_SPEAK_INTERVAL_S=6.0

# --- 模拟参会人 ---
SPEAKER_SCRIPT=scripts/speaker.json
```

## 9. 冒烟命令（联调快速自检）

```bash
# MCP 健康
curl -s -H "Authorization: Bearer $(cat token.txt)" http://127.0.0.1:8765/api/status

# ASR 冒烟（WSL 内，vit/asr 自带样例）
cd /mnt/d/vit/asr && ./build/tests/test_once tests/samples/2-zh-en.wav

# TTS 冒烟
cd /mnt/d/vit/tts && ./build/tests/grpc_smoke_test localhost:50061 keys/jwt_private.pem "你好世界" /tmp/o.wav

# feino 冒烟
grpcurl -plaintext -d '{"method":"answer","text":"你好","session_id":"smoke"}' \
  127.0.0.1:50052 mediator.LlmService/Generate

# 编排器链路：TTS→注入 / echo 全链路 / 串流页视觉入会
./bin/orchestrator --speak-only "链路自检"
./bin/echo-minutes -d 1
bash scripts/test-tightscreen.sh
```
