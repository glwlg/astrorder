package audio

import (
	"fmt"
	"math"
	"sort"
	"sync"
)

const (
	// Tuned for 3D-Speaker CAM++ (192-dim L2-normalized embeddings).
	defaultProfileMatchThreshold  = 0.56
	defaultProfileRefinedThresh   = 0.54
	defaultProfileMargin          = 0.04
	defaultOnlineClusterThreshold = 0.48
	defaultOfflineAHCThreshold    = 0.50
	minEmbeddingSeconds           = 0.55
)

// L2Normalize returns a unit-length copy of v (or zeros if v is empty/zero).
func L2Normalize(v []float32) []float32 {
	if len(v) == 0 {
		return nil
	}
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	out := make([]float32, len(v))
	if sum <= 1e-12 {
		return out
	}
	inv := float32(1.0 / math.Sqrt(sum))
	for i, x := range v {
		out[i] = x * inv
	}
	return out
}

// CosineSimilarity computes cosine similarity between two equal-length vectors.
func CosineSimilarity(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		fa := float64(a[i])
		fb := float64(b[i])
		dot += fa * fb
		na += fa * fa
		nb += fb * fb
	}
	denom := math.Sqrt(na) * math.Sqrt(nb)
	if denom <= 1e-12 {
		return 0
	}
	return dot / denom
}

// SpeakerAssignment holds the real-time speaker identification result for a single segment.
type SpeakerAssignment struct {
	SegmentID string  `json:"segment_id"`
	ClusterID string  `json:"cluster_id,omitempty"`
	Speaker   string  `json:"speaker,omitempty"`
	ProfileID string  `json:"profile_id,omitempty"`
	Track     string  `json:"track,omitempty"`
	Score     float64 `json:"score,omitempty"`
}

// SpeakerRefinement holds an updated speaker label after post-meeting global AHC refinement.
type SpeakerRefinement struct {
	SegmentID string `json:"segment_id"`
	ClusterID string `json:"cluster_id"`
	Speaker   string `json:"speaker"`
	ProfileID string `json:"profile_id,omitempty"`
}

type onlineCluster struct {
	ID          string
	Label       string
	Sum         []float32
	Centroid    []float32
	TotalWeight float64
	SampleCount int
}

type diarizerObservation struct {
	SegmentID    string
	Track        string
	StartSec     float64
	DurationSec  float64
	Embedding    []float32
	ClusterID    string
	Speaker      string
	ProfileID    string
	PinnedByMic  bool
}

// MeetingDiarizer performs real-time voiceprint matching + online speaker clustering
// during a meeting, followed by global average-linkage AHC refinement at meeting end.
type MeetingDiarizer struct {
	mu           sync.Mutex
	sessionID    string
	vp           *VoiceprintManager
	cache        *SessionEmbeddingCache
	profiles     []SpeakerProfile
	clusters     []*onlineCluster
	observations []diarizerObservation
	nextSpkNum   int

	lastRemoteSpeaker   string
	lastRemoteClusterID string
	lastRemoteProfileID string
	lastRemoteEndSec    float64
}

func newMeetingDiarizer(sessionID string, vp *VoiceprintManager, cache *SessionEmbeddingCache, profiles []SpeakerProfile) *MeetingDiarizer {
	if sessionID == "" {
		sessionID = randomAudioID("dsess")
	}
	cp := make([]SpeakerProfile, len(profiles))
	copy(cp, profiles)
	return &MeetingDiarizer{
		sessionID: sessionID,
		vp:        vp,
		cache:     cache,
		profiles:  cp,
	}
}

func (d *MeetingDiarizer) SessionID() string {
	return d.sessionID
}

// AssignUtterance extracts a voiceprint for a speech segment and assigns a speaker label.
// In dual-track mode, track=="mic" is physically isolated as "我" without remote mixing.
func (d *MeetingDiarizer) AssignUtterance(segmentID, track string, startSec float64, pcm16 []byte) SpeakerAssignment {
	durSec := float64(len(pcm16)/2) / float64(VADSampleRate)
	if segmentID == "" {
		segmentID = randomAudioID("seg")
	}

	// Extract embedding outside lock (ONNX inference ~15ms).
	var emb []float32
	if d.vp != nil && d.vp.IsReady() && durSec >= minEmbeddingSeconds {
		if v, err := d.vp.ExtractEmbedding(pcm16); err == nil && len(v) > 0 {
			emb = v
		}
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if track == "mic" {
		obs := diarizerObservation{
			SegmentID:   segmentID,
			Track:       track,
			StartSec:    startSec,
			DurationSec: durSec,
			Embedding:   emb,
			ClusterID:   "track:mic",
			Speaker:     "我",
			PinnedByMic: true,
		}
		d.observations = append(d.observations, obs)
		if d.cache != nil && len(emb) > 0 {
			d.cache.PutSegment(d.sessionID, segmentID, emb)
			d.updateMicCacheLocked()
		}
		return SpeakerAssignment{
			SegmentID: segmentID,
			ClusterID: "track:mic",
			Speaker:   "我",
			Track:     track,
		}
	}

	// Non-mic track (system loopback or single-mic meeting):
	if len(emb) == 0 {
		// Short interjection ("嗯", "好的") or voiceprint engine not installed yet.
		obs := diarizerObservation{
			SegmentID:   segmentID,
			Track:       track,
			StartSec:    startSec,
			DurationSec: durSec,
		}
		if d.vp != nil && d.vp.IsReady() && d.lastRemoteSpeaker != "" && startSec-d.lastRemoteEndSec <= 2.5 {
			obs.Speaker = d.lastRemoteSpeaker
			obs.ClusterID = d.lastRemoteClusterID
			obs.ProfileID = d.lastRemoteProfileID
		}
		d.observations = append(d.observations, obs)
		return SpeakerAssignment{
			SegmentID: segmentID,
			ClusterID: obs.ClusterID,
			Speaker:   obs.Speaker,
			ProfileID: obs.ProfileID,
			Track:     track,
		}
	}

	if d.cache != nil {
		d.cache.PutSegment(d.sessionID, segmentID, emb)
	}

	// 1. Match against local enrolled speaker voiceprint library first.
	if prof, score, ok := matchSpeakerProfile(emb, d.profiles, defaultProfileMatchThreshold); ok {
		cid := "profile:" + prof.ID
		obs := diarizerObservation{
			SegmentID:   segmentID,
			Track:       track,
			StartSec:    startSec,
			DurationSec: durSec,
			Embedding:   emb,
			ClusterID:   cid,
			Speaker:     prof.Name,
			ProfileID:   prof.ID,
		}
		d.observations = append(d.observations, obs)
		d.lastRemoteSpeaker = prof.Name
		d.lastRemoteClusterID = cid
		d.lastRemoteProfileID = prof.ID
		d.lastRemoteEndSec = startSec + durSec
		if d.cache != nil {
			d.cache.PutCluster(d.sessionID, cid, d.computeClusterCentroidLocked(cid), d.countClusterLocked(cid))
		}
		return SpeakerAssignment{
			SegmentID: segmentID,
			ClusterID: cid,
			Speaker:   prof.Name,
			ProfileID: prof.ID,
			Track:     track,
			Score:     score,
		}
	}

	// 2. Match against existing online clusters.
	bestIdx := -1
	bestSim := -1.0
	for i, c := range d.clusters {
		sim := CosineSimilarity(emb, c.Centroid)
		if sim > bestSim {
			bestSim = sim
			bestIdx = i
		}
	}

	weight := math.Max(0.5, math.Min(durSec, 6.0))
	var chosen *onlineCluster
	if bestIdx >= 0 && bestSim >= defaultOnlineClusterThreshold {
		chosen = d.clusters[bestIdx]
		for j := range chosen.Sum {
			chosen.Sum[j] += emb[j] * float32(weight)
		}
		chosen.TotalWeight += weight
		chosen.SampleCount++
		chosen.Centroid = L2Normalize(chosen.Sum)
	} else {
		d.nextSpkNum++
		sum := make([]float32, len(emb))
		for j := range emb {
			sum[j] = emb[j] * float32(weight)
		}
		chosen = &onlineCluster{
			ID:          fmt.Sprintf("spk_%d", d.nextSpkNum),
			Label:       fmt.Sprintf("说话人 %d", d.nextSpkNum),
			Sum:         sum,
			Centroid:    L2Normalize(sum),
			TotalWeight: weight,
			SampleCount: 1,
		}
		d.clusters = append(d.clusters, chosen)
	}

	obs := diarizerObservation{
		SegmentID:   segmentID,
		Track:       track,
		StartSec:    startSec,
		DurationSec: durSec,
		Embedding:   emb,
		ClusterID:   chosen.ID,
		Speaker:     chosen.Label,
	}
	d.observations = append(d.observations, obs)
	d.lastRemoteSpeaker = chosen.Label
	d.lastRemoteClusterID = chosen.ID
	d.lastRemoteProfileID = ""
	d.lastRemoteEndSec = startSec + durSec

	if d.cache != nil {
		d.cache.PutCluster(d.sessionID, chosen.ID, chosen.Centroid, chosen.SampleCount)
	}

	return SpeakerAssignment{
		SegmentID: segmentID,
		ClusterID: chosen.ID,
		Speaker:   chosen.Label,
		Track:     track,
		Score:     bestSim,
	}
}

func (d *MeetingDiarizer) updateMicCacheLocked() {
	var sum []float32
	count := 0
	for _, o := range d.observations {
		if !o.PinnedByMic || len(o.Embedding) == 0 {
			continue
		}
		if sum == nil {
			sum = make([]float32, len(o.Embedding))
		}
		for i, v := range o.Embedding {
			sum[i] += v
		}
		count++
	}
	if count > 0 && d.cache != nil {
		d.cache.PutCluster(d.sessionID, "track:mic", L2Normalize(sum), count)
	}
}

func (d *MeetingDiarizer) computeClusterCentroidLocked(clusterID string) []float32 {
	var sum []float32
	for _, o := range d.observations {
		if o.ClusterID != clusterID || len(o.Embedding) == 0 {
			continue
		}
		if sum == nil {
			sum = make([]float32, len(o.Embedding))
		}
		w := float32(math.Max(0.5, math.Min(o.DurationSec, 6.0)))
		for i, v := range o.Embedding {
			sum[i] += v * w
		}
	}
	return L2Normalize(sum)
}

func (d *MeetingDiarizer) countClusterLocked(clusterID string) int {
	n := 0
	for _, o := range d.observations {
		if o.ClusterID == clusterID && len(o.Embedding) > 0 {
			n++
		}
	}
	return n
}

// RefineAll executes global average-linkage agglomerative hierarchical clustering (AHC)
// over all non-mic utterance embeddings collected during the meeting, re-matches each
// refined multi-utterance centroid against the local voiceprint library, and returns
// the canonical speaker assignment for every segment.
func (d *MeetingDiarizer) RefineAll() []SpeakerRefinement {
	d.mu.Lock()
	defer d.mu.Unlock()

	// Collect indices of remote observations that have valid embeddings.
	var embIdx []int
	for i, o := range d.observations {
		if !o.PinnedByMic && len(o.Embedding) > 0 {
			embIdx = append(embIdx, i)
		}
	}
	if len(embIdx) == 0 {
		return nil
	}

	type ahcCluster struct {
		members       []int // indices into d.observations
		firstStartSec float64
		centroid      []float32
		profileID     string
		speaker       string
		clusterID     string
	}

	clusters := make([]*ahcCluster, 0, len(embIdx))
	for _, idx := range embIdx {
		obs := d.observations[idx]
		clusters = append(clusters, &ahcCluster{
			members:       []int{idx},
			firstStartSec: obs.StartSec,
			centroid:      obs.Embedding,
			profileID:     obs.ProfileID,
		})
	}

	// Precompute pairwise cosine similarity matrix across embIdx for fast O(N^2) average-linkage AHC.
	n := len(embIdx)
	simMat := make([][]float64, n)
	for i := 0; i < n; i++ {
		simMat[i] = make([]float64, n)
		simMat[i][i] = 1.0
	}
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			s := CosineSimilarity(d.observations[embIdx[i]].Embedding, d.observations[embIdx[j]].Embedding)
			simMat[i][j] = s
			simMat[j][i] = s
		}
	}

	// Map observation index -> simMat index.
	obsToMat := make(map[int]int, n)
	for mi, oi := range embIdx {
		obsToMat[oi] = mi
	}

	avgLinkSim := func(a, b *ahcCluster) float64 {
		// Never merge two clusters explicitly anchored to two different known voiceprint profiles.
		if a.profileID != "" && b.profileID != "" && a.profileID != b.profileID {
			return -1.0
		}
		var total float64
		var count int
		for _, ia := range a.members {
			ma := obsToMat[ia]
			for _, ib := range b.members {
				mb := obsToMat[ib]
				total += simMat[ma][mb]
				count++
			}
		}
		if count == 0 {
			return -1.0
		}
		return total / float64(count)
	}

	for len(clusters) > 1 {
		bestI, bestJ := -1, -1
		bestScore := -1.0
		for i := 0; i < len(clusters); i++ {
			for j := i + 1; j < len(clusters); j++ {
				sc := avgLinkSim(clusters[i], clusters[j])
				if sc > bestScore {
					bestScore = sc
					bestI = i
					bestJ = j
				}
			}
		}
		if bestScore < defaultOfflineAHCThreshold || bestI < 0 {
			break
		}
		// Merge bestJ into bestI
		ci := clusters[bestI]
		cj := clusters[bestJ]
		ci.members = append(ci.members, cj.members...)
		if cj.firstStartSec < ci.firstStartSec {
			ci.firstStartSec = cj.firstStartSec
		}
		if ci.profileID == "" {
			ci.profileID = cj.profileID
		}
		// Remove bestJ
		clusters = append(clusters[:bestJ], clusters[bestJ+1:]...)
	}

	// Sort clusters chronologically by first appearance for deterministic "说话人 1, 2, 3..." numbering.
	sort.Slice(clusters, func(i, j int) bool {
		return clusters[i].firstStartSec < clusters[j].firstStartSec
	})

	// Compute weighted centroid per refined cluster & match against local voiceprint profiles.
	spkCounter := 0
	cacheMap := make(map[string]cachedEmbeddingEntry, len(clusters)+1)
	for _, c := range clusters {
		dim := len(d.observations[c.members[0]].Embedding)
		sum := make([]float32, dim)
		for _, oi := range c.members {
			obs := d.observations[oi]
			w := float32(math.Max(0.5, math.Min(obs.DurationSec, 6.0)))
			for k, v := range obs.Embedding {
				sum[k] += v * w
			}
		}
		c.centroid = L2Normalize(sum)

		if prof, _, ok := matchSpeakerProfile(c.centroid, d.profiles, defaultProfileRefinedThresh); ok {
			c.profileID = prof.ID
			c.speaker = prof.Name
			c.clusterID = "profile:" + prof.ID
		} else {
			spkCounter++
			c.profileID = ""
			c.speaker = fmt.Sprintf("说话人 %d", spkCounter)
			c.clusterID = fmt.Sprintf("spk_%d", spkCounter)
		}
		cacheMap[c.clusterID] = cachedEmbeddingEntry{
			Embedding:   c.centroid,
			SampleCount: len(c.members),
		}

		for _, oi := range c.members {
			d.observations[oi].ClusterID = c.clusterID
			d.observations[oi].Speaker = c.speaker
			d.observations[oi].ProfileID = c.profileID
		}
	}

	// Assign short unembedded remote utterances to the temporally nearest embedded remote speaker within 3.5s.
	for i := range d.observations {
		obs := &d.observations[i]
		if obs.PinnedByMic || len(obs.Embedding) > 0 {
			continue
		}
		bestDist := 3.5
		bestIdx := -1
		for _, oi := range embIdx {
			other := d.observations[oi]
			dist := math.Abs(obs.StartSec - (other.StartSec + other.DurationSec/2))
			if dist < bestDist {
				bestDist = dist
				bestIdx = oi
			}
		}
		if bestIdx >= 0 {
			obs.ClusterID = d.observations[bestIdx].ClusterID
			obs.Speaker = d.observations[bestIdx].Speaker
			obs.ProfileID = d.observations[bestIdx].ProfileID
		}
	}

	// Preserve mic track centroid in cache too.
	var micSum []float32
	micCount := 0
	for _, o := range d.observations {
		if o.PinnedByMic && len(o.Embedding) > 0 {
			if micSum == nil {
				micSum = make([]float32, len(o.Embedding))
			}
			for k, v := range o.Embedding {
				micSum[k] += v
			}
			micCount++
		}
	}
	if micCount > 0 {
		cacheMap["track:mic"] = cachedEmbeddingEntry{
			Embedding:   L2Normalize(micSum),
			SampleCount: micCount,
		}
	}
	if d.cache != nil {
		d.cache.ReplaceClusters(d.sessionID, cacheMap)
	}

	out := make([]SpeakerRefinement, 0, len(d.observations))
	for _, o := range d.observations {
		if o.Speaker == "" && o.ClusterID == "" {
			continue
		}
		out = append(out, SpeakerRefinement{
			SegmentID: o.SegmentID,
			ClusterID: o.ClusterID,
			Speaker:   o.Speaker,
			ProfileID: o.ProfileID,
		})
	}
	return out
}

func matchSpeakerProfile(emb []float32, profiles []SpeakerProfile, threshold float64) (SpeakerProfile, float64, bool) {
	if len(emb) == 0 || len(profiles) == 0 {
		return SpeakerProfile{}, 0, false
	}
	bestIdx := -1
	bestSim := -1.0
	secondSim := -1.0
	for i, p := range profiles {
		if len(p.Embedding) != len(emb) {
			continue
		}
		sim := CosineSimilarity(emb, p.Embedding)
		if sim > bestSim {
			secondSim = bestSim
			bestSim = sim
			bestIdx = i
		} else if sim > secondSim {
			secondSim = sim
		}
	}
	if bestIdx < 0 || bestSim < threshold {
		return SpeakerProfile{}, bestSim, false
	}
	if secondSim >= threshold && (bestSim-secondSim) < defaultProfileMargin {
		// Ambiguous tie between two enrolled speakers -> avoid false attribution.
		return SpeakerProfile{}, bestSim, false
	}
	return profiles[bestIdx], bestSim, true
}
