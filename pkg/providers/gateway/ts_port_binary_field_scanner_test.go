package gateway

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ported from packages/provider-utils/src/json-binary-field-scanner.test.ts.
// Go idiom for every case: the scanner is the unexported
// jsonBinaryFieldScanner (compileBinaryFieldPaths, push, finish); a TS
// Map<string, Uint8Array> is map[string][]byte; JSON.parse is json.Unmarshal
// into any (numbers are float64); toEqual on a Uint8Array is bytes.Equal
// (bfsEqual). TS replaceBinaryFieldPlaceholders has no Go counterpart: the
// placeholders are replaced by a whole-string map lookup in
// ImageModel.convertStreamingResponse, and the tests use the test-local
// bfsReplace (a deep replace of strings that are keys of the map) to compare
// parsed documents. JSON.stringify is bfsJS (insertion-ordered objects, no
// HTML escaping).

var (
	bfsIMAGES = []string{"images[*]"}
	bfsFILES  = []string{"content[*].data.data"}
	// Chunk sizes that put chunk boundaries at every position of a group of
	// four, around escape sequences, and far beyond the body.
	bfsChunkSizes = []int{1, 2, 3, 4, 5, 7, 8, 13, 64, 1021, 64 * 1024}
	bfsRefPattern = regexp.MustCompile(`ref \d+-\d+`)
)

func bfsRandom(seed uint32) func() float64 {
	state := seed
	if state == 0 {
		state = 1
	}
	return func() float64 {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		return float64(state) / 4294967296.0
	}
}

func bfsRandomBytes(length int, seed uint32) []byte {
	random := bfsRandom(seed)
	out := make([]byte, length)
	for i := range out {
		out[i] = byte(math.Floor(random() * 256))
	}
	return out
}

func bfsB64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

func bfsBase64Of(length int, seed uint32) string { return bfsB64(bfsRandomBytes(length, seed)) }

type bfsKV struct {
	K string
	V any
}
type bfsObj []bfsKV

// bfsJS is JSON.stringify for insertion-ordered objects.
func bfsJS(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case string:
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(x)
		return strings.TrimSuffix(buf.String(), "\n")
	case []any:
		parts := make([]string, len(x))
		for i, item := range x {
			parts[i] = bfsJS(item)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case bfsObj:
		parts := make([]string, len(x))
		for i, kv := range x {
			parts[i] = bfsJS(kv.K) + ":" + bfsJS(kv.V)
		}
		return "{" + strings.Join(parts, ",") + "}"
	}
	panic(fmt.Sprintf("bfsJS: unsupported %T", v))
}

func bfsScanWith(t *testing.T, paths []string, minBytes int, chunks [][]byte) (string, map[string][]byte) {
	t.Helper()
	compiled, err := compileBinaryFieldPaths(paths)
	if err != nil {
		t.Fatalf("compileBinaryFieldPaths(%q) error = %v", paths, err)
	}
	scanner := newJSONBinaryFieldScanner(compiled, minBytes)
	for _, chunk := range chunks {
		scanner.push(chunk)
	}
	return scanner.finish()
}

func bfsSplit(b []byte, size int) [][]byte {
	var chunks [][]byte
	for at := 0; at < len(b); at += size {
		chunks = append(chunks, b[at:min(at+size, len(b))])
	}
	return chunks
}

type bfsOpts struct {
	paths     []string
	chunkSize int
	minBytes  int
}

func (o bfsOpts) withDefaults() bfsOpts {
	if o.paths == nil {
		o.paths = bfsIMAGES
	}
	if o.chunkSize == 0 {
		o.chunkSize = 64 * 1024
	}
	if o.minBytes == 0 {
		o.minBytes = 8
	}
	return o
}

// bfsScan is the TS scan helper (defaults: images[*], 64 KiB chunks, minBytes 8).
func bfsScan(t *testing.T, body []byte, o bfsOpts) (string, map[string][]byte) {
	t.Helper()
	o = o.withDefaults()
	return bfsScanWith(t, o.paths, o.minBytes, bfsSplit(body, o.chunkSize))
}

// bfsReplace is the test-local deep replace of strings that are keys of binaries.
func bfsReplace(v any, binaries map[string][]byte) any {
	switch x := v.(type) {
	case string:
		if data, ok := binaries[x]; ok {
			return data
		}
		return x
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = bfsReplace(item, binaries)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[k] = bfsReplace(item, binaries)
		}
		return out
	}
	return v
}

func bfsEqual(a, b any) bool {
	switch x := a.(type) {
	case []byte:
		y, ok := b.([]byte)
		return ok && bytes.Equal(x, y)
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !bfsEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok || !bfsEqual(v, w) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(a, b)
}

func bfsParseText(t *testing.T, text string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("JSON.parse of skeleton failed: %v\n%.200s", err, text)
	}
	return v
}

func bfsParseScanned(t *testing.T, body []byte, o bfsOpts) any {
	t.Helper()
	text, binaries := bfsScan(t, body, o)
	return bfsReplace(bfsParseText(t, text), binaries)
}

func bfsWantEqual(t *testing.T, got, want any) {
	t.Helper()
	if !bfsEqual(got, want) {
		gj, _ := json.Marshal(got)
		wj, _ := json.Marshal(want)
		t.Fatalf("value = %.300s\nwant  = %.300s", gj, wj)
	}
}

func bfsOnlyBinary(t *testing.T, binaries map[string][]byte) (string, []byte) {
	t.Helper()
	if len(binaries) != 1 {
		t.Fatalf("binaries = %d, want 1", len(binaries))
	}
	for k, v := range binaries {
		return k, v
	}
	return "", nil
}

// bfsKeys returns the placeholders sorted by position in text.
func bfsKeys(text string, binaries map[string][]byte) []string {
	keys := make([]string, 0, len(binaries))
	for k := range binaries {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return strings.Index(text, keys[i]) < strings.Index(text, keys[j]) })
	return keys
}

func bfsArr(items ...any) []any { return items }

// ---- compileBinaryFieldPaths ----

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: compileBinaryFieldPaths > accepts %s
func TestTSPortBinaryFieldCompileAccepts(t *testing.T) {
	for _, path := range []string{"images[*]", "content[*].data.data", "a.b.c", "a[*][*]", "[*].data", "a-b_c.d9"} {
		t.Run(path, func(t *testing.T) {
			if _, err := compileBinaryFieldPaths([]string{path}); err != nil {
				t.Fatalf("compileBinaryFieldPaths(%q) error = %v", path, err)
			}
		})
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: compileBinaryFieldPaths > rejects %j
func TestTSPortBinaryFieldCompileRejects(t *testing.T) {
	for _, path := range []string{"", ".", "a.", ".a", "a..b", "a[0]", "a[*", "a[*]b", "a[*]bc", "a.b[*]c", "$.images[*]", "images[*].", "a b", "ключ", `a"b`} {
		t.Run(strconv.Quote(path), func(t *testing.T) {
			_, err := compileBinaryFieldPaths([]string{path})
			var invalid *providererrors.InvalidArgumentError
			if !errors.As(err, &invalid) {
				t.Fatalf("compileBinaryFieldPaths(%q) error = %v, want InvalidArgumentError", path, err)
			}
		})
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: compileBinaryFieldPaths > describes the problem and the path in the error
func TestTSPortBinaryFieldCompileErrorMessage(t *testing.T) {
	_, err := compileBinaryFieldPaths([]string{"images[0]"})
	var invalid *providererrors.InvalidArgumentError
	if !errors.As(err, &invalid) {
		t.Fatalf("error = %v, want InvalidArgumentError", err)
	}
	if !strings.Contains(err.Error(), `Invalid binary field path "images[0]"`) {
		t.Fatalf("error message = %q", err.Error())
	}
}

// ---- skeleton ----

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > skeleton > equals the decoded body at every chunk size: ${name}
func TestTSPortBinaryFieldSkeletonEqualsDecodedBody(t *testing.T) {
	bodies := []struct {
		name string
		body []byte
		want string // TextDecoder().decode(body)
	}{
		{"plain object", []byte(`{"a":1,"b":[true,false,null],"c":"text"}`), `{"a":1,"b":[true,false,null],"c":"text"}`},
		{"whitespace and newlines", []byte("{\n  \"a\" : 1 ,\n  \"b\" : [ 1 , 2 ]\n}\n"), "{\n  \"a\" : 1 ,\n  \"b\" : [ 1 , 2 ]\n}\n"},
		{"multi-byte characters", []byte(`{"text":"héllo wörld — ✓ 日本語 😀","k":"ключ"}`), `{"text":"héllo wörld — ✓ 日本語 😀","k":"ключ"}`},
		{"escapes in strings", []byte(`{"a":"quote \" backslash \\ slash \/ nl \n"}`), `{"a":"quote \" backslash \\ slash \/ nl \n"}`},
		{"structural characters inside strings", []byte(`{"a":"{[,:]}","b":"\"{\""}`), `{"a":"{[,:]}","b":"\"{\""}`},
		{"empty body", []byte(""), ""},
		{"whitespace only", []byte("  \n "), "  \n "},
		{"lone string", []byte(`"just a string"`), `"just a string"`},
		{"invalid json", []byte(`{"a": [1, 2,, }`), `{"a": [1, 2,, }`},
		// TextDecoder strips a leading byte order mark.
		{"byte order mark", append([]byte{0xef, 0xbb, 0xbf}, []byte(`{"a":"b"}`)...), `{"a":"b"}`},
		// TextDecoder: one U+FFFD per invalid byte here (0xff, 0xfe).
		{"invalid utf-8", append(append([]byte(`{"a":"`), 0xff, 0xfe), []byte(`x"}`)...), "{\"a\":\"\uFFFD\uFFFDx\"}"},
		// TextDecoder: a truncated 3-byte sequence is one U+FFFD.
		{"truncated multi-byte sequence", append([]byte(`{"a":"`), 0xe2, 0x82), "{\"a\":\"\uFFFD"},
	}
	for _, tc := range bodies {
		t.Run("equals the decoded body at every chunk size: "+tc.name, func(t *testing.T) {
			for _, chunkSize := range bfsChunkSizes {
				text, binaries := bfsScan(t, tc.body, bfsOpts{chunkSize: chunkSize})
				if text != tc.want {
					t.Fatalf("chunk %d: text = %q, want %q", chunkSize, text, tc.want)
				}
				if len(binaries) != 0 {
					t.Fatalf("chunk %d: binaries = %d, want 0", chunkSize, len(binaries))
				}
			}
		})
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > skeleton > equals the decoded body for every split into three chunks
func TestTSPortBinaryFieldSkeletonEverySplitIntoThree(t *testing.T) {
	body := []byte(`{"images":["QUJD","dà","x"],"a":{"images":["QUJD"]},"b":"\\\""}`)
	want := string(body)
	for first := 0; first <= len(body); first++ {
		for second := first; second <= len(body); second++ {
			text, _ := bfsScanWith(t, bfsIMAGES, 8, [][]byte{body[:first], body[first:second], body[second:]})
			if text != want {
				t.Fatalf("split %d/%d: text = %q, want %q", first, second, text, want)
			}
		}
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > skeleton > does not change a body without any path matches
func TestTSPortBinaryFieldSkeletonNoPathMatches(t *testing.T) {
	body := bfsJS(bfsObj{
		{"images", bfsBase64Of(3000, 1)},
		{"content", bfsArr(bfsObj{{"data", bfsObj{{"data", bfsBase64Of(3000, 1)}}}})},
	})
	text, binaries := bfsScan(t, []byte(body), bfsOpts{paths: []string{"other[*]"}})
	if text != body || len(binaries) != 0 {
		t.Fatalf("text changed (%v) or binaries = %d", text != body, len(binaries))
	}
}

// ---- extraction ----

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > extraction > replaces a long base64 string with a placeholder and returns its bytes
func TestTSPortBinaryFieldExtractsPlaceholder(t *testing.T) {
	data := bfsRandomBytes(5000, 1)
	body := bfsJS(bfsObj{{"images", bfsArr(bfsB64(data))}, {"warnings", bfsArr()}})
	text, binaries := bfsScan(t, []byte(body), bfsOpts{})
	placeholder, extracted := bfsOnlyBinary(t, binaries)
	if !bytes.Equal(extracted, data) {
		t.Fatalf("extracted bytes differ")
	}
	bfsWantEqual(t, bfsParseText(t, text), map[string]any{"images": bfsArr(placeholder), "warnings": bfsArr()})
	if !regexp.MustCompile(`^\[binary data: 5000 bytes; ref \d+-\d+\]$`).MatchString(placeholder) {
		t.Fatalf("placeholder = %q", placeholder)
	}
	if len(text) >= 200 {
		t.Fatalf("len(text) = %d, want < 200", len(text))
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > extraction > extracts at every chunk size
func TestTSPortBinaryFieldExtractsAtEveryChunkSize(t *testing.T) {
	data := bfsRandomBytes(1000, 7)
	body := bfsJS(bfsObj{
		{"before", strings.Repeat("x", 10)},
		{"images", bfsArr(bfsB64(data))},
		{"after", bfsObj{{"text", "y"}}},
	})
	for _, chunkSize := range bfsChunkSizes {
		text, binaries := bfsScan(t, []byte(body), bfsOpts{chunkSize: chunkSize})
		placeholder, extracted := bfsOnlyBinary(t, binaries)
		if !bytes.Equal(extracted, data) {
			t.Fatalf("chunk %d: bytes differ", chunkSize)
		}
		bfsWantEqual(t, bfsParseText(t, text), map[string]any{
			"before": strings.Repeat("x", 10),
			"images": bfsArr(placeholder),
			"after":  map[string]any{"text": "y"},
		})
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > extraction > extracts every byte length, covering all padding variants
func TestTSPortBinaryFieldExtractsEveryByteLength(t *testing.T) {
	for length := 8; length < 64; length++ {
		data := bfsRandomBytes(length, uint32(length))
		body := bfsJS(bfsObj{{"images", bfsArr(bfsB64(data))}})
		for _, chunkSize := range []int{1, 3, 5, 4096} {
			_, binaries := bfsScan(t, []byte(body), bfsOpts{chunkSize: chunkSize})
			_, extracted := bfsOnlyBinary(t, binaries)
			if !bytes.Equal(extracted, data) {
				t.Fatalf("length %d chunk %d: bytes differ", length, chunkSize)
			}
		}
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > extraction > returns the same bytes as the regular base64 decoding
func TestTSPortBinaryFieldSameBytesAsRegularDecoding(t *testing.T) {
	b64 := bfsBase64Of(100_001, 3)
	_, binaries := bfsScan(t, []byte(bfsJS(bfsObj{{"images", bfsArr(b64)}})), bfsOpts{chunkSize: 4093})
	_, extracted := bfsOnlyBinary(t, binaries)
	want, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(extracted, want) {
		t.Fatalf("extracted %d bytes, want %d identical bytes", len(extracted), len(want))
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > extraction > handles strings around the sizes of the receiving segments
func TestTSPortBinaryFieldReceivingSegmentSizes(t *testing.T) {
	// The TS comment: the receiving segments hold whole groups of three bytes
	// (4095, 4095, 8190, ...). The Go scanner has no segments; the sizes are
	// kept as inputs.
	for _, boundary := range []int{4095, 8190, 16_380, 32_760, 65_520} {
		for _, size := range []int{boundary - 2, boundary - 1, boundary, boundary + 1, boundary + 2} {
			data := bfsRandomBytes(size, uint32(size))
			_, binaries := bfsScan(t, []byte(bfsJS(bfsObj{{"images", bfsArr(bfsB64(data))}})), bfsOpts{chunkSize: 65_536})
			_, extracted := bfsOnlyBinary(t, binaries)
			if !bytes.Equal(extracted, data) {
				t.Fatalf("size %d: bytes differ", size)
			}
		}
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > extraction > extracts several strings in order, each at its own path position
func TestTSPortBinaryFieldSeveralStringsInOrder(t *testing.T) {
	first, second, third := bfsRandomBytes(900, 1), bfsRandomBytes(901, 2), bfsRandomBytes(902, 3)
	body := bfsJS(bfsObj{{"images", bfsArr(bfsB64(first), bfsB64(second), bfsB64(third))}})
	for _, chunkSize := range []int{1, 7, 4096} {
		bfsWantEqual(t, bfsParseScanned(t, []byte(body), bfsOpts{chunkSize: chunkSize}),
			map[string]any{"images": bfsArr(first, second, third)})
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > extraction > extracts at nested paths
func TestTSPortBinaryFieldNestedPaths(t *testing.T) {
	first, second := bfsRandomBytes(1200, 1), bfsRandomBytes(1300, 2)
	file := func(data []byte) bfsObj {
		return bfsObj{{"type", "file"}, {"mediaType", "image/png"}, {"data", bfsObj{{"type", "data"}, {"data", bfsB64(data)}}}}
	}
	body := bfsJS(bfsObj{
		{"content", bfsArr(
			bfsObj{{"type", "text"}, {"text", "hello"}},
			file(first),
			file(second),
			bfsObj{{"type", "file"}, {"data", bfsObj{{"type", "url"}, {"url", "https://example.com"}}}},
		)},
		{"finishReason", bfsObj{{"unified", "stop"}}},
	})
	want := map[string]any{
		"content": bfsArr(
			map[string]any{"type": "text", "text": "hello"},
			map[string]any{"type": "file", "mediaType": "image/png", "data": map[string]any{"type": "data", "data": first}},
			map[string]any{"type": "file", "mediaType": "image/png", "data": map[string]any{"type": "data", "data": second}},
			map[string]any{"type": "file", "data": map[string]any{"type": "url", "url": "https://example.com"}},
		),
		"finishReason": map[string]any{"unified": "stop"},
	}
	for _, chunkSize := range []int{1, 5, 4096} {
		bfsWantEqual(t, bfsParseScanned(t, []byte(body), bfsOpts{paths: bfsFILES, chunkSize: chunkSize}), want)
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > extraction > supports several paths and object-only paths
func TestTSPortBinaryFieldSeveralPathsObjectOnly(t *testing.T) {
	data := bfsRandomBytes(500, 4)
	b64 := bfsB64(data)
	body := bfsJS(bfsObj{{"a", bfsObj{{"b", b64}}}, {"c", bfsArr(b64)}, {"d", b64}})
	bfsWantEqual(t, bfsParseScanned(t, []byte(body), bfsOpts{paths: []string{"a.b", "c[*]"}, chunkSize: 3}),
		map[string]any{"a": map[string]any{"b": data}, "c": bfsArr(data), "d": b64})
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > extraction > supports a root array
func TestTSPortBinaryFieldRootArray(t *testing.T) {
	data := bfsRandomBytes(500, 4)
	body := bfsJS(bfsArr(bfsObj{{"data", bfsB64(data)}}, bfsObj{{"data", "x"}}))
	bfsWantEqual(t, bfsParseScanned(t, []byte(body), bfsOpts{paths: []string{"[*].data"}, chunkSize: 5}),
		bfsArr(map[string]any{"data": data}, map[string]any{"data": "x"}))
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > extraction > keeps strings shorter than the minimum as strings
func TestTSPortBinaryFieldKeepsShortStrings(t *testing.T) {
	short, long := bfsBase64Of(100, 1), bfsBase64Of(200, 2)
	body := bfsJS(bfsObj{{"images", bfsArr(short, long, short)}})
	longBytes, _ := base64.StdEncoding.DecodeString(long)
	for _, chunkSize := range []int{1, 7, 4096} {
		text, binaries := bfsScan(t, []byte(body), bfsOpts{minBytes: 150, chunkSize: chunkSize})
		if len(binaries) != 1 {
			t.Fatalf("chunk %d: binaries = %d, want 1", chunkSize, len(binaries))
		}
		bfsWantEqual(t, bfsReplace(bfsParseText(t, text), binaries), map[string]any{"images": bfsArr(short, longBytes, short)})
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > extraction > uses the minimum on the decoded size, inclusive
func TestTSPortBinaryFieldMinimumInclusive(t *testing.T) {
	body := []byte(bfsJS(bfsObj{{"images", bfsArr(bfsBase64Of(300, 1))}}))
	if _, b := bfsScan(t, body, bfsOpts{minBytes: 300}); len(b) != 1 {
		t.Fatalf("minBytes 300: binaries = %d, want 1", len(b))
	}
	if _, b := bfsScan(t, body, bfsOpts{minBytes: 301}); len(b) != 0 {
		t.Fatalf("minBytes 301: binaries = %d, want 0", len(b))
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > extraction > counts padding characters towards the decoded size
func TestTSPortBinaryFieldPaddingCountsTowardsSize(t *testing.T) {
	body := []byte(bfsJS(bfsObj{{"images", bfsArr(bfsBase64Of(301, 1))}}))
	if _, b := bfsScan(t, body, bfsOpts{minBytes: 301}); len(b) != 1 {
		t.Fatalf("minBytes 301: binaries = %d, want 1", len(b))
	}
	if _, b := bfsScan(t, body, bfsOpts{minBytes: 302}); len(b) != 0 {
		t.Fatalf("minBytes 302: binaries = %d, want 0", len(b))
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > extraction > defaults to a minimum of 64 KiB
func TestTSPortBinaryFieldDefaultMinimum64KiB(t *testing.T) {
	run := func(length int) int {
		paths, err := compileBinaryFieldPaths(bfsIMAGES)
		if err != nil {
			t.Fatal(err)
		}
		scanner := newJSONBinaryFieldScanner(paths, binaryFieldMinBytes)
		scanner.push([]byte(bfsJS(bfsObj{{"images", bfsArr(bfsBase64Of(length, 1))}})))
		_, binaries := scanner.finish()
		return len(binaries)
	}
	if binaryFieldMinBytes != 65_536 {
		t.Fatalf("binaryFieldMinBytes = %d, want 65536", binaryFieldMinBytes)
	}
	if got := run(65_535); got != 0 {
		t.Fatalf("65535 bytes: binaries = %d, want 0", got)
	}
	if got := run(65_536); got != 1 {
		t.Fatalf("65536 bytes: binaries = %d, want 1", got)
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > extraction > does not retain the chunks it was given
func TestTSPortBinaryFieldDoesNotRetainChunks(t *testing.T) {
	data := bfsRandomBytes(2000, 3)
	chunk := []byte(bfsJS(bfsObj{{"before", "kept text"}, {"images", bfsArr(bfsB64(data))}, {"after", "also kept"}}))
	paths, _ := compileBinaryFieldPaths(bfsIMAGES)
	scanner := newJSONBinaryFieldScanner(paths, 8)
	scanner.push(chunk)
	for i := range chunk {
		chunk[i] = 0
	}
	text, binaries := scanner.finish()
	placeholder, extracted := bfsOnlyBinary(t, binaries)
	if !bytes.Equal(extracted, data) {
		t.Fatalf("extracted bytes differ after the chunk was cleared")
	}
	bfsWantEqual(t, bfsParseText(t, text), map[string]any{"before": "kept text", "images": bfsArr(placeholder), "after": "also kept"})
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > extraction > supports paths given in any order
func TestTSPortBinaryFieldPathsInAnyOrder(t *testing.T) {
	first, second := bfsRandomBytes(600, 1), bfsRandomBytes(700, 2)
	body := []byte(bfsJS(bfsObj{
		{"images", bfsArr(bfsB64(first))},
		{"content", bfsArr(bfsObj{{"data", bfsObj{{"data", bfsB64(second)}}}})},
	}))
	want := map[string]any{
		"images":  bfsArr(first),
		"content": bfsArr(map[string]any{"data": map[string]any{"data": second}}),
	}
	bfsWantEqual(t, bfsParseScanned(t, body, bfsOpts{paths: append(append([]string{}, bfsFILES...), bfsIMAGES...)}), want)
	bfsWantEqual(t, bfsParseScanned(t, body, bfsOpts{paths: append(append([]string{}, bfsIMAGES...), bfsFILES...)}), want)
}

// ---- strings that are not canonical base64 stay as they are ----

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > strings that are not canonical base64 stay as they are > leaves the text untouched: ${name}
func TestTSPortBinaryFieldNonCanonicalUntouched(t *testing.T) {
	cases := []struct{ name, literal string }{
		{"base64url", `"AB-_CDEFGHIJKLMNOP"`},
		{"data url", `"data:image/png;base64,QUJDREVGR0hJSktM"`},
		{"escaped slash", `"QUJD\/EZH"`},
		{"unicode escape", `"QUJD\u0045EZH"`},
		{"escaped quote", `"QUJDRU\"EZH"`},
		{"escaped backslash", `"QUJDRU\\EZH"`},
		{"escaped newline", `"QUJDRUZH\nSUpL"`},
		{"space", `"QUJDRUZH SUpL"`},
		{"raw newline", "\"QUJDRUZH\nSUpL\""},
		{"raw tab", "\"QUJDRUZH\tSUpL\""},
		{"unpadded one", `"QUJDRUZHSUpLTA"`},
		{"unpadded two", `"QUJDRUZHSUpLT"`},
		{"length not divisible by four", `"QUJDRUZHSUpLTE1"`},
		{"single padding after two characters", `"QUJDRUZHSUpLTQ="`},
		{"triple padding", `"QUJDRUZHSUpLTQ==="`},
		{"triple padding after one character", `"QUJDRUZHSUpLA==="`},
		{"padding in the middle", `"QUJD=UZHSUpLTE1O"`},
		{"double padding in the middle", `"QU==RUZHSUpLTE1O"`},
		{"data after padding", `"QUJDRUZHSUpLTQ==A"`},
		{"padding only", `"===="`},
		{"nonzero trailing bits with two paddings", `"QUJDRUZHSUpLTR=="`},
		{"nonzero trailing bits with one padding", `"QUJDRUZHSUpLTE1P="`},
		{"non-ascii character", `"QUJDRUZHSUpLTE1é"`},
		{"non-ascii in the middle", `"QUJDRéZHSUpLTE1O"`},
		{"nul character", "\"QUJDRUZH\x00SUpL\""},
		{"high byte", "\"QUJDRUZH\x7fSUpL\""},
	}
	for _, tc := range cases {
		t.Run("leaves the text untouched: "+tc.name, func(t *testing.T) {
			body := `{"images":[` + tc.literal + `],"after":1}`
			for _, chunkSize := range bfsChunkSizes {
				text, binaries := bfsScan(t, []byte(body), bfsOpts{chunkSize: chunkSize, minBytes: 4})
				if text != body || len(binaries) != 0 {
					t.Fatalf("chunk %d: text = %q (want %q), binaries = %d", chunkSize, text, body, len(binaries))
				}
			}
		})
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > strings that are not canonical base64 stay as they are > extracts strings that use the plus and slash characters
func TestTSPortBinaryFieldPlusAndSlash(t *testing.T) {
	data := []byte{0xfb, 0xff, 0xbf, 0xfb, 0xef, 0xbe, 0x3e, 0x3f}
	b64 := bfsB64(data)
	if !strings.Contains(b64, "+") || !strings.Contains(b64, "/") {
		t.Fatalf("base64 %q lacks + or /", b64)
	}
	bfsWantEqual(t, bfsParseScanned(t, []byte(bfsJS(bfsObj{{"images", bfsArr(b64)}})), bfsOpts{chunkSize: 3}),
		map[string]any{"images": bfsArr(data)})
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > strings that are not canonical base64 stay as they are > leaves a long non-canonical string untouched, even with a late offending character
func TestTSPortBinaryFieldLongNonCanonicalLateOffender(t *testing.T) {
	long := bfsBase64Of(50_000, 5)
	for _, offender := range []string{"-", "_", " ", `\n`, `\/`, `\u0041`, "=A", "="} {
		body := `{"images":["` + long + offender + `"],"after":[1]}`
		for _, chunkSize := range []int{1021, 8192} {
			text, binaries := bfsScan(t, []byte(body), bfsOpts{chunkSize: chunkSize, minBytes: 100})
			if text != body || len(binaries) != 0 {
				t.Fatalf("offender %q chunk %d: text changed (%v) or binaries = %d", offender, chunkSize, text != body, len(binaries))
			}
		}
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > strings that are not canonical base64 stay as they are > extracts a canonical string next to non-canonical ones
func TestTSPortBinaryFieldCanonicalNextToNonCanonical(t *testing.T) {
	data := bfsRandomBytes(600, 9)
	body := bfsJS(bfsObj{{"images", bfsArr("AB-_CDEF", bfsB64(data), "data:x", 5, nil)}})
	bfsWantEqual(t, bfsParseScanned(t, []byte(body), bfsOpts{chunkSize: 5}),
		map[string]any{"images": bfsArr("AB-_CDEF", data, "data:x", float64(5), nil)})
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > strings that are not canonical base64 stay as they are > lets the regular parser report invalid JSON the same way
func TestTSPortBinaryFieldInvalidJSONReportedByParser(t *testing.T) {
	body := `{"images":["` + bfsBase64Of(3000, 1) + `"`
	text, _ := bfsScan(t, []byte(body), bfsOpts{chunkSize: 11})
	if !strings.HasPrefix(text, `{"images":["[binary data: 3000 bytes;`) {
		t.Fatalf("text = %.80q", text)
	}
	var v any
	if json.Unmarshal([]byte(text), &v) == nil {
		t.Fatalf("skeleton parsed, want a syntax error")
	}
	if json.Unmarshal([]byte(body), &v) == nil {
		t.Fatalf("body parsed, want a syntax error")
	}
}

// ---- truncated bodies ----

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > truncated bodies > returns the received text when the body ends inside a candidate string
func TestTSPortBinaryFieldTruncatedBody(t *testing.T) {
	b64 := bfsBase64Of(500, 3)
	body := []byte(`{"images":["` + b64 + `","` + b64 + `"]}`)
	for cut := 0; cut <= len(body); cut++ {
		for _, chunkSize := range []int{1, 5, 64 * 1024} {
			truncated := body[:cut]
			text, binaries := bfsScan(t, truncated, bfsOpts{chunkSize: chunkSize})
			expected := string(truncated)
			// Both strings are the same base64, so the placeholders are
			// applied in order of appearance (a Go map has no insertion order).
			for _, placeholder := range bfsKeys(text, binaries) {
				if !strings.Contains(text, placeholder) {
					t.Fatalf("cut %d chunk %d: text lacks placeholder %q", cut, chunkSize, placeholder)
				}
				expected = strings.Replace(expected, b64, placeholder, 1)
			}
			if text != expected {
				t.Fatalf("cut %d chunk %d: text = %.120q, want %.120q", cut, chunkSize, text, expected)
			}
		}
	}
}

// ---- paths ----

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > paths > does not extract: %s
func TestTSPortBinaryFieldDoesNotExtract(t *testing.T) {
	b64 := bfsBase64Of(600, 1)
	cases := []struct {
		name string
		doc  bfsObj
	}{
		{"another key", bfsObj{{"other", bfsArr(b64)}}},
		{"key with different case", bfsObj{{"Images", bfsArr(b64)}}},
		{"longer key", bfsObj{{"imagesX", bfsArr(b64)}}},
		{"shorter key", bfsObj{{"image", bfsArr(b64)}}},
		{"nested below the path", bfsObj{{"a", bfsObj{{"images", bfsArr(b64)}}}}},
		{"array of arrays", bfsObj{{"images", bfsArr(bfsArr(b64))}}},
		{"object instead of array", bfsObj{{"images", bfsObj{{"a", b64}}}}},
		{"string instead of array", bfsObj{{"images", b64}}},
		{"array of objects", bfsObj{{"images", bfsArr(bfsObj{{"a", b64}})}}},
		{"sibling of the path", bfsObj{{"images", bfsArr()}, {"x", b64}}},
	}
	for _, tc := range cases {
		t.Run("does not extract: "+tc.name, func(t *testing.T) {
			body := bfsJS(tc.doc)
			text, binaries := bfsScan(t, []byte(body), bfsOpts{chunkSize: 5})
			if text != body || len(binaries) != 0 {
				t.Fatalf("text changed (%v) or binaries = %d", text != body, len(binaries))
			}
		})
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > paths > does not extract values at the wrong level of a nested path
func TestTSPortBinaryFieldWrongLevelOfNestedPath(t *testing.T) {
	b64 := bfsBase64Of(600, 1)
	body := bfsJS(bfsObj{
		{"content", bfsArr(
			bfsObj{{"data", b64}},
			bfsObj{{"data", bfsObj{{"other", b64}}}},
			bfsObj{{"data", bfsObj{{"data", bfsObj{{"data", b64}}}}}},
			bfsObj{{"x", bfsObj{{"data", bfsObj{{"data", b64}}}}}},
			bfsArr(bfsObj{{"data", bfsObj{{"data", b64}}}}),
		)},
		{"data", bfsObj{{"data", b64}}},
	})
	text, binaries := bfsScan(t, []byte(body), bfsOpts{paths: bfsFILES})
	if text != body || len(binaries) != 0 {
		t.Fatalf("text changed (%v) or binaries = %d", text != body, len(binaries))
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > paths > does not match keys written with escape sequences
func TestTSPortBinaryFieldEscapedKeysDoNotMatch(t *testing.T) {
	b64 := bfsBase64Of(600, 1)
	for _, key := range []string{`\u0069mages`, `im\u0061ges`, `images\u0000`, `im\/ages`, `images\/`, `\/images`, `\imag`} {
		body := `{"` + key + `":["` + b64 + `"]}`
		text, binaries := bfsScan(t, []byte(body), bfsOpts{chunkSize: 3})
		if text != body || len(binaries) != 0 {
			t.Fatalf("key %q: text changed (%v) or binaries = %d", key, text != body, len(binaries))
		}
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > paths > does not match keys with non-ASCII bytes
func TestTSPortBinaryFieldNonASCIIKeysDoNotMatch(t *testing.T) {
	b64 := bfsBase64Of(600, 1)
	body := `{"imagés":["` + b64 + `"],"images ":["` + b64 + `"]}`
	text, binaries := bfsScan(t, []byte(body), bfsOpts{chunkSize: 3})
	if text != body || len(binaries) != 0 {
		t.Fatalf("text changed (%v) or binaries = %d", text != body, len(binaries))
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > paths > does not mistake one key for a path of several keys or items
func TestTSPortBinaryFieldOneKeyIsNotSeveralKeysOrItems(t *testing.T) {
	b64 := bfsBase64Of(600, 1)
	body := bfsJS(bfsObj{{"a.b", b64}, {"a[*]", bfsArr(b64)}, {"x[*][*]", bfsArr(bfsArr(b64))}})
	text, binaries := bfsScan(t, []byte(body), bfsOpts{paths: []string{"a.b", "a[*]", "x[*][*]"}, chunkSize: 3})
	if text != body || len(binaries) != 0 {
		t.Fatalf("text changed (%v) or binaries = %d", text != body, len(binaries))
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > paths > keeps scanning after a key with an escape sequence
func TestTSPortBinaryFieldKeepsScanningAfterEscapedKey(t *testing.T) {
	data := bfsRandomBytes(600, 3)
	body := `{"\u0061":1,"a\"b":2,"images":["` + bfsB64(data) + `"]}`
	for _, chunkSize := range []int{1, 3, 4096} {
		bfsWantEqual(t, bfsParseScanned(t, []byte(body), bfsOpts{chunkSize: chunkSize}),
			map[string]any{"a": float64(1), `a"b`: float64(2), "images": bfsArr(data)})
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > paths > matches keys that contain structural characters in other keys
func TestTSPortBinaryFieldStructuralCharactersInOtherKeys(t *testing.T) {
	b64 := bfsBase64Of(600, 1)
	body := `{"a,b:c{d}[e]":1,"images":["` + b64 + `"],"x\"images":["` + b64 + `"]}`
	_, binaries := bfsScan(t, []byte(body), bfsOpts{chunkSize: 3})
	if len(binaries) != 1 {
		t.Fatalf("binaries = %d, want 1", len(binaries))
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > paths > lets the last of duplicate keys win, as JSON.parse does
func TestTSPortBinaryFieldLastDuplicateKeyWins(t *testing.T) {
	b64 := bfsBase64Of(600, 1)
	data := bfsRandomBytes(600, 2)
	encoded := bfsB64(data)
	bfsWantEqual(t, bfsParseScanned(t, []byte(`{"images":["`+b64+`"],"images":["`+encoded+`"]}`), bfsOpts{chunkSize: 7}),
		map[string]any{"images": bfsArr(data)})
	bfsWantEqual(t, bfsParseScanned(t, []byte(`{"images":["`+b64+`"],"images":["short"]}`), bfsOpts{chunkSize: 7}),
		map[string]any{"images": bfsArr("short")})
	bfsWantEqual(t, bfsParseScanned(t, []byte(`{"images":["`+b64+`"],"images":[1]}`), bfsOpts{chunkSize: 7}),
		map[string]any{"images": bfsArr(float64(1))})
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > paths > extracts after structures that were skipped
func TestTSPortBinaryFieldExtractsAfterSkippedStructures(t *testing.T) {
	data := bfsRandomBytes(600, 2)
	encoded := bfsB64(data)
	body := bfsJS(bfsObj{
		{"skipped", bfsObj{{"deep", bfsObj{{"deeper", bfsObj{{"deepest", bfsArr(bfsObj{{"images", bfsArr(encoded)}})}}}}}}},
		{"images", bfsArr(encoded)},
		{"content", bfsArr(bfsObj{{"meta", bfsObj{{"x", bfsArr(1, bfsArr(2, bfsArr(3)))}}}}, bfsObj{{"data", bfsObj{{"data", encoded}}}})},
	})
	bfsWantEqual(t, bfsParseScanned(t, []byte(body), bfsOpts{paths: append(append([]string{}, bfsIMAGES...), bfsFILES...), chunkSize: 3}),
		map[string]any{
			"skipped": map[string]any{"deep": map[string]any{"deeper": map[string]any{"deepest": bfsArr(map[string]any{"images": bfsArr(encoded)})}}},
			"images":  bfsArr(data),
			"content": bfsArr(
				map[string]any{"meta": map[string]any{"x": bfsArr(float64(1), bfsArr(float64(2), bfsArr(float64(3))))}},
				map[string]any{"data": map[string]any{"data": data}},
			),
		})
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > paths > is not confused by structure in strings, escapes and chunk borders
func TestTSPortBinaryFieldStructureInStringsEscapesAndChunkBorders(t *testing.T) {
	data := bfsRandomBytes(600, 2)
	encoded := bfsB64(data)
	body := bfsJS(bfsObj{
		{"a", `\"}],"images":["x`},
		{"b", `"`},
		{"c", `\`},
		{"d", `\\"`},
		{"images", bfsArr(encoded, `"]`, encoded)},
	})
	want := map[string]any{"a": `\"}],"images":["x`, "b": `"`, "c": `\`, "d": `\\"`, "images": bfsArr(data, `"]`, data)}
	for _, chunkSize := range bfsChunkSizes {
		bfsWantEqual(t, bfsParseScanned(t, []byte(body), bfsOpts{chunkSize: chunkSize}), want)
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > paths > survives nesting that is much deeper than any path
func TestTSPortBinaryFieldDeepNesting(t *testing.T) {
	encoded := bfsB64(bfsRandomBytes(600, 2))
	const depth = 50_000
	body := `{"deep":` + strings.Repeat("[", depth) + `{"images":["` + encoded + `"]}` + strings.Repeat("]", depth) + `,"images":["` + encoded + `"]}`
	text, binaries := bfsScan(t, []byte(body), bfsOpts{chunkSize: 4096})
	if len(binaries) != 1 {
		t.Fatalf("binaries = %d, want 1", len(binaries))
	}
	if len(text) >= len(body) {
		t.Fatalf("len(text) = %d, want < %d", len(text), len(body))
	}
	if !strings.HasSuffix(text, "]}") {
		t.Fatalf("text does not end with ]}")
	}
	if !strings.Contains(text, `"deep":`+strings.Repeat("[", depth)+`{"images":["`+encoded+`"]}`) {
		t.Fatalf("text does not contain the deep structure unchanged")
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > paths > treats unbalanced closing brackets without failing
func TestTSPortBinaryFieldUnbalancedClosingBrackets(t *testing.T) {
	body := `]}]}{"images":["` + bfsBase64Of(600, 1) + `"]}`
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("scan panicked: %v", r)
		}
	}()
	bfsScan(t, []byte(body), bfsOpts{chunkSize: 3})
}

// ---- placeholders ----

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > placeholders > uses a different placeholder for every string and every scanner
func TestTSPortBinaryFieldPlaceholdersAreUnique(t *testing.T) {
	body := []byte(bfsJS(bfsObj{{"images", bfsArr(bfsBase64Of(600, 1), bfsBase64Of(600, 1))}}))
	var placeholders []string
	for i := 0; i < 2; i++ {
		_, binaries := bfsScan(t, body, bfsOpts{})
		for k := range binaries {
			placeholders = append(placeholders, k)
		}
	}
	seen := map[string]bool{}
	for _, p := range placeholders {
		seen[p] = true
	}
	if len(placeholders) != 4 || len(seen) != 4 {
		t.Fatalf("placeholders = %d, distinct = %d, want 4 and 4", len(placeholders), len(seen))
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > placeholders > replaces placeholders with their bytes, and nothing else
func TestTSPortBinaryFieldReplacesPlaceholdersAndNothingElse(t *testing.T) {
	// Go counterpart of replaceBinaryFieldPlaceholders: ImageModel.convertStreamingResponse
	// replaces a response image that is exactly a placeholder with its bytes.
	// The TS nested document (deep lists, numbers, null) cannot be expressed:
	// gatewayImageResponse.Images is a []string, so the nested assertions are
	// not made; the forged placeholder and the other string are.
	body := bfsJS(bfsObj{{"images", bfsArr(bfsBase64Of(600, 1))}})
	text, binaries := bfsScan(t, []byte(body), bfsOpts{})
	placeholder, data := bfsOnlyBinary(t, binaries)
	forged := bfsRefPattern.ReplaceAllString(placeholder, "ref 0-0")
	var parsed gatewayImageResponse
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(parsed.Images, []string{placeholder}) {
		t.Fatalf("images = %v, want [%s]", parsed.Images, placeholder)
	}
	m := &ImageModel{}
	result := m.convertStreamingResponse(gatewayImageResponse{Images: []string{placeholder, forged, "other"}}, binaries, nil)
	if len(result.Images) != 3 || !bytes.Equal(result.Images[0], data) || string(result.Images[1]) != forged || string(result.Images[2]) != "other" {
		t.Fatalf("images = %q, want [bytes, %q, \"other\"]", result.Images, forged)
	}
}

// ---- differential test ----

func bfsRandomString(random func() float64) string {
	roll := int(math.Floor(random() * 14))
	length := int(math.Floor(random() * 60))
	valid := bfsBase64Of(length, uint32(math.Floor(random()*1e6))+1)
	switch roll {
	case 0:
		return strings.TrimRight(valid, "=")
	case 1:
		return valid + "="
	case 2:
		if len(valid) > 2 {
			return valid[:2] + "-_" + valid[4:]
		}
		return "-"
	case 3:
		return "data:image/png;base64," + valid
	case 4:
		half := len(valid) / 2
		return valid[:half] + "\n" + valid[half:]
	case 5:
		return ""
	case 6:
		return strings.Repeat("é", int(math.Floor(random()*5)))
	case 7:
		last := "="
		if strings.HasSuffix(valid, "=") {
			last = "B"
		}
		if valid == "" {
			return last
		}
		return valid[:len(valid)-1] + last
	}
	return valid
}

func bfsNoise(random func() float64, depth int) any {
	roll := int(math.Floor(random() * 8))
	if depth > 3 || roll < 3 {
		return []any{1, "text", nil, true, `q"uote`, `\`, "é"}[int(math.Floor(random()*7))]
	}
	if roll < 5 {
		n := int(math.Floor(random() * 3))
		out := make([]any, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, bfsNoise(random, depth+1))
		}
		return out
	}
	object := bfsObj{}
	for _, key := range []string{"images", "content", "data", "x", "Images", "type"} {
		if random() < 0.4 {
			object = append(object, bfsKV{key, bfsNoise(random, depth+1)})
		}
	}
	return object
}

func bfsRandomDocument(random func() float64) bfsObj {
	field := func() any {
		if random() < 0.15 {
			return bfsNoise(random, 1)
		}
		return bfsRandomString(random)
	}
	document := bfsObj{}
	if random() < 0.8 {
		n := int(math.Floor(random() * 4))
		items := make([]any, 0, n)
		for i := 0; i < n; i++ {
			items = append(items, field())
		}
		document = append(document, bfsKV{"images", items})
	}
	if random() < 0.8 {
		n := int(math.Floor(random() * 4))
		items := make([]any, 0, n)
		for i := 0; i < n; i++ {
			if random() < 0.2 {
				items = append(items, bfsNoise(random, 1))
				continue
			}
			var data any
			if random() < 0.15 {
				data = bfsNoise(random, 1)
			} else {
				data = bfsObj{{"type", "data"}, {"data", field()}}
			}
			items = append(items, bfsObj{{"type", "file"}, {"data", data}})
		}
		document = append(document, bfsKV{"content", items})
	}
	if random() < 0.5 {
		document = append(document, bfsKV{"noise", bfsNoise(random, 0)})
	}
	return document
}

// bfsIsCanonicalBase64 is the oracle: decoding leniently and encoding again
// only reproduces the string when it was canonical.
func bfsIsCanonicalBase64(text string) bool {
	decoded, err := base64.StdEncoding.DecodeString(text)
	return err == nil && base64.StdEncoding.EncodeToString(decoded) == text
}

func bfsExpectedValue(value any, paths [][]string, minBytes int) any {
	var visit func(current any, level [][]string) any
	visit = func(current any, level [][]string) any {
		switch x := current.(type) {
		case string:
			for _, p := range level {
				if len(p) == 0 && bfsIsCanonicalBase64(x) {
					decoded, _ := base64.StdEncoding.DecodeString(x)
					if len(decoded) >= minBytes {
						return decoded
					}
				}
			}
			return x
		case []any:
			var next [][]string
			for _, p := range level {
				if len(p) > 0 && p[0] == "*" {
					next = append(next, p[1:])
				}
			}
			if len(next) == 0 {
				return x
			}
			out := make([]any, len(x))
			for i, item := range x {
				out[i] = visit(item, next)
			}
			return out
		case map[string]any:
			out := make(map[string]any, len(x))
			for k, v := range x {
				out[k] = v
			}
			for k := range out {
				var next [][]string
				for _, p := range level {
					if len(p) > 0 && p[0] == k {
						next = append(next, p[1:])
					}
				}
				if len(next) > 0 {
					out[k] = visit(out[k], next)
				}
			}
			return out
		}
		return current
	}
	return visit(value, paths)
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > differential test against JSON.parse and atob > matches the reference implementation for random documents and chunkings
func TestTSPortBinaryFieldDifferentialRandomDocuments(t *testing.T) {
	random := bfsRandom(20260101)
	paths := append(append([]string{}, bfsIMAGES...), bfsFILES...)
	referencePaths := [][]string{{"images", "*"}, {"content", "*", "data", "data"}}
	extractedTotal := 0
	for iteration := 0; iteration < 600; iteration++ {
		document := bfsRandomDocument(random)
		body := bfsJS(document)
		if random() < 0.3 {
			var indented bytes.Buffer
			if err := json.Indent(&indented, []byte(body), "", "  "); err != nil {
				t.Fatal(err)
			}
			body = indented.String()
		}
		minBytes := []int{0, 1, 8, 20}[int(math.Floor(random()*4))]
		chunkSize := []int{1, 2, 3, 5, 8, 13, 64, 4096}[int(math.Floor(random()*8))]

		var parsedBody any
		if err := json.Unmarshal([]byte(body), &parsedBody); err != nil {
			t.Fatalf("iteration %d: body is not JSON: %v", iteration, err)
		}
		expected := bfsExpectedValue(parsedBody, referencePaths, minBytes)

		// minBytes 0 means "unset" in bfsOpts, so scan directly.
		text, binaries := bfsScanWith(t, paths, minBytes, bfsSplit([]byte(body), chunkSize))
		extractedTotal += len(binaries)
		actual := bfsReplace(bfsParseText(t, text), binaries)
		if !bfsEqual(actual, expected) {
			aj, _ := json.Marshal(actual)
			ej, _ := json.Marshal(expected)
			t.Fatalf("iteration %d (min %d chunk %d)\nbody   = %.300s\nactual = %.300s\nwant   = %.300s", iteration, minBytes, chunkSize, body, aj, ej)
		}

		// Writing the extracted strings back gives the original body.
		restored := text
		for _, placeholder := range bfsKeys(text, binaries) {
			restored = strings.Replace(restored, placeholder, bfsB64(binaries[placeholder]), 1)
		}
		if restored != body {
			t.Fatalf("iteration %d: restored text differs from the body\nrestored = %.300s\nbody     = %.300s", iteration, restored, body)
		}
	}
	// Guard: the random documents must really exercise extraction.
	if extractedTotal < 100 {
		t.Fatalf("only %d strings were extracted over 600 documents", extractedTotal)
	}
}

// TS: packages/provider-utils/src/json-binary-field-scanner.test.ts :: createJsonBinaryFieldScanner > differential test against JSON.parse and atob > produces random chunk boundaries independent of the result
func TestTSPortBinaryFieldRandomChunkBoundaries(t *testing.T) {
	random := bfsRandom(7)
	paths := append(append([]string{}, bfsIMAGES...), bfsFILES...)
	document := bfsObj{
		{"images", bfsArr(bfsBase64Of(300, 1), "x", bfsBase64Of(301, 2))},
		{"content", bfsArr(bfsObj{{"type", "file"}, {"data", bfsObj{{"type", "data"}, {"data", bfsBase64Of(302, 3)}}}})},
		{"noise", bfsObj{{"a", bfsArr("é", `\"`, "{")}}},
	}
	body := []byte(bfsJS(document))
	reference := bfsParseScanned(t, body, bfsOpts{paths: paths, chunkSize: len(body)})
	for iteration := 0; iteration < 200; iteration++ {
		var chunks [][]byte
		for at := 0; at < len(body); {
			limit := 12
			if random() >= 0.8 {
				limit = 400
			}
			size := 1 + int(math.Floor(random()*float64(limit)))
			chunks = append(chunks, body[at:min(at+size, len(body))])
			at += size
		}
		text, binaries := bfsScanWith(t, paths, 8, chunks)
		bfsWantEqual(t, bfsReplace(bfsParseText(t, text), binaries), reference)
	}
}
