package server

import (
	"context"
	"os"
	"strings"
)

// ownerCountry is the country an owner works in, as set on the server
// (FLUXRT_DEFAULT_COUNTRY); empty when the server does not say.
func (d *Daemon) ownerCountry(ctx context.Context, owner string) string {
	return strings.ToUpper(strings.TrimSpace(firstNonEmpty(os.Getenv("FLUXRT_DEFAULT_COUNTRY"), os.Getenv("FLUXRT_PAY_DEFAULT_COUNTRY"))))
}
