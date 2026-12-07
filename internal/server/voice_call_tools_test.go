package server

import "testing"

func TestToolIsDeclared_ConnectorToolsReachTheCall(t *testing.T) {
	declared := map[string][]string{"connector": {"*"}, "memory": {"remember"}}
	for name, want := range map[string]bool{
		"connector_google_calendar_freebusy":     true,
		"connector__google_calendar__freebusy":   true,
		"memory__remember":                       true,
		"memory__task_create":                    false,
		"filesystem__write":                      false,
		"connectorx_google_calendar_list_events": false,
	} {
		if got := toolIsDeclared(declared, name); got != want {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
	narrow := map[string][]string{"connector": {"google_calendar.freebusy"}}
	if !toolIsDeclared(narrow, "connector_google_calendar_freebusy") {
		t.Error("a connector action listed by name must be declared")
	}
	if toolIsDeclared(narrow, "connector_google_calendar_create_event") {
		t.Error("an unlisted connector action must stay off the call")
	}
}
