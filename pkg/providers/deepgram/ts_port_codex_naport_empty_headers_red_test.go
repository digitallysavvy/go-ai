//go:build tsportred

package deepgram

import "testing"

// TS key da795acb12d0
// TS: packages/deepgram/src/deepgram-streaming-transcription.test.ts :: Deepgram streaming transcription > omits undefined headers before resolving the authentication scheme
func TestTSPortCodexNaportDeepgramOmitsUnsetHandshakeHeaders(t *testing.T) {
	p := New(Config{APIKey: r110s3FakeSecret("test-", "key")})
	m, err := p.TranscriptionModel("nova-3")
	if err != nil {
		t.Fatal(err)
	}
	// These are the two undefined call header overrides, represented by
	// empty strings in the Go WebSocket API. Inspect the auth resolution
	// DoStream uses before it dials, without opening a connection.
	headers, protocols, err := m.(*TranscriptionModel).streamingHandshake(map[string]string{
		"authorization": "",
		"X-Optional":    "",
	})
	if err != nil {
		t.Fatalf("undefined headers should be removed before resolving auth, got %v", err)
	}
	if protocols != nil {
		t.Fatalf("protocols = %v, want undefined", protocols)
	}
	for _, name := range []string{"authorization", "x-optional"} {
		if _, present := headers[name]; present {
			t.Errorf("handshake header %s = %q, want absent", name, headers[name])
		}
	}
}
