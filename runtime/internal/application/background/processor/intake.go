package processor

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/tidert/tidert/runtime/internal/application/background/adapter"
	"github.com/tidert/tidert/runtime/internal/application/background/store"
)

type Intake struct {
	store    *store.Store
	provider string
	appID    string
	trigger  string
}

func NewIntake(st *store.Store, appID, provider, triggerID string) *Intake {
	return &Intake{store: st, provider: provider, appID: appID, trigger: triggerID}
}

func (i *Intake) Sink() adapter.Sink {
	return func(ctx context.Context, ev adapter.Event) error {
		payload, err := json.Marshal(ev)
		if err != nil {
			return fmt.Errorf("intake encode: %w", err)
		}
		dedup := ev.DedupKey
		if dedup == "" {
			dedup = i.provider + ":" + uuid.NewString()
		} else {
			dedup = i.provider + ":" + dedup
		}
		_, _, err = i.store.Enqueue(ctx, store.NewJob{
			AppID:     i.appID,
			TriggerID: i.trigger,
			Provider:  i.provider,
			DedupKey:  dedup,
			Payload:   payload,
		})
		return err
	}
}
