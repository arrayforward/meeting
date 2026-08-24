// gen-speaker：用 vit/tts 合成模拟参会人语音并上传到 browser-mcp 媒体库，
// 同时渲染并上传会议页。输出页面 URL。
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"

	"meeting/internal/config"
	"meeting/internal/mcp"
	"meeting/internal/speaker"
	"meeting/internal/tts"
)

func main() {
	flag.Parse()

	cfg := config.Load()
	if cfg.BrowserToken == "" {
		slog.Error("BROWSER_MCP_TOKEN 未配置")
		os.Exit(1)
	}

	ctx := context.Background()
	mcpc := mcp.New(cfg.BrowserMCPURL, cfg.BrowserToken)
	tc, err := tts.New(cfg.TTSAddr)
	if err != nil {
		slog.Error("tts client failed", "err", err)
		os.Exit(1)
	}
	defer tc.Close()

	pageURL, urls, err := speaker.Setup(ctx, cfg.SpeakerScript, "web/meeting.html", "out", mcpc, tc)
	if err != nil {
		slog.Error("speaker setup failed", "err", err)
		os.Exit(1)
	}
	fmt.Println("page_url:", pageURL)
	for _, u := range urls {
		fmt.Println("speaker:", u)
	}
}
