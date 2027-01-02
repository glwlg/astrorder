package journal

import (
	"database/sql"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

type Frame struct {
	Timestamp float64
	DaemonID  string
	SessionID string
	SeqID     int64
	Event     string
	Payload   map[string]any
	Status    string
}

type Store struct {
	db          *sql.DB
	readDB      *sql.DB
	opMu        sync.RWMutex
	opRetention OperationRetention
	lastOpPrune atomic.Int64
	opCompletes atomic.Int64
}

func (s *Store) reader() *sql.DB {
	if s.readDB != nil {
		return s.readDB
	}
	return s.db
}

func Open(path string) *Store {
	store, err := openChecked(path)
	if err != nil {
		panic(err)
	}
	return store
}

func isMemoryPath(path string) bool {
	trimmed := strings.TrimSpace(path)
	return trimmed == "" || trimmed == ":memory:" || strings.Contains(trimmed, "mode=memory")
}

func journalDSN(path string, readOnly bool) (string, error) {
	if isMemoryPath(path) || strings.HasPrefix(path, "file:") {
		return path, nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	fileURL := &url.URL{Scheme: "file", Opaque: filepath.ToSlash(abs)}
	query := fileURL.Query()
	if readOnly {
		query.Set("mode", "ro")
		query.Add("_pragma", "busy_timeout(30000)")
		query.Add("_pragma", "query_only(1)")
		query.Add("_pragma", "cache_size(-32768)")
		query.Add("_pragma", "temp_store(MEMORY)")
	} else {
		query.Set("mode", "rwc")
		query.Add("_pragma", "busy_timeout(30000)")
		query.Add("_pragma", "auto_vacuum(INCREMENTAL)")
		query.Add("_pragma", "journal_mode(WAL)")
		query.Add("_pragma", "synchronous(NORMAL)")
		query.Add("_pragma", "cache_size(-32768)")
		query.Add("_pragma", "temp_store(MEMORY)")
		query.Add("_pragma", "wal_autocheckpoint(2000)")
		query.Set("_txlock", "immediate")
	}
	fileURL.RawQuery = query.Encode()
	return fileURL.String(), nil
}

func openChecked(path string) (*Store, error) {
	writeDSN, err := journalDSN(path, false)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", writeDSN)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err = db.Exec(`PRAGMA auto_vacuum=INCREMENTAL; PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA busy_timeout=30000; PRAGMA cache_size=-32768; PRAGMA temp_store=MEMORY; PRAGMA wal_autocheckpoint=2000;
 CREATE TABLE IF NOT EXISTS frames (
 daemon_id TEXT NOT NULL, session_id TEXT NOT NULL, seq_id INTEGER NOT NULL,
 event TEXT NOT NULL, payload TEXT NOT NULL, status TEXT NOT NULL,
 PRIMARY KEY (daemon_id,session_id,seq_id));`); err != nil {
		db.Close()
		return nil, err
	}
	if err = migrateTimestamp(db); err != nil {
		db.Close()
		return nil, err
	}
	if _, err = db.Exec(`CREATE TABLE IF NOT EXISTS catalog (daemon_id TEXT NOT NULL,session_id TEXT NOT NULL,status TEXT NOT NULL,retired INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(daemon_id,session_id));
 INSERT OR IGNORE INTO catalog(daemon_id,session_id,status) SELECT f.daemon_id,f.session_id,f.status FROM frames f WHERE f.seq_id=(SELECT MAX(seq_id) FROM frames WHERE daemon_id=f.daemon_id AND session_id=f.session_id);`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err = db.Exec(`CREATE TABLE IF NOT EXISTS operations (scope TEXT NOT NULL,id TEXT NOT NULL,digest TEXT NOT NULL,response BLOB,PRIMARY KEY(scope,id));`); err != nil {
		db.Close()
		return nil, err
	}
	if err = migrateOperations(db); err != nil {
		db.Close()
		return nil, err
	}
	if err = migrateRetention(db); err != nil {
		db.Close()
		return nil, err
	}

	readDB := db
	if !isMemoryPath(path) && !strings.HasPrefix(path, "file:") {
		readDSN, dsnErr := journalDSN(path, true)
		if dsnErr != nil {
			db.Close()
			return nil, dsnErr
		}
		openedRead, openErr := sql.Open("sqlite", readDSN)
		if openErr != nil {
			db.Close()
			return nil, openErr
		}
		openedRead.SetMaxOpenConns(4)
		openedRead.SetMaxIdleConns(4)
		if pingErr := openedRead.Ping(); pingErr != nil {
			openedRead.Close()
			db.Close()
			return nil, pingErr
		}
		readDB = openedRead
	}

	store := &Store{
		db:     db,
		readDB: readDB,
		opRetention: OperationRetention{
			MaxAge:   defaultOperationMaxAge,
			MaxCount: defaultOperationMaxCount,
		},
	}
	if err = store.Prune(time.Now()); err != nil {
		_ = store.Close()
		return nil, err
	}
	store.reclaimFreePagesOnOpen()
	return store, nil
}

const (
	startupFullVacuumFreeBytesMin = 64 * 1024 * 1024
	startupHalfFreeDBBytesMin     = 32 * 1024 * 1024
)

func (store *Store) reclaimFreePagesOnOpen() {
	if store == nil || store.db == nil {
		return
	}
	var autoVacuum, pageCount, freelistCount, pageSize int64
	if err := store.db.QueryRow(`PRAGMA auto_vacuum`).Scan(&autoVacuum); err != nil {
		return
	}
	if err := store.db.QueryRow(`PRAGMA page_count`).Scan(&pageCount); err != nil || pageCount <= 0 {
		return
	}
	if err := store.db.QueryRow(`PRAGMA freelist_count`).Scan(&freelistCount); err != nil || freelistCount <= 0 {
		return
	}
	if err := store.db.QueryRow(`PRAGMA page_size`).Scan(&pageSize); err != nil || pageSize <= 0 {
		return
	}
	if autoVacuum == 2 {
		if freelistCount >= 256 {
			_, _ = store.db.Exec(`PRAGMA incremental_vacuum(4096)`)
		}
		return
	}
	freeBytes := freelistCount * pageSize
	totalBytes := pageCount * pageSize
	if freeBytes >= startupFullVacuumFreeBytesMin || (totalBytes >= startupHalfFreeDBBytesMin && freelistCount*2 >= pageCount) {
		_, _ = store.db.Exec(`PRAGMA auto_vacuum=INCREMENTAL; VACUUM;`)
		_, _ = store.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	}
}

func (store *Store) Append(daemonID, sessionID, event string, payload map[string]any, status string) Frame {
	frame, err := store.AppendChecked(daemonID, sessionID, event, payload, status)
	if err != nil {
		panic(err)
	}
	return frame
}

func (store *Store) After(daemonID, sessionID string, checkpoint int64) []Frame {
	frames, err := store.Replay(daemonID, sessionID, checkpoint)
	if err != nil {
		panic(err)
	}
	return frames
}

func (store *Store) Close() error {
	if store == nil || store.db == nil {
		return nil
	}
	var readErr error
	if store.readDB != nil && store.readDB != store.db {
		readErr = store.readDB.Close()
		store.readDB = nil
	}
	_, _ = store.db.Exec(`PRAGMA optimize`)
	writeErr := store.db.Close()
	if writeErr != nil {
		return writeErr
	}
	return readErr
}
