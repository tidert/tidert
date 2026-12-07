package server

import "context"

func (d *Daemon) forgetApp(appID string) {
	if d == nil {
		return
	}
	if d.appCompiler != nil {
		d.appCompiler.InvalidateCatalog()
	}
	if appID == "" {
		return
	}
	if m, ok := d.appMgr.(interface{ ForgetMeta(string) }); ok {
		m.ForgetMeta(appID)
	}
	if d.promptBuilder != nil {
		d.promptBuilder.Invalidate(appID, "", "")
	}
	d.mcpCatalog.invalidate(appID)
	if d.functions != nil && d.appMgr != nil {
		if app, err := d.appMgr.Get(context.Background(), appID); err == nil && app != nil {
			d.functions.changed(appID, app.BundleDir)
		}
	}
	d.hookSrc.invalidate(appID)
}
