# 语音闭环（internal/voice）设计

## 1. 职责

会议中加入后持续执行「听 → 识别 → 想 → 合成 → 说」闭环，让智能体像真人一样参会：
- 捕获浏览器扬声器输出（模拟参会人语音）；
- vit/asr 识别成文本；
- feino 生成回复文本；
- vit/tts 合成语音；
- browser-mcp 注入虚拟麦克风，「说」给会议页听。

## 2. 数据流水线

```
┌──────────┐   base64 WAV    ┌───────────┐  裸 PCM    ┌──────────┐
│ record_  │ ───────────────▶│ 拆分 WAV头 │ ─────────▶│ ASR      │
│ browser_ │  16k/mono       │ (44字节)  │           │ Recognize│
│ audio    │                 └───────────┘           └────┬─────┘
└──────────┘                                            text
                                                        │
┌──────────┐   text        ┌─────────────────────┐       ▼
│ feino    │ ◀──────────── │ 判空/节流/防抖        │   ┌──────────┐
│ Generate │  (answer)     └─────────────────────┘   │ (feino)   │
│  :50052  │ ──────────▶  回复文本                    └─────┬─────┘
└──────────┘                                               │
                                                           ▼
┌──────────┐   PCM 分块     ┌──────────────┐   PCM    ┌──────────┐
│ vit/tts  │ ◀────────────  │ 拼装/补WAV头   │ ◀────── │ 文本      │
│ SynthStream :50061        └──────────────┘          └──────────┘
└─────┬────┘
      │ PCM 16k mono
      ▼
┌──────────┐  data:audio/wav;base64,...
│ MCP      │ ────────────────────────────────▶ 会议页虚拟麦克风
│ inject_  │                                    (#mic-level 跳动 / #log 记 mic_input)
│ audio    │
└──────────┘
```

## 3. 会话管理（feino 侧）

进入闭环前（orchestrator 负责）：

1. `BusinessService/Control`：`cmd="start_session"`, `session_id=SESSION_ID`
2. `BusinessService/Control`：`cmd` 为 JSON 透传，注入会议人设：

```json
{
  "type": "config_update",
  "body": {
    "llm_config": {
      "system_messages": [
        "你在参加一场线上会议（会议名见上下文），你是参会者。",
        "回答要简洁、专业、口语化，一句话 20~40 字为宜，方便语音朗读。",
        "除非对方直接问你，否则不要重复对方的话。"
      ]
    }
  }
}
```

3. 闭环结束后（orchestrator 负责）：`Control(cmd="end_session")`。

> feino `answer` 自带 RAG/记忆与历史，`session_id` 保持稳定即可跨轮累积上下文。

## 4. 听（捕获 + 识别）

```
每轮：
1. 若距上次成功发言 < MIN_SPEAK_INTERVAL(默认 6s)：仍监听但不生成新回复（防抢话）。
2. MCP record_browser_audio(RECORD_SECONDS=4.0)
   → 返回 {format:"wav", sample_rate:16000, channels:1, base64}
3. 解码 WAV：校验 16kHz/mono → 丢弃 44 字节头 → 裸 PCM（int16 LE）
4. ASR RecognizeOnce(AudioRequest{audio: PCM})
   → RecognitionResult{success, full_text, sentences}
5. 判空规则：
   - !success 或 full_text 为空 → 本轮跳过（无回复）；
   - 有效语音时长 < 1s（由 PCM 长度 < 32000 字节 判定）→ 跳过；
   - full_text 与上次回复高度相似（可选，当前页面无回声可省略）→ 跳过。
```

## 5. 想（feino 生成回复）

```go
resp, err := feino.Generate(ctx, &LlmRequest{
    Method:     "answer",
    Text:       transcript,        // ASR 识别的全文
    SessionId:  cfg.SessionID,
})
// resp.Text 即为回复文本（feino 已剥离 <think> 块，可直接送 TTS）
```

- 超时：feino answer 默认 15s 预算，orchestrator 侧设 20s 调用超时；
- 失败（网络/LLM 错误）：本轮放弃，不注入任何内容，下一轮继续监听（**绝不静默**）。

## 6. 合成（vit/tts）

```go
stream, _ := tts.SynthesizeStream(ctx, &SynthesizeRequest{
    Text:    replyText,
    Backend: Backend_BACKEND_LOCAL,
    Audio:   &AudioSetting{SampleRate: 16000, Format: AudioFormat_PCM, Channel: 1},
})
// 循环 Read() 累积 audio bytes，直到 is_final
// 输出：16kHz s16le mono 裸 PCM
```

- 若回复文本过长（> 100 字），切句（`。！？\n`）分段合成，逐段注入，段间 300ms 间隔，
  避免单次注入阻塞过久（`inject_audio wait=true` 会阻塞到播放完）；
- TTS 失败：记录错误，本轮跳过（下轮再试）。

## 7. 说（注入虚拟麦克风）

```
1. 裸 PCM 补 44 字节 WAV 头（RIFF/WAVE fmt/data，16kHz/mono/16bit）
2. dataURL = "data:audio/wav;base64," + base64(wavBytes)
3. MCP inject_audio(media=dataURL, wait=true)
   → 播放期间阻塞；结束后 wait=false 则立即返回
4. （可选校验）evaluate 读 #mic-level 或 #log 最新 mic_input 确认已听到
```

- `wait=true` 保证语音播完才进入下一轮监听，避免自己打断自己；
- 注入的是**浏览器进程的虚拟麦克风**，页面 `getUserMedia` 的 AudioContext 必须保持活跃
  （meeting-page.md §7 已约束页面保持 ScriptProcessor 拉取）。

## 8. 循环控制与节流

| 参数（config.env） | 默认 | 说明 |
|---|---|---|
| `RECORD_SECONDS` | 4.0 | 每轮录音时长 |
| `IDLE_RECORD_GAP_MS` | 800 | 静音轮之间的间隔（无回复时） |
| `MIN_SPEAK_INTERVAL_S` | 6.0 | 两次发言的最小间隔（防抢话） |
| `MAX_CONSECUTIVE_SKIPS` | — | 连续静音轮数仅用于日志/遥测 |
| `LOOP_TIMEOUT_S` | 0（∞） | 整体闭环超时，0=一直跑到 Ctrl-C |

调度策略：
- 串行单循环（听→想→说），无并发，天然避免「自己回自己」；
- 静音轮 sleep `IDLE_RECORD_GAP_MS` 后继续，不触发 LLM（零成本轮询）；
- 收到有效文本但 `MIN_SPEAK_INTERVAL_S` 未到：只记录识别结果（更新上下文展示），不生成回复。

## 9. 实现接口（Go）

```go
package voice

type Loop struct {
    mcp   *mcp.Client
    asr   *asr.Client
    feino *feino.Client
    tts   *tts.Client
    audio *audio.Codec
    cfg   *config.Config
}

// Run 进入语音闭环，直到 ctx 取消或发生致命错误。
func (l *Loop) Run(ctx context.Context) error

// oneTurn 单轮：听→识别→判空→生成→合成→注入。供测试注入 stub。
func (l *Loop) oneTurn(ctx context.Context) error
```

## 10. 验证手段（无页面可视化时）

- 每轮输出结构化日志：`[voice] rec=4.0s pcm=128000B asr="..." feino="..." tts=2.3s inject=ok`；
- 提供 `--dry-run`：识别到文本后**只打印** feino 回复，不合成、不注入（调试 ASR/feino 链路）；
- 提供 `--speak-only "文本"`：只执行合成+注入（调试 TTS/注入链路）。
