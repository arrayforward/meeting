// meeting-orchestrator：会议语音 Agent 编排器。
//
// 运行模式：
//   --url URL    直接使用指定会议网址并前台运行（适合脚本）；
//                不加 --url 时启动 HTTP 控制服务（--http :8080），
//                由人工在网页上输入会议网址并点击「开始会议」。
//   --no-voice   只入会不发言
//   --dry-run    识别后只打印回复，不合成不注入
//   --speak-only "文本"   只合成并注入这句话后退出
//   --page-only  只生成上传测试会议页并打印 URL
package main

import (
	"context"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"meeting/internal/audio"
	"meeting/internal/config"
	"meeting/internal/httpapi"
	"meeting/internal/meeting"
	"meeting/internal/mcp"
	"meeting/internal/speaker"
	"meeting/internal/tts"
)

func main() {
	httpAddr := flag.String("http", ":8080", "HTTP 控制服务监听地址（仅在未提供 --url 时生效）")
	meetingURL := flag.String("url", "", "会议网址（留空：HTTP 模式等待人工输入，或生成测试会议页）")
	dryRun := flag.Bool("dry-run", false, "只跑 ASR→feino，不合成不注入")
	speakOnly := flag.String("speak-only", "", "只合成并注入这句话后退出")
	noVoice := flag.Bool("no-voice", false, "只做视觉入会，不进入语音闭环")
	pageOnly := flag.Bool("page-only", false, "只生成并上传会议页，打印 URL 后退出")
	flag.Parse()

	cfg := config.Load()
	if cfg.BrowserToken == "" {
		slog.Error("BROWSER_MCP_TOKEN 未配置")
		os.Exit(1)
	}
	if cfg.VisionAPIKey == "" {
		slog.Error("VISION_API_KEY 未配置")
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 独立小工具模式
	if *speakOnly != "" {
		runSpeakOnly(ctx, cfg, *speakOnly)
		return
	}
	if *pageOnly {
		mcpc := mcp.New(cfg.BrowserMCPURL, cfg.BrowserToken)
		tc := mustTTS(cfg)
		defer tc.Close()
		pageURL, urls, err := speakerSetup(ctx, cfg, mcpc, tc)
		if err != nil {
			slog.Error("speaker setup failed", "err", err)
			os.Exit(1)
		}
		slog.Info("meeting page ready", "url", pageURL, "speaker_urls", urls)
		return
	}

	runner := meeting.New(cfg, meeting.Options{NoVoice: *noVoice, DryRun: *dryRun})
	runner.SetURL(*meetingURL)

	// --url 模式：前台同步运行一次会议
	if *meetingURL != "" {
		slog.Info("CLI mode: 直接运行会议", "url", *meetingURL)
		if err := runner.Start(ctx); err != nil && ctx.Err() == nil {
			slog.Error("meeting failed", "err", err)
			os.Exit(1)
		}
		return
	}

	// HTTP 模式：等待人工在控制网页操作
	srv := &http.Server{
		Addr:              *httpAddr,
		Handler:           httpapi.New(runner),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	slog.Info("HTTP 控制服务已启动", "addr", *httpAddr, "url", "http://127.0.0.1"+*httpAddr)

	select {
	case <-ctx.Done():
		slog.Info("收到退出信号，关闭 HTTP 服务")
		runner.Stop()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			slog.Error("HTTP 服务异常", "err", err)
			os.Exit(1)
		}
	}
}

func speakerSetup(ctx context.Context, cfg *config.Config, mcpc *mcp.Client, tc *tts.Client) (string, []string, error) {
	return speaker.Setup(ctx, cfg.SpeakerScript, "web/meeting.html", "out", mcpc, tc)
}

func mustTTS(cfg *config.Config) *tts.Client {
	tc, err := tts.New(cfg.TTSAddr)
	if err != nil {
		slog.Error("tts client failed", "err", err)
		os.Exit(1)
	}
	return tc
}

func runSpeakOnly(ctx context.Context, cfg *config.Config, text string) {
	mcpc := mcp.New(cfg.BrowserMCPURL, cfg.BrowserToken)
	tc := mustTTS(cfg)
	defer tc.Close()
	pcm, err := tc.Synthesize(ctx, text)
	if err != nil {
		slog.Error("tts failed", "err", err)
		os.Exit(1)
	}
	if err := mcpc.InjectAudio(ctx, audio.PCMDataURL(pcm), true); err != nil {
		slog.Error("inject failed", "err", err)
		os.Exit(1)
	}
	slog.Info("spoken", "text", text, "pcm_bytes", len(pcm))
}
