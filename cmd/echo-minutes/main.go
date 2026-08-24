// echo-minutes：端到端测试 + 会议纪要工具。
//
// 两种模式：
//
//  1. echo 模式（默认）：TTS 说话 → echo.html 麦克风回环 → 录音 →
//     ASR 识别出自己刚说的话 → feino 生成回复 → 下一轮用 TTS 说出回复。
//  2. 会议模式（-url）：视觉 Agent 入会（如手机串流页上的腾讯会议）→
//     语音闭环「录音 → ASR → feino → TTS → 注入」，即正式编排器的会议中流程。
//
// 两种模式都持续 -d 分钟（默认 3），结束后把逐轮记录与 feino 总结的
// 会议纪要写入 out/minutes-<时间戳>.md。
//
// 用法：
//
//	./bin/echo-minutes                              # echo 自循环 3 分钟
//	./bin/echo-minutes -url http://127.0.0.1:18000/ # 真实会议 3 分钟
//	./bin/echo-minutes -d 1 -seed "大家好"           # 自定义时长/开场白
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"meeting/internal/asr"
	"meeting/internal/audio"
	"meeting/internal/browser"
	"meeting/internal/config"
	"meeting/internal/feino"
	"meeting/internal/mcp"
	"meeting/internal/tts"
	"meeting/internal/voice"
)

// minPCMBytes 是有效语音的下限（16kHz/16bit 单声道 ≈ 1s）。
const minPCMBytes = 32000

// Round 是一轮「说 → 听 → 回」（echo）或「听 → 回 → 说」（会议）的记录。
type Round struct {
	No    int
	Ts    time.Time
	Said  string // TTS 说出的文本（会议模式 = feino 回复）
	Heard string // ASR 识别到的文本
	Reply string // feino 生成的下一轮文本（仅 echo 模式，会议模式与 Said 相同）
}

// clients 是两种模式共用的服务客户端。
type clients struct {
	mcp *mcp.Client
	asr *asr.Client
	feino *feino.Client
	tts *tts.Client
}

func main() {
	duration := flag.Float64("d", 3, "循环时长（分钟）")
	outDir := flag.String("out", "out", "会议纪要输出目录")
	seed := flag.String("seed", "大家好，我是 AI 参会助手，现在开始语音自循环测试。", "echo 模式开场白")
	meetingURL := flag.String("url", "", "会议模式：会议网址（如 http://127.0.0.1:18000/）；留空=echo 自循环")
	flag.Parse()

	cfg := config.Load()
	if cfg.BrowserToken == "" {
		slog.Error("BROWSER_MCP_TOKEN 未配置")
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cl := &clients{mcp: mcp.New(cfg.BrowserMCPURL, cfg.BrowserToken)}
	var err error
	if cl.asr, err = asr.New(cfg.ASRAddr); err != nil {
		fatal("连接 ASR", err)
	}
	defer cl.asr.Close()
	if cl.feino, err = feino.New(cfg.FeinoAddr); err != nil {
		fatal("连接 feino", err)
	}
	defer cl.feino.Close()
	if cl.tts, err = tts.New(cfg.TTSAddr); err != nil {
		fatal("连接 TTS", err)
	}
	defer cl.tts.Close()

	var path string
	if *meetingURL != "" {
		path, err = runMeeting(ctx, cfg, cl, *meetingURL, *outDir, *duration)
	} else {
		path, err = runEcho(ctx, cfg, cl, *seed, *outDir, *duration)
	}
	if err != nil {
		slog.Error("test failed", "err", err)
		os.Exit(1)
	}
	fmt.Println(path)
}

func fatal(what string, err error) {
	slog.Error(what, "err", err)
	os.Exit(1)
}

// startSession 开启 feino 会话并注入会议人设；返回的函数用于结束会话。
func startSession(ctx context.Context, fc *feino.Client, sessionID string) (end func()) {
	if _, err := fc.Control(ctx, "start_session", sessionID); err != nil {
		fatal("feino start_session", err)
	}
	if err := fc.SetSystemMessages(ctx, sessionID, voice.MeetingPersona); err != nil {
		slog.Warn("set meeting persona failed", "err", err)
	}
	return func() {
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := fc.Control(cctx, "end_session", sessionID); err != nil {
			slog.Warn("feino end_session failed", "err", err)
		}
	}
}

// summarize 让 feino 基于会话上下文生成纪要总结；失败返回空串。
func summarize(ctx context.Context, fc *feino.Client, sessionID string) string {
	s, err := fc.Answer(ctx, "测试结束。请把刚才的对话整理成会议纪要：主题、逐条要点、结论，用简洁中文分条列出。", sessionID)
	if err != nil {
		slog.Warn("feino summary failed", "err", err)
		return ""
	}
	return strings.TrimSpace(s)
}

// runMeeting 会议模式：视觉入会后跑正式语音闭环，记录每轮「听到 / 回复」。
func runMeeting(ctx context.Context, cfg *config.Config, cl *clients, meetingURL, outDir string, minutes float64) (string, error) {
	if cfg.VisionAPIKey == "" {
		return "", fmt.Errorf("VISION_API_KEY 未配置")
	}
	vis, err := browser.NewVisionClient(ctx, cfg)
	if err != nil {
		return "", fmt.Errorf("视觉客户端初始化失败: %w", err)
	}
	agent := browser.NewAgent(cl.mcp, vis, cfg)
	slog.Info("视觉入会中…", "url", meetingURL)
	if err := agent.JoinMeeting(ctx, meetingURL); err != nil {
		return "", fmt.Errorf("入会失败: %w", err)
	}
	slog.Info("已加入会议")

	// 入会后截图存档（含解除静音后的手机画面），便于人工核对。
	if png, err := screenshotPNG(ctx, cl.mcp); err != nil {
		slog.Warn("joined screenshot failed", "err", err)
	} else {
		if err := os.MkdirAll(outDir, 0o755); err == nil {
			p := fmt.Sprintf("%s/joined-%s.png", outDir, time.Now().Format("20060102-150405"))
			if err := os.WriteFile(p, png, 0o644); err != nil {
				slog.Warn("save joined screenshot failed", "err", err)
			} else {
				slog.Info("joined screenshot saved", "path", p)
			}
		}
	}

	sessionID := cfg.SessionID
	end := startSession(ctx, cl.feino, sessionID)
	defer end()

	start := time.Now()
	deadline := start.Add(time.Duration(minutes * float64(time.Minute)))
	slog.Info("meeting loop started", "duration_min", minutes, "session_id", sessionID)

	var rounds []Round
	for round := 1; time.Now().Before(deadline); round++ {
		if ctx.Err() != nil {
			break
		}
		r := Round{No: round, Ts: time.Now()}

		pcmIn, err := recordPCM(ctx, cl.mcp, cfg.RecordSeconds)
		if err != nil {
			slog.Error("record failed", "err", err)
			rounds = append(rounds, r)
			break
		}
		if len(pcmIn) >= minPCMBytes {
			heard, err := cl.asr.RecognizeOnce(ctx, pcmIn)
			if err != nil {
				slog.Warn("asr failed", "err", err)
			} else {
				r.Heard = strings.TrimSpace(heard)
			}
		}
		if r.Heard == "" {
			slog.Info("[meeting] silence", "round", round)
			rounds = append(rounds, r)
			continue
		}

		reply, err := cl.feino.Answer(ctx, r.Heard, sessionID)
		if err != nil {
			slog.Error("feino answer failed", "err", err)
			rounds = append(rounds, r)
			break
		}
		reply = strings.TrimSpace(reply)
		if reply == "" {
			rounds = append(rounds, r)
			continue
		}

		pcm, err := cl.tts.Synthesize(ctx, reply)
		if err != nil || len(pcm) == 0 {
			slog.Error("tts failed", "err", err, "text", reply)
			rounds = append(rounds, r)
			break
		}
		if err := cl.mcp.InjectAudio(ctx, audio.PCMDataURL(pcm), true); err != nil {
			slog.Error("inject failed", "err", err)
			rounds = append(rounds, r)
			break
		}
		r.Said = reply
		rounds = append(rounds, r)
		slog.Info("[meeting]", "round", round, "heard", r.Heard, "said", r.Said)
	}

	summary := ""
	if len(rounds) > 0 && ctx.Err() == nil {
		summary = summarize(ctx, cl.feino, sessionID)
	}
	return writeMinutes(outDir, "会议测试（"+meetingURL+"）", meetingURL, start, time.Now(), sessionID, rounds, summary)
}

// runEcho echo 模式：TTS 说话经 echo.html 回环后被自己的 ASR 识别。
func runEcho(ctx context.Context, cfg *config.Config, cl *clients, seed, outDir string, minutes float64) (string, error) {
	// echo.html 把虚拟麦克风回放到虚拟扬声器，形成浏览器内声学自环。
	echoURL := cfg.BrowserMCPURL + "/pages/echo.html?token=" + url.QueryEscape(cfg.BrowserToken)
	if err := cl.mcp.Navigate(ctx, echoURL); err != nil {
		return "", fmt.Errorf("打开 echo 页: %w", err)
	}
	slog.Info("echo page ready", "url", cfg.BrowserMCPURL+"/pages/echo.html")
	time.Sleep(time.Second)

	sessionID := cfg.SessionID + ":echo"
	end := startSession(ctx, cl.feino, sessionID)
	defer end()

	// 录音用独立客户端：与注入并行，先开录音再播放，避免丢失语音开头。
	mcpRec := mcp.New(cfg.BrowserMCPURL, cfg.BrowserToken)

	start := time.Now()
	deadline := start.Add(time.Duration(minutes * float64(time.Minute)))
	slog.Info("echo loop started", "duration_min", minutes, "session_id", sessionID)

	var rounds []Round
	text := seed
	for round := 1; time.Now().Before(deadline); round++ {
		if ctx.Err() != nil {
			break
		}
		r := Round{No: round, Ts: time.Now(), Said: text}

		pcm, err := cl.tts.Synthesize(ctx, text)
		if err != nil || len(pcm) == 0 {
			slog.Error("tts failed", "err", err, "text", text)
			break
		}
		// 先开录音（1s 提前量 + 语音时长 + 1.5s 收尾），0.8s 后再注入播放，
		// 保证完整覆盖回环里的整段语音。
		recSeconds := float64(len(pcm))/32000.0 + 2.5
		type recResult struct {
			pcm []byte
			err error
		}
		recCh := make(chan recResult, 1)
		go func() {
			p, err := recordPCM(ctx, mcpRec, recSeconds)
			recCh <- recResult{p, err}
		}()
		time.Sleep(800 * time.Millisecond)
		if err := cl.mcp.InjectAudio(ctx, audio.PCMDataURL(pcm), true); err != nil {
			slog.Error("inject failed", "err", err)
			break
		}
		rr := <-recCh
		if rr.err != nil {
			slog.Error("record failed", "err", rr.err)
			break
		}

		if len(rr.pcm) >= minPCMBytes {
			heard, err := cl.asr.RecognizeOnce(ctx, rr.pcm)
			if err != nil {
				slog.Warn("asr failed", "err", err)
			} else {
				r.Heard = strings.TrimSpace(heard)
			}
		}

		if r.Heard == "" {
			slog.Warn("[echo] nothing heard, retry same text", "round", round, "rec_s", recSeconds)
			rounds = append(rounds, r)
			continue // 没听到就原话再说一遍
		}

		reply, err := cl.feino.Answer(ctx, r.Heard, sessionID)
		if err != nil {
			slog.Error("feino answer failed", "err", err)
			rounds = append(rounds, r)
			break
		}
		r.Reply = strings.TrimSpace(reply)
		rounds = append(rounds, r)
		slog.Info("[echo]", "round", round, "said", r.Said, "heard", r.Heard, "reply", r.Reply)

		if r.Reply == "" {
			break
		}
		text = r.Reply
	}

	summary := ""
	if len(rounds) > 0 && ctx.Err() == nil {
		summary = summarize(ctx, cl.feino, sessionID)
	}
	return writeMinutes(outDir, "echo 自循环测试", "", start, time.Now(), sessionID, rounds, summary)
}

// screenshotPNG 截取当前页面，返回 PNG 字节。
func screenshotPNG(ctx context.Context, mcpc *mcp.Client) ([]byte, error) {
	b64, err := mcpc.Screenshot(ctx)
	if err != nil {
		return nil, err
	}
	return audio.DecodeBase64(b64)
}

// recordPCM 录 seconds 秒浏览器音频，返回剥离 WAV 头后的 16kHz 单声道 PCM。
func recordPCM(ctx context.Context, mcpc *mcp.Client, seconds float64) ([]byte, error) {
	rec, err := mcpc.RecordAudio(ctx, seconds)
	if err != nil {
		return nil, err
	}
	wav, err := audio.DecodeBase64(rec.Base64)
	if err != nil {
		return nil, fmt.Errorf("decode wav base64: %w", err)
	}
	pcm, err := audio.StripWAVHeader(wav)
	if err != nil {
		return nil, fmt.Errorf("strip wav header: %w", err)
	}
	return pcm, nil
}

// writeMinutes 生成会议纪要 Markdown：元信息 + 逐轮记录 + feino 总结。
func writeMinutes(dir, title, meetingURL string, start, end time.Time, sessionID string, rounds []Round, summary string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# 会议纪要（%s）\n\n", title)
	if meetingURL != "" {
		fmt.Fprintf(&b, "- 会议地址：%s\n", meetingURL)
	}
	fmt.Fprintf(&b, "- 会话：%s\n", sessionID)
	fmt.Fprintf(&b, "- 开始：%s\n", start.Format("2006-01-02 15:04:05"))
	fmt.Fprintf(&b, "- 结束：%s（历时 %.1f 分钟）\n", end.Format("15:04:05"), end.Sub(start).Minutes())
	fmt.Fprintf(&b, "- 轮次：%d\n\n", len(rounds))

	b.WriteString("## 逐轮记录\n\n")
	for _, r := range rounds {
		fmt.Fprintf(&b, "### 第 %d 轮（%s）\n\n", r.No, r.Ts.Format("15:04:05"))
		if r.Said != "" {
			fmt.Fprintf(&b, "- TTS 说：%s\n", r.Said)
		}
		heard := r.Heard
		if heard == "" {
			heard = "（未识别到语音）"
		}
		fmt.Fprintf(&b, "- ASR 听到：%s\n", heard)
		if r.Reply != "" && r.Reply != r.Said {
			fmt.Fprintf(&b, "- feino 回复：%s\n", r.Reply)
		}
		b.WriteString("\n")
	}

	if summary != "" {
		b.WriteString("## 纪要总结（feino 生成）\n\n")
		b.WriteString(summary)
		b.WriteString("\n")
	}

	path := fmt.Sprintf("%s/minutes-%s.md", dir, start.Format("20060102-150405"))
	return path, os.WriteFile(path, []byte(b.String()), 0o644)
}
