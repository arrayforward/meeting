// Package browser 实现「视觉操作代理」：截图 → 大模型 → JSON 动作 → 浏览器操作。
package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"meeting/internal/config"
)

// VisionSystemPrompt 是视觉操作代理的系统提示（见 docs/vision-agent.md §4）。
// 兼容两类页面：自定义测试会议页（#join-btn/#status）与
// 手机串流页（TightScreen：先填 wsUrl → 连接手机 → 操作手机屏幕上的会议 App）。
const VisionSystemPrompt = `你是浏览器 UI 操作代理，目标：进入在线会议并加入会议。

页面可能是以下之一：
A. 通用会议网页：有「加入会议」「输入会议号」等按钮/输入框。
B. 手机串流页（TightScreen）：页面有 #wsUrl 输入框与 #connectBtn「连接手机」按钮。
   操作顺序：
   1) #wsUrl 输入串流地址（如 ws://127.0.0.1:18000，已有值可跳过）→ 点击 #connectBtn；
      状态显示「已连接」后绝不能再点 #connectBtn，再点会断开连接；
   2) 等待手机画面出现在画布（canvas#screen）中；
   3) 用 tap 动作点击手机画面，在会议 App（如腾讯会议）里完成入会并解除静音。
C. 自定义测试会议页：状态栏 #status（未加入/已加入）、按钮 #join-btn。

规则：
1. 每次只输出一个 JSON 动作，禁止解释性文本、markdown 代码块或多余字段。
2. 页面自身元素优先用选择器（#join-btn、#wsUrl、#connectBtn）；
   手机屏幕里的内容不在 DOM 中，必须用 tap 按相对坐标点击。
3. tap 的 x/y 是手机画面内的相对坐标（0~1，左上为 0,0，右下为 1,1），
   根据截图估算目标在手机画面中的位置。
4. 若点击后状态未变化，可 wait(1000) 等待页面/手机响应后再截图。
5. 当且仅当确认已加入会议（状态栏显示已加入 / 手机画面显示会议中）时输出 done；
   串流场景还要求手机会议麦克风已解除静音。
6. 若连续 3 轮无进展，改变策略（等待更久 / 检查弹窗 / 重新连接）。
7. 腾讯会议解除静音：点会议画面**左下角的麦克风图标**（不要从「管理成员」里操作），
   连按两下（第一下唤起操作面板，第二下才真正解除静音）；
   入会后确认麦克风图标为已解除静音状态，仍处于静音时连点两次。

动作 schema（仅这些 action 值）：
{"action":"click","selector":"#connectBtn","reason":"连接手机"}
{"action":"type","selector":"#wsUrl","text":"ws://127.0.0.1:18000","reason":"填写串流地址"}
{"action":"tap","x":0.5,"y":0.9,"reason":"点击手机画面底部的麦克风图标"}
{"action":"evaluate","script":"<js>","reason":"按文本查找并操作元素"}
{"action":"wait","ms":1000,"reason":"等待页面响应"}
{"action":"done","reason":"已加入会议"}`

// Action 是视觉模型输出的一次动作。
type Action struct {
	Action   string   `json:"action"`
	Selector string   `json:"selector"`
	Text     string   `json:"text"`
	Script   string   `json:"script"`
	Ms       int      `json:"ms"`
	X        *float64 `json:"x,omitempty"` // tap：手机画面内相对坐标（0~1）
	Y        *float64 `json:"y,omitempty"`
	Reason   string   `json:"reason"`
}

// VisionClient 封装视觉模型调用（OpenAI 兼容端点，多模态 image_url）。
type VisionClient struct {
	m         model.ChatModel
	modelName string
}

// NewVisionClient 用 feino 同款 eino-ext openai 组件构建视觉客户端。
func NewVisionClient(ctx context.Context, cfg *config.Config) (*VisionClient, error) {
	maxTokens := 2048 // evaluate 动作内嵌 JS 脚本较长，512 会被截断
	temperature := float32(0)
	m, err := openai.NewChatModel(ctx, &openai.ChatModelConfig{
		BaseURL:     cfg.VisionBaseURL,
		APIKey:      cfg.VisionAPIKey,
		Model:       cfg.VisionModel,
		MaxTokens:   &maxTokens,
		Temperature: &temperature,
	})
	if err != nil {
		return nil, fmt.Errorf("vision: new chat model: %w", err)
	}
	return &VisionClient{m: m, modelName: cfg.VisionModel}, nil
}

// DecideAction 输入截图（base64 PNG）与上下文文本，返回一个 JSON 动作。
func (v *VisionClient) DecideAction(ctx context.Context, pngBase64, contextText string) (*Action, error) {
	userParts := []schema.MessageInputPart{
		{Type: schema.ChatMessagePartTypeText, Text: contextText},
		{
			Type: schema.ChatMessagePartTypeImageURL,
			Image: &schema.MessageInputImage{
				MessagePartCommon: schema.MessagePartCommon{
					Base64Data: &pngBase64,
					MIMEType:   "image/png",
				},
			},
		},
	}
	msg, err := v.m.Generate(ctx, []*schema.Message{
		{Role: schema.System, Content: VisionSystemPrompt},
		{Role: schema.User, UserInputMultiContent: userParts},
	})
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(msg.Content)
	text = stripCodeFence(text)

	var a Action
	if err := json.Unmarshal([]byte(text), &a); err != nil {
		return nil, fmt.Errorf("vision: parse action from %q: %w", truncate(text, 200), err)
	}
	if a.Action == "" {
		return nil, fmt.Errorf("vision: empty action field in %q", truncate(text, 200))
	}
	return &a, nil
}

func (v *VisionClient) ModelName() string { return v.modelName }

// stripCodeFence 剥离 M3 思考块（<think>…</think>），并从剩余文本提取
// 第一个完整 JSON 对象（引号感知的大括号配对，兼容内嵌 JS 的长 script 字段）。
func stripCodeFence(s string) string {
	s = stripThinking(s)
	if i := strings.Index(s, "{"); i >= 0 {
		s = s[i:]
	} else {
		return ""
	}
	depth := 0
	inStr := false
	esc := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inStr {
			if esc {
				esc = false
				continue
			}
			if c == '\\' {
				esc = true
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[:i+1]
			}
		}
	}
	return s
}

var thinkRe = regexp.MustCompile(`(?s)<think>.*?</think>`)

// stripThinking 剔除 M3 的 <think> 块；未闭合（被截断）时从 <think> 起全部丢弃。
func stripThinking(s string) string {
	s = thinkRe.ReplaceAllString(s, "")
	if i := strings.Index(s, "<think>"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
