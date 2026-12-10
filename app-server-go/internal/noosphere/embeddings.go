package noosphere

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/llmcompat"
)

const (
	embedQueueCapacity = 512
	embedBatchWindow   = 80 * time.Millisecond
	embedBatchTimeout  = 20 * time.Second
	embedQueryTimeout  = 2500 * time.Millisecond
)

type embedQueueKey struct {
	itemType string
	itemID   string
}

type embedWorkItem struct {
	itemType    string
	itemID      string
	realmID     string
	projectKey  string
	text        string
	contentHash string
}

type storedEmbeddingRow struct {
	itemType   string
	itemID     string
	realmID    string
	projectKey string
	dims       int
	vector     []float32
}

// EmbeddingIndexer asynchronously computes and stores normalized float32 embedding vectors
// in `noosphere_embeddings` without ever blocking or failing primary L1/L2 writes.
type EmbeddingIndexer struct {
	repo  *Repository
	queue chan embedQueueKey

	mu         sync.Mutex
	cancel     context.CancelFunc
	done       chan struct{}
	reindexing bool
	lastError  string
}

func newEmbeddingIndexer(repo *Repository) *EmbeddingIndexer {
	return &EmbeddingIndexer{
		repo:  repo,
		queue: make(chan embedQueueKey, embedQueueCapacity),
	}
}

func (r *Repository) ensureSQLMigrated(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ensureSQLMigratedLocked(ctx)
}

func (r *Repository) enqueueEmbedItem(itemType, itemID string) {
	if r == nil || r.embedder == nil {
		return
	}
	itemType = strings.TrimSpace(itemType)
	itemID = strings.TrimSpace(itemID)
	if itemType == "" || itemID == "" {
		return
	}
	select {
	case r.embedder.queue <- embedQueueKey{itemType: itemType, itemID: itemID}:
	default:
		// Queue saturated; periodic or manual reindex will catch up without blocking writes.
	}
}

// StartEmbeddingIndexer starts the background async embedding worker loop on this Repository.
// Safe to call multiple times; stops cleanly when ctx cancels or StopEmbeddingIndexer is called.
func (r *Repository) StartEmbeddingIndexer(ctx context.Context) {
	if r == nil || r.embedder == nil || r.store == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	idx := r.embedder
	idx.mu.Lock()
	if idx.cancel != nil {
		idx.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	idx.cancel = cancel
	idx.done = done
	idx.mu.Unlock()

	go func() {
		defer close(done)
		idx.runLoop(runCtx)
	}()
}

// StopEmbeddingIndexer gracefully stops the background async embedding worker.
func (r *Repository) StopEmbeddingIndexer() {
	if r == nil || r.embedder == nil {
		return
	}
	idx := r.embedder
	idx.mu.Lock()
	cancel := idx.cancel
	done := idx.done
	idx.cancel = nil
	idx.done = nil
	idx.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (idx *EmbeddingIndexer) setLastError(err error) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if err == nil {
		idx.lastError = ""
	} else {
		idx.lastError = err.Error()
	}
}

func (idx *EmbeddingIndexer) state() (reindexing bool, lastError string) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	return idx.reindexing, idx.lastError
}

func (idx *EmbeddingIndexer) runLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case first := <-idx.queue:
			batch := make([]embedQueueKey, 0, llmcompat.DefaultEmbeddingBatchSize)
			seen := map[embedQueueKey]bool{first: true}
			batch = append(batch, first)

			timer := time.NewTimer(embedBatchWindow)
		collectLoop:
			for len(batch) < llmcompat.DefaultEmbeddingBatchSize {
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case next := <-idx.queue:
					if !seen[next] {
						seen[next] = true
						batch = append(batch, next)
					}
				case <-timer.C:
					break collectLoop
				}
			}
			timer.Stop()

			workCtx, cancel := context.WithTimeout(ctx, embedBatchTimeout)
			idx.processQueuedBatch(workCtx, batch)
			cancel()
		}
	}
}

func (idx *EmbeddingIndexer) processQueuedBatch(ctx context.Context, keys []embedQueueKey) {
	if idx.repo == nil || idx.repo.store == nil || idx.repo.store.DB() == nil || len(keys) == 0 {
		return
	}
	embCfg, ok := aiprovider.ResolveEmbedding(ctx, idx.repo.store)
	if !ok {
		return
	}
	if err := idx.repo.ensureSQLMigrated(ctx); err != nil {
		idx.setLastError(err)
		return
	}
	realmMap := idx.repo.loadRealmMap(ctx)
	existingHashes := loadExistingEmbeddingHashes(ctx, idx.repo.store.DB(), embCfg.Model)

	work := make([]embedWorkItem, 0, len(keys))
	for _, k := range keys {
		item, ok := idx.repo.buildWorkItemByKey(ctx, k.itemType, k.itemID, embCfg.Model)
		if !ok {
			continue
		}
		realmPtr := realmMap[item.realmID]
		safety := EvaluateEmbeddingChannelSafety(ctx, idx.repo.store, realmPtr, item.text, embCfg)
		if safety.RequiresGuard && !safety.SafeForSensitive {
			continue
		}
		if existingHashes[embedQueueKey{itemType: item.itemType, itemID: item.itemID}] == item.contentHash {
			continue
		}
		work = append(work, item)
	}
	if len(work) == 0 {
		return
	}
	_, _, err := idx.repo.embedAndPersistBatch(ctx, embCfg, work)
	idx.setLastError(err)
}

func embedContentHash(model, text string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(model) + "\x00" + strings.TrimSpace(text)))
	return hex.EncodeToString(sum[:])
}

func buildEntityEmbedText(e Entity) string {
	parts := []string{
		fmt.Sprintf("[Entity:%s] %s", e.Kind, e.Name),
	}
	if e.Summary != "" {
		parts = append(parts, e.Summary)
	}
	if len(e.Aliases) > 0 {
		parts = append(parts, "aliases: "+strings.Join(e.Aliases, ", "))
	}
	if e.LinkedProject != "" {
		parts = append(parts, "project: "+e.LinkedProject)
	}
	if len(e.Tags) > 0 {
		parts = append(parts, "tags: "+strings.Join(e.Tags, ", "))
	}
	if attr := strings.TrimSpace(entityAttrText(e.Attributes)); attr != "" {
		parts = append(parts, trimRunes(attr, 400))
	}
	return strings.Join(parts, "\n")
}

func buildMemoryEmbedText(m Memory) string {
	parts := []string{
		fmt.Sprintf("[Memory:%s] %s", m.Kind, m.Title),
	}
	if m.Content != "" {
		parts = append(parts, trimRunes(m.Content, 1600))
	}
	if len(m.Tags) > 0 {
		parts = append(parts, "tags: "+strings.Join(m.Tags, ", "))
	}
	return strings.Join(parts, "\n")
}

func buildPrincipleEmbedText(p Principle) string {
	parts := []string{
		fmt.Sprintf("[Principle:%s] %s", p.Category, p.Title),
		p.Statement,
	}
	if p.Rationale != "" {
		parts = append(parts, p.Rationale)
	}
	if len(p.Tags) > 0 {
		parts = append(parts, "tags: "+strings.Join(p.Tags, ", "))
	}
	return strings.Join(parts, "\n")
}

func buildKnowledgeEmbedText(k KnowledgeItem) string {
	header := fmt.Sprintf("[Knowledge:%s", k.Kind)
	if k.ProjectKey != "" {
		header += " project:" + k.ProjectKey
	}
	if k.TopicKey != "" {
		header += " topic:" + k.TopicKey
	}
	header += "] " + k.Title
	parts := []string{header}
	if k.L0Summary != "" {
		parts = append(parts, k.L0Summary)
	}
	if k.L1Overview != "" {
		parts = append(parts, k.L1Overview)
	}
	if k.Body != "" {
		parts = append(parts, trimRunes(k.Body, 2500))
	}
	if len(k.Tags) > 0 {
		parts = append(parts, "tags: "+strings.Join(k.Tags, ", "))
	}
	return strings.Join(parts, "\n")
}

func (r *Repository) loadRealmMap(ctx context.Context) map[string]*Realm {
	realms, err := r.ListRealms(ctx)
	if err != nil {
		return map[string]*Realm{}
	}
	out := make(map[string]*Realm, len(realms))
	for i := range realms {
		cp := realms[i]
		out[cp.ID] = &cp
	}
	return out
}

func (r *Repository) buildWorkItemByKey(ctx context.Context, itemType, itemID, model string) (embedWorkItem, bool) {
	if r.store == nil || r.store.DB() == nil {
		return embedWorkItem{}, false
	}
	db := r.store.DB()
	switch itemType {
	case "entity":
		e, err := sqlGetEntityByID(ctx, db, itemID)
		if err != nil || e == nil || e.Status == "archived" {
			return embedWorkItem{}, false
		}
		txt := buildEntityEmbedText(*e)
		return embedWorkItem{
			itemType:    "entity",
			itemID:      e.ID,
			realmID:     e.RealmID,
			projectKey:  e.LinkedProject,
			text:        txt,
			contentHash: embedContentHash(model, txt),
		}, true
	case "memory":
		m, err := sqlGetMemoryByID(ctx, db, itemID)
		if err != nil || m == nil || isSupersededMemory(*m) {
			return embedWorkItem{}, false
		}
		txt := buildMemoryEmbedText(*m)
		return embedWorkItem{
			itemType:    "memory",
			itemID:      m.ID,
			realmID:     m.RealmID,
			text:        txt,
			contentHash: embedContentHash(model, txt),
		}, true
	case "principle":
		p, err := sqlGetPrincipleByID(ctx, db, itemID)
		if err != nil || p == nil || !p.Active {
			return embedWorkItem{}, false
		}
		txt := buildPrincipleEmbedText(*p)
		return embedWorkItem{
			itemType:    "principle",
			itemID:      p.ID,
			realmID:     p.RealmID,
			text:        txt,
			contentHash: embedContentHash(model, txt),
		}, true
	case "knowledge":
		k, err := sqlGetKnowledgeByID(ctx, db, itemID)
		if err != nil || k == nil || k.Status == "superseded" {
			return embedWorkItem{}, false
		}
		txt := buildKnowledgeEmbedText(*k)
		return embedWorkItem{
			itemType:    "knowledge",
			itemID:      k.ID,
			realmID:     k.RealmID,
			projectKey:  k.ProjectKey,
			text:        txt,
			contentHash: embedContentHash(model, txt),
		}, true
	default:
		return embedWorkItem{}, false
	}
}

func loadExistingEmbeddingHashes(ctx context.Context, q sqlExecer, model string) map[embedQueueKey]string {
	out := map[embedQueueKey]string{}
	rows, err := q.QueryContext(ctx,
		`SELECT item_type, item_id, content_hash FROM noosphere_embeddings WHERE model = ?`,
		model,
	)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var itemType, itemID, hash string
		if err := rows.Scan(&itemType, &itemID, &hash); err == nil {
			out[embedQueueKey{itemType: itemType, itemID: itemID}] = hash
		}
	}
	return out
}

func (r *Repository) embeddingHTTPClient() *http.Client {
	if c := r.getHTTPClient(); c != nil {
		return c
	}
	return &http.Client{Timeout: embedBatchTimeout}
}

func (r *Repository) embedAndPersistBatch(ctx context.Context, embCfg aiprovider.ResolvedModel, batch []embedWorkItem) (int, int, error) {
	if len(batch) == 0 {
		return 0, 0, nil
	}
	inputs := make([]string, len(batch))
	for i, item := range batch {
		inputs[i] = item.text
	}
	resp, err := llmcompat.CreateEmbeddings(ctx, r.embeddingHTTPClient(), embCfg.ToEmbeddingRequest(inputs))
	if err != nil {
		return 0, 0, err
	}
	if len(resp.Vectors) != len(batch) {
		return 0, 0, fmt.Errorf("embedding vector count mismatch: got %d, want %d", len(resp.Vectors), len(batch))
	}
	now := r.nowRFC3339()
	modelName := strings.TrimSpace(embCfg.Model)
	err = r.store.WithTx(ctx, func(tx *sql.Tx) error {
		for i, item := range batch {
			blob := llmcompat.EncodeVectorFloat32(resp.Vectors[i])
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO noosphere_embeddings (item_type, item_id, realm_id, project_key, model, content_hash, dims, vector, updated_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
				 ON CONFLICT(item_type, item_id) DO UPDATE SET
					realm_id = excluded.realm_id,
					project_key = excluded.project_key,
					model = excluded.model,
					content_hash = excluded.content_hash,
					dims = excluded.dims,
					vector = excluded.vector,
					updated_at = excluded.updated_at`,
				item.itemType, item.itemID, item.realmID, item.projectKey,
				modelName, item.contentHash, resp.Dims, blob, now,
			); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return len(batch), resp.Dims, nil
}

// GetEmbeddingIndexStatus inspects SQLite vector index coverage and active embedding model configuration.
func (r *Repository) GetEmbeddingIndexStatus(ctx context.Context) EmbeddingIndexStatus {
	status := EmbeddingIndexStatus{
		OK:     true,
		ByType: map[string]int{},
	}
	if r == nil || r.store == nil || r.store.DB() == nil {
		return status
	}
	_ = r.ensureSQLMigrated(ctx)
	if r.embedder != nil {
		status.Reindexing, status.LastError = r.embedder.state()
	}

	embCfg, embOK := aiprovider.ResolveEmbedding(ctx, r.store)
	if embOK {
		status.Configured = true
		status.ProviderName = embCfg.ProviderName
		status.Model = embCfg.Model
	}

	db := r.store.DB()

	// Expected counts across eligible L1 + L2 items
	countQuery := func(sqlStmt string) int {
		var n int
		if err := db.QueryRowContext(ctx, sqlStmt).Scan(&n); err == nil {
			return n
		}
		return 0
	}
	expEntities := countQuery(`SELECT COUNT(1) FROM noosphere_entities WHERE status != 'archived'`)
	expMemories := countQuery(`SELECT COUNT(1) FROM noosphere_memories WHERE status != 'superseded'`)
	expPrinciples := countQuery(`SELECT COUNT(1) FROM noosphere_principles WHERE active != 0`)
	expKnowledge := countQuery(`SELECT COUNT(1) FROM noosphere_knowledge WHERE status != 'superseded'`)
	status.ExpectedTotal = expEntities + expMemories + expPrinciples + expKnowledge

	// Indexed counts (scoped to active model when configured)
	var (
		rows *sql.Rows
		err  error
	)
	if status.Model != "" {
		rows, err = db.QueryContext(ctx,
			`SELECT item_type, COUNT(1), COALESCE(MAX(dims), 0) FROM noosphere_embeddings WHERE model = ? GROUP BY item_type`,
			status.Model,
		)
	} else {
		rows, err = db.QueryContext(ctx,
			`SELECT item_type, COUNT(1), COALESCE(MAX(dims), 0) FROM noosphere_embeddings GROUP BY item_type`,
		)
	}
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var itemType string
			var cnt, dims int
			if scanErr := rows.Scan(&itemType, &cnt, &dims); scanErr == nil {
				status.ByType[itemType] = cnt
				status.IndexedTotal += cnt
				if dims > status.Dims {
					status.Dims = dims
				}
			}
		}
	}
	return status
}

// ReindexEmbeddings computes and persists vectors for all eligible L1 + L2 Noosphere items
// (optionally scoped to one Realm). Respects EvaluateEmbeddingChannelSafety and content_hash
// deduplication (unless force=true). Never fails writes when embedding is unconfigured/offline.
func (r *Repository) ReindexEmbeddings(ctx context.Context, force bool, realmRef string) (EmbeddingReindexResult, error) {
	if r == nil || r.store == nil || r.store.DB() == nil {
		return EmbeddingReindexResult{OK: true, Status: r.GetEmbeddingIndexStatus(ctx)}, nil
	}
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return EmbeddingReindexResult{}, err
	}
	if err := r.ensureSQLMigrated(ctx); err != nil {
		return EmbeddingReindexResult{}, err
	}

	if r.embedder != nil {
		r.embedder.mu.Lock()
		r.embedder.reindexing = true
		r.embedder.mu.Unlock()
		defer func() {
			r.embedder.mu.Lock()
			r.embedder.reindexing = false
			r.embedder.mu.Unlock()
		}()
	}

	embCfg, embOK := aiprovider.ResolveEmbedding(ctx, r.store)
	if !embOK {
		status := r.GetEmbeddingIndexStatus(ctx)
		return EmbeddingReindexResult{
			OK:      true,
			Indexed: 0,
			Skipped: status.ExpectedTotal,
			Failed:  0,
			Model:   "",
			Dims:    0,
			Status:  status,
		}, nil
	}

	realmID := r.ResolveRealmID(ctx, realmRef)
	realmMap := r.loadRealmMap(ctx)
	existingHashes := map[embedQueueKey]string{}
	if !force {
		existingHashes = loadExistingEmbeddingHashes(ctx, r.store.DB(), embCfg.Model)
	}

	candidates := make([]embedWorkItem, 0, 128)
	if entities, err := r.ListEntities(ctx, realmID); err == nil {
		for _, e := range entities {
			if e.Status == "archived" {
				continue
			}
			txt := buildEntityEmbedText(e)
			candidates = append(candidates, embedWorkItem{
				itemType:    "entity",
				itemID:      e.ID,
				realmID:     e.RealmID,
				projectKey:  e.LinkedProject,
				text:        txt,
				contentHash: embedContentHash(embCfg.Model, txt),
			})
		}
	}
	if memories, err := r.ListMemories(ctx, realmID, 0); err == nil {
		for _, m := range memories {
			if isSupersededMemory(m) {
				continue
			}
			txt := buildMemoryEmbedText(m)
			candidates = append(candidates, embedWorkItem{
				itemType:    "memory",
				itemID:      m.ID,
				realmID:     m.RealmID,
				text:        txt,
				contentHash: embedContentHash(embCfg.Model, txt),
			})
		}
	}
	if principles, err := r.ListPrinciples(ctx, realmID, true); err == nil {
		for _, p := range principles {
			if !p.Active {
				continue
			}
			txt := buildPrincipleEmbedText(p)
			candidates = append(candidates, embedWorkItem{
				itemType:    "principle",
				itemID:      p.ID,
				realmID:     p.RealmID,
				text:        txt,
				contentHash: embedContentHash(embCfg.Model, txt),
			})
		}
	}
	if knowledge, err := sqlListKnowledge(ctx, r.store.DB(), KnowledgeFilter{RealmID: realmID, Status: "all", Limit: 0}); err == nil {
		for _, k := range knowledge {
			if k.Status == "superseded" {
				continue
			}
			txt := buildKnowledgeEmbedText(k)
			candidates = append(candidates, embedWorkItem{
				itemType:    "knowledge",
				itemID:      k.ID,
				realmID:     k.RealmID,
				projectKey:  k.ProjectKey,
				text:        txt,
				contentHash: embedContentHash(embCfg.Model, txt),
			})
		}
	}

	res := EmbeddingReindexResult{
		OK:    true,
		Model: embCfg.Model,
	}
	toEmbed := make([]embedWorkItem, 0, len(candidates))
	for _, item := range candidates {
		realmPtr := realmMap[item.realmID]
		safety := EvaluateEmbeddingChannelSafety(ctx, r.store, realmPtr, item.text, embCfg)
		if safety.RequiresGuard && !safety.SafeForSensitive {
			res.Skipped++
			continue
		}
		if !force && existingHashes[embedQueueKey{itemType: item.itemType, itemID: item.itemID}] == item.contentHash {
			res.Skipped++
			continue
		}
		toEmbed = append(toEmbed, item)
	}

	var lastErr error
	for start := 0; start < len(toEmbed); start += llmcompat.DefaultEmbeddingBatchSize {
		end := start + llmcompat.DefaultEmbeddingBatchSize
		if end > len(toEmbed) {
			end = len(toEmbed)
		}
		batch := toEmbed[start:end]
		n, dims, err := r.embedAndPersistBatch(ctx, embCfg, batch)
		if err != nil {
			res.Failed += len(batch)
			lastErr = err
			continue
		}
		res.Indexed += n
		if dims > res.Dims {
			res.Dims = dims
		}
	}
	if r.embedder != nil {
		r.embedder.setLastError(lastErr)
	}
	res.Status = r.GetEmbeddingIndexStatus(ctx)
	if res.Dims == 0 {
		res.Dims = res.Status.Dims
	}
	return res, nil
}

// queryEmbeddingVector computes the L2-normalized query vector for hybrid recall with a strict
// 2.5s timeout and sensitive-realm channel guard. Returns ok=false on any skip, block, or failure.
func (r *Repository) queryEmbeddingVector(ctx context.Context, targetRealm *Realm, query string) ([]float32, aiprovider.ResolvedModel, ChannelSafety, bool) {
	if r == nil || r.store == nil || strings.TrimSpace(query) == "" {
		return nil, aiprovider.ResolvedModel{}, ChannelSafety{Channel: "local_only", SafeForSensitive: true}, false
	}
	embCfg, embOK := aiprovider.ResolveEmbedding(ctx, r.store)
	if !embOK {
		return nil, aiprovider.ResolvedModel{}, ChannelSafety{Channel: "local_only", SafeForSensitive: true}, false
	}
	safety := EvaluateEmbeddingChannelSafety(ctx, r.store, targetRealm, query, embCfg)
	if safety.RequiresGuard && !safety.SafeForSensitive {
		return nil, embCfg, safety, false
	}
	// Skip network call if no vectors exist yet for this model.
	if db := r.store.DB(); db != nil {
		var cnt int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(1) FROM noosphere_embeddings WHERE model = ?`, embCfg.Model).Scan(&cnt); err != nil || cnt == 0 {
			return nil, embCfg, safety, false
		}
	}
	qCtx, cancel := context.WithTimeout(ctx, embedQueryTimeout)
	defer cancel()
	resp, err := llmcompat.CreateEmbeddings(qCtx, r.embeddingHTTPClient(), embCfg.ToEmbeddingRequest([]string{query}))
	if err != nil || len(resp.Vectors) != 1 || len(resp.Vectors[0]) == 0 {
		return nil, embCfg, safety, false
	}
	return resp.Vectors[0], embCfg, safety, true
}

func loadEmbeddingsForModel(ctx context.Context, q sqlExecer, model, realmID string, allowedTypes map[string]bool) ([]storedEmbeddingRow, error) {
	var (
		sb   strings.Builder
		args []any
	)
	sb.WriteString(`SELECT item_type, item_id, realm_id, project_key, dims, vector FROM noosphere_embeddings WHERE model = ?`)
	args = append(args, model)
	if realmID != "" {
		sb.WriteString(` AND (realm_id = ? OR realm_id = '')`)
		args = append(args, realmID)
	}
	rows, err := q.QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]storedEmbeddingRow, 0, 64)
	for rows.Next() {
		var (
			row storedEmbeddingRow
			raw []byte
		)
		if err := rows.Scan(&row.itemType, &row.itemID, &row.realmID, &row.projectKey, &row.dims, &raw); err != nil {
			return nil, err
		}
		if len(allowedTypes) > 0 && !allowedTypes[row.itemType] {
			continue
		}
		vec := llmcompat.DecodeVectorFloat32(raw)
		if len(vec) == 0 {
			continue
		}
		row.vector = vec
		out = append(out, row)
	}
	return out, rows.Err()
}
