package engine

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestLifecycleReadyOnlyViaMarkReady(t *testing.T) {
	l := NewLifecycle(context.Background(), nil)
	select {
	case <-l.Ready():
		t.Fatal("Ready must not close before MarkReady")
	default:
	}
	if l.State() != StateStarting {
		t.Fatalf("state = %s, want starting", l.State())
	}
	if err := l.MarkReady(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-l.Ready():
	default:
		t.Fatal("Ready should be closed after MarkReady")
	}
	if err := l.MarkReady(); err == nil {
		t.Fatal("second MarkReady must fail")
	}
	l.Finish(nil)
}

func TestLifecycleCannotBecomeReadyAfterFailure(t *testing.T) {
	l := NewLifecycle(context.Background(), nil)
	l.Finish(errors.New("process exited"))
	if err := l.MarkReady(); err == nil {
		t.Fatal("MarkReady after failure must fail")
	}
	select {
	case <-l.Ready():
		t.Fatal("Ready must never close for a failed session")
	default:
	}
	if l.State() != StateFailed || l.Err() == nil {
		t.Fatalf("state=%s err=%v, want failed with error", l.State(), l.Err())
	}
}

func TestLifecycleFinishIsIdempotent(t *testing.T) {
	l := NewLifecycle(context.Background(), nil)
	l.Finish(errors.New("first"))
	l.Finish(nil)
	l.Finish(errors.New("second"))
	if l.Err() == nil || l.Err().Error() != "first" {
		t.Fatalf("first Finish must win, got %v", l.Err())
	}
	select {
	case <-l.Done():
	default:
		t.Fatal("Done should be closed")
	}
}

func TestLifecycleCloseCallsStopOnceAndIsIdempotent(t *testing.T) {
	var stops atomic.Int32
	var l *Lifecycle
	stop := func(ctx context.Context) error {
		stops.Add(1)
		go l.Finish(nil)
		return nil
	}
	l = NewLifecycle(context.Background(), stop)
	_ = l.MarkReady()

	var wg = make(chan error, 10)
	for i := 0; i < 10; i++ {
		go func() { wg <- l.Close(context.Background()) }()
	}
	for i := 0; i < 10; i++ {
		if err := <-wg; err != nil {
			t.Fatalf("Close returned %v", err)
		}
	}
	if stops.Load() != 1 {
		t.Fatalf("stop called %d times, want 1", stops.Load())
	}
	if l.State() != StateStopped {
		t.Fatalf("state = %s, want stopped", l.State())
	}
	if err := l.Close(context.Background()); err != nil {
		t.Fatalf("later Close returned %v", err)
	}
	if stops.Load() != 1 {
		t.Fatal("stop must not run again")
	}
}

func TestLifecycleCloseTimesOutAndFails(t *testing.T) {
	// The engine never finishes, so Close must give up at the context deadline.
	l := NewLifecycle(context.Background(), func(ctx context.Context) error { return nil })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := l.Close(ctx)
	if !errors.Is(err, ErrStopTimeout) {
		t.Fatalf("expected ErrStopTimeout, got %v", err)
	}
	if l.State() != StateFailed {
		t.Fatalf("state = %s, want failed after timeout", l.State())
	}
	select {
	case <-l.Done():
	default:
		t.Fatal("Done must close after a forced finish")
	}
}

func TestLifecycleContextCancelStopsSession(t *testing.T) {
	var stopped atomic.Bool
	ctx, cancel := context.WithCancel(context.Background())
	var l *Lifecycle
	l = NewLifecycle(ctx, func(context.Context) error {
		stopped.Store(true)
		go l.Finish(nil)
		return nil
	})
	_ = l.MarkReady()
	cancel()
	select {
	case <-l.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("cancelling Start context did not stop the session")
	}
	if !stopped.Load() {
		t.Fatal("stop function was not called on cancel")
	}
}

func TestLifecycleStatsCountersAndTimes(t *testing.T) {
	l := NewLifecycle(context.Background(), nil)
	var wg = make(chan struct{})
	for i := 0; i < 100; i++ {
		go func() { l.AddBytes(2, 3); wg <- struct{}{} }()
	}
	for i := 0; i < 100; i++ {
		<-wg
	}
	s := l.Stats()
	if s.BytesIn != 200 || s.BytesOut != 300 {
		t.Fatalf("counters = %d/%d, want 200/300", s.BytesIn, s.BytesOut)
	}
	if s.StartedAt.IsZero() || !s.EndedAt.IsZero() {
		t.Fatal("StartedAt must be set and EndedAt must be zero while running")
	}
	l.Finish(nil)
	if l.Stats().EndedAt.IsZero() {
		t.Fatal("EndedAt must be set after Finish")
	}
}
