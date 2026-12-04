package connections

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

func makeAgyTestResp(payload string) *pb.AgyAccountResponse {
	return &pb.AgyAccountResponse{
		Result: &pb.NativeJson{
			Schema:   "test",
			Utf8Json: []byte(payload),
		},
	}
}

func TestAgyReadCacheStaleWhileRevalidate(t *testing.T) {
	var cache agyReadCache
	var calls atomic.Int32
	refreshStarted := make(chan struct{}, 2)
	releaseRefresh := make(chan struct{})

	fetch := func(_ context.Context) (*pb.AgyAccountResponse, error) {
		n := calls.Add(1)
		if n == 1 {
			return makeAgyTestResp(`{"v":1}`), nil
		}
		select {
		case refreshStarted <- struct{}{}:
		default:
		}
		<-releaseRefresh
		return makeAgyTestResp(`{"v":2}`), nil
	}

	// Cold fill
	got, err := cache.run(t.Context(), "quota|local|acc-1", "local", 25*time.Millisecond, 2*time.Second, false, fetch)
	if err != nil || string(got.GetResult().GetUtf8Json()) != `{"v":1}` {
		t.Fatalf("cold fetch unexpected: out=%v err=%v", got, err)
	}

	// Within fresh TTL: returns immediately without calling upstream.
	got, err = cache.run(t.Context(), "quota|local|acc-1", "local", 25*time.Millisecond, 2*time.Second, false, fetch)
	if err != nil || string(got.GetResult().GetUtf8Json()) != `{"v":1}` || calls.Load() != 1 {
		t.Fatalf("fresh hit unexpected: calls=%d out=%v err=%v", calls.Load(), got, err)
	}

	// Wait past freshTTL, stay inside staleTTL: must return v1 immediately and refresh in background.
	time.Sleep(40 * time.Millisecond)
	start := time.Now()
	got, err = cache.run(t.Context(), "quota|local|acc-1", "local", 25*time.Millisecond, 2*time.Second, false, fetch)
	elapsed := time.Since(start)
	if err != nil || string(got.GetResult().GetUtf8Json()) != `{"v":1}` {
		t.Fatalf("SWR hit unexpected: out=%v err=%v", got, err)
	}
	if elapsed > 100*time.Millisecond {
		t.Fatalf("SWR hit should not block on background refresh, elapsed=%v", elapsed)
	}

	// Second SWR call while background refresh is still running must coalesce (still 2 calls total).
	select {
	case <-refreshStarted:
	case <-time.After(time.Second):
		t.Fatal("background SWR refresh never started")
	}
	got, err = cache.run(t.Context(), "quota|local|acc-1", "local", 25*time.Millisecond, 2*time.Second, false, fetch)
	if err != nil || string(got.GetResult().GetUtf8Json()) != `{"v":1}` || calls.Load() != 2 {
		t.Fatalf("coalesced SWR hit unexpected: calls=%d out=%v err=%v", calls.Load(), got, err)
	}

	// Complete background refresh and verify cache now serves v2.
	close(releaseRefresh)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		got, err = cache.run(t.Context(), "quota|local|acc-1", "local", 25*time.Millisecond, 2*time.Second, false, fetch)
		if err == nil && string(got.GetResult().GetUtf8Json()) == `{"v":2}` {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("cache did not update to v2 after background refresh: out=%v err=%v", got, err)
}

func TestAgyReadCacheInvalidatePreventsStaleFlightRepopulation(t *testing.T) {
	var cache agyReadCache
	oldStarted := make(chan struct{})
	releaseOld := make(chan struct{})
	var calls atomic.Int32

	// Start an in-flight probe for old account state.
	oldDone := make(chan struct{})
	go func() {
		defer close(oldDone)
		_, _ = cache.run(t.Context(), "state|local", "local", time.Minute, 5*time.Minute, false, func(_ context.Context) (*pb.AgyAccountResponse, error) {
			calls.Add(1)
			close(oldStarted)
			<-releaseOld
			return makeAgyTestResp(`{"account":"old"}`), nil
		})
	}()

	<-oldStarted
	// Account switch invalidates env "local" while old probe is still running.
	cache.invalidate("local")

	// New request after switch must NOT join old flight; it runs fresh probe immediately.
	got, err := cache.run(t.Context(), "state|local", "local", time.Minute, 5*time.Minute, false, func(_ context.Context) (*pb.AgyAccountResponse, error) {
		calls.Add(1)
		return makeAgyTestResp(`{"account":"new"}`), nil
	})
	if err != nil || string(got.GetResult().GetUtf8Json()) != `{"account":"new"}` {
		t.Fatalf("post-invalidate fetch unexpected: out=%v err=%v", got, err)
	}

	// Now let the pre-switch flight finish; it must NOT overwrite the cached "new" entry.
	close(releaseOld)
	<-oldDone

	got, err = cache.run(t.Context(), "state|local", "local", time.Minute, 5*time.Minute, false, func(_ context.Context) (*pb.AgyAccountResponse, error) {
		calls.Add(1)
		return makeAgyTestResp(`{"account":"unexpected"}`), nil
	})
	if err != nil || string(got.GetResult().GetUtf8Json()) != `{"account":"new"}` || calls.Load() != 2 {
		t.Fatalf("old flight poisoned cache: calls=%d out=%v err=%v", calls.Load(), got, err)
	}

	// Global invalidation ("") also blocks stale flights even for envs never individually invalidated.
	cache.invalidate("")
	got, err = cache.run(t.Context(), "state|local", "local", time.Minute, 5*time.Minute, false, func(_ context.Context) (*pb.AgyAccountResponse, error) {
		return nil, errors.New("upstream down")
	})
	if err == nil || got != nil {
		t.Fatalf("expected error after global invalidate with no stale entry, got out=%v err=%v", got, err)
	}
}

func TestAgyReadCacheFallsBackToExpiredStaleOnUpstreamError(t *testing.T) {
	var cache agyReadCache
	_, err := cache.run(t.Context(), "quota|local|acc-1", "local", 15*time.Millisecond, 30*time.Millisecond, false, func(_ context.Context) (*pb.AgyAccountResponse, error) {
		return makeAgyTestResp(`{"v":"cached"}`), nil
	})
	if err != nil {
		t.Fatalf("seed failed: %v", err)
	}
	time.Sleep(45 * time.Millisecond)

	// Past staleTTL, upstream fails: non-fresh read gracefully falls back to last known good snapshot.
	got, err := cache.run(t.Context(), "quota|local|acc-1", "local", 15*time.Millisecond, 30*time.Millisecond, false, func(_ context.Context) (*pb.AgyAccountResponse, error) {
		return nil, errors.New("cli timeout")
	})
	if err != nil || string(got.GetResult().GetUtf8Json()) != `{"v":"cached"}` {
		t.Fatalf("expected stale fallback on upstream error, got out=%v err=%v", got, err)
	}

	// Explicit fresh=1 surfaces the upstream error instead of hiding it behind stale data.
	_, err = cache.run(t.Context(), "quota|local|acc-1", "local", 15*time.Millisecond, 30*time.Millisecond, true, func(_ context.Context) (*pb.AgyAccountResponse, error) {
		return nil, errors.New("cli timeout")
	})
	if err == nil {
		t.Fatal("expected bypassCache=true to propagate upstream error")
	}
}

func TestAgyReadCacheInvalidateCancelsInFlightContext(t *testing.T) {
	var cache agyReadCache
	started := make(chan struct{})
	canceled := make(chan struct{})

	go func() {
		_, _ = cache.run(t.Context(), "quota|debian|acc-1", "debian", time.Minute, 5*time.Minute, false, func(ctx context.Context) (*pb.AgyAccountResponse, error) {
			close(started)
			<-ctx.Done()
			close(canceled)
			return nil, ctx.Err()
		})
	}()

	<-started
	cache.invalidate("debian")

	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("expected invalidate(envID) to cancel in-flight read probe context")
	}
}
