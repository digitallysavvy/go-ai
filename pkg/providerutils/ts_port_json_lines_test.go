package providerutils_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// TS createJsonLinesResponseHandler (response-handler.ts) maps to Go
// providerutils.NewJSONLinesScanner (row splitting and the maxLineBytes limit),
// JSONLinesScanError (the oversized-row DownloadError), JSONLineIsBlank (skipped
// rows) and BatchResultDownloads.ResolveMaxLineBytes (limit validation). The
// per-row JSON parse and the body close happen at the provider call site in Go,
// so these cases assert the scanner rows and the error; each row is parsed with
// encoding/json here as the call sites do. JS async iteration is a Go scan loop.

const tsPortJSONLinesDefault = 64 * 1024 * 1024

// tsPortChunkReader returns each chunk from its own Read call (TS enqueue).
type tsPortChunkReader struct {
	chunks [][]byte
	reads  int
}

func (r *tsPortChunkReader) Read(p []byte) (int, error) {
	if len(r.chunks) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.chunks[0])
	if n < len(r.chunks[0]) {
		r.chunks[0] = r.chunks[0][n:]
	} else {
		r.chunks = r.chunks[1:]
	}
	r.reads++
	return n, nil
}

func tsPortScanRows(r io.Reader, limit int) (rows []string, err error) {
	sc := providerutils.NewJSONLinesScanner(r, limit)
	for sc.Scan() {
		if providerutils.JSONLineIsBlank(sc.Bytes()) {
			continue
		}
		rows = append(rows, sc.Text())
	}
	return rows, sc.Err()
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonLinesResponseHandler > rejects an invalid maxLineBytes: %s
func TestTSPortJSONLinesRejectsInvalidMaxLineBytes(t *testing.T) {
	// TS values 0, -1, 1.5, NaN, Infinity, MAX_SAFE_INTEGER+1. Go MaxLineBytes
	// is an int: -1 and 2^53 are expressible and rejected; 1.5, NaN and
	// Infinity are not; 0 means "unset" in Go (default limit), a documented
	// difference, so that TS case is not asserted.
	values := []int{-1}
	if big := int64(1) << 53; int64(int(big)) == big {
		// 2^53 is only expressible where int is 64 bits.
		values = append(values, int(big))
	}
	for _, v := range values {
		_, err := providerutils.BatchResultDownloads{MaxLineBytes: v}.ResolveMaxLineBytes()
		if err == nil || !strings.Contains(err.Error(), "maxLineBytes must be a positive safe integer.") {
			t.Errorf("MaxLineBytes %d: error = %v, want maxLineBytes must be a positive safe integer.", v, err)
		}
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonLinesResponseHandler > applies a custom byte limit of %s to each UTF-8 row
func TestTSPortJSONLinesCustomByteLimitAppliesToEachUTF8Row(t *testing.T) {
	const body = "\"é\"\n\"é\"\n"
	t.Run("limit 3 rejects", func(t *testing.T) {
		_, err := tsPortScanRows(strings.NewReader(body), 3)
		var de *providererrors.DownloadError
		if !errors.As(providerutils.JSONLinesScanError(err, "test-url", 3), &de) {
			t.Fatalf("error = %v, want a DownloadError", err)
		}
	})
	t.Run("limit 4 accepts", func(t *testing.T) {
		rows, err := tsPortScanRows(strings.NewReader(body), 4)
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		var got []string
		for _, row := range rows {
			var s string
			if err := json.Unmarshal([]byte(row), &s); err != nil {
				t.Fatalf("row %q: %v", row, err)
			}
			got = append(got, s)
		}
		if len(got) != 2 || got[0] != "é" || got[1] != "é" {
			t.Fatalf("rows = %q, want [é é]", got)
		}
	})
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonLinesResponseHandler > allows raising the limit above the default
func TestTSPortJSONLinesAllowsRaisingLimitAboveDefault(t *testing.T) {
	limit, err := providerutils.BatchResultDownloads{MaxLineBytes: tsPortJSONLinesDefault + 1}.ResolveMaxLineBytes()
	if err != nil || limit != tsPortJSONLinesDefault+1 {
		t.Fatalf("ResolveMaxLineBytes = %d, %v; want %d", limit, err, tsPortJSONLinesDefault+1)
	}
	rows, err := tsPortScanRows(strings.NewReader("{}"), limit)
	if err != nil || len(rows) != 1 || rows[0] != "{}" {
		t.Fatalf("rows = %q, %v; want [{}] then done", rows, err)
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonLinesResponseHandler > rejects an oversized %s line across chunks and cancels the body
func TestTSPortJSONLinesRejectsOversizedLineAcrossChunks(t *testing.T) {
	// Not asserted: body cancellation, the cancel() throw and the stream lock
	// (JS ReadableStream API); a Go scanner never closes its reader, the call
	// site does. The reader is checked to stop before the last chunk.
	const limit = 64
	for _, encoding := range []string{"ASCII", "UTF-8"} {
		t.Run(encoding, func(t *testing.T) {
			chunk := bytes.Repeat([]byte{65}, 16)
			if encoding == "UTF-8" {
				chunk = bytes.Repeat([]byte{0xc3, 0xb1}, 8)
			}
			r := &tsPortChunkReader{}
			for i := 0; i < 6; i++ {
				r.chunks = append(r.chunks, append([]byte(nil), chunk...))
			}
			_, err := tsPortScanRows(r, limit)
			err = providerutils.JSONLinesScanError(err, "test-url", limit)
			var de *providererrors.DownloadError
			if !errors.As(err, &de) {
				t.Fatalf("error = %v, want a DownloadError", err)
			}
			if de.URL != "test-url" || de.Message != "JSON Lines response exceeded maximum line size of 64 bytes." {
				t.Fatalf("DownloadError = %#v", de)
			}
			if r.reads >= 6 {
				t.Fatalf("read %d chunks, want the scan to stop before the last", r.reads)
			}
		})
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonLinesResponseHandler > rejects an oversized line in one chunk (trailing newline: %s)
func TestTSPortJSONLinesRejectsOversizedLineInOneChunk(t *testing.T) {
	for _, trailingNewline := range []bool{true, false} {
		n := tsPortJSONLinesDefault + 1
		if trailingNewline {
			n++
		}
		data := bytes.Repeat([]byte{32}, n)
		copy(data[tsPortJSONLinesDefault-1:], "{}")
		if trailingNewline {
			data[len(data)-1] = 10
		}
		_, err := tsPortScanRows(bytes.NewReader(data), tsPortJSONLinesDefault)
		var de *providererrors.DownloadError
		if !errors.As(providerutils.JSONLinesScanError(err, "test-url", tsPortJSONLinesDefault), &de) {
			t.Errorf("trailing newline %v: error = %v, want a DownloadError", trailingNewline, err)
		}
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonLinesResponseHandler > accepts a line at the byte limit (trailing newline: %s)
func TestTSPortJSONLinesAcceptsLineAtByteLimit(t *testing.T) {
	const limit = 64
	for _, trailingNewline := range []bool{true, false} {
		n := limit
		if trailingNewline {
			n++
		}
		data := bytes.Repeat([]byte{32}, n)
		copy(data[limit-2:], "{}")
		if trailingNewline {
			data[len(data)-1] = 10
		}
		rows, err := tsPortScanRows(bytes.NewReader(data), limit)
		if err != nil || len(rows) != 1 {
			t.Fatalf("trailing newline %v: rows = %q, %v; want one row then done", trailingNewline, rows, err)
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(rows[0]), &v); err != nil || len(v) != 0 {
			t.Fatalf("trailing newline %v: row %q parsed to %v, %v; want {}", trailingNewline, rows[0], v, err)
		}
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonLinesResponseHandler > accepts a chunk larger than the limit when each line is below the limit
func TestTSPortJSONLinesAcceptsChunkLargerThanLimitWhenEachLineIsBelow(t *testing.T) {
	const limit, lineBytes = 64, 8
	data := bytes.Repeat([]byte{32}, 9*lineBytes)
	for i := 1; i <= 9; i++ {
		copy(data[i*lineBytes-3:], "{}\n")
	}
	rows, err := tsPortScanRows(bytes.NewReader(data), limit)
	if err != nil || len(rows) != 9 {
		t.Fatalf("rows = %d, %v; want 9", len(rows), err)
	}
	for _, row := range rows {
		var v map[string]any
		if err := json.Unmarshal([]byte(row), &v); err != nil || len(v) != 0 {
			t.Fatalf("row %q parsed to %v, %v; want {}", row, v, err)
		}
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonLinesResponseHandler > parses JSON lines across byte boundaries
func TestTSPortJSONLinesParsesAcrossByteBoundaries(t *testing.T) {
	// Not asserted: result.responseHeaders (handler-level; the scanner has none).
	data := []byte("{\"id\":\"first\",\"text\":\"café\"}\r\n\n{\"id\":\"second\",\"text\":\"done\"}")
	r := &tsPortChunkReader{chunks: [][]byte{data[:24], data[24:27], data[27:]}}
	rows, err := tsPortScanRows(r, tsPortJSONLinesDefault)
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows = %q, %v; want 2 rows (the blank line skipped)", rows, err)
	}
	want := []map[string]string{{"id": "first", "text": "café"}, {"id": "second", "text": "done"}}
	for i, row := range rows {
		var v map[string]string
		if err := json.Unmarshal([]byte(row), &v); err != nil || v["id"] != want[i]["id"] || v["text"] != want[i]["text"] {
			t.Fatalf("row %d %q parsed to %v, %v; want %v", i, row, v, err, want[i])
		}
	}
}
