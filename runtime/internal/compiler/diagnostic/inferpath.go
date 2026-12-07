package diagnostic

import (
	"regexp"
	"strings"
)

var (
	messagePathPrefix = regexp.MustCompile(`^([a-z_][a-z0-9_]*(?:\[[0-9]+\]|\.[a-z0-9_*-]+)*)\s*:\s`)
	messagePathAt     = regexp.MustCompile(`\bat ([a-z_][a-z0-9_]*(?:\[[0-9]+\]|\.[a-z0-9_*-]+)+)\b`)
	bracketIndex      = regexp.MustCompile(`\[([0-9]+)\]`)
)

// LogicalPath rewrites agents[0].brain into agents.0.brain so a single dot form
// reaches every consumer.
func LogicalPath(p string) string {
	return bracketIndex.ReplaceAllString(strings.TrimSpace(p), ".$1")
}

// PathFromMessage recovers the yaml path an emitter already spelled out in its
// message, for diagnostics that carry no explicit path.
func PathFromMessage(msg string) string {
	if m := messagePathPrefix.FindStringSubmatch(msg); m != nil {
		return LogicalPath(m[1])
	}
	if m := messagePathAt.FindStringSubmatch(msg); m != nil {
		return LogicalPath(m[1])
	}
	return ""
}
