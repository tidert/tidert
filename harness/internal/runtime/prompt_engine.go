package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/tidert/tidert/runtime/pkg/harness/adapter"
	"github.com/tidert/tidert/runtime/pkg/harness/contextsvc"
	"github.com/tidert/tidert/runtime/pkg/harness/llm"
	"github.com/tidert/tidert/runtime/pkg/harness/schema"
	"github.com/tidert/tidert/runtime/pkg/harness/sessionstore"
)

type preparedPrompt struct {
	msgs    []llm.ChatMessage
	ledger  *promptLedger
	measure promptMeasure
	window  int
}

// toolsPiece measures the tools a request offers, one piece each: a tool found by a search adds its own size, and the
// tools already sent keep their known cost.
type toolsPiece struct {
	first  *llm.ToolSpec
	n      int
	pieces []promptPiece
}

func (t *toolsPiece) of(tools []llm.ToolSpec) []promptPiece {
	if len(tools) == 0 {
		return nil
	}
	if t.first == &tools[0] && t.n == len(tools) {
		return t.pieces
	}
	pieces := make([]promptPiece, 0, len(tools))
	var b strings.Builder
	for i := range tools {
		b.Reset()
		b.WriteString(tools[i].Name)
		b.WriteByte('\n')
		b.WriteString(tools[i].Description)
		b.WriteByte('\n')
		if raw, err := json.Marshal(tools[i].Parameters); err == nil {
			b.Write(raw)
		}
		b.WriteByte('\n')
		pieces = append(pieces, textPiece(b.String()))
	}
	t.first, t.n, t.pieces = &tools[0], len(tools), pieces
	return pieces
}

type promptInput struct {
	conv         *adapter.Converter
	systemPrompt string
	turnContext  string
	tools        []llm.ToolSpec
	toolsMemo    *toolsPiece
	guard        bool
	pol          autoCompactPolicy
	keep         *int
	pressure     *int
}

func (e *Engine) preparePrompt(ctx context.Context, in TurnInput, agent *schema.Agent, snap *sessionstore.SessionSnapshot, pi promptInput) (preparedPrompt, error) {
	brain := agent.Brain
	l := e.ledger(in.SessionID, brain.Model)
	var fixed []promptPiece
	for _, text := range []string{pi.systemPrompt, pi.turnContext} {
		if text != "" {
			fixed = append(fixed, textPiece(text))
		}
	}
	system := len(fixed)
	if pi.toolsMemo != nil {
		fixed = append(fixed, pi.toolsMemo.of(pi.tools)...)
	}
	l.remember(fixed, system, brain)

	view := e.storedRecalls(snap, e.viewMessages(*snap, brain, *pi.pressure))
	l.seed(*snap, view)
	m := l.measure(fixed, view)
	if pi.guard && e.guardContextPressure(ctx, in, agent, snap, pi.pol, pi.keep, pi.pressure, m.total(), l.window(0)) {
		view = e.storedRecalls(snap, e.viewMessages(*snap, brain, *pi.pressure))
		m = l.measure(fixed, view).noLargerThan(m)
	}

	window := l.window(e.resolvedModelWindow(*snap, brain))
	ceiling := l.ceiling(promptCeiling(window, brain))
	if pi.guard && ceiling > 0 && m.total() > ceiling && e.guardContextPressure(ctx, in, agent, snap, pi.pol, pi.keep, pi.pressure, m.total(), l.window(0)) {
		view = e.storedRecalls(snap, e.viewMessages(*snap, brain, *pi.pressure))
		m = l.measure(fixed, view)
	}
	if ceiling > 0 && m.total() > ceiling {
		fitCeiling := ceiling
		if e.Recall != nil || e.RecallBefore != nil {
			activeBytes, activeTok := activeRecallUsage(snap, view, l)
			_, tokRoom, _ := e.recallBudgets(ceiling, 0, activeBytes, activeTok)
			fitCeiling = ceiling - min(e.recallRoom(ceiling, 0), max(tokRoom, 0))
		}
		e.countLater(in.SessionID, brain.Provider, brain.Model, l, m.missing)
		before := m.total()
		fixedCost := 0
		for _, p := range fixed {
			fixedCost += l.costOf(p)
		}
		fr := fitView(view, l.costs(view), max(m.pieces(), before)-fitCeiling, m.frame)
		view = fr.msgs
		m = l.measure(fixed, view)
		e.Logger.Warn("runtime: the request was above the model's context limit and was fitted",
			slog.String("session_id", in.SessionID), slog.Int("tokens_before", before),
			slog.Int("tokens_after", m.total()), slog.Int("limit", ceiling),
			slog.Int("out_of_view", fr.dropped), slog.Int("shortened", fr.snipped),
			slog.Int("system_and_tools", fixedCost))
		if limit := promptCeiling(window, brain); limit > 0 && m.exact() && m.total() > limit {
			return preparedPrompt{}, fmt.Errorf("runtime: the request is too long for the model's context window: it needs %d tokens and the model accepts %d; the system prompt and tools alone take %d", m.total(), ceiling, fixedCost)
		}
	}
	if e.Recall != nil || e.RecallBefore != nil {
		activeBytes, activeTok := activeRecallUsage(snap, view, l)
		onToolTarget := false
		if idx := recallTarget(view, e.RecallOnTools); idx >= 0 {
			onToolTarget = view[idx].Role == "tool"
		}
		byteRoom, tokRoom, checkTok := e.recallBudgetsForTarget(ceiling, m.total(), activeBytes, activeTok, onToolTarget)
		if v, n := e.newRecallBounded(ctx, in, snap, view, byteRoom, tokRoom, checkTok, l); n > 0 {
			view = v
			m = l.measure(fixed, view)
		}
	}
	if !m.exact() {
		e.countLater(in.SessionID, brain.Provider, brain.Model, l, m.missing)
	}
	return preparedPrompt{
		msgs:    e.convertView(ctx, pi.conv, *snap, pi.systemPrompt, in.SessionID, brain, view),
		ledger:  l,
		measure: m,
		window:  window,
	}, nil
}

func activeRecallUsage(snap *sessionstore.SessionSnapshot, view []sessionstore.Message, l *promptLedger) (bytes int, tokens int) {
	if snap == nil || len(snap.Recalls) == 0 {
		return 0, 0
	}
	for i := range view {
		if view[i].Seq == 0 {
			continue
		}
		if r, ok := sessionstore.RecallFor(snap.Recalls, view[i].Seq); ok && r.Text != "" {
			bytes += len(r.Text)
			if l != nil {
				tokens += l.costOf(textPiece(r.Text))
			}
		}
	}
	return bytes, tokens
}

func (e *Engine) recallBudgets(ceiling, used, activeBytes, activeTokens int) (byteRoom int, tokenRoom int, checkTokens bool) {
	return e.recallBudgetsForTarget(ceiling, used, activeBytes, activeTokens, false)
}

func (e *Engine) recallBudgetsForTarget(ceiling, used, activeBytes, activeTokens int, onTool bool) (byteRoom int, tokenRoom int, checkTokens bool) {
	byteRoom = e.RecallMaxBytes
	totalMaxBytes := e.RecallTotalMaxBytes
	if totalMaxBytes <= 0 && e.RecallMaxBytes > 0 {
		totalMaxBytes = e.RecallMaxBytes * 2
	}
	if totalMaxBytes > 0 {
		effectiveCap := totalMaxBytes
		// Background tool_result recalls may use at most 60% of the cumulative pool,
		// reserving 40% exclusively so direct user questions always pull verbatim facts
		// from the very beginning of history (seq=1) even after dozens of tool calls.
		if onTool && e.RecallOnTools && totalMaxBytes >= 1000 {
			effectiveCap = totalMaxBytes * 6 / 10
		}
		remBytes := max(effectiveCap-activeBytes, 0)
		if byteRoom <= 0 || remBytes < byteRoom {
			byteRoom = remBytes
		}
	}
	if ceiling > 0 {
		checkTokens = true
		tokenRoom = max(ceiling-used, 0)
		if e.RecallShare > 0 {
			share := e.RecallShare
			if onTool && e.RecallOnTools {
				share = share * 0.6
			}
			shareCap := max(int(float64(ceiling)*share)-activeTokens, 0)
			if shareCap < tokenRoom {
				tokenRoom = shareCap
			}
		}
		if byteRoom <= 0 && totalMaxBytes <= 0 {
			byteRoom = tokenRoom * 6
		}
	}
	// Guarantee a surgical direct-user-question recall floor whenever free context headroom
	// remains below ceiling, so direct user questions never starve with outcome=no_room
	// after heavy prior turns while tool recalls stay strictly bounded by their 60% sub-cap.
	if !onTool && used > 0 && (ceiling <= 0 || ceiling-used >= 1024) {
		userByteFloor := 3600
		if e.RecallMaxBytes > 0 && e.RecallMaxBytes < userByteFloor {
			userByteFloor = e.RecallMaxBytes
		}
		if totalMaxBytes > 0 && totalMaxBytes < userByteFloor {
			userByteFloor = totalMaxBytes
		}
		if userByteFloor > 0 && byteRoom < userByteFloor {
			byteRoom = userByteFloor
		}
		if ceiling > 0 {
			userTokFloor := min((ceiling-used)/2, 900)
			if tokenRoom < userTokFloor {
				tokenRoom = userTokFloor
			}
		}
	}
	return byteRoom, tokenRoom, checkTokens
}

func (e *Engine) recallRoom(ceiling, used int) int {
	room := e.RecallMaxBytes
	if ceiling > 0 {
		if share := int(float64(ceiling) * e.RecallShare); e.RecallShare > 0 && (room <= 0 || share < room) {
			room = share
		}
		if left := ceiling - used; left < room {
			room = left
		}
	}
	return room
}

func promptCeiling(window int, brain schema.Brain) int {
	if window <= 0 {
		return 0
	}
	reserved := contextsvc.DefaultOutputReserved
	if brain.Context != nil && brain.Context.OutputReserved > 0 {
		reserved = brain.Context.OutputReserved
	}
	if window <= reserved {
		return window
	}
	return window - reserved
}

func (l *promptLedger) costOf(p promptPiece) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n, ok := l.count(p); ok {
		return l.weigh(n)
	}
	return l.uncounted(l.nearest(p.key, p.text()), p.key.size)
}

func (pp preparedPrompt) clampOutput(req *llm.ChatRequest) {
	if pp.window <= 0 || req.MaxTokens == nil {
		return
	}
	room := pp.window - pp.measure.total()
	if room > 0 && *req.MaxTokens > room {
		v := room
		req.MaxTokens = &v
	}
}
