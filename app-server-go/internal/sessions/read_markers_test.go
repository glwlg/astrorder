package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"astrorder.dev/app-server/internal/application"
	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/config"
	"astrorder.dev/app-server/internal/store"
)

type captureReadMarkerPublisher struct {
	mu     sync.Mutex
	events []struct {
		kind string
		data map[string]any
	}
}

func (p *captureReadMarkerPublisher) Publish(_ context.Context, kind string, data map[string]any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, struct {
		kind string
		data map[string]any
	}{kind: kind, data: data})
	return nil
}

func (p *captureReadMarkerPublisher) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.events)
}

func TestSessionReadMarkersSyncBootstrapMonotonicAndBroadcast(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	pub := &captureReadMarkerPublisher{}
	handler, err := NewHandler(Options{
		Store:      st,
		Authorizer: auth.New(config.Config{BrowserSecret: "fixture"}, nil),
		Publisher:  pub,
	})
	if err != nil {
		t.Fatal(err)
	}

	postMarkers := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/read-markers", bytes.NewBufferString(body))
		r.Header.Set("Authorization", "Bearer fixture")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	// 1. Desktop marks session a::s1 read at cursor 20.
	w1 := postMarkers(`{"markers":{"a::s1":{"notice_key":"n20","cursor":20}}}`)
	if w1.Code != http.StatusOK {
		t.Fatalf("POST read-markers failed: %d %s", w1.Code, w1.Body.String())
	}
	if pub.count() != 1 {
		t.Fatalf("expected 1 broadcast event, got %d", pub.count())
	}

	// 2. Duplicate POST is a no-op with zero extra broadcasts.
	wDup := postMarkers(`{"markers":{"a::s1":{"notice_key":"n20","cursor":20}}}`)
	if wDup.Code != http.StatusOK {
		t.Fatalf("duplicate POST failed: %d %s", wDup.Code, wDup.Body.String())
	}
	if pub.count() != 1 {
		t.Fatalf("expected duplicate POST not to broadcast, got %d", pub.count())
	}

	// 3. Stale device sending older cursor 5 or legacy cursor 0 must NEVER regress cursor 20.
	wStale := postMarkers(`{"markers":{"a::s1":{"notice_key":"n5","cursor":5}}}`)
	if wStale.Code != http.StatusOK {
		t.Fatalf("stale POST failed: %d %s", wStale.Code, wStale.Body.String())
	}
	wLegacy := postMarkers(`{"markers":{"a::s1":"n1"}}`)
	if wLegacy.Code != http.StatusOK {
		t.Fatalf("legacy POST failed: %d %s", wLegacy.Code, wLegacy.Body.String())
	}
	if pub.count() != 1 {
		t.Fatalf("expected stale/legacy writes not to regress or broadcast, got %d", pub.count())
	}

	// 4. Bootstrap includes persisted session_read_markers for newly opened mobile device.
	bootReq := httptest.NewRequest(http.MethodGet, "/api/v1/bootstrap", nil)
	bootReq.Header.Set("Authorization", "Bearer fixture")
	bootRec := httptest.NewRecorder()
	handler.ServeHTTP(bootRec, bootReq)
	if bootRec.Code != http.StatusOK {
		t.Fatalf("bootstrap failed: %d %s", bootRec.Code, bootRec.Body.String())
	}
	var boot struct {
		SessionReadMarkers map[string]SessionReadMarker `json:"session_read_markers"`
	}
	if err := json.Unmarshal(bootRec.Body.Bytes(), &boot); err != nil {
		t.Fatal(err)
	}
	got, ok := boot.SessionReadMarkers["a::s1"]
	if !ok || got.NoticeKey != "n20" || got.Cursor != 20 {
		t.Fatalf("expected bootstrap session_read_markers[a::s1]={n20,20}, got %+v", boot.SessionReadMarkers)
	}

	// 5. Newer notification n35 advances cursor cleanly.
	wAdv := postMarkers(`{"markers":{"a::s1":{"notice_key":"n35","cursor":35},"b::s2":{"notice_key":"nb1","cursor":36}}}`)
	if wAdv.Code != http.StatusOK {
		t.Fatalf("advance POST failed: %d %s", wAdv.Code, wAdv.Body.String())
	}
	if pub.count() != 2 {
		t.Fatalf("expected 2nd broadcast event on advance, got %d", pub.count())
	}

	// 6. GET /api/v1/sessions/read-markers returns both markers.
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/read-markers", nil)
	getReq.Header.Set("Authorization", "Bearer fixture")
	getRec := httptest.NewRecorder()
	handler.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET read-markers failed: %d %s", getRec.Code, getRec.Body.String())
	}
	var fetched struct {
		Markers map[string]SessionReadMarker `json:"markers"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &fetched); err != nil {
		t.Fatal(err)
	}
	if fetched.Markers["a::s1"].NoticeKey != "n35" || fetched.Markers["a::s1"].Cursor != 35 || fetched.Markers["b::s2"].NoticeKey != "nb1" {
		t.Fatalf("unexpected GET markers: %+v", fetched.Markers)
	}
}

func TestSessionReadMarkersConcurrentMultiDeviceMerge(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	hub := application.NewEventHub(st)
	handler, err := NewHandler(Options{
		Store:      st,
		Authorizer: auth.New(config.Config{BrowserSecret: "fixture"}, nil),
		Publisher:  hub,
	})
	if err != nil {
		t.Fatal(err)
	}

	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			payload := fmt.Sprintf(`{"markers":{"agent::s%d":{"notice_key":"n%d","cursor":%d}}}`, idx, idx, idx+1)
			r := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/read-markers", bytes.NewBufferString(payload))
			r.Header.Set("Authorization", "Bearer fixture")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				errs <- fmt.Errorf("worker %d HTTP %d: %s", idx, w.Code, w.Body.String())
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}

	all, err := ReadSessionReadMarkers(context.Background(), st)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != workers {
		t.Fatalf("expected all %d concurrent markers preserved, got %d: %+v", workers, len(all), all)
	}
}
