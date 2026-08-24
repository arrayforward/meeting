# 会议语音 Agent —— 架构设计

## 1. 目标

在 WSL2 Ubuntu 22.04 内搭建一套完整的「自动参会」语音智能体：

1. 通过 **browser-mcp** 的 MCP 接口操作一个**自定义测试会议网页**；
2. 将网页**截图**交给 **feino 接入的大模型**（MiniMax 兼容端点）识别并操作（点击「加入会议」等）；
3. 进入会议后**听取**模拟参会人的语音（浏览器虚拟扬声器输出）；
4. 捕获的语音交给 **vit/asr** 识别成文本；
5. 文本交给 **feino**（三段式 LLM 服务）生成回复；
6. 回复文本交给 **vit/tts** 合成语音；
7. 合成语音通过 **browser-mcp** 注入浏览器虚拟麦克风，实现「在会议里发言」。

## 2. 系统上下文

```
┌────────────────────────────────────────────────────────────────────┐
│                        WSL2 Ubuntu 22.04                           │
│                                                                    │
│   ┌───────────────────────┐       ┌────────────────────────────┐  │
│   │  meeting-orchestrator │       │        browser-mcp         │  │
│   │  (Go, 本仓库 cmd/)     │  MCP  │  (C++, :8765)              │  │
│   │                       │──────▶│  Chrome (xvfb headed)      │  │
│   │  internal/browser     │ HTTP  │  虚拟扬声器 vadk_spk_*      │  │
│   │  internal/voice       │ JWT   │  虚拟麦克风 vadk_mic_src_*  │  │
│   │  internal/mcp         │       │  自定义会议页 /media/*.html │  │
│   └──┬──────┬──────┬──────┘       └───────────┬────────────────┘  │
│      │      │      │                         │                  │
│      │      │      │  gRPC                    │ 音频捕获/注入      │
│      │      │      ▼                         │ (16kHz s16le mono)│
│      │      │  ┌──────────────┐               │                  │
│      │      │  │   feino      │               │  模拟参会人语音    │
│      │      │  │ (Go, :50052) │               │  (页面播放 WAV)    │
│      │      │  └──────────────┘               │                  │
│      │      │        ▲                        │                  │
│      │      │   gRPC Generate/Control         ▼                  │
│      │      │  ┌──────────────┐        ┌──────────────┐          │
│      │      └─▶│   vit/asr    │        │   vit/tts    │          │
│      │         │ (:50051)     │        │ (:50061)     │          │
│      │         │ Paraformer-zh│        │ vits-piper-zh│          │
│      │         └──────────────┘        └──────────────┘          │
│      └──────────────┬─────────────────────────────┬──────────────┘
│                     │ 视觉调用 (OpenAI 兼容 /v1/chat/completions) │
│                     ▼                             ▼
│            MiniMax (feino 同款 Key/模型)     MiniMax-M3 等视觉模型
└────────────────────────────────────────────────────────────────────┘
```

## 3. 组件边界与职责

| 组件 | 语言 | 地址 | 职责 | 谁启动 |
|---|---|---|---|---|
| `meeting-orchestrator` | Go（本仓库） | CLI | 总调度：入会（视觉循环）+ 会议中（语音闭环） | `scripts/start-all.sh` |
| `browser-mcp` | C++17 | `127.0.0.1:8765` | Chrome 控制、截图、虚拟音频捕获/注入、静态媒体服务 | `scripts/start-all.sh` |
| `vit/asr` | C++17 | `0.0.0.0:50051` | 16kHz 中文语音识别（Paraformer）+ 方言 | 复用 vit/asr 的 run.sh |
| `vit/tts` | C++17 | `0.0.0.0:50061` | 中文 TTS（vits-piper 本地）→ 16kHz PCM | 复用 vit/tts 脚本 |
| `feino` | Go | `:50052` | 三段式 LLM 文本生成 + 会话控制 + 记忆 | 复用 feino 构建产物 |

> **端口决策**：feino 默认 `GRPC_ADDR=:50051` 与 vit/asr 的 `0.0.0.0:50051` 在 WSL 内冲突，
> 因此 feino 启动时用环境变量覆盖为 `GRPC_ADDR=:50052`。其余端口均用各自默认值。

## 4. 两条核心流程

### 4.1 入会流程（视觉操作循环）

```
orchestrator
  │ 1. POST /api/media/upload?name=meeting.html   （上传自定义会议页）
  │ 2. MCP navigate  → http://127.0.0.1:8765/media/<id>
  │ 3. 循环（最多 VISION_MAX_STEPS 次）：
  │      a. MCP screenshot                      → base64 PNG
  │      b. 视觉 LLM（截图 + 系统提示 + 最近动作历史）
  │         → JSON 动作 {"action","selector","text","reason"}
  │      c. 按动作调用 MCP：click / type_text / wait_ms
  │      d. 动作 == done → 判定「已加入会议」，退出循环
  │ 4. 校验：MCP evaluate 读页面 #status === "已加入"，失败则重试一次
```

### 4.2 会议中流程（语音闭环）

```
┌────────────── 循环（每轮独立，串行）──────────────┐
│  1. 听   MCP record_browser_audio(RECORD_SECONDS)  │
│         → base64 WAV (16kHz mono)                  │
│  2. 识别 asr.RecognizeOnce(去 44 字节 WAV 头 PCM)   │
│         → full_text                                │
│  3. 判空 无文本 / 音频过短 → 静默跳过（可节流）       │
│  4. 想   feino.Generate(method=answer, text,        │
│         session_id) → 回复文本                     │
│  5. 合成 tts.SynthesizeStream(text, PCM 16k)       │
│         → 拼装 PCM → 补 WAV 头                      │
│  6. 说   MCP inject_audio(media=data:audio/wav;    │
│         base64,..., wait=true) → 会议页虚拟麦克风   │
│  （页面：麦克风电平跳动 + 日志「检测到发言」）        │
└────────────────────────────────────────────────────┘
```

### 4.3 防自听设计

- 会议页**不把麦克风音频回放给扬声器**（不像 browser-mcp 的 echo.html），
  因此 `record_browser_audio` 捕获到的只有**模拟参会人**播放的语音，无自身回声；
- 若未来页面引入回环，需在识别结果中剔除与最近一次 TTS 文本相同/高相似的结果。

## 5. 会话与配置

- **session_id**：`meeting:{room}`（如 `meeting:test1`），贯穿 feino 会话；
- 进入语音闭环前：
  1. `feino.Control(cmd=start_session)` 清空残留上下文；
  2. `feino.Control(cmd=JSON config_update)` 注入会议参会人人设（覆盖默认情感陪伴人设）；
- 退出时 `feino.Control(cmd=end_session)`。

## 6. 数据格式约定

| 数据 | 格式 |
|---|---|
| 音频交换 | 16kHz、单声道、s16le PCM（`int16` 小端） |
| ASR 输入 | 裸 PCM（**无 WAV 头**，≥1s 有效语音） |
| TTS 输出 | 裸 PCM（`SynthesizeStream` 分块下发，`is_final` 收尾） |
| 注入会议页 | WAV（补 44 字节 RIFF 头）→ `data:audio/wav;base64,...` |
| 截图 | PNG base64（MCP `screenshot` 返回；REST 端点可直接存文件） |
| 视觉请求 | OpenAI 兼容 `image_url`（`data:image/png;base64,...`） |

## 7. 目录结构（本仓库）

```
meeting/
├── go.mod / go.sum
├── config.env / config.env.example      # 编排器配置（feino 风格 env）
├── docs/                                 # 本文档集
├── proto/                                # asr.proto / tts.proto 副本
├── gen/                                  # protoc 生成的 Go gRPC 桩
├── cmd/
│   ├── orchestrator/main.go              # 主程序
│   ├── gen-speaker/main.go               # 生成模拟参会人语音并上传
│   └── echo-minutes/main.go              # 端到端测试 + 会议纪要（echo 自循环 / -url 真实会议）
├── internal/
│   ├── config/                           # env 加载
│   ├── mcp/                              # MCP streamable HTTP JSON-RPC 客户端
│   ├── feino/                            # feino gRPC 客户端
│   ├── asr/                              # asr.v1 gRPC 客户端
│   ├── tts/                              # tts gRPC 客户端
│   ├── audio/                            # PCM↔WAV、base64
│   ├── browser/                          # 视觉操作代理
│   ├── voice/                            # 语音闭环调度
│   ├── meeting/                          # 会议运行器（后台运行/停止/状态，供 HTTP 控制）
│   └── httpapi/                          # REST API + 人工控制网页
├── web/meeting.html                      # 自定义测试会议页（模板，运行时注入语音 URL）
├── scripts/
│   ├── gen-stubs.sh                      # protoc 生成 Go 桩
│   ├── build.sh                          # 构建编排器
│   ├── start-all.sh                      # 一键拉起四个依赖服务
│   └── run-orchestrator.sh               # 带配置启动编排器
```

## 8. 配置项总览（config.env，详见 docs/api.md）

```
BROWSER_MCP_URL     http://127.0.0.1:8765
BROWSER_MCP_TOKEN   <JWT 内容或文件路径>
ASR_ADDR            127.0.0.1:50051
TTS_ADDR            127.0.0.1:50061
FEINO_ADDR          127.0.0.1:50052
VISION_BASE_URL     https://api.minimaxi.com/v1      # 默认读 feino 同款
VISION_API_KEY      <MiniMax Key>
VISION_MODEL        MiniMax-M3                        # 不支持图片时换视觉模型
SESSION_ID          meeting:test1
RECORD_SECONDS      4.0
VISION_MAX_STEPS    12
SPEAKER_SCRIPT      scripts/speaker.json              # 模拟参会人台词
```

## 9. 关键风险与对策

| 风险 | 对策 |
|---|---|
| MiniMax-M3 不支持图片输入 | 实测 M3 支持图片（~1.5s 响应）；`VISION_MODEL` 仍可切换其他视觉模型，接口不变 |
| 视觉 LLM 返回非法 JSON 动作 | 提示词约束 + 解析失败重试（3 次）+ 降级 wait + 超步数兜底退出 |
| ASR 需要 ≥1s 语音 | `record_browser_audio` 时长默认 4s；短音频跳过 |
| headless Chrome 静音 | 本机实测 headless=new 音频环回正常（官方 e2e 25/25）；勿用 xvfb-run --headed（Xauthority 不传递导致 Chrome 崩溃） |
| 页面不在目标状态 | 视觉循环内置 `evaluate` 状态校验 + 重试 |
