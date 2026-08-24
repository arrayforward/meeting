// Package mcp 实现 browser-mcp 的 streamable HTTP MCP JSON-RPC 客户端。
// 协议细节（与 browser-mcp src/mcp.cpp、server.cpp 对齐）：
//   POST /mcp, Bearer JWT；响应为 SSE（event: message / data: {...}）；
//   tools/call 的 result.content[0].text 是工具返回 JSON 的字符串形式。
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type Client struct {
	baseURL string
	token   string
	hc      *http.Client
	mu      sync.Mutex
	id      int64
}

func New(baseURL, token string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		hc:      &http.Client{Timeout: 120 * time.Second},
	}
}

type rpcResponse struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      int64       `json:"id"`
	Result  rpcResult   `json:"result"`
	Error   *rpcError   `json:"error,omitempty"`
}

type rpcResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Call 调用 tools/call。返回 result.content[0].text（工具结果的 JSON 字符串）。
// 注意：browser-mcp 把工具返回的 JSON 再序列化一次放进 text，
// 因此调用方需要再 json.Unmarshal 一次才能得到工具结果对象。
func (c *Client) Call(ctx context.Context, tool string, args map[string]any) (string, error) {
	c.mu.Lock()
	c.id++
	id := c.id
	c.mu.Unlock()

	reqBody, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params":  map[string]any{"name": tool, "arguments": args},
	})
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/mcp", strings.NewReader(string(reqBody)))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("mcp %s: http %d: %s", tool, resp.StatusCode, truncate(string(body), 300))
	}

	data := extractSSEData(string(body))
	if data == "" {
		return "", fmt.Errorf("mcp %s: empty SSE payload", tool)
	}
	var r rpcResponse
	if err := json.Unmarshal([]byte(data), &r); err != nil {
		return "", fmt.Errorf("mcp %s: decode response: %w: %s", tool, err, truncate(data, 300))
	}
	if r.Error != nil {
		return "", fmt.Errorf("mcp %s: rpc error %d: %s", tool, r.Error.Code, r.Error.Message)
	}
	if r.Result.IsError {
		msg := "mcp tool error"
		if len(r.Result.Content) > 0 {
			msg = r.Result.Content[0].Text
		}
		return "", fmt.Errorf("mcp %s: %s", tool, msg)
	}
	if len(r.Result.Content) == 0 {
		return "", fmt.Errorf("mcp %s: empty content", tool)
	}
	return r.Result.Content[0].Text, nil
}

// CallJSON 调用工具并把 text 解析为对象/数组。
func (c *Client) CallJSON(ctx context.Context, tool string, args map[string]any, out any) error {
	text, err := c.Call(ctx, tool, args)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(text), out)
}

// extractSSEData 从 SSE 响应体中取出最后一个 data: 负载。
func extractSSEData(body string) string {
	lines := strings.Split(body, "\n")
	var data string
	for _, line := range lines {
		if strings.HasPrefix(line, "data:") {
			data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		}
	}
	return data
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
