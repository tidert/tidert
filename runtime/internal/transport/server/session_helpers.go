package server

func (d *Daemon) sessionLength(sid string) int {
	st, err := d.sessionStore.State(sid)
	if err != nil || st == nil {
		return 0
	}
	st.RLock()
	defer st.RUnlock()
	return len(st.Messages)
}

func (d *Daemon) sessionExists(sid string) bool {
	if sid == "" || d.sessionStore == nil {
		return false
	}
	st, err := d.sessionStore.State(sid)
	return err == nil && st != nil
}
