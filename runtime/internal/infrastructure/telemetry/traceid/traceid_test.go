package traceid

import (
	"regexp"
	"testing"
)

func TestTraceParent_IsAValidW3CHeaderTheSameForEveryCallOfOneTurn(t *testing.T) {
	a := TraceParent("s1", "t1")
	if !regexp.MustCompile(`^00-[0-9a-f]{32}-[0-9a-f]{16}-01$`).MatchString(a) {
		t.Fatalf("not a W3C traceparent: %q", a)
	}
	if b := TraceParent("s1", "t1"); b != a {
		t.Fatalf("two calls of one turn got %q and %q", a, b)
	}
	if c := TraceParent("s1", "t2"); c[3:35] == a[3:35] {
		t.Fatal("two turns share a trace id")
	}
}

func TestTraceParent_IsEmptyWithoutASessionOrATurn(t *testing.T) {
	if TraceParent("", "t1") != "" || TraceParent("s1", "") != "" {
		t.Fatal("a call outside a turn got a trace id")
	}
}

func BenchmarkTraceParent(b *testing.B) {
	for i := 0; i < b.N; i++ {
		TraceParent("845a9f62-780a-42b6-a2fc-b970c5b430d6", "94b00762-edcc-489f-ac74-0ec262af88e1")
	}
}
