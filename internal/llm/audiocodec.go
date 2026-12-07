package llm

import (
	"github.com/bytedance/sonic"

	"google.golang.org/grpc/encoding"
)

const AudioCodecName = "fluxrt.audio"

type audioCodec struct{}

func (audioCodec) Marshal(v any) ([]byte, error) {
	if f, ok := v.(*AudioFrame); ok {
		return f.Data, nil
	}
	return sonic.Marshal(v)
}

func (audioCodec) Unmarshal(data []byte, v any) error {
	if f, ok := v.(*AudioFrame); ok {
		f.Data = append([]byte(nil), data...)
		return nil
	}
	return sonic.Unmarshal(data, v)
}

func (audioCodec) Name() string { return AudioCodecName }

func init() { encoding.RegisterCodec(audioCodec{}) }
