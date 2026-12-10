package server

import (
	"log/slog"
	"time"
)

var turnDrainPoll = 250 * time.Millisecond

func (d *Daemon) drainTurns(timeout time.Duration) bool {
	if d.sessionRunner == nil || timeout <= 0 {
		return true
	}
	working := d.turnsStillWorking()
	if working == 0 {
		return true
	}
	if d.logger != nil {
		d.logger.Info("daemon: letting running turns finish", slog.Int("turns", working), slog.Duration("up_to", timeout))
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		time.Sleep(turnDrainPoll)
		if d.turnsStillWorking() == 0 {
			if d.logger != nil {
				d.logger.Info("daemon: every running turn finished or waits for a person")
			}
			return true
		}
	}
	if d.logger != nil {
		d.logger.Warn("daemon: stopping with turns still running", slog.Int("turns", d.turnsStillWorking()))
	}
	return false
}

func (d *Daemon) turnsStillWorking() int {
	n := 0
	for _, sid := range d.sessionRunner.runningSessions() {
		if !d.waitsForAPerson(sid) {
			n++
		}
	}
	return n
}

func (d *Daemon) waitsForAPerson(sid string) bool {
	if d.sessionStore == nil || d.approvalRegistry == nil {
		return false
	}
	st, err := d.sessionStore.State(sid)
	if err != nil || st == nil {
		return false
	}
	st.RLock()
	defer st.RUnlock()
	for id, ap := range st.Approvals {
		if (ap.Status == "pending" || ap.Status == "") && ap.Kind != "client_tool" && d.approvalRegistry.Live(id) {
			return true
		}
	}
	return false
}
