package llm

import "time"

type AudioFrame struct {
	Data []byte
}

const (
	FrameAudio byte = 0x10
	FrameText  byte = 0x02
	FrameFinal byte = 0x03
	FrameDone  byte = 0x00
	FrameError byte = 0x01
)

func (f *AudioFrame) Kind() byte {
	if len(f.Data) == 0 {
		return FrameDone
	}
	return f.Data[0]
}

func (f *AudioFrame) Payload() []byte {
	if len(f.Data) <= 1 {
		return nil
	}
	return f.Data[1:]
}

func (f *AudioFrame) Text() string { return string(f.Payload()) }

func newFrame(kind byte, payload []byte) *AudioFrame {
	b := make([]byte, 1+len(payload))
	b[0] = kind
	copy(b[1:], payload)
	return &AudioFrame{Data: b}
}

func AudioBytesFrame(audio []byte) *AudioFrame { return newFrame(FrameAudio, audio) }
func TextFrame(s string) *AudioFrame           { return newFrame(FrameText, []byte(s)) }
func FinalFrame(s string) *AudioFrame          { return newFrame(FrameFinal, []byte(s)) }
func ErrorFrame(msg string) *AudioFrame        { return newFrame(FrameError, []byte(msg)) }
func DoneFrame() *AudioFrame                   { return &AudioFrame{Data: []byte{FrameDone}} }

type SpeechRequest struct {
	Provider      string        `json:"provider,omitempty"`
	Model         string        `json:"model"`
	Text          string        `json:"text"`
	Voice         string        `json:"voice,omitempty"`
	Format        string        `json:"format,omitempty"`
	Speed         *float64      `json:"speed,omitempty"`
	Instructions  string        `json:"instructions,omitempty"`
	BYOK          bool          `json:"byok,omitempty"`
	APIKey        string        `json:"api_key,omitempty"`
	UserJWT       string        `json:"user_jwt,omitempty"`
	BaseURL       string        `json:"base_url,omitempty"`
	Timeout       time.Duration `json:"timeout,omitempty"`
	AppID         string        `json:"app_id,omitempty"`
	SessionID     string        `json:"session_id,omitempty"`
	UserID        string        `json:"user_id,omitempty"`
	AgentID       string        `json:"agent_id,omitempty"`
	CorrelationID string        `json:"correlation_id,omitempty"`
}

type TranscribeRequest struct {
	Provider      string        `json:"provider,omitempty"`
	Model         string        `json:"model"`
	Audio         []byte        `json:"audio,omitempty"`
	Format        string        `json:"format,omitempty"`
	Language      string        `json:"language,omitempty"`
	BYOK          bool          `json:"byok,omitempty"`
	APIKey        string        `json:"api_key,omitempty"`
	UserJWT       string        `json:"user_jwt,omitempty"`
	BaseURL       string        `json:"base_url,omitempty"`
	Timeout       time.Duration `json:"timeout,omitempty"`
	AppID         string        `json:"app_id,omitempty"`
	SessionID     string        `json:"session_id,omitempty"`
	UserID        string        `json:"user_id,omitempty"`
	AgentID       string        `json:"agent_id,omitempty"`
	CorrelationID string        `json:"correlation_id,omitempty"`
}
