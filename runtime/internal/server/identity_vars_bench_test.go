package server

import (
	"context"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/identity"
)

func benchSession(b *testing.B) (*appMgrHarness, string) {
	t := &testing.T{}
	h := newIdentitiesHarness(t)
	h.do(t, "POST", "/api/identities", "alice", map[string]any{"handle": "sarah", "name": "Sarah", "app_id": "chat"})
	_ = identity.New(h.daemon.gdb).SetCompanyAnswers(context.Background(), "alice", identity.UserScope("alice"), `{"company_name":{"label":"Nom","value":"Boulangerie Martin"}}`)
	_, sess := h.do(t, "POST", "/api/apps/chat/sessions", "alice", map[string]any{})
	sid, _ := sess["session_id"].(string)
	_ = h.daemon.bindSessionIdentity(context.Background(), sid, "chat", "alice", "sarah", true)
	return h, sid
}

func BenchmarkIdentityVars_Uncached(b *testing.B) {
	h, sid := benchSession(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.daemon.loadIdentityVars(sid)
	}
}

func BenchmarkIdentityVars_EveryTurn(b *testing.B) {
	h, sid := benchSession(b)
	h.daemon.identityVarsForSession(sid)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.daemon.identityVarsForSession(sid)
	}
}
