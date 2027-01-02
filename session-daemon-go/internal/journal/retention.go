package journal

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Retention bounds encoded transport data, including a per-frame metadata
// allowance. SQLite file pages are reused; this is not a physical file-size cap.
type Retention struct {
	TotalBytes   int64         `json:"total_bytes"`
	SessionBytes int64         `json:"session_bytes"`
	MaxAge       time.Duration `json:"-"`
}

const (
	defaultRetentionTotalBytes   int64 = 96 * 1024 * 1024
	defaultRetentionSessionBytes int64 = 12 * 1024 * 1024
	defaultRetentionMaxAgeSec    int64 = 604800
)

type streamKey struct {
	daemonID  string
	sessionID string
}

func migrateRetention(db *sql.DB) error {
	_, err := db.Exec(`
 CREATE TABLE IF NOT EXISTS stream_watermarks(daemon_id TEXT NOT NULL,session_id TEXT NOT NULL,max_seq INTEGER NOT NULL,bytes INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(daemon_id,session_id));
 CREATE INDEX IF NOT EXISTS ix_stream_watermarks_bytes ON stream_watermarks(bytes);
 CREATE TABLE IF NOT EXISTS frame_retention(frame_rowid INTEGER PRIMARY KEY,bytes INTEGER NOT NULL,received REAL NOT NULL);
 CREATE INDEX IF NOT EXISTS frame_retention_age ON frame_retention(received);
 CREATE INDEX IF NOT EXISTS frame_retention_age_id ON frame_retention(received,frame_rowid,bytes);
 CREATE TABLE IF NOT EXISTS retention_settings(id INTEGER PRIMARY KEY CHECK(id=1),total_bytes INTEGER NOT NULL,session_bytes INTEGER NOT NULL,max_age REAL NOT NULL,last_prune REAL NOT NULL DEFAULT 0);
 INSERT OR IGNORE INTO retention_settings VALUES(1,100663296,12582912,604800,0);
 UPDATE retention_settings SET total_bytes=100663296,session_bytes=12582912 WHERE id=1 AND total_bytes=268435456 AND session_bytes=16777216 AND max_age=604800;
 CREATE TABLE IF NOT EXISTS retention_usage(id INTEGER PRIMARY KEY CHECK(id=1),bytes INTEGER NOT NULL);
 INSERT OR IGNORE INTO retention_usage VALUES(1,0);
 INSERT OR IGNORE INTO frame_retention SELECT rowid,length(CAST(payload AS BLOB))+length(event)+length(session_id)+length(daemon_id)+128,unixepoch('now') FROM frames;
 INSERT INTO stream_watermarks SELECT daemon_id,session_id,MAX(seq_id),0 FROM frames GROUP BY daemon_id,session_id ON CONFLICT(daemon_id,session_id) DO UPDATE SET max_seq=MAX(max_seq,excluded.max_seq);
 UPDATE stream_watermarks SET bytes=COALESCE((SELECT SUM(r.bytes) FROM frames f JOIN frame_retention r ON r.frame_rowid=f.rowid WHERE f.daemon_id=stream_watermarks.daemon_id AND f.session_id=stream_watermarks.session_id),0);
 UPDATE retention_usage SET bytes=(SELECT COALESCE(SUM(bytes),0) FROM frame_retention);
 CREATE TRIGGER IF NOT EXISTS frames_retention_insert AFTER INSERT ON frames BEGIN
 INSERT INTO frame_retention VALUES(new.rowid,length(CAST(new.payload AS BLOB))+length(new.event)+length(new.session_id)+length(new.daemon_id)+128,unixepoch('now'));
 INSERT INTO stream_watermarks VALUES(new.daemon_id,new.session_id,new.seq_id,(SELECT bytes FROM frame_retention WHERE frame_rowid=new.rowid)) ON CONFLICT(daemon_id,session_id) DO UPDATE SET max_seq=MAX(max_seq,new.seq_id),bytes=bytes+excluded.bytes;
 UPDATE retention_usage SET bytes=bytes+(SELECT bytes FROM frame_retention WHERE frame_rowid=new.rowid);
 END;
 CREATE TRIGGER IF NOT EXISTS frames_retention_delete AFTER DELETE ON frames BEGIN
 UPDATE stream_watermarks SET bytes=bytes-(SELECT bytes FROM frame_retention WHERE frame_rowid=old.rowid) WHERE daemon_id=old.daemon_id AND session_id=old.session_id;
 UPDATE retention_usage SET bytes=bytes-(SELECT bytes FROM frame_retention WHERE frame_rowid=old.rowid);
 DELETE FROM frame_retention WHERE frame_rowid=old.rowid;
 END;`)
	return err
}

func (s *Store) SetRetention(r Retention) error {
	if r.TotalBytes <= 0 || r.SessionBytes <= 0 || r.SessionBytes > r.TotalBytes || r.MaxAge <= 0 {
		return fmt.Errorf("invalid journal retention limits")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`UPDATE retention_settings SET total_bytes=?,session_bytes=?,max_age=?,last_prune=0 WHERE id=1`, r.TotalBytes, r.SessionBytes, r.MaxAge.Seconds()); err != nil {
		return err
	}
	if err = pruneFrames(tx, time.Now(), true, nil); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Prune(now time.Time) error {
	opCfg := s.operationRetentionConfig()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = pruneFrames(tx, now, true, nil); err != nil {
		return err
	}
	if _, err = pruneOperationsTx(tx, now, opCfg); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.lastOpPrune.Store(now.UnixNano())
	_, _ = s.db.Exec(`PRAGMA incremental_vacuum(128)`)
	return nil
}

const deleteRowIDChunkSize = 500

func deleteFrameRowIDs(tx *sql.Tx, rowIDs []int64) error {
	if len(rowIDs) == 0 {
		return nil
	}
	for start := 0; start < len(rowIDs); start += deleteRowIDChunkSize {
		end := min(start+deleteRowIDChunkSize, len(rowIDs))
		chunk := rowIDs[start:end]
		args := make([]any, len(chunk))
		var placeholders strings.Builder
		placeholders.Grow(len(chunk) * 2)
		for i, id := range chunk {
			if i > 0 {
				placeholders.WriteByte(',')
			}
			placeholders.WriteByte('?')
			args[i] = id
		}
		if _, err := tx.Exec(`DELETE FROM frames WHERE rowid IN (`+placeholders.String()+`)`, args...); err != nil {
			return err
		}
	}
	return nil
}

func pruneFrames(tx *sql.Tx, now time.Time, force bool, touched []streamKey) error {
	var total, perSession int64
	var age, last float64
	if err := tx.QueryRow(`SELECT total_bytes,session_bytes,max_age,last_prune FROM retention_settings WHERE id=1`).Scan(&total, &perSession, &age, &last); err != nil {
		return err
	}
	current := float64(now.UnixMicro()) / 1e6
	if force || current-last >= 60 {
		if _, err := tx.Exec(`DELETE FROM frames WHERE rowid IN (SELECT frame_rowid FROM frame_retention WHERE received<?)`, current-age); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE retention_settings SET last_prune=? WHERE id=1`, current); err != nil {
			return err
		}
	}

	// Enforce per-session byte cap without scanning all historical streams:
	// - On incremental AppendBatch (force==false, len(touched)>0), probe only the
	//   exact touched streams via PRIMARY KEY lookup.
	// - On full Prune/SetRetention, query via ix_stream_watermarks_bytes index.
	type overStream struct {
		daemonID  string
		sessionID string
		bytes     int64
	}
	var streams []overStream
	if !force && len(touched) > 0 {
		for _, sk := range touched {
			var b int64
			err := tx.QueryRow(`SELECT bytes FROM stream_watermarks WHERE daemon_id=? AND session_id=?`, sk.daemonID, sk.sessionID).Scan(&b)
			if err == sql.ErrNoRows {
				continue
			}
			if err != nil {
				return err
			}
			if b > perSession {
				streams = append(streams, overStream{daemonID: sk.daemonID, sessionID: sk.sessionID, bytes: b})
			}
		}
	} else {
		rows, err := tx.Query(`SELECT daemon_id,session_id,bytes FROM stream_watermarks WHERE bytes>?`, perSession)
		if err != nil {
			return err
		}
		for rows.Next() {
			var st overStream
			if err = rows.Scan(&st.daemonID, &st.sessionID, &st.bytes); err != nil {
				rows.Close()
				return err
			}
			streams = append(streams, st)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
	}
	for _, stream := range streams {
		need := stream.bytes - perSession
		if need <= 0 {
			continue
		}
		fRows, err := tx.Query(
			`SELECT f.rowid,r.bytes FROM frames f JOIN frame_retention r ON r.frame_rowid=f.rowid WHERE f.daemon_id=? AND f.session_id=? ORDER BY f.seq_id ASC`,
			stream.daemonID, stream.sessionID,
		)
		if err != nil {
			return err
		}
		var evict []int64
		var freed int64
		for fRows.Next() {
			var rid, sz int64
			if err = fRows.Scan(&rid, &sz); err != nil {
				fRows.Close()
				return err
			}
			evict = append(evict, rid)
			freed += sz
			if freed >= need {
				break
			}
		}
		err = fRows.Err()
		fRows.Close()
		if err != nil {
			return err
		}
		if err = deleteFrameRowIDs(tx, evict); err != nil {
			return err
		}
	}

	// Re-read global usage after age and per-session evictions, then enforce global cap
	// via O(k) covering-index prefix scan on frame_retention_age_id(received, frame_rowid, bytes).
	var used int64
	if err := tx.QueryRow(`SELECT bytes FROM retention_usage WHERE id=1`).Scan(&used); err != nil {
		return err
	}
	if used > total {
		need := used - total
		gRows, err := tx.Query(`SELECT frame_rowid,bytes FROM frame_retention ORDER BY received ASC,frame_rowid ASC`)
		if err != nil {
			return err
		}
		var evict []int64
		var freed int64
		for gRows.Next() {
			var rid, sz int64
			if err = gRows.Scan(&rid, &sz); err != nil {
				gRows.Close()
				return err
			}
			evict = append(evict, rid)
			freed += sz
			if freed >= need {
				break
			}
		}
		err = gRows.Err()
		gRows.Close()
		if err != nil {
			return err
		}
		if err = deleteFrameRowIDs(tx, evict); err != nil {
			return err
		}
	}
	return nil
}
