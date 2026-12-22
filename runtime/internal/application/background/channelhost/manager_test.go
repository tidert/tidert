package channelhost

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/pkg/channel"
)

func TestInstancesFollowWhatTheAppsAskFor(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	installEcho(t, root, "1.0.0")
	store := newStore(t)
	people := NewDirectory(store)
	var wanted []Wanted
	m := NewManager(people, func() ([]Wanted, error) { return wanted, nil }, time.Hour)
	host := NewHost(store, channel.Catalog{Dirs: []string{root}}, people, &fakeRuntime{}, Settings{})
	m.Serve(host)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	w := &world{host: host}
	ask := func(secret, key string, err error) Wanted {
		return Wanted{
			Spec:   InstanceSpec{ID: "support", App: "helper", Channel: "echo@1"},
			Values: map[string]any{"api_base": "http://127.0.0.1:1", "webhook_secret": secret}, Key: key, Err: err,
		}
	}
	// 400 is the plugin refusing an empty message after it accepted the secret.
	expect := func(when, secret string, code int, key string) {
		t.Helper()
		m.reconcile(ctx)
		if got := w.post(t, secret, "", "", ""); got != code || m.Key("support") != key {
			t.Fatalf("%s: answered %d with key %q, want %d with %q", when, got, m.Key("support"), code, key)
		}
	}

	wanted = []Wanted{ask("s", "k1", errors.New("the daemon does not answer"))}
	expect("before its secrets can be read", "s", 404, "")
	wanted = []Wanted{ask("s", "k1", nil), {Spec: InstanceSpec{ID: "broken", Channel: "missing@1"}}}
	expect("asked for, beside one that cannot open", "s", 400, "k1")
	wanted = []Wanted{ask("", "", errors.New("the daemon does not answer"))}
	expect("while its secrets cannot be read", "s", 400, "k1")
	wanted = []Wanted{ask("new", "k2", nil)}
	expect("with a new secret", "new", 400, "k2")
	expect("the old secret", "s", 401, "k2")
	wanted = nil
	expect("no longer asked for", "new", 404, "")
}
