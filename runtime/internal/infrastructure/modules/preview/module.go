package preview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

var (
	ErrNoPreview = errors.New("no live preview for this session")
	ErrBusy      = errors.New("preview is already handling other commands")
)

var shared = NewStore()

func Shared() *Store { return shared }

type Module struct {
	module.Base
	seq atomic.Uint64
}

func New() *Module {
	m := &Module{}
	m.Base = module.Base{
		ID:          "preview",
		Version:     "2.0.0",
		Description: "See and drive the running app in the preview pane.",
		SupportedPlatforms: []domainmodule.Platform{
			domainmodule.PlatformLinux,
			domainmodule.PlatformMacOS,
			domainmodule.PlatformWindows,
		},
	}

	m.RegisterTool(module.Tool{
		Name: "inspect",
		Description: "Look at your app actually RUNNING in the user's preview, and optionally interact with it first. " +
			"A successful build only proves the code compiles; this proves the app works. Use it after building, whenever the user says something is broken, and to test a flow end to end. " +
			"Returns whether the page rendered or came up blank, the route on screen, the runtime failures it hit (crashes, rejected promises, console errors, with file and line), the network calls it made (`requests`: method, URL, status, ok, timing, and the JSON/text response body — bounded — so you can see EXACTLY what an API returned, not just guess; failures are also listed under `failed_requests`), whatever the code printed with console.log, the screen size in use, the visible text, and the elements you can act on, each with a `ref`. " +
			"To TEST a flow, pass `actions`: they run in order against the live page and the resulting state comes back, so acting and checking are one call — navigate to /signup, type an email, click Submit, and read whether the confirmation appeared. " +
			"Refs come from the elements of the LAST inspect and only hold until the page re-renders. Inside a sequence — type, then click — target by `match` (the visible label) rather than by ref, otherwise the second action fails on an element that no longer exists. Runtime errors are cleared once reported, so each call returns what happened since you last looked. " +
			"For layout taste (positions, overlaps, visual polish), also call `preview.snapshot` — inspect alone does not see canvas/PDF pixels.",
		Params: []tool.ParamSpec{
			{
				Name: "actions",
				Type: "array",
				Description: "Interactions to run on the live page before reading it back, in order. Each is an object: " +
					"{do:\"navigate\", url:\"/signup\"} to go to a route of the app; " +
					"{do:\"click\", ref:\"e12\"} to click an element, or {do:\"click\", match:\"S'inscrire\"} to click it by its visible label — prefer `match` in a sequence, because a ref stops resolving the moment the page re-renders; " +
					"{do:\"type\", ref:\"e7\", text:\"a@b.com\"} to fill a field (fires the events React and Vue forms listen for); " +
					"{do:\"press\", key:\"enter\"} to press a key, which submits a form far more reliably than clicking its button; " +
					"{do:\"hover\", ref:\"e3\"} to open a menu that appears on mouse-over; " +
					"{do:\"check\", ref:\"e9\"} for a checkbox or a radio — use this rather than click, it ticks the box and fires the events forms listen for; " +
					"{do:\"select\", ref:\"e4\", text:\"France\"} to choose in a dropdown by its visible label; " +
					"{do:\"scroll\", text:\"bottom\"} or {do:\"scroll\", ref:\"e20\"} to reach what is below the fold; " +
					"{do:\"viewport\", text:\"mobile\"} to switch the preview to a phone, tablet or desktop width — the only way to actually verify the app is usable on a phone; " +
					"{do:\"wait_for\", text:\"Merci\"} to wait until some text appears (up to 8s), which is far more reliable than guessing a delay; " +
					"{do:\"detail\", ref:\"e12\"} when an element is on screen but does not behave — you get its attributes, its computed styles, whether it is disabled, and whether something else is sitting on top of it; " +
					"{do:\"wait\", ms:800} to let an animation or a fetch settle; " +
					"{do:\"app_action\", name:\"connect\", args:{…}} to invoke a semantic action the app exposes for you beyond click/type — an app that mounts the runtime's SDK registers these, so e.g. a diagram editor lets you connect two shapes or tidy the layout in one call, and the resulting state comes back. " +
					"For canvas / drawing / drag-and-drop apps (excalidraw, sliders, kanban) there are no DOM elements to target by ref, so act by PIXELS: {do:\"click\", x:420, y:300} clicks a point; {do:\"drag\", x:120, y:200, x2:480, y2:360} drags between two points, or {do:\"drag\", ref:\"e5\", to_match:\"Done\"} drags one element onto another. Read coordinates from the snapshot image. " +
					"Elements inside Web Components (shadow DOM) are now scanned and targetable like any other. " +
					"You can also target any element by its `data-agent` handle with `match` (e.g. {do:\"click\", match:\"node:researcher\"}) when the app labels it for you. " +
					"Omit it entirely to just look without touching anything.",
			},
			{
				Name:        "full",
				Type:        "boolean",
				Description: "Return everything: every element, the whole page text. Off by default — an unchanged screen answers with a note instead of the payload you already have, and a busy page shows the elements you are most likely to act on rather than all of them. Set it when you genuinely need the rest.",
				Default:     false,
			},
			{
				Name:        "text",
				Type:        "boolean",
				Description: "Include the page's visible text (default true). Set false when you only need the elements and the errors.",
				Default:     true,
			},
		},
		RiskLevel: tool.RiskLow,
		Tags:      []string{"preview", "test", "debug"},
		Aliases:   []string{"inspect preview", "check app", "tester l'application"},
		CLILabel:  "Inspect preview",
		Handler:   m.inspect,
	})
	m.registerSnapshot()

	return m
}

type inspectParams struct {
	Actions []actionParam `json:"actions"`
	Text    *bool         `json:"text"`
	Full    bool          `json:"full"`
}

type actionParam struct {
	Do    string         `json:"do"`
	Ref   string         `json:"ref"`
	Match string         `json:"match"`
	Role  string         `json:"role"`
	Text  string         `json:"text"`
	Key   string         `json:"key"`
	URL   string         `json:"url"`
	MS    int            `json:"ms"`
	Name  string         `json:"name"`
	Args  map[string]any `json:"args"`
	// Coordinate + drag targeting (canvas / rich apps): X,Y is a pixel point for
	// click/drag start; X2,Y2 the drag end; ToRef/ToMatch a drag target element.
	X       int    `json:"x"`
	Y       int    `json:"y"`
	X2      int    `json:"x2"`
	Y2      int    `json:"y2"`
	ToRef   string `json:"to_ref"`
	ToMatch string `json:"to_match"`
}

func (m *Module) inspect(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p inspectParams
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return tool.Result{Success: false, Error: "invalid parameters: " + err.Error()}, nil
		}
	}

	id, ok := tool.IdentityFromContext(ctx)
	if !ok || id.AppID == "" || id.SessionID == "" {
		return tool.Result{Success: false, Error: "preview is only available inside a session"}, nil
	}
	app, session := id.AppID, id.SessionID

	if fn := backgroundSession.Load(); fn != nil && (*fn)(app, session) && !shared.Live(app, session) {
		return tool.Result{
			Success: false,
			Error:   "Nobody has this preview open: you are working in the background (a task or a channel). Look at your result with preview.snapshot instead; it renders the built site without a pane.",
		}, nil
	}

	// Sight Loop often fires on tool_end right after npm run build, before the
	// iframe has loaded the agent shim. Wait briefly for a live preview instead
	// of failing immediately with "No preview is running".
	if !waitForPreviewLive(ctx, app, session, 12*time.Second) {
		return tool.Result{
			Success: false,
			Error:   "No preview is running for this session. Build the app first, and make sure the Preview pane is open.",
		}, nil
	}

	snap, err := m.run(ctx, app, session, p.Actions)
	if err != nil {
		switch {
		case errors.Is(err, ErrNoPreview):
			return tool.Result{
				Success: false,
				Error:   "The preview did not respond — it is closed, still loading, or crashed on load. Run inspect with no actions to read the errors.",
			}, nil
		case errors.Is(err, ErrBusy):
			return tool.Result{Success: false, Error: ErrBusy.Error()}, nil
		default:
			return tool.Result{Success: false, Error: err.Error()}, nil
		}
	}

	fp := fingerprint(snap)
	unchanged := shared.SwapSent(app, session, fp) == fp
	wantText := p.Text == nil || *p.Text
	summary := summarize(snap)
	shown, note := present(snap, unchanged, p.Full, wantText)
	shared.ClearErrors(app, session)

	meta := map[string]any{"summary": summary, "errors": len(shown.Errors)}
	if note != "" {
		meta["note"] = note
	}
	return tool.Result{Success: true, Data: shown, Metadata: meta}, nil
}

var backgroundSession atomic.Pointer[func(app, session string) bool]

// SetBackgroundSession tells the preview which sessions run with nobody watching
// (task and channel member sessions), so inspect answers at once instead of
// waiting for a pane that will never open.
func SetBackgroundSession(fn func(app, session string) bool) {
	backgroundSession.Store(&fn)
}

func waitForPreviewLive(ctx context.Context, app, session string, budget time.Duration) bool {
	deadline := time.Now().Add(budget)
	for {
		if shared.Live(app, session) {
			return true
		}
		if _, seen := shared.Observe(app, session); seen {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		timer := time.NewTimer(250 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
}

func (m *Module) run(ctx context.Context, app, session string, actions []actionParam) (Snapshot, error) {
	if len(actions) == 0 {
		return shared.Submit(ctx, app, session, Command{ID: m.nextID(), Do: "observe"})
	}

	var snap Snapshot
	for i, a := range actions {
		cmd, err := toCommand(m.nextID(), a)
		if err != nil {
			return snap, fmt.Errorf("actions[%d]: %w", i, err)
		}
		snap, err = shared.Submit(ctx, app, session, cmd)
		if err != nil {
			return snap, err
		}
	}
	return snap, nil
}

func toCommand(id string, a actionParam) (Command, error) {
	do := strings.ToLower(strings.TrimSpace(a.Do))
	c := Command{ID: id, Do: do, Ref: a.Ref, Text: a.Text, Key: a.Key, URL: a.URL, Timeout: a.MS}
	c.TextMatch = strings.TrimSpace(a.Match)
	c.Role = strings.TrimSpace(a.Role)
	c.X, c.Y, c.X2, c.Y2 = a.X, a.Y, a.X2, a.Y2
	c.ToRef = strings.TrimSpace(a.ToRef)
	c.ToMatch = strings.TrimSpace(a.ToMatch)
	targeted := strings.TrimSpace(a.Ref) != "" || c.TextMatch != ""
	hasXY := a.X > 0 || a.Y > 0
	hasTarget := c.ToRef != "" || c.ToMatch != "" || a.X2 > 0 || a.Y2 > 0
	switch do {
	case "navigate":
		if strings.TrimSpace(a.URL) == "" {
			return c, errors.New("navigate needs a url")
		}
	case "click":
		if !targeted && !hasXY {
			return c, errors.New("click needs a ref/match from the last inspect, or x,y pixel coordinates (for canvas)")
		}
	case "drag":
		if !targeted && !hasXY {
			return c, errors.New("drag needs a start: a ref/match, or x,y pixel coordinates")
		}
		if !hasTarget {
			return c, errors.New("drag needs an end: to_ref/to_match, or x2,y2 pixel coordinates")
		}
	case "type":
		if !targeted {
			return c, errors.New("type needs a ref from the last inspect, or match with the field's visible label")
		}
	case "press":
		if strings.TrimSpace(a.Key) == "" {
			return c, errors.New("press needs a key")
		}
	case "detail":
		if !targeted {
			return c, errors.New("detail needs a ref from the last inspect, or match with the visible label")
		}
	case "hover", "check":
		if !targeted {
			return c, fmt.Errorf("%s needs a ref from the last inspect, or match with the visible label", do)
		}
	case "select":
		if !targeted || strings.TrimSpace(a.Text) == "" {
			return c, errors.New("select needs a ref and the visible label of the option")
		}
	case "wait_for":
		if strings.TrimSpace(a.Text) == "" {
			return c, errors.New("wait_for needs the text to wait for")
		}
	case "viewport":
		size := strings.ToLower(strings.TrimSpace(a.Text))
		if size != "mobile" && size != "tablet" && size != "desktop" {
			return c, errors.New("viewport takes mobile, tablet or desktop")
		}
		c.Text = size
	case "scroll", "wait":
		if a.MS <= 0 && do == "wait" {
			c.Timeout = 500
		}
	case "app_action":
		name := strings.TrimSpace(a.Name)
		if name == "" {
			return c, errors.New("app_action needs a name — the semantic action the app exposes (e.g. connect, tidy_layout)")
		}
		c.Extra = map[string]any{"name": name}
		if a.Args != nil {
			c.Extra["args"] = a.Args
		}
	case "":
		return c, errors.New("each action needs a \"do\"")
	default:
		return c, fmt.Errorf("unknown action %q", do)
	}
	return c, nil
}

func (m *Module) nextID() string {
	return "c" + strconv.FormatUint(m.seq.Add(1), 36)
}

func summarize(s Snapshot) string {
	switch {
	case len(s.Errors) > 0 && s.Blank:
		return "Blank page — the app crashed on render: " + s.Errors[0].Message
	case s.Blank:
		return "The page rendered nothing (blank)."
	case len(s.Errors) > 0:
		return fmt.Sprintf("Rendered, but hit %d runtime error(s): %s", len(s.Errors), s.Errors[0].Message)
	case !s.Ready:
		return "Still loading."
	default:
		return "Rendered fine at " + s.URL
	}
}
