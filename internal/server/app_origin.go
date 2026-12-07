package server

import (
	"context"
	"time"
)

func (d *Daemon) appOrigin(appID string) string {
	if d.appMgr == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	app, err := d.appMgr.GetApp(ctx, appID)
	if err != nil || app == nil {
		return ""
	}
	return app.Origin
}
