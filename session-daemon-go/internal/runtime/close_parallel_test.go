package runtime

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type slowCloseAdapter struct {
	delay   time.Duration
	closed  *atomic.Int32
	closeFn func() error
}

func (a *slowCloseAdapter) Create(_ context.Context, r Request) (Result, error) {
	return Result{SessionID: r.SessionID, Status: "idle"}, nil
}

func (a *slowCloseAdapter) Spawn(ctx context.Context, r Request) (Result, error) {
	return a.Create(ctx, r)
}

func (a *slowCloseAdapter) Close() error {
	time.Sleep(a.delay)
	if a.closed != nil {
		a.closed.Add(1)
	}
	if a.closeFn != nil {
		return a.closeFn()
	}
	return nil
}

func TestRegistryCloseRunsAdaptersConcurrently(t *testing.T) {
	reg := NewRegistry()
	var closed atomic.Int32
	const count = 6
	const delay = 150 * time.Millisecond
	for i := 0; i < count; i++ {
		id := string(rune('a' + i))
		reg.Register(id, &slowCloseAdapter{delay: delay, closed: &closed})
	}
	start := time.Now()
	if err := reg.Close(); err != nil {
		t.Fatalf("Registry.Close() failed: %v", err)
	}
	elapsed := time.Since(start)
	if got := closed.Load(); got != count {
		t.Fatalf("closed count = %d, want %d", got, count)
	}
	// Sequential close would take >= 6*150ms = 900ms; concurrent close finishes well below 600ms.
	if elapsed >= 600*time.Millisecond {
		t.Fatalf("Registry.Close() took %v (expected concurrent close < 600ms)", elapsed)
	}
}

func TestMultiplexRegistryCloseRunsChildrenConcurrently(t *testing.T) {
	var closed atomic.Int32
	const count = 6
	const delay = 150 * time.Millisecond
	m := NewMultiplexRegistry(func(_ string, _ map[string]any) (Adapter, error) {
		return &slowCloseAdapter{delay: delay, closed: &closed}, nil
	})
	m.mu.Lock()
	for i := 0; i < count; i++ {
		id := string(rune('a' + i))
		m.children[id] = multiplexChild{
			canonical: id,
			adapter:   &slowCloseAdapter{delay: delay, closed: &closed},
		}
	}
	m.mu.Unlock()

	start := time.Now()
	if err := m.Close(); err != nil {
		t.Fatalf("MultiplexRegistry.Close() failed: %v", err)
	}
	elapsed := time.Since(start)
	if got := closed.Load(); got != count {
		t.Fatalf("closed children = %d, want %d", got, count)
	}
	if elapsed >= 600*time.Millisecond {
		t.Fatalf("MultiplexRegistry.Close() took %v (expected concurrent close < 600ms)", elapsed)
	}
}
