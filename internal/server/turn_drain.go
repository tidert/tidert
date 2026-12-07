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
	running := len(d.sessionRunner.runningSessions())
	if running == 0 {
		return true
	}
	if d.logger != nil {
		d.logger.Info("daemon: letting running turns finish", slog.Int("turns", running), slog.Duration("up_to", timeout))
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		time.Sleep(turnDrainPoll)
		if len(d.sessionRunner.runningSessions()) == 0 {
			if d.logger != nil {
				d.logger.Info("daemon: every running turn finished")
			}
			return true
		}
	}
	if d.logger != nil {
		d.logger.Warn("daemon: stopping with turns still running", slog.Int("turns", len(d.sessionRunner.runningSessions())))
	}
	return false
}
