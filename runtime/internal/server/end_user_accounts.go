package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
)

var hubCloseAccount = func(ctx context.Context, uid string) error {
	if strings.TrimSpace(os.Getenv("FLUXRT_CONNECTORS_SECRET")) == "" {
		return nil
	}
	body, _ := json.Marshal(map[string]string{"user_id": uid})
	status, raw, err := hubProxy(ctx, http.MethodPost, "/accounts/closed", body)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("hub answered %d: %s", status, strings.TrimSpace(string(raw)))
	}
	return nil
}

// forgetEndUserAccounts revokes the accounts deleted end users connected
// (their tokens would otherwise outlive them at the Hub).
var forgetEndUserAccounts = func(ids []string) {
	if len(ids) == 0 {
		return
	}
	safego.Go("end-user-accounts-revoke", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		for _, id := range ids {
			if err := hubCloseAccount(ctx, "eu_"+id); err != nil {
				slog.Warn("end user: connected accounts could not be revoked", "user", "eu_"+id, "err", err.Error())
			}
		}
	})
}
