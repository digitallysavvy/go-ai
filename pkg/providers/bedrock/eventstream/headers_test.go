package eventstream

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"strconv"
	"strings"
	"testing"
)

// TS reference: packages/amazon-bedrock/src/amazon-bedrock-event-stream-decoder.ts
// lines 46-52 read `decoded.headers[':event-type']?.value` and
// `[':exception-type']?.value`: a header that is absent is undefined, one that
// is present with an empty value is "". Event.HasEventType / HasExceptionType
// carry that difference. Lines 31-40 buffer until `totalLength` bytes are
// available; lines 58-64 throw "Incomplete Amazon Bedrock event-stream frame:
// N buffered bytes remain at end of stream." on a truncated tail.

// ---- raw frame builders (independent of buildFrame in decoder_test.go) ----

func hStr(name, value string) []byte { return hTyped(name, 7, u16(len(value)), []byte(value)) }

func hTyped(name string, typ byte, parts ...[]byte) []byte {
	out := []byte{byte(len(name))}
	out = append(out, name...)
	out = append(out, typ)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func u16(n int) []byte { return []byte{byte(n >> 8), byte(n)} }

func u32(n uint32) []byte {
	b := make([]byte, 4)
	binary.BigEndian.PutUint32(b, n)
	return b
}

func u64(n uint64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, n)
	return b
}

func concat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

// rawFrame builds a frame with valid lengths and CRCs around headerBytes.
func rawFrame(headerBytes, payload []byte) []byte {
	total := uint32(12 + len(headerBytes) + len(payload) + 4)
	prelude := concat(u32(total), u32(uint32(len(headerBytes))))
	f := concat(prelude, u32(crc32.ChecksumIEEE(prelude)), headerBytes, payload)
	return concat(f, u32(crc32.ChecksumIEEE(f)))
}

// refreshCRCs recomputes both CRCs of f after a test edited its bytes.
func refreshCRCs(f []byte) []byte {
	binary.BigEndian.PutUint32(f[8:12], crc32.ChecksumIEEE(f[0:8]))
	binary.BigEndian.PutUint32(f[len(f)-4:], crc32.ChecksumIEEE(f[:len(f)-4]))
	return f
}

func decodeOne(t *testing.T, frame []byte) (*Event, error) {
	t.Helper()
	return NewDecoder(bytes.NewReader(frame)).Next()
}

// ---- Has* flags (the lines changed since origin/main) ----

func TestEventTypeHeaderPresence(t *testing.T) {
	msgEvent := hStr(":message-type", "event")
	tests := []struct {
		name          string
		headers       []byte
		wantMsgType   string
		wantEvent     string
		wantHasEvent  bool
		wantException string
		wantHasExc    bool
	}{
		{"neither header", msgEvent, "event", "", false, "", false},
		{"no headers at all", nil, "", "", false, "", false},
		{"event type present", concat(msgEvent, hStr(":event-type", "contentBlockDelta")), "event", "contentBlockDelta", true, "", false},
		{"event type present but empty", concat(msgEvent, hStr(":event-type", "")), "event", "", true, "", false},
		{"exception type present", concat(hStr(":message-type", "exception"), hStr(":exception-type", "throttlingException")), "exception", "", false, "throttlingException", true},
		{"exception type present but empty", concat(hStr(":message-type", "exception"), hStr(":exception-type", "")), "exception", "", false, "", true},
		{"both present", concat(msgEvent, hStr(":event-type", "a"), hStr(":exception-type", "b")), "event", "a", true, "b", true},
		{"both present and empty", concat(hStr(":event-type", ""), hStr(":exception-type", "")), "", "", true, "", true},
		{"header names are case sensitive", concat(hStr(":Event-Type", "x"), hStr(":EXCEPTION-TYPE", "y")), "", "", false, "", false},
		{"name without colon is another header", concat(hStr("event-type", "x")), "", "", false, "", false},
		{"unrelated headers only", concat(hStr(":content-type", "application/json"), hStr("x", "y")), "", "", false, "", false},
		{"non-string event type is kept as text", concat(hTyped(":event-type", 4, u32(42))), "", "42", true, "", false},
		{"later duplicate wins", concat(hStr(":event-type", "first"), hStr(":event-type", "second")), "", "second", true, "", false},
		{"duplicate empty after value stays present", concat(hStr(":event-type", "first"), hStr(":event-type", "")), "", "", true, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ev, err := decodeOne(t, rawFrame(tt.headers, []byte(`{}`)))
			if err != nil {
				t.Fatal(err)
			}
			if ev.MessageType != tt.wantMsgType || ev.EventType != tt.wantEvent || ev.HasEventType != tt.wantHasEvent ||
				ev.ExceptionType != tt.wantException || ev.HasExceptionType != tt.wantHasExc {
				t.Fatalf("event = %+v", ev)
			}
			if string(ev.Data) != `{}` {
				t.Fatalf("Data = %q", ev.Data)
			}
		})
	}
}

// ---- header value types ----

func TestParseHeadersValueTypes(t *testing.T) {
	uuid := []byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef, 0x00, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77}
	tests := []struct {
		name string
		in   []byte
		want map[string]string
	}{
		{"empty", nil, map[string]string{}},
		{"bool true", hTyped("a", 0), map[string]string{"a": "true"}},
		{"bool false", hTyped("a", 1), map[string]string{"a": "false"}},
		{"byte positive", hTyped("a", 2, []byte{0x7f}), map[string]string{"a": "127"}},
		{"byte negative", hTyped("a", 2, []byte{0xff}), map[string]string{"a": "-1"}},
		{"short", hTyped("a", 3, []byte{0x01, 0x00}), map[string]string{"a": "256"}},
		{"short negative", hTyped("a", 3, []byte{0x80, 0x00}), map[string]string{"a": "-32768"}},
		{"int", hTyped("a", 4, u32(70000)), map[string]string{"a": "70000"}},
		{"int negative", hTyped("a", 4, u32(0xfffffffe)), map[string]string{"a": "-2"}},
		{"long", hTyped("a", 5, u64(1<<40)), map[string]string{"a": "1099511627776"}},
		{"long negative", hTyped("a", 5, u64(1<<64-1)), map[string]string{"a": "-1"}},
		{"byte array", hTyped("a", 6, u16(3), []byte("abc")), map[string]string{"a": "abc"}},
		{"byte array empty", hTyped("a", 6, u16(0)), map[string]string{"a": ""}},
		{"string", hStr("a", "héllo"), map[string]string{"a": "héllo"}},
		{"string empty", hStr("a", ""), map[string]string{"a": ""}},
		{"timestamp", hTyped("a", 8, u64(1700000000000)), map[string]string{"a": "1700000000000"}},
		{"uuid", hTyped("a", 9, uuid), map[string]string{"a": "0123456789abcdef0011223344556677"}},
		{"empty name", hStr("", "v"), map[string]string{"": "v"}},
		{"several", concat(hTyped("a", 0), hStr("b", "x"), hTyped("c", 4, u32(1))), map[string]string{"a": "true", "b": "x", "c": "1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseHeaders(tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for k, v := range tt.want {
				if got[k] != v {
					t.Fatalf("header %q = %q, want %q (all: %v)", k, got[k], v, got)
				}
			}
		})
	}
}

func TestParseHeadersMalformed(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
		want string
	}{
		{"name length without name", []byte{5, 'a', 'b'}, "truncated header name"},
		{"name only, no type", []byte{1, 'a'}, "truncated header value type"},
		{"unsupported type 10", hTyped("a", 10), "unsupported header value type: 10"},
		{"unsupported type 255", hTyped("a", 255), "unsupported header value type: 255"},
		{"byte truncated", hTyped("a", 2), "truncated byte header value"},
		{"short truncated", hTyped("a", 3, []byte{1}), "truncated short header value"},
		{"int truncated", hTyped("a", 4, []byte{1, 2, 3}), "truncated int header value"},
		{"long truncated", hTyped("a", 5, []byte{1, 2, 3, 4, 5, 6, 7}), "truncated long header value"},
		{"byte array length truncated", hTyped("a", 6, []byte{0}), "truncated byte-array header length"},
		{"byte array value truncated", hTyped("a", 6, u16(5), []byte("ab")), "truncated byte-array header value"},
		{"string length truncated", hTyped("a", 7, []byte{0}), "truncated string header length"},
		{"string value truncated", hTyped("a", 7, u16(5), []byte("ab")), "truncated string header value"},
		{"string length larger than data", hTyped("a", 7, u16(65535)), "truncated string header value"},
		{"timestamp truncated", hTyped("a", 8, []byte{1, 2, 3}), "truncated timestamp header value"},
		{"uuid truncated", hTyped("a", 9, make([]byte, 15)), "truncated uuid header value"},
		{"good header then bad type", concat(hStr("a", "b"), hTyped("c", 42)), "unsupported header value type: 42"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseHeaders(tt.in)
			if err == nil || err.Error() != tt.want {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			if got != nil {
				t.Fatalf("headers = %v, want nil on error", got)
			}
		})
	}
}

// A malformed header block is surfaced through Next with the frame prefix.
func TestNextReportsHeaderParseFailure(t *testing.T) {
	_, err := decodeOne(t, rawFrame(hTyped("a", 99), []byte("{}")))
	if err == nil || !strings.Contains(err.Error(), "failed to parse headers") || !strings.Contains(err.Error(), "unsupported header value type: 99") {
		t.Fatalf("err = %v", err)
	}
}

// ---- framing: lengths, CRCs, truncation ----

func TestNextRejectsBadFrames(t *testing.T) {
	good := rawFrame(hStr(":message-type", "event"), []byte(`{"a":1}`))
	mut := func(f func(b []byte)) []byte {
		b := append([]byte{}, good...)
		f(b)
		return b
	}
	tests := []struct {
		name  string
		frame []byte
		want  string
	}{
		{"total length 0", concat(u32(0), make([]byte, 12)), "invalid frame length 0"},
		{"total length 15", concat(u32(15), make([]byte, 12)), "invalid frame length 15"},
		{"total length max uint32", concat(u32(0xffffffff), make([]byte, 12)), "exceeds the 16777216 byte limit"},
		{"total length one over limit", concat(u32(maxFrameLength+1), make([]byte, 12)), "exceeds the 16777216 byte limit"},
		{"prelude crc flipped", mut(func(b []byte) { b[8] ^= 0xff }), "prelude CRC mismatch"},
		{"message crc flipped", mut(func(b []byte) { b[len(b)-1] ^= 0x01 }), "message CRC mismatch"},
		{"payload byte flipped", mut(func(b []byte) { b[len(b)-6] ^= 0x01 }), "message CRC mismatch"},
		{"header byte flipped", mut(func(b []byte) { b[14] ^= 0x01 }), "message CRC mismatch"},
		{"headers length beyond frame, valid CRCs", refreshCRCs(mut(func(b []byte) { binary.BigEndian.PutUint32(b[4:8], uint32(len(b))) })), "exceeds frame"},
		{"headers length 0xffffffff, valid CRCs", refreshCRCs(mut(func(b []byte) { binary.BigEndian.PutUint32(b[4:8], 0xffffffff) })), "exceeds frame"},
		{"headers length one too long, valid CRCs", refreshCRCs(mut(func(b []byte) { binary.BigEndian.PutUint32(b[4:8], uint32(len(b)-15)) })), "exceeds frame"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ev, err := decodeOne(t, tt.frame)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tt.want)
			}
			if ev != nil {
				t.Fatalf("event = %+v, want nil", ev)
			}
		})
	}
}

// decodeFrame is also reached with a slice the length of which was taken
// from the first four bytes; its own checks must hold on their own.
func TestDecodeFrameDirectChecks(t *testing.T) {
	good := rawFrame(hStr(":event-type", "e"), []byte("p"))
	t.Run("too short for prelude", func(t *testing.T) {
		for n := 0; n < 12; n++ {
			if _, err := decodeFrame(good[:n]); err == nil || !strings.Contains(err.Error(), "frame too short for prelude") {
				t.Fatalf("len %d: err = %v", n, err)
			}
		}
	})
	t.Run("declared length differs from slice", func(t *testing.T) {
		if _, err := decodeFrame(good[:len(good)-1]); err == nil || !strings.Contains(err.Error(), "frame length mismatch") {
			t.Fatalf("err = %v", err)
		}
		if _, err := decodeFrame(append(append([]byte{}, good...), 0)); err == nil || !strings.Contains(err.Error(), "frame length mismatch") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("valid", func(t *testing.T) {
		ev, err := decodeFrame(good)
		if err != nil || ev.EventType != "e" || !ev.HasEventType || string(ev.Data) != "p" {
			t.Fatalf("ev=%+v err=%v", ev, err)
		}
	})
}

func TestMinimalFrameAndEmptyPayload(t *testing.T) {
	ev, err := decodeOne(t, rawFrame(nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	if ev.MessageType != "" || ev.HasEventType || ev.HasExceptionType || len(ev.Data) != 0 || ev.Data == nil {
		t.Fatalf("event = %+v (Data nil: %v)", ev, ev.Data == nil)
	}
}

func TestNextEOFHandling(t *testing.T) {
	good := rawFrame(hStr(":event-type", "e"), []byte(`{"k":"v"}`))
	t.Run("empty stream is a clean EOF", func(t *testing.T) {
		if _, err := NewDecoder(bytes.NewReader(nil)).Next(); err != io.EOF {
			t.Fatalf("err = %v, want io.EOF", err)
		}
	})
	t.Run("clean EOF after the last frame", func(t *testing.T) {
		d := NewDecoder(bytes.NewReader(good))
		if _, err := d.Next(); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Next(); err != io.EOF {
			t.Fatalf("err = %v, want io.EOF", err)
		}
		if _, err := d.Next(); err != io.EOF {
			t.Fatalf("second call: err = %v, want io.EOF", err)
		}
	})
	// TS flush(): `Incomplete Amazon Bedrock event-stream frame: N buffered
	// bytes remain at end of stream.` (decoder.ts:58-64), for every cut length.
	for n := 1; n < len(good); n++ {
		_, err := NewDecoder(bytes.NewReader(good[:n])).Next()
		want := "Incomplete Amazon Bedrock event-stream frame: " + strconv.Itoa(n) + " buffered bytes remain at end of stream."
		if err == nil || err.Error() != want {
			t.Fatalf("cut at %d: err = %v, want %q", n, err, want)
		}
	}
	t.Run("whole frame then a partial one", func(t *testing.T) {
		d := NewDecoder(bytes.NewReader(concat(good, good[:7])))
		if _, err := d.Next(); err != nil {
			t.Fatal(err)
		}
		_, err := d.Next()
		if err == nil || !strings.Contains(err.Error(), "7 buffered bytes remain") {
			t.Fatalf("err = %v", err)
		}
	})
}

type errAfterReader struct {
	data []byte
	err  error
}

func (r *errAfterReader) Read(p []byte) (int, error) {
	if len(r.data) > 0 {
		n := copy(p, r.data)
		r.data = r.data[n:]
		return n, nil
	}
	return 0, r.err
}

type dataWithEOFReader struct{ data []byte }

// Read returns the data together with io.EOF, which io.Reader allows.
func (r *dataWithEOFReader) Read(p []byte) (int, error) {
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, io.EOF
}

func TestNextReaderErrors(t *testing.T) {
	good := rawFrame(hStr(":event-type", "e"), []byte("{}"))
	boom := errors.New("connection reset")
	t.Run("error before any byte is returned as is", func(t *testing.T) {
		if _, err := NewDecoder(&errAfterReader{err: boom}).Next(); err != boom {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("error mid-frame is returned as is, not as truncation", func(t *testing.T) {
		if _, err := NewDecoder(&errAfterReader{data: good[:10], err: boom}).Next(); err != boom {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("a complete frame is delivered before a later error", func(t *testing.T) {
		d := NewDecoder(&errAfterReader{data: good, err: boom})
		if ev, err := d.Next(); err != nil || ev.EventType != "e" {
			t.Fatalf("ev=%+v err=%v", ev, err)
		}
		if _, err := d.Next(); err != boom {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("data and EOF in the same Read", func(t *testing.T) {
		d := NewDecoder(&dataWithEOFReader{data: good})
		ev, err := d.Next()
		if err != nil || ev.EventType != "e" {
			t.Fatalf("ev=%+v err=%v", ev, err)
		}
		if _, err := d.Next(); err != io.EOF {
			t.Fatalf("err = %v", err)
		}
	})
}

// Frames split at every byte boundary, one byte per Read, and several frames
// delivered in a single Read, decode identically.
func TestNextIncrementalAndCoalesced(t *testing.T) {
	f1 := rawFrame(concat(hStr(":message-type", "event"), hStr(":event-type", "a")), []byte(`{"n":1}`))
	f2 := rawFrame(concat(hStr(":message-type", "exception"), hStr(":exception-type", "b")), []byte(`{"n":2}`))
	f3 := rawFrame(nil, nil)
	stream := concat(f1, f2, f3)
	check := func(t *testing.T, r io.Reader) {
		t.Helper()
		d := NewDecoder(r)
		e1, err := d.Next()
		if err != nil || e1.EventType != "a" || string(e1.Data) != `{"n":1}` {
			t.Fatalf("e1=%+v err=%v", e1, err)
		}
		e2, err := d.Next()
		if err != nil || e2.ExceptionType != "b" || !e2.HasExceptionType || e2.HasEventType || string(e2.Data) != `{"n":2}` {
			t.Fatalf("e2=%+v err=%v", e2, err)
		}
		e3, err := d.Next()
		if err != nil || e3.HasEventType || len(e3.Data) != 0 {
			t.Fatalf("e3=%+v err=%v", e3, err)
		}
		if _, err := d.Next(); err != io.EOF {
			t.Fatalf("err = %v, want io.EOF", err)
		}
	}
	for _, size := range []int{1, 2, 3, 5, 11, 12, 13, len(stream)} {
		t.Run("chunk "+strconv.Itoa(size), func(t *testing.T) { check(t, &chunkedReader{data: stream, chunkSize: size}) })
	}
}

func TestEventDataIsACopy(t *testing.T) {
	f1 := rawFrame(hStr(":event-type", "a"), []byte("first"))
	f2 := rawFrame(hStr(":event-type", "b"), []byte("other"))
	d := NewDecoder(bytes.NewReader(concat(f1, f2)))
	e1, err := d.Next()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Next(); err != nil {
		t.Fatal(err)
	}
	if string(e1.Data) != "first" {
		t.Fatalf("first event's data changed by later reads: %q", e1.Data)
	}
}

// A frame of exactly the 16 MiB limit is accepted by the length check (it is
// then waiting for bytes); one byte more is refused after a single read.
func TestFrameLengthLimitBoundary(t *testing.T) {
	r := &countingReader{data: concat(u32(maxFrameLength), make([]byte, 8))}
	_, err := NewDecoder(r).Next()
	if err == nil || !strings.Contains(err.Error(), "Incomplete Amazon Bedrock event-stream frame") {
		t.Fatalf("at the limit: err = %v, want a truncation error", err)
	}
	r = &countingReader{data: concat(u32(maxFrameLength+1), make([]byte, 8))}
	_, err = NewDecoder(r).Next()
	if err == nil || !strings.Contains(err.Error(), "exceeds") || r.reads != 1 {
		t.Fatalf("over the limit: err = %v, reads = %d", err, r.reads)
	}
}

func TestLargePayloadRoundTrip(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 1<<20)
	ev, err := decodeOne(t, rawFrame(hStr(":event-type", "big"), payload))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ev.Data, payload) || ev.EventType != "big" {
		t.Fatalf("payload mismatch, len %d", len(ev.Data))
	}
}

// Wrong-length headers must never panic (adversarial prelude values).
func TestHeaderLengthsNeverPanic(t *testing.T) {
	base := rawFrame(hStr(":event-type", "e"), []byte("payload"))
	for _, hl := range []uint32{0, 1, 2, 11, 12, 13, uint32(len(base)) - 16, uint32(len(base)) - 15, uint32(len(base)), 1 << 31, 0xfffffff0, 0xffffffff} {
		b := append([]byte{}, base...)
		binary.BigEndian.PutUint32(b[4:8], hl)
		refreshCRCs(b)
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("headers length %d panicked: %v", hl, r)
				}
			}()
			_, _ = decodeOne(t, b)
		}()
	}
}
