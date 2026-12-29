package audio

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
)

const (
	// Tuned for 3D-Speaker CAM++ (192-dim L2-normalized embeddings) on real conference audio.
	defaultProfileMatchThreshold      = 0.56
	defaultProfileShortMatchThresh    = 0.64
	defaultProfileRefinedThresh       = 0.54
	defaultProfileMargin              = 0.04
	defaultOnlineClusterThreshold     = 0.50
	defaultOnlineClusterShortThresh   = 0.42
	defaultOnlineCentroidUpdateThresh = 0.62
	defaultMaxOnlineCentroidUpdates   = 20
	defaultOfflineAHCThreshold        = 0.50
	defaultSingletonAbsorbThresh      = 0.36
	minNewClusterSeconds              = 1.5
	defaultMicAnchorThreshold         = 0.50
	minEmbeddingSeconds               = 0.55

	// Sliding-window intra-chunk Speaker Change Detection (SCD) parameters.
	scdMinChunkSeconds    = 4.0
	scdWindowSeconds      = 1.8
	scdStepSeconds        = 0.6
	scdMinSubChunkSeconds = 1.6
	scdChangeThreshold    = 0.52
	scdSnapRadiusSeconds  = 0.25
	scdMaxSplitDepth      = 3
	maxSubChunkSeconds    = 18.0
	targetLongSplitSec    = 13.0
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
	SegmentID      string  `json:"segment_id"`
	ClusterID      string  `json:"cluster_id,omitempty"`
	Speaker        string  `json:"speaker,omitempty"`
	ProfileID      string  `json:"profile_id,omitempty"`
	Track          string  `json:"track,omitempty"`
	Score          float64 `json:"score,omitempty"`
	BestProfileSim float64 `json:"-"`
	BestClusterSim float64 `json:"-"`
	DurSec         float64 `json:"-"`
}

// SpeakerRefinement holds an updated speaker label after post-meeting global AHC refinement.
type SpeakerRefinement struct {
	SegmentID string `json:"segment_id"`
	ClusterID string `json:"cluster_id"`
	Speaker   string `json:"speaker"`
	ProfileID string `json:"profile_id,omitempty"`
}

type onlineCluster struct {
	ID              string
	Label           string
	ProfileID       string
	UserPinned      bool
	Sum             []float32
	Centroid        []float32
	TotalWeight     float64
	SampleCount     int
	CentroidUpdates int
}

type diarizerObservation struct {
	SegmentID       string
	Track           string
	StartSec        float64
	DurationSec     float64
	Embedding       []float32
	ClusterID       string
	Speaker         string
	ProfileID       string
	ManualSpeaker   string
	ManualProfileID string
	ManualCleared   bool
	PinnedByMic     bool
}

// MeetingDiarizer performs real-time voiceprint matching + online speaker clustering
// during a meeting, followed by global average-linkage AHC refinement at meeting end.
type MeetingDiarizer struct {
	mu               sync.Mutex
	sessionID        string
	vp               *VoiceprintManager
	cache            *SessionEmbeddingCache
	profiles         []SpeakerProfile
	excludedProfiles map[string]bool
	clusters         []*onlineCluster
	observations     []diarizerObservation
	nextSpkNum       int

	systemTrackActive bool
	selfSpeakerName   string
	micAnchorSum      []float32
	micAnchorCentroid []float32
	micAnchorUpdates  int

	lastRemoteSpeaker   string
	lastRemoteClusterID string
	lastRemoteProfileID string
	lastRemoteEndSec    float64
}

func (d *MeetingDiarizer) SetSelfSpeakerName(name string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.selfSpeakerName = strings.TrimSpace(name)
	d.mu.Unlock()
}

func (d *MeetingDiarizer) SelfSpeakerLabel() string {
	if d == nil {
		return "我"
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.selfSpeakerLabelLocked()
}

func (d *MeetingDiarizer) selfSpeakerLabelLocked() string {
	if d.selfSpeakerName != "" {
		return d.selfSpeakerName
	}
	return "我"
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

// IsSystemTrackActive reports whether the remote system audio track has produced speech
// in this session (distinguishing online calls from offline single-room mic meetings).
func (d *MeetingDiarizer) IsSystemTrackActive() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.systemTrackActive
}

// ReloadProfiles hot-reloads the local speaker profile library into an active live meeting
// so newly enrolled, renamed, or deleted voiceprints take effect immediately on the next utterance.
func (d *MeetingDiarizer) ReloadProfiles(profiles []SpeakerProfile) {
	if d == nil {
		return
	}
	cp := make([]SpeakerProfile, len(profiles))
	copy(cp, profiles)
	byID := make(map[string]SpeakerProfile, len(cp))
	for _, p := range cp {
		byID[p.ID] = p
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	d.profiles = cp
	for _, c := range d.clusters {
		if c.ProfileID != "" {
			if p, ok := byID[c.ProfileID]; ok {
				c.Label = p.Name
			} else {
				c.ProfileID = ""
			}
		}
		if !c.UserPinned && c.ProfileID == "" && len(c.Centroid) > 0 {
			if prof, _, ok := matchSpeakerProfileWithScore(c.Centroid, d.activeProfilesLocked(), defaultProfileMatchThreshold); ok {
				c.ProfileID = prof.ID
				c.Label = prof.Name
			}
		}
	}
	for i := range d.observations {
		obs := &d.observations[i]
		if obs.ProfileID != "" {
			if p, ok := byID[obs.ProfileID]; ok {
				obs.Speaker = p.Name
				if obs.ManualProfileID == obs.ProfileID {
					obs.ManualSpeaker = p.Name
				}
			} else {
				obs.ProfileID = ""
				if obs.ManualProfileID != "" {
					obs.ManualProfileID = ""
				}
			}
		}
	}
	if d.lastRemoteProfileID != "" {
		if p, ok := byID[d.lastRemoteProfileID]; ok {
			d.lastRemoteSpeaker = p.Name
		} else {
			d.lastRemoteProfileID = ""
		}
	}
}

func (d *MeetingDiarizer) activeProfilesLocked() []SpeakerProfile {
	if len(d.excludedProfiles) == 0 {
		return d.profiles
	}
	out := make([]SpeakerProfile, 0, len(d.profiles))
	for _, p := range d.profiles {
		if !d.excludedProfiles[p.ID] {
			out = append(out, p)
		}
	}
	return out
}

// ClearSpeaker unlinks a falsely matched speaker label/profile and turns the affected
// cluster or segment into an anonymous "说话人 N" bucket. When applyToAll is true for a
// voiceprint profile, that profile is excluded for the remainder of this meeting (without
// modifying the global voiceprint library) so online matching and post-meeting RefineAll
// keep the utterances as anonymous "说话人 1/2/3" instead of snapping back to the wrong person.
func (d *MeetingDiarizer) ClearSpeaker(clusterID, segmentID, profileID string, applyToAll bool) {
	if d == nil {
		return
	}
	clusterID = strings.TrimSpace(clusterID)
	segmentID = strings.TrimSpace(segmentID)
	profileID = strings.TrimSpace(profileID)
	if profileID == "" && strings.HasPrefix(clusterID, "profile:") {
		profileID = strings.TrimPrefix(clusterID, "profile:")
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if applyToAll && profileID != "" {
		if d.excludedProfiles == nil {
			d.excludedProfiles = make(map[string]bool)
		}
		d.excludedProfiles[profileID] = true
	}

	d.nextSpkNum++
	anonCID := fmt.Sprintf("spk_%d", d.nextSpkNum)
	anonLabel := fmt.Sprintf("说话人 %d", d.nextSpkNum)

	if applyToAll {
		for _, c := range d.clusters {
			if (clusterID != "" && c.ID == clusterID) || (profileID != "" && c.ProfileID == profileID) {
				c.ID = anonCID
				c.Label = anonLabel
				c.ProfileID = ""
				c.UserPinned = false
			}
		}
		for i := range d.observations {
			obs := &d.observations[i]
			matched := (clusterID != "" && obs.ClusterID == clusterID) ||
				(profileID != "" && (obs.ProfileID == profileID || obs.ManualProfileID == profileID)) ||
				(segmentID != "" && obs.SegmentID == segmentID)
			if !matched {
				continue
			}
			obs.Speaker = anonLabel
			obs.ProfileID = ""
			obs.ClusterID = anonCID
			obs.ManualSpeaker = ""
			obs.ManualProfileID = ""
			obs.ManualCleared = false
		}
		if (clusterID != "" && d.lastRemoteClusterID == clusterID) || (profileID != "" && d.lastRemoteProfileID == profileID) {
			d.lastRemoteSpeaker = anonLabel
			d.lastRemoteClusterID = anonCID
			d.lastRemoteProfileID = ""
		}
		return
	}

	if segmentID == "" {
		return
	}
	for i := range d.observations {
		obs := &d.observations[i]
		if obs.SegmentID != segmentID {
			continue
		}
		obs.Speaker = anonLabel
		obs.ProfileID = ""
		obs.ClusterID = anonCID
		obs.ManualSpeaker = ""
		obs.ManualProfileID = ""
		obs.ManualCleared = false
		obs.PinnedByMic = false
		break
	}
}

// RenameCluster applies a mid-meeting user speaker rename (and optional profile binding)
// to an active online cluster so subsequent utterances immediately carry the new name.
func (d *MeetingDiarizer) RenameCluster(clusterID, label, profileID string) {
	if d == nil {
		return
	}
	clusterID = strings.TrimSpace(clusterID)
	label = strings.TrimSpace(label)
	profileID = strings.TrimSpace(profileID)
	if clusterID == "" || label == "" {
		return
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	for _, c := range d.clusters {
		if c.ID == clusterID || (profileID != "" && c.ProfileID == profileID) {
			c.Label = label
			c.UserPinned = true
			if profileID != "" {
				c.ProfileID = profileID
			}
		}
	}
	for i := range d.observations {
		obs := &d.observations[i]
		if obs.ClusterID == clusterID {
			obs.Speaker = label
			obs.ManualSpeaker = label
			if profileID != "" {
				obs.ProfileID = profileID
				obs.ManualProfileID = profileID
			}
		}
	}
	if d.lastRemoteClusterID == clusterID {
		d.lastRemoteSpeaker = label
		if profileID != "" {
			d.lastRemoteProfileID = profileID
		}
	}
}

// ReassignSegment detaches a single mis-clustered segment from its old cluster,
// assigns the user's label/profile to it, and recomputes the old cluster centroid cleanly.
func (d *MeetingDiarizer) ReassignSegment(segmentID, label, profileID string) {
	if d == nil {
		return
	}
	segmentID = strings.TrimSpace(segmentID)
	label = strings.TrimSpace(label)
	profileID = strings.TrimSpace(profileID)
	if segmentID == "" || label == "" {
		return
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	var oldCID string
	found := false
	for i := range d.observations {
		obs := &d.observations[i]
		if obs.SegmentID != segmentID {
			continue
		}
		found = true
		oldCID = obs.ClusterID
		obs.Speaker = label
		obs.ManualSpeaker = label
		obs.PinnedByMic = false
		if profileID != "" {
			obs.ProfileID = profileID
			obs.ManualProfileID = profileID
			obs.ClusterID = "profile:" + profileID
		} else {
			obs.ProfileID = ""
			obs.ManualProfileID = ""
			obs.ClusterID = "manual:" + segmentID
		}
		break
	}
	if !found || oldCID == "" {
		return
	}

	// Rebuild the old online cluster centroid from remaining observations so the
	// removed speaker stops polluting the old cluster.
	for idx, c := range d.clusters {
		if c.ID != oldCID {
			continue
		}
		var (
			sum    []float32
			weight float64
			count  int
		)
		for _, obs := range d.observations {
			if obs.ClusterID != oldCID || len(obs.Embedding) == 0 {
				continue
			}
			if sum == nil {
				sum = make([]float32, len(obs.Embedding))
			}
			w := math.Max(0.5, math.Min(obs.DurationSec, 6.0))
			for j, v := range obs.Embedding {
				sum[j] += v * float32(w)
			}
			weight += w
			count++
		}
		if count == 0 {
			d.clusters = append(d.clusters[:idx], d.clusters[idx+1:]...)
		} else {
			c.Sum = sum
			c.Centroid = L2Normalize(sum)
			c.TotalWeight = weight
			c.SampleCount = count
			c.CentroidUpdates = minInt(count, defaultMaxOnlineCentroidUpdates)
			if d.cache != nil {
				d.cache.PutCluster(d.sessionID, c.ID, c.Centroid, c.SampleCount)
			}
		}
		break
	}
}

// SplitChunkBySpeakerChange inspects long VAD speech chunks with sliding-window CAM++
// embeddings and splits them at speaker-change boundaries before ASR so back-to-back
// speakers without long pauses are separated cleanly. It also caps overly long single-speaker
// monologues at ~18s (cutting on natural energy dips) for responsive incremental display.
func (d *MeetingDiarizer) SplitChunkBySpeakerChange(chunk SpeechChunk) []SpeechChunk {
	var parts []SpeechChunk
	if d == nil || d.vp == nil || !d.vp.IsReady() {
		parts = []SpeechChunk{chunk}
	} else {
		parts = d.splitChunkBySpeakerChangeRec(chunk, 0)
	}
	return splitOverlongSpeechChunks(parts)
}

func splitOverlongSpeechChunks(chunks []SpeechChunk) []SpeechChunk {
	maxSamples := int(math.Round(maxSubChunkSeconds * VADSampleRate))
	targetSamples := int(math.Round(targetLongSplitSec * VADSampleRate))
	minTailSamples := int(math.Round(3.0 * VADSampleRate))
	out := make([]SpeechChunk, 0, len(chunks))
	for _, ck := range chunks {
		cur := ck
		for len(cur.PCM16)/2 > maxSamples {
			total := len(cur.PCM16) / 2
			cut := snapSplitToLowestEnergy(cur.PCM16, targetSamples, targetSamples/2, total-minTailSamples)
			if cut <= 0 || cut >= total {
				break
			}
			out = append(out, SpeechChunk{
				StartSample: cur.StartSample,
				PCM16:       cur.PCM16[:cut*2],
			})
			cur = SpeechChunk{
				StartSample: cur.StartSample + int64(cut),
				PCM16:       cur.PCM16[cut*2:],
			}
		}
		if len(cur.PCM16) > 0 {
			out = append(out, cur)
		}
	}
	return out
}

func (d *MeetingDiarizer) splitChunkBySpeakerChangeRec(chunk SpeechChunk, depth int) []SpeechChunk {
	if depth >= scdMaxSplitDepth {
		return []SpeechChunk{chunk}
	}
	totalSamples := len(chunk.PCM16) / 2
	durSec := float64(totalSamples) / float64(VADSampleRate)
	if durSec < scdMinChunkSeconds {
		return []SpeechChunk{chunk}
	}

	winSamples := int(math.Round(scdWindowSeconds * VADSampleRate))
	stepSamples := int(math.Round(scdStepSeconds * VADSampleRate))
	minSubSamples := int(math.Round(scdMinSubChunkSeconds * VADSampleRate))
	pairOffset := int(math.Round(scdWindowSeconds / scdStepSeconds))
	if winSamples <= 0 || stepSamples <= 0 || pairOffset <= 0 || totalSamples < winSamples+stepSamples*pairOffset {
		return []SpeechChunk{chunk}
	}

	var winEmbs [][]float32
	for start := 0; start+winSamples <= totalSamples; start += stepSamples {
		subPCM := chunk.PCM16[start*2 : (start+winSamples)*2]
		emb, err := d.vp.ExtractEmbedding(subPCM)
		if err != nil || len(emb) == 0 {
			winEmbs = append(winEmbs, nil)
		} else {
			winEmbs = append(winEmbs, emb)
		}
	}
	if len(winEmbs) <= pairOffset {
		return []SpeechChunk{chunk}
	}

	bestSim := 2.0
	bestSplitSample := -1
	for i := 0; i+pairOffset < len(winEmbs); i++ {
		leftEmb := winEmbs[i]
		rightEmb := winEmbs[i+pairOffset]
		if len(leftEmb) == 0 || len(rightEmb) == 0 {
			continue
		}
		splitSample := (i + pairOffset) * stepSamples
		if splitSample < minSubSamples || totalSamples-splitSample < minSubSamples {
			continue
		}
		sim := CosineSimilarity(leftEmb, rightEmb)
		if sim < bestSim {
			bestSim = sim
			bestSplitSample = splitSample
		}
	}

	if bestSplitSample <= 0 || bestSim >= scdChangeThreshold {
		return []SpeechChunk{chunk}
	}

	snapSample := snapSplitToLowestEnergy(chunk.PCM16, bestSplitSample, minSubSamples, totalSamples-minSubSamples)
	leftChunk := SpeechChunk{
		StartSample: chunk.StartSample,
		PCM16:       chunk.PCM16[:snapSample*2],
	}
	rightChunk := SpeechChunk{
		StartSample: chunk.StartSample + int64(snapSample),
		PCM16:       chunk.PCM16[snapSample*2:],
	}
	out := make([]SpeechChunk, 0, 2)
	out = append(out, d.splitChunkBySpeakerChangeRec(leftChunk, depth+1)...)
	out = append(out, d.splitChunkBySpeakerChangeRec(rightChunk, depth+1)...)
	return out
}

func snapSplitToLowestEnergy(pcm16 []byte, centerSample, minSample, maxSample int) int {
	totalSamples := len(pcm16) / 2
	if minSample < 0 {
		minSample = 0
	}
	if maxSample > totalSamples {
		maxSample = totalSamples
	}
	if minSample >= maxSample {
		return centerSample
	}
	radius := int(math.Round(scdSnapRadiusSeconds * VADSampleRate))
	lo := centerSample - radius
	if lo < minSample {
		lo = minSample
	}
	hi := centerSample + radius
	if hi > maxSample {
		hi = maxSample
	}
	frameLen := VADSampleRate / 25 // 40ms energy window
	stride := VADSampleRate / 100  // 10ms search step
	bestSample := centerSample
	bestRMS := math.MaxFloat64
	for s := lo; s <= hi; s += stride {
		winStart := s - frameLen/2
		if winStart < 0 {
			winStart = 0
		}
		winEnd := winStart + frameLen
		if winEnd > totalSamples {
			winEnd = totalSamples
		}
		if winEnd <= winStart {
			continue
		}
		rms := ComputePCM16RMS(pcm16[winStart*2 : winEnd*2])
		if rms < bestRMS {
			bestRMS = rms
			bestSample = s
		}
	}
	return bestSample
}

// AssignUtterance extracts a voiceprint for a speech segment and assigns a speaker label.
// In dual-track online calls (system track active), track=="mic" tracks the local speaker as "我"
// while still separating enrolled voices or co-located room speakers. When the system track is
// silent (offline conference room in default dual mode), track=="mic" runs full multi-speaker diarization.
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

	if track == "system" {
		d.systemTrackActive = true
	}

	if d.cache != nil && len(emb) > 0 {
		d.cache.PutSegment(d.sessionID, segmentID, emb)
	}

	// 1. Match against local enrolled speaker voiceprint library first (applies to all tracks,
	// so known speakers near the mic or in an offline conference room are recognized immediately).
	// Short (<1.5s) embeddings have higher variance, so require a stricter cosine threshold to
	// avoid falsely stamping absent colleagues onto brief filler words.
	var bestProfSim float64
	if len(emb) > 0 {
		var prof SpeakerProfile
		var matched bool
		profThresh := defaultProfileMatchThreshold
		if durSec < 1.5 {
			profThresh = defaultProfileShortMatchThresh
		}
		prof, bestProfSim, matched = matchSpeakerProfileWithScore(emb, d.activeProfilesLocked(), profThresh)
		if matched {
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
			if track != "mic" || !d.systemTrackActive {
				d.lastRemoteSpeaker = prof.Name
				d.lastRemoteClusterID = cid
				d.lastRemoteProfileID = prof.ID
				d.lastRemoteEndSec = startSec + durSec
			}
			if d.cache != nil {
				d.cache.PutCluster(d.sessionID, cid, d.computeClusterCentroidLocked(cid), d.countClusterLocked(cid))
			}
			return SpeakerAssignment{
				SegmentID:      segmentID,
				ClusterID:      cid,
				Speaker:        prof.Name,
				ProfileID:      prof.ID,
				Track:          track,
				Score:          bestProfSim,
				BestProfileSim: bestProfSim,
				DurSec:         durSec,
			}
		}
	}

	// 2. Dual-mode local mic handling ONLY when remote system audio is actively present.
	// If another speaker in the same room diverges from the primary mic speaker, fall through
	// to multi-speaker clustering instead of mislabeling everyone as "我".
	if track == "mic" && d.systemTrackActive {
		pinToSelf := false
		micSim := 1.0
		if len(emb) == 0 {
			pinToSelf = true
		} else if len(d.micAnchorCentroid) == 0 {
			pinToSelf = true
		} else {
			micSim = CosineSimilarity(emb, d.micAnchorCentroid)
			if micSim >= defaultMicAnchorThreshold {
				pinToSelf = true
			}
		}
		if pinToSelf {
			if len(emb) > 0 && (len(d.micAnchorCentroid) == 0 || (micSim >= 0.60 && durSec >= 1.2 && d.micAnchorUpdates < defaultMaxOnlineCentroidUpdates)) {
				w := float32(math.Max(0.5, math.Min(durSec, 6.0)))
				if d.micAnchorSum == nil {
					d.micAnchorSum = make([]float32, len(emb))
				}
				for j, v := range emb {
					d.micAnchorSum[j] += v * w
				}
				d.micAnchorCentroid = L2Normalize(d.micAnchorSum)
				d.micAnchorUpdates++
			}
			selfLabel := d.selfSpeakerLabelLocked()
			obs := diarizerObservation{
				SegmentID:   segmentID,
				Track:       track,
				StartSec:    startSec,
				DurationSec: durSec,
				Embedding:   emb,
				ClusterID:   "track:mic",
				Speaker:     selfLabel,
				PinnedByMic: true,
			}
			d.observations = append(d.observations, obs)
			if d.cache != nil && len(emb) > 0 {
				d.updateMicCacheLocked()
			}
			return SpeakerAssignment{
				SegmentID:      segmentID,
				ClusterID:      "track:mic",
				Speaker:        selfLabel,
				Track:          track,
				Score:          micSim,
				BestProfileSim: bestProfSim,
				BestClusterSim: micSim,
				DurSec:         durSec,
			}
		}
	}

	// 3. Short unembedded utterance fallback ("嗯", "好的") or voiceprint engine not ready.
	if len(emb) == 0 {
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
			SegmentID:      segmentID,
			ClusterID:      obs.ClusterID,
			Speaker:        obs.Speaker,
			ProfileID:      obs.ProfileID,
			Track:          track,
			BestProfileSim: bestProfSim,
			DurSec:         durSec,
		}
	}

	// 4. Match against existing online clusters with centroid-drift protection.
	bestIdx := -1
	bestSim := -1.0
	for i, c := range d.clusters {
		sim := CosineSimilarity(emb, c.Centroid)
		if sim > bestSim {
			bestSim = sim
			bestIdx = i
		}
	}

	clusterThresh := defaultOnlineClusterThreshold
	if durSec < minNewClusterSeconds {
		clusterThresh = defaultOnlineClusterShortThresh
	}

	weight := math.Max(0.5, math.Min(durSec, 6.0))
	var chosen *onlineCluster
	if bestIdx >= 0 && bestSim >= clusterThresh {
		chosen = d.clusters[bestIdx]
		chosen.SampleCount++
		// Only let high-confidence, sufficiently long utterances update the cluster centroid
		// so mixed/borderline room segments cannot drift the centroid into a black hole.
		if bestSim >= defaultOnlineCentroidUpdateThresh && durSec >= 1.2 && chosen.CentroidUpdates < defaultMaxOnlineCentroidUpdates {
			for j := range chosen.Sum {
				chosen.Sum[j] += emb[j] * float32(weight)
			}
			chosen.TotalWeight += weight
			chosen.CentroidUpdates++
			chosen.Centroid = L2Normalize(chosen.Sum)
		}
	} else if durSec < minNewClusterSeconds && len(d.clusters) > 0 {
		// Short (<1.5s) noisy utterances ("嗯/好的/对") have high CAM++ variance and must
		// never spawn dozens of singleton "说话人 N" clusters during a live meeting.
		if d.lastRemoteClusterID != "" && startSec-d.lastRemoteEndSec <= 4.0 {
			for _, c := range d.clusters {
				if c.ID == d.lastRemoteClusterID {
					chosen = c
					break
				}
			}
		}
		if chosen == nil && bestIdx >= 0 && bestSim >= defaultSingletonAbsorbThresh {
			chosen = d.clusters[bestIdx]
		}
		if chosen == nil {
			obs := diarizerObservation{
				SegmentID:   segmentID,
				Track:       track,
				StartSec:    startSec,
				DurationSec: durSec,
				Embedding:   emb,
				ClusterID:   d.lastRemoteClusterID,
				Speaker:     d.lastRemoteSpeaker,
				ProfileID:   d.lastRemoteProfileID,
			}
			d.observations = append(d.observations, obs)
			return SpeakerAssignment{
				SegmentID:      segmentID,
				ClusterID:      obs.ClusterID,
				Speaker:        obs.Speaker,
				ProfileID:      obs.ProfileID,
				Track:          track,
				Score:          bestSim,
				BestProfileSim: bestProfSim,
				BestClusterSim: bestSim,
				DurSec:         durSec,
			}
		}
	} else {
		d.nextSpkNum++
		sum := make([]float32, len(emb))
		for j := range emb {
			sum[j] = emb[j] * float32(weight)
		}
		chosen = &onlineCluster{
			ID:              fmt.Sprintf("spk_%d", d.nextSpkNum),
			Label:           fmt.Sprintf("说话人 %d", d.nextSpkNum),
			Sum:             sum,
			Centroid:        L2Normalize(sum),
			TotalWeight:     weight,
			SampleCount:     1,
			CentroidUpdates: 1,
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
		ProfileID:   chosen.ProfileID,
	}
	if chosen.UserPinned {
		obs.ManualSpeaker = chosen.Label
		obs.ManualProfileID = chosen.ProfileID
	}
	d.observations = append(d.observations, obs)
	d.lastRemoteSpeaker = chosen.Label
	d.lastRemoteClusterID = chosen.ID
	d.lastRemoteProfileID = chosen.ProfileID
	d.lastRemoteEndSec = startSec + durSec

	if d.cache != nil {
		d.cache.PutCluster(d.sessionID, chosen.ID, chosen.Centroid, chosen.SampleCount)
	}

	return SpeakerAssignment{
		SegmentID:      segmentID,
		ClusterID:      chosen.ID,
		Speaker:        chosen.Label,
		ProfileID:      chosen.ProfileID,
		Track:          track,
		Score:          bestSim,
		BestProfileSim: bestProfSim,
		BestClusterSim: bestSim,
		DurSec:         durSec,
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

	// Collect indices of remote observations that have valid embeddings and were not explicitly cleared.
	var embIdx []int
	for i, o := range d.observations {
		if !o.PinnedByMic && !o.ManualCleared && len(o.Embedding) > 0 {
			embIdx = append(embIdx, i)
		}
	}
	if len(embIdx) == 0 {
		return nil
	}

	type ahcCluster struct {
		members         []int // indices into d.observations
		firstStartSec   float64
		totalDurSec     float64
		sum             []float32
		centroid        []float32
		profileID       string
		manualSpeaker   string
		manualProfileID string
		speaker         string
		clusterID       string
	}

	mergeInto := func(dst, src *ahcCluster) {
		dst.members = append(dst.members, src.members...)
		dst.totalDurSec += src.totalDurSec
		if src.firstStartSec < dst.firstStartSec {
			dst.firstStartSec = src.firstStartSec
		}
		for k := range dst.sum {
			dst.sum[k] += src.sum[k]
		}
		dst.centroid = L2Normalize(dst.sum)
		if dst.profileID == "" {
			dst.profileID = src.profileID
		}
		if dst.manualSpeaker == "" {
			dst.manualSpeaker = src.manualSpeaker
		}
		if dst.manualProfileID == "" {
			dst.manualProfileID = src.manualProfileID
		}
	}

	clusters := make([]*ahcCluster, 0, len(embIdx))
	for _, idx := range embIdx {
		obs := d.observations[idx]
		w := float32(math.Max(0.5, math.Min(obs.DurationSec, 6.0)))
		sum := make([]float32, len(obs.Embedding))
		for k, v := range obs.Embedding {
			sum[k] = v * w
		}
		clusters = append(clusters, &ahcCluster{
			members:         []int{idx},
			firstStartSec:   obs.StartSec,
			totalDurSec:     obs.DurationSec,
			sum:             sum,
			centroid:        L2Normalize(sum),
			profileID:       obs.ProfileID,
			manualSpeaker:   obs.ManualSpeaker,
			manualProfileID: obs.ManualProfileID,
		})
	}

	canMerge := func(a, b *ahcCluster) bool {
		// Never merge two clusters explicitly anchored to two different known voiceprints
		// or two different user-renamed speakers.
		if a.profileID != "" && b.profileID != "" && a.profileID != b.profileID {
			return false
		}
		if a.manualSpeaker != "" && b.manualSpeaker != "" && !strings.EqualFold(a.manualSpeaker, b.manualSpeaker) {
			return false
		}
		return true
	}

	// Fast O(N^2) weighted centroid-linkage AHC (avoids O(N^4) blowup and outlier min-link
	// veto that previously stranded dozens of short utterances as singleton "说话人 N").
	for len(clusters) > 1 {
		bestI, bestJ := -1, -1
		bestScore := -1.0
		for i := 0; i < len(clusters); i++ {
			for j := i + 1; j < len(clusters); j++ {
				if !canMerge(clusters[i], clusters[j]) {
					continue
				}
				sc := CosineSimilarity(clusters[i].centroid, clusters[j].centroid)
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
		mergeInto(clusters[bestI], clusters[bestJ])
		clusters = append(clusters[:bestJ], clusters[bestJ+1:]...)
	}

	// Singleton absorption pass: absorb unanchored single-utterance noisy/short fragments
	// (<4s) into the nearest core speaker cluster instead of spawning "说话人 39..71 · 1".
	isCoreCluster := func(c *ahcCluster) bool {
		return len(c.members) >= 2 || c.totalDurSec >= 4.0 || c.profileID != "" || c.manualSpeaker != ""
	}
	var coreClusters, singletons []*ahcCluster
	for _, c := range clusters {
		if isCoreCluster(c) {
			coreClusters = append(coreClusters, c)
		} else {
			singletons = append(singletons, c)
		}
	}
	if len(coreClusters) > 0 && len(singletons) > 0 {
		var keptSingletons []*ahcCluster
		for _, sg := range singletons {
			bestCore := -1
			bestSim := -1.0
			for ci, core := range coreClusters {
				sc := CosineSimilarity(sg.centroid, core.centroid)
				if sc > bestSim {
					bestSim = sc
					bestCore = ci
				}
			}
			if bestCore >= 0 && bestSim >= defaultSingletonAbsorbThresh {
				mergeInto(coreClusters[bestCore], sg)
				continue
			}
			// Short (<2.2s) interjection/echo: attach to temporally nearest core utterance within 4s
			// only when embeddings aren't strongly contradictory (distinct voices score <0.22).
			if sg.totalDurSec < 2.2 {
				sgObs := d.observations[sg.members[0]]
				bestDist := 4.0
				bestNearCore := -1
				for ci, core := range coreClusters {
					if CosineSimilarity(sg.centroid, core.centroid) < 0.22 {
						continue
					}
					for _, oi := range core.members {
						other := d.observations[oi]
						dist := math.Abs(sgObs.StartSec - (other.StartSec + other.DurationSec/2))
						if dist < bestDist {
							bestDist = dist
							bestNearCore = ci
						}
					}
				}
				if bestNearCore >= 0 {
					mergeInto(coreClusters[bestNearCore], sg)
					continue
				}
			}
			keptSingletons = append(keptSingletons, sg)
		}
		clusters = append(coreClusters, keptSingletons...)
	}

	// Sort clusters chronologically by first appearance for deterministic "说话人 1, 2, 3..." numbering.
	sort.Slice(clusters, func(i, j int) bool {
		return clusters[i].firstStartSec < clusters[j].firstStartSec
	})

	profilesByID := make(map[string]SpeakerProfile, len(d.profiles))
	for _, p := range d.profiles {
		profilesByID[p.ID] = p
	}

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

		if c.manualProfileID != "" {
			if p, ok := profilesByID[c.manualProfileID]; ok {
				c.profileID = p.ID
				c.speaker = p.Name
				c.clusterID = "profile:" + p.ID
			}
		}
		if c.speaker == "" && c.manualSpeaker != "" {
			spkCounter++
			c.profileID = ""
			c.speaker = c.manualSpeaker
			c.clusterID = fmt.Sprintf("spk_%d", spkCounter)
		}
		if c.speaker == "" {
			if prof, _, ok := matchSpeakerProfileWithScore(c.centroid, d.activeProfilesLocked(), defaultProfileRefinedThresh); ok {
				c.profileID = prof.ID
				c.speaker = prof.Name
				c.clusterID = "profile:" + prof.ID
			} else {
				spkCounter++
				c.profileID = ""
				c.speaker = fmt.Sprintf("说话人 %d", spkCounter)
				c.clusterID = fmt.Sprintf("spk_%d", spkCounter)
			}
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
		if obs.PinnedByMic || obs.ManualCleared || len(obs.Embedding) > 0 {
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
	return matchSpeakerProfileWithScore(emb, profiles, threshold)
}

func matchSpeakerProfileWithScore(emb []float32, profiles []SpeakerProfile, threshold float64) (SpeakerProfile, float64, bool) {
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
		if bestSim < 0 {
			bestSim = 0
		}
		return SpeakerProfile{}, bestSim, false
	}
	if secondSim >= threshold && (bestSim-secondSim) < defaultProfileMargin {
		// Ambiguous tie between two enrolled speakers -> avoid false attribution.
		return SpeakerProfile{}, bestSim, false
	}
	return profiles[bestIdx], bestSim, true
}
