package server

import (
	"context"
	"sync"

	persistdb "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/db"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

const lateMessageRetries = 2

var (
	lateMessageRuns sync.Map
	lateArrivals    sync.Map
)

func lateArrival(sessionID string) { lateArrivals.Store(sessionID, true) }

func (d *Daemon) lastMessageUnanswered(sessionID string) bool {
	if d.sessionStore == nil {
		return false
	}
	st, err := d.sessionStore.State(sessionID)
	if err != nil || st == nil {
		return false
	}
	st.RLock()
	defer st.RUnlock()
	for i := len(st.Messages) - 1; i >= 0; i-- {
		switch st.Messages[i].Role {
		case "user":
			return true
		case "assistant":
			return false
		}
	}
	return false
}

func (d *Daemon) customerChannelSession(ctx context.Context, sessionID string) bool {
	for _, t := range []struct {
		table string
		model any
	}{{"whatsapp_threads", &models.WhatsAppThread{}}, {"telegram_threads", &models.TelegramThread{}}, {"meta_threads", &models.MetaThread{}}} {
		m := t.model
		if persistdb.Absent(d.gdb, t.table, "session_id", sessionID) || !d.gdb.Migrator().HasTable(m) {
			continue
		}
		var n int64
		if d.gdb.WithContext(ctx).Model(m).Where("session_id = ?", sessionID).Count(&n).Error == nil && n > 0 {
			return true
		}
	}
	return false
}

func (d *Daemon) answerLateMessages(ctx context.Context, sessionID, appID, userID, userJWT string) {
	if d.sessionRunner == nil || appID == "" || !d.customerChannelSession(ctx, sessionID) {
		return
	}
	_, arrivedDuringTurn := lateArrivals.LoadAndDelete(sessionID)
	if !(arrivedDuringTurn || d.lastMessageUnanswered(sessionID)) || d.deskPaused(ctx, sessionID) {
		lateMessageRuns.Delete(sessionID)
		return
	}
	n, _ := lateMessageRuns.LoadOrStore(sessionID, 0)
	if n.(int) >= lateMessageRetries {
		lateMessageRuns.Delete(sessionID)
		if d.logger != nil {
			d.logger.Warn("customer: a late message stays unanswered after retries", "session", sessionID)
		}
		return
	}
	lateMessageRuns.Store(sessionID, n.(int)+1)
	d.runTurnAsyncMsg(sessionID, appID, userID, d.wakeJWT(ctx, userID, userJWT), "", "", "", "", "", 0)
}
