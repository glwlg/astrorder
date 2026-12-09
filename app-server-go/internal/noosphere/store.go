package noosphere

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/officepersona"
	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/targetfs"
)

var (
	ErrNotFound     = errors.New("未找到对应识海记录")
	ErrInvalidInput = errors.New("参数不合法")
)

// SessionMessageReader optionally fetches recent session messages for richer shadow-learning assimilation.
type SessionMessageReader func(ctx context.Context, agentID, sessionID string, limit int) ([]map[string]any, error)

// Repository manages all native Noosphere state in Astrorder's local SQLite store.
type Repository struct {
	store      *store.Store
	now        func() time.Time
	msgReader  SessionMessageReader
	httpClient *http.Client
	resolver   *targetfs.Resolver
	dataDir    string
	mu         sync.Mutex
}

func NewRepository(st *store.Store, nowFn func() time.Time) *Repository {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Repository{
		store: st,
		now:   nowFn,
	}
}

func (r *Repository) SetMessageReader(fn SessionMessageReader) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.msgReader = fn
}

func (r *Repository) SetHTTPClient(client *http.Client) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.httpClient = client
}

func (r *Repository) getHTTPClient() *http.Client {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.httpClient
}

// SetWorkspaceRuntime configures the filesystem resolver and local Astrorder data directory
// used to automatically provision and rebuild per-Realm managed workspaces and AGENTS.md files.
func (r *Repository) SetWorkspaceRuntime(resolver *targetfs.Resolver, dataDir string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resolver = resolver
	r.dataDir = strings.TrimSpace(dataDir)
}

func (r *Repository) workspaceRuntime() (*targetfs.Resolver, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.resolver, r.dataDir
}

func (r *Repository) nowRFC3339() string {
	return r.now().UTC().Format(time.RFC3339)
}

func randomID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func cleanStrings(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, s := range items {
		t := strings.TrimSpace(s)
		if t == "" {
			continue
		}
		k := strings.ToLower(t)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, t)
	}
	return out
}

func normalizeAccent(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "cobalt", "orange", "teal", "mustard", "indigo", "slate":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "cobalt"
	}
}

func normalizeIsolation(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), "shared") {
		return "shared"
	}
	return "strict"
}

func normalizeEntityKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "person", "org", "organization", "vendor", "subsidiary", "project", "system_project", "astrorder_project", "system", "k8s_cluster", "asset", "goal", "concept", "place", "habit":
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "organization", "vendor", "subsidiary":
			return "org"
		case "system_project", "astrorder_project":
			return "project"
		case "k8s_cluster":
			return "system"
		default:
			return strings.ToLower(strings.TrimSpace(raw))
		}
	default:
		if trimmed := strings.ToLower(strings.TrimSpace(raw)); trimmed != "" {
			return trimmed
		}
		return "concept"
	}
}

func normalizeEntityStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "active", "watch", "blocked", "done", "archived":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "active"
	}
}

func normalizeMemoryKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "decision", "event", "insight", "commitment", "preference", "milestone", "note":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "note"
	}
}

func normalizeImpact(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "high", "low":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "medium"
	}
}

func normalizePrincipleCategory(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "redline", "heuristic", "boundary", "voice", "value":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "heuristic"
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func loadJSONPref[T any](ctx context.Context, st *store.Store, key string) (T, bool, error) {
	var zero T
	if st == nil {
		return zero, false, nil
	}
	pref, err := st.GetPreference(ctx, key)
	if err != nil {
		return zero, false, err
	}
	if !pref.Exists || pref.Value == nil {
		return zero, false, nil
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return zero, false, nil
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		return zero, false, nil
	}
	return out, true, nil
}

func saveJSONPref(ctx context.Context, st *store.Store, key string, value any) error {
	if st == nil {
		return errors.New("store unavailable")
	}
	return st.SetPreference(ctx, key, value, true)
}

func (r *Repository) readJSON(ctx context.Context, key string, dst any) (bool, error) {
	if r == nil || r.store == nil {
		return false, nil
	}
	pref, err := r.store.GetPreference(ctx, key)
	if err != nil {
		return false, err
	}
	if !pref.Exists || pref.Value == nil {
		return false, nil
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return false, err
	}
	return true, nil
}

func (r *Repository) writeJSON(ctx context.Context, key string, value any) error {
	if r == nil || r.store == nil {
		return nil
	}
	return saveJSONPref(ctx, r.store, key, value)
}

// SaveMeta persists updated Noosphere telemetry metadata.
func (r *Repository) SaveMeta(ctx context.Context, meta Meta) error {
	return r.writeJSON(ctx, PrefMeta, meta)
}

// EnsureBootstrapped initializes default Realms and Identity once if not yet present.
func (r *Repository) EnsureBootstrapped(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ensureBootstrappedLocked(ctx)
}

func (r *Repository) ensureBootstrappedLocked(ctx context.Context) error {
	now := r.nowRFC3339()

	// 1. Identity
	if _, ok, err := loadJSONPref[Identity](ctx, r.store, PrefIdentity); err == nil && !ok {
		persona := officepersona.Load(ctx, r.store)
		ownerName := strings.TrimSpace(persona.DisplayName)
		if ownerName == "" {
			ownerName = "本尊"
		}
		taglineParts := make([]string, 0, 2)
		if persona.Department != "" {
			taglineParts = append(taglineParts, persona.Department)
		}
		if persona.Role != "" {
			taglineParts = append(taglineParts, persona.Role)
		}
		id := Identity{
			OwnerName:       ownerName,
			Tagline:         strings.Join(taglineParts, " · "),
			VoiceStyle:      officepersona.StyleDescription(persona.WritingStyle),
			PrimaryLanguage: "zh-CN",
			CreatedAt:       now,
			UpdatedAt:       now,
		}
		if err := saveJSONPref(ctx, r.store, PrefIdentity, id); err != nil {
			return err
		}
	}

	// 2. Default Realms (Work first, plus Personal Investment & Life to support whole-life expansion)
	if realms, ok, err := loadJSONPref[[]Realm](ctx, r.store, PrefRealms); err == nil && (!ok || len(realms) == 0) {
		defaults := []Realm{
			{
				ID:                "realm_work",
				Slug:              "work",
				Name:              "工作",
				Subtitle:          "事业、项目、组织协同与技术架构",
				Description:       "承载日常工作域的组织脉络、核心项目、关键决策、架构红线与跨会话上下文。",
				Accent:            "cobalt",
				Isolation:         "strict",
				ProjectTags:       []string{"公司"},
				AutoInjectCapsule: true,
				AutoAssimilate:    true,
				Sensitivity:       "normal",
				SortOrder:         1,
				CreatedAt:         now,
				UpdatedAt:         now,
			},
			{
				ID:                "realm_invest",
				Slug:              "invest",
				Name:              "个人投资",
				Subtitle:          "交易体系、AI 模拟盘与资产复盘",
				Description:       "独立沉淀个人投资策略、仓位风控原则、复盘记忆与 stock 项目实验洞察，与工作域严格隔离。",
				Accent:            "mustard",
				Isolation:         "strict",
				ProjectNames:      []string{"stock"},
				AutoInjectCapsule: true,
				AutoAssimilate:    true,
				Sensitivity:       "normal",
				SortOrder:         2,
				CreatedAt:         now,
				UpdatedAt:         now,
			},
			{
				ID:                "realm_life",
				Slug:              "life",
				Name:              "生活",
				Subtitle:          "家庭、健康、重要人际与生活记录",
				Description:       "记录生活节点、个人原则与长期目标，持续沉淀跨时间的个人档案。",
				Accent:            "teal",
				Isolation:         "strict",
				AutoInjectCapsule: false,
				AutoAssimilate:    false,
				Sensitivity:       "high",
				SortOrder:         3,
				CreatedAt:         now,
				UpdatedAt:         now,
			},
		}
		if err := saveJSONPref(ctx, r.store, PrefRealms, defaults); err != nil {
			return err
		}
	}
	return nil
}

// --- Identity & Meta ---

func (r *Repository) GetIdentity(ctx context.Context) (Identity, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ensureBootstrappedLocked(ctx); err != nil {
		return Identity{}, err
	}
	id, _, err := loadJSONPref[Identity](ctx, r.store, PrefIdentity)
	return id, err
}

func (r *Repository) SaveIdentity(ctx context.Context, incoming Identity) (Identity, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ensureBootstrappedLocked(ctx); err != nil {
		return Identity{}, err
	}
	cur, _, _ := loadJSONPref[Identity](ctx, r.store, PrefIdentity)
	now := r.nowRFC3339()
	if strings.TrimSpace(incoming.OwnerName) != "" {
		cur.OwnerName = strings.TrimSpace(incoming.OwnerName)
	}
	cur.Tagline = strings.TrimSpace(incoming.Tagline)
	cur.Bio = strings.TrimSpace(incoming.Bio)
	cur.VoiceStyle = strings.TrimSpace(incoming.VoiceStyle)
	cur.CoreValues = cleanStrings(incoming.CoreValues)
	if strings.TrimSpace(incoming.PrimaryLanguage) != "" {
		cur.PrimaryLanguage = strings.TrimSpace(incoming.PrimaryLanguage)
	}
	if cur.CreatedAt == "" {
		cur.CreatedAt = now
	}
	cur.UpdatedAt = now
	if err := saveJSONPref(ctx, r.store, PrefIdentity, cur); err != nil {
		return Identity{}, err
	}
	return cur, nil
}

func (r *Repository) GetMeta(ctx context.Context) (Meta, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, _, err := loadJSONPref[Meta](ctx, r.store, PrefMeta)
	return m, err
}

func (r *Repository) updateMetaLocked(ctx context.Context, fn func(*Meta)) error {
	m, _, err := loadJSONPref[Meta](ctx, r.store, PrefMeta)
	if err != nil {
		return err
	}
	fn(&m)
	return saveJSONPref(ctx, r.store, PrefMeta, m)
}

// --- Realms ---

func (r *Repository) ListRealms(ctx context.Context) ([]Realm, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ensureBootstrappedLocked(ctx); err != nil {
		return nil, err
	}
	list, _, err := loadJSONPref[[]Realm](ctx, r.store, PrefRealms)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].SortOrder != list[j].SortOrder {
			return list[i].SortOrder < list[j].SortOrder
		}
		return list[i].CreatedAt < list[j].CreatedAt
	})
	return list, nil
}

func (r *Repository) UpsertRealm(ctx context.Context, in Realm) (Realm, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ensureBootstrappedLocked(ctx); err != nil {
		return Realm{}, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Realm{}, fmt.Errorf("%w: realm name is required", ErrInvalidInput)
	}
	list, _, err := loadJSONPref[[]Realm](ctx, r.store, PrefRealms)
	if err != nil {
		return Realm{}, err
	}
	now := r.nowRFC3339()
	in.Name = name
	in.Subtitle = strings.TrimSpace(in.Subtitle)
	in.Description = strings.TrimSpace(in.Description)
	in.Accent = normalizeAccent(in.Accent)
	in.Isolation = normalizeIsolation(in.Isolation)
	in.ProjectTags = cleanStrings(in.ProjectTags)
	in.ProjectNames = cleanStrings(in.ProjectNames)
	if strings.TrimSpace(in.Sensitivity) == "" {
		in.Sensitivity = "normal"
	}

	idx := -1
	for i := range list {
		if (in.ID != "" && list[i].ID == in.ID) || (in.Slug != "" && strings.EqualFold(list[i].Slug, in.Slug)) {
			idx = i
			break
		}
	}
	if idx >= 0 {
		existing := list[idx]
		in.ID = existing.ID
		if in.Slug == "" {
			in.Slug = existing.Slug
		}
		if in.SortOrder == 0 {
			in.SortOrder = existing.SortOrder
		}
		if strings.TrimSpace(in.ManagedWorkspace) == "" {
			in.ManagedWorkspace = existing.ManagedWorkspace
		}
		if strings.TrimSpace(in.ManagedConnectionID) == "" {
			in.ManagedConnectionID = existing.ManagedConnectionID
		}
		in.CreatedAt = existing.CreatedAt
		in.UpdatedAt = now
		list[idx] = in
	} else {
		if in.ID == "" {
			in.ID = randomID("realm")
		}
		if in.Slug == "" {
			in.Slug = strings.TrimPrefix(in.ID, "realm_")
		}
		if in.SortOrder == 0 {
			in.SortOrder = len(list) + 1
		}
		in.CreatedAt = now
		in.UpdatedAt = now
		list = append(list, in)
	}
	if err := saveJSONPref(ctx, r.store, PrefRealms, list); err != nil {
		return Realm{}, err
	}
	return in, nil
}

func (r *Repository) ResolveRealmID(ctx context.Context, realmRef string) string {
	ref := strings.TrimSpace(realmRef)
	if ref == "" || strings.EqualFold(ref, "all") || strings.EqualFold(ref, "panoramic") {
		return ""
	}
	realms, err := r.ListRealms(ctx)
	if err != nil {
		return ref
	}
	for _, rm := range realms {
		if rm.ID == ref || strings.EqualFold(rm.Slug, ref) || strings.EqualFold(rm.Name, ref) {
			return rm.ID
		}
	}
	return ref
}

// --- Entities ---

func (r *Repository) ListEntities(ctx context.Context, realmID string) ([]Entity, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	list, _, err := loadJSONPref[[]Entity](ctx, r.store, PrefEntities)
	if err != nil {
		return nil, err
	}
	out := make([]Entity, 0, len(list))
	for _, e := range list {
		if realmID != "" && e.RealmID != realmID {
			continue
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].IsSelf != out[j].IsSelf {
			return out[i].IsSelf
		}
		if out[i].Importance != out[j].Importance {
			return out[i].Importance > out[j].Importance
		}
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	return out, nil
}

func (r *Repository) UpsertEntity(ctx context.Context, in Entity) (Entity, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.upsertEntityLocked(ctx, in)
}

func (r *Repository) upsertEntityLocked(ctx context.Context, in Entity) (Entity, error) {
	if err := r.ensureBootstrappedLocked(ctx); err != nil {
		return Entity{}, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Entity{}, fmt.Errorf("%w: entity name is required", ErrInvalidInput)
	}
	if strings.TrimSpace(in.RealmID) == "" {
		in.RealmID = "realm_work"
	}
	list, _, err := loadJSONPref[[]Entity](ctx, r.store, PrefEntities)
	if err != nil {
		return Entity{}, err
	}
	now := r.nowRFC3339()
	in.Name = name
	in.Kind = normalizeEntityKind(in.Kind)
	in.Status = normalizeEntityStatus(in.Status)
	if in.Importance <= 0 {
		in.Importance = 3
	}
	in.Importance = clampInt(in.Importance, 1, 5)
	in.Summary = strings.TrimSpace(in.Summary)
	in.Aliases = cleanStrings(in.Aliases)
	in.Tags = cleanStrings(in.Tags)
	replacePaths := in.ReplaceLinkedPaths
	replaceAttrs := in.ReplaceAttributes
	in.ReplaceLinkedPaths = false
	in.ReplaceAttributes = false
	in.LinkedProject = strings.TrimSpace(in.LinkedProject)
	in.LinkedSessionKeys = cleanStrings(in.LinkedSessionKeys)
	in.LinkedPaths = cleanStrings(in.LinkedPaths)
	in.SourceRef = strings.TrimSpace(in.SourceRef)

	idx := -1
	for i := range list {
		if in.ID != "" && list[i].ID == in.ID {
			idx = i
			break
		}
		if in.SourceRef != "" && list[i].RealmID == in.RealmID && list[i].SourceRef == in.SourceRef {
			idx = i
			break
		}
		if in.ID == "" && list[i].RealmID == in.RealmID && strings.EqualFold(list[i].Name, in.Name) && list[i].Kind == in.Kind {
			idx = i
			break
		}
	}
	if idx >= 0 {
		existing := list[idx]
		in.ID = existing.ID
		if in.CreatedAt == "" {
			in.CreatedAt = existing.CreatedAt
		}
		if in.FirstSeenAt == "" {
			in.FirstSeenAt = existing.FirstSeenAt
		}
		if in.SourceRef == "" {
			in.SourceRef = existing.SourceRef
		}
		if in.Summary == "" {
			in.Summary = existing.Summary
		}
		if !replaceAttrs && len(existing.Attributes) > 0 {
			if len(in.Attributes) == 0 {
				in.Attributes = existing.Attributes
			} else {
				merged := make(map[string]any, len(existing.Attributes)+len(in.Attributes))
				for k, v := range existing.Attributes {
					merged[k] = v
				}
				for k, v := range in.Attributes {
					if v == nil {
						delete(merged, k)
					} else {
						merged[k] = v
					}
				}
				in.Attributes = merged
			}
		}
		in.Aliases = cleanStrings(append(existing.Aliases, in.Aliases...))
		in.Tags = cleanStrings(append(existing.Tags, in.Tags...))
		in.LinkedSessionKeys = cleanStrings(append(existing.LinkedSessionKeys, in.LinkedSessionKeys...))
		if !replacePaths {
			in.LinkedPaths = cleanStrings(append(existing.LinkedPaths, in.LinkedPaths...))
		}
		if in.LinkedProject == "" {
			in.LinkedProject = existing.LinkedProject
		}
		in.LastActiveAt = now
		in.UpdatedAt = now
		list[idx] = in
	} else {
		if in.ID == "" {
			in.ID = randomID("ent")
		}
		if in.FirstSeenAt == "" {
			in.FirstSeenAt = now
		}
		if in.LastActiveAt == "" {
			in.LastActiveAt = now
		}
		in.CreatedAt = now
		in.UpdatedAt = now
		list = append(list, in)
		if len(list) > maxEntities {
			list = list[len(list)-maxEntities:]
		}
	}
	if err := saveJSONPref(ctx, r.store, PrefEntities, list); err != nil {
		return Entity{}, err
	}
	return in, nil
}

func (r *Repository) DeleteEntity(ctx context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("%w: id is required", ErrInvalidInput)
	}
	list, _, err := loadJSONPref[[]Entity](ctx, r.store, PrefEntities)
	if err != nil {
		return err
	}
	found := false
	next := make([]Entity, 0, len(list))
	for _, e := range list {
		if e.ID == id {
			found = true
			continue
		}
		next = append(next, e)
	}
	if !found {
		return ErrNotFound
	}
	if err := saveJSONPref(ctx, r.store, PrefEntities, next); err != nil {
		return err
	}
	// Clean dangling relations referencing the deleted entity.
	rels, _, _ := loadJSONPref[[]Relation](ctx, r.store, PrefRelations)
	cleanRels := make([]Relation, 0, len(rels))
	for _, rel := range rels {
		if rel.FromID == id || rel.ToID == id {
			continue
		}
		cleanRels = append(cleanRels, rel)
	}
	_ = saveJSONPref(ctx, r.store, PrefRelations, cleanRels)
	return nil
}

// GetEntityDetail fetches one entity by ID, source_ref, exact name, or alias along with its
// 1-hop enriched relations and linked episodic memories (compact alternative to full overview).
func (r *Repository) GetEntityDetail(ctx context.Context, realmRef, query string) (EntityDetailResponse, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return EntityDetailResponse{}, err
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return EntityDetailResponse{}, fmt.Errorf("%w: id, ref, or name is required", ErrInvalidInput)
	}
	realmID := r.ResolveRealmID(ctx, realmRef)
	entities, err := r.ListEntities(ctx, realmID)
	if err != nil {
		return EntityDetailResponse{}, err
	}
	qLower := strings.ToLower(q)
	var target *Entity
	for i := range entities {
		if entities[i].ID == q || (entities[i].SourceRef != "" && strings.EqualFold(entities[i].SourceRef, q)) {
			cp := entities[i]
			target = &cp
			break
		}
	}
	if target == nil {
		for i := range entities {
			if strings.EqualFold(entities[i].Name, q) {
				cp := entities[i]
				target = &cp
				break
			}
			for _, al := range entities[i].Aliases {
				if strings.EqualFold(strings.TrimSpace(al), q) {
					cp := entities[i]
					target = &cp
					break
				}
			}
			if target != nil {
				break
			}
		}
	}
	if target == nil {
		for i := range entities {
			if strings.Contains(strings.ToLower(entities[i].Name), qLower) {
				cp := entities[i]
				target = &cp
				break
			}
		}
	}
	if target == nil {
		return EntityDetailResponse{}, fmt.Errorf("%w: entity %q not found", ErrNotFound, q)
	}

	entByID := make(map[string]Entity, len(entities))
	for _, e := range entities {
		entByID[e.ID] = e
	}
	relations, _ := r.ListRelations(ctx, target.RealmID)
	relOut := make([]EntityDetailRelation, 0, 8)
	for _, rel := range relations {
		if rel.FromID == target.ID {
			other := entByID[rel.ToID]
			relOut = append(relOut, EntityDetailRelation{
				Relation:  rel,
				Direction: "outgoing",
				OtherID:   rel.ToID,
				OtherName: fallbackString(other.Name, rel.ToID),
				OtherKind: other.Kind,
				OtherRef:  other.SourceRef,
			})
		} else if rel.ToID == target.ID {
			other := entByID[rel.FromID]
			relOut = append(relOut, EntityDetailRelation{
				Relation:  rel,
				Direction: "incoming",
				OtherID:   rel.FromID,
				OtherName: fallbackString(other.Name, rel.FromID),
				OtherKind: other.Kind,
				OtherRef:  other.SourceRef,
			})
		}
	}

	allMems, _ := r.ListMemories(ctx, target.RealmID, 200)
	memOut := make([]Memory, 0, 12)
	for _, m := range allMems {
		matched := false
		for _, eid := range m.EntityIDs {
			if eid == target.ID {
				matched = true
				break
			}
		}
		if !matched && strings.Contains(strings.ToLower(m.Title+" "+m.Content), strings.ToLower(target.Name)) {
			matched = true
		}
		if matched {
			memOut = append(memOut, m)
			if len(memOut) >= 25 {
				break
			}
		}
	}
	return EntityDetailResponse{
		OK:        true,
		Entity:    *target,
		Relations: relOut,
		Memories:  memOut,
	}, nil
}

// --- Relations ---

func (r *Repository) ListRelations(ctx context.Context, realmID string) ([]Relation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	list, _, err := loadJSONPref[[]Relation](ctx, r.store, PrefRelations)
	if err != nil {
		return nil, err
	}
	out := make([]Relation, 0, len(list))
	for _, rel := range list {
		if realmID != "" && rel.RealmID != realmID {
			continue
		}
		out = append(out, rel)
	}
	return out, nil
}

func (r *Repository) UpsertRelation(ctx context.Context, in Relation) (Relation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.upsertRelationLocked(ctx, in)
}

func (r *Repository) upsertRelationLocked(ctx context.Context, in Relation) (Relation, error) {
	in.FromID = strings.TrimSpace(in.FromID)
	in.ToID = strings.TrimSpace(in.ToID)
	in.Rel = strings.TrimSpace(in.Rel)
	if in.FromID == "" || in.ToID == "" || in.Rel == "" {
		return Relation{}, fmt.Errorf("%w: from_id, to_id and rel are required", ErrInvalidInput)
	}
	if in.FromID == in.ToID {
		return Relation{}, fmt.Errorf("%w: self-loop relation is not allowed", ErrInvalidInput)
	}
	if strings.TrimSpace(in.RealmID) == "" {
		in.RealmID = "realm_work"
	}
	if in.Weight <= 0 {
		in.Weight = 3
	}
	in.Weight = clampInt(in.Weight, 1, 5)
	in.Label = strings.TrimSpace(in.Label)
	in.Note = strings.TrimSpace(in.Note)
	in.Since = strings.TrimSpace(in.Since)
	in.Until = strings.TrimSpace(in.Until)
	in.SourceRef = strings.TrimSpace(in.SourceRef)

	list, _, err := loadJSONPref[[]Relation](ctx, r.store, PrefRelations)
	if err != nil {
		return Relation{}, err
	}
	now := r.nowRFC3339()
	idx := -1
	for i := range list {
		if in.ID != "" && list[i].ID == in.ID {
			idx = i
			break
		}
		if in.SourceRef != "" && list[i].RealmID == in.RealmID && list[i].SourceRef == in.SourceRef {
			idx = i
			break
		}
		if list[i].RealmID == in.RealmID && list[i].FromID == in.FromID && list[i].ToID == in.ToID && list[i].Rel == in.Rel {
			idx = i
			break
		}
	}
	if idx >= 0 {
		existing := list[idx]
		in.ID = existing.ID
		in.CreatedAt = existing.CreatedAt
		if in.Note == "" {
			in.Note = existing.Note
		}
		if in.Label == "" {
			in.Label = existing.Label
		}
		in.UpdatedAt = now
		list[idx] = in
	} else {
		if in.ID == "" {
			in.ID = randomID("rel")
		}
		in.CreatedAt = now
		in.UpdatedAt = now
		list = append(list, in)
		if len(list) > maxRelations {
			list = list[len(list)-maxRelations:]
		}
	}
	if err := saveJSONPref(ctx, r.store, PrefRelations, list); err != nil {
		return Relation{}, err
	}
	return in, nil
}

func (r *Repository) DeleteRelation(ctx context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	id = strings.TrimSpace(id)
	list, _, err := loadJSONPref[[]Relation](ctx, r.store, PrefRelations)
	if err != nil {
		return err
	}
	found := false
	next := make([]Relation, 0, len(list))
	for _, rel := range list {
		if rel.ID == id {
			found = true
			continue
		}
		next = append(next, rel)
	}
	if !found {
		return ErrNotFound
	}
	return saveJSONPref(ctx, r.store, PrefRelations, next)
}

// --- Memories (Chronicle) ---

func (r *Repository) ListMemories(ctx context.Context, realmID string, limit int) ([]Memory, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	list, _, err := loadJSONPref[[]Memory](ctx, r.store, PrefMemories)
	if err != nil {
		return nil, err
	}
	out := make([]Memory, 0, len(list))
	for _, m := range list {
		if realmID != "" && m.RealmID != realmID {
			continue
		}
		out = append(out, m)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		if out[i].OccurredAt != out[j].OccurredAt {
			return out[i].OccurredAt > out[j].OccurredAt
		}
		return out[i].CreatedAt > out[j].CreatedAt
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (r *Repository) AddMemory(ctx context.Context, in Memory) (Memory, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.addMemoryLocked(ctx, in)
}

func normalizeScheduledDate(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	for _, layout := range []string{
		"2006-01-02",
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006/01/02",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format("2006-01-02")
		}
	}
	if len(s) >= 10 {
		cand := strings.ReplaceAll(s[:10], "/", "-")
		if t, err := time.Parse("2006-01-02", cand); err == nil {
			return t.Format("2006-01-02")
		}
	}
	return ""
}

// realmDomainKind classifies a Realm into canonical domain personas: "work", "invest", "life", or "custom".
func realmDomainKind(realm *Realm, realmID string) string {
	id := strings.ToLower(strings.TrimSpace(realmID))
	slug := ""
	if realm != nil {
		if id == "" {
			id = strings.ToLower(strings.TrimSpace(realm.ID))
		}
		slug = strings.ToLower(strings.TrimSpace(realm.Slug))
	}
	switch {
	case id == "realm_work" || slug == "work":
		return "work"
	case id == "realm_invest" || slug == "invest":
		return "invest"
	case id == "realm_life" || slug == "life":
		return "life"
	case id == "":
		return "work"
	default:
		return "custom"
	}
}

func (r *Repository) addMemoryLocked(ctx context.Context, in Memory) (Memory, error) {
	in.Title = strings.TrimSpace(in.Title)
	in.Content = strings.TrimSpace(in.Content)
	if in.Title == "" && in.Content == "" {
		return Memory{}, fmt.Errorf("%w: title or content is required", ErrInvalidInput)
	}
	if in.Title == "" {
		runes := []rune(in.Content)
		if len(runes) > 42 {
			in.Title = string(runes[:42]) + "…"
		} else {
			in.Title = in.Content
		}
	}
	if strings.TrimSpace(in.RealmID) == "" {
		in.RealmID = "realm_work"
	}
	now := r.nowRFC3339()
	in.Kind = normalizeMemoryKind(in.Kind)
	in.Impact = normalizeImpact(in.Impact)
	rawOccurred := strings.TrimSpace(in.OccurredAt)
	if rawOccurred == "" {
		in.OccurredAt = now
	} else {
		in.OccurredAt = rawOccurred
	}
	in.ScheduledDate = normalizeScheduledDate(in.ScheduledDate)
	in.TimeRange = strings.TrimSpace(in.TimeRange)
	if in.Kind == "event" && in.ScheduledDate == "" && rawOccurred != "" {
		if norm := normalizeScheduledDate(rawOccurred); norm != "" {
			in.ScheduledDate = norm
		}
	}
	in.EntityIDs = cleanStrings(in.EntityIDs)
	in.Tags = cleanStrings(in.Tags)
	in.SourceRef = strings.TrimSpace(in.SourceRef)
	in.SupersedesID = strings.TrimSpace(in.SupersedesID)
	in.SupersededReason = strings.TrimSpace(in.SupersededReason)
	explicitStatus := strings.ToLower(strings.TrimSpace(in.Status))

	list, _, err := loadJSONPref[[]Memory](ctx, r.store, PrefMemories)
	if err != nil {
		return Memory{}, err
	}
	idx := -1
	for i := range list {
		if in.ID != "" && list[i].ID == in.ID {
			idx = i
			break
		}
		if in.SourceRef != "" && list[i].RealmID == in.RealmID && list[i].SourceRef == in.SourceRef {
			idx = i
			break
		}
	}
	if idx >= 0 {
		existing := list[idx]
		in.ID = existing.ID
		in.CreatedAt = existing.CreatedAt
		in.UpdatedAt = now
		in.EntityIDs = cleanStrings(append(existing.EntityIDs, in.EntityIDs...))
		in.Tags = cleanStrings(append(existing.Tags, in.Tags...))
		if explicitStatus != "" {
			in.Status = normalizeMemoryStatus(explicitStatus)
		} else if existing.Status != "" {
			in.Status = existing.Status
		} else {
			in.Status = "active"
		}
		if in.SupersedesID == "" {
			in.SupersedesID = existing.SupersedesID
		}
		if in.SupersededByID == "" {
			in.SupersededByID = existing.SupersededByID
		}
		if in.SupersededReason == "" {
			in.SupersededReason = existing.SupersededReason
		}
		if in.SourceRef == "" {
			in.SourceRef = existing.SourceRef
		}
		if in.Provenance == (Provenance{}) {
			in.Provenance = existing.Provenance
		}
		if in.ScheduledDate == "" {
			in.ScheduledDate = existing.ScheduledDate
		}
		if in.TimeRange == "" {
			in.TimeRange = existing.TimeRange
		}
		list[idx] = in
	} else {
		if in.ID == "" {
			in.ID = randomID("mem")
		}
		in.Status = normalizeMemoryStatus(explicitStatus)
		in.CreatedAt = now
		in.UpdatedAt = now
		list = append([]Memory{in}, list...)
		if len(list) > maxMemories {
			list = list[:maxMemories]
		}
	}

	if in.SupersedesID != "" {
		want := in.SupersedesID
		for i := range list {
			if list[i].ID == in.ID {
				continue
			}
			if list[i].ID == want || (list[i].SourceRef != "" && list[i].RealmID == in.RealmID && strings.EqualFold(list[i].SourceRef, want)) {
				list[i].Status = "superseded"
				list[i].SupersededByID = in.ID
				list[i].Pinned = false
				if in.SupersededReason != "" {
					list[i].SupersededReason = in.SupersededReason
				} else if list[i].SupersededReason == "" {
					list[i].SupersededReason = "已由新记忆纠偏替代"
				}
				list[i].UpdatedAt = now
				in.SupersedesID = list[i].ID
				for j := range list {
					if list[j].ID == in.ID {
						list[j].SupersedesID = in.SupersedesID
						break
					}
				}
				break
			}
		}
	}

	if err := saveJSONPref(ctx, r.store, PrefMemories, list); err != nil {
		return Memory{}, err
	}
	return in, nil
}

// UpdateMemory cleanly updates an existing Chronicle memory by ID, preserving CreatedAt,
// Provenance, and SourceRef while applying edits to title, content, kind, impact, pinned,
// tags, entity_ids, scheduled_date, time_range, time_blocking, and realm_id.
func (r *Repository) UpdateMemory(ctx context.Context, in Memory) (Memory, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id := strings.TrimSpace(in.ID)
	if id == "" {
		return r.addMemoryLocked(ctx, in)
	}
	list, _, err := loadJSONPref[[]Memory](ctx, r.store, PrefMemories)
	if err != nil {
		return Memory{}, err
	}
	idx := -1
	for i := range list {
		if list[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return Memory{}, ErrNotFound
	}
	existing := list[idx]
	now := r.nowRFC3339()

	if t := strings.TrimSpace(in.Title); t != "" {
		existing.Title = t
	}
	if c := strings.TrimSpace(in.Content); c != "" {
		existing.Content = c
	}
	if k := strings.TrimSpace(in.Kind); k != "" {
		existing.Kind = normalizeMemoryKind(k)
	}
	if imp := strings.TrimSpace(in.Impact); imp != "" {
		existing.Impact = normalizeImpact(imp)
	}
	if st := strings.TrimSpace(in.Status); st != "" {
		existing.Status = normalizeMemoryStatus(st)
	}
	if rm := strings.TrimSpace(in.RealmID); rm != "" {
		existing.RealmID = rm
	}
	if occ := strings.TrimSpace(in.OccurredAt); occ != "" {
		existing.OccurredAt = occ
	}
	if in.Tags != nil {
		existing.Tags = cleanStrings(in.Tags)
	}
	if in.EntityIDs != nil {
		existing.EntityIDs = cleanStrings(in.EntityIDs)
	}
	existing.Pinned = in.Pinned
	existing.TimeBlocking = in.TimeBlocking
	existing.ScheduledDate = normalizeScheduledDate(in.ScheduledDate)
	existing.TimeRange = strings.TrimSpace(in.TimeRange)
	if existing.Kind == "event" && existing.ScheduledDate == "" && strings.TrimSpace(in.OccurredAt) != "" {
		if norm := normalizeScheduledDate(in.OccurredAt); norm != "" {
			existing.ScheduledDate = norm
		}
	}
	existing.UpdatedAt = now
	list[idx] = existing
	if err := saveJSONPref(ctx, r.store, PrefMemories, list); err != nil {
		return Memory{}, err
	}
	return existing, nil
}

// PatchMemory updates only the fields present in a PUT/PATCH JSON payload while preserving
// CreatedAt and all omitted fields (and still allowing explicit false / empty-string clears).
func (r *Repository) PatchMemory(ctx context.Context, id string, patch map[string]any) (Memory, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id = strings.TrimSpace(id)
	if id == "" {
		return Memory{}, fmt.Errorf("%w: id is required", ErrInvalidInput)
	}
	list, _, err := loadJSONPref[[]Memory](ctx, r.store, PrefMemories)
	if err != nil {
		return Memory{}, err
	}
	idx := -1
	for i := range list {
		if list[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return Memory{}, ErrNotFound
	}
	existing := list[idx]
	if raw, ok := patch["title"]; ok {
		if s, ok := raw.(string); ok {
			existing.Title = strings.TrimSpace(s)
		}
	}
	if raw, ok := patch["content"]; ok {
		if s, ok := raw.(string); ok {
			existing.Content = strings.TrimSpace(s)
		}
	}
	if existing.Title == "" && existing.Content == "" {
		return Memory{}, fmt.Errorf("%w: title or content is required", ErrInvalidInput)
	}
	if raw, ok := patch["kind"]; ok {
		if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
			existing.Kind = normalizeMemoryKind(s)
		}
	}
	if raw, ok := patch["impact"]; ok {
		if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
			existing.Impact = normalizeImpact(s)
		}
	}
	if raw, ok := patch["status"]; ok {
		if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
			existing.Status = normalizeMemoryStatus(s)
		}
	}
	if raw, ok := patch["realm_id"]; ok {
		if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
			existing.RealmID = strings.TrimSpace(s)
		}
	}
	if raw, ok := patch["occurred_at"]; ok {
		if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
			existing.OccurredAt = strings.TrimSpace(s)
		}
	}
	if raw, ok := patch["pinned"]; ok {
		if b, ok := raw.(bool); ok {
			existing.Pinned = b
		}
	}
	if raw, ok := patch["time_blocking"]; ok {
		if b, ok := raw.(bool); ok {
			existing.TimeBlocking = b
		}
	}
	if raw, ok := patch["scheduled_date"]; ok {
		if s, ok := raw.(string); ok {
			existing.ScheduledDate = normalizeScheduledDate(s)
		} else if raw == nil {
			existing.ScheduledDate = ""
		}
	} else if existing.Kind == "event" && existing.ScheduledDate == "" {
		if rawOcc, hasOcc := patch["occurred_at"]; hasOcc {
			if s, ok := rawOcc.(string); ok && strings.TrimSpace(s) != "" {
				existing.ScheduledDate = normalizeScheduledDate(s)
			}
		}
	}
	if raw, ok := patch["time_range"]; ok {
		if s, ok := raw.(string); ok {
			existing.TimeRange = strings.TrimSpace(s)
		} else if raw == nil {
			existing.TimeRange = ""
		}
	}
	if _, ok := patch["tags"]; ok {
		existing.Tags = stringsFromMap(patch, "tags")
	}
	if _, ok := patch["entity_ids"]; ok {
		existing.EntityIDs = stringsFromMap(patch, "entity_ids")
	}
	existing.UpdatedAt = r.nowRFC3339()
	list[idx] = existing
	if err := saveJSONPref(ctx, r.store, PrefMemories, list); err != nil {
		return Memory{}, err
	}
	return existing, nil
}

func normalizeMemoryStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "superseded", "resolved":
		return strings.ToLower(strings.TrimSpace(s))
	default:
		return "active"
	}
}

func isSupersededMemory(m Memory) bool {
	return strings.EqualFold(strings.TrimSpace(m.Status), "superseded")
}

func (r *Repository) DeleteMemory(ctx context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	id = strings.TrimSpace(id)
	list, _, err := loadJSONPref[[]Memory](ctx, r.store, PrefMemories)
	if err != nil {
		return err
	}
	found := false
	next := make([]Memory, 0, len(list))
	for _, m := range list {
		if m.ID == id {
			found = true
			continue
		}
		next = append(next, m)
	}
	if !found {
		return ErrNotFound
	}
	return saveJSONPref(ctx, r.store, PrefMemories, next)
}

// --- Principles (Mind Codex) ---

func (r *Repository) ListPrinciples(ctx context.Context, realmID string, includeUniversal bool) ([]Principle, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	list, _, err := loadJSONPref[[]Principle](ctx, r.store, PrefPrinciples)
	if err != nil {
		return nil, err
	}
	out := make([]Principle, 0, len(list))
	for _, p := range list {
		if realmID != "" {
			if p.RealmID == "" && includeUniversal {
				out = append(out, p)
				continue
			}
			if p.RealmID != realmID {
				continue
			}
		}
		out = append(out, p)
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

func (r *Repository) UpsertPrinciple(ctx context.Context, in Principle) (Principle, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.upsertPrincipleLocked(ctx, in)
}

func (r *Repository) upsertPrincipleLocked(ctx context.Context, in Principle) (Principle, error) {
	in.Title = strings.TrimSpace(in.Title)
	in.Statement = strings.TrimSpace(in.Statement)
	if in.Title == "" && in.Statement == "" {
		return Principle{}, fmt.Errorf("%w: principle title or statement is required", ErrInvalidInput)
	}
	if in.Title == "" {
		runes := []rune(in.Statement)
		if len(runes) > 36 {
			in.Title = string(runes[:36]) + "…"
		} else {
			in.Title = in.Statement
		}
	}
	if in.Statement == "" {
		in.Statement = in.Title
	}
	in.RealmID = strings.TrimSpace(in.RealmID)
	in.Category = normalizePrincipleCategory(in.Category)
	in.Rationale = strings.TrimSpace(in.Rationale)
	if in.Confidence <= 0 {
		in.Confidence = 0.85
	}
	in.Confidence = clampFloat(in.Confidence, 0.1, 1.0)
	if in.EvidenceCount <= 0 {
		in.EvidenceCount = 1
	}
	in.EvidenceMemoryIDs = cleanStrings(in.EvidenceMemoryIDs)
	in.Tags = cleanStrings(in.Tags)
	in.SourceRef = strings.TrimSpace(in.SourceRef)

	list, _, err := loadJSONPref[[]Principle](ctx, r.store, PrefPrinciples)
	if err != nil {
		return Principle{}, err
	}
	now := r.nowRFC3339()
	idx := -1
	for i := range list {
		if in.ID != "" && list[i].ID == in.ID {
			idx = i
			break
		}
		if in.SourceRef != "" && list[i].RealmID == in.RealmID && list[i].SourceRef == in.SourceRef {
			idx = i
			break
		}
		if in.ID == "" && list[i].RealmID == in.RealmID && strings.EqualFold(list[i].Title, in.Title) {
			idx = i
			break
		}
	}
	if idx >= 0 {
		existing := list[idx]
		in.ID = existing.ID
		in.CreatedAt = existing.CreatedAt
		if in.EvidenceCount < existing.EvidenceCount {
			in.EvidenceCount = existing.EvidenceCount
		}
		in.EvidenceMemoryIDs = cleanStrings(append(existing.EvidenceMemoryIDs, in.EvidenceMemoryIDs...))
		in.Tags = cleanStrings(append(existing.Tags, in.Tags...))
		in.UpdatedAt = now
		list[idx] = in
	} else {
		if in.ID == "" {
			in.ID = randomID("pri")
		}
		in.CreatedAt = now
		in.UpdatedAt = now
		list = append(list, in)
		if len(list) > maxPrinciples {
			list = list[len(list)-maxPrinciples:]
		}
	}
	if err := saveJSONPref(ctx, r.store, PrefPrinciples, list); err != nil {
		return Principle{}, err
	}
	return in, nil
}

func (r *Repository) DeletePrinciple(ctx context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	id = strings.TrimSpace(id)
	list, _, err := loadJSONPref[[]Principle](ctx, r.store, PrefPrinciples)
	if err != nil {
		return err
	}
	found := false
	next := make([]Principle, 0, len(list))
	for _, p := range list {
		if p.ID == id {
			found = true
			continue
		}
		next = append(next, p)
	}
	if !found {
		return ErrNotFound
	}
	return saveJSONPref(ctx, r.store, PrefPrinciples, next)
}

// --- Proposals (Soul Proposal Inbox) ---

func (r *Repository) ListProposals(ctx context.Context, realmID, status string) ([]Proposal, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	list, _, err := loadJSONPref[[]Proposal](ctx, r.store, PrefProposals)
	if err != nil {
		return nil, err
	}
	status = strings.ToLower(strings.TrimSpace(status))
	out := make([]Proposal, 0, len(list))
	for _, p := range list {
		if realmID != "" && p.RealmID != realmID {
			continue
		}
		if status != "" && status != "all" && !strings.EqualFold(p.Status, status) {
			continue
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].Status == "pending") != (out[j].Status == "pending") {
			return out[i].Status == "pending"
		}
		return out[i].CreatedAt > out[j].CreatedAt
	})
	return out, nil
}

func (r *Repository) EnqueueProposal(ctx context.Context, in Proposal) (Proposal, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.enqueueProposalLocked(ctx, in)
}

func (r *Repository) enqueueProposalLocked(ctx context.Context, in Proposal) (Proposal, bool, error) {
	in.Title = strings.TrimSpace(in.Title)
	in.Summary = strings.TrimSpace(in.Summary)
	if in.Title == "" {
		return Proposal{}, false, fmt.Errorf("%w: proposal title is required", ErrInvalidInput)
	}
	if strings.TrimSpace(in.RealmID) == "" {
		in.RealmID = "realm_work"
	}
	in.DedupeKey = strings.TrimSpace(in.DedupeKey)
	list, _, err := loadJSONPref[[]Proposal](ctx, r.store, PrefProposals)
	if err != nil {
		return Proposal{}, false, err
	}
	if in.DedupeKey != "" {
		for _, existing := range list {
			if existing.DedupeKey == in.DedupeKey {
				return existing, false, nil
			}
		}
	}
	now := r.nowRFC3339()
	if in.ID == "" {
		in.ID = randomID("prop")
	}
	in.Status = "pending"
	if in.Confidence <= 0 {
		in.Confidence = 0.78
	}
	in.Confidence = clampFloat(in.Confidence, 0.1, 1.0)
	in.CreatedAt = now
	list = append([]Proposal{in}, list...)
	if len(list) > maxProposals {
		list = list[:maxProposals]
	}
	if err := saveJSONPref(ctx, r.store, PrefProposals, list); err != nil {
		return Proposal{}, false, err
	}
	return in, true, nil
}

// ResolveProposal accepts or dismisses a proposal, committing accepted items into the native Noosphere graph/codex/chronicle.
func (r *Repository) ResolveProposal(ctx context.Context, id, action string, overrides map[string]any) (Proposal, any, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id = strings.TrimSpace(id)
	action = strings.ToLower(strings.TrimSpace(action))
	if action != "accept" && action != "dismiss" {
		return Proposal{}, nil, fmt.Errorf("%w: action must be accept or dismiss", ErrInvalidInput)
	}
	list, _, err := loadJSONPref[[]Proposal](ctx, r.store, PrefProposals)
	if err != nil {
		return Proposal{}, nil, err
	}
	idx := -1
	for i := range list {
		if list[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return Proposal{}, nil, ErrNotFound
	}
	prop := list[idx]
	now := r.nowRFC3339()

	var committed any
	if action == "accept" {
		mergedPayload := map[string]any{}
		for k, v := range prop.Payload {
			mergedPayload[k] = v
		}
		for k, v := range overrides {
			mergedPayload[k] = v
		}
		switch prop.Kind {
		case "entity":
			ent := Entity{
				RealmID:   prop.RealmID,
				Kind:      stringFromMap(mergedPayload, "kind", "concept"),
				Name:      stringFromMap(mergedPayload, "name", prop.Title),
				Summary:   stringFromMap(mergedPayload, "summary", prop.Summary),
				Status:    stringFromMap(mergedPayload, "status", "active"),
				SourceRef: prop.DedupeKey,
			}
			if imp, ok := intFromMap(mergedPayload, "importance"); ok {
				ent.Importance = imp
			}
			if tags := stringsFromMap(mergedPayload, "tags"); len(tags) > 0 {
				ent.Tags = tags
			}
			saved, cErr := r.upsertEntityLocked(ctx, ent)
			if cErr != nil {
				return Proposal{}, nil, cErr
			}
			committed = saved
		case "principle":
			pri := Principle{
				RealmID:    stringFromMap(mergedPayload, "realm_id", prop.RealmID),
				Category:   stringFromMap(mergedPayload, "category", "heuristic"),
				Title:      stringFromMap(mergedPayload, "title", prop.Title),
				Statement:  stringFromMap(mergedPayload, "statement", prop.Summary),
				Rationale:  stringFromMap(mergedPayload, "rationale", prop.Provenance.Quote),
				Confidence: prop.Confidence,
				Active:     true,
				SourceRef:  prop.DedupeKey,
			}
			if tags := stringsFromMap(mergedPayload, "tags"); len(tags) > 0 {
				pri.Tags = tags
			}
			saved, cErr := r.upsertPrincipleLocked(ctx, pri)
			if cErr != nil {
				return Proposal{}, nil, cErr
			}
			committed = saved
		case "relation":
			rel := Relation{
				RealmID:   stringFromMap(mergedPayload, "realm_id", prop.RealmID),
				FromID:    stringFromMap(mergedPayload, "from_id", ""),
				ToID:      stringFromMap(mergedPayload, "to_id", ""),
				Rel:       stringFromMap(mergedPayload, "rel", "relates_to"),
				Label:     stringFromMap(mergedPayload, "label", "关联"),
				Note:      stringFromMap(mergedPayload, "note", prop.Summary),
				SourceRef: prop.DedupeKey,
			}
			if w, ok := intFromMap(mergedPayload, "weight"); ok && w > 0 {
				rel.Weight = w
			} else {
				rel.Weight = 3
			}
			saved, cErr := r.upsertRelationLocked(ctx, rel)
			if cErr != nil {
				return Proposal{}, nil, cErr
			}
			committed = saved
		case "project_binding":
			if err := r.ensureBootstrappedLocked(ctx); err != nil {
				return Proposal{}, nil, err
			}
			projectKey := stringFromMap(mergedPayload, "project_key", "")
			projectID := stringFromMap(mergedPayload, "project_id", "")
			projectName := stringFromMap(mergedPayload, "project_name", "")
			workspace := stringFromMap(mergedPayload, "workspace", "")
			tag := stringFromMap(mergedPayload, "tag", "")

			realms, _, rErr := loadJSONPref[[]Realm](ctx, r.store, PrefRealms)
			if rErr != nil {
				return Proposal{}, nil, rErr
			}
			realmIdx := -1
			for i := range realms {
				if realms[i].ID == prop.RealmID {
					realmIdx = i
					break
				}
			}
			if tag == "" && realmIdx >= 0 {
				tag = DefaultRealmProjectTag(realms[realmIdx])
			}
			tag = store.NormalizeProjectTag(tag)
			if tag == "" {
				return Proposal{}, nil, fmt.Errorf("%w: project_binding requires a tag", ErrInvalidInput)
			}

			projects, pErr := r.store.ListProjects(ctx)
			if pErr != nil {
				return Proposal{}, nil, pErr
			}
			wantNormWS := normalizeCleanPath(workspace)
			bestScore := 0
			var matchedRow map[string]any
			for _, p := range projects {
				pIDAttr := stringFromMap(p, "id", stringFromMap(p, "key", ""))
				pProjID := stringFromMap(p, "project_id", "")
				pName := stringFromMap(p, "project_name", stringFromMap(p, "name", ""))
				pWS := stringFromMap(p, "workspace", "")
				pNormWS := normalizeCleanPath(pWS)

				score := 0
				if projectKey != "" && (pIDAttr == projectKey || pProjID == projectKey) {
					score += 120
				}
				if projectID != "" && (pProjID == projectID || pIDAttr == projectID) {
					score += 110
				}
				if wantNormWS != "" && pNormWS != "" && pNormWS == wantNormWS {
					score += 100
				}
				if projectName != "" && pName != "" && strings.EqualFold(pName, projectName) {
					score += 80
				}
				if score > bestScore {
					bestScore = score
					matchedRow = p
				}
			}

			var rowID, rowPID, rowSourceID, rowConnID, rowWS, resolvedName string
			if matchedRow != nil {
				rowID = stringFromMap(matchedRow, "id", stringFromMap(matchedRow, "key", ""))
				rowPID = stringFromMap(matchedRow, "project_id", projectID)
				rowSourceID = stringFromMap(matchedRow, "source_id", "")
				rowConnID = stringFromMap(matchedRow, "connection_id", "")
				rowWS = stringFromMap(matchedRow, "workspace", workspace)
				resolvedName = stringFromMap(matchedRow, "project_name", stringFromMap(matchedRow, "name", projectName))
			} else {
				rowID = projectKey
				if rowID == "" {
					rowID = projectID
				}
				rowPID = projectID
				rowWS = workspace
				resolvedName = projectName
			}
			if rowID == "" && rowWS == "" {
				return Proposal{}, nil, fmt.Errorf("%w: matching project not found for project_binding", ErrNotFound)
			}
			if resolvedName == "" {
				resolvedName = rowID
			}

			tagsMap, officeReg, _ := r.store.ReadAllProjectTags(ctx)
			existingTags, _ := store.ResolveProjectTags(tagsMap, officeReg, rowID, rowPID, rowSourceID, rowConnID, rowWS)
			mergedTags := store.NormalizeProjectTags(append(existingTags, tag))
			finalTags, _, _, setErr := r.store.SetProjectTags(ctx, rowID, rowPID, rowSourceID, rowConnID, rowWS, mergedTags)
			if setErr != nil {
				return Proposal{}, nil, setErr
			}

			if realmIdx >= 0 {
				hasTag := false
				for _, rt := range realms[realmIdx].ProjectTags {
					if strings.EqualFold(strings.TrimSpace(rt), tag) {
						hasTag = true
						break
					}
				}
				if !hasTag {
					realms[realmIdx].ProjectTags = cleanStrings(append(realms[realmIdx].ProjectTags, tag))
					realms[realmIdx].UpdatedAt = now
					if err := saveJSONPref(ctx, r.store, PrefRealms, realms); err != nil {
						return Proposal{}, nil, err
					}
				}
			}

			committed = map[string]any{
				"realm_id":     prop.RealmID,
				"project_key":  rowID,
				"project_name": resolvedName,
				"workspace":    rowWS,
				"applied_tag":  tag,
				"tags":         finalTags,
			}
		default: // memory
			mem := Memory{
				RealmID:    prop.RealmID,
				Kind:       stringFromMap(mergedPayload, "kind", "decision"),
				Title:      stringFromMap(mergedPayload, "title", prop.Title),
				Content:    stringFromMap(mergedPayload, "content", prop.Summary),
				Impact:     stringFromMap(mergedPayload, "impact", "medium"),
				OccurredAt: stringFromMap(mergedPayload, "occurred_at", now),
				EntityIDs:  stringsFromMap(mergedPayload, "entity_ids"),
				Tags:       stringsFromMap(mergedPayload, "tags"),
				Provenance: prop.Provenance,
				SourceRef:  prop.DedupeKey,
			}
			saved, cErr := r.addMemoryLocked(ctx, mem)
			if cErr != nil {
				return Proposal{}, nil, cErr
			}
			committed = saved
		}
		prop.Status = "accepted"
		_ = r.updateMetaLocked(ctx, func(m *Meta) { m.TotalConfirmed++ })
	} else {
		prop.Status = "dismissed"
		_ = r.updateMetaLocked(ctx, func(m *Meta) { m.TotalDismissed++ })
	}
	prop.ResolvedAt = now
	list[idx] = prop
	if err := saveJSONPref(ctx, r.store, PrefProposals, list); err != nil {
		return Proposal{}, nil, err
	}
	return prop, committed, nil
}

// ResolveProposalsBatch accepts or dismisses a batch of proposals (or all pending proposals in a realm) in one call.
func (r *Repository) ResolveProposalsBatch(ctx context.Context, req BatchResolveProposalsRequest) (BatchResolveProposalsResponse, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return BatchResolveProposalsResponse{}, err
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action != "accept" && action != "dismiss" {
		return BatchResolveProposalsResponse{}, fmt.Errorf("%w: action must be accept or dismiss", ErrInvalidInput)
	}
	realmID := r.ResolveRealmID(ctx, req.RealmID)
	targetIDs := cleanStrings(req.IDs)
	if len(targetIDs) == 0 && req.AllPending {
		pending, err := r.ListProposals(ctx, realmID, "pending")
		if err != nil {
			return BatchResolveProposalsResponse{}, err
		}
		for _, p := range pending {
			targetIDs = append(targetIDs, p.ID)
		}
	}
	resp := BatchResolveProposalsResponse{
		OK:        true,
		Action:    action,
		Proposals: make([]Proposal, 0, len(targetIDs)),
	}
	for _, id := range targetIDs {
		prop, _, err := r.ResolveProposal(ctx, id, action, nil)
		if err != nil {
			if err == ErrNotFound {
				resp.Skipped++
			} else {
				resp.FailedIDs = append(resp.FailedIDs, id)
			}
			continue
		}
		resp.Resolved++
		resp.Proposals = append(resp.Proposals, prop)
	}
	return resp, nil
}

// --- Soul Vault Export & Import ---

func (r *Repository) ExportVault(ctx context.Context) (VaultSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ensureBootstrappedLocked(ctx); err != nil {
		return VaultSnapshot{}, err
	}
	id, _, _ := loadJSONPref[Identity](ctx, r.store, PrefIdentity)
	realms, _, _ := loadJSONPref[[]Realm](ctx, r.store, PrefRealms)
	entities, _, _ := loadJSONPref[[]Entity](ctx, r.store, PrefEntities)
	relations, _, _ := loadJSONPref[[]Relation](ctx, r.store, PrefRelations)
	memories, _, _ := loadJSONPref[[]Memory](ctx, r.store, PrefMemories)
	principles, _, _ := loadJSONPref[[]Principle](ctx, r.store, PrefPrinciples)
	meta, _, _ := loadJSONPref[Meta](ctx, r.store, PrefMeta)

	snap := VaultSnapshot{
		Schema:     VaultSchemaVersion,
		ExportedAt: r.nowRFC3339(),
		Identity:   id,
		Realms:     nonNilSlice(realms),
		Entities:   nonNilSlice(entities),
		Relations:  nonNilSlice(relations),
		Memories:   nonNilSlice(memories),
		Principles: nonNilSlice(principles),
		Meta:       meta,
	}
	payloadBytes, _ := json.Marshal(struct {
		Identity   Identity    `json:"identity"`
		Realms     []Realm     `json:"realms"`
		Entities   []Entity    `json:"entities"`
		Relations  []Relation  `json:"relations"`
		Memories   []Memory    `json:"memories"`
		Principles []Principle `json:"principles"`
	}{
		Identity:   snap.Identity,
		Realms:     snap.Realms,
		Entities:   snap.Entities,
		Relations:  snap.Relations,
		Memories:   snap.Memories,
		Principles: snap.Principles,
	})
	sum := sha256.Sum256(payloadBytes)
	snap.Checksum = hex.EncodeToString(sum[:])
	return snap, nil
}

func (r *Repository) ExportBiographyMarkdown(ctx context.Context) (string, error) {
	snap, err := r.ExportVault(ctx)
	if err != nil {
		return "", err
	}
	realmNames := map[string]string{}
	for _, rm := range snap.Realms {
		realmNames[rm.ID] = rm.Name
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("# %s · 识海（Noosphere）个人档案\n\n", snap.Identity.OwnerName))
	if snap.Identity.Tagline != "" {
		b.WriteString(fmt.Sprintf("> **身份定位**：%s  \n", snap.Identity.Tagline))
	}
	b.WriteString(fmt.Sprintf("> **导出时间**：%s ｜ **协议版本**：`%s` ｜ **校验摘要**：`%s`\n\n", snap.ExportedAt, snap.Schema, snap.Checksum[:16]))
	if snap.Identity.Bio != "" {
		b.WriteString(snap.Identity.Bio + "\n\n")
	}
	if snap.Identity.VoiceStyle != "" {
		b.WriteString(fmt.Sprintf("- **表达风格**：%s\n", snap.Identity.VoiceStyle))
	}
	if len(snap.Identity.CoreValues) > 0 {
		b.WriteString(fmt.Sprintf("- **核心原则**：%s\n", strings.Join(snap.Identity.CoreValues, " · ")))
	}
	b.WriteString("\n---\n\n## 一、领域（Realms）\n\n")
	for _, rm := range snap.Realms {
		b.WriteString(fmt.Sprintf("- **%s** (`%s`)：%s（隔离模式：`%s`）\n", rm.Name, rm.Slug, rm.Subtitle, rm.Isolation))
	}
	b.WriteString("\n## 二、决策原则（Principles）\n\n")
	for _, p := range snap.Principles {
		if !p.Active {
			continue
		}
		scope := "全域通用"
		if p.RealmID != "" {
			if rn, ok := realmNames[p.RealmID]; ok {
				scope = rn
			}
		}
		b.WriteString(fmt.Sprintf("- **[%s · %s]** %s — %s（置信度 %.0f%%）\n", scope, p.Category, p.Title, p.Statement, p.Confidence*100))
	}
	b.WriteString("\n## 三、关系星图（Entities & Relations）\n\n")
	b.WriteString(fmt.Sprintf("共收录 **%d** 个节点与 **%d** 条关联关系。\n\n", len(snap.Entities), len(snap.Relations)))
	for _, e := range snap.Entities {
		rn := realmNames[e.RealmID]
		if rn == "" {
			rn = e.RealmID
		}
		b.WriteString(fmt.Sprintf("- **[%s / %s] %s**：%s\n", rn, e.Kind, e.Name, e.Summary))
	}
	b.WriteString("\n## 四、记忆时间轴（Memories）\n\n")
	for _, m := range snap.Memories {
		rn := realmNames[m.RealmID]
		if rn == "" {
			rn = m.RealmID
		}
		dateStr := m.OccurredAt
		if len(dateStr) >= 10 {
			dateStr = dateStr[:10]
		}
		b.WriteString(fmt.Sprintf("### [%s] %s（%s · %s）\n%s\n\n", dateStr, m.Title, rn, m.Kind, m.Content))
	}
	return b.String(), nil
}

func (r *Repository) ImportVault(ctx context.Context, snap VaultSnapshot, replace bool) (VaultSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if snap.Schema != "" && !strings.HasPrefix(snap.Schema, "astrorder.noosphere.") {
		return VaultSnapshot{}, fmt.Errorf("%w: unsupported vault schema %q", ErrInvalidInput, snap.Schema)
	}
	if replace {
		if err := saveJSONPref(ctx, r.store, PrefIdentity, snap.Identity); err != nil {
			return VaultSnapshot{}, err
		}
		if err := saveJSONPref(ctx, r.store, PrefRealms, nonNilSlice(snap.Realms)); err != nil {
			return VaultSnapshot{}, err
		}
		if err := saveJSONPref(ctx, r.store, PrefEntities, nonNilSlice(snap.Entities)); err != nil {
			return VaultSnapshot{}, err
		}
		if err := saveJSONPref(ctx, r.store, PrefRelations, nonNilSlice(snap.Relations)); err != nil {
			return VaultSnapshot{}, err
		}
		if err := saveJSONPref(ctx, r.store, PrefMemories, nonNilSlice(snap.Memories)); err != nil {
			return VaultSnapshot{}, err
		}
		if err := saveJSONPref(ctx, r.store, PrefPrinciples, nonNilSlice(snap.Principles)); err != nil {
			return VaultSnapshot{}, err
		}
	} else {
		if err := r.ensureBootstrappedLocked(ctx); err != nil {
			return VaultSnapshot{}, err
		}
		if strings.TrimSpace(snap.Identity.OwnerName) != "" {
			_ = saveJSONPref(ctx, r.store, PrefIdentity, snap.Identity)
		}
		existingRealms, _, _ := loadJSONPref[[]Realm](ctx, r.store, PrefRealms)
		realmMap := map[string]int{}
		for i, rm := range existingRealms {
			realmMap[rm.ID] = i
		}
		for _, rm := range snap.Realms {
			if idx, ok := realmMap[rm.ID]; ok {
				existingRealms[idx] = rm
			} else {
				existingRealms = append(existingRealms, rm)
			}
		}
		_ = saveJSONPref(ctx, r.store, PrefRealms, existingRealms)
		for _, e := range snap.Entities {
			_, _ = r.upsertEntityLocked(ctx, e)
		}
		for _, rel := range snap.Relations {
			_, _ = r.upsertRelationLocked(ctx, rel)
		}
		for _, mem := range snap.Memories {
			_, _ = r.addMemoryLocked(ctx, mem)
		}
		for _, pri := range snap.Principles {
			_, _ = r.upsertPrincipleLocked(ctx, pri)
		}
	}
	_ = r.updateMetaLocked(ctx, func(m *Meta) { m.LastImportedAt = r.nowRFC3339() })
	r.mu.Unlock()
	out, err := r.ExportVault(ctx)
	r.mu.Lock()
	return out, err
}

func nonNilSlice[T any](in []T) []T {
	if in == nil {
		return []T{}
	}
	return in
}

func stringFromMap(m map[string]any, key, fallback string) string {
	if m == nil {
		return fallback
	}
	if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}

func intFromMap(m map[string]any, key string) (int, bool) {
	if m == nil {
		return 0, false
	}
	switch v := m[key].(type) {
	case int:
		return v, true
	case float64:
		return int(v), true
	default:
		return 0, false
	}
}

func stringsFromMap(m map[string]any, key string) []string {
	if m == nil {
		return nil
	}
	raw, ok := m[key]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		return cleanStrings(v)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return cleanStrings(out)
	default:
		return nil
	}
}
