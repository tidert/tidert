package tokenizer

import "time"

type CountRequest struct {
	Texts    []string      `json:"texts"`
	Provider string        `json:"provider,omitempty"`
	Model    string        `json:"model,omitempty"`
	Timeout  time.Duration `json:"timeout,omitempty"`
}

type CountResponse struct {
	Counts    []int `json:"counts"`
	Total     int   `json:"total"`
	ElapsedMs int64 `json:"elapsed_ms"`
}

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type CountConversationRequest struct {
	Model    string        `json:"model"`
	System   []string      `json:"system,omitempty"`
	Tools    []string      `json:"tools,omitempty"`
	Messages []ChatMessage `json:"messages,omitempty"`
	Timeout  time.Duration `json:"timeout,omitempty"`
}

type CountConversationResponse struct {
	Total     int   `json:"total"`
	OK        bool  `json:"ok"`
	ElapsedMs int64 `json:"elapsed_ms"`
}

type InfoRequest struct{}

type InfoResponse struct {
	ReadyAt int64 `json:"ready_at"`
}

const MaxBatchSize = 1024
