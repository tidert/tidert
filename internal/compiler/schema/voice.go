package schema

type VoiceBlock struct {
	Engine            string            `yaml:"engine,omitempty" json:"engine,omitempty"`
	Language          string            `yaml:"language,omitempty" json:"language,omitempty"`
	Voice             string            `yaml:"voice,omitempty" json:"voice,omitempty"`
	STTModel          string            `yaml:"stt_model,omitempty" json:"stt_model,omitempty"`
	TTSModel          string            `yaml:"tts_model,omitempty" json:"tts_model,omitempty"`
	RealtimeModel     string            `yaml:"realtime_model,omitempty" json:"realtime_model,omitempty"`
	TurnDetection     string            `yaml:"turn_detection,omitempty" json:"turn_detection,omitempty"`
	Eagerness         string            `yaml:"eagerness,omitempty" json:"eagerness,omitempty"`
	SilenceMs         int               `yaml:"silence_ms,omitempty" json:"silence_ms,omitempty"`
	CacheOpening      *bool             `yaml:"cache_opening,omitempty" json:"cache_opening,omitempty"`
	NoiseReduction    string            `yaml:"noise_reduction,omitempty" json:"noise_reduction,omitempty"`
	HistoryMessages   *int              `yaml:"history_messages,omitempty" json:"history_messages,omitempty"`
	RecallCalls       *int              `yaml:"recall_calls,omitempty" json:"recall_calls,omitempty"`
	PersonalGreeting  *bool             `yaml:"personal_greeting,omitempty" json:"personal_greeting,omitempty"`
	CanHangUp         *bool             `yaml:"can_hang_up,omitempty" json:"can_hang_up,omitempty"`
	TransferTo        map[string]string `yaml:"transfer_to,omitempty" json:"transfer_to,omitempty"`
	HoldMessage       string            `yaml:"hold_message,omitempty" json:"hold_message,omitempty"`
	ToolWaitSeconds   int               `yaml:"tool_wait_seconds,omitempty" json:"tool_wait_seconds,omitempty"`
	ContextTokens     *int              `yaml:"context_tokens,omitempty" json:"context_tokens,omitempty"`
	Transcription     string            `yaml:"transcription_model,omitempty" json:"transcription_model,omitempty"`
	TranscriptionHint string            `yaml:"transcription_prompt,omitempty" json:"transcription_prompt,omitempty"`
	Instructions      string            `yaml:"instructions,omitempty" json:"instructions,omitempty"`
	Opening           string            `yaml:"opening,omitempty" json:"opening,omitempty"`
	Unavailable       string            `yaml:"unavailable,omitempty" json:"unavailable,omitempty"`
	ClosingMessage    string            `yaml:"closing_message,omitempty" json:"closing_message,omitempty"`
	DiscloseAI        *bool             `yaml:"disclose_ai,omitempty" json:"disclose_ai,omitempty"`
	Disclosure        string            `yaml:"disclosure,omitempty" json:"disclosure,omitempty"`
	RecordAudio       bool              `yaml:"record_audio,omitempty" json:"record_audio,omitempty"`
	RecordingNotice   string            `yaml:"recording_notice,omitempty" json:"recording_notice,omitempty"`
	CallerLabel       string            `yaml:"caller_label,omitempty" json:"caller_label,omitempty"`
	AgentLabel        string            `yaml:"agent_label,omitempty" json:"agent_label,omitempty"`
	AfterCall         *VoiceAfterCall   `yaml:"after_call,omitempty" json:"after_call,omitempty"`
	Record            *VoiceRecord      `yaml:"record,omitempty" json:"record,omitempty"`
}

type VoiceAfterCall struct {
	Action   string `yaml:"action,omitempty" json:"action,omitempty"`
	Title    string `yaml:"title,omitempty" json:"title,omitempty"`
	Body     string `yaml:"body,omitempty" json:"body,omitempty"`
	Assignee string `yaml:"assignee,omitempty" json:"assignee,omitempty"`
	Board    string `yaml:"board,omitempty" json:"board,omitempty"`
}

type VoiceRecord struct {
	Board  string            `yaml:"board" json:"board"`
	Title  string            `yaml:"title,omitempty" json:"title,omitempty"`
	Fields map[string]string `yaml:"fields,omitempty" json:"fields,omitempty"`
}

var (
	VoiceEngines          = []string{"pipeline", "realtime"}
	VoiceTurnDetections   = []string{"semantic", "server", "local"}
	VoiceEagerness        = []string{"low", "medium", "high", "auto"}
	VoiceNoiseReductions  = []string{"near_field", "far_field", "off"}
	VoiceAfterCallActions = []string{"task", "notify", "none"}
	VoiceCallVariables    = []string{"caller", "number", "agent", "date", "time", "duration", "line", "transcript"}
)

const (
	VoiceSilenceMinMs   = 100
	VoiceSilenceMaxMs   = 3000
	VoiceHistoryDefault = 40
	VoiceHistoryMax     = 200
	VoiceRecallDefault  = 3
	VoiceRecallMax      = 20
)

func (v *VoiceBlock) RecallLimit() int {
	if v == nil || v.RecallCalls == nil {
		return VoiceRecallDefault
	}
	return *v.RecallCalls
}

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

func (v *VoiceBlock) GreetsKnownCallers() bool {
	return v == nil || v.PersonalGreeting == nil || *v.PersonalGreeting
}

func (v *VoiceBlock) HistoryLimit() int {
	if v == nil || v.HistoryMessages == nil {
		return VoiceHistoryDefault
	}
	return *v.HistoryMessages
}

func (v *VoiceBlock) OpeningCached() bool {
	return v == nil || v.CacheOpening == nil || *v.CacheOpening
}
