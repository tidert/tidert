package db

// Classes of a usage row that are not failures.
const (
	ClassCacheHit  = "cache_hit"
	ClassCancelled = "client_disconnect"
)

// Cancelled tells a call its own caller stopped before the answer was complete.
func (e UsageEvent) Cancelled() bool { return e.ErrorClass != nil && *e.ErrorClass == ClassCancelled }

// Failed tells a call that did not give its answer, for a reason other than its caller stopping it.
func (e UsageEvent) Failed() bool {
	return e.ErrorClass != nil && *e.ErrorClass != "" && *e.ErrorClass != ClassCacheHit && *e.ErrorClass != ClassCancelled
}

// FailedCallSQL is Failed for a row of gateway_usage_events. Rows written before cancelled calls had their own class
// carry the status 499 instead. The prefix is the alias of the table, such as "u.", or empty.
func FailedCallSQL(prefix string) string {
	return "(" + prefix + "error_class IS NOT NULL AND " + prefix + "error_class NOT IN ('', '" + ClassCacheHit + "', '" + ClassCancelled + "') AND COALESCE(" + prefix + "upstream_status, 0) <> 499)"
}

// UnansweredCallSQL selects the calls whose time says nothing about a provider's speed: the failed and the cancelled.
func UnansweredCallSQL(prefix string) string {
	return "(" + prefix + "error_class IS NOT NULL AND " + prefix + "error_class NOT IN ('', '" + ClassCacheHit + "'))"
}
