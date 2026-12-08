package decide

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

type Question struct {
	Type         string `json:"type"`
	Instructions string `json:"instructions"`
	Criteria     any    `json:"criteria,omitempty"`
}

type Answer map[string]any

type Result struct {
	Model   string            `json:"model"`
	Answers map[string]Answer `json:"answers"`
	Usage   struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

type Client struct {
	Base    string
	Model   string
	HTTP    *http.Client
	Timeout time.Duration

	breakerMu sync.Mutex
	failures  int
	openUntil time.Time
}

const (
	defaultTimeout   = 4 * time.Second
	breakerThreshold = 3
	breakerCooldown  = 60 * time.Second
)

var ErrUnavailable = errors.New("the decision model is temporarily unavailable; continue without it")

func (c *Client) allow() bool {
	c.breakerMu.Lock()
	defer c.breakerMu.Unlock()
	return time.Now().After(c.openUntil)
}

func (c *Client) record(ok bool) {
	c.breakerMu.Lock()
	defer c.breakerMu.Unlock()
	if ok {
		c.failures = 0
		return
	}
	c.failures++
	if c.failures >= breakerThreshold {
		c.openUntil = time.Now().Add(breakerCooldown)
		c.failures = 0
	}
}

var (
	mu      sync.RWMutex
	current *Client
)

var ErrNotConfigured = errors.New("decisions are not available on this server: no gateway configured")

func Configure(gatewayURL, model string, timeout time.Duration) {
	base := strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(gatewayURL), "/"), "/v1")
	mu.Lock()
	defer mu.Unlock()
	if base == "" {
		current = nil
		return
	}
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	current = &Client{Base: base, Model: strings.TrimSpace(model), HTTP: &http.Client{}, Timeout: timeout}
}

func Default() *Client {
	mu.RLock()
	defer mu.RUnlock()
	return current
}

var validTypes = map[string]bool{"noul": true, "choice": true, "score": true}

func Validate(questions map[string]Question) error {
	if len(questions) == 0 {
		return errors.New("at least one question is required")
	}
	for name, q := range questions {
		if strings.TrimSpace(name) == "" {
			return errors.New("every question needs a name")
		}
		if !validTypes[q.Type] {
			return fmt.Errorf("question %q: type must be noul (yes/no), choice or score", name)
		}
		if strings.TrimSpace(q.Instructions) == "" {
			return fmt.Errorf("question %q: instructions are required", name)
		}
		if q.Type == "choice" && q.Criteria == nil {
			return fmt.Errorf("question %q: a choice needs its options in criteria", name)
		}
	}
	return nil
}

func (c *Client) Decide(ctx context.Context, model string, state any, questions map[string]Question) (*Result, error) {
	if c == nil || c.Base == "" {
		return nil, ErrNotConfigured
	}
	if err := Validate(questions); err != nil {
		return nil, err
	}
	if state == nil || state == "" {
		return nil, errors.New("a state to evaluate is required")
	}
	if strings.TrimSpace(model) == "" {
		model = c.Model
	}
	if model == "" {
		return nil, errors.New("no decision model configured")
	}
	if !c.allow() {
		return nil, ErrUnavailable
	}
	out, err := c.call(ctx, model, state, questions)
	var ce *callerError
	if !errors.As(err, &ce) {
		c.record(err == nil)
	}
	return out, err
}

type callerError struct{ msg string }

func (e *callerError) Error() string { return e.msg }

func (c *Client) call(ctx context.Context, model string, state any, questions map[string]Question) (*Result, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	buf, err := json.Marshal(map[string]any{"model": model, "state": state, "questions": questions})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Base+"/v1/decisions", bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if jwt := llm.UserJWTFromContext(ctx); jwt != "" {
		req.Header.Set("Authorization", "Bearer "+jwt)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("decision request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		msg := fmt.Sprintf("decision model answered HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		if resp.StatusCode < 500 {
			return nil, &callerError{msg: msg}
		}
		return nil, errors.New(msg)
	}
	var out Result
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decision response unreadable: %w", err)
	}
	if len(out.Answers) == 0 {
		return nil, errors.New("the decision model returned no answers")
	}
	return &out, nil
}
