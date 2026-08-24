# 依赖接口速查（docs/api.md）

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

- 响应为 JSON-RPC（可能 SSE 流式），`result.content[].text` 是 JSON 字符串；
- 全部工具鉴权 JWT（HS256），媒体 URL `/media/<id>` 免鉴权（随机 id 即口令）。

### 1.2 本仓库使用的 MCP 工具

| 工具 | arguments | 返回要点 |
|---|---|---|
| `navigate` | `{url, wait_until?, timeout_ms?}` | — |
| `click` | `{selector, timeout_ms?, index?}` | — |
| `type_text` | `{selector, text, clear=true, index?}` | 原生 value setter + input/change 事件 |
| `wait_ms` | `{ms}` | — |
| `evaluate` | `{script, index?}` | JS 返回值（awaitPromise/returnByValue） |
| `screenshot` | `{full_page?, save?, name?, index?}` | `{base64, full_page, mime, saved, url}` |
| `record_browser_audio` | `{duration_s=5}` | `{format:"wav", sample_rate:16000, channels:1, duration_ms, bytes, base64}` |
| `inject_audio` | `{media, wait=true}` | media: http(s) / data URL / raw base64 / 服务端路径 |
| `status` | `{}` | `{devices_ready, browser_running, listening, sample_rate}` |

未使用：`get_url/get_title/back/forward/reload/snapshot/press/select_option/`
`list_pages/new_page/close_page/activate_page/wait_for_selector/get_devices/`
`audio_stream_url/audio_play_url/speak/start_listening/stop_listening/`
`get_transcripts/clear_transcripts/listen_for_response/inject_video/`
`inject_webcam/stop_video/stop_webcam/video_status/media_upload`（gen-speaker 用）。

### 1.3 REST 端点（gen-speaker / 冒烟用）

```
POST /api/media/upload?name=meeting.html     # 上传文件 → {url, media_id}
GET  /media/<id>                              # 免鉴权下载（text/html 由扩展名判定）
GET  /api/browser/screenshot?full_page=1      # 直接拿 PNG 二进制
POST /api/audio/record                        # {"duration_s":3} → 同 record_browser_audio
POST /api/audio/inject                        # {"media":..., "wait":...}
GET  /api/status                              # 健康/就绪
```

### 1.4 JWT

```bash
./build/browser-mcp token issue --subject meeting --expires 365d --out /mnt/d/agent/meeting/token.txt
./build/browser-mcp token verify "$(cat /mnt/d/agent/meeting/token.txt)"
```

## 2. feino（gRPC，`127.0.0.1:50052`，package `mediator`）

proto：`D:\agent\feino\proto\agent.proto`；Go 桩：`feino/gen/agentv1`（经 go.mod replace 复用）。

### 2.1 LlmService/Generate

```proto
message LlmRequest  { string method = 1; string text = 2; string session_id = 3; }
message LlmResponse { string text = 1; }
```

| method | 本仓库用途 |
|---|---|
| `answer` | 语音闭环的回复生成（唯一使用，15s 默认超时，orchestrator 侧设 20s） |

约定：返回文本已剥离 `<think>` 块可直接送 TTS；不返回空文本；`session_id` 稳定则自动累积上下文 + RAG。

### 2.2 BusinessService/Control

```proto
message ControlRequest  { string cmd = 1; string session_id = 2; }
message ControlResponse { string ack = 1; }
```

| cmd | 用途 |
|---|---|
| `start_session` | 进入闭环前清空上下文 |
| `end_session` | 退出时销毁会话 |
| `interrupt` | （预留）抢话打断 |
| JSON 透传 `{"type":"config_update","body":{"llm_config":{"system_messages":[..]}}}` | 注入会议人设 |

## 3. vit/asr（gRPC，`127.0.0.1:50051`，package `asr.v1`）

proto：`D:\vit\asr\proto\asr.proto`；本仓库用 `gen/` 重新生成 Go 桩。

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
→ 取 `full_text`（sentences 逐条文本拼接亦可）。

约束：音频 ≥1s、16kHz、单声道、s16le；鉴权 metadata `authorization`（ASR_TOKEN 空则免）。

## 4. vit/tts（gRPC，`127.0.0.1:50061`，package `tts`）

proto：`D:\vit\tts\proto\tts.proto`；本仓库用 `gen/` 重新生成 Go 桩。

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

本仓库请求：
```go
{SynthesizeRequest{
  Text:    reply,
  Backend: Backend_BACKEND_LOCAL,
  Audio:   &AudioSetting{SampleRate: 16000, Format: AudioFormat_PCM, Channel: 1},
}}
```
读取循环：`stream.Recv()` 累积 `resp.Audio` 直到 `resp.IsFinal == true`。

## 5. 视觉 LLM（HTTP，OpenAI 兼容）

```
POST {VISION_BASE_URL}/chat/completions
Authorization: Bearer {VISION_API_KEY}
{
  "model": "{VISION_MODEL}",
  "temperature": 0,
  "max_tokens": 512,
  "messages": [
    {"role":"system","content":"<VisionSystemPrompt>"},
    {"role":"user","content":[
       {"type":"text","text":"<操作历史>"},
       {"type":"image_url","image_url":{"url":"data:image/png;base64,<png>"}}
    ]}
  ]
}
```

默认 `VISION_BASE_URL/API_KEY/MODEL` 取自 feino 的 `config.env`（`MINIMAX_BASE_URL`/`MINIMAX_API_KEY`/`MINIMAX_MODEL`）。

## 6. 编排器 HTTP 控制接口（本仓库自研）

默认 `--http :8080`（可用 `--http ""` 关闭）。控制网页在 `GET /`（人工输入会议网址 → 点击开始）。

| 方法 | 路径 | Body | 说明 |
|---|---|---|---|
| GET | `/` | — | 控制网页（内嵌，无鉴权，仅本机使用） |
| GET | `/api/status` | — | `{url, phase, running, since, error, events[]}` |
| POST | `/api/meeting` | `{"url":"https://..."}` | 设置会议网址；**空串=自动生成测试会议页** |
| POST | `/api/meeting/start` | — | 后台开始会议（立即返回 `started`）；已在运行返回 409 |
| POST | `/api/meeting/stop` | — | 取消运行（语音闭环优雅退出） |

`phase` 取值：`idle / preparing / joining / in_meeting / stopped / error`。

```bash
# 完整调用序列
curl -X POST -H "Content-Type: application/json" -d '{"url":"https://meet.example.com/room"}' http://127.0.0.1:8080/api/meeting
curl -X POST http://127.0.0.1:8080/api/meeting/start
curl -s http://127.0.0.1:8080/api/status
curl -X POST http://127.0.0.1:8080/api/meeting/stop
```

CLI 模式：`./bin/orchestrator --url <网址>` 前台运行一次；不带 `--url` 则进入 HTTP 模式。

## 7. 编排器配置（config.env）

```bash
# --- 依赖服务 ---
BROWSER_MCP_URL=http://127.0.0.1:8765
BROWSER_MCP_TOKEN_FILE=/mnt/d/agent/meeting/token.txt   # 或 BROWSER_MCP_TOKEN 直接给值
ASR_ADDR=127.0.0.1:50051
TTS_ADDR=127.0.0.1:50061
FEINO_ADDR=127.0.0.1:50052

# --- 视觉模型（默认继承 feino 的 MiniMax 配置） ---
VISION_BASE_URL=https://api.minimaxi.com/v1
VISION_API_KEY=sk-...
VISION_MODEL=MiniMax-M3          # 不支持图片时换成视觉模型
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

## 8. 冒烟命令（联调快速自检）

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
```
