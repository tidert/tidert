package server

import (
	"context"
	"os"
	"strings"
)

// ownerCountry is the country an owner works in, as set on the server
// (TIDE_DEFAULT_COUNTRY); empty when the server does not say.
func (d *Daemon) ownerCountry(ctx context.Context, owner string) string {
	return strings.ToUpper(strings.TrimSpace(firstNonEmpty(os.Getenv("TIDE_DEFAULT_COUNTRY"), os.Getenv("TIDE_PAY_DEFAULT_COUNTRY"))))
}
