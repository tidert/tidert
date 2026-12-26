package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestArgs_TheGatewayAnswersAndNeverStartsOnAnArgument(t *testing.T) {
	version = "v9.8.7"
	if _, done := answerArgs(nil, &bytes.Buffer{}, &bytes.Buffer{}); done {
		t.Fatal("without arguments the gateway must start")
	}
	for _, tc := range []struct {
		arg  string
		code int
		want string
	}{
		{"--version", 0, "tide-gateway v9.8.7 "},
		{"-version", 0, "tide-gateway v9.8.7 "},
		{"--help", 0, "TIDE_GATEWAY_*"},
		{"-h", 0, "TIDE_GATEWAY_*"},
		{"--port=9000", 2, `unknown argument "--port=9000"`},
	} {
		var out, errOut bytes.Buffer
		code, done := answerArgs([]string{tc.arg}, &out, &errOut)
		said := out.String() + errOut.String()
		if !done || code != tc.code || !strings.Contains(said, tc.want) {
			t.Errorf("tide-gateway %s: started=%v exit %d, said %q; want exit %d and %q", tc.arg, !done, code, said, tc.code, tc.want)
		}
	}
}
