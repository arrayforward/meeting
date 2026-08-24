// Package speaker 负责生成「模拟参会人」语音、渲染并上传会议页。
package speaker

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"meeting/internal/audio"
	"meeting/internal/mcp"
	"meeting/internal/tts"
)

// Script 是 scripts/speaker.json 的结构。
type Script struct {
	RoomTitle string    `json:"room_title"`
	Speakers  []Utterance `json:"speakers"`
}

type Utterance struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// Manifest 是嵌入会议页的说话人清单。
type Manifest struct {
	URLs []string `json:"urls"`
}

// Setup 完整流程：
//  1. 读 speaker.json；2. 逐段 TTS 合成 WAV 并 media_upload；
//  3. 渲染 web/meeting.html（替换占位符）；4. 上传页面；
//  5. 返回页面 URL 与生成文件清单。
func Setup(ctx context.Context, scriptPath, htmlTemplate, outDir string, mcpc *mcp.Client, tt *tts.Client) (pageURL string, urls []string, err error) {
	raw, err := os.ReadFile(scriptPath)
	if err != nil {
		return "", nil, fmt.Errorf("read speaker script: %w", err)
	}
	var script Script
	if err := json.Unmarshal(raw, &script); err != nil {
		return "", nil, fmt.Errorf("parse speaker script: %w", err)
	}
	if script.RoomTitle == "" {
		script.RoomTitle = "AI 参会测试会议"
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", nil, err
	}

	manifest := make([]map[string]string, 0, len(script.Speakers))
	urls = make([]string, 0, len(script.Speakers))
	for i, u := range script.Speakers {
		if strings.TrimSpace(u.Text) == "" {
			continue
		}
		pcm, err := tt.Synthesize(ctx, u.Text)
		if err != nil {
			return "", nil, fmt.Errorf("tts speaker[%d] %s: %w", i, u.Name, err)
		}
		if len(pcm) == 0 {
			return "", nil, fmt.Errorf("tts speaker[%d] %s: empty audio", i, u.Name)
		}
		path := filepath.Join(outDir, fmt.Sprintf("speaker-%02d.wav", i))
		if err := os.WriteFile(path, audio.WrapPCM(pcm), 0o644); err != nil {
			return "", nil, err
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return "", nil, err
		}
		url, err := mcpc.MediaUpload(ctx, abs)
		if err != nil {
			return "", nil, fmt.Errorf("upload speaker[%d]: %w", i, err)
		}
		urls = append(urls, url)
		manifest = append(manifest, map[string]string{"name": u.Name, "url": url})
	}

	manifestJSON, err := json.Marshal(manifest)
	if err != nil {
		return "", nil, err
	}
	titleJSON, err := json.Marshal(script.RoomTitle)
	if err != nil {
		return "", nil, err
	}

	tpl, err := os.ReadFile(htmlTemplate)
	if err != nil {
		return "", nil, fmt.Errorf("read meeting template: %w", err)
	}
	html := strings.ReplaceAll(string(tpl), "__ROOM_TITLE__", string(titleJSON))
	html = strings.ReplaceAll(html, "__SPEAKER_MANIFEST__", string(manifestJSON))

	pagePath := filepath.Join(outDir, "meeting.html")
	if err := os.WriteFile(pagePath, []byte(html), 0o644); err != nil {
		return "", nil, err
	}
	pageAbs, err := filepath.Abs(pagePath)
	if err != nil {
		return "", nil, err
	}
	pageURL, err = mcpc.MediaUpload(ctx, pageAbs)
	if err != nil {
		return "", nil, fmt.Errorf("upload meeting page: %w", err)
	}
	return pageURL, urls, nil
}
