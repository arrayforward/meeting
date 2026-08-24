# 视觉操作代理（internal/browser）设计

## 1. 职责

只做一件事：**让大模型看截图、决定并执行浏览器操作，直到会议页进入「已加入」状态**。
不参与语音闭环（那是 `internal/voice` 的事）。

## 2. 输入输出

| 输入 | 来源 |
|---|---|
| 会议页 URL | orchestrator 上传后得到 `/media/<id>` |
| 截图 | browser-mcp MCP `screenshot`（base64 PNG） |
| 视觉模型配置 | `VISION_BASE_URL` / `VISION_API_KEY` / `VISION_MODEL`（默认继承 feino 的 MiniMax 配置） |

| 输出 | 去向 |
|---|---|
| MCP 工具调用 | `click` / `type_text` / `wait_ms` / `evaluate` |
| 最终校验结果 | orchestrator |

## 3. 循环流程

```
┌───────────── 视觉操作循环（最多 VISION_MAX_STEPS=12 轮）─────────────┐
│                                                                    │
│  1. MCP screenshot                            → base64 PNG          │
│  2. 组装视觉请求：                                               │
│       system: VisionSystemPrompt（见 §4）                          │
│       user:   截图 image_url + 上一步动作结果 + 操作历史            │
│  3. 视觉 LLM（eino-ext openai，image_url content part）            │
│       → 期望输出单个 JSON 动作对象                                 │
│  4. 解析动作：                                                    │
│       click(selector)    → MCP click                               │
│       type(selector,text)→ MCP type_text                           │
│       wait(ms)           → MCP wait_ms                             │
│       done               → 停止循环                                │
│  5. 执行失败 / JSON 解析失败 → 重试（同轮最多 2 次，换新请求）        │
│  6. 追加操作历史 → 回到 1                                            │
│                                                                    │
│  循环结束后：                                                     │
│  7. MCP evaluate：document.querySelector('#status').textContent    │
│     == "已加入" → 成功；否则整体失败（返回错误给 orchestrator）       │
└────────────────────────────────────────────────────────────────────┘
```

## 4. 系统提示（VisionSystemPrompt）

```
你是浏览器 UI 操作代理，目标：进入在线会议页面并加入会议。

页面约定（可见元素）：
- 标题 #room-title
- 状态栏 #status：未加入 / 已加入 / 授权失败
- 按钮 #join-btn：加入会议
- 麦克风电平条 #mic-level
- 日志 #log：最近事件（speaker_play=他人在说话，mic_input=检测到发言）
- 其他参会人区域 #speaker-box

规则：
1. 每次只输出一个 JSON 动作，禁止输出解释性文本、markdown 代码块或多余字段。
2. 优先使用明确的选择器（#join-btn）而不是模糊描述。
3. 若点击后状态未变化，可尝试 wait(1000) 等待页面响应后再次截图。
4. 当且仅当状态栏显示「已加入」时输出 done。
5. 若连续 3 轮无进展，改变策略（等待更久 / 检查是否有弹窗需要关闭）。
6. 腾讯会议解除静音要点会议画面左下角的麦克风图标（不要从「管理成员」里操作），
   连按两下（第一下唤起操作面板，第二下才真正解除静音）。
7. 串流场景（TightScreen）：上行语音由编排器在入会结束时自动安装旁路
   （页面内 getUserMedia 采集 + 独立 WebSocket 按 48kHz 发帧，见 agent.go
   ensureMicUplink/uplinkBypassJS），模型无需操作 #btnMic（页面自带采集链路无效）；
   手机屏幕内容用 tap 动作（x/y 为画面内 0~1 相对坐标）点击。

动作 schema（仅这些 action 值）：
{"action":"click","selector":"#join-btn","reason":"点击加入会议"}
{"action":"type","selector":"input[name=x]","text":"...","reason":"..."}
{"action":"tap","x":0.5,"y":0.9,"reason":"点击手机画面底部的麦克风图标"}
{"action":"wait","ms":1000,"reason":"等待页面响应"}
{"action":"done","reason":"已加入会议，状态栏显示已加入"}
```

## 5. 视觉请求构造（数据格式）

- 采用 OpenAI 兼容 `chat/completions` 消息格式（与 feino 的 OpenAI 端点同构）：
  - `system`：§4 的提示；
  - `user`：内容数组 `[{type:"text",text:...},{type:"image_url",image_url:{url:"data:image/png;base64,<png>"}}]`；
- 实现上优先使用 feino 同款 `github.com/cloudwego/eino-ext/components/model/openai`，
  `schema.Message` 携带 `schema.ImageURLPart`（eino v0.9 支持多模态 content parts）；
- **兜底**：若 eino 多模态组装失败，降级为 `net/http` 直连 `VISION_BASE_URL/chat/completions`
  手写 JSON（同一请求结构，保证线上可切换）；
- 请求参数：`temperature=0`、`max_tokens=512`（动作很短）；上下文最多带最近 5 轮动作历史，防超长。

## 6. 动作执行映射（internal/mcp）

| JSON 动作 | MCP 工具 | arguments |
|---|---|---|
| `click` | `click` | `{"selector": selector}` |
| `type` | `type_text` | `{"selector": selector, "text": text, "clear": true}` |
| `wait` | `wait_ms` | `{"ms": ms}` |
| `done` | — | 循环终止 |
| （校验） | `evaluate` | `{"script": "document.querySelector('#status').textContent"}` |
| （截图） | `screenshot` | `{"full_page": false}` |

## 7. 错误处理与兜底

| 场景 | 处理 |
|---|---|
| LLM 返回非法 JSON / 空 | 该轮重试（最多 2 次），仍失败则 `wait(2000)` 后进入下一轮 |
| 动作 action 未知 | 记录告警，忽略该动作继续下一轮 |
| MCP 调用抛错（元素不存在等） | 返回错误文本给 LLM（下一轮输入含「上一步结果：失败原因」） |
| 达到 VISION_MAX_STEPS | 抛错终止，由 orchestrator 决定是否整体失败 |
| 最终校验失败 | 抛错终止（不允许 LLM 误报成功） |

## 8. 实现接口（Go）

```go
package browser

// Agent 视觉操作代理
type Agent struct {
    mcp  *mcp.Client
    llm  *llm.VisionClient   // eino-ext openai 包装
    cfg  *config.Config
}

// JoinMeeting 导航到会议页并循环操作直到「已加入」，返回最终页面状态。
func (a *Agent) JoinMeeting(ctx context.Context, pageURL string) error

// VisualState 供 voice 循环复用：读取 #status / #mic-level / #log 文本。
func (a *Agent) VisualState(ctx context.Context) (*PageState, error)
```

`VisualState` 在语音闭环中用于「发言前确认已入会、发言后确认电平变化」的可选验证。
