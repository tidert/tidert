package server

import (
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

type plainSealer struct{}

func (plainSealer) Seal(b []byte) (string, error) { return "sealed:" + string(b), nil }
func (plainSealer) Open(s string) ([]byte, error) {
	return []byte(strings.TrimPrefix(s, "sealed:")), nil
}

func TestOwnerAlerts_TheServerMakesItsPhoneKeysOnceAndKeepsThem(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.UserAppSecret{}); err != nil {
		t.Fatal(err)
	}
	d.secrets = newPersistedSecretStore(d.gdb, plainSealer{})
	pub, priv := d.vapidKeys()
	if pub == "" || priv == "" {
		t.Fatal("without keys in the settings, the server makes its own")
	}
	d.secrets = newPersistedSecretStore(d.gdb, plainSealer{})
	if again, againPriv := d.vapidKeys(); again != pub || againPriv != priv {
		t.Fatal("after a restart the same keys come back from the database, so phones stay subscribed")
	}
	var n int64
	d.gdb.Model(&models.UserAppSecret{}).Where("app_id = ?", vapidSecretApp).Count(&n)
	if n != 2 {
		t.Fatalf("both keys are stored sealed: %d", n)
	}
	t.Setenv("FLUXRT_VAPID_PUBLIC_KEY", "pub-from-env")
	t.Setenv("FLUXRT_VAPID_PRIVATE_KEY", "priv-from-env")
	if p, _ := d.vapidKeys(); p != "pub-from-env" {
		t.Fatal("keys set in the settings win")
	}
}
