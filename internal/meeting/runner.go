// Package meeting 提供会议运行器：后台执行「入会 + 语音闭环」全流程，
// 支持设置会议网址、开始、停止与状态查询（供 HTTP API / 控制网页使用）。
package meeting

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"meeting/internal/asr"
	"meeting/internal/browser"
	"meeting/internal/config"
	"meeting/internal/feino"
	"meeting/internal/mcp"
	"meeting/internal/speaker"
	"meeting/internal/tts"
	"meeting/internal/voice"
)

// Phase 会议运行阶段。
type Phase string

const (
	PhaseIdle      Phase = "idle"       // 空闲，未运行
	PhasePreparing Phase = "preparing"  // 准备会议页 / 模拟参会人语音
	PhaseJoining   Phase = "joining"    // 视觉入会中
	PhaseInMeeting Phase = "in_meeting" // 已入会，语音闭环运行中
	PhaseStopped   Phase = "stopped"    // 已停止（正常/手动）
	PhaseError     Phase = "error"      // 失败
)

// Event 是运行过程中的一条事件记录。
type Event struct {
	Ts   time.Time `json:"ts"`
	Text string    `json:"text"`
}

// Status 是 HTTP 状态接口返回的结构。
type Status struct {
	URL     string  `json:"url"`
	Phase   Phase   `json:"phase"`
	Running bool    `json:"running"`
	Since   string  `json:"since"`
	Error   string  `json:"error,omitempty"`
	Events  []Event `json:"events"`
}

// Options 控制运行行为。
type Options struct {
	NoVoice bool // 只入会，不进入语音闭环
	DryRun  bool // 识别后只打印回复，不合成不注入
}

// Runner 运行一次完整会议。
type Runner struct {
	cfg     *config.Config
	options Options

	mu      sync.Mutex
	url     string
	phase   Phase
	running bool
	since   time.Time
	err     error
	cancel  context.CancelFunc
	events  []Event
}

const maxEvents = 200

func New(cfg *config.Config, opts Options) *Runner {
	return &Runner{cfg: cfg, options: opts, phase: PhaseIdle}
}

// SetURL 设置会议网址（空串表示使用自动生成的测试会议页）。
func (r *Runner) SetURL(url string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.url = url
}

// Start 同步执行一次会议（CLI 模式）。
func (r *Runner) Start(ctx context.Context) error {
	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return fmt.Errorf("会议已在运行")
	}
	r.running = true
	r.phase = PhasePreparing
	r.since = time.Now()
	r.err = nil
	r.events = nil
	r.mu.Unlock()

	err := r.run(ctx)

	r.mu.Lock()
	r.running = false
	if err != nil {
		r.err = err
		if ctx.Err() == nil {
			r.phase = PhaseError
		} else {
			r.phase = PhaseStopped
		}
	} else {
		r.phase = PhaseStopped
	}
	r.mu.Unlock()
	return err
}

// StartAsync 后台执行会议（HTTP 模式），已在运行时返回错误。
func (r *Runner) StartAsync() error {
	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return fmt.Errorf("会议已在运行")
	}
	r.running = true
	r.phase = PhasePreparing
	r.since = time.Now()
	r.err = nil
	r.events = nil
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.mu.Unlock()

	go func() {
		err := r.run(ctx)
		r.mu.Lock()
		r.running = false
		r.cancel = nil
		if err != nil {
			r.err = err
			if ctx.Err() == nil {
				r.phase = PhaseError
			} else {
				r.phase = PhaseStopped
			}
		} else {
			r.phase = PhaseStopped
		}
		r.mu.Unlock()
	}()
	return nil
}

// Stop 取消后台运行。
func (r *Runner) Stop() {
	r.mu.Lock()
	cancel := r.cancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Status 返回当前状态快照（事件取最近 50 条）。
func (r *Runner) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := Status{
		URL:     r.url,
		Phase:   r.phase,
		Running: r.running,
	}
	if !r.since.IsZero() {
		st.Since = r.since.Format("15:04:05")
	}
	if r.err != nil {
		st.Error = r.err.Error()
	}
	n := len(r.events)
	start := 0
	if n > 50 {
		start = n - 50
	}
	st.Events = append([]Event(nil), r.events[start:]...)
	return st
}

// run 执行会议主流程。
func (r *Runner) run(ctx context.Context) error {
	cfg := r.cfg
	r.logf("准备浏览器客户端")
	mcpc := mcp.New(cfg.BrowserMCPURL, cfg.BrowserToken)

	pageURL := ""
	r.mu.Lock()
	pageURL = r.url
	r.mu.Unlock()

	if pageURL == "" {
		r.setPhase(PhasePreparing)
		r.logf("未指定会议网址，生成模拟参会人语音与测试会议页…")
		tc, err := tts.New(cfg.TTSAddr)
		if err != nil {
			r.failf("连接 TTS 失败: %v", err)
			return err
		}
		var urls []string
		pageURL, urls, err = speaker.Setup(ctx, cfg.SpeakerScript, "web/meeting.html", "out", mcpc, tc)
		tc.Close()
		if err != nil {
			r.failf("会议页准备失败: %v", err)
			return err
		}
		r.logf("会议页就绪: %s（模拟参会人 %d 段）", pageURL, len(urls))
	} else {
		r.logf("使用指定会议网址: %s", pageURL)
	}

	r.setPhase(PhaseJoining)
	r.logf("视觉入会中…")
	vis, err := browser.NewVisionClient(ctx, cfg)
	if err != nil {
		r.failf("视觉客户端初始化失败: %v", err)
		return err
	}
	agent := browser.NewAgent(mcpc, vis, cfg)
	if err := agent.JoinMeeting(ctx, pageURL); err != nil {
		r.failf("入会失败: %v", err)
		return err
	}
	r.logf("已加入会议")
	if _, err := mcpc.ScreenshotToFile(ctx, "joined.png"); err != nil {
		slog.Warn("save joined screenshot failed", "err", err)
	}

	if r.options.NoVoice {
		r.logf("--no-voice：仅入会，退出")
		return nil
	}

	r.setPhase(PhaseInMeeting)
	r.logf("语音闭环启动（会话 %s）", cfg.SessionID)
	fc, err := feino.New(cfg.FeinoAddr)
	if err != nil {
		r.failf("连接 feino 失败: %v", err)
		return err
	}
	defer fc.Close()
	ac, err := asr.New(cfg.ASRAddr)
	if err != nil {
		r.failf("连接 ASR 失败: %v", err)
		return err
	}
	defer ac.Close()
	tc, err := tts.New(cfg.TTSAddr)
	if err != nil {
		r.failf("连接 TTS 失败: %v", err)
		return err
	}
	defer tc.Close()

	loop := voice.NewLoop(mcpc, ac, fc, tc, cfg, r.options.DryRun)
	if err := loop.Run(ctx); err != nil {
		if ctx.Err() != nil {
			r.logf("语音闭环已停止")
			return nil
		}
		r.failf("语音闭环异常: %v", err)
		return err
	}
	r.logf("语音闭环结束")
	return nil
}

// logf 记录事件。
func (r *Runner) logf(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	slog.Info(text)
	r.mu.Lock()
	r.events = append(r.events, Event{Ts: time.Now(), Text: text})
	if len(r.events) > maxEvents {
		r.events = r.events[len(r.events)-maxEvents:]
	}
	r.mu.Unlock()
}

// failf 记录失败事件（错误阶段由调用方设置）。
func (r *Runner) failf(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	slog.Error(text)
	r.mu.Lock()
	r.events = append(r.events, Event{Ts: time.Now(), Text: "ERROR: " + text})
	if len(r.events) > maxEvents {
		r.events = r.events[len(r.events)-maxEvents:]
	}
	r.mu.Unlock()
}

func (r *Runner) setPhase(p Phase) {
	r.mu.Lock()
	r.phase = p
	r.mu.Unlock()
}
