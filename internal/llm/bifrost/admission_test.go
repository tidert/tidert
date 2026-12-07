package bifrost

import (
	"context"
	"sync"
	"testing"
	"time"

	"golang.org/x/sync/semaphore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestAdmissionControl_ReturnsResourceExhaustedOnContextCancel(t *testing.T) {
	s := &Service{
		admission: semaphore.NewWeighted(1),
		cfg:       Config{BufferSize: 1},
	}

	if err := s.admission.Acquire(context.Background(), 1); err != nil {
		t.Fatalf("baseline acquire: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := s.admit(ctx)
	if err == nil {
		t.Fatal("expected admission denial when saturated + ctx expired")
	}
	st, ok := status.FromError(err)
	if !ok {
		t.Fatalf("expected gRPC status error, got %T: %v", err, err)
	}
	if st.Code() != codes.ResourceExhausted {
		t.Errorf("code = %v, want ResourceExhausted (retryable)", st.Code())
	}
}

func TestAdmissionControl_FastPath_When_SlotsAvailable(t *testing.T) {
	s := &Service{
		admission: semaphore.NewWeighted(1024),
		cfg:       Config{BufferSize: 1024},
	}

	ctx := context.Background()
	start := time.Now()
	for i := 0; i < 1000; i++ {
		if err := s.admit(ctx); err != nil {
			t.Fatalf("admit[%d]: %v", i, err)
		}
		s.admission.Release(1)
	}
	elapsed := time.Since(start)
	perCall := elapsed / 1000
	t.Logf("1000× admit+release: %s total, %s/call", elapsed, perCall)
	if perCall > 10*time.Microsecond {
		t.Errorf("admit fast path too slow: %s/call", perCall)
	}
}

func TestAdmissionControl_ConcurrentSaturation(t *testing.T) {
	const N = 8
	s := &Service{
		admission: semaphore.NewWeighted(N),
		cfg:       Config{BufferSize: N},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	hold := make(chan struct{})
	successes := make(chan struct{}, N+1)

	for i := 0; i < N; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.admit(ctx); err != nil {
				t.Errorf("admit failed: %v", err)
				return
			}
			successes <- struct{}{}
			<-hold
			s.admission.Release(1)
		}()
	}

	for i := 0; i < N; i++ {
		<-successes
	}

	blocked := make(chan error, 1)
	go func() {
		tightCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		blocked <- s.admit(tightCtx)
	}()
	if err := <-blocked; err == nil {
		t.Error("N+1 admit unexpectedly succeeded while N slots held")
	}

	close(hold)
	wg.Wait()
}
