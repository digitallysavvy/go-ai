package gateway

import (
	"testing"

	"bufio"
	"context"
	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
)

// TestStreamCloseContract runs the shared Close / Next / cancel contract (W10,
// pkg/internal/streamcontract) over the stream types of this package listed in
// pkg/internal/registrylint/streams.tsv. Reproduce one type with
// go test -race -run 'StreamCloseContract/<type>' ./pkg/providers/gateway/
func TestStreamCloseContract(t *testing.T) {
	streamcontract.Run(t, "gatewayBatchResultsStream", func(t *testing.T) streamcontract.Subject {
		body, _, release := streamcontract.PipeBody()
		s := &gatewayBatchResultsStream{scanner: bufio.NewScanner(body), body: body, maxLineBytes: 1 << 20}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: release}
	})
	streamcontract.Run(t, "gatewayTextStream", func(t *testing.T) streamcontract.Subject {
		body, _, release := streamcontract.PipeBody()
		s := &gatewayTextStream{parser: streaming.NewSSEParser(body), body: body}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: release}
	})
	streamcontract.Run(t, "gatewaySpeechStream", func(t *testing.T) streamcontract.Subject {
		s := &gatewaySpeechStream{Session: wsutil.NewSession[provider.SpeechStreamPart](context.Background())}
		go func() { defer s.CloseParts(); <-s.Context().Done() }()
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: func() { _ = s.Close() }}
	})
	streamcontract.Run(t, "gatewayTranscriptionStream", func(t *testing.T) streamcontract.Subject {
		s := &gatewayTranscriptionStream{Session: wsutil.NewSession[provider.TranscriptionStreamPart](context.Background())}
		go func() { defer s.CloseParts(); <-s.Context().Done() }()
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: func() { _ = s.Close() }}
	})
}
