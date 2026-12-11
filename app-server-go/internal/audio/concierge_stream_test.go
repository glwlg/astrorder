package audio

import (
	"context"
	"testing"
	"time"
)

type stubVoiceprintEngine struct {
	emb []float32
	err error
}

func (s *stubVoiceprintEngine) NewVAD(opts VADConfig) (VADSession, error) {
	return NewAdaptiveVAD(opts), nil
}

func (s *stubVoiceprintEngine) ExtractEmbedding(pcm16 []byte) ([]float32, error) {
	if s.err != nil {
		return nil, s.err
	}
	return L2Normalize(s.emb), nil
}

func (s *stubVoiceprintEngine) EmbeddingDim() int { return len(s.emb) }
func (s *stubVoiceprintEngine) Close()            {}

func TestResolveOwnerVoiceprint(t *testing.T) {
	profiles := []SpeakerProfile{
		{ID: "vp_colleague", Name: "张三", Embedding: L2Normalize([]float32{0, 1, 0})},
		{ID: "vp_owner", Name: "郭路伟", Embedding: L2Normalize([]float32{1, 0, 0})},
	}

	if got := resolveOwnerVoiceprint(profiles, "vp_owner", ""); got == nil || got.ID != "vp_owner" {
		t.Fatalf("expected explicit ID match vp_owner, got %+v", got)
	}
	if got := resolveOwnerVoiceprint(profiles, "", "郭路伟"); got == nil || got.ID != "vp_owner" {
		t.Fatalf("expected ownerName match vp_owner, got %+v", got)
	}

	selfProfiles := []SpeakerProfile{
		{ID: "vp_other", Name: "李四", Embedding: L2Normalize([]float32{0, 1, 0})},
		{ID: "vp_self", Name: "我", Embedding: L2Normalize([]float32{1, 0, 0})},
	}
	if got := resolveOwnerVoiceprint(selfProfiles, "", ""); got == nil || got.ID != "vp_self" {
		t.Fatalf("expected self alias match vp_self, got %+v", got)
	}

	single := []SpeakerProfile{{ID: "vp_only", Name: "唯一声纹", Embedding: L2Normalize([]float32{1, 0, 0})}}
	if got := resolveOwnerVoiceprint(single, "", ""); got == nil || got.ID != "vp_only" {
		t.Fatalf("expected single profile fallback vp_only, got %+v", got)
	}
}

func TestVerifyOwnerVoiceprintGate(t *testing.T) {
	ownerEmb := L2Normalize([]float32{1, 0, 0, 0})
	otherEmb := L2Normalize([]float32{0, 1, 0, 0})
	owner := &SpeakerProfile{ID: "vp_owner", Name: "郭路伟", Embedding: ownerEmb}
	all := []SpeakerProfile{
		*owner,
		{ID: "vp_other", Name: "同事", Embedding: otherEmb},
	}
	pcmOneSec := make([]byte, VADSampleRate*2) // 1.0s PCM16
	pcmShort := make([]byte, VADSampleRate/2)  // 0.25s PCM16
	now := time.Now()

	// 1. Matching owner embedding passes gate
	vpMatch := &VoiceprintManager{
		state:  "ready",
		engine: &stubVoiceprintEngine{emb: []float32{0.96, 0.08, 0.05, 0}},
	}
	res := verifyOwnerVoiceprint(vpMatch, pcmOneSec, owner, all, true, time.Time{}, now)
	if !res.Accepted || !res.OwnerVerified || !res.Gated {
		t.Fatalf("expected matching owner to pass gate, got %+v", res)
	}

	// 1b. Cross-device Bluetooth earbuds (sim ~0.42) also passes calibrated threshold (0.36)
	vpEarbuds := &VoiceprintManager{
		state:  "ready",
		engine: &stubVoiceprintEngine{emb: []float32{0.42, 0.12, 0.89, 0.10}},
	}
	res = verifyOwnerVoiceprint(vpEarbuds, pcmOneSec, owner, all, true, time.Time{}, now)
	if !res.Accepted || !res.OwnerVerified || !res.Gated {
		t.Fatalf("expected cross-device earbuds owner (sim~0.42) to pass gate, got %+v", res)
	}

	// 2. Non-owner / stranger embedding is rejected cleanly
	vpOther := &VoiceprintManager{
		state:  "ready",
		engine: &stubVoiceprintEngine{emb: []float32{0.05, 0.98, 0.02, 0}},
	}
	res = verifyOwnerVoiceprint(vpOther, pcmOneSec, owner, all, true, time.Time{}, now)
	if res.Accepted || res.Reason != "voiceprint_mismatch" || res.MatchedSpeaker != "同事" {
		t.Fatalf("expected non-owner rejection matched to 同事, got %+v", res)
	}

	// 3. Short unverified blip is skipped unless within recent owner followup window
	res = verifyOwnerVoiceprint(vpMatch, pcmShort, owner, all, true, time.Time{}, now)
	if res.Accepted || res.Reason != "too_short_unverified" {
		t.Fatalf("expected cold short blip rejected, got %+v", res)
	}
	res = verifyOwnerVoiceprint(vpMatch, pcmShort, owner, all, true, now.Add(-2*time.Second), now)
	if !res.Accepted || !res.OwnerVerified || res.Reason != "short_followup" {
		t.Fatalf("expected warm short followup accepted, got %+v", res)
	}

	// 4. Graceful pass-through when voiceprint engine not ready or gate disabled
	vpOff := &VoiceprintManager{state: "disabled"}
	res = verifyOwnerVoiceprint(vpOff, pcmOneSec, owner, all, true, time.Time{}, now)
	if !res.Accepted || res.Gated {
		t.Fatalf("expected ungated fallback when voiceprint engine disabled, got %+v", res)
	}

	// Sanity check unused context import is not needed
	_ = context.Background()
}

func TestClaimNativeConciergeStreamEvictsPreviousAndMeetingPreempts(t *testing.T) {
	svc := &Service{
		activeStreams: make(map[int]context.CancelFunc),
	}

	ctx1, cancel1 := context.WithCancel(context.Background())
	release1 := svc.claimNativeConciergeStream(ctx1, cancel1)
	done1 := make(chan struct{})
	go func() {
		<-ctx1.Done()
		time.Sleep(25 * time.Millisecond)
		release1()
		close(done1)
	}()

	// Claiming a second native concierge stream must cancel the first and wait
	// until the first has released its native WASAPI capture slot.
	ctx2, cancel2 := context.WithCancel(context.Background())
	release2 := svc.claimNativeConciergeStream(ctx2, cancel2)
	select {
	case <-done1:
	default:
		t.Fatal("expected second native concierge claim to wait for first stream release")
	}
	if ctx1.Err() == nil {
		t.Fatal("expected first native concierge stream context to be cancelled")
	}

	// Starting a meeting stream must immediately preempt the active native concierge mic.
	_, cancelMeeting := context.WithCancel(context.Background())
	_, unregisterMeeting := svc.registerMeetingStream(cancelMeeting)
	if ctx2.Err() == nil {
		t.Fatal("expected meeting stream registration to cancel active native concierge stream")
	}
	release2()
	unregisterMeeting()
}
