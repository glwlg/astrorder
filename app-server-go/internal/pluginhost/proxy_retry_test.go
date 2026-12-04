package pluginhost

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestRetryingPluginTransportRetriesTransientGETAndSkipsPOST(t *testing.T) {
	var getAttempts atomic.Int32
	tr := &retryingPluginTransport{
		backoffs: []time.Duration{2 * time.Millisecond, 4 * time.Millisecond, 8 * time.Millisecond},
		base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			n := getAttempts.Add(1)
			if n < 3 {
				return nil, errors.New("dial tcp 127.0.0.1:45555: connect: connection refused")
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("ok")),
				Header:     make(http.Header),
			}, nil
		}),
	}

	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:45555/assets/chunk.js", nil)
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatalf("expected GET to succeed after retries, got err=%v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || getAttempts.Load() != 3 {
		t.Fatalf("expected 3 attempts and HTTP 200, got attempts=%d status=%d", getAttempts.Load(), resp.StatusCode)
	}

	// Non-idempotent POST must NEVER be retried.
	var postAttempts atomic.Int32
	postTr := &retryingPluginTransport{
		backoffs: []time.Duration{2 * time.Millisecond, 4 * time.Millisecond},
		base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			postAttempts.Add(1)
			return nil, errors.New("dial tcp 127.0.0.1:45555: connect: connection refused")
		}),
	}
	postReq, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:45555/api/query", bytes.NewReader([]byte(`{}`)))
	if _, err := postTr.RoundTrip(postReq); err == nil {
		t.Fatal("expected POST error to propagate immediately")
	}
	if postAttempts.Load() != 1 {
		t.Fatalf("POST must not be retried, got attempts=%d", postAttempts.Load())
	}
}

func TestRetryingPluginTransportRespectsContextCancel(t *testing.T) {
	var attempts atomic.Int32
	ctx, cancel := context.WithCancel(t.Context())
	tr := &retryingPluginTransport{
		backoffs: []time.Duration{5 * time.Second},
		base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			attempts.Add(1)
			cancel()
			return nil, errors.New("dial tcp 127.0.0.1:45555: connect: connection refused")
		}),
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:45555/assets/app.js", nil)
	start := time.Now()
	_, err := tr.RoundTrip(req)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if time.Since(start) > 200*time.Millisecond || attempts.Load() != 1 {
		t.Fatalf("expected prompt cancel without sleeping, elapsed=%v attempts=%d", time.Since(start), attempts.Load())
	}
}
