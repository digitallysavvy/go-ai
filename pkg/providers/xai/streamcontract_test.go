package xai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
)

// TestStreamCloseContract runs the shared Close / Next / cancel contract (W10,
// pkg/internal/streamcontract) over the stream types of this package listed in
// pkg/internal/registrylint/streams.tsv. Reproduce one type with
// go test -race -run 'StreamCloseContract/<type>' ./pkg/providers/xai/
func TestStreamCloseContract(t *testing.T) {
	streamcontract.Run(t, "xaiResponsesStream", func(t *testing.T) streamcontract.Subject {
		body, _, release := streamcontract.PipeBody()
		s := &xaiResponsesStream{reader: body, parser: streaming.NewSSEParser(body), toolAccum: map[int]*xaiResponsesToolAccum{}, itemTypes: map[int]string{}}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: release}
	})
	streamcontract.Run(t, "xaiTranscriptionStream", func(t *testing.T) streamcontract.Subject {
		s := &xaiTranscriptionStream{Session: wsutil.NewSession[provider.TranscriptionStreamPart](context.Background())}
		go func() { defer s.CloseParts(); <-s.Context().Done() }()
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: func() { _ = s.Close() }}
	})
	streamcontract.Run(t, "xaiBatchResultsStream", func(t *testing.T) streamcontract.Subject {
		s := &xaiBatchResultsStream{ctx: context.Background(), batch: NewBatch(New(Config{APIKey: "k"})), buffer: make([]xaiBatchResultWire, 50), done: true}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Finite: true}
	})
	streamcontract.Run(t, "xaiBatchResultsStream_pageFetch", func(t *testing.T) streamcontract.Subject {
		// A server that sends the page's headers and then goes quiet, so Next
		// blocks fetching the first page of results.
		hold := make(chan struct{})
		var once sync.Once
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			select {
			case <-hold:
			case <-r.Context().Done():
			}
		}))
		s := newXAIBatchResultsStream(context.Background(), NewBatch(New(Config{APIKey: "k", BaseURL: srv.URL})), "batch_1", nil)
		release := func() { once.Do(func() { close(hold); srv.Close() }) }
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: release}
	})
}
