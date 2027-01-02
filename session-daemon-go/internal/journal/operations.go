package journal

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var ErrOperationConflict = errors.New("operation ID reused with different payload")

const (
	defaultOperationMaxAge   = 7 * 24 * time.Hour
	defaultOperationMaxCount = 50000
	operationPruneInterval   = 60 * time.Second
	operationPruneBatchOps   = 256
)

// OperationRetention bounds completed idempotency ledger rows in operations.
// Pending operations (response IS NULL) are never evicted.
type OperationRetention struct {
	MaxAge   time.Duration
	MaxCount int
}

func migrateOperations(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	rows, err := tx.Query(`PRAGMA table_info(operations)`)
	if err != nil {
		return err
	}
	hasCreatedAt := false
	hasCompletedAt := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, kind string
		var def any
		if err = rows.Scan(&cid, &name, &kind, &notnull, &def, &pk); err != nil {
			rows.Close()
			return err
		}
		switch name {
		case "created_at":
			hasCreatedAt = true
		case "completed_at":
			hasCompletedAt = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if !hasCreatedAt {
		if _, err = tx.Exec(`ALTER TABLE operations ADD COLUMN created_at REAL NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	if !hasCompletedAt {
		if _, err = tx.Exec(`ALTER TABLE operations ADD COLUMN completed_at REAL`); err != nil {
			return err
		}
	}
	now := float64(time.Now().UnixMicro()) / 1e6
	if _, err = tx.Exec(`UPDATE operations SET created_at=? WHERE created_at=0`, now); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE operations SET completed_at=created_at WHERE response IS NOT NULL AND completed_at IS NULL`); err != nil {
		return err
	}
	if _, err = tx.Exec(`
 CREATE INDEX IF NOT EXISTS ix_operations_completed_at ON operations(completed_at) WHERE response IS NOT NULL;
 CREATE INDEX IF NOT EXISTS ix_operations_pending ON operations(scope,id) WHERE response IS NULL;`); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) operationRetentionConfig() OperationRetention {
	s.opMu.RLock()
	cfg := s.opRetention
	s.opMu.RUnlock()
	if cfg.MaxAge <= 0 {
		cfg.MaxAge = defaultOperationMaxAge
	}
	if cfg.MaxCount <= 0 {
		cfg.MaxCount = defaultOperationMaxCount
	}
	return cfg
}

// SetOperationRetention updates retention bounds for completed operation receipts
// and runs an immediate pruning pass.
func (s *Store) SetOperationRetention(r OperationRetention) error {
	if r.MaxAge <= 0 || r.MaxCount <= 0 {
		return fmt.Errorf("invalid operation retention limits")
	}
	s.opMu.Lock()
	s.opRetention = r
	s.opMu.Unlock()
	_, err := s.PruneOperations(time.Now())
	return err
}

// PruneOperations removes expired or excess completed operations while preserving
// every pending reservation (response IS NULL).
func (s *Store) PruneOperations(now time.Time) (int64, error) {
	cfg := s.operationRetentionConfig()
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	deleted, err := pruneOperationsTx(tx, now, cfg)
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	s.lastOpPrune.Store(now.UnixNano())
	return deleted, nil
}

func pruneOperationsTx(tx *sql.Tx, now time.Time, cfg OperationRetention) (int64, error) {
	var totalDeleted int64
	cutoff := float64(now.Add(-cfg.MaxAge).UnixMicro()) / 1e6
	res, err := tx.Exec(`DELETE FROM operations WHERE response IS NOT NULL AND completed_at IS NOT NULL AND completed_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	if n, err := res.RowsAffected(); err == nil {
		totalDeleted += n
	}
	if cfg.MaxCount > 0 {
		var completed int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM operations WHERE response IS NOT NULL`).Scan(&completed); err != nil {
			return totalDeleted, err
		}
		if excess := completed - cfg.MaxCount; excess > 0 {
			res, err := tx.Exec(`DELETE FROM operations WHERE rowid IN (
				SELECT rowid FROM operations
				WHERE response IS NOT NULL
				ORDER BY COALESCE(completed_at, 0) ASC, rowid ASC
				LIMIT ?
			)`, excess)
			if err != nil {
				return totalDeleted, err
			}
			if n, err := res.RowsAffected(); err == nil {
				totalDeleted += n
			}
		}
	}
	return totalDeleted, nil
}

func (s *Store) maybePruneOperations(now time.Time) {
	count := s.opCompletes.Add(1)
	last := s.lastOpPrune.Load()
	nowNano := now.UnixNano()
	if count%operationPruneBatchOps != 0 && (last > 0 && nowNano-last < int64(operationPruneInterval)) {
		return
	}
	if !s.lastOpPrune.CompareAndSwap(last, nowNano) {
		return
	}
	_, _ = s.PruneOperations(now)
}

// ReserveOperation is committed before native dispatch. A missing response on
// retry is deliberately uncertain, including after process restart.
func (s *Store) ReserveOperation(scope, id, digest string) (bool, []byte, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, nil, err
	}
	defer tx.Rollback()
	var existing string
	var response []byte
	err = tx.QueryRow(`SELECT digest,response FROM operations WHERE scope=? AND id=?`, scope, id).Scan(&existing, &response)
	if err == nil {
		if existing != digest {
			return false, nil, ErrOperationConflict
		}
		return false, response, nil
	}
	if err != sql.ErrNoRows {
		return false, nil, err
	}
	now := float64(time.Now().UnixMicro()) / 1e6
	if _, err = tx.Exec(`INSERT INTO operations(scope,id,digest,created_at) VALUES(?,?,?,?)`, scope, id, digest, now); err != nil {
		return false, nil, err
	}
	if err = tx.Commit(); err != nil {
		return false, nil, err
	}
	return true, nil, nil
}

func (s *Store) ReadOperation(scope, id string) (bool, []byte, error) {
	var response []byte
	err := s.reader().QueryRow(`SELECT response FROM operations WHERE scope=? AND id=?`, scope, id).Scan(&response)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil, nil
	}
	return err == nil, response, err
}

func (s *Store) PendingOperations() (int, error) {
	var count int
	err := s.reader().QueryRow(`SELECT COUNT(*) FROM operations WHERE response IS NULL`).Scan(&count)
	return count, err
}

func (s *Store) CompleteOperation(scope, id string, response []byte) error {
	now := time.Now()
	nowSec := float64(now.UnixMicro()) / 1e6
	result, err := s.db.Exec(`UPDATE operations SET response=?,completed_at=? WHERE scope=? AND id=? AND response IS NULL`, response, nowSec, scope, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("operation completion lost reservation")
	}
	s.maybePruneOperations(now)
	return nil
}
