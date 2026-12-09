package audio

import (
	"context"
	"testing"
)

func TestHasActiveMeetingStreamExcludesConciergeStreams(t *testing.T) {
	svc := &Service{
		activeStreams: make(map[int]context.CancelFunc),
	}

	// Concierge / dictation stream registers as active local stream, NOT meeting silence!
	_, cancelConcierge := context.WithCancel(context.Background())
	_, unregConcierge := svc.registerStream(cancelConcierge)
	if !svc.HasActiveLocalStream() {
		t.Fatal("expected HasActiveLocalStream=true for concierge stream")
	}
	if svc.HasActiveMeetingStream() {
		t.Fatal("expected HasActiveMeetingStream=false for concierge stream so avatar replies are not silenced")
	}

	// Actual meeting recording stream triggers HasActiveMeetingStream=true
	_, cancelMeeting := context.WithCancel(context.Background())
	_, unregMeeting := svc.registerMeetingStream(cancelMeeting)
	if !svc.HasActiveMeetingStream() {
		t.Fatal("expected HasActiveMeetingStream=true while meeting recording stream is active")
	}

	// Unregistering meeting stream clears meeting silence even if concierge stream remains open
	unregMeeting()
	if svc.HasActiveMeetingStream() {
		t.Fatal("expected HasActiveMeetingStream=false after meeting stream ends")
	}
	if !svc.HasActiveLocalStream() {
		t.Fatal("expected concierge local stream still tracked")
	}
	unregConcierge()
	if svc.HasActiveLocalStream() {
		t.Fatal("expected HasActiveLocalStream=false after all streams end")
	}
}
