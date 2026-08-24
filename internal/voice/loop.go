// Package voice 实现「听 → 识别 → 想 → 合成 → 说」语音闭环。
package voice

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"meeting/internal/audio"
	"meeting/internal/asr"
	"meeting/internal/config"
	"meeting/internal/feino"
	"meeting/internal/mcp"
	"meeting/internal/tts"
)

// minPCMBytes 是有效语音的下限（16kHz/16bit 单声道 ≈ 1s）。
const minPCMBytes = 32000

// MeetingPersona 覆盖 feino 默认情感陪伴人设的会议参会者设定。
var MeetingPersona = []string{
	"你在参加一场线上会议（会议名见上下文），你是参会的 AI 助手。",
	"回答要简洁、专业、口语化，一句话 20~40 字为宜，方便语音朗读。",
	"除非对方直接问你，否则不要重复对方的话。",
}

type Loop struct {
	mcp   *mcp.Client
	asr   *asr.Client
	feino *feino.Client
	tts   *tts.Client
	cfg   *config.Config

	dryRun    bool
	lastSpeak time.Time
}

func NewLoop(mcpc *mcp.Client, a *asr.Client, f *feino.Client, t *tts.Client, cfg *config.Config, dryRun bool) *Loop {
	return &Loop{mcp: mcpc, asr: a, feino: f, tts: t, cfg: cfg, dryRun: dryRun}
}

// Run 进入语音闭环，直到 ctx 取消或致命错误。管理 feino 会话生命周期。
func (l *Loop) Run(ctx context.Context) error {
	if _, err := l.feino.Control(ctx, "start_session", l.cfg.SessionID); err != nil {
		return fmt.Errorf("feino start_session: %w", err)
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := l.feino.Control(cctx, "end_session", l.cfg.SessionID); err != nil {
			slog.Warn("feino end_session failed", "err", err)
		}
	}()
	if err := l.feino.SetSystemMessages(ctx, l.cfg.SessionID, MeetingPersona); err != nil {
		slog.Warn("set meeting persona failed", "err", err)
	}

	slog.Info("voice loop started", "session_id", l.cfg.SessionID, "record_s", l.cfg.RecordSeconds, "dry_run", l.dryRun)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if err := l.oneTurn(ctx); err != nil {
			slog.Error("voice turn failed", "err", err)
		}
		time.Sleep(time.Duration(l.cfg.IdleRecordGapMs) * time.Millisecond)
	}
}

// oneTurn 单轮：听 → 识别 → 判空/节流 → 生成 → 合成 → 注入。
func (l *Loop) oneTurn(ctx context.Context) error {
	start := time.Now()

	rec, err := l.mcp.RecordAudio(ctx, l.cfg.RecordSeconds)
	if err != nil {
		return fmt.Errorf("record: %w", err)
	}
	wav, err := audio.DecodeBase64(rec.Base64)
	if err != nil {
		return fmt.Errorf("decode wav base64: %w", err)
	}
	pcm, err := audio.StripWAVHeader(wav)
	if err != nil {
		return fmt.Errorf("strip wav header: %w", err)
	}
	if len(pcm) < minPCMBytes {
		slog.Debug("skip: audio too short", "pcm_bytes", len(pcm))
		return nil
	}

	text, err := l.asr.RecognizeOnce(ctx, pcm)
	if err != nil {
		return fmt.Errorf("asr: %w", err)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		slog.Debug("skip: empty asr text")
		return nil
	}

	// 防抢话：距上次发言过近只记录不回复
	if time.Since(l.lastSpeak) < time.Duration(l.cfg.MinSpeakIntervalS*float64(time.Second)) && !l.lastSpeak.IsZero() {
		slog.Info("heard but throttled", "text", text)
		return nil
	}

	reply, err := l.feino.Answer(ctx, text, l.cfg.SessionID)
	if err != nil {
		return fmt.Errorf("feino answer: %w", err)
	}
	reply = strings.TrimSpace(reply)
	if reply == "" {
		slog.Warn("feino returned empty reply", "text", text)
		return nil
	}

	if l.dryRun {
		slog.Info("[dry-run] would speak", "heard", text, "reply", reply)
		l.lastSpeak = time.Now()
		return nil
	}

	pcmOut, err := l.tts.Synthesize(ctx, reply)
	if err != nil {
		return fmt.Errorf("tts: %w", err)
	}
	if len(pcmOut) == 0 {
		return fmt.Errorf("tts: empty audio for %q", reply)
	}

	if err := l.speakSegments(ctx, reply, pcmOut); err != nil {
		return err
	}
	l.lastSpeak = time.Now()

	slog.Info("[voice]",
		"rec_s", l.cfg.RecordSeconds,
		"pcm_bytes", len(pcm),
		"asr", text,
		"feino", reply,
		"tts_bytes", len(pcmOut),
		"turn_ms", time.Since(start).Milliseconds(),
	)
	return nil
}

// speakSegments 按句切分长回复，逐段注入（段间 300ms）。
func (l *Loop) speakSegments(ctx context.Context, reply string, pcm []byte) error {
	segs := splitSentences(reply)
	if len(segs) <= 1 {
		return l.mcp.InjectAudio(ctx, audio.PCMDataURL(pcm), true)
	}
	// 多句：按句子比例切分 PCM
	runes := []rune(reply)
	total := len(runes)
	offset := 0
	for i, seg := range segs {
		n := len([]rune(seg))
		end := offset + n
		if end > total {
			end = total
		}
		startByte, endByte := runeBytes(runes, offset, end, len(pcm))
		if startByte >= endByte {
			break
		}
		if err := l.mcp.InjectAudio(ctx, audio.PCMDataURL(pcm[startByte:endByte]), true); err != nil {
			return fmt.Errorf("inject segment %d: %w", i, err)
		}
		offset = end
		if i < len(segs)-1 {
			time.Sleep(300 * time.Millisecond)
		}
	}
	return nil
}

// splitSentences 按句读标点切分文本。
func splitSentences(s string) []string {
	var out []string
	var b strings.Builder
	for _, r := range s {
		b.WriteRune(r)
		if strings.ContainsRune("。！？!?\n", r) {
			if seg := strings.TrimSpace(b.String()); seg != "" {
				out = append(out, seg)
			}
			b.Reset()
		}
	}
	if seg := strings.TrimSpace(b.String()); seg != "" {
		out = append(out, seg)
	}
	return out
}

// runeBytes 把 rune 区间 [from,to) 映射到 PCM 字节区间。
func runeBytes(runes []rune, from, to, totalBytes int) (int, int) {
	if from >= to || to > len(runes) {
		return 0, 0
	}
	startByte := int(float64(from) / float64(len(runes)) * float64(totalBytes))
	endByte := int(float64(to) / float64(len(runes)) * float64(totalBytes))
	if startByte%2 != 0 {
		startByte--
	}
	if endByte%2 != 0 {
		endByte++
	}
	return startByte, endByte
}
