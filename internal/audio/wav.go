// Package audio 提供 PCM↔WAV 封装与 base64 工具。
package audio

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
)

const wavHeaderLen = 44

// StripWAVHeader 校验 WAV RIFF 头并剥离，返回裸 PCM（16kHz mono s16le）。
func StripWAVHeader(wav []byte) ([]byte, error) {
	if len(wav) < wavHeaderLen {
		return nil, fmt.Errorf("audio: wav too short (%d bytes)", len(wav))
	}
	if !bytes.Equal(wav[0:4], []byte("RIFF")) || !bytes.Equal(wav[8:12], []byte("WAVE")) {
		return nil, fmt.Errorf("audio: not a RIFF/WAVE file")
	}
	return wav[wavHeaderLen:], nil
}

// WrapPCM 给裸 PCM 补 RIFF/WAVE 头（16kHz mono s16le），返回完整 WAV。
func WrapPCM(pcm []byte) []byte {
	const sampleRate = 16000
	const channels = 1
	const bitsPerSample = 16
	dataSize := len(pcm)
	byteRate := sampleRate * channels * bitsPerSample / 8
	blockAlign := channels * bitsPerSample / 8

	buf := make([]byte, 0, wavHeaderLen+dataSize)
	buf = append(buf, []byte("RIFF")...)
	var tmp [4]byte
	binary.LittleEndian.PutUint32(tmp[:], uint32(36+dataSize))
	buf = append(buf, tmp[:]...)
	buf = append(buf, []byte("WAVEfmt ")...)
	binary.LittleEndian.PutUint32(tmp[:], 16)
	buf = append(buf, tmp[:]...)
	binary.LittleEndian.PutUint16(tmp[:2], 1) // PCM
	buf = append(buf, tmp[:2]...)
	binary.LittleEndian.PutUint16(tmp[:2], uint16(channels))
	buf = append(buf, tmp[:2]...)
	binary.LittleEndian.PutUint32(tmp[:], sampleRate)
	buf = append(buf, tmp[:]...)
	binary.LittleEndian.PutUint32(tmp[:], uint32(byteRate))
	buf = append(buf, tmp[:]...)
	binary.LittleEndian.PutUint16(tmp[:2], uint16(blockAlign))
	buf = append(buf, tmp[:2]...)
	binary.LittleEndian.PutUint16(tmp[:2], bitsPerSample)
	buf = append(buf, tmp[:2]...)
	buf = append(buf, []byte("data")...)
	binary.LittleEndian.PutUint32(tmp[:], uint32(dataSize))
	buf = append(buf, tmp[:]...)
	buf = append(buf, pcm...)
	return buf
}

// PCMDataURL 把 PCM 封装为 data:audio/wav;base64,... 注入媒体串。
func PCMDataURL(pcm []byte) string {
	return "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(WrapPCM(pcm))
}

// DecodeBase64 通用 base64 解码。
func DecodeBase64(s string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(s)
}
