package server

import (
	"fmt"
	"strings"
)

func (d *Daemon) publicAPIBase() string {
	if d.cfg != nil {
		if b := strings.TrimRight(d.cfg.Voice.PublicURL, "/"); b != "" {
			return b
		}
	}
	if d.cfg != nil {
		if b := strings.TrimRight(d.cfg.Server.PublicBaseURL, "/"); b != "" {
			return b
		}
		return fmt.Sprintf("http://127.0.0.1:%d", d.cfg.Server.Port)
	}
	return "http://127.0.0.1:8000"
}
