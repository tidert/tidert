package commands

import (
	"bytes"
	"net"
	"strings"
	"testing"
)

func TestStatus_FailsWhenTheDaemonDoesNotAnswer(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	t.Setenv("TIDE_URL", "http://"+addr)

	cmd := NewStatus()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(nil)
	err = cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "NOT reachable") {
		t.Fatalf("err = %v, want a failure naming the unreachable daemon so scripts can wait on tide status", err)
	}
}
