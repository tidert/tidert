package server

import "context"

// mayActOnHost says whether the caller may make the daemon act on the machine
// it runs on: read a path of the server, or fetch and run an app's tools. On a
// daemon without authentication (one user, on this machine only: see
// config.Validate) that user owns the machine; on a server shared by several
// users, only an administrator may.
func (d *Daemon) mayActOnHost(ctx context.Context) bool {
	return d.jwtVerifier == nil || callerIsAdmin(ctx)
}
