package mcp

import (
	"context"
	"encoding/json"
	"fmt"
)

// Navigate 导航当前标签页。
func (c *Client) Navigate(ctx context.Context, url string) error {
	_, err := c.Call(ctx, "navigate", map[string]any{"url": url, "wait_until": "load", "timeout_ms": 60000})
	return err
}

// Click 点击 CSS 选择器。
func (c *Client) Click(ctx context.Context, selector string) error {
	_, err := c.Call(ctx, "click", map[string]any{"selector": selector, "timeout_ms": 5000})
	return err
}

// TypeText 向输入框输入文本（默认先清空）。
func (c *Client) TypeText(ctx context.Context, selector, text string) error {
	_, err := c.Call(ctx, "type_text", map[string]any{"selector": selector, "text": text, "clear": true})
	return err
}

// Wait 等待指定毫秒。
func (c *Client) Wait(ctx context.Context, ms int) error {
	_, err := c.Call(ctx, "wait_ms", map[string]any{"ms": ms})
	return err
}

// Evaluate 执行 JS 并返回字符串化结果。
func (c *Client) Evaluate(ctx context.Context, script string) (string, error) {
	text, err := c.Call(ctx, "evaluate", map[string]any{"script": script})
	if err != nil {
		return "", err
	}
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		return text, nil
	}
	return fmt.Sprint(v), nil
}

// Screenshot 截取当前标签页，返回 base64 PNG。
func (c *Client) Screenshot(ctx context.Context) (string, error) {
	var out struct {
		Base64 string `json:"base64"`
		URL    string `json:"url"`
		Saved  bool   `json:"saved"`
	}
	if err := c.CallJSON(ctx, "screenshot", map[string]any{"full_page": false}, &out); err != nil {
		return "", err
	}
	if out.Base64 == "" {
		return "", fmt.Errorf("screenshot: empty base64")
	}
	return out.Base64, nil
}

// ScreenshotToFile 截图并保存到服务端媒体目录，返回浏览器可加载的 URL。
func (c *Client) ScreenshotToFile(ctx context.Context, name string) (string, error) {
	var out struct {
		URL string `json:"url"`
	}
	if err := c.CallJSON(ctx, "screenshot", map[string]any{"full_page": false, "save": true, "name": name}, &out); err != nil {
		return "", err
	}
	if out.URL == "" {
		return "", fmt.Errorf("screenshot save: empty url")
	}
	return out.URL, nil
}

// AudioRecord 是 record_browser_audio 的返回。
type AudioRecord struct {
	Base64     string `json:"base64"`
	SampleRate int    `json:"sample_rate"`
	Channels   int    `json:"channels"`
	DurationMs int    `json:"duration_ms"`
	Bytes      int    `json:"bytes"`
}

// RecordAudio 录制浏览器扬声器输出（16kHz mono WAV 的 base64）。
func (c *Client) RecordAudio(ctx context.Context, seconds float64) (*AudioRecord, error) {
	var out AudioRecord
	if err := c.CallJSON(ctx, "record_browser_audio", map[string]any{"duration_s": seconds}, &out); err != nil {
		return nil, err
	}
	if out.Base64 == "" {
		return nil, fmt.Errorf("record_browser_audio: empty audio")
	}
	return &out, nil
}

// InjectAudio 注入音频到浏览器虚拟麦克风。media: http(s) URL / data URL / base64 / 服务端路径。
func (c *Client) InjectAudio(ctx context.Context, media string, wait bool) error {
	_, err := c.Call(ctx, "inject_audio", map[string]any{"media": media, "wait": wait})
	return err
}

// MediaUpload 注册服务端文件，返回浏览器可加载 URL（http://127.0.0.1:8765/media/<id>）。
func (c *Client) MediaUpload(ctx context.Context, serverPath string) (string, error) {
	var out struct {
		URL string `json:"url"`
	}
	if err := c.CallJSON(ctx, "media_upload", map[string]any{"path": serverPath}, &out); err != nil {
		return "", err
	}
	if out.URL == "" {
		return "", fmt.Errorf("media_upload: empty url")
	}
	return out.URL, nil
}

// Status 读取服务状态。
func (c *Client) Status(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	if err := c.CallJSON(ctx, "status", map[string]any{}, &out); err != nil {
		return nil, err
	}
	return out, nil
}
