package compiler_test

import (
	"strings"
	"testing"

	runtimecron "github.com/fluxrt/fluxrt/runtime/internal/application/background/adapter/cron"
	"github.com/robfig/cron/v3"
)

// robfig is the library the compiler used to validate schedules with. It is
// more permissive than the runtime's own parser, so every expression it takes
// and the runtime rejects was an app that installed green and never fired.
func TestTheCompilerNeverAcceptsAScheduleTheRuntimeRefuses(t *testing.T) {
	for _, expr := range []string{
		"@daily", "@hourly", "@weekly", "@midnight", "@every 1h",
		"0 9 * * MON-FRI", "0 9 * JAN *", "0 9 * * SUN", "0 9 * * mon",
	} {
		if _, err := cron.ParseStandard(expr); err != nil {
			continue
		}
		if _, err := runtimecron.Parse(expr); err == nil {
			continue
		}
		body := "            adapter: cron\n            config:\n              schedule: \"" +
			expr + "\"\n            activation:\n              agent: main\n"
		msgs := compileProvider(t, body)
		found := false
		for _, m := range msgs {
			if strings.Contains(m, "cannot read the schedule") {
				found = true
			}
		}
		if !found {
			t.Fatalf("%q compiles clean and the runtime refuses it: the app would install and never fire (got %v)", expr, msgs)
		}
	}
}
