package googlevertex

import (
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS google-vertex-gemini-transcription-model.test.ts 'completes each segment
// on generationComplete ...' asserts the whole part sequence, not only the
// finals and the text.
func TestR100provg4LiveSegmentPartSequence(t *testing.T) {
	l := portprovgStartLive(t, nil, 0)
	l.pushAudio(5)
	l.send(`{"voiceActivity":{"type":"ACTIVITY_START","audioOffset":"0.280s"}}`)
	l.send(`{"serverContent":{"inputTranscription":{"text":"It was delivered into Earth orbit"}}}`)
	l.send(`{"serverContent":{"generationComplete":true}}`)
	l.send(`{"voiceActivity":{"type":"ACTIVITY_END","audioOffset":"2s"}}`)
	l.send(`{"voiceActivity":{"type":"ACTIVITY_START","audioOffset":"3s"}}`)
	time.Sleep(50 * time.Millisecond)
	l.closeAudio("audioStreamEnd")
	l.send(`{"serverContent":{"inputTranscription":{"text":"on October 18th, 1989."}}}`)
	l.send(`{"serverContent":{"generationComplete":true}}`)
	l.send(`{"voiceActivity":{"type":"ACTIVITY_END","audioOffset":"5s"}}`)
	finish := l.finish()
	l.partsMu.Lock()
	defer l.partsMu.Unlock()
	var seq []string
	for _, p := range l.parts {
		switch p.Type {
		case provider.TranscriptionStreamPartTypeDelta:
			seq = append(seq, p.Type+":"+p.ID+":"+p.Delta)
		case provider.TranscriptionStreamPartTypeFinal:
			seq = append(seq, p.Type+":"+p.ID+":"+p.Text)
		default:
			seq = append(seq, p.Type)
		}
	}
	want := []string{
		"stream-start",
		"transcript-delta:google-segment-0:It was delivered into Earth orbit",
		"transcript-final:google-segment-0:It was delivered into Earth orbit",
		"transcript-delta:google-segment-1:on October 18th, 1989.",
		"transcript-final:google-segment-1:on October 18th, 1989.",
		"finish",
	}
	if !reflect.DeepEqual(seq, want) {
		t.Fatalf("parts = %v", seq)
	}
	if len(l.parts[0].Warnings) != 0 || len(finish.Segments) != 0 || finish.Language != "" || finish.DurationInSeconds != nil {
		t.Fatalf("stream-start %+v finish %+v", l.parts[0], finish)
	}
}
