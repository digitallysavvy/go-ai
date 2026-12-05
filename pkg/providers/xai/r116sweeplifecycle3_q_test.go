package xai

import (
	"context"
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116 sweep-lifecycle3 (Q): the exit-event table of the paged batch
// results stream. The pages are served from a pipe the test controls
// (streamcontract.ServeLines): one line of the pipe per page request.

func TestR116SL3QXAIBatchResultsStreamExits(t *testing.T) {
	page := `{"results":[{"batch_request_id":"a","batch_result":{"error":{"message":"x"}}}],"pagination_token":"t"}` + "\n"
	streamcontract.RunExits(t, "xaiBatchResultsStream", streamcontract.ExitsConfig{
		Frame:     page,
		Cut:       `{"results":[{"batch_request_id":"a","batch_res`,
		Malformed: "{not json\n",
	}, func(t *testing.T, src io.ReadCloser) streamcontract.ExitsSubject {
		url, closeSrv := streamcontract.ServeLines(src)
		ctx, cancel := context.WithCancel(context.Background())
		s := newXAIBatchResultsStream(ctx, NewBatch(New(Config{APIKey: "k", BaseURL: url})), "batch_1", nil)
		var _ provider.BatchV4ItemResultStream = s
		return streamcontract.ExitsSubject{Subject: streamcontract.Subject{
			Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: closeSrv,
		}, Cancel: cancel}
	})
}
