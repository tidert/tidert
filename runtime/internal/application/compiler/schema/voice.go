package schema

type VoiceBlock struct {
	Engine            string `yaml:"engine,omitempty" json:"engine,omitempty"`
	Language          string `yaml:"language,omitempty" json:"language,omitempty"`
	Voice             string `yaml:"voice,omitempty" json:"voice,omitempty"`
	STTModel          string `yaml:"stt_model,omitempty" json:"stt_model,omitempty"`
	TTSModel          string `yaml:"tts_model,omitempty" json:"tts_model,omitempty"`
	RealtimeModel     string `yaml:"realtime_model,omitempty" json:"realtime_model,omitempty"`
	TurnDetection     string `yaml:"turn_detection,omitempty" json:"turn_detection,omitempty"`
	Eagerness         string `yaml:"eagerness,omitempty" json:"eagerness,omitempty"`
	SilenceMs         int    `yaml:"silence_ms,omitempty" json:"silence_ms,omitempty"`
	CacheOpening      *bool  `yaml:"cache_opening,omitempty" json:"cache_opening,omitempty"`
	NoiseReduction    string `yaml:"noise_reduction,omitempty" json:"noise_reduction,omitempty"`
	HistoryMessages   *int   `yaml:"history_messages,omitempty" json:"history_messages,omitempty"`
	CanHangUp         *bool  `yaml:"can_hang_up,omitempty" json:"can_hang_up,omitempty"`
	HoldMessage       string `yaml:"hold_message,omitempty" json:"hold_message,omitempty"`
	ToolWaitSeconds   int    `yaml:"tool_wait_seconds,omitempty" json:"tool_wait_seconds,omitempty"`
	ContextTokens     *int   `yaml:"context_tokens,omitempty" json:"context_tokens,omitempty"`
	Transcription     string `yaml:"transcription_model,omitempty" json:"transcription_model,omitempty"`
	TranscriptionHint string `yaml:"transcription_prompt,omitempty" json:"transcription_prompt,omitempty"`
	ClosingMessage    string `yaml:"closing_message,omitempty" json:"closing_message,omitempty"`
	DiscloseAI        *bool  `yaml:"disclose_ai,omitempty" json:"disclose_ai,omitempty"`
	Disclosure        string `yaml:"disclosure,omitempty" json:"disclosure,omitempty"`
	RecordAudio       bool   `yaml:"record_audio,omitempty" json:"record_audio,omitempty"`
	RecordingNotice   string `yaml:"recording_notice,omitempty" json:"recording_notice,omitempty"`
}

var (
	VoiceEngines         = []string{"pipeline", "realtime"}
	VoiceTurnDetections  = []string{"semantic", "server", "local"}
	VoiceEagerness       = []string{"low", "medium", "high", "auto"}
	VoiceNoiseReductions = []string{"near_field", "far_field", "off"}
)

const (
	VoiceSilenceMinMs   = 100
	VoiceSilenceMaxMs   = 3000
	VoiceHistoryDefault = 40
	VoiceHistoryMax     = 200
)

const (
	VoiceContextDefault = 16000
	VoiceContextMin     = 2000
	VoiceContextMax     = 100000
)

func (v *VoiceBlock) ContextLimit() int {
	if v == nil || v.ContextTokens == nil {
		return VoiceContextDefault
	}
	return *v.ContextTokens
}

func (v *VoiceBlock) DisclosesAI() bool { return v == nil || v.DiscloseAI == nil || *v.DiscloseAI }

func (v *VoiceBlock) HangsUp() bool { return v == nil || v.CanHangUp == nil || *v.CanHangUp }

func (v *VoiceBlock) HistoryLimit() int {
	if v == nil || v.HistoryMessages == nil {
		return VoiceHistoryDefault
	}
	return *v.HistoryMessages
}

func (v *VoiceBlock) OpeningCached() bool {
	return v == nil || v.CacheOpening == nil || *v.CacheOpening
}
