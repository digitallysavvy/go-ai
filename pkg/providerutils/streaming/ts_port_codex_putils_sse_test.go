package streaming

import (
	"errors"
	"io"
	"strings"
	"testing"
)

// TS: packages/provider-utils/src/parse-json-event-stream.test.ts :: parseJsonEventStream > should fail and cancel the stream when $name exceeds the maximum event size
func TestCodexPutilsSSELimitClosesBody(t *testing.T) {
	const mib = 1024 * 1024
	for _, tc := range []struct{ name, first, repeated string }{
		{"Line", "data: ", strings.Repeat(" ", mib)},
		{"Event", "data: {\n", "data: " + strings.Repeat(" ", mib) + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &codexPutilsSSEBody{chunks: 81, first: tc.first, repeated: tc.repeated}
			got, err := NewSSEParser(body).Next()
			var size *SSEParseError
			if got != nil || !errors.As(err, &size) || size.Type != "max-buffer-size-exceeded" {
				t.Fatalf("event = %v, error = %v; want max-buffer-size-exceeded", got, err)
			}
			if !body.closed || body.sent <= 64*mib || body.sent >= 72*mib {
				t.Fatalf("closed = %t, sent = %d; want closed after >64 MiB and before 72 MiB", body.closed, body.sent)
			}
		})
	}
}

type codexPutilsSSEBody struct {
	chunks          int
	first, repeated string
	pending         *strings.Reader
	sent            int
	closed          bool
}

func (b *codexPutilsSSEBody) Read(p []byte) (int, error) {
	if b.pending == nil || b.pending.Len() == 0 {
		if b.chunks == 0 {
			return 0, io.EOF
		}
		chunk := b.repeated
		if b.chunks == 81 {
			chunk = b.first
		}
		b.chunks--
		b.pending = strings.NewReader(chunk)
	}
	n, err := b.pending.Read(p)
	b.sent += n
	return n, err
}

func (b *codexPutilsSSEBody) Close() error {
	b.closed = true
	return nil
}
