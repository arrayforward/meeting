// Package feino 封装 feino 的 mediator gRPC 服务（LlmService / BusinessService）。
package feino

import (
	"context"
	"encoding/json"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	agentv1 "feino/gen/agentv1"
)

type Client struct {
	conn *grpc.ClientConn
	llm  agentv1.LlmServiceClient
	biz  agentv1.BusinessServiceClient
}

func New(addr string) (*Client, error) {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	return &Client{conn: conn, llm: agentv1.NewLlmServiceClient(conn), biz: agentv1.NewBusinessServiceClient(conn)}, nil
}

func (c *Client) Close() error { return c.conn.Close() }

// Answer 调用 C 段完整答案生成。
func (c *Client) Answer(ctx context.Context, text, sessionID string) (string, error) {
	resp, err := c.llm.Generate(ctx, &agentv1.LlmRequest{
		Method:    "answer",
		Text:      text,
		SessionId: sessionID,
	})
	if err != nil {
		return "", err
	}
	return resp.GetText(), nil
}

// Control 发送业务控制命令（start_session / end_session / interrupt / clear_context）。
func (c *Client) Control(ctx context.Context, cmd, sessionID string) (string, error) {
	resp, err := c.biz.Control(ctx, &agentv1.ControlRequest{Cmd: cmd, SessionId: sessionID})
	if err != nil {
		return "", err
	}
	return resp.GetAck(), nil
}

// SetSystemMessages 通过 config_update 透传注入会话自定义系统消息（覆盖默认人设）。
func (c *Client) SetSystemMessages(ctx context.Context, sessionID string, messages []string) error {
	payload := map[string]any{
		"type": "config_update",
		"body": map[string]any{
			"llm_config": map[string]any{"system_messages": messages},
		},
	}
	cmd, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = c.Control(ctx, string(cmd), sessionID)
	return err
}
