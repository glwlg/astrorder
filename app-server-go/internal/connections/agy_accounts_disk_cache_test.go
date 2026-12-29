package connections

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

func TestAgyReadCacheColdStartHydratesFromDiskAndInvalidates(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "astrorder.sqlite3")
	c1 := newAgyReadCache(dbPath)

	respV1 := &pb.AgyAccountResponse{
		Result: &pb.NativeJson{
			Schema:   "astrorder.agy-account-vault-result.v1",
			Utf8Json: []byte(`{"identity":"acct-1","quota_supported":true}`),
		},
	}
	got, err := c1.run(context.Background(), "state:local", "local", agyStateReadCacheTTL, agyStateStaleTTL, false, func(context.Context) (*pb.AgyAccountResponse, error) {
		return respV1, nil
	})
	if err != nil || string(got.GetResult().GetUtf8Json()) != string(respV1.Result.Utf8Json) {
		t.Fatalf("initial run failed: got=%v err=%v", got, err)
	}

	// Simulate big-kernel restart with a fresh cache pointed at the same store path.
	c2 := newAgyReadCache(dbPath)
	var bgStarted atomic.Bool
	bgDone := make(chan struct{})
	respV2 := &pb.AgyAccountResponse{
		Result: &pb.NativeJson{
			Schema:   "astrorder.agy-account-vault-result.v1",
			Utf8Json: []byte(`{"identity":"acct-2","quota_supported":true}`),
		},
	}

	start := time.Now()
	coldGot, err := c2.run(context.Background(), "state:local", "local", agyStateReadCacheTTL, agyStateStaleTTL, false, func(context.Context) (*pb.AgyAccountResponse, error) {
		bgStarted.Store(true)
		time.Sleep(80 * time.Millisecond)
		close(bgDone)
		return respV2, nil
	})
	if err != nil {
		t.Fatalf("cold-start disk hit failed: %v", err)
	}
	if time.Since(start) > 50*time.Millisecond {
		t.Fatalf("cold-start disk hit blocked caller for %v", time.Since(start))
	}
	if string(coldGot.GetResult().GetUtf8Json()) != string(respV1.Result.Utf8Json) {
		t.Fatalf("expected cold-start disk snapshot v1, got %s", string(coldGot.GetResult().GetUtf8Json()))
	}

	select {
	case <-bgDone:
	case <-time.After(2 * time.Second):
		t.Fatal("expected cold-start hit to trigger background refresh")
	}
	if !bgStarted.Load() {
		t.Fatal("background refresh did not execute")
	}

	// Invalidating env removes the disk file so a subsequent cold start must run live.
	c2.invalidate("local")
	c3 := newAgyReadCache(dbPath)
	var liveCalls atomic.Int32
	freshGot, err := c3.run(context.Background(), "state:local", "local", agyStateReadCacheTTL, agyStateStaleTTL, false, func(context.Context) (*pb.AgyAccountResponse, error) {
		liveCalls.Add(1)
		return respV2, nil
	})
	if err != nil || liveCalls.Load() != 1 || string(freshGot.GetResult().GetUtf8Json()) != string(respV2.Result.Utf8Json) {
		t.Fatalf("expected live fetch after invalidate, calls=%d got=%v err=%v", liveCalls.Load(), freshGot, err)
	}
}
