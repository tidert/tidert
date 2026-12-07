//go:build !unix

package diskguard

// statfsFree is a no-op on non-unix (e.g. the bundled Windows desktop daemon),
// which runs with the guard disabled anyway. Reporting "unavailable" leaves the
// previous free value untouched; HasSpace stays true when min-free is 0.
func statfsFree(string) (int64, bool) { return 0, false }
