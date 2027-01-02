package journal

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"time"
)

// snapshotPayload deep-copies a payload map while normalizing primitive numeric
// values to json.Number so AppendBatch avoids a redundant JSON decode pass on
// standard map/slice payloads. Exotic types fall back to DecodePayload.
func snapshotPayload(payload map[string]any) (map[string]any, bool) {
	if payload == nil {
		return nil, true
	}
	out := make(map[string]any, len(payload))
	for k, v := range payload {
		cloned, ok := snapshotValue(v)
		if !ok {
			return nil, false
		}
		out[k] = cloned
	}
	return out, true
}

func snapshotValue(v any) (any, bool) {
	switch x := v.(type) {
	case nil, bool, string, json.Number:
		return x, true
	case int:
		return json.Number(strconv.FormatInt(int64(x), 10)), true
	case int8:
		return json.Number(strconv.FormatInt(int64(x), 10)), true
	case int16:
		return json.Number(strconv.FormatInt(int64(x), 10)), true
	case int32:
		return json.Number(strconv.FormatInt(int64(x), 10)), true
	case int64:
		return json.Number(strconv.FormatInt(x, 10)), true
	case uint:
		return json.Number(strconv.FormatUint(uint64(x), 10)), true
	case uint8:
		return json.Number(strconv.FormatUint(uint64(x), 10)), true
	case uint16:
		return json.Number(strconv.FormatUint(uint64(x), 10)), true
	case uint32:
		return json.Number(strconv.FormatUint(uint64(x), 10)), true
	case uint64:
		return json.Number(strconv.FormatUint(x, 10)), true
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, false
		}
		return json.Number(strconv.FormatFloat(f, 'g', -1, 32)), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, false
		}
		return json.Number(strconv.FormatFloat(x, 'g', -1, 64)), true
	case map[string]any:
		return snapshotPayload(x)
	case []any:
		if x == nil {
			return nil, true
		}
		arr := make([]any, len(x))
		for i, item := range x {
			cloned, ok := snapshotValue(item)
			if !ok {
				return nil, false
			}
			arr[i] = cloned
		}
		return arr, true
	default:
		return nil, false
	}
}

// AppendBatch commits a bounded group atomically, amortizing WAL commit overhead.
// Callers must not publish any member before this returns successfully.
func (s *Store) AppendBatch(frames []Frame) ([]Frame, error) {
	if len(frames) == 0 {
		return []Frame{}, nil
	}
	encoded := make([][]byte, len(frames))
	snapshots := make([]map[string]any, len(frames))
	for i, f := range frames {
		if math.IsNaN(f.Timestamp) || math.IsInf(f.Timestamp, 0) {
			return nil, fmt.Errorf("timestamp must be finite")
		}
		var err error
		encoded[i], err = encodePayload(f.Payload)
		if err != nil {
			return nil, err
		}
		if snap, ok := snapshotPayload(f.Payload); ok {
			snapshots[i] = snap
		} else if err = DecodePayload(encoded[i], &snapshots[i]); err != nil {
			return nil, err
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	result := make([]Frame, len(frames))
	touched := make([]streamKey, 0, len(frames))
	seenStreams := make(map[streamKey]struct{}, len(frames))
	for i, f := range frames {
		var retired int
		if err = tx.QueryRow(`SELECT COALESCE((SELECT retired FROM catalog WHERE daemon_id=? AND session_id=?),0)`, f.DaemonID, f.SessionID).Scan(&retired); err != nil {
			return nil, err
		}
		if retired != 0 {
			return nil, fmt.Errorf("session has been retired")
		}
		if err = tx.QueryRow(`SELECT COALESCE((SELECT max_seq FROM stream_watermarks WHERE daemon_id=? AND session_id=?),0)+1`, f.DaemonID, f.SessionID).Scan(&f.SeqID); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(`INSERT INTO frames(daemon_id,session_id,seq_id,event,payload,status,timestamp) VALUES (?,?,?,?,?,?,?)`, f.DaemonID, f.SessionID, f.SeqID, f.Event, encoded[i], f.Status, f.Timestamp); err != nil {
			return nil, err
		}
		if f.Event != "runtime.owner" && f.Status != "" {
			if _, err = tx.Exec(`INSERT INTO catalog(daemon_id,session_id,status) VALUES (?,?,?) ON CONFLICT(daemon_id,session_id) DO UPDATE SET status=excluded.status`, f.DaemonID, f.SessionID, f.Status); err != nil {
				return nil, err
			}
		} else {
			// Stateless connector events still belong to replay. Register the
			// stream atomically without changing an existing authoritative status.
			if _, err = tx.Exec(`INSERT OR IGNORE INTO catalog(daemon_id,session_id,status) VALUES (?,?,'idle')`, f.DaemonID, f.SessionID); err != nil {
				return nil, err
			}
		}
		sk := streamKey{daemonID: f.DaemonID, sessionID: f.SessionID}
		if _, exists := seenStreams[sk]; !exists {
			seenStreams[sk] = struct{}{}
			touched = append(touched, sk)
		}
		f.Payload = snapshots[i]
		result[i] = f
	}
	if err = pruneFrames(tx, time.Now(), false, touched); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return result, nil
}
