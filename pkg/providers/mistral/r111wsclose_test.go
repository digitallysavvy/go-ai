package mistral

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// A peer that stops reading (blocked audio write) or never speaks must not
// hold Close, a ctx abort or Next of the stream (round 111).
func TestR111wscloseMistralTranscription(t *testing.T) {
	rate := 16000
	open := func(ctx context.Context, base string, src wstest.Source) (wstest.Stream, error) {
		m := NewTranscriptionModel(New(Config{APIKey: "k", BaseURL: base + "/v1"}), ModelVoxtralMiniTranscribeRealtime3)
		r, err := m.DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: src.Audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}})
		if err != nil {
			return wstest.Stream{}, err
		}
		return wstest.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}
	wstest.Blocked(t, open, `{"type":"session.created"}`, `{"type":"session.updated"}`)
	wstest.SilentPeer(t, open, `{"type":"session.created"}`, `{"type":"session.updated"}`)
}

// transcription.done ends the run, which sends the close frame (CloseNormal)
// while the audio pump's write is still blocked on a peer that stopped
// reading: Next must end, not wait behind that write.
func TestR111wscloseMistralDoneWhileAudioWriteBlocked(t *testing.T) {
	goSnap := gosnap.Take()
	srv := wstest.Deaf(t, `{"type":"session.created"}`, `{"type":"session.updated"}`)
	w := wstest.Watch(t)
	rate := 16000
	m := NewTranscriptionModel(New(Config{APIKey: "k", BaseURL: srv.URL + "/v1"}), ModelVoxtralMiniTranscribeRealtime3)
	r, err := m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{Audio: wstest.NewEndless(), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}})
	if err != nil {
		t.Fatal(err)
	}
	done := wstest.Consume(wstest.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close})
	w.WaitBlocked(t)
	srv.Send(`{"type":"transcription.done","text":""}`)
	wstest.Ended(t, "Next after transcription.done", done)
	// The run goroutine ends by itself after the close frame (nobody called
	// Close): the frame write is bounded, so no goroutine stays behind it.
	srv.Close()
	wstest.SettledSince(t, goSnap)
	wstest.Within(t, "Close", func() { _ = r.Stream.Close() })
}
