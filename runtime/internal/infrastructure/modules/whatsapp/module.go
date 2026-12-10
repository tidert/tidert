package whatsapp

import (
	"context"
	"encoding/json"
	"sync"

	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

type Backend interface {
	Send(ctx context.Context, userID, sessionID, to, text string) (map[string]any, error)
}

var (
	mu      sync.Mutex
	backend Backend
)

func Setup(b Backend) {
	mu.Lock()
	defer mu.Unlock()
	backend = b
}

func current() Backend {
	mu.Lock()
	defer mu.Unlock()
	return backend
}

type Module struct {
	module.Base
}

func init() {
	module.MustRegister(func() domainmodule.Module { return New() })
}

func New() *Module {
	m := &Module{}
	m.Base = module.Base{
		ID:          "whatsapp",
		Version:     "1.0.0",
		Description: "Send WhatsApp messages from the account's connected WhatsApp number.",
		SupportedPlatforms: []domainmodule.Platform{
			domainmodule.PlatformLinux, domainmodule.PlatformMacOS, domainmodule.PlatformWindows,
		},
	}
	m.RegisterTool(module.Tool{
		Name:        "send",
		Description: "Send a WhatsApp message from the account's WhatsApp number to a contact who wrote to it in the last 24 hours (WhatsApp forbids writing first otherwise): a follow-up, a confirmation, the answer you promised. Plain text, short.",
		Params: []tool.ParamSpec{
			{Name: "to", Type: "string", Description: "The contact's number, international format (+33612345678).", Required: true},
			{Name: "text", Type: "string", Description: "The message.", Required: true},
		},
		RiskLevel: tool.RiskMedium,
		Tags:      []string{"whatsapp", "message"},
		CLILabel:  "WhatsApp message", CLIParam: "to",
		Handler: m.send,
	})
	return m
}

func (m *Module) send(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p struct {
		To   string `json:"to"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return fail("to and text are required"), nil
	}
	b := current()
	if b == nil {
		return fail("WhatsApp is not available on this server"), nil
	}
	id, _ := tool.IdentityFromContext(ctx)
	data, err := b.Send(ctx, id.UserID, id.SessionID, p.To, p.Text)
	if err != nil {
		return fail(err.Error()), nil
	}
	return tool.Result{Success: true, Data: data, Display: &tool.DisplayHint{Type: "json", Title: "WhatsApp message"}}, nil
}

func fail(msg string) tool.Result { return tool.Result{Success: false, Error: msg} }
