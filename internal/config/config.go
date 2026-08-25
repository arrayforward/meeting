package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	BrowserMCPURL string
	BrowserToken  string // JWT 内容（BROWSER_MCP_TOKEN 或从 BROWSER_MCP_TOKEN_FILE 读取）

	ASRAddr   string
	TTSAddr   string
	FeinoAddr string

	VisionBaseURL  string
	VisionAPIKey   string
	VisionModel    string
	VisionMaxSteps int
	VisionMinIntervalMs int // 视觉循环每轮最小间隔（截图频率）

	SessionID string

	RecordSeconds     float64
	IdleRecordGapMs   int
	MinSpeakIntervalS float64

	SpeakerScript string

	HTTPTimeout  time.Duration // 预留，当前未使用（mcp 客户端硬编码 120s）
	FeinoTimeout time.Duration // 预留，当前未使用（gRPC 调用各自带 ctx 超时）
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envFloat(key string, def float64) float64 {
	if v := os.Getenv(key); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
			return f
		}
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

// Load 读取编排器配置（与 feino 相同风格：环境变量优先）。
func Load() *Config {
	token := strings.TrimSpace(os.Getenv("BROWSER_MCP_TOKEN"))
	if token == "" {
		if f := os.Getenv("BROWSER_MCP_TOKEN_FILE"); f != "" {
			if b, err := os.ReadFile(f); err == nil {
				token = strings.TrimSpace(string(b))
			}
		}
	}
	return &Config{
		BrowserMCPURL: env("BROWSER_MCP_URL", "http://127.0.0.1:8765"),
		BrowserToken:  token,

		ASRAddr:   env("ASR_ADDR", "127.0.0.1:50051"),
		TTSAddr:   env("TTS_ADDR", "127.0.0.1:50061"),
		FeinoAddr: env("FEINO_ADDR", "127.0.0.1:50052"),

		VisionBaseURL:     env("VISION_BASE_URL", "https://api.minimaxi.com/v1"),
		VisionAPIKey:      os.Getenv("VISION_API_KEY"),
		VisionModel:       env("VISION_MODEL", "MiniMax-M3"),
		VisionMaxSteps:    envInt("VISION_MAX_STEPS", 12),
		VisionMinIntervalMs: envInt("VISION_MIN_INTERVAL_MS", 3000),

		SessionID: env("SESSION_ID", "meeting:test1"),

		RecordSeconds:     envFloat("RECORD_SECONDS", 4.0),
		IdleRecordGapMs:   envInt("IDLE_RECORD_GAP_MS", 800),
		MinSpeakIntervalS: envFloat("MIN_SPEAK_INTERVAL_S", 6.0),

		SpeakerScript: env("SPEAKER_SCRIPT", "scripts/speaker.json"),

		HTTPTimeout: 30 * time.Second,
		FeinoTimeout: 20 * time.Second,
	}
}
