//go:build tsportred

package providerutils_test

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS: packages/provider-utils/src/read-response-with-size-limit.test.ts :: readResponseWithSizeLimit > onChunk > should enforce the limit before passing a chunk on
// Red under tag tsportred (reported, not fixed; fileutil is outside the providers area).
// Chunks of 4 bytes, 15 bytes, limit 10: TS passes two chunks (8 bytes) and
// rejects before the third (12 > 10). DownloadToWriter copies through
// io.LimitReader(body, MaxSize+1), so the writer also receives the chunk that
// crosses the limit (up to MaxSize+1 bytes in total) before the error.
func TestTSPortDownloadToWriterEnforcesLimitBeforePassingChunkOn(t *testing.T) {
	tr, body := tsPortChunkedTransport(make([]byte, 15), "")
	w := &tsPortChunkWriter{}
	opts := tsPortBlobOptions(tr)
	opts.MaxSize = 10
	err := fileutil.DownloadToWriter(context.Background(), "http://example.com/file", w, opts)
	if !providererrors.IsDownloadError(err) {
		t.Fatalf("error = %v, want a DownloadError", err)
	}
	if len(w.writes) != 2 {
		t.Fatalf("writer called %d times (%d bytes), want 2 times", len(w.writes), len(w.all()))
	}
	if !body.wasClosed() {
		t.Fatal("body was not closed")
	}
}
