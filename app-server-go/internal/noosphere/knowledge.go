package noosphere

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
)

const knowledgeSelectCols = `id, realm_id, project_key, topic_key, kind, title, l0_summary, l1_overview,
	body, tags_json, status, supersedes_id, superseded_by_id, source_ref, provenance_json,
	verified_at, created_at, updated_at`

func normalizeKnowledgeKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "experience", "pitfall", "troubleshoot":
		return "experience"
	case "pattern":
		return "pattern"
	case "guide", "playbook", "runbook", "doc":
		return "guide"
	case "project_rule", "rule", "convention":
		return "project_rule"
	case "reference", "ref":
		return "reference"
	default:
		return "experience"
	}
}

func normalizeKnowledgeStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "stale":
		return "stale"
	case "superseded":
		return "superseded"
	default:
		return "active"
	}
}

func normalizeTopicKey(raw string) string {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return ""
	}
	return strings.Join(fields, "-")
}

func scanKnowledge(scanner interface{ Scan(dest ...any) error }) (KnowledgeItem, error) {
	var (
		k                  KnowledgeItem
		tagsJSON, provJSON string
	)
	err := scanner.Scan(
		&k.ID, &k.RealmID, &k.ProjectKey, &k.TopicKey, &k.Kind, &k.Title,
		&k.L0Summary, &k.L1Overview, &k.Body, &tagsJSON, &k.Status,
		&k.SupersedesID, &k.SupersededByID, &k.SourceRef, &provJSON,
		&k.VerifiedAt, &k.CreatedAt, &k.UpdatedAt,
	)
	if err != nil {
		return KnowledgeItem{}, err
	}
	k.Tags = unmarshalJSONStrings(tagsJSON)
	k.Provenance = unmarshalJSONProvenance(provJSON)
	return k, nil
}

func sqlGetKnowledgeByID(ctx context.Context, q sqlExecer, id string) (*KnowledgeItem, error) {
	row := q.QueryRowContext(ctx, `SELECT `+knowledgeSelectCols+` FROM noosphere_knowledge WHERE id = ?`, id)
	k, err := scanKnowledge(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &k, nil
}

func sqlFindKnowledgeByIDOrTopic(ctx context.Context, q sqlExecer, idOrTopic string) (*KnowledgeItem, error) {
	key := strings.TrimSpace(idOrTopic)
	if key == "" {
		return nil, nil
	}
	if byID, err := sqlGetKnowledgeByID(ctx, q, key); err != nil || byID != nil {
		return byID, err
	}
	normTopic := normalizeTopicKey(key)
	row := q.QueryRowContext(ctx,
		`SELECT `+knowledgeSelectCols+` FROM noosphere_knowledge
		 WHERE LOWER(topic_key) = LOWER(?)
		 ORDER BY CASE status WHEN 'active' THEN 0 WHEN 'stale' THEN 1 ELSE 2 END, updated_at DESC
		 LIMIT 1`,
		normTopic,
	)
	k, err := scanKnowledge(row)
	if err == nil {
		return &k, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	row = q.QueryRowContext(ctx,
		`SELECT `+knowledgeSelectCols+` FROM noosphere_knowledge
		 WHERE source_ref = ?
		 ORDER BY CASE status WHEN 'active' THEN 0 WHEN 'stale' THEN 1 ELSE 2 END, updated_at DESC
		 LIMIT 1`,
		key,
	)
	k, err = scanKnowledge(row)
	if err == nil {
		return &k, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return nil, err
}

func sqlFindKnowledgeForUpsert(ctx context.Context, q sqlExecer, in KnowledgeItem) (*KnowledgeItem, error) {
	if in.ID != "" {
		k, err := sqlGetKnowledgeByID(ctx, q, in.ID)
		if err != nil || k != nil {
			return k, err
		}
	}
	if in.SourceRef != "" {
		row := q.QueryRowContext(ctx,
			`SELECT `+knowledgeSelectCols+` FROM noosphere_knowledge
			 WHERE realm_id = ? AND LOWER(project_key) = LOWER(?) AND source_ref = ?
			 LIMIT 1`,
			in.RealmID, in.ProjectKey, in.SourceRef,
		)
		k, err := scanKnowledge(row)
		if err == nil {
			return &k, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	// When superseding explicitly without an existing ID, create a new item so the superseded item
	// can be preserved as status='superseded' with superseded_by_id pointing to the new version.
	if in.ID == "" && in.TopicKey != "" && in.SupersedesID == "" {
		row := q.QueryRowContext(ctx,
			`SELECT `+knowledgeSelectCols+` FROM noosphere_knowledge
			 WHERE realm_id = ? AND LOWER(project_key) = LOWER(?) AND LOWER(topic_key) = LOWER(?) AND status = 'active'
			 ORDER BY updated_at DESC
			 LIMIT 1`,
			in.RealmID, in.ProjectKey, in.TopicKey,
		)
		k, err := scanKnowledge(row)
		if err == nil {
			return &k, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	return nil, nil
}

func sqlFindKnowledgeForSupersede(ctx context.Context, q sqlExecer, realmID, projectKey, want, excludeID string) (*KnowledgeItem, error) {
	want = strings.TrimSpace(want)
	if want == "" {
		return nil, nil
	}
	// 1. Direct ID match
	row := q.QueryRowContext(ctx,
		`SELECT `+knowledgeSelectCols+` FROM noosphere_knowledge WHERE id = ? AND id != ? LIMIT 1`,
		want, excludeID,
	)
	k, err := scanKnowledge(row)
	if err == nil {
		return &k, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	// 2. SourceRef match in realm
	row = q.QueryRowContext(ctx,
		`SELECT `+knowledgeSelectCols+` FROM noosphere_knowledge
		 WHERE realm_id = ? AND source_ref = ? COLLATE NOCASE AND id != ?
		 ORDER BY updated_at DESC LIMIT 1`,
		realmID, want, excludeID,
	)
	k, err = scanKnowledge(row)
	if err == nil {
		return &k, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	// 3. TopicKey match in same realm + project
	row = q.QueryRowContext(ctx,
		`SELECT `+knowledgeSelectCols+` FROM noosphere_knowledge
		 WHERE realm_id = ? AND LOWER(project_key) = LOWER(?) AND LOWER(topic_key) = LOWER(?) AND status = 'active' AND id != ?
		 ORDER BY updated_at DESC LIMIT 1`,
		realmID, projectKey, normalizeTopicKey(want), excludeID,
	)
	k, err = scanKnowledge(row)
	if err == nil {
		return &k, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return nil, err
}

func sqlUpsertKnowledgeTx(ctx context.Context, q sqlExecer, k KnowledgeItem, insertIgnore bool) error {
	verb := `INSERT INTO noosphere_knowledge (` + knowledgeSelectCols + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			realm_id = excluded.realm_id,
			project_key = excluded.project_key,
			topic_key = excluded.topic_key,
			kind = excluded.kind,
			title = excluded.title,
			l0_summary = excluded.l0_summary,
			l1_overview = excluded.l1_overview,
			body = excluded.body,
			tags_json = excluded.tags_json,
			status = excluded.status,
			supersedes_id = excluded.supersedes_id,
			superseded_by_id = excluded.superseded_by_id,
			source_ref = excluded.source_ref,
			provenance_json = excluded.provenance_json,
			verified_at = excluded.verified_at,
			created_at = excluded.created_at,
			updated_at = excluded.updated_at`
	if insertIgnore {
		verb = `INSERT OR IGNORE INTO noosphere_knowledge (` + knowledgeSelectCols + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	}
	_, err := q.ExecContext(ctx, verb,
		k.ID, k.RealmID, k.ProjectKey, k.TopicKey, k.Kind, k.Title,
		k.L0Summary, k.L1Overview, k.Body, marshalJSONArray(k.Tags), k.Status,
		k.SupersedesID, k.SupersededByID, k.SourceRef, marshalJSONProvenance(k.Provenance),
		k.VerifiedAt, k.CreatedAt, k.UpdatedAt,
	)
	return err
}

func sqlListKnowledge(ctx context.Context, q sqlExecer, filter KnowledgeFilter) ([]KnowledgeItem, error) {
	var (
		sb    strings.Builder
		where []string
		args  []any
	)
	sb.WriteString(`SELECT ` + knowledgeSelectCols + ` FROM noosphere_knowledge`)
	if filter.RealmID != "" {
		where = append(where, `(realm_id = ? OR realm_id = '')`)
		args = append(args, filter.RealmID)
	}
	if pk := strings.TrimSpace(filter.ProjectKey); pk != "" {
		where = append(where, `LOWER(project_key) = LOWER(?)`)
		args = append(args, pk)
	}
	if kind := strings.ToLower(strings.TrimSpace(filter.Kind)); kind != "" && kind != "all" {
		where = append(where, `kind = ?`)
		args = append(args, normalizeKnowledgeKind(kind))
	}
	if status := strings.ToLower(strings.TrimSpace(filter.Status)); status != "" && status != "all" {
		where = append(where, `status = ?`)
		args = append(args, normalizeKnowledgeStatus(status))
	}
	if len(where) > 0 {
		sb.WriteString(` WHERE ` + strings.Join(where, ` AND `))
	}
	sb.WriteString(` ORDER BY CASE status WHEN 'active' THEN 0 WHEN 'stale' THEN 1 ELSE 2 END, updated_at DESC`)

	rows, err := q.QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]KnowledgeItem, 0)
	query := strings.TrimSpace(filter.Query)
	queryLower := strings.ToLower(query)
	tokens := tokenizeHybrid(query)
	for rows.Next() {
		k, err := scanKnowledge(rows)
		if err != nil {
			return nil, err
		}
		if queryLower != "" {
			haystack := strings.ToLower(strings.Join([]string{
				k.Title, k.TopicKey, k.ProjectKey, k.L0Summary, k.L1Overview, k.Body, strings.Join(k.Tags, " "),
			}, " "))
			if !strings.Contains(haystack, queryLower) && scoreTextHybrid(haystack, queryLower, tokens) <= 0 {
				continue
			}
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	statusRank := map[string]int{"active": 0, "stale": 1, "superseded": 2}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := statusRank[out[i].Status], statusRank[out[j].Status]
		if ri != rj {
			return ri < rj
		}
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	if filter.Limit > 0 && len(out) > filter.Limit {
		out = out[:filter.Limit]
	}
	return out, nil
}

// UpsertKnowledge creates or idempotently updates an L2 Knowledge entry.
// Matching order: exact ID -> (realm_id, project_key, source_ref) -> active (realm_id, project_key, topic_key).
// Updating in-place refreshes verified_at and updated_at to prevent stale duplicate sprawl.
// If supersedes_id is specified, the target old item (matched by ID, source_ref, or topic_key) is marked
// superseded and linked via superseded_by_id.
func (r *Repository) UpsertKnowledge(ctx context.Context, in KnowledgeItem) (KnowledgeItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.upsertKnowledgeLocked(ctx, in)
}

func (r *Repository) upsertKnowledgeLocked(ctx context.Context, in KnowledgeItem) (KnowledgeItem, error) {
	if err := r.ensureBootstrappedLocked(ctx); err != nil {
		return KnowledgeItem{}, err
	}
	if err := r.ensureSQLMigratedLocked(ctx); err != nil {
		return KnowledgeItem{}, err
	}
	if r.store == nil || r.store.DB() == nil {
		return KnowledgeItem{}, errors.New("store unavailable")
	}

	in.ID = strings.TrimSpace(in.ID)
	explicitID := in.ID != ""
	explicitTags := in.Tags != nil
	explicitKind := strings.TrimSpace(in.Kind) != ""
	rawRealm := strings.TrimSpace(in.RealmID)
	explicitRealm := rawRealm != ""
	explicitStatus := strings.TrimSpace(in.Status)

	in.Title = strings.TrimSpace(in.Title)
	in.L0Summary = strings.TrimSpace(in.L0Summary)
	in.L1Overview = strings.TrimSpace(in.L1Overview)
	in.Body = strings.TrimSpace(in.Body)

	if strings.EqualFold(rawRealm, "universal") || rawRealm == "" {
		in.RealmID = ""
	} else {
		in.RealmID = r.resolveRealmIDLocked(ctx, rawRealm)
	}
	in.ProjectKey = strings.TrimSpace(in.ProjectKey)
	in.TopicKey = normalizeTopicKey(in.TopicKey)
	if explicitKind {
		in.Kind = normalizeKnowledgeKind(in.Kind)
	}
	in.SourceRef = strings.TrimSpace(in.SourceRef)
	in.SupersedesID = strings.TrimSpace(in.SupersedesID)
	in.SupersededByID = strings.TrimSpace(in.SupersededByID)

	now := r.nowRFC3339()
	err := r.store.WithTx(ctx, func(tx *sql.Tx) error {
		existing, err := sqlFindKnowledgeForUpsert(ctx, tx, in)
		if err != nil {
			return err
		}
		if existing != nil {
			in.ID = existing.ID
			if in.CreatedAt == "" {
				in.CreatedAt = existing.CreatedAt
			}
			if explicitID && !explicitRealm {
				in.RealmID = existing.RealmID
			}
			if !explicitKind {
				in.Kind = normalizeKnowledgeKind(existing.Kind)
			}
			if in.Title == "" {
				in.Title = existing.Title
			}
			if in.L0Summary == "" {
				in.L0Summary = existing.L0Summary
			}
			if in.L1Overview == "" {
				in.L1Overview = existing.L1Overview
			}
			if in.Body == "" {
				in.Body = existing.Body
			}
			if in.TopicKey == "" {
				in.TopicKey = existing.TopicKey
			}
			if in.ProjectKey == "" {
				in.ProjectKey = existing.ProjectKey
			}
			if in.SourceRef == "" {
				in.SourceRef = existing.SourceRef
			}
			if in.Provenance == (Provenance{}) {
				in.Provenance = existing.Provenance
			}
			if in.SupersedesID == "" {
				in.SupersedesID = existing.SupersedesID
			}
			if in.SupersededByID == "" {
				in.SupersededByID = existing.SupersededByID
			}
			if explicitStatus != "" {
				in.Status = normalizeKnowledgeStatus(explicitStatus)
			} else if existing.Status != "" {
				in.Status = existing.Status
			} else {
				in.Status = "active"
			}
			if explicitID {
				if explicitTags {
					in.Tags = cleanStrings(in.Tags)
				} else {
					in.Tags = existing.Tags
				}
			} else if explicitTags {
				in.Tags = cleanStrings(append(existing.Tags, in.Tags...))
			} else {
				in.Tags = existing.Tags
			}
			in.VerifiedAt = now
			in.UpdatedAt = now
		} else {
			if in.Title == "" && in.L0Summary == "" && in.Body == "" {
				return fmt.Errorf("%w: knowledge title, l0_summary, or body is required", ErrInvalidInput)
			}
			if in.ID == "" {
				in.ID = randomID("know")
			}
			in.Kind = normalizeKnowledgeKind(in.Kind)
			in.Tags = cleanStrings(in.Tags)
			in.Status = normalizeKnowledgeStatus(explicitStatus)
			if in.CreatedAt == "" {
				in.CreatedAt = now
			}
			if in.VerifiedAt == "" {
				in.VerifiedAt = now
			}
			in.UpdatedAt = now
		}

		if in.Title == "" && in.L0Summary == "" && in.Body == "" {
			return fmt.Errorf("%w: knowledge title, l0_summary, or body is required", ErrInvalidInput)
		}
		if in.Title == "" {
			src := in.L0Summary
			if src == "" {
				src = in.Body
			}
			in.Title = trimRunes(src, 48)
		}
		if in.L0Summary == "" {
			src := in.L1Overview
			if src == "" {
				src = in.Body
			}
			if src == "" {
				src = in.Title
			}
			in.L0Summary = trimRunes(src, 140)
		}
		if in.Body == "" {
			if in.L1Overview != "" {
				in.Body = in.L1Overview
			} else {
				in.Body = in.L0Summary
			}
		}

		if in.SupersedesID != "" {
			oldItem, err := sqlFindKnowledgeForSupersede(ctx, tx, in.RealmID, in.ProjectKey, in.SupersedesID, in.ID)
			if err != nil {
				return err
			}
			if oldItem != nil {
				oldItem.Status = "superseded"
				oldItem.SupersededByID = in.ID
				oldItem.UpdatedAt = now
				in.SupersedesID = oldItem.ID
				if err := sqlUpsertKnowledgeTx(ctx, tx, *oldItem, false); err != nil {
					return err
				}
				if err := syncKnowledgeFTSTx(ctx, tx, *oldItem); err != nil {
					return err
				}
				_ = deleteEmbeddingRowTx(ctx, tx, "knowledge", oldItem.ID)
			}
		}

		if err := sqlUpsertKnowledgeTx(ctx, tx, in, false); err != nil {
			return err
		}
		if err := syncKnowledgeFTSTx(ctx, tx, in); err != nil {
			return err
		}
		if in.Status == "superseded" {
			_ = deleteEmbeddingRowTx(ctx, tx, "knowledge", in.ID)
		}
		return nil
	})
	if err != nil {
		return KnowledgeItem{}, err
	}
	if in.Status != "superseded" {
		r.enqueueEmbedItem("knowledge", in.ID)
	}
	return in, nil
}

// GetKnowledge fetches one full L2 Knowledge item by ID, topic_key, or source_ref.
func (r *Repository) GetKnowledge(ctx context.Context, idOrTopic string) (KnowledgeItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if strings.TrimSpace(idOrTopic) == "" {
		return KnowledgeItem{}, fmt.Errorf("%w: id or topic_key is required", ErrInvalidInput)
	}
	if r.store == nil || r.store.DB() == nil {
		return KnowledgeItem{}, ErrNotFound
	}
	if err := r.ensureSQLMigratedLocked(ctx); err != nil {
		return KnowledgeItem{}, err
	}
	found, err := sqlFindKnowledgeByIDOrTopic(ctx, r.store.DB(), idOrTopic)
	if err != nil {
		return KnowledgeItem{}, err
	}
	if found == nil {
		return KnowledgeItem{}, fmt.Errorf("%w: knowledge %q not found", ErrNotFound, idOrTopic)
	}
	return *found, nil
}

// ListKnowledge lists L2 Knowledge entries matching optional realm, project, kind, status, and keyword filters.
func (r *Repository) ListKnowledge(ctx context.Context, filter KnowledgeFilter) ([]KnowledgeItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.store == nil || r.store.DB() == nil {
		return []KnowledgeItem{}, nil
	}
	if err := r.ensureSQLMigratedLocked(ctx); err != nil {
		return nil, err
	}
	if strings.TrimSpace(filter.RealmID) != "" {
		filter.RealmID = r.resolveRealmIDLocked(ctx, filter.RealmID)
	}
	if filter.Limit <= 0 {
		filter.Limit = 100
	} else if filter.Limit > 500 {
		filter.Limit = 500
	}
	return sqlListKnowledge(ctx, r.store.DB(), filter)
}

// SetKnowledgeStatus updates an L2 Knowledge entry's status (active|stale|superseded) and/or refreshes verified_at.
func (r *Repository) SetKnowledgeStatus(ctx context.Context, idOrTopic, status string, verify bool) (KnowledgeItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := strings.TrimSpace(idOrTopic)
	if key == "" {
		return KnowledgeItem{}, fmt.Errorf("%w: id is required", ErrInvalidInput)
	}
	if r.store == nil || r.store.DB() == nil {
		return KnowledgeItem{}, ErrNotFound
	}
	if err := r.ensureSQLMigratedLocked(ctx); err != nil {
		return KnowledgeItem{}, err
	}
	cleanStatus := strings.ToLower(strings.TrimSpace(status))
	if cleanStatus != "" && cleanStatus != "active" && cleanStatus != "stale" && cleanStatus != "superseded" {
		return KnowledgeItem{}, fmt.Errorf("%w: status must be active, stale, or superseded", ErrInvalidInput)
	}
	if cleanStatus == "" && !verify {
		return KnowledgeItem{}, fmt.Errorf("%w: status or verify=true is required", ErrInvalidInput)
	}

	now := r.nowRFC3339()
	var updated KnowledgeItem
	err := r.store.WithTx(ctx, func(tx *sql.Tx) error {
		found, err := sqlFindKnowledgeByIDOrTopic(ctx, tx, key)
		if err != nil {
			return err
		}
		if found == nil {
			return fmt.Errorf("%w: knowledge %q not found", ErrNotFound, key)
		}
		if cleanStatus != "" {
			found.Status = cleanStatus
		}
		if verify {
			found.VerifiedAt = now
		}
		found.UpdatedAt = now
		if err := sqlUpsertKnowledgeTx(ctx, tx, *found, false); err != nil {
			return err
		}
		if err := syncKnowledgeFTSTx(ctx, tx, *found); err != nil {
			return err
		}
		if found.Status == "superseded" {
			_ = deleteEmbeddingRowTx(ctx, tx, "knowledge", found.ID)
		}
		updated = *found
		return nil
	})
	if err != nil {
		return KnowledgeItem{}, err
	}
	if updated.Status != "superseded" {
		r.enqueueEmbedItem("knowledge", updated.ID)
	}
	return updated, nil
}

// VerifyKnowledge refreshes an L2 Knowledge entry's verified_at timestamp.
func (r *Repository) VerifyKnowledge(ctx context.Context, idOrTopic string) (KnowledgeItem, error) {
	return r.SetKnowledgeStatus(ctx, idOrTopic, "", true)
}

// DeleteKnowledge removes an L2 Knowledge entry along with its FTS5 and embedding index rows.
func (r *Repository) DeleteKnowledge(ctx context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("%w: id is required", ErrInvalidInput)
	}
	if r.store == nil || r.store.DB() == nil {
		return ErrNotFound
	}
	if err := r.ensureSQLMigratedLocked(ctx); err != nil {
		return err
	}
	var deleted bool
	err := r.store.WithTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM noosphere_knowledge WHERE id = ?`, id)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return nil
		}
		deleted = true
		if err := deleteFTSRowTx(ctx, tx, "knowledge", id); err != nil {
			return err
		}
		return deleteEmbeddingRowTx(ctx, tx, "knowledge", id)
	})
	if err != nil {
		return err
	}
	if !deleted {
		return ErrNotFound
	}
	return nil
}
