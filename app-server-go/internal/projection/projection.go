package projection

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"astrorder.dev/app-server/internal/daemonclient"
	"astrorder.dev/app-server/internal/notifications"
	"astrorder.dev/app-server/internal/jsoncodec"
	"astrorder.dev/app-server/internal/store"
	sessiondv1 "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var projectionCounter atomic.Int64

// A live gap may be repaired by a fresh subscription using only durable
// checkpoints. Replay gaps remain fatal because the authoritative replay itself
// must be contiguous.
type liveGapError struct {
	err      error
	streamID string
	expected int64
}

func (e *liveGapError) Error() string { return e.err.Error() }
func (e *liveGapError) Unwrap() error { return e.err }

// cursorFastForwardedError signals that the daemon's retention policy evicted
// frames before our durable checkpoint (or the checkpoint was ahead of the daemon
// watermark after journal recovery) and the checkpoint was safely reconciled so a
// fresh subscription can resume cleanly.
type cursorFastForwardedError struct {
	err      error
	streamID string
}

func (e *cursorFastForwardedError) Error() string { return e.err.Error() }
func (e *cursorFastForwardedError) Unwrap() error { return e.err }

// streamOverflowError signals that the daemon's per-subscription live queue
// overflowed. Projection recovers in-place by re-subscribing from its durable
// checkpoints instead of tearing down the daemon client into degraded mode.
type streamOverflowError struct {
	reason        string
	queueCapacity uint32
	lastEmitted   int
}

func (e *streamOverflowError) Error() string {
	if e.reason != "" {
		return fmt.Sprintf("daemon stream overflow (capacity=%d): %s", e.queueCapacity, e.reason)
	}
	return fmt.Sprintf("daemon stream overflow (capacity=%d)", e.queueCapacity)
}

// Publisher broadcasts committed store events without re-inserting them.
type Publisher interface {
	PublishCommitted(events []store.Event)
}

// Projection coordinates gRPC EventStream subscription and WAL checkpointing into the Store.
type Projection struct {
	client    *daemonclient.Client
	store     *store.Store
	publisher Publisher
	projector *store.Projector

	// Per-frame execution context protected by frameMu
	frameMu sync.Mutex
	currCtx context.Context
	currEnv *sessiondv1.EventEnvelope

	// Reconnect tuning
	minBackoff time.Duration
	maxBackoff time.Duration

	mu             sync.Mutex
	running        bool
	retiredStreams map[string]bool
	speeds         *tokenSpeedTracker
	lastErr        error

	registrarMu sync.RWMutex
	registrar   func(agentID, nativeID string)
}

// SetNativeSessionRegistrar sets the callback that lists a native session the
// App does not know yet. It is called from inside a projection transaction, so
// it must return immediately and do its work in the background.
func (p *Projection) SetNativeSessionRegistrar(register func(agentID, nativeID string)) {
	p.registrarMu.Lock()
	p.registrar = register
	p.registrarMu.Unlock()
}

func (p *Projection) nativeRegistrar() func(agentID, nativeID string) {
	p.registrarMu.RLock()
	defer p.registrarMu.RUnlock()
	return p.registrar
}

var (
	ErrUnknownEvent     = errors.New("projection: unknown unhandled event")
	ErrResyncRequired   = errors.New("projection: daemon requested resync")
	ErrNonContiguous    = errors.New("projection: stream sequence non-contiguous")
	ErrInvalidWatermark = errors.New("projection: invalid watermark or epoch mismatch")
	ErrCorruptedFrame   = errors.New("projection: corrupted frame received")
	ErrStorageFailure   = errors.New("projection: storage failure")
	errRetiredStream    = errors.New("projection: retired stream cursor removed from subscription")
)

// New creates a Projection manager bound to client, store, and publisher.
func New(client *daemonclient.Client, st *store.Store, pub Publisher) (*Projection, error) {
	if client == nil {
		return nil, errors.New("daemon client is required")
	}
	if st == nil {
		return nil, errors.New("store is required")
	}
	if pub == nil {
		return nil, errors.New("publisher is required")
	}

	p := &Projection{
		client:         client,
		store:          st,
		publisher:      pub,
		minBackoff:     100 * time.Millisecond,
		maxBackoff:     5 * time.Second,
		retiredStreams: make(map[string]bool),
		speeds:         newTokenSpeedTracker(),
	}

	projName := fmt.Sprintf("daemon-projection-%d", projectionCounter.Add(1))
	projector, err := st.RegisterProjector(projName, func(tx *sql.Tx) ([]store.Event, error) {
		p.frameMu.Lock()
		ctx := p.currCtx
		env := p.currEnv
		p.frameMu.Unlock()
		if env == nil || ctx == nil {
			return nil, errors.New("dynamic projection must be invoked through bound context")
		}
		events, err := p.projectEnvelopeTx(ctx, tx, env)
		if err != nil {
			return nil, err
		}
		notices, err := notifications.Events(ctx, tx, events)
		return append(events, notices...), err
	})
	if err != nil {
		return nil, fmt.Errorf("register frame projector: %w", err)
	}
	p.projector = projector

	return p, nil
}

// Run connects to the daemon EventStream, catches up on replay, advances checkpoints atomically,
// and projects live frames until context is cancelled.
func (p *Projection) Run(ctx context.Context) error {
	return p.RunReady(ctx, nil)
}

// RunReady runs the projection and closes or signals ready when live barrier is verified.
func (p *Projection) RunReady(ctx context.Context, ready chan<- struct{}) error {
	p.mu.Lock()
	if p.running {
		p.mu.Unlock()
		return errors.New("projection is already running")
	}
	p.running = true
	p.mu.Unlock()

	defer func() {
		p.mu.Lock()
		p.running = false
		p.mu.Unlock()
	}()

	backoff := p.minBackoff
	liveGapAttempts := make(map[string]int64)
	const maxExpiredCursorResyncsPerStream = 8
	expiredCursorAttempts := make(map[string]int)
	consecutiveOverflows := 0

	var readyOnce sync.Once
	signalReady := func() {
		p.setLastError(nil)
		backoff = p.minBackoff
		consecutiveOverflows = 0
		clear(expiredCursorAttempts)
		if ready != nil {
			readyOnce.Do(func() {
				select {
				case ready <- struct{}{}:
				default:
				}
			})
		}
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		err := p.runSubscription(ctx, signalReady)
		var gap *liveGapError
		if errors.As(err, &gap) {
			if liveGapAttempts[gap.streamID] == gap.expected {
				return gap.err
			}
			liveGapAttempts[gap.streamID] = gap.expected
			p.setLastError(err)
			slog.WarnContext(ctx, "live event gap; requesting durable replay", "stream_id", gap.streamID, "expected_seq", gap.expected)
			continue
		}
		var overflow *streamOverflowError
		if errors.As(err, &overflow) {
			consecutiveOverflows++
			slog.WarnContext(ctx, "daemon event stream overflow; re-subscribing from durable checkpoints",
				"queue_capacity", overflow.queueCapacity,
				"last_emitted_streams", overflow.lastEmitted,
				"reason", overflow.reason,
				"consecutive_overflows", consecutiveOverflows,
			)
			if consecutiveOverflows == 1 {
				continue
			}
			pause := 50 * time.Millisecond
			for i := 2; i < consecutiveOverflows && pause < time.Second; i++ {
				pause *= 2
			}
			if pause > time.Second {
				pause = time.Second
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(pause):
			}
			continue
		}
		var fastFwd *cursorFastForwardedError
		if errors.As(err, &fastFwd) {
			expiredCursorAttempts[fastFwd.streamID]++
			if expiredCursorAttempts[fastFwd.streamID] > maxExpiredCursorResyncsPerStream {
				p.setLastError(fastFwd.err)
				return fastFwd.err
			}
			continue
		}
		if errors.Is(err, errRetiredStream) {
			// Only the confirmed unknown stream is omitted on the next read-only
			// subscription. Persisted history and all other cursors are retained.
			continue
		}
		if err == nil {
			// On clean EOF from server, reconnect read-only subscription unless ctx done
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
				// Reconnect loop continues
			}
		} else if errors.Is(err, context.Canceled) || status.Code(err) == codes.Canceled {
			return nil
		} else if isFatalProjectionError(err) {
			p.setLastError(err)
			// Actionable/fatal errors that must not be blindly retried
			return err
		} else {
			p.setLastError(err)
		}

		// Controlled reconnect with bounded jitter
		jitter := time.Duration(rand.Int63n(int64(backoff) / 2))
		sleepDuration := backoff + jitter
		if err != nil {
			slog.WarnContext(ctx, "daemon projection subscription error; retrying", "error", err, "backoff", sleepDuration.String())
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(sleepDuration):
		}

		backoff *= 2
		if backoff > p.maxBackoff {
			backoff = p.maxBackoff
		}
	}
}

// LastError returns the most recent non-canceled projection subscription error
// observed before live-ready (or during reconnects).
func (p *Projection) LastError() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastErr
}

func (p *Projection) setLastError(err error) {
	p.mu.Lock()
	p.lastErr = err
	p.mu.Unlock()
}

// IsFatalProjectionError tests if an error represents an unrecoverable projection issue.
func IsFatalProjectionError(err error) bool {
	return isFatalProjectionError(err)
}

func isFatalProjectionError(err error) bool {
	if errors.Is(err, ErrUnknownEvent) ||
		errors.Is(err, ErrResyncRequired) ||
		errors.Is(err, ErrNonContiguous) ||
		errors.Is(err, ErrInvalidWatermark) ||
		errors.Is(err, ErrCorruptedFrame) ||
		errors.Is(err, ErrStorageFailure) {
		return true
	}
	switch status.Code(err) {
	case codes.Unauthenticated, codes.PermissionDenied, codes.InvalidArgument,
		codes.FailedPrecondition, codes.Unimplemented:
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "unknown event") ||
		strings.Contains(msg, "resync required") ||
		strings.Contains(msg, "non-contiguous") ||
		strings.Contains(msg, "corrupted") ||
		strings.Contains(msg, "storage failure")
}

// runSubscription runs a single EventStream subscription session.
func (p *Projection) runSubscription(ctx context.Context, signalReady func()) error {
	epoch := p.client.DaemonID()
	if epoch == "" {
		return errors.New("client daemon ID is empty")
	}

	checkpoints, err := p.store.ListCheckpoints(ctx, epoch)
	if err != nil {
		return fmt.Errorf("list checkpoints: %w", err)
	}
	for streamID := range p.retiredStreams {
		delete(checkpoints, streamID)
	}

	cursors := make([]*sessiondv1.SessionCursor, 0, len(checkpoints))
	for streamID, seq := range checkpoints {
		cursors = append(cursors, &sessiondv1.SessionCursor{
			Session:    &sessiondv1.SessionRef{SessionId: streamID},
			AfterSeqId: seq,
		})
	}

	subReq := &sessiondv1.SubscribeRequest{
		ExpectedDaemonId: &epoch,
		Cursors:          cursors,
		IncludeSnapshot:  true,
		ReplayPageSize:   256,
	}

	subCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	unregister := p.client.RegisterSubscription(cancel)
	defer unregister()

	stream, err := p.client.Events.Subscribe(subCtx, subReq)
	if err != nil {
		return fmt.Errorf("subscribe event stream: %w", err)
	}

	var liveBarrierPassed bool
	var snapshotReceived bool
	watermarks := make(map[string]int64)

	// Local cache of expected next sequences
	expectedSeq := make(map[string]int64)
	for streamID, seq := range checkpoints {
		expectedSeq[streamID] = seq + 1
	}

	for {
		frame, err := stream.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) || status.Code(err) == codes.Canceled {
				return nil
			}
			return err
		}

		switch f := frame.GetFrame().(type) {
		case *sessiondv1.EventStreamFrame_Snapshot:
			if liveBarrierPassed {
				return fmt.Errorf("%w: snapshot received after live ready", ErrCorruptedFrame)
			}
			if snapshotReceived {
				return fmt.Errorf("%w: duplicate snapshot frame", ErrCorruptedFrame)
			}
			snapshotReceived = true
			snap := f.Snapshot
			if snap == nil {
				return fmt.Errorf("%w: nil snapshot frame", ErrCorruptedFrame)
			}
			if snap.GetDaemonId() != epoch {
				return fmt.Errorf("%w: snapshot daemon ID %s != epoch %s", ErrInvalidWatermark, snap.GetDaemonId(), epoch)
			}
			for _, sess := range snap.GetSessions() {
				sid := sess.GetSession().GetSessionId()
				if sid != "" {
					if p.retiredStreams[sid] {
						return fmt.Errorf("%w: retired stream identity was reused: %s", ErrInvalidWatermark, sid)
					}
					watermarks[sid] = sess.GetReplayThroughSeqId()
					// Check that current stored checkpoint doesn't exceed watermark
					if cp, ok := checkpoints[sid]; ok && cp > sess.GetReplayThroughSeqId() {
						return fmt.Errorf("%w: store checkpoint %d exceeds daemon watermark %d for session %s",
							ErrInvalidWatermark, cp, sess.GetReplayThroughSeqId(), sid)
					}
				}
			}

		case *sessiondv1.EventStreamFrame_Replay:
			if liveBarrierPassed {
				return fmt.Errorf("%w: replay received after live ready", ErrCorruptedFrame)
			}
			if !snapshotReceived {
				return fmt.Errorf("%w: replay arrived before snapshot", ErrCorruptedFrame)
			}
			sid := f.Replay.GetSession().GetSessionId()
			wm, exists := watermarks[sid]
			if !exists {
				return fmt.Errorf("%w: replay session %s missing in snapshot watermarks", ErrInvalidWatermark, sid)
			}
			if f.Replay.GetSeqId() > wm {
				return fmt.Errorf("%w: replay seq %d exceeds snapshot watermark %d for session %s",
					ErrInvalidWatermark, f.Replay.GetSeqId(), wm, sid)
			}
			if err := p.processEnvelope(ctx, epoch, f.Replay, expectedSeq); err != nil {
				return err
			}

		case *sessiondv1.EventStreamFrame_LiveReady:
			if !snapshotReceived {
				return fmt.Errorf("%w: live ready arrived without snapshot", ErrCorruptedFrame)
			}
			ready := f.LiveReady
			if ready == nil || ready.GetDaemonId() != epoch {
				return fmt.Errorf("%w: live ready daemon ID %v != epoch %s", ErrInvalidWatermark, ready.GetDaemonId(), epoch)
			}
			// Verify all frozen snapshot watermarks are matched exactly and all streams caught up
			readyWatermarks := make(map[string]int64, len(ready.GetWatermarks()))
			for _, wm := range ready.GetWatermarks() {
				sid := wm.GetSession().GetSessionId()
				if sid != "" {
					readyWatermarks[sid] = wm.GetReplayThroughSeqId()
				}
			}
			for sid, expectedThrough := range watermarks {
				actualThrough, ok := readyWatermarks[sid]
				if !ok || actualThrough != expectedThrough {
					return fmt.Errorf("%w: live ready watermark mismatch for session %s (expected %d, got %d)",
						ErrInvalidWatermark, sid, expectedThrough, actualThrough)
				}
				// Verify store checkpoint reached watermark
				cp, err := p.store.GetCheckpoint(ctx, epoch, sid)
				if err != nil {
					return fmt.Errorf("get checkpoint verification: %w", err)
				}
				if cp < expectedThrough {
					return fmt.Errorf("%w: stream %s checkpoint %d lagged behind watermark %d at live ready",
						ErrNonContiguous, sid, cp, expectedThrough)
				}
			}
			liveBarrierPassed = true
			if signalReady != nil {
				signalReady()
			}

		case *sessiondv1.EventStreamFrame_Live:
			if !liveBarrierPassed {
				return fmt.Errorf("%w: live event arrived before live ready barrier", ErrCorruptedFrame)
			}
			if err := p.processEnvelope(ctx, epoch, f.Live, expectedSeq); err != nil {
				if errors.Is(err, ErrNonContiguous) {
					sid := f.Live.GetSession().GetSessionId()
					return &liveGapError{err: err, streamID: sid, expected: expectedSeq[sid]}
				}
				return err
			}

		case *sessiondv1.EventStreamFrame_ResyncRequired:
			resync := f.ResyncRequired
			if resync != nil && resync.Reason == sessiondv1.ResyncReason_RESYNC_REASON_UNKNOWN_SESSION && !snapshotReceived && !liveBarrierPassed {
				sid := resync.GetSession().GetSessionId()
				requested, exists := checkpoints[sid]
				currentEpoch := resync.GetCurrentDaemonId()
				if sid != "" && exists && !p.retiredStreams[sid] && requested == resync.RequestedAfterSeqId && resync.MinRetainedSeqId == 0 && resync.CommittedThroughSeqId == 0 && (currentEpoch == "" || currentEpoch == epoch) {
					p.retiredStreams[sid] = true
					return errRetiredStream
				}
			}
			if resync != nil && resync.Reason == sessiondv1.ResyncReason_RESYNC_REASON_CURSOR_EXPIRED && !liveBarrierPassed {
				sid := resync.GetSession().GetSessionId()
				currentEpoch := resync.GetCurrentDaemonId()
				minRetained := resync.GetMinRetainedSeqId()
				committedThrough := resync.GetCommittedThroughSeqId()
				targetAfter := minRetained - 1
				if sid != "" && !p.retiredStreams[sid] && (currentEpoch == "" || currentEpoch == epoch) {
					currentCP, cpErr := p.store.GetCheckpoint(ctx, epoch, sid)
					if cpErr != nil {
						return fmt.Errorf("get checkpoint for expired cursor recovery: %w", cpErr)
					}
					if minRetained > 1 && targetAfter <= committedThrough &&
						resync.GetRequestedAfterSeqId() == currentCP && targetAfter > currentCP {
						if _, setErr := p.store.SetCheckpoint(ctx, epoch, sid, targetAfter); setErr != nil {
							return fmt.Errorf("advance retention-expired checkpoint for %s: %w", sid, setErr)
						}
						slog.WarnContext(ctx, "daemon retention expired projection cursor; fast-forwarding checkpoint to retained window",
							"stream_id", sid,
							"daemon_id", epoch,
							"previous_seq", currentCP,
							"new_seq", targetAfter,
							"min_retained_seq", minRetained,
							"committed_through_seq", committedThrough,
						)
						return &cursorFastForwardedError{
							streamID: sid,
							err:      fmt.Errorf("%w: reason=%s stream=%s", ErrResyncRequired, resync.GetReason(), sid),
						}
					}
					// Cursor ahead of daemon watermark (e.g. daemon journal rebuilt or restored):
					// atomically reset the stream checkpoint to committedThrough and mark matching
					// session history stale so native history is re-read instead of infinite degraded loops.
					if committedThrough >= 0 && resync.GetRequestedAfterSeqId() == currentCP && currentCP > committedThrough {
						if resetErr := p.resetAheadCheckpoint(ctx, epoch, sid, committedThrough); resetErr != nil {
							return fmt.Errorf("reset ahead checkpoint for %s: %w", sid, resetErr)
						}
						slog.WarnContext(ctx, "projection cursor ahead of daemon watermark; resetting checkpoint and marking history stale",
							"stream_id", sid,
							"daemon_id", epoch,
							"previous_seq", currentCP,
							"new_seq", committedThrough,
							"min_retained_seq", minRetained,
						)
						return &cursorFastForwardedError{
							streamID: sid,
							err:      fmt.Errorf("%w: reason=%s stream=%s", ErrResyncRequired, resync.GetReason(), sid),
						}
					}
				}
			}
			// Fail clearly without advancing checkpoint
			return fmt.Errorf("%w: reason=%s stream=%s", ErrResyncRequired, resync.GetReason(), resync.GetSession().GetSessionId())

		case *sessiondv1.EventStreamFrame_Overflow:
			ov := f.Overflow
			return &streamOverflowError{
				reason:        ov.GetReason(),
				queueCapacity: ov.GetQueueCapacity(),
				lastEmitted:   len(ov.GetLastEmitted()),
			}

		default:
			return fmt.Errorf("%w: unrecognized stream frame type", ErrCorruptedFrame)
		}
	}
}

func (p *Projection) resetAheadCheckpoint(ctx context.Context, epoch, streamID string, seq int64) error {
	return p.store.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO daemon_checkpoints(daemon_id,session_id,seq_id,updated_at)
			 VALUES(?,?,?,datetime('now'))
			 ON CONFLICT(daemon_id,session_id) DO UPDATE SET seq_id=excluded.seq_id,updated_at=excluded.updated_at`,
			epoch, streamID, seq,
		); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE sessions SET history_state='stale' WHERE id=? OR source_session_id=?`,
			streamID, streamID,
		); err != nil {
			return err
		}
		return nil
	})
}

func (p *Projection) processEnvelope(
	ctx context.Context,
	epoch string,
	env *sessiondv1.EventEnvelope,
	expectedSeq map[string]int64,
) error {
	if env == nil {
		return fmt.Errorf("%w: nil envelope", ErrCorruptedFrame)
	}
	if env.GetDaemonId() != epoch {
		return fmt.Errorf("%w: envelope daemon ID %s != expected epoch %s", ErrCorruptedFrame, env.GetDaemonId(), epoch)
	}
	sessionRef := env.GetSession()
	if sessionRef == nil || sessionRef.GetSessionId() == "" {
		return fmt.Errorf("%w: missing session reference in envelope", ErrCorruptedFrame)
	}
	streamID := sessionRef.GetSessionId()
	if p.retiredStreams[streamID] {
		cp, err := p.store.GetCheckpoint(ctx, epoch, streamID)
		if err != nil {
			return err
		}
		// A legacy suspended stream may return with its original durable
		// sequence. Accept only the exact next frame, never a reset or gap.
		if cp <= 0 || env.GetSeqId() != cp+1 || env.GetEventType() != "session.resumed" {
			return fmt.Errorf("%w: retired stream identity was reused: %s", ErrInvalidWatermark, streamID)
		}
		delete(p.retiredStreams, streamID)
		expectedSeq[streamID] = cp + 1
	}
	seqID := env.GetSeqId()
	if seqID <= 0 {
		return fmt.Errorf("%w: invalid non-positive seq_id %d", ErrCorruptedFrame, seqID)
	}

	exp, ok := expectedSeq[streamID]
	if !ok {
		// Look up existing durable checkpoint
		cp, err := p.store.GetCheckpoint(ctx, epoch, streamID)
		if err != nil {
			return fmt.Errorf("get checkpoint: %w", err)
		}
		exp = cp + 1
		expectedSeq[streamID] = exp
	}

	if seqID < exp {
		// Idempotent duplicate: seq already applied
		return nil
	}
	if seqID > exp {
		return fmt.Errorf("%w: stream %s expected seq %d but got %d", ErrNonContiguous, streamID, exp, seqID)
	}

	// Bind frame and context safely for single reusable projector
	p.frameMu.Lock()
	p.currCtx = ctx
	p.currEnv = env
	p.frameMu.Unlock()

	committed, err := p.store.ApplyFrame(ctx, epoch, streamID, seqID, p.projector)

	p.frameMu.Lock()
	p.currCtx = nil
	p.currEnv = nil
	p.frameMu.Unlock()

	if err != nil {
		return fmt.Errorf("apply frame: %w", err)
	}

	expectedSeq[streamID] = seqID + 1

	if len(committed) > 0 && p.publisher != nil {
		p.publisher.PublishCommitted(committed)
	}

	return nil
}

// projectEnvelopeTx parses and projects one daemon event inside the store.ApplyFrame transaction.
func (p *Projection) projectEnvelopeTx(ctx context.Context, tx *sql.Tx, env *sessiondv1.EventEnvelope) ([]store.Event, error) {
	var activityTime time.Time
	if env.GetTimestampUnixMicros() > 0 {
		activityTime = time.UnixMicro(env.GetTimestampUnixMicros()).UTC()
	}
	ctx = context.WithValue(ctx, activityTimeKey{}, activityTime)
	if p.speeds != nil {
		ctx = context.WithValue(ctx, speedTrackerKey{}, p.speeds)
	}
	eventType := env.GetEventType()
	if eventType == "" {
		return nil, fmt.Errorf("%w: empty event_type", ErrCorruptedFrame)
	}

	streamID := env.GetSession().GetSessionId()
	agentID := env.GetSession().GetAgentId()

	payloadMap, err := parseNativePayload(env)
	if err != nil {
		return nil, fmt.Errorf("parse native payload: %w", err)
	}

	events, err := p.dispatchEnvelopeTx(ctx, tx, eventType, streamID, agentID, payloadMap, env)
	if err == nil && len(events) > 0 && isPrivateSelfSessionTx(ctx, tx, agentID, streamID, payloadMap) {
		return nil, nil
	}
	if err == nil && p.speeds != nil && len(events) > 0 {
		p.speeds.ObserveEvents(events, activityTime)
	}
	return events, err
}

// isPrivateSelfSessionTx checks whether an event belongs to a private Noosphere
// digital twin native session (either persisted native_kind='noosphere_self' or
// workspace under noosphere-self) so zero private events reach public EventHub.
func isPrivateSelfSessionTx(ctx context.Context, tx *sql.Tx, agentID, sessionID string, payload map[string]any) bool {
	if payload != nil {
		if ws, _ := payload["workspace"].(string); store.IsPrivateNoosphereSelfWorkspace(ws) {
			return true
		}
		if data, ok := payload["data"].(map[string]any); ok {
			if ws, _ := data["workspace"].(string); store.IsPrivateNoosphereSelfWorkspace(ws) {
				return true
			}
			if nk, _ := data["native_kind"].(string); strings.EqualFold(strings.TrimSpace(nk), store.PrivateNoosphereSelfKind) {
				return true
			}
		}
	}
	if sessionID == "" {
		return false
	}
	var nativeKind, ws string
	var err error
	if agentID != "" {
		err = tx.QueryRowContext(ctx, `SELECT COALESCE(native_kind,''), COALESCE(workspace,'') FROM sessions WHERE agent_id=? AND id=?`, agentID, sessionID).Scan(&nativeKind, &ws)
	} else {
		err = tx.QueryRowContext(ctx, `SELECT COALESCE(native_kind,''), COALESCE(workspace,'') FROM sessions WHERE id=? ORDER BY row_id DESC LIMIT 1`, sessionID).Scan(&nativeKind, &ws)
	}
	if err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(nativeKind), store.PrivateNoosphereSelfKind) || store.IsPrivateNoosphereSelfWorkspace(ws)
}

func (p *Projection) dispatchEnvelopeTx(
	ctx context.Context,
	tx *sql.Tx,
	eventType, streamID, agentID string,
	payloadMap map[string]any,
	env *sessiondv1.EventEnvelope,
) ([]store.Event, error) {

	switch eventType {
	case "connector.hello":
		return projectConnectorHelloTx(ctx, tx, payloadMap)

	case "connector.event":
		return projectConnectorEventTx(ctx, tx, streamID, agentID, payloadMap)

	case "native.activity":
		events, unknown, err := projectNativeActivity(ctx, tx, streamID, agentID, payloadMap)
		if err == nil && unknown != nil {
			if register := p.nativeRegistrar(); register != nil {
				register(unknown.AgentID, unknown.NativeID)
			}
		}
		return events, err

	case "runtime.owner":
		return projectRuntimeOwnerTx(ctx, tx, streamID, payloadMap, env.GetRuntimeOwner())

	case "runtime.ownership_lost":
		return projectOwnershipLostTx(ctx, tx, streamID, payloadMap, env.GetOwnershipLost())

	case "codex.notification":
		return projectCodexNotificationWithStatusTx(ctx, tx, streamID, agentID, payloadMap, env.GetStatus())

	case "codex.command_complete":
		return projectCodexCommandCompleteTx(ctx, tx, streamID, payloadMap)

	case "hermes.command_complete":
		return projectHermesCommandCompleteTx(ctx, tx, streamID, payloadMap, env.GetStatus())

	case "hermes.compaction":
		return projectHermesCompactionTx(ctx, tx, streamID, payloadMap)

	case "hermes.approval_request":
		return projectHermesApprovalRequestTx(ctx, tx, streamID, payloadMap)
	case "hermes.approval_resolved":
		return projectHermesApprovalResolvedTx(ctx, tx, streamID, payloadMap, env.GetStatus())

	case "hermes.stream", "hermes.notification":
		return projectHermesStreamTx(ctx, tx, streamID, payloadMap)

	case "grok.notification":
		return projectGrokNotificationTx(ctx, tx, streamID, payloadMap)

	case "grok.approval_resolved":
		return projectGrokApprovalResolvedTx(ctx, tx, streamID, payloadMap, env.GetStatus())

	case "grok.completed":
		return projectGrokCompletedTx(ctx, tx, streamID, payloadMap)

	case "token.usage", "token_metrics":
		return projectTokenMetricsTx(ctx, tx, streamID, agentID, payloadMap)

	case "task.upsert", "tasks.upsert":
		return projectTaskUpsertTx(ctx, tx, streamID, agentID, payloadMap)

	case "session.active":
		return projectSimpleSessionStatusTx(ctx, tx, streamID, agentID, "running", "session.active", payloadMap)

	case "session.idle":
		return projectSimpleSessionStatusTx(ctx, tx, streamID, agentID, "idle", "session.idle", payloadMap)

	case "session.resumed":
		return nil, nil // journal lifecycle marker; native attachment follows

	case "session.started":
		return []store.Event{{
			ID:        fmt.Sprintf("session-started-%s-%d", streamID, time.Now().UnixNano()),
			Type:      "session.started",
			SessionID: streamID,
			Data:      payloadMap,
		}}, nil

	case "session.error":
		return projectSimpleSessionStatusTx(ctx, tx, streamID, agentID, "error", "session.error", payloadMap)

	// Benign/stateless native frames that do not mutate business tables but must advance WAL checkpoint safely
	case "pty.output", "pty.closed", "terminal.output", "ping":
		return nil, nil

	default:
		return nil, fmt.Errorf("%w: %s", ErrUnknownEvent, eventType)
	}
}

type sessionIdentity struct {
	AgentID   string
	SessionID string
}

func resolveSessionIdentity(ctx context.Context, tx *sql.Tx, streamID, explicitAgentID, explicitSessionID string) (*sessionIdentity, error) {
	sid := explicitSessionID
	if sid == "" {
		sid = streamID
	}
	aid := explicitAgentID

	if aid != "" && sid != "" {
		return &sessionIdentity{AgentID: aid, SessionID: sid}, nil
	}

	if sid != "" {
		rows, err := queryRows(ctx, tx, "SELECT agent_id, id, control_state FROM sessions WHERE id=? OR source_session_id=?", sid, sid)
		if err != nil {
			return nil, fmt.Errorf("query session identity: %w", err)
		}
		if len(rows) == 1 {
			return &sessionIdentity{
				AgentID:   fmt.Sprint(rows[0]["agent_id"]),
				SessionID: fmt.Sprint(rows[0]["id"]),
			}, nil
		}
		if len(rows) > 1 {
			var owned []map[string]any
			for _, r := range rows {
				if fmt.Sprint(r["control_state"]) == "owned" {
					owned = append(owned, r)
				}
			}
			if len(owned) == 1 {
				return &sessionIdentity{
					AgentID:   fmt.Sprint(owned[0]["agent_id"]),
					SessionID: fmt.Sprint(owned[0]["id"]),
				}, nil
			}
			if len(owned) > 1 {
				target := owned[0]
				if explicitAgentID != "" {
					for _, r := range owned {
						if fmt.Sprint(r["agent_id"]) == explicitAgentID {
							target = r
							break
						}
					}
				}
				slog.WarnContext(ctx, "ambiguous session identity resolved via fallback",
					"session_id", sid,
					"chosen_agent_id", target["agent_id"],
					"candidates", len(owned),
				)
				return &sessionIdentity{
					AgentID:   fmt.Sprint(target["agent_id"]),
					SessionID: fmt.Sprint(target["id"]),
				}, nil
			}
			target := rows[0]
			if explicitAgentID != "" {
				for _, r := range rows {
					if fmt.Sprint(r["agent_id"]) == explicitAgentID {
						target = r
						break
					}
				}
			}
			slog.WarnContext(ctx, "ambiguous session identity resolved via fallback (no owned state)",
				"session_id", sid,
				"chosen_agent_id", target["agent_id"],
				"candidates", len(rows),
			)
			return &sessionIdentity{
				AgentID:   fmt.Sprint(target["agent_id"]),
				SessionID: fmt.Sprint(target["id"]),
			}, nil
		}
	}

	if aid != "" {
		return &sessionIdentity{AgentID: aid, SessionID: sid}, nil
	}

	return nil, nil
}

func queryRows(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]map[string]any, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}

	result := make([]map[string]any, 0)
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(columns))
		for i, col := range columns {
			val := values[i]
			if b, ok := val.([]byte); ok {
				val = string(b)
			}
			if isJSONColumn(col) && val != nil {
				if s, ok := val.(string); ok && s != "" {
					var decoded any
					dec := json.NewDecoder(strings.NewReader(s))
					dec.UseNumber()
					if err := dec.Decode(&decoded); err == nil {
						val = decoded
					}
				}
			}
			row[col] = val
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func isJSONColumn(name string) bool {
	switch name {
	case "attachments", "capabilities", "data", "details", "logs", "progress", "runtime_owner", "tool", "value", "baseline_ids":
		return true
	default:
		return false
	}
}

func stringValue(payload map[string]any, key string, required bool) (string, error) {
	if v, ok := payload[key]; ok && v != nil {
		s := fmt.Sprint(v)
		if required && strings.TrimSpace(s) == "" {
			return "", fmt.Errorf("%s is required", key)
		}
		return s, nil
	}
	if required {
		return "", fmt.Errorf("%s is required", key)
	}
	return "", nil
}

func payloadStringDefault(payload map[string]any, key, fallback string) string {
	if v, ok := payload[key]; ok && v != nil {
		s := fmt.Sprint(v)
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return fallback
}

func nullablePayload(payload map[string]any, key string) any {
	if v, ok := payload[key]; ok && v != nil {
		if s, ok := v.(string); ok && s == "" {
			return nil
		}
		return v
	}
	return nil
}

func preserveNilPayload(payload map[string]any, key string, fallback any) any {
	if v, ok := payload[key]; ok && v != nil {
		return v
	}
	return fallback
}

func preserveEmptyPayload(payload map[string]any, key string, fallback any) any {
	if v, ok := payload[key]; ok && v != nil {
		s := fmt.Sprint(v)
		if s != "" {
			return s
		}
	}
	return fallback
}

func isPlaceholderTitle(title, id string) bool {
	return store.IsPlaceholderSessionTitle(title, id)
}

// canUpgradeProjectedSessionTitleTx matches sessions.canUpgradeSessionTitle:
// incoming native catalog/event titles may replace placeholders or our own
// auto-generated (fallback/llm) titles, never a user's manual rename or an
// already-established Astrorder session title.
func canUpgradeProjectedSessionTitleTx(ctx context.Context, tx *sql.Tx, agentID, sessionID, existingTitle string) bool {
	if isPlaceholderTitle(existingTitle, sessionID) {
		return true
	}
	var raw string
	err := tx.QueryRowContext(ctx, `SELECT value FROM workspace_preferences WHERE "key"=?`, store.SessionTitleKey(agentID, sessionID)).Scan(&raw)
	if err != nil {
		return false
	}
	var marker struct {
		Title  string `json:"title"`
		Source string `json:"source"`
	}
	if json.Unmarshal([]byte(raw), &marker) != nil {
		return false
	}
	return marker.Title == existingTitle && (marker.Source == "fallback" || marker.Source == "llm")
}

func truncateCodepoints(s string, max int) string {
	runes := []rune(s)
	if len(runes) > max {
		return string(runes[:max])
	}
	return s
}

func findMatchingApprovalID(ctx context.Context, tx *sql.Tx, agentID, sessionID string, reqID any) (string, error) {
	rows, err := queryRows(ctx, tx, `SELECT value FROM workspace_preferences WHERE "key" >= 'approval:' AND "key" < 'approval;'`)
	if err != nil {
		return "", fmt.Errorf("query approval preferences: %w", err)
	}
	target, err := json.Marshal(reqID)
	if err != nil {
		return "", err
	}
	matched := ""
	for _, row := range rows {
		val, ok := row["value"].(map[string]any)
		if !ok {
			continue
		}
		if val["agent_id"] != agentID || val["session_id"] != sessionID || val["state"] != "pending" {
			continue
		}
		if nid, ok := val["native_id"]; ok {
			encoded, err := json.Marshal(nid)
			if err != nil {
				return "", err
			}
			if bytes.Equal(encoded, target) {
				id, _ := val["id"].(string)
				if matched != "" && matched != id {
					return "", fmt.Errorf("%w: ambiguous native approval identity", ErrCorruptedFrame)
				}
				matched = id
			}
		}
	}
	return matched, nil
}

func hasOtherPendingApprovalTx(ctx context.Context, tx *sql.Tx, agentID, sessionID, excludeID string) (bool, error) {
	rows, err := queryRows(ctx, tx, `SELECT value FROM workspace_preferences WHERE "key" >= 'approval:' AND "key" < 'approval;'`)
	if err != nil {
		return false, fmt.Errorf("query pending approval preferences: %w", err)
	}
	for _, row := range rows {
		val, ok := row["value"].(map[string]any)
		if !ok {
			continue
		}
		if val["agent_id"] == agentID && val["session_id"] == sessionID && val["state"] == "pending" {
			id, _ := val["id"].(string)
			if excludeID == "" || id != excludeID {
				return true, nil
			}
		}
	}
	return false, nil
}

func projectSimpleSessionStatusTx(
	ctx context.Context,
	tx *sql.Tx,
	streamID, agentID, newStatus, eventType string,
	payload map[string]any,
) ([]store.Event, error) {
	sid, _ := payload["session_id"].(string)
	if sid == "" {
		sid = streamID
	}
	aid, _ := payload["agent_id"].(string)
	if aid == "" {
		aid = agentID
	}

	ident, err := resolveSessionIdentity(ctx, tx, streamID, aid, sid)
	if err != nil {
		return nil, err
	}
	if ident == nil {
		return nil, nil
	}

	if newStatus == "error" && isSessionSleptTx(ctx, tx, ident.AgentID, ident.SessionID) {
		newStatus = "idle"
	}

	err = updateSessionStatusTx(ctx, tx, ident.AgentID, ident.SessionID, newStatus)
	if err != nil {
		return nil, fmt.Errorf("update session status %s: %w", newStatus, err)
	}

	var events []store.Event
	if newStatus == "error" {
		if cleanup, cErr := cleanupPendingApprovalsTx(ctx, tx, ident.AgentID, ident.SessionID, "rejected"); cErr != nil {
			return nil, fmt.Errorf("cleanup pending approvals on session error: %w", cErr)
		} else {
			events = append(events, cleanup...)
		}
		errMsg := extractErrorSummary(payload)
		cmdID, _ := payload["command_id"].(string)
		failedIDs := map[string]bool{}
		if cmdID != "" {
			if res, uErr := tx.ExecContext(ctx,
				`UPDATE commands SET state='failed',error=?,updated_at=datetime('now')
				 WHERE agent_id=? AND session_id=? AND id=? AND state NOT IN ('completed','failed','cancelled')`,
				errMsg, ident.AgentID, ident.SessionID, cmdID,
			); uErr == nil {
				if n, _ := res.RowsAffected(); n > 0 {
					failedIDs[cmdID] = true
				}
			}
		}
		if activeRows, qErr := queryRows(ctx, tx,
			`SELECT id FROM commands WHERE agent_id=? AND session_id=? AND (state='running' OR (state IN ('received','queued','accepted') AND action NOT IN ('stop','approve','cancel')))`,
			ident.AgentID, ident.SessionID,
		); qErr == nil && len(activeRows) > 0 {
			if _, uErr := tx.ExecContext(ctx,
				`UPDATE commands SET state='failed',error=?,updated_at=datetime('now')
				 WHERE agent_id=? AND session_id=? AND (state='running' OR (state IN ('received','queued','accepted') AND action NOT IN ('stop','approve','cancel')))`,
				errMsg, ident.AgentID, ident.SessionID,
			); uErr == nil {
				for _, row := range activeRows {
					if id := fmt.Sprint(row["id"]); id != "" {
						failedIDs[id] = true
					}
				}
			}
		}
		for id := range failedIDs {
			if cmdRows, qErr := queryRows(ctx, tx, "SELECT * FROM commands WHERE agent_id=? AND session_id=? AND id=?", ident.AgentID, ident.SessionID, id); qErr == nil && len(cmdRows) > 0 {
				events = append(events, store.Event{
					ID:        nextProjectionEventID("cmd-" + id),
					Type:      "command.upsert",
					AgentID:   ident.AgentID,
					SessionID: ident.SessionID,
					Data:      cmdRows[0],
				})
			}
		}
	}

	sessRows, err := queryRows(ctx, tx, "SELECT * FROM sessions WHERE agent_id=? AND id=?", ident.AgentID, ident.SessionID)
	if err != nil {
		return nil, fmt.Errorf("query session: %w", err)
	}

	if len(sessRows) > 0 {
		events = append(events, sessionUpsertEvent(ident.AgentID, ident.SessionID, sessRows[0]))
	}

	events = append(events, store.Event{
		ID:        nextProjectionEventID(eventType + "-" + ident.SessionID),
		Type:      eventType,
		AgentID:   ident.AgentID,
		SessionID: ident.SessionID,
		Data:      payload,
	})
	return events, nil
}

func extractErrorSummary(payload map[string]any) string {
	if payload == nil {
		return "session error"
	}
	if msg := extractStructuredErrorText(payload["error"]); msg != "" {
		return msg
	}
	if reason, _ := payload["reason"].(string); strings.TrimSpace(reason) != "" {
		return strings.TrimSpace(reason)
	}
	return "session error"
}

func isSessionSleptTx(ctx context.Context, tx *sql.Tx, agentID, sessionID string) bool {
	encoded, err := json.Marshal([]string{agentID, sessionID})
	if err != nil {
		return false
	}
	var raw string
	if err := tx.QueryRowContext(ctx, `SELECT value FROM workspace_preferences WHERE "key"=?`, "session_sleep:"+string(encoded)).Scan(&raw); err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(raw), "true")
}

func projectHermesApprovalRequestTx(ctx context.Context, tx *sql.Tx, streamID string, payload map[string]any) ([]store.Event, error) {
	agentID, _ := payload["agent_id"].(string)
	sid, _ := payload["session_id"].(string)
	if sid == "" {
		sid = streamID
	}
	ident, err := resolveSessionIdentity(ctx, tx, streamID, agentID, sid)
	if err != nil {
		return nil, err
	}
	if ident != nil {
		agentID = ident.AgentID
		sid = ident.SessionID
	}

	appID, _ := payload["approval_id"].(string)
	if appID == "" {
		return nil, fmt.Errorf("%w: hermes approval request missing approval_id", ErrCorruptedFrame)
	}

	var events []store.Event
	if agentID != "" && sid != "" {
		err := updateSessionStatusTx(ctx, tx, agentID, sid, "waiting_approval")
		if err != nil {
			return nil, fmt.Errorf("update hermes waiting approval: %w", err)
		}
		sessRows, err := queryRows(ctx, tx, "SELECT * FROM sessions WHERE agent_id=? AND id=?", agentID, sid)
		if err != nil {
			return nil, fmt.Errorf("query session: %w", err)
		}
		if len(sessRows) > 0 {
			events = append(events, sessionUpsertEvent(agentID, sid, sessRows[0]))
		}
	}

	appData := map[string]any{
		"id":         appID,
		"agent_id":   agentID,
		"session_id": sid,
		"title":      "Hermes 请求执行授权",
		"detail":     fmt.Sprint(payload["method"]),
		"state":      "pending",
		"target_id":  appID,
	}
	if nid, ok := payload["native_id"]; ok && nid != nil {
		appData["native_id"] = nid
	}

	events = append(events, store.Event{
		ID:        fmt.Sprintf("approval-%s-%d", appID, time.Now().UnixNano()),
		Type:      "approval.upsert",
		AgentID:   agentID,
		SessionID: sid,
		Data:      appData,
	})
	return events, nil
}

func projectHermesApprovalResolvedTx(ctx context.Context, tx *sql.Tx, streamID string, payload map[string]any, envStatus sessiondv1.SessionStatus) ([]store.Event, error) {
	agentID, _ := payload["agent_id"].(string)
	sid, _ := payload["session_id"].(string)
	ident, err := resolveSessionIdentity(ctx, tx, streamID, agentID, sid)
	if err != nil {
		return nil, err
	}
	if ident == nil || ident.AgentID == "" || ident.SessionID == "" {
		return nil, fmt.Errorf("%w: hermes approval resolution missing session identity", ErrCorruptedFrame)
	}
	agentID, sid = ident.AgentID, ident.SessionID
	approvalID, _ := payload["approval_id"].(string)
	state, _ := payload["state"].(string)
	if approvalID == "" || state != "approved" && state != "rejected" && state != "resolved" {
		return nil, fmt.Errorf("%w: invalid hermes approval resolution", ErrCorruptedFrame)
	}
	data := map[string]any{"id": approvalID, "agent_id": agentID, "session_id": sid, "state": state}
	if nativeID, ok := payload["native_id"]; ok {
		data["native_id"] = nativeID
	}
	events := []store.Event{{ID: fmt.Sprintf("approval-%s-%d", approvalID, time.Now().UnixNano()), Type: "approval.upsert", AgentID: agentID, SessionID: sid, Data: data}}
	var currentStatus string
	switch envStatus {
	case sessiondv1.SessionStatus_SESSION_STATUS_RUNNING:
		currentStatus = "running"
	case sessiondv1.SessionStatus_SESSION_STATUS_IDLE:
		currentStatus = "idle"
	case sessiondv1.SessionStatus_SESSION_STATUS_WAITING_APPROVAL:
		currentStatus = "waiting_approval"
	case sessiondv1.SessionStatus_SESSION_STATUS_ERROR:
		currentStatus = "error"
	default:
		return nil, fmt.Errorf("%w: hermes approval resolution missing authoritative status", ErrCorruptedFrame)
	}
	if err := updateSessionStatusTx(ctx, tx, agentID, sid, currentStatus); err != nil {
		return nil, err
	}
	rows, err := queryRows(ctx, tx, "SELECT * FROM sessions WHERE agent_id=? AND id=?", agentID, sid)
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		events = append(events, sessionUpsertEvent(agentID, sid, rows[0]))
	}
	commandID, _ := payload["command_id"].(string)
	if commandID != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE commands SET state='completed',error=NULL,updated_at=datetime('now') WHERE agent_id=? AND session_id=? AND id=? AND state NOT IN ('completed','failed','cancelled')`, agentID, sid, commandID); err != nil {
			return nil, err
		}
		rows, err := queryRows(ctx, tx, "SELECT * FROM commands WHERE agent_id=? AND session_id=? AND id=?", agentID, sid, commandID)
		if err != nil {
			return nil, err
		}
		if len(rows) > 0 {
			events = append(events, store.Event{ID: fmt.Sprintf("cmd-%s-%d", commandID, time.Now().UnixNano()), Type: "command.upsert", AgentID: agentID, SessionID: sid, Data: rows[0]})
		}
	}
	return events, nil
}

func projectHermesStreamTx(ctx context.Context, tx *sql.Tx, streamID string, payload map[string]any) ([]store.Event, error) {
	agentID, _ := payload["agent_id"].(string)
	sid, _ := payload["session_id"].(string)
	if sid == "" {
		sid = streamID
	}
	ident, err := resolveSessionIdentity(ctx, tx, streamID, agentID, sid)
	if err != nil {
		return nil, err
	}
	if ident != nil {
		agentID = ident.AgentID
		sid = ident.SessionID
	}

	frame, _ := payload["frame"].(map[string]any)
	if frame == nil {
		frame = payload
	}

	if phase, _ := frame["type"].(string); strings.HasPrefix(phase, "subagent.") {
		data, _ := frame["payload"].(map[string]any)
		return projectHermesSubagentTx(ctx, tx, sid, agentID, phase, data)
	}
	if frame["type"] == "todo.updated" {
		data, _ := frame["payload"].(map[string]any)
		return projectNativePlanTx(ctx, tx, sid, agentID, "hermes", data)
	}
	if frame["type"] == "session.control.update" {
		data, _ := frame["payload"].(map[string]any)
		control, ok := data["control"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w: Hermes control missing object", ErrCorruptedFrame)
		}
		raw, present := control["goal"]
		if !present {
			return nil, fmt.Errorf("%w: Hermes control missing goal", ErrCorruptedFrame)
		}
		goal, ok := raw.(map[string]any)
		if raw != nil && !ok {
			return nil, fmt.Errorf("%w: invalid Hermes goal", ErrCorruptedFrame)
		}
		return projectNativeGoalTx(ctx, tx, sid, agentID, "hermes", goal)
	}

	if frame["type"] == "session.usage" {
		data, _ := frame["payload"].(map[string]any)
		usage, _ := data["usage"].(map[string]any)
		// A lazy gateway has no context measurement; its zero totals must not
		// replace a real measurement from the running native Agent.
		if usage["context_used"] == nil {
			return nil, nil
		}
		asInt := func(v any) int64 {
			switch n := v.(type) {
			case json.Number:
				i, _ := n.Int64()
				return i
			case int64:
				return n
			case int:
				return int64(n)
			case float64:
				return int64(n)
			default:
				return 0
			}
		}
		inTok := asInt(usage["input"])
		outTok := asInt(usage["output"])
		promptTok := asInt(usage["prompt"])
		totalTok := asInt(usage["total"])
		cacheTok := asInt(usage["cache_read"])
		if cacheTok == 0 {
			cacheTok = asInt(usage["cache_read_tokens"])
		}
		// Hermes _get_usage reports uncached input in "input" and full prompt (input+cache) in "prompt".
		if cacheTok == 0 && promptTok > inTok {
			cacheTok = promptTok - inTok
		} else if cacheTok == 0 && totalTok > inTok+outTok {
			cacheTok = totalTok - inTok - outTok
		}
		return projectTokenMetricsTx(ctx, tx, sid, agentID, map[string]any{
			"agent_id": agentID, "session_id": sid, "model": usage["model"], "provider": "hermes",
			"input_tokens": usage["input"], "output_tokens": usage["output"], "cached_tokens": cacheTok,
			"reasoning_tokens": usage["reasoning"], "total_tokens": usage["total"],
			"context_window": usage["context_max"], "last_input_tokens": usage["context_used"],
		})
	}

	if phase, _ := frame["type"].(string); phase == "tool.start" || phase == "tool.complete" {
		data, _ := frame["payload"].(map[string]any)
		toolID, _ := data["tool_id"].(string)
		if toolID == "" {
			return nil, fmt.Errorf("native Hermes tool missing tool_id")
		}
		state := "running"
		text := ""
		if phase == "tool.complete" {
			state = "completed"
			text, _ = data["result_text"].(string)
			if text == "" {
				text, _ = data["summary"].(string)
			}
		}
		argsCopy := map[string]any{}
		if rawArgs, ok := data["args"].(map[string]any); ok {
			for k, v := range rawArgs {
				argsCopy[k] = v
			}
		}
		if imgPath, _ := data["image_path"].(string); strings.TrimSpace(imgPath) != "" {
			if _, hasURL := argsCopy["image_url"]; !hasURL {
				if _, hasPath := argsCopy["image_path"]; !hasPath {
					argsCopy["image_path"] = strings.TrimSpace(imgPath)
				}
			}
		}
		var argsValue any = data["args"]
		if len(argsCopy) > 0 {
			argsValue = argsCopy
		}
		message := map[string]any{"id": "hermes-tool-" + toolID, "session_id": sid, "role": "tool", "kind": "tool", "text": text, "attachments": []any{}, "command_id": payload["command_id"], "tool": map[string]any{"name": data["name"], "arguments": argsValue, "status": state}}
		messageEvents, err := projectConnectorEventTx(ctx, tx, streamID, agentID, map[string]any{"type": "message.upsert", "data": message})
		if err != nil {
			return nil, err
		}
		taskEvents, err := projectTaskUpsertTx(ctx, tx, sid, agentID, map[string]any{"id": "hermes:tool:" + toolID, "kind": "tool", "title": data["name"], "status": state, "progress": map[string]any{"source": "hermes", "arguments": argsValue, "output": text}, "logs": []any{}})
		return append(messageEvents, taskEvents...), err
	}

	var events []store.Event
	delta, _ := frame["delta"].(string)
	if delta == "" {
		delta, _ = payload["delta"].(string)
	}
	msgID, _ := frame["id"].(string)
	if msgID == "" {
		msgID, _ = payload["id"].(string)
	}
	commandID, _ := payload["command_id"].(string)
	corrID := commandID
	if corrID == "" {
		corrID, _ = payload["stream_id"].(string)
	}
	if msgID == "" && corrID != "" {
		msgID = "hermes-stream-" + corrID
	}

	if msgID != "" && delta != "" && agentID != "" && sid != "" {
		events = append(events, liveMessageEvent(agentID, sid, msgID, "assistant", "message", delta, corrID, true))
	}

	events = append(events, store.Event{
		ID:        fmt.Sprintf("hermes-stream-%s-%d", sid, time.Now().UnixNano()),
		Type:      "hermes.stream",
		AgentID:   agentID,
		SessionID: sid,
		Data:      payload,
	})
	return events, nil
}

func parseNativePayload(env *sessiondv1.EventEnvelope) (map[string]any, error) {
	if env.NativePayload != nil && len(env.NativePayload.Utf8Json) > 0 {
		var res map[string]any
		if err := jsoncodec.UnmarshalUseNumber(env.NativePayload.Utf8Json, &res); err != nil {
			return nil, fmt.Errorf("decode NativePayload: %w", err)
		}
		if res == nil {
			return make(map[string]any), nil
		}
		return res, nil
	}
	return make(map[string]any), nil
}

func projectConnectorHelloTx(ctx context.Context, tx *sql.Tx, payload map[string]any) ([]store.Event, error) {
	if err := store.NormalizeGrokRegistrationTx(ctx, tx, payload); err != nil {
		return nil, fmt.Errorf("normalize Grok registration: %w", err)
	}
	agentID, ok := payload["id"].(string)
	if !ok || agentID == "" {
		return nil, fmt.Errorf("%w: connector.hello missing id", ErrCorruptedFrame)
	}

	kind, _ := payload["kind"].(string)
	name, _ := payload["name"].(string)
	status, _ := payload["status"].(string)
	limitation, _ := payload["limitation"].(string)
	profileName, _ := payload["profile_name"].(string)
	controlState, _ := payload["control_state"].(string)
	if controlState == "" {
		controlState = "unknown"
	}
	sourceID, _ := payload["source_id"].(string)
	if sourceID == "" {
		sourceID = agentID
	}
	runtimeID, _ := payload["runtime_id"].(string)
	if runtimeID == "" {
		runtimeID = agentID
	}
	var connectionID any = payload["connection_id"]

	capsJSON, err := json.Marshal(payload["capabilities"])
	if err != nil {
		capsJSON = []byte("[]")
	}

	_, err = tx.ExecContext(ctx, `INSERT INTO agents(id,kind,name,status,capabilities,limitation,source_id,connection_id,profile_name,runtime_id,control_state,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,datetime('now'))
ON CONFLICT(id) DO UPDATE SET kind=excluded.kind,name=excluded.name,status=excluded.status,capabilities=excluded.capabilities,
limitation=excluded.limitation,source_id=excluded.source_id,connection_id=excluded.connection_id,
profile_name=excluded.profile_name,runtime_id=excluded.runtime_id,control_state=excluded.control_state,updated_at=excluded.updated_at`,
		agentID, kind, name, status, string(capsJSON), limitation, sourceID, connectionID, profileName, runtimeID, controlState)
	if err != nil {
		return nil, fmt.Errorf("upsert agent tx: %w", err)
	}

	event := store.Event{
		ID:        fmt.Sprintf("agent-hello-%s-%d", agentID, time.Now().UnixNano()),
		Type:      "agent.upsert",
		AgentID:   agentID,
		SessionID: "",
		Data:      payload,
	}
	return []store.Event{event}, nil
}

func projectConnectorEventTx(ctx context.Context, tx *sql.Tx, streamID, agentID string, payload map[string]any) ([]store.Event, error) {
	evAgentID, _ := payload["agent_id"].(string)
	if evAgentID == "" {
		evAgentID = agentID
	}
	evType, _ := payload["type"].(string)
	data, _ := payload["data"].(map[string]any)
	if data == nil {
		data = payload
	}

	sid, _ := data["session_id"].(string)
	if sid == "" {
		sid, _ = payload["session_id"].(string)
	}
	if sid == "" && (evType == "session.upsert" || evType == "session.delete") {
		sid, _ = data["id"].(string)
	}
	if sid == "" {
		sid = streamID
	}

	var events []store.Event

	switch evType {
	case "session.upsert":
		if _, ok := data["agent_id"]; !ok && evAgentID != "" {
			data["agent_id"] = evAgentID
		}
		if _, ok := data["id"]; !ok && sid != "" {
			data["id"] = sid
		}
		updatedSess, err := upsertSessionTx(ctx, tx, data)
		if err != nil {
			return nil, fmt.Errorf("upsert session tx: %w", err)
		}
		if updatedSess == nil {
			return nil, nil
		}
		events = append(events, sessionUpsertEvent(evAgentID, sid, updatedSess))

	case "session.delete":
		delID, _ := data["id"].(string)
		if delID == "" {
			delID = sid
		}
		if delID != "" && evAgentID != "" {
			if _, err := store.DeleteSessionTx(ctx, tx, evAgentID, delID); err != nil {
				return nil, fmt.Errorf("delete session tx: %w", err)
			}
			events = append(events, store.Event{
				ID:        fmt.Sprintf("session-del-%s-%d", delID, time.Now().UnixNano()),
				Type:      "session.delete",
				AgentID:   evAgentID,
				SessionID: delID,
				Data:      data,
			})
		}

	case "message.upsert", "message.delta":
		msgID, _ := data["id"].(string)
		if msgID != "" && evAgentID != "" && sid != "" {
			data["agent_id"] = evAgentID
			data["session_id"] = sid
			if data["created_at"] == nil {
				data["created_at"] = time.Now().UTC().Format(time.RFC3339Nano)
			}
			if data["attachments"] == nil {
				data["attachments"] = []any{}
			}
			prefix := "msg-" + msgID
			if evType == "message.delta" {
				prefix = "msg-delta-" + msgID
			}
			events = append(events, store.Event{
				ID:        nextProjectionEventID(prefix),
				Type:      evType,
				AgentID:   evAgentID,
				SessionID: sid,
				Data:      data,
			})
		}

	case "command.upsert":
		cmdID, _ := data["id"].(string)
		state, _ := data["state"].(string)
		if cmdID != "" && evAgentID != "" && sid != "" {
			_, err := tx.ExecContext(ctx, `UPDATE commands SET state=?,error=?,updated_at=datetime('now')
WHERE agent_id=? AND session_id=? AND id=?`, state, data["error"], evAgentID, sid, cmdID)
			if err != nil {
				return nil, fmt.Errorf("update command tx: %w", err)
			}
			cmdRows, err := queryRows(ctx, tx, "SELECT * FROM commands WHERE agent_id=? AND session_id=? AND id=?", evAgentID, sid, cmdID)
			if err != nil {
				return nil, fmt.Errorf("query updated command: %w", err)
			}
			if len(cmdRows) == 0 {
				// Delegated or daemon-originated sends (e.g. sessions spawn,
				// bots invoke, handoff) dispatch directly through Session Daemon
				// without inserting a row into App's commands table. Advance the
				// checkpoint cleanly instead of poison-pilling projection.
				return nil, nil
			}
			if data["awaiting_input"] == true {
				cmdRows[0]["awaiting_input"] = true
			}
			if data["superseded"] == true {
				cmdRows[0]["superseded"] = true
			}
			if data["steered"] == true {
				cmdRows[0]["steered"] = true
			}
			events = append(events, store.Event{
				ID:        fmt.Sprintf("cmd-%s-%d", cmdID, time.Now().UnixNano()),
				Type:      "command.upsert",
				AgentID:   evAgentID,
				SessionID: sid,
				Data:      cmdRows[0],
			})
		}

	case "task.upsert":
		return projectTaskUpsertTx(ctx, tx, sid, evAgentID, data)

	case "approval.upsert":
		events = append(events, store.Event{
			ID:        fmt.Sprintf("approval-%s-%d", sid, time.Now().UnixNano()),
			Type:      "approval.upsert",
			AgentID:   evAgentID,
			SessionID: sid,
			Data:      data,
		})

	default:
		return nil, fmt.Errorf("%w: connector event type %s", ErrUnknownEvent, evType)
	}

	return events, nil
}

func upsertSessionTx(ctx context.Context, tx *sql.Tx, payload map[string]any) (map[string]any, error) {
	id, err := stringValue(payload, "id", true)
	if err != nil {
		return nil, err
	}
	agentID, err := stringValue(payload, "agent_id", true)
	if err != nil {
		return nil, err
	}
	removed, err := store.NativeSessionRemovedTx(ctx, tx, agentID, id)
	if err != nil || removed {
		return nil, err
	}
	status, err := stringValue(payload, "status", true)
	if err != nil {
		return nil, err
	}
	title, _ := stringValue(payload, "title", false)
	title = truncateCodepoints(title, 512)
	updatedAt := time.Now().UTC().Format(time.RFC3339)
	if u, ok := payload["updated_at"].(string); ok && u != "" {
		updatedAt = u
	}
	ephemeral := boolFromRow(payload["ephemeral"])
	if ws, _ := payload["workspace"].(string); store.IsPrivateNoosphereSelfWorkspace(ws) {
		ephemeral = true
		payload["native_kind"] = store.PrivateNoosphereSelfKind
	}
	sourceID := payloadStringDefault(payload, "source_id", agentID)
	sourceSessionID := payloadStringDefault(payload, "source_session_id", id)
	historyState := payloadStringDefault(payload, "history_state", "local")
	controlState := payloadStringDefault(payload, "control_state", "unknown")

	existingRows, queryErr := queryRows(ctx, tx, "SELECT * FROM sessions WHERE agent_id=? AND id=?", agentID, id)
	if queryErr != nil {
		return nil, queryErr
	}
	if len(existingRows) == 0 {
		var runtimeOwner any
		if ro, ok := payload["runtime_owner"]; ok && ro != nil {
			b, _ := json.Marshal(ro)
			runtimeOwner = string(b)
		}
		_, execErr := tx.ExecContext(ctx, `INSERT INTO sessions
(id,agent_id,title,workspace,status,source_id,connection_id,source_session_id,project_id,project_name,
history_state,native_kind,ephemeral,control_state,runtime_owner,selected_model_provider,selected_model,
selected_reasoning_effort,selected_approval_mode,handoff_from_agent_id,handoff_from_session_id,handoff_context,
handoff_context_consumed,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, agentID, title, nullablePayload(payload, "workspace"), status, sourceID,
			nullablePayload(payload, "connection_id"), sourceSessionID, nullablePayload(payload, "project_id"),
			nullablePayload(payload, "project_name"), historyState, nullablePayload(payload, "native_kind"),
			ephemeral, controlState, runtimeOwner, nullablePayload(payload, "selected_model_provider"),
			nullablePayload(payload, "selected_model"), nullablePayload(payload, "selected_reasoning_effort"),
			nullablePayload(payload, "selected_approval_mode"), nullablePayload(payload, "handoff_from_agent_id"),
			nullablePayload(payload, "handoff_from_session_id"), nullablePayload(payload, "handoff_context"),
			false, updatedAt)
		if execErr != nil {
			return nil, execErr
		}
	} else {
		existing := existingRows[0]
		existingTitle := fmt.Sprint(existing["title"])
		if isPlaceholderTitle(title, id) && !isPlaceholderTitle(existingTitle, id) {
			title = existingTitle
		} else if !isPlaceholderTitle(existingTitle, id) && title != existingTitle && !canUpgradeProjectedSessionTitleTx(ctx, tx, agentID, id, existingTitle) {
			title = existingTitle
		}
		workspace := preserveNilPayload(payload, "workspace", existing["workspace"])
		projectID := preserveNilPayload(payload, "project_id", existing["project_id"])
		projectName := preserveNilPayload(payload, "project_name", existing["project_name"])
		handoffAgent := preserveEmptyPayload(payload, "handoff_from_agent_id", existing["handoff_from_agent_id"])
		handoffSession := preserveEmptyPayload(payload, "handoff_from_session_id", existing["handoff_from_session_id"])
		existingEphemeral := boolFromRow(existing["ephemeral"])
		nativeKind := existing["native_kind"]
		if _, present := payload["native_kind"]; present {
			nativeKind = payload["native_kind"]
		}
		if strings.EqualFold(strings.TrimSpace(fmt.Sprint(existing["native_kind"])), store.PrivateNoosphereSelfKind) ||
			store.IsPrivateNoosphereSelfWorkspace(fmt.Sprint(workspace)) {
			nativeKind = store.PrivateNoosphereSelfKind
			existingEphemeral = true
		}
		existingStatus := strings.TrimSpace(fmt.Sprint(existing["status"]))
		existingUpdatedAt := existing["updated_at"]
		nextUpdatedAt := existingUpdatedAt
		// Non-activity daemon announcements (e.g. Antigravity AttachSession / model switch
		// emitting session.upsert with status="idle" and updated_at=time.Now()) must NEVER
		// overwrite a dormant session's conversation activity timestamp. Only genuine
		// active-state transitions (entering/leaving running or waiting_approval) or native
		// discovery probes (control_state="unbound") may advance updated_at monotonically.
		activeTransition := status == "running" || status == "waiting_approval" ||
			existingStatus == "running" || existingStatus == "waiting_approval"
		if activeTransition || controlState == "unbound" {
			if incomingTime, okIn := store.ParseTime(updatedAt); okIn == nil {
				incomingTime = incomingTime.UTC().Truncate(time.Microsecond)
				if existingTime, okEx := store.ParseTime(existingUpdatedAt); okEx != nil || incomingTime.After(existingTime) {
					nextUpdatedAt = incomingTime.Format("2006-01-02 15:04:05.000000")
				}
			}
		}
		_, execErr := tx.ExecContext(ctx, `UPDATE sessions SET title=?,workspace=?,status=?,source_id=?,connection_id=?,source_session_id=?,
project_id=?,project_name=?,history_state=?,native_kind=?,ephemeral=?,control_state=?,handoff_from_agent_id=?,handoff_from_session_id=?,updated_at=?
WHERE agent_id=? AND id=?`, title, workspace, status, sourceID, nullablePayload(payload, "connection_id"), sourceSessionID,
			projectID, projectName, historyState, nativeKind, existingEphemeral || ephemeral, controlState,
			handoffAgent, handoffSession, nextUpdatedAt, agentID, id)
		if execErr != nil {
			return nil, execErr
		}
	}
	rows, err := queryRows(ctx, tx, "SELECT * FROM sessions WHERE agent_id=? AND id=?", agentID, id)
	if err != nil || len(rows) == 0 {
		return nil, fmt.Errorf("query upserted session: %w", err)
	}
	rows[0]["ephemeral"] = boolFromRow(rows[0]["ephemeral"])
	rows[0]["handoff_context_consumed"] = boolFromRow(rows[0]["handoff_context_consumed"])
	rows[0]["archived"] = boolFromRow(rows[0]["archived"])
	if rows[0]["archived_at"] == "" {
		rows[0]["archived_at"] = nil
	}
	return rows[0], nil
}

func boolFromRow(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case int64:
		return v != 0
	case int:
		return v != 0
	case float64:
		return v != 0
	case json.Number:
		i, err := v.Int64()
		return err == nil && i != 0
	case string:
		trimmed := strings.TrimSpace(strings.ToLower(v))
		return trimmed == "1" || trimmed == "true"
	default:
		return false
	}
}

func projectRuntimeOwnerTx(
	ctx context.Context,
	tx *sql.Tx,
	streamID string,
	payload map[string]any,
	pbOwner *sessiondv1.RuntimeOwnerEvent,
) ([]store.Event, error) {
	var pid int64
	if pbOwner != nil && pbOwner.OwnerPid != nil {
		pid = *pbOwner.OwnerPid
	} else if pval, ok := payload["owner_pid"]; ok {
		switch num := pval.(type) {
		case json.Number:
			pid, _ = num.Int64()
		case int64:
			pid = num
		case float64:
			pid = int64(num)
		}
	}

	if pid <= 0 {
		// Antigravity emitted terminal status under runtime.owner without a PID.
		// SSH agents also report running here without a local process to own.
		agentID, _ := payload["agent_id"].(string)
		status, _ := payload["status"].(string)
		sessionID, _ := payload["session_id"].(string)
		connectionID, _ := payload["connection_id"].(string)
		terminalStatus := status == "idle" || status == "error"
		sshRunning := status == "running" && connectionID != "" && agentID == "ssh-antigravity-"+connectionID &&
			sessionID == streamID && (pbOwner == nil || pbOwner.OwnerPid == nil)
		if payload["owner_pid"] == nil && payload["runtime_owned"] == true && agentID != "" && (terminalStatus || sshRunning) {
			var kind string
			err := tx.QueryRowContext(ctx, "SELECT kind FROM agents WHERE id=?", agentID).Scan(&kind)
			if err == sql.ErrNoRows && strings.HasPrefix(agentID, "ssh-antigravity-") {
				kind = "antigravity"
				err = nil
			}
			if err != nil {
				return nil, err
			}
			if kind == "antigravity" || kind == "antigravity-ssh" {
				return projectSimpleSessionStatusTx(ctx, tx, streamID, agentID, status, "session.status", payload)
			}
		}
		return nil, fmt.Errorf("%w: invalid runtime owner pid", ErrCorruptedFrame)
	}

	explicitAgent, _ := payload["agent_id"].(string)
	explicitSession, _ := payload["session_id"].(string)
	ident, err := resolveSessionIdentity(ctx, tx, streamID, explicitAgent, explicitSession)
	if err != nil {
		return nil, err
	}
	if ident == nil {
		// Valid PTY / runtime owner without App session: acknowledged clean no-op
		return nil, nil
	}

	ownerJSON, _ := json.Marshal(map[string]any{"owner_pid": pid, "session_id": ident.SessionID})
	_, err = tx.ExecContext(ctx, `UPDATE sessions SET runtime_owner=? WHERE agent_id=? AND id=?`,
		string(ownerJSON), ident.AgentID, ident.SessionID)
	if err != nil {
		return nil, fmt.Errorf("update session runtime_owner: %w", err)
	}

	events := []store.Event{{
		ID:        fmt.Sprintf("runtime-owner-%s-%s-%d", ident.AgentID, ident.SessionID, time.Now().UnixNano()),
		Type:      "runtime.owner",
		AgentID:   ident.AgentID,
		SessionID: ident.SessionID,
		Data:      payload,
	}}
	// Publish the owner change without treating process registration as activity.
	sessRows, err := queryRows(ctx, tx, "SELECT * FROM sessions WHERE agent_id=? AND id=?", ident.AgentID, ident.SessionID)
	if err != nil {
		return nil, fmt.Errorf("query session: %w", err)
	}
	if len(sessRows) > 0 {
		events = append(events, sessionUpsertEvent(ident.AgentID, ident.SessionID, sessRows[0]))
	}
	return events, nil
}

func projectOwnershipLostTx(
	ctx context.Context,
	tx *sql.Tx,
	streamID string,
	payload map[string]any,
	pbLost *sessiondv1.OwnershipLostEvent,
) ([]store.Event, error) {
	orphanAlive := false
	if pbLost != nil {
		orphanAlive = pbLost.GetOrphanAlive()
	} else if o, ok := payload["orphan_alive"].(bool); ok {
		orphanAlive = o
	}

	reason := "小内核已重启，上一条指令的执行结果无法确认；不会自动重发。"
	runtimeOwnerJSON, _ := json.Marshal(map[string]any{
		"orphan_alive": orphanAlive,
		"adopted":      false,
	})

	sid, _ := payload["session_id"].(string)
	if sid == "" {
		sid = streamID
	}
	aid, _ := payload["agent_id"].(string)

	var rows []map[string]any
	var err error
	if aid != "" {
		rows, err = queryRows(ctx, tx, "SELECT agent_id, id FROM sessions WHERE agent_id=? AND (id=? OR source_session_id=?) AND control_state='owned'", aid, sid, sid)
	} else {
		rows, err = queryRows(ctx, tx, "SELECT agent_id, id FROM sessions WHERE (id=? OR source_session_id=?) AND control_state='owned'", sid, sid)
	}
	if err != nil {
		return nil, fmt.Errorf("query owned sessions: %w", err)
	}

	var events []store.Event
	for _, row := range rows {
		agent := fmt.Sprint(row["agent_id"])
		sess := fmt.Sprint(row["id"])

		_, err = tx.ExecContext(ctx, `UPDATE sessions SET status='error',runtime_owner=? WHERE agent_id=? AND id=?`,
			string(runtimeOwnerJSON), agent, sess)
		if err != nil {
			return nil, fmt.Errorf("update session ownership lost: %w", err)
		}

		commands, err := queryRows(ctx, tx, `SELECT id FROM commands WHERE agent_id=? AND session_id=? AND state IN ('received','queued','accepted','running')`, agent, sess)
		if err != nil {
			return nil, fmt.Errorf("query commands ownership lost: %w", err)
		}
		_, err = tx.ExecContext(ctx, `UPDATE commands SET state='unknown',error=?,updated_at=datetime('now')
WHERE agent_id=? AND session_id=? AND state IN ('received','queued','accepted','running')`, reason, agent, sess)
		if err != nil {
			return nil, fmt.Errorf("update commands ownership lost: %w", err)
		}
		for _, command := range commands {
			updated, err := queryRows(ctx, tx, "SELECT * FROM commands WHERE agent_id=? AND session_id=? AND id=?", agent, sess, command["id"])
			if err != nil {
				return nil, err
			}
			if len(updated) > 0 {
				events = append(events, store.Event{ID: fmt.Sprintf("cmd-%s-%d", command["id"], time.Now().UnixNano()), Type: "command.upsert", AgentID: agent, SessionID: sess, Data: updated[0]})
			}
		}

		events = append(events, store.Event{
			ID:        fmt.Sprintf("ownership-lost-%s-%s-%d", agent, sess, time.Now().UnixNano()),
			Type:      "runtime.ownership_lost",
			AgentID:   agent,
			SessionID: sess,
			Data:      payload,
		})
		if updated, qErr := queryRows(ctx, tx, "SELECT * FROM sessions WHERE agent_id=? AND id=?", agent, sess); qErr == nil && len(updated) > 0 {
			events = append(events, sessionUpsertEvent(agent, sess, updated[0]))
		}
	}

	return events, nil
}

func projectCodexNotificationTx(ctx context.Context, tx *sql.Tx, streamID, agentID string, payload map[string]any) ([]store.Event, error) {
	return projectCodexNotificationWithStatusTx(ctx, tx, streamID, agentID, payload, sessiondv1.SessionStatus_SESSION_STATUS_UNSPECIFIED)
}

func resolveCodexCommandIDTx(ctx context.Context, tx *sql.Tx, aid, sid string, payload map[string]any) any {
	commandID, _ := payload["command_id"].(string)
	if commandID == "" && aid != "" && sid != "" {
		var activeCmdID sql.NullString
		_ = tx.QueryRowContext(ctx, `SELECT id FROM commands WHERE agent_id=? AND session_id=? AND state='running' ORDER BY created_at DESC LIMIT 1`, aid, sid).Scan(&activeCmdID)
		commandID = activeCmdID.String
	}
	if commandID != "" {
		return commandID
	}
	return nil
}

func projectCodexNotificationWithStatusTx(ctx context.Context, tx *sql.Tx, streamID, agentID string, payload map[string]any, envStatus sessiondv1.SessionStatus) ([]store.Event, error) {
	frame, _ := payload["frame"].(map[string]any)
	if frame == nil {
		frame = payload
	}

	params, _ := frame["params"].(map[string]any)
	if params == nil {
		params = make(map[string]any)
	}

	explicitAgent := agentID
	if explicitAgent == "" {
		explicitAgent, _ = payload["agent_id"].(string)
	}
	explicitSession, _ := params["threadId"].(string)
	if explicitSession == "" {
		explicitSession, _ = payload["session_id"].(string)
	}

	ident, err := resolveSessionIdentity(ctx, tx, streamID, explicitAgent, explicitSession)
	if err != nil {
		return nil, err
	}
	if ident != nil {
		explicitAgent = ident.AgentID
		explicitSession = ident.SessionID
	}

	method, _ := frame["method"].(string)
	var events []store.Event

	switch method {
	case "turn/plan/updated":
		return projectNativePlanTx(ctx, tx, explicitSession, explicitAgent, "codex", params)
	case "thread/goal/updated":
		goal, ok := params["goal"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w: codex goal missing object", ErrCorruptedFrame)
		}
		return projectNativeGoalTx(ctx, tx, explicitSession, explicitAgent, "codex", goal)
	case "thread/goal/cleared":
		return projectNativeGoalTx(ctx, tx, explicitSession, explicitAgent, "codex", nil)
	case "thread/tokenUsage/updated":
		usage, _ := params["tokenUsage"].(map[string]any)
		last, _ := usage["last"].(map[string]any)
		total, _ := usage["total"].(map[string]any)
		return projectTokenMetricsTx(ctx, tx, explicitSession, explicitAgent, map[string]any{
			"agent_id": explicitAgent, "session_id": explicitSession, "model": "native",
			"input_tokens": total["inputTokens"], "output_tokens": total["outputTokens"],
			"cached_tokens": total["cachedInputTokens"], "reasoning_tokens": total["reasoningOutputTokens"],
			"total_tokens": total["totalTokens"], "last_input_tokens": last["inputTokens"],
			"last_output_tokens": last["outputTokens"], "last_reasoning_tokens": last["reasoningOutputTokens"],
			"context_window": usage["modelContextWindow"],
		})
	case "turn/started":
		if explicitAgent != "" && explicitSession != "" {
			err := updateSessionStatusTx(ctx, tx, explicitAgent, explicitSession, "running")
			if err != nil {
				return nil, fmt.Errorf("update codex session running: %w", err)
			}
			turnID, _ := params["turnId"].(string)
			if turnID == "" {
				if turnMap, ok := params["turn"].(map[string]any); ok {
					turnID, _ = turnMap["id"].(string)
				}
			}
			if turnID != "" {
				encodedKey, _ := json.Marshal([]string{explicitAgent, explicitSession})
				prefKey := "native_turn:" + string(encodedKey)
				encTurn, _ := json.Marshal(turnID)
				if _, err := tx.ExecContext(ctx, `INSERT INTO workspace_preferences("key",value) VALUES(?,?) ON CONFLICT("key") DO UPDATE SET value=excluded.value`, prefKey, encTurn); err != nil {
					return nil, fmt.Errorf("persist native turn: %w", err)
				}
			}
			cmdID, _ := payload["command_id"].(string)
			if cmdID != "" {
				result, err := tx.ExecContext(ctx, `UPDATE commands SET state='running',error=NULL,updated_at=datetime('now') WHERE agent_id=? AND session_id=? AND id=? AND state NOT IN ('completed','failed','cancelled')`, explicitAgent, explicitSession, cmdID)
				if err != nil {
					return nil, fmt.Errorf("update codex command running: %w", err)
				}
				affected, err := result.RowsAffected()
				if err != nil {
					return nil, err
				}
				if affected > 0 && turnID != "" {
					binding, err := json.Marshal([]string{turnID, cmdID})
					if err != nil {
						return nil, err
					}
					if _, err := tx.ExecContext(ctx, `INSERT INTO workspace_preferences("key",value) VALUES(?,?) ON CONFLICT("key") DO UPDATE SET value=excluded.value`, store.NativeTurnCommandKey(explicitAgent, explicitSession), string(binding)); err != nil {
						return nil, err
					}
				}
				cmdRows, err := queryRows(ctx, tx, "SELECT * FROM commands WHERE agent_id=? AND session_id=? AND id=?", explicitAgent, explicitSession, cmdID)
				if err != nil {
					return nil, fmt.Errorf("query running command: %w", err)
				}
				if len(cmdRows) > 0 {
					events = append(events, store.Event{ID: nextProjectionEventID("cmd-" + cmdID), Type: "command.upsert", AgentID: explicitAgent, SessionID: explicitSession, Data: cmdRows[0]})
				}
			}
			sessRows, err := queryRows(ctx, tx, "SELECT * FROM sessions WHERE agent_id=? AND id=?", explicitAgent, explicitSession)
			if err != nil {
				return nil, fmt.Errorf("query session: %w", err)
			}
			if len(sessRows) > 0 {
				events = append(events, sessionUpsertEvent(explicitAgent, explicitSession, sessRows[0]))
			}
		}

	case "turn/completed":
		if explicitAgent != "" && explicitSession != "" {
			turn, _ := params["turn"].(map[string]any)
			turnStatus, _ := turn["status"].(string)
			newSessStatus := "idle"
			cmdState := "completed"
			if turnStatus == "failed" {
				newSessStatus = "error"
				cmdState = "failed"
			} else if turnStatus == "interrupted" {
				cmdState = "cancelled"
			}

			turnID, _ := turn["id"].(string)
			if turnID == "" {
				turnID, _ = params["turnId"].(string)
			}
			currentTurn := true
			if turnID != "" {
				encodedKey, _ := json.Marshal([]string{explicitAgent, explicitSession})
				prefKey := "native_turn:" + string(encodedKey)
				var storedVal string
				scanErr := tx.QueryRowContext(ctx, `SELECT value FROM workspace_preferences WHERE "key"=?`, prefKey).Scan(&storedVal)
				if scanErr == nil {
					var storedTurn string
					if err := json.Unmarshal([]byte(storedVal), &storedTurn); err == nil {
						if storedTurn == turnID {
							if _, err := tx.ExecContext(ctx, `DELETE FROM workspace_preferences WHERE "key"=?`, prefKey); err != nil {
								return nil, fmt.Errorf("clear native turn: %w", err)
							}
						} else if storedTurn != "" {
							currentTurn = false
						}
					}
				} else if scanErr != sql.ErrNoRows {
					return nil, scanErr
				}
			}

			if currentTurn {
				err := updateSessionStatusTx(ctx, tx, explicitAgent, explicitSession, newSessStatus)
				if err != nil {
					return nil, fmt.Errorf("update codex session completed: %w", err)
				}
			}
			cmdID, _ := payload["command_id"].(string)
			if turnID != "" {
				bound, err := codexTurnCommandTx(ctx, tx, explicitAgent, explicitSession, turnID)
				if err != nil {
					return nil, err
				}
				if bound != "" {
					if cmdID == "" {
						cmdID = bound
					}
					if cmdID == bound {
						if _, err := tx.ExecContext(ctx, `DELETE FROM workspace_preferences WHERE "key"=?`, store.NativeTurnCommandKey(explicitAgent, explicitSession)); err != nil {
							return nil, err
						}
					}
				}
			}
			if cmdID != "" {
				_, err := tx.ExecContext(ctx, `UPDATE commands SET state=?,error=NULL,updated_at=datetime('now') WHERE agent_id=? AND session_id=? AND id=? AND state NOT IN ('completed','failed','cancelled')`, cmdState, explicitAgent, explicitSession, cmdID)
				if err != nil {
					return nil, fmt.Errorf("update codex command completed: %w", err)
				}
				cmdRows, err := queryRows(ctx, tx, "SELECT * FROM commands WHERE agent_id=? AND session_id=? AND id=?", explicitAgent, explicitSession, cmdID)
				if err != nil {
					return nil, fmt.Errorf("query completed command: %w", err)
				}
				if len(cmdRows) > 0 {
					events = append(events, store.Event{ID: nextProjectionEventID("cmd-" + cmdID), Type: "command.upsert", AgentID: explicitAgent, SessionID: explicitSession, Data: cmdRows[0]})
				}
			}
			if currentTurn {
				sessRows, err := queryRows(ctx, tx, "SELECT * FROM sessions WHERE agent_id=? AND id=?", explicitAgent, explicitSession)
				if err != nil {
					return nil, fmt.Errorf("query session: %w", err)
				}
				if len(sessRows) > 0 {
					events = append(events, sessionUpsertEvent(explicitAgent, explicitSession, sessRows[0]))
				}
			}
		}

	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval", "item/tool/requestUserInput":
		if explicitAgent != "" && explicitSession != "" {
			err := updateSessionStatusTx(ctx, tx, explicitAgent, explicitSession, "waiting_approval")
			if err != nil {
				return nil, fmt.Errorf("update codex waiting approval: %w", err)
			}
			appID, _ := payload["approval_id"].(string)
			if appID == "" {
				if rawID, ok := frame["id"]; ok && rawID != nil {
					appID = "codex:" + fmt.Sprint(rawID)
				}
			}
			if appID == "" {
				return nil, fmt.Errorf("%w: codex approval request missing approval_id", ErrCorruptedFrame)
			}
			appData := map[string]any{
				"id":         appID,
				"agent_id":   explicitAgent,
				"session_id": explicitSession,
				"title":      "Codex 请求执行授权",
				"method":     method,
				"detail":     fmt.Sprint(params["command"]),
				"state":      "pending",
				"target_id":  appID,
			}
			if rawID, ok := frame["id"]; ok && rawID != nil {
				appData["native_id"] = rawID
			}
			if method == "item/tool/requestUserInput" {
				questions, ok := params["questions"].([]any)
				if !ok || len(questions) == 0 {
					return nil, fmt.Errorf("%w: missing user input questions", ErrCorruptedFrame)
				}
				appData["title"] = "Codex 等待你的回答"
				appData["detail"] = "请选择选项或填写回答。"
				appData["questions"] = questions
				appData["item_id"] = params["itemId"]
				appData["turn_id"] = params["turnId"]
				appData["is_blocking"] = params["isBlocking"]
			}
			if method == "item/permissions/requestApproval" {
				permissions, ok := params["permissions"].(map[string]any)
				if !ok {
					return nil, fmt.Errorf("%w: invalid native permission request", ErrCorruptedFrame)
				}
				appData["permissions"] = permissions
			}
			events = append(events, store.Event{
				ID:        fmt.Sprintf("approval-%s-%d", appID, time.Now().UnixNano()),
				Type:      "approval.upsert",
				AgentID:   explicitAgent,
				SessionID: explicitSession,
				Data:      appData,
			})
			sessRows, err := queryRows(ctx, tx, "SELECT * FROM sessions WHERE agent_id=? AND id=?", explicitAgent, explicitSession)
			if err != nil {
				return nil, fmt.Errorf("query session: %w", err)
			}
			if len(sessRows) > 0 {
				events = append(events, sessionUpsertEvent(explicitAgent, explicitSession, sessRows[0]))
			}
		}

	case "serverRequest/resolved":
		if explicitAgent != "" && explicitSession != "" {
			decision, _ := params["decision"].(string)
			if decision == "" {
				decision, _ = payload["decision"].(string)
			}
			appState := "approved"
			switch strings.ToLower(strings.TrimSpace(decision)) {
			case "reject", "rejected", "decline", "declined", "cancel", "canceled", "cancelled", "deny", "denied":
				appState = "rejected"
			case "resolved":
				appState = "resolved"
			}
			if stateOverride, _ := payload["state"].(string); strings.TrimSpace(stateOverride) != "" {
				switch strings.ToLower(strings.TrimSpace(stateOverride)) {
				case "reject", "rejected", "decline", "declined", "cancel", "canceled", "cancelled", "deny", "denied":
					appState = "rejected"
				case "approved", "accepted":
					appState = "approved"
				case "resolved":
					appState = "resolved"
				}
			}

			appID, _ := payload["approval_id"].(string)
			reqID := params["requestId"]
			if reqID == nil {
				reqID = params["request_id"]
			}
			if reqID == nil {
				reqID = payload["request_id"]
			}
			if reqID == nil {
				reqID = payload["native_id"]
			}
			if appID == "" && reqID != nil {
				// Search stored pending approvals for exact native_id matching reqID
				var matchErr error
				appID, matchErr = findMatchingApprovalID(ctx, tx, explicitAgent, explicitSession, reqID)
				if matchErr != nil {
					slog.WarnContext(ctx, "codex serverRequest/resolved approval lookup warning; ignoring idempotently",
						"agent_id", explicitAgent, "session_id", explicitSession, "request_id", reqID, "error", matchErr)
					appID = ""
				}
			}
			if appID == "" {
				// Never return ErrCorruptedFrame on missing/already-settled approval ID;
				// that would fatally kill Projection.Run() and degrade the whole app-server.
				slog.WarnContext(ctx, "codex serverRequest/resolved has no matching pending approval; ignoring idempotently",
					"agent_id", explicitAgent, "session_id", explicitSession, "request_id", reqID)
			} else {
				appData := map[string]any{
					"id":         appID,
					"agent_id":   explicitAgent,
					"session_id": explicitSession,
					"state":      appState,
				}
				if reqID != nil {
					appData["native_id"] = reqID
				}
				events = append(events, store.Event{
					ID:        nextProjectionEventID("approval-" + appID),
					Type:      "approval.upsert",
					AgentID:   explicitAgent,
					SessionID: explicitSession,
					Data:      appData,
				})
			}

			// Restore session status out of waiting_approval once no pending approvals remain.
			sessRows, qErr := queryRows(ctx, tx, "SELECT * FROM sessions WHERE agent_id=? AND id=?", explicitAgent, explicitSession)
			if qErr != nil {
				return nil, fmt.Errorf("query session after codex approval resolved: %w", qErr)
			}
			if len(sessRows) > 0 {
				curStatus := fmt.Sprint(sessRows[0]["status"])
				targetStatus := ""
				switch envStatus {
				case sessiondv1.SessionStatus_SESSION_STATUS_WAITING_APPROVAL:
					targetStatus = "waiting_approval"
				case sessiondv1.SessionStatus_SESSION_STATUS_RUNNING:
					targetStatus = "running"
				case sessiondv1.SessionStatus_SESSION_STATUS_IDLE:
					targetStatus = "idle"
				case sessiondv1.SessionStatus_SESSION_STATUS_ERROR:
					targetStatus = "error"
				default:
					if explicitSt, _ := payload["status"].(string); explicitSt == "waiting_approval" || explicitSt == "running" || explicitSt == "idle" || explicitSt == "error" {
						targetStatus = explicitSt
					} else if curStatus == "waiting_approval" {
						hasOther, pErr := hasOtherPendingApprovalTx(ctx, tx, explicitAgent, explicitSession, appID)
						if pErr != nil {
							return nil, pErr
						}
						if hasOther {
							targetStatus = "waiting_approval"
						} else {
							targetStatus = "running"
						}
					}
				}
				if targetStatus != "" && targetStatus != curStatus {
					if uErr := updateSessionStatusTx(ctx, tx, explicitAgent, explicitSession, targetStatus); uErr != nil {
						return nil, fmt.Errorf("restore codex session status after approval: %w", uErr)
					}
					if updatedSess, rErr := queryRows(ctx, tx, "SELECT * FROM sessions WHERE agent_id=? AND id=?", explicitAgent, explicitSession); rErr == nil && len(updatedSess) > 0 {
						events = append(events, sessionUpsertEvent(explicitAgent, explicitSession, updatedSess[0]))
					}
				}
			}

			cmdID, _ := payload["command_id"].(string)
			if cmdID != "" {
				if _, err := tx.ExecContext(ctx, `UPDATE commands SET state='completed',error=NULL,updated_at=datetime('now') WHERE agent_id=? AND session_id=? AND id=?`, explicitAgent, explicitSession, cmdID); err != nil {
					return nil, fmt.Errorf("update resolved command: %w", err)
				}
				cmdRows, err := queryRows(ctx, tx, "SELECT * FROM commands WHERE agent_id=? AND session_id=? AND id=?", explicitAgent, explicitSession, cmdID)
				if err != nil {
					return nil, fmt.Errorf("query resolved command: %w", err)
				}
				if len(cmdRows) > 0 {
					events = append(events, store.Event{ID: nextProjectionEventID("cmd-" + cmdID), Type: "command.upsert", AgentID: explicitAgent, SessionID: explicitSession, Data: cmdRows[0]})
				}
			}
		}

	case "item/started", "item/completed":
		if item, ok := params["item"].(map[string]any); ok && explicitAgent != "" && explicitSession != "" {
			itemID, _ := item["id"].(string)
			itemType, _ := item["type"].(string)
			turnID := params["turnId"]
			if turnID == nil {
				turnID = payload["turn_id"]
			}
			if images := CodexGeneratedImages(item, explicitSession, itemID); itemID != "" && len(images) > 0 {
				event := liveMessageEvent(explicitAgent, explicitSession, itemID, "assistant", "message", "", nil, false)
				event.Data["attachments"] = images
				event.Data["turn_id"] = turnID
				return []store.Event{event}, nil
			}
			if itemType == "collabAgentToolCall" || itemType == "subAgentActivity" {
				subEvents, err := projectCodexSubagentsTx(ctx, tx, explicitSession, explicitAgent, item)
				if err != nil {
					return nil, err
				}
				events = append(events, subEvents...)
				cmdIDParam := resolveCodexCommandIDTx(ctx, tx, explicitAgent, explicitSession, payload)
				if toolMsg, ok := codexLiveToolMessageEvent(explicitAgent, explicitSession, method, turnID, cmdIDParam, item); ok {
					events = append(events, toolMsg)
				}
			} else if itemID != "" {
				if itemType == "agentMessage" || itemType == "userMessage" || itemType == "reasoning" || itemType == "plan" {
					text, _ := item["text"].(string)
					if itemType == "userMessage" && text == "" {
						text = codexUserContentText(item["content"])
					}
					role := "assistant"
					kind := "message"
					if itemType == "reasoning" {
						kind = "thinking"
					}
					if itemType == "userMessage" {
						role = "user"
					}
					cmdIDParam := resolveCodexCommandIDTx(ctx, tx, explicitAgent, explicitSession, payload)
					event := liveMessageEvent(explicitAgent, explicitSession, itemID, role, kind, text, cmdIDParam, false)
					event.Data["turn_id"] = turnID
					if itemType == "agentMessage" {
						event.Data["delivery"] = item["delivery"]
						event.Data["questions"] = item["questions"]
					}
					if itemType == "userMessage" {
						event.Data["attachments"] = CodexUserAttachments(item["content"], explicitSession, itemID)
					}
					events = append(events, event)
					if method == "item/completed" && itemType == "userMessage" {
						clientID, _ := item["clientId"].(string)
						turnIDStr, _ := turnID.(string)
						if clientID != "" && turnIDStr != "" {
							original, err := codexTurnCommandTx(ctx, tx, explicitAgent, explicitSession, turnIDStr)
							if err != nil {
								return nil, err
							}
							if original != "" && original != clientID {
								delivered, err := projectCodexCommandCompleteTx(ctx, tx, explicitSession, map[string]any{"agent_id": explicitAgent, "session_id": explicitSession, "command_id": clientID})
								if err != nil {
									return nil, err
								}
								events = append(events, delivered...)
							}
						}
					}
				} else {
					taskEvents, err := projectCodexToolTx(ctx, tx, explicitSession, explicitAgent, method, item)
					if err != nil {
						return nil, err
					}
					events = append(events, taskEvents...)
					cmdIDParam := resolveCodexCommandIDTx(ctx, tx, explicitAgent, explicitSession, payload)
					if toolMsg, ok := codexLiveToolMessageEvent(explicitAgent, explicitSession, method, turnID, cmdIDParam, item); ok {
						events = append(events, toolMsg)
					}
				}
			}
		}

	case "item/commandExecution/outputDelta", "item/fileChange/outputDelta", "item/mcpToolCall/progress":
		itemID, _ := params["itemId"].(string)
		if itemID == "" {
			itemID, _ = params["id"].(string)
		}
		if itemID == "" {
			itemID, _ = params["callId"].(string)
		}
		delta, _ := params["delta"].(string)
		if delta == "" {
			delta, _ = params["text"].(string)
		}
		if delta == "" && method == "item/mcpToolCall/progress" {
			if msg, _ := params["message"].(string); msg != "" {
				delta = msg
			} else if prog, ok := params["progress"]; ok && prog != nil {
				delta = codexLiveJSONText(prog)
			}
		}
		if itemID != "" && delta != "" && explicitAgent != "" && explicitSession != "" {
			turnID := params["turnId"]
			if turnID == nil {
				turnID = payload["turn_id"]
			}
			cmdIDParam := resolveCodexCommandIDTx(ctx, tx, explicitAgent, explicitSession, payload)
			events = append(events, codexLiveToolDeltaEvent(explicitAgent, explicitSession, method, itemID, turnID, cmdIDParam, delta, payload, params))
		}

	case "item/agentMessage/delta", "item/reasoning/delta", "item/plan/delta":
		itemID, _ := params["itemId"].(string)
		if itemID == "" {
			itemID, _ = params["id"].(string)
		}
		delta, _ := params["delta"].(string)
		if delta == "" {
			delta, _ = params["text"].(string)
		}
		if itemID != "" && explicitAgent != "" && explicitSession != "" {
			var activeCmdID sql.NullString
			_ = tx.QueryRowContext(ctx, `SELECT id FROM commands WHERE agent_id=? AND session_id=? AND state='running' ORDER BY created_at DESC LIMIT 1`, explicitAgent, explicitSession).Scan(&activeCmdID)
			var cmdIDParam any
			if activeCmdID.Valid && activeCmdID.String != "" {
				cmdIDParam = activeCmdID.String
			}
			kind := "message"
			if method == "item/reasoning/delta" {
				kind = "thinking"
			}
			event := liveMessageEvent(explicitAgent, explicitSession, itemID, "assistant", kind, delta, cmdIDParam, true)
			event.Data["turn_id"] = params["turnId"]
			events = append(events, event)
		}
	}

	events = append(events, store.Event{
		ID:        nextProjectionEventID("codex-notif-" + explicitAgent + "-" + explicitSession),
		Type:      "codex.notification",
		AgentID:   explicitAgent,
		SessionID: explicitSession,
		Data:      payload,
	})
	return events, nil
}

func projectHermesCommandCompleteTx(ctx context.Context, tx *sql.Tx, streamID string, payload map[string]any, envStatus sessiondv1.SessionStatus) ([]store.Event, error) {
	agentID, _ := payload["agent_id"].(string)
	sid, _ := payload["session_id"].(string)
	if sid == "" {
		sid = streamID
	}
	ident, err := resolveSessionIdentity(ctx, tx, streamID, agentID, sid)
	if err != nil {
		return nil, err
	}
	if ident != nil {
		agentID = ident.AgentID
		sid = ident.SessionID
	}

	var events []store.Event
	commandID, _ := payload["command_id"].(string)
	failed, failErr := hermesCommandFailure(payload)
	if agentID != "" && sid != "" {
		messageEvents, err := projectHermesFinalMessageTx(ctx, tx, agentID, sid, payload)
		if err != nil {
			return nil, err
		}
		events = append(events, messageEvents...)
	}
	if commandID != "" && agentID != "" && sid != "" {
		var (
			res     sql.Result
			execErr error
		)
		if failed {
			res, execErr = tx.ExecContext(ctx, `UPDATE commands SET state='failed',error=?,updated_at=datetime('now')
WHERE agent_id=? AND session_id=? AND id=? AND state NOT IN ('completed','failed','cancelled')`,
				failErr, agentID, sid, commandID)
		} else {
			res, execErr = tx.ExecContext(ctx, `UPDATE commands SET state='completed',error=NULL,updated_at=datetime('now')
WHERE agent_id=? AND session_id=? AND id=? AND state NOT IN ('completed','failed','cancelled')`,
				agentID, sid, commandID)
		}
		if execErr != nil {
			return nil, fmt.Errorf("update hermes command complete: %w", execErr)
		}
		if affected, _ := res.RowsAffected(); affected > 0 {
			cmdRows, _ := queryRows(ctx, tx, "SELECT * FROM commands WHERE agent_id=? AND session_id=? AND id=?", agentID, sid, commandID)
			if len(cmdRows) > 0 {
				events = append(events, store.Event{
					ID:        fmt.Sprintf("cmd-%s-%d", commandID, time.Now().UnixNano()),
					Type:      "command.upsert",
					AgentID:   agentID,
					SessionID: sid,
					Data:      cmdRows[0],
				})
			}
		}
	}

	if agentID != "" && sid != "" {
		sessRows, qErr := queryRows(ctx, tx, "SELECT status FROM sessions WHERE agent_id=? AND id=?", agentID, sid)
		if qErr != nil {
			return nil, fmt.Errorf("query session status: %w", qErr)
		}
		if len(sessRows) > 0 {
			targetStatus := "idle"
			switch envStatus {
			case sessiondv1.SessionStatus_SESSION_STATUS_WAITING_APPROVAL:
				targetStatus = "waiting_approval"
			case sessiondv1.SessionStatus_SESSION_STATUS_RUNNING:
				targetStatus = "running"
			case sessiondv1.SessionStatus_SESSION_STATUS_ERROR:
				targetStatus = "error"
			case sessiondv1.SessionStatus_SESSION_STATUS_IDLE:
				targetStatus = "idle"
			default:
				if failed {
					targetStatus = "error"
				}
			}

			// When Hermes reaches a terminal idle/error state, settle any lingering
			// pending approvals so sessions never deadlock in waiting_approval.
			if targetStatus == "idle" || targetStatus == "error" {
				settleState := "resolved"
				if targetStatus == "error" || failed {
					settleState = "rejected"
				}
				cleanup, cErr := cleanupPendingApprovalsTx(ctx, tx, agentID, sid, settleState)
				if cErr != nil {
					return nil, fmt.Errorf("cleanup hermes pending approvals: %w", cErr)
				}
				events = append(events, cleanup...)
			}

			execErr := updateSessionStatusTx(ctx, tx, agentID, sid, targetStatus)
			if execErr != nil {
				return nil, fmt.Errorf("update hermes session status: %w", execErr)
			}
			updatedSess, _ := queryRows(ctx, tx, "SELECT * FROM sessions WHERE agent_id=? AND id=?", agentID, sid)
			if len(updatedSess) > 0 {
				events = append(events, sessionUpsertEvent(agentID, sid, updatedSess[0]))
			}
		}
	}

	events = append(events, store.Event{
		ID:        fmt.Sprintf("hermes-cmd-%s-%d", sid, time.Now().UnixNano()),
		Type:      "hermes.command_complete",
		AgentID:   agentID,
		SessionID: sid,
		Data:      payload,
	})
	return events, nil
}

func projectHermesCompactionTx(ctx context.Context, tx *sql.Tx, streamID string, payload map[string]any) ([]store.Event, error) {
	agentID, _ := payload["agent_id"].(string)
	sid, _ := payload["session_id"].(string)
	if sid == "" {
		sid = streamID
	}
	ident, err := resolveSessionIdentity(ctx, tx, streamID, agentID, sid)
	if err != nil {
		return nil, err
	}
	if ident != nil {
		agentID = ident.AgentID
		sid = ident.SessionID
	}

	compactionID, _ := payload["id"].(string)
	state, _ := payload["state"].(string)

	labels := map[string]string{
		"running":   "正在压缩上下文",
		"completed": "上下文压缩完成",
		"failed":    "上下文压缩失败",
		"unknown":   "上下文压缩状态未确认",
	}
	text := labels[state]
	if text == "" {
		text = "上下文压缩"
	}

	createdAt, _ := payload["created_at"].(string)
	if createdAt == "" {
		createdAt = time.Now().UTC().Format(time.RFC3339)
	}

	var events []store.Event
	if compactionID != "" && agentID != "" && sid != "" {
		event := liveMessageEvent(agentID, sid, compactionID, "system", "message", text, nil, false)
		event.Data["created_at"] = createdAt
		events = append(events, event)
	}

	events = append(events, store.Event{
		ID:        fmt.Sprintf("hermes-compaction-%s-%d", sid, time.Now().UnixNano()),
		Type:      "hermes.compaction",
		AgentID:   agentID,
		SessionID: sid,
		Data:      payload,
	})
	return events, nil
}

func extractGrokText(value any) string {
	if value == nil {
		return ""
	}
	switch v := value.(type) {
	case string:
		return v
	case map[string]any:
		if text, ok := v["text"].(string); ok {
			return text
		}
		if content, exists := v["content"]; exists {
			return extractGrokText(content)
		}
		return ""
	case []any:
		var sb strings.Builder
		for _, item := range v {
			sb.WriteString(extractGrokText(item))
		}
		return sb.String()
	default:
		return fmt.Sprint(v)
	}
}

func projectGrokNotificationTx(ctx context.Context, tx *sql.Tx, streamID string, payload map[string]any) ([]store.Event, error) {
	return handleGrokNotificationTx(ctx, tx, streamID, payload)
}

func legacyGrokNotificationTx(ctx context.Context, tx *sql.Tx, streamID string, payload map[string]any) ([]store.Event, error) {
	agentID, _ := payload["agent_id"].(string)
	sid, _ := payload["session_id"].(string)
	if sid == "" {
		sid = streamID
	}
	ident, err := resolveSessionIdentity(ctx, tx, streamID, agentID, sid)
	if err != nil {
		return nil, err
	}
	if ident != nil {
		agentID = ident.AgentID
		sid = ident.SessionID
	}

	frame, _ := payload["frame"].(map[string]any)
	if frame == nil {
		frame = payload
	}

	var events []store.Event
	params, _ := frame["params"].(map[string]any)
	update, _ := params["update"].(map[string]any)
	if update != nil && agentID != "" && sid != "" {
		kind, _ := update["sessionUpdate"].(string)
		if kind == "turn_completed" {
			err := updateSessionStatusTx(ctx, tx, agentID, sid, "idle")
			if err != nil {
				return nil, fmt.Errorf("update grok session idle: %w", err)
			}
			_, err = tx.ExecContext(ctx, `UPDATE tasks SET status='completed',updated_at=datetime('now') WHERE agent_id=? AND session_id=? AND status='running'`, agentID, sid)
			if err != nil {
				return nil, fmt.Errorf("update grok tasks completed: %w", err)
			}
			sessRows, _ := queryRows(ctx, tx, "SELECT * FROM sessions WHERE agent_id=? AND id=?", agentID, sid)
			if len(sessRows) > 0 {
				events = append(events, sessionUpsertEvent(agentID, sid, sessRows[0]))
			}
		} else if kind == "agent_message_chunk" || kind == "agent_thought_chunk" || kind == "user_message_chunk" {
			text := extractGrokText(update["content"])
			if text != "" {
				role := "assistant"
				itemType := "message"
				if kind == "agent_thought_chunk" {
					itemType = "thinking"
				} else if kind == "user_message_chunk" {
					role = "user"
				}

				token := ""
				if meta, ok := params["_meta"].(map[string]any); ok {
					token, _ = meta["promptId"].(string)
				}
				if token == "" {
					if meta, ok := update["_meta"].(map[string]any); ok {
						token, _ = meta["promptId"].(string)
					}
				}
				if token == "" {
					if meta, ok := frame["_meta"].(map[string]any); ok {
						token, _ = meta["promptId"].(string)
					}
				}

				var activeCmdID sql.NullString
				_ = tx.QueryRowContext(ctx, `SELECT id FROM commands WHERE agent_id=? AND session_id=? AND state='running' ORDER BY created_at DESC LIMIT 1`, agentID, sid).Scan(&activeCmdID)
				if token == "" && activeCmdID.Valid {
					token = activeCmdID.String
				}
				if token == "" {
					_ = tx.QueryRowContext(ctx, `SELECT id FROM commands WHERE agent_id=? AND session_id=? ORDER BY created_at DESC LIMIT 1`, agentID, sid).Scan(&activeCmdID)
					if activeCmdID.Valid {
						token = activeCmdID.String
					}
				}
				if token == "" {
					token = fmt.Sprintf("t-%d", time.Now().UnixMilli())
				}

				suffix := "reply"
				if kind == "agent_thought_chunk" {
					suffix = "thought"
				} else if kind == "user_message_chunk" {
					suffix = "user"
				}
				msgID := fmt.Sprintf("grok_%s_%s", token, suffix)

				var cmdIDParam any
				if activeCmdID.Valid && activeCmdID.String != "" {
					cmdIDParam = activeCmdID.String
				}

				events = append(events, liveMessageEvent(agentID, sid, msgID, role, itemType, text, cmdIDParam, true))
			}
		}
	}

	events = append(events, store.Event{
		ID:        fmt.Sprintf("grok-notif-%s-%d", sid, time.Now().UnixNano()),
		Type:      "grok.notification",
		AgentID:   agentID,
		SessionID: sid,
		Data:      payload,
	})
	return events, nil
}

func projectGrokCompletedTx(ctx context.Context, tx *sql.Tx, streamID string, payload map[string]any) ([]store.Event, error) {
	agentID, _ := payload["agent_id"].(string)
	sid, _ := payload["session_id"].(string)
	if sid == "" {
		sid = streamID
	}
	ident, err := resolveSessionIdentity(ctx, tx, streamID, agentID, sid)
	if err != nil {
		return nil, err
	}
	if ident != nil {
		agentID = ident.AgentID
		sid = ident.SessionID
	}

	commandID, _ := payload["command_id"].(string)
	errVal := payload["error"]

	state := "completed"
	if errVal != nil {
		state = "failed"
	} else if c, ok := payload["cancelled"].(bool); ok && c {
		state = "cancelled"
	}

	var events []store.Event
	if result, ok := payload["result"].(map[string]any); ok {
		if meta, ok := result["_meta"].(map[string]any); ok {
			if usage, ok := meta["usage"].(map[string]any); ok {
				model := payload["model"]
				if models, ok := usage["modelUsage"].(map[string]any); ok && len(models) == 1 {
					for name := range models {
						model = name
					}
				}
				events = append(events, projectGrokUsageMetricsTx(ctx, tx, sid, agentID, usage, model)...)
			}
		}
	}
	cleanup, err := cleanupPendingApprovalsTx(ctx, tx, agentID, sid, "rejected")
	if err != nil {
		return nil, err
	}
	events = append(events, cleanup...)
	if commandID != "" && agentID != "" && sid != "" {
		_, err := tx.ExecContext(ctx, `UPDATE commands SET state=?,error=?,updated_at=datetime('now')
WHERE agent_id=? AND session_id=? AND id=?`, state, errVal, agentID, sid, commandID)
		if err != nil {
			return nil, fmt.Errorf("update grok command: %w", err)
		}
		cmdRows, _ := queryRows(ctx, tx, "SELECT * FROM commands WHERE agent_id=? AND session_id=? AND id=?", agentID, sid, commandID)
		if len(cmdRows) > 0 {
			events = append(events, store.Event{
				ID:        fmt.Sprintf("cmd-%s-%d", commandID, time.Now().UnixNano()),
				Type:      "command.upsert",
				AgentID:   agentID,
				SessionID: sid,
				Data:      cmdRows[0],
			})
		}
	}

	sessStatus := "idle"
	if state == "failed" {
		sessStatus = "error"
	}
	if agentID != "" && sid != "" {
		err := updateSessionStatusTx(ctx, tx, agentID, sid, sessStatus)
		if err != nil {
			return nil, fmt.Errorf("update grok session: %w", err)
		}
		sessRows, _ := queryRows(ctx, tx, "SELECT * FROM sessions WHERE agent_id=? AND id=?", agentID, sid)
		if len(sessRows) > 0 {
			events = append(events, sessionUpsertEvent(agentID, sid, sessRows[0]))
		}
	}

	events = append(events, store.Event{
		ID:        fmt.Sprintf("grok-comp-%s-%d", sid, time.Now().UnixNano()),
		Type:      "grok.completed",
		AgentID:   agentID,
		SessionID: sid,
		Data:      payload,
	})
	return events, nil
}

func projectTokenMetricsTx(ctx context.Context, tx *sql.Tx, streamID, agentID string, payload map[string]any) ([]store.Event, error) {
	sid, _ := payload["session_id"].(string)
	if sid == "" {
		sid = streamID
	}
	aid, _ := payload["agent_id"].(string)
	if aid == "" {
		aid = agentID
	}

	ident, err := resolveSessionIdentity(ctx, tx, streamID, aid, sid)
	if err != nil {
		return nil, err
	}
	if ident != nil {
		aid = ident.AgentID
		sid = ident.SessionID
	}

	model, _ := payload["model"].(string)
	date, _ := payload["date"].(string)
	if date == "" {
		date = time.Now().UTC().Format("2006-01-02")
	}

	getInt := func(k string) int64 {
		val := payload[k]
		if num, ok := val.(json.Number); ok {
			n, _ := num.Int64()
			return n
		}
		if n, ok := val.(int64); ok {
			return n
		}
		if f, ok := val.(float64); ok {
			return int64(f)
		}
		return 0
	}

	hasKey := func(k string) bool {
		_, ok := payload[k]
		return ok
	}
	hasCum := hasKey("total_tokens") || hasKey("input_tokens") || hasKey("output_tokens")

	inputTokens := getInt("input_tokens")
	outputTokens := getInt("output_tokens")
	cachedTokens := getInt("cached_tokens")
	reasoningTokens := getInt("reasoning_tokens")
	totalTokens := getInt("total_tokens")
	contextWindow := getInt("context_window")
	lastInputTokens := getInt("last_input_tokens")
	lastOutputTokens := getInt("last_output_tokens")
	lastReasoningTokens := getInt("last_reasoning_tokens")

	if model != "" && aid != "" && sid != "" {
		// Handoff summary forks inherit the parent thread's entire cumulative token
		// counter in native Codex/Hermes runtimes. Skip persisting token_metrics for
		// these ephemeral helper forks so historical totals are never double-counted.
		var sessEphemeral bool
		var sessTitle string
		if tx.QueryRowContext(ctx, `SELECT ephemeral, COALESCE(title, '') FROM sessions WHERE agent_id=? AND id=?`, aid, sid).Scan(&sessEphemeral, &sessTitle) == nil &&
			sessEphemeral && sessTitle == "转交摘要" {
			return []store.Event{{
				ID:        fmt.Sprintf("token-usage-%s-%d", sid, time.Now().UnixNano()),
				Type:      "token.usage",
				AgentID:   aid,
				SessionID: sid,
				Data:      payload,
			}}, nil
		}

		var prevOut, prevReason int64
		_ = tx.QueryRowContext(ctx,
			`SELECT output_tokens, reasoning_tokens
			 FROM token_metrics WHERE agent_id=? AND session_id=?
			 ORDER BY updated_at DESC LIMIT 1`,
			aid, sid,
		).Scan(&prevOut, &prevReason)

		speedPrefKey := "session_speed:" + aid + "\x00" + sid
		var prevSpeed float64
		var rawSpeedPref string
		if err := tx.QueryRowContext(ctx, `SELECT value FROM workspace_preferences WHERE "key"=?`, speedPrefKey).Scan(&rawSpeedPref); err == nil && rawSpeedPref != "" {
			if parsedSpeed, ok := ParseSessionSpeedPref(rawSpeedPref); ok {
				prevSpeed = parsedSpeed
			}
		}

		if payload["provider"] == "antigravity" {
			if !hasCum {
				if err := tx.QueryRowContext(ctx,
					`SELECT input_tokens, output_tokens, cached_tokens, reasoning_tokens, total_tokens
					 FROM token_metrics WHERE agent_id=? AND session_id=? AND total_tokens > 0
					 ORDER BY total_tokens DESC, updated_at DESC LIMIT 1`,
					aid, sid,
				).Scan(&inputTokens, &outputTokens, &cachedTokens, &reasoningTokens, &totalTokens); err == nil && totalTokens > 0 {
					payload["input_tokens"] = inputTokens
					payload["output_tokens"] = outputTokens
					payload["cached_tokens"] = cachedTokens
					payload["reasoning_tokens"] = reasoningTokens
					payload["total_tokens"] = totalTokens
				}
			}
			if lastInputTokens == 0 && contextWindow > 0 {
				var prevLastIn int64
				if err := tx.QueryRowContext(ctx,
					`SELECT last_input_tokens FROM token_metrics WHERE agent_id=? AND session_id=? AND last_input_tokens > 0 ORDER BY updated_at DESC LIMIT 1`,
					aid, sid,
				).Scan(&prevLastIn); err == nil && prevLastIn > 0 {
					lastInputTokens = prevLastIn
					payload["last_input_tokens"] = lastInputTokens
				}
			}
		}

		var computedSpeed float64
		if tracker := speedTrackerFromContext(ctx); tracker != nil {
			providerStr, _ := payload["provider"].(string)
			curGen := generatedTokens(outputTokens, reasoningTokens)
			prevGen := generatedTokens(prevOut, prevReason)
			explicitDelta := generatedTokens(lastOutputTokens, lastReasoningTokens)
			if tps, ok := tracker.ObserveUsage(aid, sid, curGen, explicitDelta, prevGen, hasCum, providerStr, activityTimeFromContext(ctx)); ok {
				computedSpeed = tps
				payload["speed"] = tps
				if encoded, mErr := json.Marshal(encodeSessionSpeedPref(tps)); mErr == nil {
					_, _ = tx.ExecContext(ctx, `INSERT INTO workspace_preferences("key",value) VALUES(?,?) ON CONFLICT("key") DO UPDATE SET value=excluded.value`, speedPrefKey, string(encoded))
				}
			}
		}
		if computedSpeed == 0 && prevSpeed > 0 {
			payload["speed"] = prevSpeed
		}

		nowStr := time.Now().UTC().Format("2006-01-02 15:04:05.000000")
		_, err := tx.ExecContext(ctx, `INSERT INTO token_metrics
(agent_id,session_id,model,provider,date,input_tokens,output_tokens,cached_tokens,reasoning_tokens,total_tokens,context_window,last_input_tokens,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(agent_id,session_id,model,date) DO UPDATE SET
input_tokens=CASE WHEN excluded.total_tokens >= token_metrics.total_tokens THEN excluded.input_tokens ELSE token_metrics.input_tokens END,
output_tokens=CASE WHEN excluded.total_tokens >= token_metrics.total_tokens THEN excluded.output_tokens ELSE token_metrics.output_tokens END,
cached_tokens=CASE WHEN excluded.total_tokens >= token_metrics.total_tokens THEN excluded.cached_tokens ELSE token_metrics.cached_tokens END,
reasoning_tokens=CASE WHEN excluded.total_tokens >= token_metrics.total_tokens THEN excluded.reasoning_tokens ELSE token_metrics.reasoning_tokens END,
total_tokens=MAX(token_metrics.total_tokens, excluded.total_tokens),
context_window=CASE WHEN excluded.context_window > 0 THEN excluded.context_window ELSE token_metrics.context_window END,
last_input_tokens=CASE WHEN excluded.last_input_tokens > 0 THEN excluded.last_input_tokens ELSE token_metrics.last_input_tokens END,
updated_at=excluded.updated_at`,
			aid, sid, model, payload["provider"], date, inputTokens, outputTokens, cachedTokens, reasoningTokens, totalTokens, contextWindow, lastInputTokens, nowStr)
		if err != nil {
			return nil, fmt.Errorf("upsert token metrics: %w", err)
		}
	}

	return []store.Event{{
		ID:        fmt.Sprintf("token-usage-%s-%d", sid, time.Now().UnixNano()),
		Type:      "token.usage",
		AgentID:   aid,
		SessionID: sid,
		Data:      payload,
	}}, nil
}

func projectTaskUpsertTx(ctx context.Context, tx *sql.Tx, streamID, agentID string, payload map[string]any) ([]store.Event, error) {
	taskID, _ := payload["id"].(string)
	if taskID == "" {
		return nil, fmt.Errorf("%w: task missing id", ErrCorruptedFrame)
	}

	sid, _ := payload["session_id"].(string)
	if sid == "" {
		sid = streamID
	}
	aid, _ := payload["agent_id"].(string)
	if aid == "" {
		aid = agentID
	}

	ident, err := resolveSessionIdentity(ctx, tx, streamID, aid, sid)
	if err != nil {
		return nil, err
	}
	if ident != nil {
		aid = ident.AgentID
		sid = ident.SessionID
	}

	kind, _ := payload["kind"].(string)
	title, _ := payload["title"].(string)
	status, _ := payload["status"].(string)

	persisted := payload
	if kind == "tool" || kind == "subagent" {
		// Keep tool status metadata; arguments and output belong to native history.
		persisted = make(map[string]any, len(payload))
		for key, value := range payload {
			persisted[key] = value
		}
		progress, _ := payload["progress"].(map[string]any)
		metadata := map[string]any{}
		for _, key := range []string{"source", "native_status", "exit_code", "blocking", "child_session_id", "subagent_id", "delegation_id", "task_index", "tool", "model", "reasoning_effort", "agent_path", "tool_count"} {
			if value, ok := progress[key]; ok {
				metadata[key] = value
			}
		}
		persisted["progress"], persisted["command"], persisted["logs"] = metadata, nil, []any{}
	}
	progressJSON, _ := json.Marshal(persisted["progress"])
	logsJSON, _ := json.Marshal(persisted["logs"])
	if len(logsJSON) == 0 {
		logsJSON = []byte("[]")
	}

	now := time.Now().UTC().Format(time.RFC3339)
	_, err = tx.ExecContext(ctx, `INSERT INTO tasks(id,session_id,agent_id,kind,title,status,progress,command,logs,target_id,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(agent_id,session_id,id) DO UPDATE SET kind=excluded.kind,title=excluded.title,status=excluded.status,
progress=excluded.progress,command=excluded.command,logs=excluded.logs,target_id=excluded.target_id,updated_at=excluded.updated_at`,
		taskID, sid, aid, kind, title, status, string(progressJSON), persisted["command"], string(logsJSON), payload["target_id"], now, now)
	if err != nil {
		return nil, fmt.Errorf("upsert task: %w", err)
	}

	taskRows, _ := queryRows(ctx, tx, "SELECT * FROM tasks WHERE agent_id=? AND session_id=? AND id=?", aid, sid, taskID)
	data := payload
	if len(taskRows) > 0 {
		data = taskRows[0]
	}

	events := []store.Event{{
		ID:        fmt.Sprintf("task-%s-%d", taskID, time.Now().UnixNano()),
		Type:      "task.upsert",
		AgentID:   aid,
		SessionID: sid,
		Data:      data,
	}}
	if kind == "tool" || kind == "subagent" {
		live := make(map[string]any, len(data))
		for key, value := range data {
			live[key] = value
		}
		live["progress"], live["command"], live["logs"] = payload["progress"], payload["command"], payload["logs"]
		events = append(events, store.Event{ID: fmt.Sprintf("tool-live-%s-%d", taskID, time.Now().UnixNano()), Type: "task.live", AgentID: aid, SessionID: sid, Data: live})
	}
	return events, nil
}
