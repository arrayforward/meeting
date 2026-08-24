// Package httpapi 提供编排器的 REST API 与人工控制网页。
//   GET  /                  控制网页（人工输入会议网址、开始/停止会议）
//   GET  /api/status        运行状态
//   POST /api/meeting       {"url":"..."} 设置会议网址（空串=自动测试页）
//   POST /api/meeting/start 开始会议（后台运行，立即返回）
//   POST /api/meeting/stop  停止会议
package httpapi

import (
	"embed"
	"encoding/json"
	"net/http"

	"meeting/internal/meeting"
)

//go:embed control.html
var controlFS embed.FS

// New 构造 HTTP Handler。
func New(runner *meeting.Runner) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, runner.Status())
	})
	mux.HandleFunc("/api/meeting", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "POST required")
			return
		}
		var body struct {
			URL string `json:"url"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
			return
		}
		runner.SetURL(body.URL)
		writeJSON(w, http.StatusOK, map[string]string{"url": body.URL})
	})
	mux.HandleFunc("/api/meeting/start", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "POST required")
			return
		}
		if err := runner.StartAsync(); err != nil {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "started"})
	})
	mux.HandleFunc("/api/meeting/stop", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "POST required")
			return
		}
		runner.Stop()
		writeJSON(w, http.StatusOK, map[string]string{"status": "stopping"})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		html, err := controlFS.ReadFile("control.html")
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(html)
	})
	return mux
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
