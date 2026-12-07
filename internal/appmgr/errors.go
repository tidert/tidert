package appmgr

import "errors"

var ErrAppNotFound = errors.New("appmgr: app not found")

var ErrAppDisabled = errors.New("appmgr: app disabled")

var ErrDeclaredApp = errors.New("appmgr: declared app not installed")

var ErrAppForbidden = errors.New("appmgr: app access forbidden")

var ErrAppConflict = errors.New("appmgr: app install conflict")

var ErrBadSource = errors.New("appmgr: bad source")

var ErrSourceMissingYAML = errors.New("appmgr: source has no app.yaml")

var ErrAppIDMismatch = errors.New("appmgr: source dir basename must equal app_id")

var ErrCompileFailed = errors.New("appmgr: compile failed")

var ErrIncompatible = errors.New("appmgr: app requires a newer daemon")

var ErrHubFetch = errors.New("appmgr: hub fetch failed")

var ErrArchiveTooBig = errors.New("appmgr: hub archive exceeds size limit")

var ErrArchiveTraversal = errors.New("appmgr: hub archive contains unsafe path")

var ErrBYOKLocked = errors.New("appmgr: byok is fixed by the app's publisher and cannot be changed for this install")
