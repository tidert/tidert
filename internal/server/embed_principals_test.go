package server

import (
	"testing"
	"time"
)

func TestEmbedPrincipals_VisitorsDoNotPileUpForever(t *testing.T) {
	old := &embedUser{User: embedUserPrefix + "old-visitor", Owner: "alice", App: "chat"}
	fresh := &embedUser{User: embedUserPrefix + "fresh-visitor", Owner: "alice", App: "chat"}
	defer embedPrincipals.Delete(old.User)
	defer embedPrincipals.Delete(fresh.User)

	rememberEmbedUser(old)
	embedPrincipals.Store(old.User, rememberedEmbedUser{user: *old, seen: time.Now().Add(-embedPrincipalTTL - time.Minute)})
	if _, ok := embedUserByID(old.User); ok {
		t.Fatal("a visitor gone for longer than the TTL is forgotten")
	}
	if _, ok := embedPrincipals.Load(old.User); ok {
		t.Fatal("looking up an expired visitor removes it")
	}

	embedPrincipals.Store(old.User, rememberedEmbedUser{user: *old, seen: time.Now().Add(-embedPrincipalTTL - time.Minute)})
	embedPrincipalsPruned.Store(0)
	rememberEmbedUser(fresh)
	if _, ok := embedPrincipals.Load(old.User); ok {
		t.Fatal("remembering a new visitor sweeps the expired ones")
	}
	if got, ok := embedUserByID(fresh.User); !ok || got.Owner != "alice" {
		t.Fatalf("an active visitor is still known: %+v %v", got, ok)
	}
}
