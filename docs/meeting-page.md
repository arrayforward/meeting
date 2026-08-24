# 自定义测试会议页（web/meeting.html）规格

## 1. 目的

提供一个**完全可控、无需登录、无外部依赖**的在线会议测试页面，用于端到端验证：

- 视觉操作代理能通过截图识别页面并点击「加入会议」；
- 语音闭环能捕获浏览器扬声器输出（模拟参会人语音）；
- 注入的麦克风音频能被页面感知（电平 + 日志）。

## 2. 托管方式

- 页面为**单文件静态 HTML**（内联 CSS/JS，无外部资源），模板中预留语音 URL 占位；
- 运行时由 `cmd/gen-speaker`（或 orchestrator）将占位符替换为真实语音 URL，
  再 `POST /api/media/upload?name=meeting.html` 上传；
- 浏览器通过 `navigate` 访问 `http://127.0.0.1:8765/media/<media_id>`（browser-mcp 对 `.html` 以 `text/html` 返回，无需鉴权）；
- 模拟参会人语音同样 `media_upload` 得到 `/media/<id>.wav`，与页面同源，可直接 `<audio>` 播放。

## 3. 页面元素（DOM 约定，视觉代理依赖）

| 选择器 | 类型 | 说明 |
|---|---|---|
| `#room-title` | h1 | 会议名（如「AI 参会测试会议」） |
| `#status` | span | 状态：`未加入` → `已加入`（视觉代理判定完成的标准） |
| `#join-btn` | button | 「加入会议」按钮，点击后进入已加入状态 |
| `#mic-status` | span | 麦克风状态：`未授权` / `已授权` |
| `#mic-level` | div | 麦克风电平条（实时 dB，视觉代理可见的「正在发言」证据） |
| `#speaker-box` | div | 「其他参会人」区域：当前播放说话人姓名 + 累计播放次数 |
| `#log` | pre | 事件日志（滚动），每行 `[HH:MM:SS.mmm] 事件 | 详情` |
| `#speakers` | select | （可选）手动切换当前模拟说话人 |

### 日志事件（写入 #log）

| 事件 | 详情 |
|---|---|
| `join_clicked` | 用户/代理点击加入按钮 |
| `mic_granted` | getUserMedia 授权成功，track 状态 active |
| `joined` | 状态切换为已加入，开始播放模拟语音 |
| `speaker_play` | 开始播放某段模拟语音 `{index}|{url}|{duration_ms}` |
| `speaker_end` | 一段播放结束 |
| `mic_input` | 检测到麦克风音频（RMS 超阈值），记录 `rms` |
| `mic_input_end` | 麦克风音频回落（静音） |

## 4. 行为状态机

```
           ┌──────────────────────────┐
           │  idle（未加入, 未授权）    │
           │  status=未加入            │
           └─────────────┬────────────┘
                         │ 点击 #join-btn
                         ▼
        ┌───────────────────────────────┐
        │  joining（申请麦克风授权）      │
        │  getUserMedia({audio:true})   │
        └─────────────┬─────────────────┘
                      │ 授权成功  /  失败
              ┌───────┴────────┐
              ▼                ▼
   ┌──────────────────┐  ┌────────────────────┐
   │ joined（已加入）   │  │ error（未授权）      │
   │ status=已加入      │  │ status=授权失败      │
   │ 播放模拟语音队列    │  │ #join-btn 恢复可用   │
   │ 监听麦克风电平     │  └────────────────────┘
   └──────────────────┘
```

**关键规则**：
1. 点击加入前页面**不播放任何音频**（保证视觉代理初始截图是安静状态）；
2. 已加入后自动顺序播放模拟语音队列（循环播放，间隔 800ms）；
3. **麦克风音频永不回放给扬声器**（防自听回声，见 architecture.md 4.3）；
4. 麦克风分析：ScriptProcessor/Analyser 每 100ms 采样 RMS，>阈值（默认 0.02）记 `mic_input`，
   连续 1s 低于阈值记 `mic_input_end`；电平条按 `min(1, rms*8)` 填充；
5. 页面禁用浏览器自动滚动日志以外的默认行为，保证截图稳定。

## 5. 模拟参会人（speaker script）

- 台词由 `scripts/speaker.json` 定义（见下），由 `cmd/gen-speaker` 逐段调用 vit/tts 合成：

```json
{
  "room_title": "AI 参会测试会议",
  "speakers": [
    { "name": "张三", "text": "大家好，我们开始今天的会议吧，先对齐一下上周的进展。" },
    { "name": "李四", "text": "上周的客户端联调基本完成了，今天可以进入测试阶段。" },
    { "name": "张三", "text": "好的，那今天主要讨论测试计划，大家有什么建议吗？" }
  ]
}
```

- `gen-speaker` 输出：每段一个 WAV（16kHz mono，经 media_upload 上传），
  并生成含真实 URL 的 **最终 meeting.html**（替换占位符）与 `speakers.manifest.json`；
- 页面播放时在 `#speaker-box` 显示当前说话人名（`#speakers` 列表同步高亮），
  以此模拟「多人轮流发言」，让 ASR 识别的文本与说话人对应。

## 6. 与视觉代理的接口约定

- 视觉代理通过截图识别以下可见状态：
  - `#status` 文案：`未加入` / `已加入` / `授权失败`；
  - `#mic-level` 条填充比例（判断我们是否正在「发言」）；
  - `#log` 中最近的 `mic_input` / `speaker_play` 记录（判断他人是否在说话）；
- 视觉代理判定「入会成功」的唯一标准：`#status` 为 `已加入`；
- orchestrator 最后用 `evaluate` 做机器校验（不依赖 LLM 判断）。

## 7. 与语音闭环的接口约定

- **听**：模拟参会人语音经浏览器播放 → 虚拟扬声器 `vadk_spk_*.monitor` →
  `record_browser_audio` 捕获 → ASR；
- **说**：`inject_audio` 注入虚拟麦克风 `vadk_mic_src_*` → 页面 `getUserMedia` 收到 →
  `#mic-level` 跳动 + `#log` 记 `mic_input`；
- **音频图保活（关键）**：页面 join 后必须让 WebAudio 图真正连到 `destination` 才会被渲染，
  否则 Chrome 停止拉取虚拟麦克风、注入音频会被 PulseAudio 丢弃。
  实现：`src → analyser → ScriptProcessor → 静音 GainNode(0) → destination`，
  经 0 增益节点保持图活跃且可闻输出为零（不回放麦克风到扬声器，防自听）。
  所有节点须为全局变量，防止被 GC 后静默停摆（参考 browser-mcp echo.html 的 keeper 机制）。
