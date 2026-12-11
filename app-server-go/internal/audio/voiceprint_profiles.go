package audio

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/store"
)

const (
	PrefSpeakerProfiles              = "meetings:speaker_profiles"
	maxSpeakerProfiles               = 128
	maxCachedSessions                = 24
	sessionCacheTTL                  = 4 * time.Hour
	defaultProfileCollisionThreshold = 0.85
	defaultClusterEnrollCoherence    = 0.65
	defaultMicClusterEnrollCoherence = 0.72
	maxProfileMergeIncomingWeight    = 5
	maxProfileMergeExistingWeight    = 20
)

// SpeakerProfileCollisionError signals that an embedding being enrolled under one
// speaker name is virtually identical to a different already-enrolled speaker profile.
type SpeakerProfileCollisionError struct {
	ExistingName string
	Similarity   float64
}

func (e *SpeakerProfileCollisionError) Error() string {
	return fmt.Sprintf(
		"该声纹与已录入的「%s」高度相似（%.0f%%），疑似多人混叠或同一人，为避免声纹库互相抵消已阻止入库；请取消“应用到全部同说话人”并选取纯净单人片段重试。",
		e.ExistingName,
		e.Similarity*100,
	)
}

// SpeakerProfile stores one locally enrolled person's voiceprint centroid.
type SpeakerProfile struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Embedding   []float32 `json:"embedding"`
	SampleCount int       `json:"sample_count"`
	CreatedAt   string    `json:"created_at"`
	UpdatedAt   string    `json:"updated_at"`
}

// SpeakerProfileSummary is the lightweight metadata returned to UI lists.
type SpeakerProfileSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	SampleCount int    `json:"sample_count"`
	Dim         int    `json:"dim"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// SpeakerProfileStore persists local speaker voiceprints in SQLite preferences.
type SpeakerProfileStore struct {
	mu    sync.Mutex
	store *store.Store
	mem   []SpeakerProfile // fallback when store is nil (unit tests)
}

func newSpeakerProfileStore(st *store.Store) *SpeakerProfileStore {
	return &SpeakerProfileStore{store: st}
}

func randomAudioID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func (s *SpeakerProfileStore) loadLocked(ctx context.Context) ([]SpeakerProfile, error) {
	if s.store == nil {
		out := make([]SpeakerProfile, len(s.mem))
		copy(out, s.mem)
		return out, nil
	}
	pref, err := s.store.GetPreference(ctx, PrefSpeakerProfiles)
	if err != nil {
		return nil, err
	}
	if !pref.Exists || pref.Value == nil {
		return nil, nil
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return nil, err
	}
	var profiles []SpeakerProfile
	if err := json.Unmarshal(raw, &profiles); err != nil {
		return nil, err
	}
	valid := make([]SpeakerProfile, 0, len(profiles))
	for _, p := range profiles {
		if strings.TrimSpace(p.ID) == "" || strings.TrimSpace(p.Name) == "" || len(p.Embedding) == 0 {
			continue
		}
		p.Embedding = L2Normalize(p.Embedding)
		if p.SampleCount <= 0 {
			p.SampleCount = 1
		}
		valid = append(valid, p)
	}
	return valid, nil
}

func (s *SpeakerProfileStore) saveLocked(ctx context.Context, profiles []SpeakerProfile) error {
	if len(profiles) > maxSpeakerProfiles {
		profiles = profiles[:maxSpeakerProfiles]
	}
	if s.store == nil {
		s.mem = append([]SpeakerProfile(nil), profiles...)
		return nil
	}
	return s.store.SetPreference(ctx, PrefSpeakerProfiles, profiles, true)
}

func (s *SpeakerProfileStore) List(ctx context.Context) ([]SpeakerProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked(ctx)
}

func (s *SpeakerProfileStore) ListSummaries(ctx context.Context) ([]SpeakerProfileSummary, error) {
	profiles, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]SpeakerProfileSummary, 0, len(profiles))
	for _, p := range profiles {
		out = append(out, SpeakerProfileSummary{
			ID:          p.ID,
			Name:        p.Name,
			SampleCount: p.SampleCount,
			Dim:         len(p.Embedding),
			CreatedAt:   p.CreatedAt,
			UpdatedAt:   p.UpdatedAt,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	return out, nil
}

func (s *SpeakerProfileStore) Count(ctx context.Context) int {
	profiles, err := s.List(ctx)
	if err != nil {
		return 0
	}
	return len(profiles)
}

// UpsertByName creates a new voiceprint profile or merges the new embedding into an
// existing profile with the same name using a sample-weighted running L2 centroid.
func (s *SpeakerProfileStore) UpsertByName(ctx context.Context, name string, embedding []float32, sampleCount int) (SpeakerProfileSummary, error) {
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return SpeakerProfileSummary{}, errors.New("发言人姓名不能为空。")
	}
	if len(embedding) == 0 {
		return SpeakerProfileSummary{}, errors.New("未提取到有效的声纹特征向量。")
	}
	normEmb := L2Normalize(embedding)
	if sampleCount <= 0 {
		sampleCount = 1
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	profiles, err := s.loadLocked(ctx)
	if err != nil {
		return SpeakerProfileSummary{}, err
	}

	// Guard against enrolling a polluted/mixed centroid that duplicates a different
	// already-enrolled speaker (which would cause top-2 margin ties to cancel both out).
	for _, existing := range profiles {
		if strings.EqualFold(strings.TrimSpace(existing.Name), cleanName) || len(existing.Embedding) != len(normEmb) {
			continue
		}
		if sim := CosineSimilarity(normEmb, existing.Embedding); sim >= defaultProfileCollisionThreshold {
			return SpeakerProfileSummary{}, &SpeakerProfileCollisionError{
				ExistingName: existing.Name,
				Similarity:   sim,
			}
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)

	for i := range profiles {
		if strings.EqualFold(strings.TrimSpace(profiles[i].Name), cleanName) && len(profiles[i].Embedding) == len(normEmb) {
			oldW := float32(minInt(profiles[i].SampleCount, maxProfileMergeExistingWeight))
			newW := float32(minInt(sampleCount, maxProfileMergeIncomingWeight))
			merged := make([]float32, len(normEmb))
			for j := range normEmb {
				merged[j] = profiles[i].Embedding[j]*oldW + normEmb[j]*newW
			}
			profiles[i].Name = cleanName
			profiles[i].Embedding = L2Normalize(merged)
			profiles[i].SampleCount += sampleCount
			profiles[i].UpdatedAt = now
			if err := s.saveLocked(ctx, profiles); err != nil {
				return SpeakerProfileSummary{}, err
			}
			return SpeakerProfileSummary{
				ID:          profiles[i].ID,
				Name:        profiles[i].Name,
				SampleCount: profiles[i].SampleCount,
				Dim:         len(profiles[i].Embedding),
				CreatedAt:   profiles[i].CreatedAt,
				UpdatedAt:   profiles[i].UpdatedAt,
			}, nil
		}
	}

	created := SpeakerProfile{
		ID:          randomAudioID("vp"),
		Name:        cleanName,
		Embedding:   normEmb,
		SampleCount: sampleCount,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	profiles = append([]SpeakerProfile{created}, profiles...)
	if err := s.saveLocked(ctx, profiles); err != nil {
		return SpeakerProfileSummary{}, err
	}
	return SpeakerProfileSummary{
		ID:          created.ID,
		Name:        created.Name,
		SampleCount: created.SampleCount,
		Dim:         len(created.Embedding),
		CreatedAt:   created.CreatedAt,
		UpdatedAt:   created.UpdatedAt,
	}, nil
}

func (s *SpeakerProfileStore) Rename(ctx context.Context, id, newName string) (SpeakerProfileSummary, error) {
	id = strings.TrimSpace(id)
	cleanName := strings.TrimSpace(newName)
	if id == "" {
		return SpeakerProfileSummary{}, errors.New("声纹 ID 不能为空。")
	}
	if cleanName == "" {
		return SpeakerProfileSummary{}, errors.New("发言人姓名不能为空。")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	profiles, err := s.loadLocked(ctx)
	if err != nil {
		return SpeakerProfileSummary{}, err
	}
	for i := range profiles {
		if profiles[i].ID == id {
			profiles[i].Name = cleanName
			profiles[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			if err := s.saveLocked(ctx, profiles); err != nil {
				return SpeakerProfileSummary{}, err
			}
			return SpeakerProfileSummary{
				ID:          profiles[i].ID,
				Name:        profiles[i].Name,
				SampleCount: profiles[i].SampleCount,
				Dim:         len(profiles[i].Embedding),
				CreatedAt:   profiles[i].CreatedAt,
				UpdatedAt:   profiles[i].UpdatedAt,
			}, nil
		}
	}
	return SpeakerProfileSummary{}, errors.New("未找到指定的声纹记录。")
}

func (s *SpeakerProfileStore) Delete(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("声纹 ID 不能为空。")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	profiles, err := s.loadLocked(ctx)
	if err != nil {
		return err
	}
	next := make([]SpeakerProfile, 0, len(profiles))
	found := false
	for _, p := range profiles {
		if p.ID == id {
			found = true
			continue
		}
		next = append(next, p)
	}
	if !found {
		return errors.New("未找到指定的声纹记录。")
	}
	return s.saveLocked(ctx, next)
}

// SessionEmbeddingCache retains recent meeting diarization embeddings in memory so
// users can click "记住声纹" on any live or imported segment without re-recording.
type SessionEmbeddingCache struct {
	mu       sync.Mutex
	sessions map[string]*cachedDiarizationSession
}

type cachedDiarizationSession struct {
	UpdatedAt         time.Time
	ClusterEmbeddings map[string]cachedEmbeddingEntry
	SegmentEmbeddings map[string][]float32
}

type cachedEmbeddingEntry struct {
	Embedding   []float32
	SampleCount int
}

func newSessionEmbeddingCache() *SessionEmbeddingCache {
	return &SessionEmbeddingCache{
		sessions: make(map[string]*cachedDiarizationSession),
	}
}

func (c *SessionEmbeddingCache) PutCluster(sessionID, clusterID string, embedding []float32, sampleCount int) {
	if sessionID == "" || clusterID == "" || len(embedding) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneLocked()
	sess := c.ensureLocked(sessionID)
	sess.ClusterEmbeddings[clusterID] = cachedEmbeddingEntry{
		Embedding:   L2Normalize(embedding),
		SampleCount: maxInt(1, sampleCount),
	}
	sess.UpdatedAt = time.Now()
}

func (c *SessionEmbeddingCache) PutSegment(sessionID, segmentID string, embedding []float32) {
	if sessionID == "" || segmentID == "" || len(embedding) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneLocked()
	sess := c.ensureLocked(sessionID)
	sess.SegmentEmbeddings[segmentID] = L2Normalize(embedding)
	sess.UpdatedAt = time.Now()
}

func (c *SessionEmbeddingCache) ReplaceClusters(sessionID string, clusters map[string]cachedEmbeddingEntry) {
	if sessionID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneLocked()
	sess := c.ensureLocked(sessionID)
	sess.ClusterEmbeddings = make(map[string]cachedEmbeddingEntry, len(clusters))
	for k, v := range clusters {
		if len(v.Embedding) == 0 {
			continue
		}
		sess.ClusterEmbeddings[k] = cachedEmbeddingEntry{
			Embedding:   L2Normalize(v.Embedding),
			SampleCount: maxInt(1, v.SampleCount),
		}
	}
	sess.UpdatedAt = time.Now()
}

func (c *SessionEmbeddingCache) Lookup(sessionID, clusterID, segmentID string) ([]float32, int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	sess, ok := c.sessions[strings.TrimSpace(sessionID)]
	if !ok {
		return nil, 0, false
	}
	clusterID = strings.TrimSpace(clusterID)
	segmentID = strings.TrimSpace(segmentID)

	var (
		clusterEntry cachedEmbeddingEntry
		hasCluster   bool
		segEmb       []float32
		hasSeg       bool
	)
	if clusterID != "" {
		if entry, ok := sess.ClusterEmbeddings[clusterID]; ok && len(entry.Embedding) > 0 {
			clusterEntry = entry
			hasCluster = true
		}
	}
	if segmentID != "" {
		if emb, ok := sess.SegmentEmbeddings[segmentID]; ok && len(emb) > 0 {
			segEmb = emb
			hasSeg = true
		}
	}

	if hasCluster {
		// If the caller also provided a specific segment, verify that the segment is actually
		// coherent with the cluster centroid; otherwise prefer the pure single-segment embedding
		// so a mis-clustered / mixed cluster centroid cannot poison the voiceprint library.
		if hasSeg && clusterEntry.SampleCount > 1 {
			minCoherence := defaultClusterEnrollCoherence
			if clusterID == "track:mic" {
				minCoherence = defaultMicClusterEnrollCoherence
			}
			if CosineSimilarity(segEmb, clusterEntry.Embedding) < minCoherence {
				return append([]float32(nil), segEmb...), 1, true
			}
		}
		return append([]float32(nil), clusterEntry.Embedding...), clusterEntry.SampleCount, true
	}
	if hasSeg {
		return append([]float32(nil), segEmb...), 1, true
	}
	return nil, 0, false
}

func (c *SessionEmbeddingCache) ensureLocked(sessionID string) *cachedDiarizationSession {
	sess, ok := c.sessions[sessionID]
	if !ok {
		sess = &cachedDiarizationSession{
			UpdatedAt:         time.Now(),
			ClusterEmbeddings: make(map[string]cachedEmbeddingEntry),
			SegmentEmbeddings: make(map[string][]float32),
		}
		c.sessions[sessionID] = sess
	}
	return sess
}

func (c *SessionEmbeddingCache) pruneLocked() {
	now := time.Now()
	for id, sess := range c.sessions {
		if now.Sub(sess.UpdatedAt) > sessionCacheTTL {
			delete(c.sessions, id)
		}
	}
	for len(c.sessions) >= maxCachedSessions {
		var oldestID string
		var oldestTime time.Time
		for id, sess := range c.sessions {
			if oldestID == "" || sess.UpdatedAt.Before(oldestTime) {
				oldestID = id
				oldestTime = sess.UpdatedAt
			}
		}
		if oldestID == "" {
			break
		}
		delete(c.sessions, oldestID)
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
