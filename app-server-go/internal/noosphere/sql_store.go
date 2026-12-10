package noosphere

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func intToBool(v int) bool {
	return v != 0
}

func marshalJSONArray(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func marshalJSONMap(m map[string]any) string {
	if len(m) == 0 {
		return "{}"
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

func marshalJSONProvenance(p Provenance) string {
	if p == (Provenance{}) {
		return "{}"
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

func unmarshalJSONStrings(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" || raw == "[]" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func unmarshalJSONMap(raw string) map[string]any {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" || raw == "{}" {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil || len(out) == 0 {
		return nil
	}
	return out
}

func unmarshalJSONProvenance(raw string) Provenance {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" || raw == "{}" {
		return Provenance{}
	}
	var out Provenance
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func buildFTSSearchTokens(parts ...string) string {
	var b strings.Builder
	for _, p := range parts {
		t := strings.TrimSpace(p)
		if t == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(t)
	}
	raw := trimRunes(b.String(), 8000)
	if raw == "" {
		return ""
	}
	tokens := tokenizeHybrid(raw)
	if len(tokens) > 512 {
		tokens = tokens[:512]
	}
	return strings.Join(tokens, " ")
}

func upsertFTSRowTx(ctx context.Context, q sqlExecer, itemType, itemID, realmID, projectKey, title, summary, rawText string) error {
	if strings.TrimSpace(itemType) == "" || strings.TrimSpace(itemID) == "" {
		return nil
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM noosphere_fts WHERE item_type = ? AND item_id = ?`, itemType, itemID); err != nil {
		return fmt.Errorf("delete noosphere_fts %s/%s: %w", itemType, itemID, err)
	}
	searchTokens := buildFTSSearchTokens(title, summary, projectKey, rawText)
	if _, err := q.ExecContext(ctx,
		`INSERT INTO noosphere_fts (item_type, item_id, realm_id, project_key, title, summary, search_tokens) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		itemType, itemID, realmID, projectKey, title, summary, searchTokens,
	); err != nil {
		return fmt.Errorf("insert noosphere_fts %s/%s: %w", itemType, itemID, err)
	}
	return nil
}

func deleteFTSRowTx(ctx context.Context, q sqlExecer, itemType, itemID string) error {
	_, err := q.ExecContext(ctx, `DELETE FROM noosphere_fts WHERE item_type = ? AND item_id = ?`, itemType, itemID)
	return err
}

func deleteEmbeddingRowTx(ctx context.Context, q sqlExecer, itemType, itemID string) error {
	_, err := q.ExecContext(ctx, `DELETE FROM noosphere_embeddings WHERE item_type = ? AND item_id = ?`, itemType, itemID)
	return err
}

func entityAttrText(attrs map[string]any) string {
	if len(attrs) == 0 {
		return ""
	}
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		if v := attrs[k]; v != nil {
			b.WriteString(k)
			b.WriteByte(' ')
			b.WriteString(fmt.Sprintf("%v", v))
			b.WriteByte(' ')
		}
	}
	return b.String()
}

func syncEntityFTSTx(ctx context.Context, q sqlExecer, e Entity) error {
	raw := strings.Join([]string{
		e.Name,
		e.Kind,
		e.Summary,
		e.LinkedProject,
		strings.Join(e.Aliases, " "),
		strings.Join(e.Tags, " "),
		strings.Join(e.LinkedPaths, " "),
		entityAttrText(e.Attributes),
	}, " ")
	return upsertFTSRowTx(ctx, q, "entity", e.ID, e.RealmID, e.LinkedProject, e.Name, e.Summary, raw)
}

func syncMemoryFTSTx(ctx context.Context, q sqlExecer, m Memory) error {
	raw := strings.Join([]string{
		m.Title,
		m.Kind,
		m.Content,
		strings.Join(m.Tags, " "),
	}, " ")
	return upsertFTSRowTx(ctx, q, "memory", m.ID, m.RealmID, "", m.Title, trimRunes(m.Content, 300), raw)
}

func syncPrincipleFTSTx(ctx context.Context, q sqlExecer, p Principle) error {
	raw := strings.Join([]string{
		p.Title,
		p.Category,
		p.Statement,
		p.Rationale,
		strings.Join(p.Tags, " "),
	}, " ")
	return upsertFTSRowTx(ctx, q, "principle", p.ID, p.RealmID, "", p.Title, p.Statement, raw)
}

func syncKnowledgeFTSTx(ctx context.Context, q sqlExecer, k KnowledgeItem) error {
	raw := strings.Join([]string{
		k.Title,
		k.Kind,
		k.ProjectKey,
		k.TopicKey,
		k.L0Summary,
		k.L1Overview,
		trimRunes(k.Body, 8000),
		strings.Join(k.Tags, " "),
	}, " ")
	return upsertFTSRowTx(ctx, q, "knowledge", k.ID, k.RealmID, k.ProjectKey, k.Title, k.L0Summary, raw)
}

func readLegacyPrefInTx[T any](ctx context.Context, tx *sql.Tx, key string) (T, bool, error) {
	var zero T
	var raw sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT value FROM workspace_preferences WHERE "key" = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return zero, false, nil
	}
	if err != nil {
		return zero, false, err
	}
	text := strings.TrimSpace(raw.String)
	if text == "" || text == "null" {
		return zero, false, nil
	}
	var out T
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return zero, false, nil
	}
	return out, true, nil
}

// ensureSQLMigratedLocked runs a one-time idempotent migration from legacy workspace_preferences
// JSON blobs (`noosphere:entities`, `noosphere:relations`, `noosphere:memories`, `noosphere:principles`)
// into the normalized SQLite v13 tables and `noosphere_fts` within a single transaction.
// Legacy preference rows are kept untouched as a read-only backup.
func (r *Repository) ensureSQLMigratedLocked(ctx context.Context) error {
	if r == nil || r.store == nil || r.store.DB() == nil {
		return nil
	}
	if r.sqlMigrated {
		return nil
	}
	if pref, err := r.store.GetPreference(ctx, PrefSQLMigratedV1); err == nil && pref.Exists {
		if b, ok := pref.Value.(bool); ok && b {
			r.sqlMigrated = true
			return nil
		}
		if s, ok := pref.Value.(string); ok && strings.EqualFold(strings.TrimSpace(s), "true") {
			r.sqlMigrated = true
			return nil
		}
	}

	now := r.nowRFC3339()
	err := r.store.WithTx(ctx, func(tx *sql.Tx) error {
		var sentinel sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT value FROM workspace_preferences WHERE "key" = ?`, PrefSQLMigratedV1).Scan(&sentinel)
		if err == nil && strings.EqualFold(strings.TrimSpace(sentinel.String), "true") {
			return nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		// 1. Entities
		if entities, ok, err := readLegacyPrefInTx[[]Entity](ctx, tx, PrefEntities); err != nil {
			return err
		} else if ok {
			for _, e := range entities {
				if strings.TrimSpace(e.ID) == "" {
					e.ID = randomID("ent")
				}
				if strings.TrimSpace(e.RealmID) == "" {
					e.RealmID = "realm_work"
				}
				if strings.TrimSpace(e.Kind) == "" {
					e.Kind = "concept"
				}
				if strings.TrimSpace(e.Status) == "" {
					e.Status = "active"
				}
				if e.Importance <= 0 {
					e.Importance = 3
				}
				if e.CreatedAt == "" {
					e.CreatedAt = now
				}
				if e.UpdatedAt == "" {
					e.UpdatedAt = e.CreatedAt
				}
				if err := sqlUpsertEntityTx(ctx, tx, e, true); err != nil {
					return err
				}
				if err := syncEntityFTSTx(ctx, tx, e); err != nil {
					return err
				}
			}
		}

		// 2. Relations
		if relations, ok, err := readLegacyPrefInTx[[]Relation](ctx, tx, PrefRelations); err != nil {
			return err
		} else if ok {
			for _, rel := range relations {
				if strings.TrimSpace(rel.ID) == "" {
					rel.ID = randomID("rel")
				}
				if strings.TrimSpace(rel.RealmID) == "" {
					rel.RealmID = "realm_work"
				}
				if rel.Weight <= 0 {
					rel.Weight = 3
				}
				if rel.CreatedAt == "" {
					rel.CreatedAt = now
				}
				if rel.UpdatedAt == "" {
					rel.UpdatedAt = rel.CreatedAt
				}
				if err := sqlUpsertRelationTx(ctx, tx, rel, true); err != nil {
					return err
				}
			}
		}

		// 3. Memories
		if memories, ok, err := readLegacyPrefInTx[[]Memory](ctx, tx, PrefMemories); err != nil {
			return err
		} else if ok {
			for _, m := range memories {
				if strings.TrimSpace(m.ID) == "" {
					m.ID = randomID("mem")
				}
				if strings.TrimSpace(m.RealmID) == "" {
					m.RealmID = "realm_work"
				}
				if strings.TrimSpace(m.Kind) == "" {
					m.Kind = "note"
				}
				if strings.TrimSpace(m.Impact) == "" {
					m.Impact = "medium"
				}
				m.Status = normalizeMemoryStatus(m.Status)
				if m.CreatedAt == "" {
					m.CreatedAt = now
				}
				if m.UpdatedAt == "" {
					m.UpdatedAt = m.CreatedAt
				}
				if m.OccurredAt == "" {
					m.OccurredAt = m.CreatedAt
				}
				if err := sqlUpsertMemoryTx(ctx, tx, m, true); err != nil {
					return err
				}
				if err := syncMemoryFTSTx(ctx, tx, m); err != nil {
					return err
				}
			}
		}

		// 4. Principles
		if principles, ok, err := readLegacyPrefInTx[[]Principle](ctx, tx, PrefPrinciples); err != nil {
			return err
		} else if ok {
			for _, p := range principles {
				if strings.TrimSpace(p.ID) == "" {
					p.ID = randomID("pri")
				}
				if strings.TrimSpace(p.Category) == "" {
					p.Category = "heuristic"
				}
				if p.Confidence <= 0 {
					p.Confidence = 0.85
				}
				if p.EvidenceCount <= 0 {
					p.EvidenceCount = 1
				}
				if p.CreatedAt == "" {
					p.CreatedAt = now
				}
				if p.UpdatedAt == "" {
					p.UpdatedAt = p.CreatedAt
				}
				if err := sqlUpsertPrincipleTx(ctx, tx, p, true); err != nil {
					return err
				}
				if err := syncPrincipleFTSTx(ctx, tx, p); err != nil {
					return err
				}
			}
		}

		// 5. Record one-time migration sentinel (legacy prefs remain untouched as read-only backup)
		_, err = tx.ExecContext(ctx,
			`INSERT INTO workspace_preferences("key", value) VALUES(?, 'true') ON CONFLICT("key") DO UPDATE SET value = excluded.value`,
			PrefSQLMigratedV1,
		)
		return err
	})
	if err != nil {
		return fmt.Errorf("migrate noosphere to sqlite: %w", err)
	}
	r.sqlMigrated = true
	return nil
}

// --- Entities SQL ---

const entitySelectCols = `id, realm_id, kind, name, aliases_json, summary, status, importance, is_self,
	attributes_json, tags_json, linked_project, linked_session_keys_json, linked_paths_json,
	source_ref, first_seen_at, last_active_at, created_at, updated_at`

func scanEntity(scanner interface{ Scan(dest ...any) error }) (Entity, error) {
	var (
		e                                                Entity
		aliasesJSON, attrsJSON, tagsJSON, sessJSON, pJSON string
		isSelfInt                                        int
	)
	err := scanner.Scan(
		&e.ID, &e.RealmID, &e.Kind, &e.Name, &aliasesJSON, &e.Summary, &e.Status,
		&e.Importance, &isSelfInt, &attrsJSON, &tagsJSON, &e.LinkedProject,
		&sessJSON, &pJSON, &e.SourceRef, &e.FirstSeenAt, &e.LastActiveAt,
		&e.CreatedAt, &e.UpdatedAt,
	)
	if err != nil {
		return Entity{}, err
	}
	e.IsSelf = intToBool(isSelfInt)
	e.Aliases = unmarshalJSONStrings(aliasesJSON)
	e.Attributes = unmarshalJSONMap(attrsJSON)
	e.Tags = unmarshalJSONStrings(tagsJSON)
	e.LinkedSessionKeys = unmarshalJSONStrings(sessJSON)
	e.LinkedPaths = unmarshalJSONStrings(pJSON)
	return e, nil
}

func sqlListEntities(ctx context.Context, q sqlExecer, realmID string) ([]Entity, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if realmID != "" {
		rows, err = q.QueryContext(ctx,
			`SELECT `+entitySelectCols+` FROM noosphere_entities WHERE realm_id = ? ORDER BY is_self DESC, importance DESC, updated_at DESC`,
			realmID,
		)
	} else {
		rows, err = q.QueryContext(ctx,
			`SELECT `+entitySelectCols+` FROM noosphere_entities ORDER BY is_self DESC, importance DESC, updated_at DESC`,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Entity, 0)
	for rows.Next() {
		e, err := scanEntity(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func sqlGetEntityByID(ctx context.Context, q sqlExecer, id string) (*Entity, error) {
	row := q.QueryRowContext(ctx, `SELECT `+entitySelectCols+` FROM noosphere_entities WHERE id = ?`, id)
	e, err := scanEntity(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func sqlFindEntityForUpsert(ctx context.Context, q sqlExecer, in Entity) (*Entity, error) {
	if in.ID != "" {
		e, err := sqlGetEntityByID(ctx, q, in.ID)
		if err != nil || e != nil {
			return e, err
		}
	}
	if in.SourceRef != "" {
		row := q.QueryRowContext(ctx,
			`SELECT `+entitySelectCols+` FROM noosphere_entities WHERE realm_id = ? AND source_ref = ? LIMIT 1`,
			in.RealmID, in.SourceRef,
		)
		e, err := scanEntity(row)
		if err == nil {
			return &e, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	if in.ID == "" {
		rows, err := q.QueryContext(ctx,
			`SELECT `+entitySelectCols+` FROM noosphere_entities WHERE realm_id = ? AND kind = ? AND name = ? COLLATE NOCASE LIMIT 1`,
			in.RealmID, in.Kind, in.Name,
		)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		if rows.Next() {
			e, err := scanEntity(rows)
			if err != nil {
				return nil, err
			}
			return &e, nil
		}
	}
	return nil, nil
}

func sqlUpsertEntityTx(ctx context.Context, q sqlExecer, e Entity, insertIgnore bool) error {
	verb := `INSERT INTO noosphere_entities (` + entitySelectCols + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			realm_id = excluded.realm_id,
			kind = excluded.kind,
			name = excluded.name,
			aliases_json = excluded.aliases_json,
			summary = excluded.summary,
			status = excluded.status,
			importance = excluded.importance,
			is_self = excluded.is_self,
			attributes_json = excluded.attributes_json,
			tags_json = excluded.tags_json,
			linked_project = excluded.linked_project,
			linked_session_keys_json = excluded.linked_session_keys_json,
			linked_paths_json = excluded.linked_paths_json,
			source_ref = excluded.source_ref,
			first_seen_at = excluded.first_seen_at,
			last_active_at = excluded.last_active_at,
			created_at = excluded.created_at,
			updated_at = excluded.updated_at`
	if insertIgnore {
		verb = `INSERT OR IGNORE INTO noosphere_entities (` + entitySelectCols + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	}
	_, err := q.ExecContext(ctx, verb,
		e.ID, e.RealmID, e.Kind, e.Name,
		marshalJSONArray(e.Aliases), e.Summary, e.Status, e.Importance, boolToInt(e.IsSelf),
		marshalJSONMap(e.Attributes), marshalJSONArray(e.Tags), e.LinkedProject,
		marshalJSONArray(e.LinkedSessionKeys), marshalJSONArray(e.LinkedPaths),
		e.SourceRef, e.FirstSeenAt, e.LastActiveAt, e.CreatedAt, e.UpdatedAt,
	)
	return err
}

func sqlDeleteEntityTx(ctx context.Context, q sqlExecer, id string) (bool, error) {
	res, err := q.ExecContext(ctx, `DELETE FROM noosphere_entities WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return false, nil
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM noosphere_relations WHERE from_id = ? OR to_id = ?`, id, id); err != nil {
		return false, err
	}
	if err := deleteFTSRowTx(ctx, q, "entity", id); err != nil {
		return false, err
	}
	if err := deleteEmbeddingRowTx(ctx, q, "entity", id); err != nil {
		return false, err
	}
	return true, nil
}

// --- Relations SQL ---

const relationSelectCols = `id, realm_id, from_id, to_id, rel, label, weight, note, since, until, source_ref, created_at, updated_at`

func scanRelation(scanner interface{ Scan(dest ...any) error }) (Relation, error) {
	var rel Relation
	err := scanner.Scan(
		&rel.ID, &rel.RealmID, &rel.FromID, &rel.ToID, &rel.Rel, &rel.Label,
		&rel.Weight, &rel.Note, &rel.Since, &rel.Until, &rel.SourceRef,
		&rel.CreatedAt, &rel.UpdatedAt,
	)
	return rel, err
}

func sqlListRelations(ctx context.Context, q sqlExecer, realmID string) ([]Relation, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if realmID != "" {
		rows, err = q.QueryContext(ctx,
			`SELECT `+relationSelectCols+` FROM noosphere_relations WHERE realm_id = ? ORDER BY created_at ASC, id ASC`,
			realmID,
		)
	} else {
		rows, err = q.QueryContext(ctx,
			`SELECT `+relationSelectCols+` FROM noosphere_relations ORDER BY created_at ASC, id ASC`,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Relation, 0)
	for rows.Next() {
		rel, err := scanRelation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rel)
	}
	return out, rows.Err()
}

func sqlFindRelationForUpsert(ctx context.Context, q sqlExecer, in Relation) (*Relation, error) {
	if in.ID != "" {
		row := q.QueryRowContext(ctx, `SELECT `+relationSelectCols+` FROM noosphere_relations WHERE id = ?`, in.ID)
		rel, err := scanRelation(row)
		if err == nil {
			return &rel, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	if in.SourceRef != "" {
		row := q.QueryRowContext(ctx,
			`SELECT `+relationSelectCols+` FROM noosphere_relations WHERE realm_id = ? AND source_ref = ? LIMIT 1`,
			in.RealmID, in.SourceRef,
		)
		rel, err := scanRelation(row)
		if err == nil {
			return &rel, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	row := q.QueryRowContext(ctx,
		`SELECT `+relationSelectCols+` FROM noosphere_relations WHERE realm_id = ? AND from_id = ? AND to_id = ? AND rel = ? LIMIT 1`,
		in.RealmID, in.FromID, in.ToID, in.Rel,
	)
	rel, err := scanRelation(row)
	if err == nil {
		return &rel, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return nil, err
}

func sqlUpsertRelationTx(ctx context.Context, q sqlExecer, rel Relation, insertIgnore bool) error {
	verb := `INSERT INTO noosphere_relations (` + relationSelectCols + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			realm_id = excluded.realm_id,
			from_id = excluded.from_id,
			to_id = excluded.to_id,
			rel = excluded.rel,
			label = excluded.label,
			weight = excluded.weight,
			note = excluded.note,
			since = excluded.since,
			until = excluded.until,
			source_ref = excluded.source_ref,
			created_at = excluded.created_at,
			updated_at = excluded.updated_at`
	if insertIgnore {
		verb = `INSERT OR IGNORE INTO noosphere_relations (` + relationSelectCols + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	}
	_, err := q.ExecContext(ctx, verb,
		rel.ID, rel.RealmID, rel.FromID, rel.ToID, rel.Rel, rel.Label,
		rel.Weight, rel.Note, rel.Since, rel.Until, rel.SourceRef,
		rel.CreatedAt, rel.UpdatedAt,
	)
	return err
}

func sqlDeleteRelationTx(ctx context.Context, q sqlExecer, id string) (bool, error) {
	res, err := q.ExecContext(ctx, `DELETE FROM noosphere_relations WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// --- Memories SQL ---

const memorySelectCols = `id, realm_id, kind, title, content, impact, status, supersedes_id, superseded_by_id,
	superseded_reason, occurred_at, scheduled_date, time_range, time_blocking,
	entity_ids_json, tags_json, provenance_json, pinned, source_ref, created_at, updated_at`

func scanMemory(scanner interface{ Scan(dest ...any) error }) (Memory, error) {
	var (
		m                                 Memory
		entIDsJSON, tagsJSON, provJSON    string
		timeBlockingInt, pinnedInt        int
	)
	err := scanner.Scan(
		&m.ID, &m.RealmID, &m.Kind, &m.Title, &m.Content, &m.Impact, &m.Status,
		&m.SupersedesID, &m.SupersededByID, &m.SupersededReason, &m.OccurredAt,
		&m.ScheduledDate, &m.TimeRange, &timeBlockingInt,
		&entIDsJSON, &tagsJSON, &provJSON, &pinnedInt, &m.SourceRef,
		&m.CreatedAt, &m.UpdatedAt,
	)
	if err != nil {
		return Memory{}, err
	}
	m.TimeBlocking = intToBool(timeBlockingInt)
	m.Pinned = intToBool(pinnedInt)
	m.EntityIDs = unmarshalJSONStrings(entIDsJSON)
	m.Tags = unmarshalJSONStrings(tagsJSON)
	m.Provenance = unmarshalJSONProvenance(provJSON)
	return m, nil
}

func sqlListMemories(ctx context.Context, q sqlExecer, realmID string, limit int) ([]Memory, error) {
	var (
		sb   strings.Builder
		args []any
	)
	sb.WriteString(`SELECT ` + memorySelectCols + ` FROM noosphere_memories`)
	if realmID != "" {
		sb.WriteString(` WHERE realm_id = ?`)
		args = append(args, realmID)
	}
	sb.WriteString(` ORDER BY pinned DESC, occurred_at DESC, created_at DESC`)
	if limit > 0 {
		sb.WriteString(` LIMIT ?`)
		args = append(args, limit)
	}
	rows, err := q.QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Memory, 0)
	for rows.Next() {
		m, err := scanMemory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func sqlGetMemoryByID(ctx context.Context, q sqlExecer, id string) (*Memory, error) {
	row := q.QueryRowContext(ctx, `SELECT `+memorySelectCols+` FROM noosphere_memories WHERE id = ?`, id)
	m, err := scanMemory(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func sqlFindMemoryForUpsert(ctx context.Context, q sqlExecer, in Memory) (*Memory, error) {
	if in.ID != "" {
		m, err := sqlGetMemoryByID(ctx, q, in.ID)
		if err != nil || m != nil {
			return m, err
		}
	}
	if in.SourceRef != "" {
		row := q.QueryRowContext(ctx,
			`SELECT `+memorySelectCols+` FROM noosphere_memories WHERE realm_id = ? AND source_ref = ? LIMIT 1`,
			in.RealmID, in.SourceRef,
		)
		m, err := scanMemory(row)
		if err == nil {
			return &m, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	return nil, nil
}

func sqlFindMemoryForSupersede(ctx context.Context, q sqlExecer, realmID, want, excludeID string) (*Memory, error) {
	row := q.QueryRowContext(ctx,
		`SELECT `+memorySelectCols+` FROM noosphere_memories WHERE id = ? AND id != ? LIMIT 1`,
		want, excludeID,
	)
	m, err := scanMemory(row)
	if err == nil {
		return &m, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	row = q.QueryRowContext(ctx,
		`SELECT `+memorySelectCols+` FROM noosphere_memories WHERE realm_id = ? AND source_ref = ? COLLATE NOCASE AND id != ? LIMIT 1`,
		realmID, want, excludeID,
	)
	m, err = scanMemory(row)
	if err == nil {
		return &m, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return nil, err
}

func sqlUpsertMemoryTx(ctx context.Context, q sqlExecer, m Memory, insertIgnore bool) error {
	verb := `INSERT INTO noosphere_memories (` + memorySelectCols + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			realm_id = excluded.realm_id,
			kind = excluded.kind,
			title = excluded.title,
			content = excluded.content,
			impact = excluded.impact,
			status = excluded.status,
			supersedes_id = excluded.supersedes_id,
			superseded_by_id = excluded.superseded_by_id,
			superseded_reason = excluded.superseded_reason,
			occurred_at = excluded.occurred_at,
			scheduled_date = excluded.scheduled_date,
			time_range = excluded.time_range,
			time_blocking = excluded.time_blocking,
			entity_ids_json = excluded.entity_ids_json,
			tags_json = excluded.tags_json,
			provenance_json = excluded.provenance_json,
			pinned = excluded.pinned,
			source_ref = excluded.source_ref,
			created_at = excluded.created_at,
			updated_at = excluded.updated_at`
	if insertIgnore {
		verb = `INSERT OR IGNORE INTO noosphere_memories (` + memorySelectCols + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	}
	_, err := q.ExecContext(ctx, verb,
		m.ID, m.RealmID, m.Kind, m.Title, m.Content, m.Impact, m.Status,
		m.SupersedesID, m.SupersededByID, m.SupersededReason, m.OccurredAt,
		m.ScheduledDate, m.TimeRange, boolToInt(m.TimeBlocking),
		marshalJSONArray(m.EntityIDs), marshalJSONArray(m.Tags),
		marshalJSONProvenance(m.Provenance), boolToInt(m.Pinned), m.SourceRef,
		m.CreatedAt, m.UpdatedAt,
	)
	return err
}

func sqlDeleteMemoryTx(ctx context.Context, q sqlExecer, id string) (bool, error) {
	res, err := q.ExecContext(ctx, `DELETE FROM noosphere_memories WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return false, nil
	}
	if err := deleteFTSRowTx(ctx, q, "memory", id); err != nil {
		return false, err
	}
	if err := deleteEmbeddingRowTx(ctx, q, "memory", id); err != nil {
		return false, err
	}
	return true, nil
}

// --- Principles SQL ---

const principleSelectCols = `id, realm_id, category, title, statement, rationale, confidence, evidence_count,
	evidence_memory_ids_json, tags_json, active, source_ref, created_at, updated_at`

func scanPrinciple(scanner interface{ Scan(dest ...any) error }) (Principle, error) {
	var (
		p                      Principle
		evIDsJSON, tagsJSON    string
		activeInt              int
	)
	err := scanner.Scan(
		&p.ID, &p.RealmID, &p.Category, &p.Title, &p.Statement, &p.Rationale,
		&p.Confidence, &p.EvidenceCount, &evIDsJSON, &tagsJSON, &activeInt,
		&p.SourceRef, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return Principle{}, err
	}
	p.Active = intToBool(activeInt)
	p.EvidenceMemoryIDs = unmarshalJSONStrings(evIDsJSON)
	p.Tags = unmarshalJSONStrings(tagsJSON)
	return p, nil
}

func sqlListPrinciples(ctx context.Context, q sqlExecer, realmID string, includeUniversal bool) ([]Principle, error) {
	var (
		rows *sql.Rows
		err  error
	)
	switch {
	case realmID != "" && includeUniversal:
		rows, err = q.QueryContext(ctx, `SELECT `+principleSelectCols+` FROM noosphere_principles WHERE realm_id = ? OR realm_id = ''`, realmID)
	case realmID != "":
		rows, err = q.QueryContext(ctx, `SELECT `+principleSelectCols+` FROM noosphere_principles WHERE realm_id = ?`, realmID)
	default:
		rows, err = q.QueryContext(ctx, `SELECT `+principleSelectCols+` FROM noosphere_principles`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Principle, 0)
	for rows.Next() {
		p, err := scanPrinciple(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	catRank := map[string]int{"redline": 0, "heuristic": 1, "boundary": 2, "value": 3, "voice": 4}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Active != out[j].Active {
			return out[i].Active
		}
		ri, rj := catRank[out[i].Category], catRank[out[j].Category]
		if ri != rj {
			return ri < rj
		}
		if out[i].Confidence != out[j].Confidence {
			return out[i].Confidence > out[j].Confidence
		}
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	return out, nil
}

func sqlGetPrincipleByID(ctx context.Context, q sqlExecer, id string) (*Principle, error) {
	row := q.QueryRowContext(ctx, `SELECT `+principleSelectCols+` FROM noosphere_principles WHERE id = ?`, id)
	p, err := scanPrinciple(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func sqlFindPrincipleForUpsert(ctx context.Context, q sqlExecer, in Principle) (*Principle, error) {
	if in.ID != "" {
		p, err := sqlGetPrincipleByID(ctx, q, in.ID)
		if err != nil || p != nil {
			return p, err
		}
	}
	if in.SourceRef != "" {
		row := q.QueryRowContext(ctx,
			`SELECT `+principleSelectCols+` FROM noosphere_principles WHERE realm_id = ? AND source_ref = ? LIMIT 1`,
			in.RealmID, in.SourceRef,
		)
		p, err := scanPrinciple(row)
		if err == nil {
			return &p, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	if in.ID == "" {
		row := q.QueryRowContext(ctx,
			`SELECT `+principleSelectCols+` FROM noosphere_principles WHERE realm_id = ? AND title = ? COLLATE NOCASE LIMIT 1`,
			in.RealmID, in.Title,
		)
		p, err := scanPrinciple(row)
		if err == nil {
			return &p, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	return nil, nil
}

func sqlUpsertPrincipleTx(ctx context.Context, q sqlExecer, p Principle, insertIgnore bool) error {
	verb := `INSERT INTO noosphere_principles (` + principleSelectCols + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			realm_id = excluded.realm_id,
			category = excluded.category,
			title = excluded.title,
			statement = excluded.statement,
			rationale = excluded.rationale,
			confidence = excluded.confidence,
			evidence_count = excluded.evidence_count,
			evidence_memory_ids_json = excluded.evidence_memory_ids_json,
			tags_json = excluded.tags_json,
			active = excluded.active,
			source_ref = excluded.source_ref,
			created_at = excluded.created_at,
			updated_at = excluded.updated_at`
	if insertIgnore {
		verb = `INSERT OR IGNORE INTO noosphere_principles (` + principleSelectCols + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	}
	_, err := q.ExecContext(ctx, verb,
		p.ID, p.RealmID, p.Category, p.Title, p.Statement, p.Rationale,
		p.Confidence, p.EvidenceCount, marshalJSONArray(p.EvidenceMemoryIDs),
		marshalJSONArray(p.Tags), boolToInt(p.Active), p.SourceRef,
		p.CreatedAt, p.UpdatedAt,
	)
	return err
}

func sqlDeletePrincipleTx(ctx context.Context, q sqlExecer, id string) (bool, error) {
	res, err := q.ExecContext(ctx, `DELETE FROM noosphere_principles WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return false, nil
	}
	if err := deleteFTSRowTx(ctx, q, "principle", id); err != nil {
		return false, err
	}
	if err := deleteEmbeddingRowTx(ctx, q, "principle", id); err != nil {
		return false, err
	}
	return true, nil
}
