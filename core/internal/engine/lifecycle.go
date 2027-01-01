package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// State is the lifecycle state of a session.
//
//	starting --MarkReady--> ready --Close--> stopping --> stopped
//	    |                     |                 ^
//	    +---------Finish(err)-+-----------------+--> failed
type State string

const (
	StateStarting State = "starting"
	StateReady    State = "ready"
	StateStopping State = "stopping"
	StateStopped  State = "stopped"
	StateFailed   State = "failed"
)

// DefaultStopTimeout bounds how long a context-less stop may take.
const DefaultStopTimeout = 10 * time.Second

// ErrStopTimeout is recorded when the engine does not finish within the Close context.
var ErrStopTimeout = errors.New("engine did not stop before the deadline")

// Stats are session counters. Times are zero until they are known.
type Stats struct {
	StartedAt time.Time `json:"startedAt"`
	EndedAt   time.Time `json:"endedAt"`
	BytesIn   int64     `json:"bytesIn"`
	BytesOut  int64     `json:"bytesOut"`
}

// Lifecycle implements the shared Session state machine. Engines embed it
// rather than re-implementing the rules.
//
// Rules:
//   - Ready closes only through MarkReady, and only from the starting state.
//   - Done closes exactly once, through Finish.
//   - Close calls the engine's stop function once. Later calls wait for the
//     first and return its result without stopping again.
//   - Cancelling the Start context stops the session.
type Lifecycle struct {
	stop func(context.Context) error

	ready chan struct{}
	done  chan struct{}

	mu        sync.Mutex
	state     State
	err       error
	startedAt time.Time
	endedAt   time.Time

	closeOnce sync.Once
	closeErr  error

	bytesIn  atomic.Int64
	bytesOut atomic.Int64
}

// NewLifecycle creates a session in the starting state. stop is called once
// by Close, or when ctx is cancelled. It must make the engine finish and then
// call Finish. It may be nil if the engine needs no stop action.
func NewLifecycle(ctx context.Context, stop func(context.Context) error) *Lifecycle {
	l := &Lifecycle{
		stop:      stop,
		ready:     make(chan struct{}),
		done:      make(chan struct{}),
		state:     StateStarting,
		startedAt: time.Now(),
	}
	go func() {
		select {
		case <-ctx.Done():
			cctx, cancel := context.WithTimeout(context.Background(), DefaultStopTimeout)
			defer cancel()
			_ = l.Close(cctx)
		case <-l.done:
		}
	}()
	return l
}

// MarkReady records that the tunnel has been verified end-to-end.
// It fails unless the session is still starting.
func (l *Lifecycle) MarkReady() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.state != StateStarting {
		return fmt.Errorf("cannot become ready from state %s", l.state)
	}
	l.state = StateReady
	close(l.ready)
	return nil
}

// Finish ends the session. A nil error means a clean stop; otherwise the
// session is failed. Only the first call has an effect.
func (l *Lifecycle) Finish(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if isClosed(l.done) {
		return
	}
	l.endedAt = time.Now()
	if err != nil {
		l.state = StateFailed
		l.err = err
	} else {
		l.state = StateStopped
	}
	close(l.done)
}

// Close stops the session and waits for it to finish. The wait is bounded by
// ctx and by DefaultStopTimeout, whichever is sooner. If the engine has not
// finished by then, the session is finished with ErrStopTimeout. A session
// with no stop function has nothing to release, so it finishes at once.
func (l *Lifecycle) Close(ctx context.Context) error {
	l.closeOnce.Do(func() {
		if isClosed(l.done) {
			return
		}
		l.mu.Lock()
		if l.state == StateStarting || l.state == StateReady {
			l.state = StateStopping
		}
		l.mu.Unlock()

		ctx, cancel := context.WithTimeout(ctx, DefaultStopTimeout)
		defer cancel()

		if l.stop == nil {
			l.Finish(nil)
			return
		}
		err := l.stop(ctx)
		select {
		case <-l.done:
		case <-ctx.Done():
			l.Finish(ErrStopTimeout)
			if err == nil {
				err = ErrStopTimeout
			}
		}
		l.closeErr = err
	})
	return l.closeErr
}

// AddBytes adds to the traffic counters. It is safe for concurrent use.
func (l *Lifecycle) AddBytes(in, out int64) {
	if in != 0 {
		l.bytesIn.Add(in)
	}
	if out != 0 {
		l.bytesOut.Add(out)
	}
}

// State returns the current state.
func (l *Lifecycle) State() State {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.state
}

// Ready returns a channel closed when the tunnel is verified.
func (l *Lifecycle) Ready() <-chan struct{} { return l.ready }

// Done returns a channel closed when the session has finished.
func (l *Lifecycle) Done() <-chan struct{} { return l.done }

// Err returns the failure reason, or nil.
func (l *Lifecycle) Err() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err
}

// Stats returns a snapshot of the counters.
func (l *Lifecycle) Stats() Stats {
	l.mu.Lock()
	s := Stats{StartedAt: l.startedAt, EndedAt: l.endedAt}
	l.mu.Unlock()
	s.BytesIn = l.bytesIn.Load()
	s.BytesOut = l.bytesOut.Load()
	return s
}

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// Compile-time check that *Lifecycle can back a Session.
var _ Session = (*Lifecycle)(nil)
