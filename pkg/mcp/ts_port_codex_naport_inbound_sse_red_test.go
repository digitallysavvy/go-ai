//go:build tsportred

package mcp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"
)

type naportRejectedSSE struct {
	ctx     context.Context
	trigger <-chan struct{}
	err     error
}

func (body naportRejectedSSE) Read([]byte) (int, error) {
	select {
	case <-body.trigger:
		return 0, body.err
	case <-body.ctx.Done():
		return 0, body.ctx.Err()
	}
}

func (body naportRejectedSSE) Close() error { return body.err }

// TS key a58d4e1a2ff2
// TS: packages/mcp/src/tool/mcp-http-transport.test.ts :: HttpMCPTransport > should handle rejected inbound SSE cancel after stream errors
func TestTSPortCodexNaportMCPReportsReadAndCancelError(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	readError := errors.New("terminated")
	trigger := make(chan struct{})
	started := make(chan struct{}, 1)
	events := make(chan error, 16)
	tr := NewHTTPTransport(HTTPTransportConfig{
		URL:                    "http://localhost:4000/mcp",
		InitialProtocolVersion: "2025-11-25",
		HTTPClient: oauthTestClient(func(req *http.Request) (*http.Response, error) {
			select {
			case started <- struct{}{}:
			default:
			}
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": {"text/event-stream"}},
				Body:       naportRejectedSSE{ctx: ctx, trigger: trigger, err: readError},
				Request:    req,
			}, nil
		}),
		OnError: func(err error) {
			select {
			case events <- err:
			default:
			}
		},
	})
	defer func() { _ = tr.CloseContext(ctx) }()
	if err := tr.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("offline inbound GET was not started")
	}
	close(trigger)
	var got []error
	select {
	case err := <-events:
		got = append(got, err)
	case <-ctx.Done():
		t.Fatal("read error was not reported")
	}
	if err := tr.CloseContext(ctx); err != nil {
		t.Fatal(err)
	}
	for len(events) > 0 {
		got = append(got, <-events)
	}
	exact := 0
	for _, err := range got {
		if err == readError {
			exact++
		}
	}
	if exact != 2 {
		t.Fatalf("same stream error reported %d times, want 2; diagnostics %v", exact, got)
	}
}

var _ io.ReadCloser = naportRejectedSSE{}
