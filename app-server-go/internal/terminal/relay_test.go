package terminal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/config"
	"astrorder.dev/app-server/internal/daemonclient"
	"astrorder.dev/app-server/internal/store"
	sessiondv1 "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"github.com/coder/websocket"
	"google.golang.org/grpc"
)

type terminalFixture struct {
	sessiondv1.UnimplementedDaemonControlServer
	sessiondv1.UnimplementedTerminalStreamServer
	frames               chan *sessiondv1.TerminalClientFrame
	canceled             chan struct{}
	replayThroughSeq     int64
	outputChunks         []*sessiondv1.TerminalOutput
}

func (f *terminalFixture) GetCapabilities(context.Context, *sessiondv1.GetCapabilitiesRequest) (*sessiondv1.GetCapabilitiesResponse, error) {
	services := []string{}
	for _, name := range []string{"ConnectorIngress", "DaemonControl", "EventStream", "ModelConfig", "OperationQuery", "RuntimeQuery", "SessionControl", "TerminalStream"} {
		services = append(services, "astrorder.sessiond.v1."+name)
	}
	return &sessiondv1.GetCapabilitiesResponse{ProtocolMajor: 1, DaemonId: "fixture", Services: services,
		MaxBusinessBytes:   sessiondv1.ContractLimit_CONTRACT_LIMIT_MAX_COMPAT_BUSINESS_BYTES,
		MaxWireBytes:       sessiondv1.ContractLimit_CONTRACT_LIMIT_MAX_GRPC_WIRE_BYTES,
		EventStreamVersion: sessiondv1.EventStreamVersion_EVENT_STREAM_VERSION_V1, OperationLookup: true,
		CanonicalizationVersions: []sessiondv1.CanonicalizationVersion{sessiondv1.CanonicalizationVersion_CANONICALIZATION_VERSION_LEGACY_JSON_V1}}, nil
}
func (f *terminalFixture) Open(stream grpc.BidiStreamingServer[sessiondv1.TerminalClientFrame, sessiondv1.TerminalServerFrame]) error {
	defer close(f.canceled)
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	f.frames <- first
	if err = stream.Send(&sessiondv1.TerminalServerFrame{TerminalStreamId: first.TerminalStreamId, Frame: &sessiondv1.TerminalServerFrame_Opened{Opened: &sessiondv1.TerminalOpened{Session: first.GetOpen().Session, ReplayThroughChunkSeq: f.replayThroughSeq}}}); err != nil {
		return err
	}
	chunks := f.outputChunks
	if len(chunks) == 0 {
		chunks = []*sessiondv1.TerminalOutput{
			{Data: []byte{0xe4}},
			{Data: []byte{0xb8, 0xad}},
			{Data: []byte{0xff, 'A'}},
		}
	}
	for _, out := range chunks {
		if err = stream.Send(&sessiondv1.TerminalServerFrame{TerminalStreamId: first.TerminalStreamId, Frame: &sessiondv1.TerminalServerFrame_Output{Output: out}}); err != nil {
			return err
		}
	}
	for {
		frame, err := stream.Recv()
		if err != nil {
			return err
		}
		f.frames <- frame
		if frame.GetClose() != nil {
			return stream.Send(&sessiondv1.TerminalServerFrame{TerminalStreamId: first.TerminalStreamId, Frame: &sessiondv1.TerminalServerFrame_Exit{Exit: &sessiondv1.TerminalExit{Cause: sessiondv1.TerminalExitCause_TERMINAL_EXIT_CAUSE_EXPLICIT_CLOSE}}})
		}
	}
}
func TestRelayUsesGRPCAndPreservesSplitUTF8(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fixture := &terminalFixture{frames: make(chan *sessiondv1.TerminalClientFrame, 8), canceled: make(chan struct{})}
	server := grpc.NewServer()
	sessiondv1.RegisterDaemonControlServer(server, fixture)
	sessiondv1.RegisterTerminalStreamServer(server, fixture)
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()
	client, err := daemonclient.Dial(ctx, daemonclient.Config{Target: listener.Addr().String(), Credential: "fixture", RequestTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	relay := &Relay{Client: client, Authorizer: auth.New(config.Config{BrowserSecret: "fixture"}, nil), DefaultWorkspace: t.TempDir()}
	httpServer := httptest.NewServer(relay)
	defer httpServer.Close()
	browser, _, err := websocket.Dial(ctx, strings.Replace(httpServer.URL, "http:", "ws:", 1)+"?token=fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer browser.CloseNow()
	first := <-fixture.frames
	if first.GetOpen() == nil || first.GetOpen().Target.Runtime != sessiondv1.RuntimeKind_RUNTIME_KIND_PTY {
		t.Fatal("missing typed PTY open")
	}
	var output string
	for output != "中�A" {
		_, chunk, err := browser.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		output += string(chunk)
	}
	if err = browser.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":100,"rows":40}`)); err != nil {
		t.Fatal(err)
	}
	frame := <-fixture.frames
	if frame.GetResize().Cols != 100 || frame.GetResize().Rows != 40 {
		t.Fatal("resize lost")
	}
	if err = browser.Write(ctx, websocket.MessageText, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if string((<-fixture.frames).GetInput().Data) != "hello" {
		t.Fatal("input lost")
	}
	_ = browser.CloseNow()
	select {
	case <-fixture.canceled:
	case <-ctx.Done():
		t.Fatal("browser disconnect did not cancel attachment")
	}
	select {
	case frame := <-fixture.frames:
		if frame.GetClose() != nil {
			t.Fatal("disconnect terminated daemon PTY")
		}
	default:
	}
}
func TestResolveRequiresExactAgentForAmbiguousSession(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	for _, agent := range []string{"first", "second"} {
		_, err = st.UpsertSession(ctx, map[string]any{"id": "shared", "agent_id": agent, "title": "", "status": "idle", "workspace": t.TempDir(), "updated_at": time.Now()})
		if err != nil {
			t.Fatal(err)
		}
	}
	relay := &Relay{Store: st}
	request := httptest.NewRequest(http.MethodGet, "/?session_id=shared", nil)
	if _, err = relay.resolve(request); err == nil {
		t.Fatal("ambiguous session accepted")
	}
	request = httptest.NewRequest(http.MethodGet, "/?session_id=shared&agent_id=first", nil)
	open, err := relay.resolve(request)
	if err != nil {
		t.Fatal(err)
	}
	if open.Session.AgentId != nil || !strings.HasPrefix(open.Session.SessionId, "pty-") {
		t.Fatal("new PTY binding must be separate exact runtime identity")
	}
	body, _ := json.Marshal(open)
	if strings.Contains(string(body), "credential") {
		t.Fatal("credential leaked")
	}
	_, _ = io.Discard.Write(body)
}

func startRelayTestServer(t *testing.T, fixture *terminalFixture, authorizer *auth.Authenticator) (*httptest.Server, func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	server := grpc.NewServer()
	sessiondv1.RegisterDaemonControlServer(server, fixture)
	sessiondv1.RegisterTerminalStreamServer(server, fixture)
	go func() { _ = server.Serve(listener) }()
	client, err := daemonclient.Dial(ctx, daemonclient.Config{Target: listener.Addr().String(), Credential: "fixture", RequestTimeout: time.Second})
	if err != nil {
		server.Stop()
		cancel()
		t.Fatal(err)
	}
	relay := &Relay{Client: client, Authorizer: authorizer, DefaultWorkspace: t.TempDir()}
	httpServer := httptest.NewServer(relay)
	cleanup := func() {
		httpServer.Close()
		client.Close()
		server.Stop()
		cancel()
	}
	return httpServer, cleanup
}

func TestRelayRejectsNilAuthorizerAndCSWSHOrigins(t *testing.T) {
	// Fail closed with 503 when Authorizer is nil.
	nilAuthRelay := &Relay{DefaultWorkspace: t.TempDir()}
	rec := httptest.NewRecorder()
	nilAuthRelay.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?token=fixture", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil authorizer status=%d, want 503", rec.Code)
	}

	fixture := &terminalFixture{frames: make(chan *sessiondv1.TerminalClientFrame, 8), canceled: make(chan struct{})}
	authorizer := auth.New(config.Config{BrowserSecret: "fixture"}, nil)
	httpServer, cleanup := startRelayTestServer(t, fixture, authorizer)
	defer cleanup()

	wsURL := strings.Replace(httpServer.URL, "http:", "ws:", 1) + "?token=fixture"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Reject Origin: null (e.g. sandboxed iframe CSWSH).
	_, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"null"}},
	})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("Origin: null expected 403, got err=%v resp=%+v", err, resp)
	}

	// Reject cross-origin CSWSH attempt.
	_, resp, err = websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://evil.example"}},
	})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin expected 403, got err=%v resp=%+v", err, resp)
	}

	// Allow matching same-origin request.
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{httpServer.URL}},
	})
	if err != nil {
		t.Fatalf("same-origin dial failed: %v", err)
	}
	_ = conn.CloseNow()
}

func TestRelayFramedProtocolBinaryPassthroughCursorAndAfter(t *testing.T) {
	for _, protoParam := range []string{"framed", "v2"} {
		t.Run(protoParam, func(t *testing.T) {
			rawBytes := []byte{0xff, 0xfe, 'O', 'K'}
			fixture := &terminalFixture{
				frames:           make(chan *sessiondv1.TerminalClientFrame, 16),
				canceled:         make(chan struct{}),
				replayThroughSeq: 12,
				outputChunks: []*sessiondv1.TerminalOutput{
					{Data: rawBytes, ChunkSeq: 13},
					{Data: []byte("next"), ChunkSeq: 14},
				},
			}
			authorizer := auth.New(config.Config{BrowserSecret: "fixture"}, nil)
			httpServer, cleanup := startRelayTestServer(t, fixture, authorizer)
			defer cleanup()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			wsURL := strings.Replace(httpServer.URL, "http:", "ws:", 1) + "?token=fixture&protocol=" + protoParam + "&after=10"
			browser, _, err := websocket.Dial(ctx, wsURL, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer browser.CloseNow()

			first := <-fixture.frames
			if first.GetReconnectAfterChunkSeq() != 10 {
				t.Fatalf("after=%d, want 10", first.GetReconnectAfterChunkSeq())
			}

			// 1. Opened control event (Text).
			kind, data, err := browser.Read(ctx)
			if err != nil || kind != websocket.MessageText {
				t.Fatalf("opened frame kind=%v err=%v data=%q", kind, err, data)
			}
			var opened openedControlEvent
			if err := json.Unmarshal(data, &opened); err != nil {
				t.Fatal(err)
			}
			if opened.Type != "opened" || opened.StreamID != first.TerminalStreamId || opened.ReplayThroughChunkSeq != 12 {
				t.Fatalf("unexpected opened event: %+v", opened)
			}

			// 2. First raw binary chunk + cursor 13.
			kind, data, err = browser.Read(ctx)
			if err != nil || kind != websocket.MessageBinary || !bytes.Equal(data, rawBytes) {
				t.Fatalf("binary chunk 1 kind=%v data=%x err=%v", kind, data, err)
			}
			kind, data, err = browser.Read(ctx)
			if err != nil || kind != websocket.MessageText {
				t.Fatalf("cursor 1 kind=%v err=%v", kind, err)
			}
			var cur cursorControlEvent
			if err := json.Unmarshal(data, &cur); err != nil || cur.Type != "cursor" || cur.Seq != 13 {
				t.Fatalf("unexpected cursor 1: %q %+v", data, cur)
			}

			// 3. Second binary chunk + cursor 14.
			kind, data, err = browser.Read(ctx)
			if err != nil || kind != websocket.MessageBinary || string(data) != "next" {
				t.Fatalf("binary chunk 2 kind=%v data=%q err=%v", kind, data, err)
			}
			kind, data, err = browser.Read(ctx)
			if err != nil || kind != websocket.MessageText {
				t.Fatalf("cursor 2 kind=%v err=%v", kind, err)
			}
			if err := json.Unmarshal(data, &cur); err != nil || cur.Type != "cursor" || cur.Seq != 14 {
				t.Fatalf("unexpected cursor 2: %q %+v", data, cur)
			}

			// 4. Binary input containing JSON {"type":"close"} MUST be forwarded verbatim as TerminalInput!
			injectedClose := []byte(`{"type":"close"}`)
			if err := browser.Write(ctx, websocket.MessageBinary, injectedClose); err != nil {
				t.Fatal(err)
			}
			frame := <-fixture.frames
			if frame.GetInput() == nil || !bytes.Equal(frame.GetInput().Data, injectedClose) {
				t.Fatalf("binary JSON close was misinterpreted: %+v", frame)
			}

			// 5. Unknown/extra fields in Text control frame must be ignored in framed mode.
			if err := browser.Write(ctx, websocket.MessageText, []byte(`{"type":"close","extra":true}`)); err != nil {
				t.Fatal(err)
			}

			// 6. Strict Text resize control frame succeeds.
			if err := browser.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":120,"rows":36}`)); err != nil {
				t.Fatal(err)
			}
			frame = <-fixture.frames
			if frame.GetResize() == nil || frame.GetResize().Cols != 120 || frame.GetResize().Rows != 36 {
				t.Fatalf("expected resize 120x36, got %+v", frame)
			}

			// 7. Strict Text close triggers TerminalClose and server emits exit control JSON.
			if err := browser.Write(ctx, websocket.MessageText, []byte(`{"type":"close"}`)); err != nil {
				t.Fatal(err)
			}
			frame = <-fixture.frames
			if frame.GetClose() == nil {
				t.Fatalf("expected close frame, got %+v", frame)
			}
			kind, data, err = browser.Read(ctx)
			if err != nil || kind != websocket.MessageText {
				t.Fatalf("exit event kind=%v err=%v data=%q", kind, err, data)
			}
			var exitEvt exitControlEvent
			if err := json.Unmarshal(data, &exitEvt); err != nil || exitEvt.Type != "exit" || exitEvt.Reason != "explicit_close" {
				t.Fatalf("unexpected exit event: %q %+v", data, exitEvt)
			}
		})
	}
}

func TestRelayLegacyModeBinaryPassthroughAndStrictControlJSON(t *testing.T) {
	fixture := &terminalFixture{frames: make(chan *sessiondv1.TerminalClientFrame, 16), canceled: make(chan struct{})}
	authorizer := auth.New(config.Config{BrowserSecret: "fixture"}, nil)
	httpServer, cleanup := startRelayTestServer(t, fixture, authorizer)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	browser, _, err := websocket.Dial(ctx, strings.Replace(httpServer.URL, "http:", "ws:", 1)+"?token=fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer browser.CloseNow()
	<-fixture.frames // open

	// Binary {"type":"close"} in legacy mode is raw input.
	if err := browser.Write(ctx, websocket.MessageBinary, []byte(`{"type":"close"}`)); err != nil {
		t.Fatal(err)
	}
	if frame := <-fixture.frames; frame.GetInput() == nil || string(frame.GetInput().Data) != `{"type":"close"}` {
		t.Fatalf("legacy binary close misinterpreted: %+v", frame)
	}

	// Text with unknown field or 0x0 resize is treated as raw input, not control frame.
	for _, raw := range []string{`{"type":"close","extra":1}`, `{"type":"resize","cols":0,"rows":24}`} {
		if err := browser.Write(ctx, websocket.MessageText, []byte(raw)); err != nil {
			t.Fatal(err)
		}
		if frame := <-fixture.frames; frame.GetInput() == nil || string(frame.GetInput().Data) != raw {
			t.Fatalf("legacy non-strict JSON %q misinterpreted: %+v", raw, frame)
		}
	}
}

func TestResolveTerminalIDIsolationAndWSLDefaultShell(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	_, err = st.UpsertSession(ctx, map[string]any{
		"id":            "sess-wsl",
		"agent_id":      "agent-1",
		"title":         "WSL",
		"status":        "idle",
		"workspace":     "/home/dev/project",
		"connection_id": "wsl:Ubuntu-24.04",
		"updated_at":    time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	relay := &Relay{Store: st, DefaultWorkspace: t.TempDir()}

	// Default (no terminal_id) matches legacy sha256(agentID + "\x00" + sid).
	baseOpen, err := relay.resolve(httptest.NewRequest(http.MethodGet, "/?session_id=sess-wsl&agent_id=agent-1", nil))
	if err != nil {
		t.Fatal(err)
	}
	wantDigest := sha256.Sum256([]byte("agent-1\x00sess-wsl"))
	if wantID := fmt.Sprintf("pty-%x", wantDigest[:24]); baseOpen.Session.SessionId != wantID {
		t.Fatalf("base streamID=%q want %q", baseOpen.Session.SessionId, wantID)
	}
	// WSL with workspace uses default login shell (no hardcoded --exec /bin/sh -l).
	if wantArgs := []string{"-d", "Ubuntu-24.04", "--cd", "/home/dev/project"}; !reflect.DeepEqual(baseOpen.Args, wantArgs) {
		t.Fatalf("wsl args=%q want %q", baseOpen.Args, wantArgs)
	}

	// Standalone WSL without session_id omits --cd and --exec.
	standaloneWSL, err := relay.resolve(httptest.NewRequest(http.MethodGet, "/?environment_id=wsl:Ubuntu-24.04", nil))
	if err != nil {
		t.Fatal(err)
	}
	if wantArgs := []string{"-d", "Ubuntu-24.04"}; !reflect.DeepEqual(standaloneWSL.Args, wantArgs) {
		t.Fatalf("standalone wsl args=%q want %q", standaloneWSL.Args, wantArgs)
	}

	// Distinct terminal_id values isolate PTY stream IDs for the same session.
	tab1, err := relay.resolve(httptest.NewRequest(http.MethodGet, "/?session_id=sess-wsl&agent_id=agent-1&terminal_id=tab-1", nil))
	if err != nil {
		t.Fatal(err)
	}
	tab1Again, err := relay.resolve(httptest.NewRequest(http.MethodGet, "/?session_id=sess-wsl&agent_id=agent-1&terminal_id=%20tab-1%20", nil))
	if err != nil {
		t.Fatal(err)
	}
	tab2, err := relay.resolve(httptest.NewRequest(http.MethodGet, "/?session_id=sess-wsl&agent_id=agent-1&terminal_id=tab-2", nil))
	if err != nil {
		t.Fatal(err)
	}
	if tab1.Session.SessionId != tab1Again.Session.SessionId {
		t.Fatalf("same terminal_id must map to same stream: %q vs %q", tab1.Session.SessionId, tab1Again.Session.SessionId)
	}
	if tab1.Session.SessionId == baseOpen.Session.SessionId || tab1.Session.SessionId == tab2.Session.SessionId {
		t.Fatalf("terminal_id failed to isolate streams: base=%q tab1=%q tab2=%q", baseOpen.Session.SessionId, tab1.Session.SessionId, tab2.Session.SessionId)
	}

	// Reject oversized or control-char terminal_id.
	if _, err := relay.resolve(httptest.NewRequest(http.MethodGet, "/?session_id=sess-wsl&agent_id=agent-1&terminal_id="+strings.Repeat("a", 129), nil)); err == nil {
		t.Fatal("oversized terminal_id accepted")
	}
	if _, err := relay.resolve(httptest.NewRequest(http.MethodGet, "/?session_id=sess-wsl&agent_id=agent-1&terminal_id=bad%0Aid", nil)); err == nil {
		t.Fatal("control char terminal_id accepted")
	}
}
