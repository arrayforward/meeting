# 会议语音 Agent —— 架构设计

> 日期：2026-08-24 · 对应代码版本：`695d647`（HEAD，工作树干净）
> 本文以代码为准；与 `vision-agent.md` / `voice-loop.md` 等旧文档冲突时以本文与代码为准。

## 1. 目标

在 WSL2 Ubuntu 22.04 内搭建一套完整的「自动参会」语音智能体：

1. 通过 **browser-mcp** 的 MCP 接口操作浏览器中的会议页面
   （自定义测试会议页，或手机串流页 TightScreen 上的真实会议 App）；
2. 将页面**截图**交给**视觉大模型**（OpenAI 兼容端点，默认 MiniMax-M3），
   由模型输出 JSON 动作驱动浏览器完成「入会 + 解除静音」；
3. 入会后**听取**会议语音（`record_browser_audio` 捕获浏览器扬声器输出）；
4. 捕获的语音交给 **vit/asr**（Paraformer 中文）识别成文本；
5. 文本交给 **feino**（LLM 生成 + 会话控制）生成回复；
6. 回复文本交给 **vit/tts**（vits-piper 中文）合成语音；
7. 合成语音经 **browser-mcp** `inject_audio` 注入浏览器虚拟麦克风「说」给会议页；
   手机串流场景再经**上行语音旁路**（页面内采集 + 独立 WebSocket）送达手机扬声器，
   通过声学耦合进入手机物理麦克风，最终进入腾讯会议。

## 2. 系统上下文

```mermaid
graph TB
    subgraph WSL["WSL2 Ubuntu 22.04"]
        ORCH["meeting-orchestrator<br/>(Go, 本仓库)<br/>CLI / HTTP :8080"]
        BMCP["browser-mcp (C++)<br/>127.0.0.1:8765<br/>Chrome headless=new<br/>虚拟扬声器 / 虚拟麦克风"]
        ASR["vit/asr (C++)<br/>gRPC 0.0.0.0:50051<br/>Paraformer 中文识别"]
        FEINO["feino (Go)<br/>gRPC :50052<br/>LLM 生成 + 会话控制"]
        TTS["vit/tts (C++)<br/>gRPC 0.0.0.0:50061<br/>vits-piper 中文合成"]
    end

    VISION["视觉 LLM<br/>OpenAI 兼容端点<br/>默认 MiniMax-M3<br/>(api.minimaxi.com/v1)"]

    subgraph EXT["WSL 之外"]
        TUN["双层 python 隧道<br/>scripts/start-tunnel.sh"]
        PHONE["Android 手机<br/>TightScreen App<br/>(串流 + 音频注入)"]
        MEET["腾讯会议"]
    end

    ORCH -- "MCP streamable HTTP<br/>JSON-RPC, JWT HS256" --> BMCP
    ORCH -- "gRPC RecognizeOnce" --> ASR
    ORCH -- "gRPC Generate / Control" --> FEINO
    ORCH -- "gRPC SynthesizeStream" --> TTS
    ORCH -- "HTTPS chat/completions<br/>截图 + 提示词" --> VISION
    BMCP -- "HTTP/WS<br/>127.0.0.1:18000" --> TUN
    TUN -- "adb forward<br/>tcp:8000" --> PHONE
    PHONE -- "声学耦合<br/>扬声器→物理麦克风" --> MEET
```

端口决策：feino 默认 `GRPC_ADDR=:50051` 与 vit/asr 冲突，启动时覆盖为 `:50052`；
其余端口均用各自默认值。

## 3. 组件边界与职责

| 组件 | 语言 | 地址 | 职责 | 启动方式 |
|---|---|---|---|---|
| `meeting-orchestrator` | Go（本仓库） | CLI / HTTP `:8080` | 总调度：视觉入会 + 语音闭环 + 上行旁路安装；HTTP 控制台 | `scripts/run-orchestrator.sh` |
| `browser-mcp` | C++ | `127.0.0.1:8765` | Chrome 控制、截图、虚拟音频捕获/注入、静态媒体服务（`/media/<id>` 免鉴权） | `scripts/start-all.sh` |
| `vit/asr` | C++ | `0.0.0.0:50051` | 16kHz 中文语音识别（Paraformer-zh + silero VAD） | `scripts/start-all.sh` |
| `feino` | Go | `:50052` | LLM 文本生成（`answer`）+ 会话控制（start/end/config_update） | `scripts/start-all.sh` |
| `vit/tts` | C++ | `0.0.0.0:50061` | 中文 TTS（vits-piper 本地）→ 16kHz 裸 PCM | `scripts/start-all.sh` |
| 视觉 LLM | 云服务 | `https://api.minimaxi.com/v1` | 看截图输出 JSON 动作（默认 `MiniMax-M3`，可配置切换） | — |
| TightScreen App | Android（外部项目） | 手机 `tcp:8000` | 屏幕串流 + 接收上行音频帧 → AudioTrack 外放 | adb + 隧道 |

> TightScreen App 属外部项目（`D:\ai-app\screen-app`），本仓库只消费其串流协议，
> 不构成构建/运行依赖。

本仓库内部模块（`internal/`）：

| 模块 | 职责 |
|---|---|
| `config` | env 加载（config.env） |
| `mcp` | browser-mcp streamable HTTP JSON-RPC 客户端 |
| `browser` | 视觉操作代理（Agent / VisionClient / 上行旁路注入） |
| `voice` | 语音闭环「听→识别→想→合成→说」 |
| `meeting` | Runner：后台执行全流程，管理 phase/事件/停止 |
| `httpapi` | REST API + 人工控制台网页（control.html） |
| `asr` / `tts` / `feino` | 三个 gRPC 客户端封装 |
| `audio` | PCM↔WAV（44 字节 RIFF 头）、base64、data URL |
| `speaker` | 模拟参会人语音合成与会议页渲染上传 |

## 4. 两条核心流程

### 4.1 视觉入会流程

`browser.Agent.JoinMeeting`（`internal/browser/agent.go`）：

```mermaid
sequenceDiagram
    participant O as orchestrator
    participant M as browser-mcp (Chrome)
    participant V as 视觉 LLM

    O->>M: navigate(url), wait 1500ms
    loop 最多 VISION_MAX_STEPS=12 步
        O->>M: evaluate 读 #status（零成本机器校验）
        alt 自定义页已「已加入」
            O-->>O: 提前退出循环
        end
        O->>M: screenshot → base64 PNG（失败重试 3 次，仍失败 reload 页面）
        O->>V: 截图 + 系统提示 + 最近 5 轮动作历史
        V-->>O: JSON 动作（click/type/tap/evaluate/wait/done）
        Note over O,V: 调用失败重试 1 次；仍失败降级为 wait(2000)
        O->>M: 执行动作（click/type_text/evaluate/tap/wait_ms）
        alt action == done 且是串流页
            O->>M: evaluate 读 #status
            Note over O: 不含「已连接」→ 否决 done，继续循环<br/>（防止模型反复点 #connectBtn 把连接来回切换）
        end
        Note over O: 每轮不足 VISION_MIN_INTERVAL_MS=3000ms 补齐等待<br/>（控制截图频率 = LLM 调用频率）
    end
    O->>M: 断线判定：串流页容忍 8s 自动重连（页面 1s 重连一次）
    O->>M: ensureMicUplink：串流页注入上行旁路并验证帧流出（见 §6）
    O->>M: 最终机器校验：有 #join-btn 的页面要求 #status == 已加入
```

要点：

- **tap 动作**：x/y 为串流画布（`canvas#screen`）内 0~1 相对坐标，由 Go 侧生成 JS
  在画布上合成 `pointerdown/pointerup`（`PointerEvent`）。画布的 pointerdown 监听会调
  `setPointerCapture`，而合成事件的 pointerId 不是活动指针会抛 `NotFoundError`
  吞掉点按，因此 tap 脚本先打桩 `setPointerCapture/releasePointerCapture` 为空函数。
- **串流页特判**：视觉 `done` 遇到 `#status` 不含「已连接」时被机器否决（`tightScreenStatus`），
  防止模型把「连接手机」按钮当开关反复点击。
- **降级策略**：视觉 API 持续失败不中断入会，退化为 `wait` 后重试。

### 4.2 语音闭环流程

`voice.Loop.Run / oneTurn`（`internal/voice/loop.go`），串行单循环，天然避免自我回声：

```mermaid
flowchart TD
    A["record_browser_audio(RECORD_SECONDS=4s)<br/>→ base64 WAV 16kHz mono"] --> B["去 44 字节 WAV 头<br/>→ 裸 PCM s16le"]
    B --> C{"PCM ≥ 32000 字节?<br/>（≈1s 有效语音）"}
    C -- 否 --> Z["静默跳过，sleep IDLE_RECORD_GAP_MS=800ms"]
    C -- 是 --> D["asr.RecognizeOnce(裸 PCM)<br/>→ full_text"]
    D --> E{"文本非空?"}
    E -- 否 --> Z
    E -- 是 --> F{"距上次发言<br/>< MIN_SPEAK_INTERVAL_S=6s?"}
    F -- "是，防抢话" --> Z2["只记录，不回复"]
    F -- 否 --> G["feino.Generate(method=answer,<br/>session_id) → 回复文本"]
    G --> H{"dry-run?"}
    H -- 是 --> H1["只打印回复"]
    H -- 否 --> I["tts.SynthesizeStream<br/>→ 16kHz 裸 PCM"]
    I --> J["长回复按句读标点切分<br/>按 rune 比例切 PCM，逐段注入，段间 300ms"]
    J --> K["补 WAV 头 → data:audio/wav;base64<br/>inject_audio(wait=true)"]
    K --> Z
```

- `inject_audio wait=true` 阻塞到播完，保证自己说完再开始下一轮监听；
- 静音轮不触发 LLM/TTS，零成本轮询；
- 单轮出错（录音/ASR/feino/TTS 任一失败）记录日志后继续下一轮，不退出闭环。

### 4.3 防自听设计

- 自定义会议页 `web/meeting.html` **不把麦克风音频回放给扬声器**
  （WebAudio 图经 0 增益静音节点连 `destination` 保活，可闻输出为零），
  因此 `record_browser_audio` 只捕获到模拟参会人播放的语音；
- 手机串流场景不存在浏览器内回环：上行靠 App 扬声器外放的声学路径，
  下行录音捕获的是浏览器侧页面声音，两条链路界限分明；
- 语音闭环串行执行 + `MIN_SPEAK_INTERVAL_S` 节流，进一步防止「自己回自己」。

## 5. 视觉 Agent 设计

### 5.1 动作集

视觉模型每轮只输出一个 JSON 动作（`browser.Action`）：

| action | 字段 | 执行方式 |
|---|---|---|
| `click` | `selector` | MCP `click`（DOM 元素） |
| `type` | `selector`, `text` | MCP `type_text`（clear=true） |
| `tap` | `x`, `y`（0~1 相对坐标） | Go 生成 JS 在 `canvas#screen` 合成 PointerEvent（手机屏幕内容，不在 DOM 中） |
| `evaluate` | `script` | MCP `evaluate`（按文本查找元素等兜底操作） |
| `wait` | `ms`（默认 1000） | MCP `wait_ms` |
| `done` | — | 结束循环（串流页须经机器否决检查） |

未知 action 记录告警并忽略，循环继续。

### 5.2 提示词要点（VisionSystemPrompt）

`internal/browser/vision.go` 的系统提示区分三类页面：

- **A. 通用会议网页**：有「加入会议」「输入会议号」等元素，用选择器操作；
- **B. 手机串流页（TightScreen）**：先填 `#wsUrl` → 点 `#connectBtn`（显示「已连接」后
  **绝不能再点**，再点会断开）→ 等手机画面出现在画布 → 用 `tap` 操作手机上的会议 App；
- **C. 自定义测试会议页**：`#status`（未加入/已加入）、`#join-btn`。

关键规则：每次只输出一个 JSON、禁止多余文本；手机屏幕内容必须用 tap 相对坐标；
腾讯会议解除静音点**左下角麦克风图标**、连按两下（第一下唤起面板，第二下才真正解除）；
当且仅当确认已入会（且串流场景已解除静音）才输出 `done`。

### 5.3 输出解析与机器校验

- 解析前剥离 M3 的 `<think>…</think>` 思考块（未闭合则从 `<think>` 起全弃），
  再用引号感知的大括号配对提取第一个完整 JSON 对象（兼容内嵌 JS 的长 script 字段）；
- 模型参数：`temperature=0`、`max_tokens=2048`（evaluate 动作内嵌 JS 较长，512 会被截断）；
- **机器校验与否决**（不信任模型的 done）：
  - 每轮开头 `evaluate` 读 `#status`，已「已加入」则零成本提前结束；
  - 串流页 `done` 时 `#status` 不含「已连接」→ 否决，记入历史继续循环；
  - 循环结束后串流页断线容忍 8s 自动重连，未恢复则入会失败；
  - 最终校验：含 `#join-btn` 的自定义页必须 `#status == 已加入`，否则整体失败；
    通用页面无机器校验点，以视觉 done 为准。

## 6. 上行语音链路（TightScreen 串流场景）

### 6.1 为什么需要旁路

实测两个硬约束（外部项目 `screen-app` 的行为，本仓库只适配不依赖）：

1. **页面自带采集失效**：TightScreen H5 的 `#btnMic` 启动的 AudioWorklet 采集链路
   实测 0 帧产出（`scripts/diag-uplink.py` hook `Worker.postMessage` 验证 `mic=0`）；
2. **App 采样率错配**：App 端 `AudioTrack` 固定 48000Hz 且**不重采样**
   （`CaptureService.java:637/647`），直接发 16kHz 数据会 3 倍速快放。

因此入会结束后 `ensureMicUplink` 向页面注入旁路脚本（`uplinkBypassJS`，幂等）：
页面内自建 `getUserMedia` 采集 + 独立 WebSocket，按 App 协议直接向手机发 mic 帧。
MCP→Chrome 注入电平实测 RMS≈0.18~0.20，AGC 开关无显著影响
（旁路仍将 AGC/降噪/回声消除全关，避免 Chrome 自动增益把持续较响的输入越压越小）。

### 6.2 全链路

```mermaid
flowchart LR
    subgraph WSL["WSL2"]
        TTS["vit/tts<br/>16kHz PCM"]
        ORCH["orchestrator<br/>补 WAV 头 → data URL"]
        subgraph CHROME["Chrome (browser-mcp)"]
            VIRTUAL_MIC["虚拟麦克风<br/>inject_audio"]
            BYPASS["旁路脚本 uplinkBypassJS<br/>getUserMedia 采集（AGC/降噪/回声消除全关）<br/>ScriptProcessor 重采样 → 48kHz s16le mono<br/>40ms=1920 采样/帧，帧头 0x00"]
        end
    end
    WS["独立 WebSocket<br/>location.origin 推导 ws 地址"]
    subgraph PHONE["Android 手机 (TightScreen App)"]
        AT["AudioTrack<br/>USAGE_MEDIA, 48kHz"]
        SPK["扬声器外放"]
        MIC["物理麦克风"]
    end
    TXM["腾讯会议"]

    TTS --> ORCH --> VIRTUAL_MIC --> BYPASS --> WS
    WS -- "二进制帧 [0x00, ...48k PCM]" --> AT --> SPK
    SPK -- "空气耦合" --> MIC --> TXM
```

### 6.3 旁路脚本行为（agent.go ensureMicUplink / uplinkBypassJS）

1. 仅当页面含 `#btnMic`（TightScreen 特征）时安装，其他页面直接跳过；
2. 幂等：`window.__upCap` 已存在返回 `already-running`；
3. 自建 `WebSocket(location.origin.replace(/^http/,'ws') + '/')`，与主串流连接独立，
   下行消息直接丢弃避免背压；
4. `getUserMedia({audio:{channelCount:1, echoCancellation:false, noiseSuppression:false, autoGainControl:false}})`；
5. `ScriptProcessor(2048,1,1)` 按 `ctx.sampleRate/48000` 步进抽取重采样，
   攒满 1920 采样（40ms@48k）拼一帧 `[0x00, ...s16le]` 发送，`window.__upSent` 计数；
6. 经 0 增益 GainNode 连 `destination` 保活音频图；
7. **验证**：显式 `AudioContext.resume()`（新页面无真实手势时可能 suspended），
   Go 侧读 `window.__upSent` 两次（间隔 1200ms）确认递增，最多 3 次重试，
   不增长则入会失败（「上行旁路无音频帧发出」）。

旁路协议帧格式详见 `docs/api.md` §7。`scripts/uplink-own.py`（probe/start/stat/stop）
是同思路的独立诊断工具，可不经过编排器手工安装/观测旁路。

## 7. 会话与配置

- **feino 会话**：`SESSION_ID`（默认 `meeting:test1`）贯穿整个语音闭环；
  进入闭环前 `start_session` 清空残留上下文，再用 `config_update` JSON 透传注入
  会议人设（`voice.MeetingPersona`，覆盖 feino 默认情感陪伴人设）；
  退出时 `end_session`。`session_id` 稳定则 feino 自动累积上下文 + RAG；
- **echo-minutes** 使用独立会话 `SESSION_ID + ":echo"`；
- **会议阶段（phase）**：`idle / preparing / joining / in_meeting / stopped / error`，
  由 `meeting.Runner` 维护，HTTP 控制台轮询展示（事件保留最近 200 条，状态接口返回最近 50 条）；
- 配置项全表见 `docs/api.md` §8 与 `docs/usage.md` §3。

## 8. 数据格式约定

| 数据 | 格式 |
|---|---|
| 音频交换（编排器内部） | 16kHz、单声道、s16le PCM（int16 小端） |
| ASR 输入 | 裸 PCM（**无 WAV 头**，≥1s 有效语音，即 ≥32000 字节） |
| TTS 输出 | 裸 PCM（`SynthesizeStream` 分块下发，`is_final` 收尾） |
| 录音返回 | base64 WAV（16kHz mono，44 字节 RIFF 头，需剥离） |
| 注入页面 | WAV（补 44 字节头）→ `data:audio/wav;base64,...` |
| 上行旁路帧 | 二进制 `[0x00, ...48kHz s16le mono PCM]`，1920 采样/帧（40ms） |
| 截图 | PNG base64（MCP `screenshot`） |
| 视觉请求 | OpenAI 兼容 `image_url`（`data:image/png;base64,...`），temperature=0，max_tokens=2048 |

## 9. 目录结构（本仓库）

```
meeting/
├── go.mod / go.sum                  # replace feino => /mnt/d/agent/feino
├── config.env / config.env.example  # 编排器配置（env 风格）
├── token.txt                        # browser-mcp JWT（start-all.sh 签发）
├── docs/                            # 本文档集
├── proto/                           # asr.proto / tts.proto 副本
├── gen/                             # 已提交的 protoc Go 桩（asrv1 / ttsv1）
├── cmd/
│   ├── orchestrator/main.go         # 主程序（CLI / HTTP 双模式）
│   ├── gen-speaker/main.go          # 合成模拟参会人语音并上传会议页
│   └── echo-minutes/main.go         # 端到端测试 + 会议纪要（echo 自循环 / -url 会议）
├── internal/
│   ├── config/  mcp/  audio/        # 配置 / MCP 客户端 / PCM↔WAV
│   ├── asr/  tts/  feino/           # 三个 gRPC 客户端
│   ├── browser/                     # 视觉代理 + tap + 上行旁路
│   ├── voice/                       # 语音闭环
│   ├── speaker/                     # 模拟参会人与会议页渲染上传
│   ├── meeting/                     # Runner（phase/事件/停止）
│   └── httpapi/                     # REST API + control.html 控制台
├── web/meeting.html                 # 自定义测试会议页模板（占位符运行时替换）
├── out/                             # 运行产物（minutes-*.md / joined-*.png / speaker-*.wav）
└── scripts/                         # 构建、启动、隧道、诊断脚本
```

## 10. 风险与对策

| 风险（真实踩过的坑） | 对策 |
|---|---|
| 视觉模型输出不稳定（非法 JSON、空响应、EOF） | 剥离 `<think>` 块 + 引号感知 JSON 提取；每轮最多 1 次重试；持续失败降级 `wait` 不中断；超步数兜底退出 |
| 视觉模型误报 done / 反复点 `#connectBtn` 把串流连接来回切换 | 串流页 done 机器否决（`#status` 不含「已连接」继续循环）；提示词明示「已连接后绝不再点」 |
| TightScreen 页面自带 mic 采集 0 帧产出 | 注入上行旁路（自建 getUserMedia + 独立 WS），并用 `__upSent` 计数机器验证帧流出，3 次重试 |
| App 端 AudioTrack 固定 48kHz 不重采样，16k 数据 3 倍速快放 | 旁路脚本在页面内重采样到 48kHz，1920 采样/帧 |
| 合成 tap 事件被 `setPointerCapture` 抛异常吞掉 | tap 脚本先打桩 `setPointerCapture/releasePointerCapture` 为空函数 |
| Chrome AudioContext suspended（无真实手势）导致旁路不出帧 | 安装后显式 `resume()`，再验 `__upSent` 递增 |
| 串流断连 | 循环结束后容忍 8s 自动重连（页面 1s 重连一次），未恢复则入会失败；隧道由 `start-tunnel.sh` 双层转发 |
| 截图持续失败（渲染进程异常） | 重试 3 次后自动 reload 页面恢复 |
| Chrome 自动增益把注入语音越压越小 | 旁路采集 AGC/降噪/回声消除全关（实测 RMS≈0.18~0.20，AGC 无显著影响，仍关闭求稳） |
| feino 与 ASR 端口冲突（都想要 50051） | feino 启动覆盖 `GRPC_ADDR=:50052`（start-all.sh 内置） |
| 录到静音 / ASR 空文本 | 录音默认 4s、<1s（32000 字节）跳过；空文本零成本轮询不触发 LLM |
| 自己听自己（回声死循环） | 会议页不回放 mic；串行闭环 + `wait=true` 播完再听 + 6s 发言节流 |
