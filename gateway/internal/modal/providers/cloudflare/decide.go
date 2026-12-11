package cloudflare

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/tidert/tidert/gateway/internal/modal"
)

func (p *Provider) Decide(ctx context.Context, model, apiKey string, req modal.DecideRequest) (*modal.DecideResponse, error) {
	if len(req.State) == 0 || len(req.Questions) == 0 {
		return nil, fmt.Errorf("cloudflare: a decision needs a state and questions")
	}
	var (
		raw []byte
		err error
	)
	if strings.HasPrefix(model, "@cf/") {
		body := map[string]any{"model": path.Base(model), "state": req.State, "questions": req.Questions}
		if len(req.Images) > 0 {
			body["images"] = req.Images
		}
		raw, _, err = p.run(ctx, req.BaseURL, model, apiKey, body)
	} else {
		input := map[string]json.RawMessage{"state": req.State, "questions": req.Questions}
		if len(req.Images) > 0 {
			input["images"] = req.Images
		}
		raw, _, err = p.run(ctx, req.BaseURL, "", apiKey, map[string]any{"model": model, "input": input})
	}
	if err != nil {
		return nil, err
	}
	var res struct {
		Model   string          `json:"model"`
		Answers json.RawMessage `json:"answers"`
		Usage   struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := decodeEnvelope(raw, &res); err != nil {
		return nil, err
	}
	if len(res.Answers) == 0 {
		return nil, fmt.Errorf("cloudflare: decision returned no answers")
	}
	return &modal.DecideResponse{Model: res.Model, Answers: res.Answers, InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens}, nil
}
