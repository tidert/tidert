package server

import (
	"context"
)

func (d *Daemon) resolveAgentHandle(ctx context.Context, userID, name string) (string, string, bool) {
	id, err := d.identityOrNil(ctx, userID, name)
	if err != nil || id == nil {
		return "", "", false
	}
	return id.Handle, id.AppID, true
}
