package appmgr

import "fmt"

// Install visibility / origin — additive lifecycle for test and Craft installs.
// Empty / unknown values normalize to production so legacy Install() is unchanged.

const (
	VisibilityProduction = "production"
	VisibilityDebug      = "debug"

	OriginStudio  = "studio"
	OriginCraft   = "craft"
	OriginBuiltin = "builtin"
	OriginHub     = "hub"
)

// InstallOpts controls who can see/run an install after upsert.
// Zero value = production install (identical to pre-visibility behaviour).
type InstallOpts struct {
	Visibility  string // production | debug ; empty → production
	OwnerUserID string // required when Visibility=debug
	Origin      string // studio | craft | builtin | hub | ""
	TeamID      string // shares the app with this team's active members; "" = owner-only
}

func normalizeInstallOpts(opts InstallOpts) (InstallOpts, error) {
	vis := opts.Visibility
	if vis == "" {
		vis = VisibilityProduction
	}
	if vis != VisibilityProduction && vis != VisibilityDebug {
		return opts, fmt.Errorf("%w: visibility must be %q or %q", ErrBadSource, VisibilityProduction, VisibilityDebug)
	}
	owner := opts.OwnerUserID
	if vis == VisibilityDebug && owner == "" {
		return opts, fmt.Errorf("%w: debug install requires owner_user_id", ErrBadSource)
	}
	return InstallOpts{Visibility: vis, OwnerUserID: owner, Origin: opts.Origin, TeamID: opts.TeamID}, nil
}
