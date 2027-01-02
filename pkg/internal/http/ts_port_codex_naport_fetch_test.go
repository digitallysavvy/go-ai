package http

import (
	"errors"
	"fmt"
	"io"
	"net"
	stdhttp "net/http"
	"syscall"
	"testing"
)

type naportFailingFetch func(*stdhttp.Request) (*stdhttp.Response, error)

func (f naportFailingFetch) RoundTrip(req *stdhttp.Request) (*stdhttp.Response, error) {
	return f(req)
}

func TestTSPortCodexNaportFetchConnectionErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		// TS key 056b1895bf55
		// TS: packages/provider-utils/src/handle-fetch-error.test.ts :: handleFetchError > bun fetch errors > should handle FailedToOpenSocket error
		{name: "FailedToOpenSocket", err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("Was there a typo in the url or port?")}},
		// TS key 3d1a93450ecf
		// TS: packages/provider-utils/src/handle-fetch-error.test.ts :: handleFetchError > bun fetch errors > should handle ConnectionRefused error
		{name: "ConnectionRefused", err: fmt.Errorf("Unable to connect. Is the computer able to access the url?: %w", syscall.ECONNREFUSED)},
		// TS key b6d4c396d554
		// TS: packages/provider-utils/src/handle-fetch-error.test.ts :: handleFetchError > bun fetch errors > should handle ConnectionClosed error
		{name: "ConnectionClosed", err: fmt.Errorf("The socket connection was closed unexpectedly: %w", io.ErrUnexpectedEOF)},
		// TS key 08f000b20689
		// TS: packages/provider-utils/src/handle-fetch-error.test.ts :: handleFetchError > browser fetch errors > should handle TypeError with "Failed to fetch" message
		{name: "FailedToFetch", err: &net.OpError{Op: "read", Net: "tcp", Err: fmt.Errorf("Failed to fetch: %w", errors.New("Network error"))}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			httpClient := &stdhttp.Client{Transport: naportFailingFetch(func(req *stdhttp.Request) (*stdhttp.Response, error) {
				defer req.Body.Close() //nolint:errcheck
				body, err := io.ReadAll(req.Body)
				if err != nil {
					return nil, err
				}
				if req.Method != stdhttp.MethodPost || req.URL.String() != "https://api.example.com/v1/chat" || string(body) != `{"prompt":"test"}` {
					t.Errorf("received %s %s with body %q", req.Method, req.URL, body)
				}
				return nil, tc.err
			})}
			client := NewClient(Config{BaseURL: "https://api.example.com", HTTPClient: httpClient})
			_, err := client.Post(t.Context(), "/v1/chat", map[string]string{"prompt": "test"})
			var apiErr *connectError
			if !errors.As(err, &apiErr) || !apiErr.IsRetryable() || !errors.Is(apiErr, tc.err) {
				t.Fatalf("expected a retryable connect error for %v, got %T %v", tc.err, err, err)
			}
		})
	}
}
