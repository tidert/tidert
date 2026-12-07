package phone

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

type Backend interface {
	Call(ctx context.Context, userID, sessionID, to, name, purpose string) (map[string]any, error)
	SMS(ctx context.Context, userID, sessionID, to, text string) (map[string]any, error)
	WhatsApp(ctx context.Context, userID, sessionID, to, text string) (map[string]any, error)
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
		ID:          "phone",
		Version:     "1.0.0",
		Description: "Place phone calls and send text messages from the company's phone line.",
		SupportedPlatforms: []domainmodule.Platform{
			domainmodule.PlatformLinux, domainmodule.PlatformMacOS, domainmodule.PlatformWindows,
		},
	}
	m.RegisterTool(module.Tool{
		Name: "call",
		Description: "Call a phone number from the company's phone line. The phone agent of that line holds the conversation " +
			"on its own and follows the purpose you give (confirm an appointment, call a customer back, remind an unpaid " +
			"invoice, qualify a lead); its summary, next step and transcript land in the calls history like any call. " +
			"Use the international format (+33612345678). Call customers, people who expect the call, or a business on its " +
			"professional number when prospecting; never a private person for prospecting.",
		Params: []tool.ParamSpec{
			{Name: "to", Type: "string", Description: "Number to call, international format (+33612345678).", Required: true},
			{Name: "purpose", Type: "string", Description: "Why the company calls and what to obtain, in a few sentences: who they are, the context, the outcome wanted.", Required: true},
			{Name: "name", Type: "string", Description: "Name of the person called, if known."},
		},
		RiskLevel: tool.RiskMedium,
		Tags:      []string{"phone", "call", "voice"},
		CLILabel:  "Phone call", CLIParam: "to",
		Handler: m.call,
	})
	m.RegisterTool(module.Tool{
		Name:        "sms",
		Description: "Send a text message from the company's phone line: a confirmation, a reminder, a link. Short, signed with the company name, international number format.",
		Params: []tool.ParamSpec{
			{Name: "to", Type: "string", Description: "Number, international format (+33612345678).", Required: true},
			{Name: "text", Type: "string", Description: "The message, 300 characters at most.", Required: true},
		},
		RiskLevel: tool.RiskMedium,
		Tags:      []string{"phone", "sms"},
		CLILabel:  "Text message", CLIParam: "to",
		Handler: m.sms,
	})
	m.RegisterTool(module.Tool{
		Name:        "whatsapp",
		Description: "Send a WhatsApp message from the company's WhatsApp number to a customer who wrote to it in the last 24 hours (WhatsApp forbids writing first otherwise): a follow-up, a confirmation, the answer you promised. Plain text, short.",
		Params: []tool.ParamSpec{
			{Name: "to", Type: "string", Description: "The customer's number, international format (+33612345678).", Required: true},
			{Name: "text", Type: "string", Description: "The message.", Required: true},
		},
		RiskLevel: tool.RiskMedium,
		Tags:      []string{"phone", "whatsapp"},
		CLILabel:  "WhatsApp message", CLIParam: "to",
		Handler: m.whatsapp,
	})
	return m
}

func (m *Module) whatsapp(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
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
	data, err := b.WhatsApp(ctx, id.UserID, id.SessionID, p.To, p.Text)
	if err != nil {
		return fail(err.Error()), nil
	}
	return tool.Result{Success: true, Data: data, Display: &tool.DisplayHint{Type: "json", Title: "WhatsApp message"}}, nil
}

func fail(msg string) tool.Result { return tool.Result{Success: false, Error: msg} }

func (m *Module) call(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p struct {
		To      string `json:"to"`
		Purpose string `json:"purpose"`
		Name    string `json:"name"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return fail("to and purpose are required"), nil
	}
	if strings.TrimSpace(p.Purpose) == "" {
		return fail("purpose is required: say why the company calls and what to obtain"), nil
	}
	b := current()
	if b == nil {
		return fail("phone calls are not available on this server"), nil
	}
	id, _ := tool.IdentityFromContext(ctx)
	data, err := b.Call(ctx, id.UserID, id.SessionID, p.To, p.Name, p.Purpose)
	if err != nil {
		return fail(err.Error()), nil
	}
	return tool.Result{Success: true, Data: data, Display: &tool.DisplayHint{Type: "json", Title: "Phone call"}}, nil
}

func (m *Module) sms(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p struct {
		To   string `json:"to"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return fail("to and text are required"), nil
	}
	b := current()
	if b == nil {
		return fail("text messages are not available on this server"), nil
	}
	id, _ := tool.IdentityFromContext(ctx)
	data, err := b.SMS(ctx, id.UserID, id.SessionID, p.To, p.Text)
	if err != nil {
		return fail(err.Error()), nil
	}
	return tool.Result{Success: true, Data: data, Display: &tool.DisplayHint{Type: "json", Title: "Text message"}}, nil
}
