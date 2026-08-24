// Package asr 封装 vit/asr 的 asr.v1 gRPC 服务（RecognizeOnce）。
package asr

import (
	"context"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"meeting/gen/asrv1"
)

type Client struct {
	conn *grpc.ClientConn
	stub asrv1.ASRClient
}

// New 建立与 ASR 服务的连接（insecure）。
func New(addr string) (*Client, error) {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	return &Client{conn: conn, stub: asrv1.NewASRClient(conn)}, nil
}

func (c *Client) Close() error { return c.conn.Close() }

// RecognizeOnce 一次性识别一段裸 PCM（16kHz mono s16le），返回全文。
// 静音/无语音时 fullText 可能为空，不视为错误。
func (c *Client) RecognizeOnce(ctx context.Context, pcm []byte) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	resp, err := c.stub.RecognizeOnce(ctx, &asrv1.AudioRequest{
		Payload: &asrv1.AudioRequest_Audio{
			Audio: &asrv1.AudioChunk{Audio: pcm},
		},
	})
	if err != nil {
		return "", err
	}
	if !resp.GetSuccess() {
		return "", nil
	}
	return resp.GetFullText(), nil
}
