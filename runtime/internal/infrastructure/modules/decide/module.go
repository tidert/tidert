package decide

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	decidesvc "github.com/fluxrt/fluxrt/runtime/internal/application/decide"
	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

type Config struct {
	Model string `json:"model" yaml:"model" description:"Decision model alias on the gateway; empty uses the server default."`
}

type Module struct {
	module.Base
	cfg Config
}

func init() {
	module.MustRegister(func() domainmodule.Module { return New() })
}

func New() *Module {
	m := &Module{}
	m.Base = module.Base{
		ID:          "decide",
		Version:     "1.0.0",
		Description: "Fast, cheap, calibrated decisions: classify, check or score a text or a record with typed questions, and get probabilities back instead of prose.",
		SupportedPlatforms: []domainmodule.Platform{
			domainmodule.PlatformLinux, domainmodule.PlatformMacOS, domainmodule.PlatformWindows,
		},
		ConfigSchema: module.SchemaFromType(&Config{}),
	}
	m.RegisterTool(module.Tool{
		Name: "evaluate",
		Description: "Answer typed questions about a state (an e-mail, a message, a task, a record) with a fast decision model. " +
			"Use it to triage, route or check before doing heavier work. Question types: noul (yes/no, returns a probability), " +
			"choice (pick one option, criteria maps each option id to its meaning), score (a number on a scale described in criteria). " +
			"Example questions: {\"kind\":{\"type\":\"choice\",\"instructions\":\"What is this e-mail?\",\"criteria\":{\"client\":\"a customer request\",\"supplier\":\"from a supplier\",\"invoice\":\"an invoice or payment\",\"complaint\":\"a complaint\",\"newsletter\":\"marketing or automatic notification\"}},\"urgent\":{\"type\":\"noul\",\"instructions\":\"Is it urgent?\"}}.",
		Params: []tool.ParamSpec{
			{Name: "state", Type: "string", Description: "What to evaluate: the text, or a JSON object as a string.", Required: true},
			{Name: "questions", Type: "object", Description: "Named typed questions: {name: {type: noul|choice|score, instructions, criteria}}.", Required: true},
			{Name: "model", Type: "string", Description: "Optional decision model alias; leave empty for the default."},
		},
		RiskLevel: tool.RiskLow,
		Tags:      []string{"decide", "classify", "triage"},
		Handler:   m.evaluate,
	})
	return m
}

func (m *Module) Init(_ context.Context, cfg map[string]any) error {
	if cfg == nil {
		return nil
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, &m.cfg)
}

func (m *Module) evaluate(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p struct {
		State     json.RawMessage               `json:"state"`
		Questions map[string]decidesvc.Question `json:"questions"`
		Model     string                        `json:"model"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return tool.Result{Success: false, Error: "invalid parameters: " + err.Error()}, nil
	}
	var state any
	if len(p.State) > 0 {
		var s string
		if json.Unmarshal(p.State, &s) == nil {
			state = strings.TrimSpace(s)
		} else {
			state = p.State
		}
	}
	model := strings.TrimSpace(p.Model)
	if model == "" {
		model = m.cfg.Model
	}
	res, err := decidesvc.Default().Decide(ctx, model, state, p.Questions)
	if err != nil {
		return tool.Result{Success: false, Error: err.Error()}, nil
	}
	return tool.Result{
		Success: true,
		Data:    map[string]any{"answers": res.Answers, "model": res.Model},
		Display: &tool.DisplayHint{Type: "json", Title: "Decision", Summary: fmt.Sprintf("%d answer(s)", len(res.Answers))},
	}, nil
}
