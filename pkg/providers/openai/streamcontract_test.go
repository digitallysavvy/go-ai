package openai

import (
	"testing"

	"context"
	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
	"net/http"
	"net/http/httptest"
	"sync"
)

// TestStreamCloseContract runs the shared Close / Next / cancel contract (W10,
// pkg/internal/streamcontract) over the stream types of this package listed in
// pkg/internal/registrylint/streams.tsv. Reproduce one type with
// go test -race -run 'StreamCloseContract/<type>' ./pkg/providers/openai/
func TestStreamCloseContract(t *testing.T) {
	streamcontract.Run(t, "completionStream", func(t *testing.T) streamcontract.Subject {
		body, _, release := streamcontract.PipeBody()
		s := &completionStream{reader: body, parser: streaming.NewSSEParser(body)}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: release}
	})
	streamcontract.Run(t, "openAIStream", func(t *testing.T) streamcontract.Subject {
		body, _, release := streamcontract.PipeBody()
		s := &openAIStream{reader: body, parser: streaming.NewSSEParser(body), toolCallTracker: streaming.NewStreamingToolCallTracker()}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: release}
	})
	streamcontract.Run(t, "responsesStream", func(t *testing.T) streamcontract.Subject {
		body, _, release := streamcontract.PipeBody()
		s := &responsesStream{reader: body, parser: streaming.NewSSEParser(body)}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: release}
	})
	streamcontract.Run(t, "openAIRealtimeSpeechTranslationStream", func(t *testing.T) streamcontract.Subject {
		s := &openAIRealtimeSpeechTranslationStream{Session: wsutil.NewSession[provider.SpeechTranslationStreamPart](context.Background())}
		go func() { defer s.CloseParts(); <-s.Context().Done() }()
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: func() { _ = s.Close() }}
	})
	streamcontract.Run(t, "openAIRealtimeTranscriptionStream", func(t *testing.T) streamcontract.Subject {
		s := &openAIRealtimeTranscriptionStream{Session: wsutil.NewSession[provider.TranscriptionStreamPart](context.Background())}
		go func() { defer s.CloseParts(); <-s.Context().Done() }()
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: func() { _ = s.Close() }}
	})
	streamcontract.Run(t, "openAIBatchResultsStream", func(t *testing.T) streamcontract.Subject {
		// A server that sends the file's headers and then goes quiet, so Next
		// blocks reading the body of the current file.
		hold := make(chan struct{})
		var once sync.Once
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			select {
			case <-hold:
			case <-r.Context().Done():
			}
		}))
		s := newOpenAIBatchResultsStream(context.Background(), NewBatch(New(Config{APIKey: "k", BaseURL: srv.URL})), []string{"file_1"}, nil)
		release := func() {
			once.Do(func() { close(hold); srv.Close() })
		}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: release}
	},
		streamcontract.KnownDefect(streamcontract.CaseNextAfterClose, "th-J-D3, see cr-th-J.md: Close reads rc while Next writes it (data race); Close before the first Next does not stop it"),
		streamcontract.KnownDefect(streamcontract.CaseCloseInsideLoop, "th-J-D3, see cr-th-J.md: Close reads rc while Next writes it (data race); Close before the first Next does not stop it"),
		streamcontract.KnownDefect(streamcontract.CaseCloseReleasesNext, "th-J-D3, see cr-th-J.md: Close reads rc while Next writes it (data race); Close before the first Next does not stop it"),
		streamcontract.KnownDefect(streamcontract.CaseConcurrent, "th-J-D3, see cr-th-J.md: Close reads rc while Next writes it (data race); Close before the first Next does not stop it"))
}
