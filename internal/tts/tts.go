// Package tts 封装 vit/tts 的 tts gRPC 服务（SynthesizeStream → 16kHz PCM）。
package tts

import (
	"context"
	"io"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"meeting/gen/ttsv1"
)

type Client struct {
	conn *grpc.ClientConn
	stub ttsv1.TTSClient
}

func New(addr string) (*Client, error) {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	return &Client{conn: conn, stub: ttsv1.NewTTSClient(conn)}, nil
}

func (c *Client) Close() error { return c.conn.Close() }

// Synthesize 合成文本，返回 16kHz mono s16le 裸 PCM（本地后端）。
func (c *Client) Synthesize(ctx context.Context, text string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()

	stream, err := c.stub.SynthesizeStream(ctx, &ttsv1.SynthesizeRequest{
		Text:    text,
		Backend: ttsv1.Backend_BACKEND_LOCAL,
		Audio: &ttsv1.AudioSetting{
			SampleRate: 16000,
			Format:     ttsv1.AudioFormat_PCM,
			Channel:    1,
		},
	})
	if err != nil {
		return nil, err
	}

	var out []byte
	for {
		resp, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		out = append(out, resp.GetAudio()...)
		if resp.GetIsFinal() {
			break
		}
	}
	return out, nil
}
