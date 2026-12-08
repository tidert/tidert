package flow

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/decide"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

var decideClient = decide.Default

func (r *Runner) execDecide(ctx context.Context, node schema.FlowNode, fc *fctx, in runInput) execResult {
	fields := map[string]any{"decided": false}
	record := func() execResult {
		out, _ := json.Marshal(fields)
		fc.nodes[node.ID] = nodeResult{Output: string(out), Text: fc.lastText(), Fields: fields}
		fc.promoted = fields
		fc.lastID = node.ID
		return execResult{status: "completed", text: string(out)}
	}
	state := strings.TrimSpace(fc.interpolate(stringParam(node.Params, "state")))
	if state == "" {
		state = strings.TrimSpace(fc.lastText())
	}
	var questions map[string]decide.Question
	if raw, err := json.Marshal(node.Params["questions"]); err == nil {
		_ = json.Unmarshal(raw, &questions)
	}
	for name, q := range questions {
		q.Instructions = fc.interpolate(q.Instructions)
		questions[name] = q
	}
	if state == "" || len(questions) == 0 {
		fields["decide_error"] = "nothing to decide: state or questions missing"
		return record()
	}
	res, err := decideClient().Decide(llm.WithUserJWT(ctx, in.userJWT), stringParam(node.Params, "model"), state, questions)
	if err != nil {
		fields["decide_error"] = err.Error()
		return record()
	}
	fields["decided"] = true
	answers := map[string]any{}
	for name, a := range res.Answers {
		answers[name] = map[string]any(a)
		if v, ok := a[typeOf(a, questions[name].Type)]; ok {
			fields[name] = v
		}
		if c, ok := a["confidence"]; ok {
			fields[name+"_confidence"] = c
		}
	}
	fields["answers"] = answers
	return record()
}

func typeOf(a decide.Answer, declared string) string {
	if t, _ := a["type"].(string); t != "" {
		return t
	}
	return declared
}
