package store

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidateSchemaRejectsStructuralDrift(t *testing.T) {
	mutations := []struct {
		name   string
		mutate func(kind, name, statement string) string
	}{
		{
			name: "wrong required default",
			mutate: func(kind, name, statement string) string {
				if kind == "table" && name == "sessions" {
					return strings.Replace(statement, "ephemeral BOOLEAN DEFAULT '0' NOT NULL", "ephemeral BOOLEAN DEFAULT '1' NOT NULL", 1)
				}
				return statement
			},
		},
		{
			name: "nullable required column",
			mutate: func(kind, name, statement string) string {
				if kind == "table" && name == "commands" {
					return strings.Replace(statement, "payload_hash VARCHAR(128) NOT NULL", "payload_hash VARCHAR(128)", 1)
				}
				return statement
			},
		},
		{
			name: "wrong primary key",
			mutate: func(kind, name, statement string) string {
				if kind == "table" && name == "workspace_preferences" {
					return strings.Replace(statement, `PRIMARY KEY ("key")`, `UNIQUE ("key")`, 1)
				}
				return statement
			},
		},
		{
			name: "wrong composite identity",
			mutate: func(kind, name, statement string) string {
				if kind == "table" && name == "sessions" {
					return strings.Replace(statement, "CONSTRAINT uq_sessions_agent_id UNIQUE (agent_id, id)", "CONSTRAINT uq_sessions_agent_id UNIQUE (id)", 1)
				}
				return statement
			},
		},
		{
			name: "named index points at wrong column",
			mutate: func(kind, name, statement string) string {
				if kind == "index" && name == "ix_sessions_agent_id" {
					return strings.Replace(statement, "(agent_id)", "(status)", 1)
				}
				return statement
			},
		},
		{
			name: "missing virtual fts table",
			mutate: func(kind, name, statement string) string {
				if kind == "virtual_table" && name == "noosphere_fts" {
					return ""
				}
				return statement
			},
		},
		{
			name: "drifted virtual fts table definition",
			mutate: func(kind, name, statement string) string {
				if kind == "virtual_table" && name == "noosphere_fts" {
					return strings.Replace(statement, "tokenize='unicode61'", "tokenize='ascii'", 1)
				}
				return statement
			},
		},
	}

	for _, mutation := range mutations {
		t.Run(mutation.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "drift.sqlite3")
			createSchemaFixture(t, path, mutation.mutate)
			st, err := OpenWithOptions(path, Options{SchemaMode: SchemaValidateOnly})
			if st != nil {
				_ = st.Close()
			}
			if err == nil || !strings.Contains(err.Error(), "schema validation") {
				t.Fatalf("validate-only accepted structural drift: %v", err)
			}
		})
	}
}

func TestBackupRestoreMigratesExistingJobsAndVersions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backups-v7.sqlite3")
	createSchemaFixture(t, path, func(kind, name, statement string) string {
		switch name {
		case "backup_jobs":
			return strings.Replace(statement, "\n\tpost_restore_command TEXT NOT NULL DEFAULT '',\n\tpost_restore_agent_environment TEXT NOT NULL DEFAULT '',\n\tpost_restore_agent_kind TEXT NOT NULL DEFAULT '',", "", 1)
		case "backup_versions":
			return strings.Replace(statement, "\n\tconnection_id TEXT NOT NULL DEFAULT '',\n\tsource_path TEXT NOT NULL DEFAULT '',", "", 1)
		}
		return statement
	})
	db, err := sql.Open("sqlite", sqliteDSN(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range []string{
		`PRAGMA user_version = 7`,
		`INSERT INTO backup_jobs (id, name, connection_id, source_path, destination_dir, schedule_mode, interval_minutes,
			daily_time, weekday, retention_count, created_at, updated_at)
			VALUES ('job', 'backup', 'local', '/work/source', '/work/backups', 'manual', 60, '03:00', 1, 20, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
		`INSERT INTO backup_versions (id, job_id, version_number, version_label, trigger_kind, note, status, local_path,
			source_kind, file_count, total_bytes, created_at)
			VALUES ('version', 'job', 1, 'v1', 'manual', 'keep', 'success', '/work/backups/v1', 'file', 1, 10, CURRENT_TIMESTAMP)`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	job, err := st.QueryRow(context.Background(), `SELECT source_path, post_restore_command FROM backup_jobs WHERE id = 'job'`)
	if err != nil || job["source_path"] != "/work/source" || job["post_restore_command"] != "" {
		t.Fatalf("migrated job=%v, err=%v", job, err)
	}
	version, err := st.QueryRow(context.Background(), `SELECT note, source_path, connection_id FROM backup_versions WHERE id = 'version'`)
	if err != nil || version["note"] != "keep" || version["source_path"] != "" || version["connection_id"] != "" {
		t.Fatalf("migrated version=%v, err=%v", version, err)
	}
}

func TestSchemaMigrationOwnershipIsCrossProcess(t *testing.T) {
	if os.Getenv("ASTRORDER_STORE_LOCK_HELPER") == "1" {
		lock, err := acquireSchemaMigrationLock(os.Getenv("ASTRORDER_STORE_LOCK_PATH"))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		fmt.Println("locked")
		_, _ = os.Stdin.Read(make([]byte, 1))
		if err := lock.Close(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(3)
		}
		return
	}

	path := filepath.Join(t.TempDir(), "owned.sqlite3")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSchemaMigrationOwnershipIsCrossProcess$")
	command.Env = append(os.Environ(), "ASTRORDER_STORE_LOCK_HELPER=1", "ASTRORDER_STORE_LOCK_PATH="+path)
	stdin, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "locked" {
		_ = stdin.Close()
		_ = command.Wait()
		t.Fatalf("migration lock helper did not become ready: line=%q err=%v stderr=%s", line, err, stderr.String())
	}
	if st, err := Open(path); err == nil || !strings.Contains(err.Error(), "schema migration is owned by another process") {
		if st != nil {
			_ = st.Close()
		}
		_ = stdin.Close()
		_ = command.Wait()
		t.Fatalf("second process entered migration: %v", err)
	}
	if _, err := stdin.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err != nil {
		t.Fatalf("migration lock helper failed: %v stderr=%s", err, stderr.String())
	}
	if ctx.Err() != nil {
		t.Fatal(ctx.Err())
	}
	st, err := Open(path)
	if err != nil {
		t.Fatalf("migration lock was not released: %v", err)
	}
	_ = st.Close()
}

func createSchemaFixture(t *testing.T, path string, mutate func(kind, name, statement string) string) {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteDSN(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, table := range tables {
		statement := mutate("table", table.Name, table.Create)
		if strings.TrimSpace(statement) == "" {
			continue
		}
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("create %s: %v", table.Name, err)
		}
	}
	for _, statement := range indices {
		name := strings.Fields(statement)[5]
		mutated := mutate("index", name, statement)
		if strings.TrimSpace(mutated) == "" {
			continue
		}
		if _, err := db.Exec(mutated); err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	for _, vtable := range virtualTables {
		statement := mutate("virtual_table", vtable.Name, vtable.Create)
		if strings.TrimSpace(statement) == "" {
			continue
		}
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("create %s: %v", vtable.Name, err)
		}
	}
	if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", CurrentSchemaVersion)); err != nil {
		t.Fatal(err)
	}
}

func TestUpgradeV12ToV13CreatesNoosphereTablesAndFTS5BM25(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v12-upgrade.sqlite3")

	// Build a v12 fixture without any noosphere_* tables, indexes, or FTS5 virtual table.
	createSchemaFixture(t, path, func(kind, name, statement string) string {
		if strings.HasPrefix(name, "noosphere_") || strings.HasPrefix(name, "ix_noosphere_") {
			return ""
		}
		return statement
	})

	raw, err := sql.Open("sqlite", sqliteDSN(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`PRAGMA user_version = 12`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO workspace_preferences("key", value) VALUES ('noosphere:entities', '[{"id":"ent_1","name":"星序"}]')`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	// Validate-only must reject v12 database before migration.
	if st, err := OpenWithOptions(path, Options{SchemaMode: SchemaValidateOnly}); err == nil {
		_ = st.Close()
		t.Fatal("validate-only accepted v12 database")
	}

	// Open migrates v12 -> v13 cleanly while preserving existing preferences.
	st, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade v12 -> v13 failed: %v", err)
	}
	defer st.Close()

	pref, err := st.GetPreference(ctx, "noosphere:entities")
	if err != nil || !pref.Exists {
		t.Fatalf("existing preference lost during v12->v13 upgrade: pref=%+v err=%v", pref, err)
	}

	// Validate-only must now accept the migrated v13 database.
	validated, err := OpenWithOptions(path, Options{SchemaMode: SchemaValidateOnly})
	if err != nil {
		t.Fatalf("validate-only rejected upgraded v13 database: %v", err)
	}
	_ = validated.Close()

	// Exercise modernc.org/sqlite FTS5 + BM25 on space-delimited CJK bigram tokens and ASCII identifiers.
	inserts := []struct {
		itemType   string
		itemID     string
		realmID    string
		projectKey string
		title      string
		summary    string
		tokens     string
	}{
		{
			itemType:   "knowledge",
			itemID:     "kn_1",
			realmID:    "realm_work",
			projectKey: "astrorder",
			title:      "识海脱敏通道与专线网关排障",
			summary:    "Magpie 内网脱敏网关配置与故障排查指南",
			tokens:     "识海 海脱 脱敏 敏通 通道 道与 与专 专线 线网 网关 关排 排障 magpie group/eb",
		},
		{
			itemType:   "knowledge",
			itemID:     "kn_2",
			realmID:    "realm_work",
			projectKey: "astrorder",
			title:      "前端滚动条无障碍对比度规范",
			summary:    "WCAG 1.4.11 滚动条颜色与布局约束",
			tokens:     "前端 端滚 滚动 动条 条无 无障 障碍 碍对 对比 比度 度规 规范 wcag scrollbar",
		},
	}
	for _, row := range inserts {
		if _, err := st.DB().ExecContext(ctx,
			`INSERT INTO noosphere_fts (item_type, item_id, realm_id, project_key, title, summary, search_tokens) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			row.itemType, row.itemID, row.realmID, row.projectKey, row.title, row.summary, row.tokens,
		); err != nil {
			t.Fatalf("insert into noosphere_fts: %v", err)
		}
	}

	var matchedID string
	var score float64
	if err := st.DB().QueryRowContext(ctx,
		`SELECT item_id, bm25(noosphere_fts) FROM noosphere_fts WHERE noosphere_fts MATCH ? AND realm_id = ? ORDER BY bm25(noosphere_fts) ASC LIMIT 1`,
		"脱敏 专线", "realm_work",
	).Scan(&matchedID, &score); err != nil {
		t.Fatalf("FTS5 BM25 CJK query failed: %v", err)
	}
	if matchedID != "kn_1" {
		t.Fatalf("expected kn_1 for CJK BM25 match, got %q (score=%v)", matchedID, score)
	}
}
