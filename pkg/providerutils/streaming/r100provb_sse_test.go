package streaming

import (
	"errors"
	"io"
	"strings"
	"testing"
)

const r100provbMiB = 1024 * 1024

// r100provbRepeatReader is the Go twin of createRepeatingStream in TS
// parse-json-event-stream.test.ts: first, then repeated repeatCount times,
// then last, one chunk per Read, recording bytes sent and Close.
type r100provbRepeatReader struct {
	chunks    [][]byte
	pos       int
	sentBytes int
	closed    bool
}

func r100provbRepeating(first, repeated string, repeatCount int, last string) *r100provbRepeatReader {
	r := &r100provbRepeatReader{}
	r.chunks = append(r.chunks, []byte(first))
	rep := []byte(repeated)
	for i := 0; i < repeatCount; i++ {
		r.chunks = append(r.chunks, rep)
	}
	if last != "" {
		r.chunks = append(r.chunks, []byte(last))
	}
	return r
}

func (r *r100provbRepeatReader) Read(p []byte) (int, error) {
	if r.closed {
		return 0, io.ErrClosedPipe
	}
	if len(r.chunks) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.chunks[0])
	r.sentBytes += n
	if n == len(r.chunks[0]) {
		r.chunks = r.chunks[1:]
	} else {
		r.chunks[0] = r.chunks[0][n:]
	}
	return n, nil
}

func (r *r100provbRepeatReader) Close() error { r.closed = true; return nil }

// r100provbChunkReader returns each string as its own Read, like the chunks
// of a ReadableStream.
type r100provbChunkReader struct{ chunks []string }

func (r *r100provbChunkReader) Read(p []byte) (int, error) {
	if len(r.chunks) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.chunks[0])
	r.chunks[0] = r.chunks[0][n:]
	if r.chunks[0] == "" {
		r.chunks = r.chunks[1:]
	}
	return n, nil
}

func r100provbIsMaxBuffer(t *testing.T, err error) {
	t.Helper()
	var pe *SSEParseError
	if !errors.As(err, &pe) || pe.Type != SSEParseErrorTypeMaxBufferSizeExceeded {
		t.Fatalf("err = %v, want *SSEParseError max-buffer-size-exceeded", err)
	}
}

// TS parse-json-event-stream.test.ts "should parse events and ignore the [DONE] event".
func TestR100provbParseEventsAndDone(t *testing.T) {
	p := NewSSEParser(&r100provbChunkReader{chunks: []string{
		"data: {\"value\":\"a\"}\n\ndata: {\"va",
		"lue\":\"b\"}\n\ndata: [DONE]\n\n",
	}})
	var got []string
	done := 0
	for {
		e, err := p.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if IsStreamDone(e) {
			done++
			continue
		}
		got = append(got, e.Data)
	}
	if len(got) != 2 || got[0] != `{"value":"a"}` || got[1] != `{"value":"b"}` || done != 1 {
		t.Fatalf("got %q done=%d", got, done)
	}
}

// TS "should parse an event that is close to the maximum event size".
func TestR100provbEventCloseToMaxEventSize(t *testing.T) {
	r := r100provbRepeating(`data: "`, strings.Repeat("a", r100provbMiB), 63, "\"\n\n")
	p := NewSSEParser(r)
	e, err := p.Next()
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Data) != 63*r100provbMiB+2 { // both quotes are part of the JSON text
		t.Fatalf("len = %d", len(e.Data))
	}
	if _, err := p.Next(); err != io.EOF {
		t.Fatalf("second Next = %v, want io.EOF", err)
	}
}

// TS "should $expected when the maximum event size is $maxEventSize and 15
// characters are buffered" (both rows).
func TestR100provbMaxEventSizeBoundary(t *testing.T) {
	for _, tc := range []struct {
		max  int
		fail bool
	}{{15, false}, {14, true}} {
		p := NewSSEParserWithOptions(&r100provbChunkReader{chunks: []string{`data: {"value":`, "\"a\"}\n\n"}}, WithMaxEventSize(tc.max))
		e, err := p.Next()
		if tc.fail {
			r100provbIsMaxBuffer(t, err)
			continue
		}
		if err != nil || e.Data != `{"value":"a"}` {
			t.Fatalf("max %d: %v %v", tc.max, e, err)
		}
	}
}

// TS "should fail and cancel the stream when $name exceeds the maximum event size".
func TestR100provbNeverEndingEventFailsAndCancels(t *testing.T) {
	for _, tc := range []struct{ name, first, repeated string }{
		{"a line that never ends", "data: ", strings.Repeat(" ", r100provbMiB)},
		{"an event that never ends", "data: {\n", "data: " + strings.Repeat(" ", r100provbMiB) + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := r100provbRepeating(tc.first, tc.repeated, 80, "")
			p := NewSSEParser(r)
			_, err := p.Next()
			r100provbIsMaxBuffer(t, err)
			if !r.closed {
				t.Fatal("the source was not closed")
			}
			if r.sentBytes <= DefaultMaxEventSize || r.sentBytes >= DefaultMaxEventSize+8*r100provbMiB {
				t.Fatalf("sentBytes = %d, want just over %d", r.sentBytes, DefaultMaxEventSize)
			}
			// the failure is sticky
			if _, err2 := p.Next(); err2 == nil {
				t.Fatal("Next after the failure returned no error")
			}
		})
	}
}

// TS response-handler.test.ts createEventSourceResponseHandler "should fail and
// cancel the response body when an event exceeds the maximum event size".
func TestR100provbHandlerCancelsBodyOverLimit(t *testing.T) {
	r := r100provbRepeating("data: ", strings.Repeat(" ", r100provbMiB), 80, "")
	_, err := NewSSEParser(r).Next()
	r100provbIsMaxBuffer(t, err)
	if !r.closed {
		t.Fatal("body not cancelled")
	}
}

// TS response-handler.test.ts "maxEventSize": fail when larger (50), parse
// within (1000), parse without the option.
func TestR100provbMaxEventSizeOption(t *testing.T) {
	event := `data: {"value":"` + strings.Repeat("x", 100) + "\"}\n\n"
	chunks := func() *r100provbChunkReader {
		return &r100provbChunkReader{chunks: []string{event[:60], event[60:]}}
	}
	_, err := NewSSEParserWithOptions(chunks(), WithMaxEventSize(50)).Next()
	r100provbIsMaxBuffer(t, err)
	if err.Error() != "Buffered data exceeded max buffer size of 50 characters" {
		t.Fatalf("message = %q", err.Error())
	}
	for name, p := range map[string]*SSEParser{
		"1000":    NewSSEParserWithOptions(chunks(), WithMaxEventSize(1000)),
		"default": NewSSEParser(chunks()),
		"zero":    NewSSEParserWithOptions(chunks(), WithMaxEventSize(0)),
	} {
		e, err := p.Next()
		if err != nil || e.Data != event[6:len(event)-2] {
			t.Fatalf("%s: %v %v", name, e, err)
		}
	}
}

// The limit counts UTF-16 code units, as eventsource-parser counts JS string
// length: a 3-byte character is one unit and a 4-byte one is two.
func TestR100provbMaxEventSizeCountsUTF16Units(t *testing.T) {
	// 5 CJK characters are 15 bytes but 5 units; the limit 12 holds them.
	cjk := "data: 一二三四五"
	_, err := NewSSEParserWithOptions(&r100provbChunkReader{chunks: []string{cjk, "\n\n"}}, WithMaxEventSize(11)).Next()
	if err != nil {
		t.Fatalf("11 units (6 + 5) must fit: %v", err)
	}
	_, err = NewSSEParserWithOptions(&r100provbChunkReader{chunks: []string{cjk, "\n\n"}}, WithMaxEventSize(10)).Next()
	r100provbIsMaxBuffer(t, err)
	// an emoji is two units
	_, err = NewSSEParserWithOptions(&r100provbChunkReader{chunks: []string{"data: \U0001F600", "\n\n"}}, WithMaxEventSize(7)).Next()
	r100provbIsMaxBuffer(t, err)
	_, err = NewSSEParserWithOptions(&r100provbChunkReader{chunks: []string{"data: \U0001F600", "\n\n"}}, WithMaxEventSize(8)).Next()
	if err != nil {
		t.Fatal(err)
	}
}

// Invalid bytes are one unit each: a stream of continuation bytes cannot get
// past the limit uncounted.
func TestR100provbInvalidBytesCountAsUnits(t *testing.T) {
	_, err := NewSSEParserWithOptions(&r100provbChunkReader{chunks: []string{"data: ", strings.Repeat("\x80", 100)}}, WithMaxEventSize(50)).Next()
	r100provbIsMaxBuffer(t, err)
}

// Data lines of one event add up (TS data.length), and a blank line resets.
func TestR100provbDataLinesAccumulate(t *testing.T) {
	in := "data: aaaa\ndata: bbbb\ndata: cccc\n\ndata: dddd\n\n"
	// 4+1+4+1+4 = 14 units for the first event.
	p := NewSSEParserWithOptions(strings.NewReader(in), WithMaxEventSize(14))
	if e, err := p.Next(); err != nil || e.Data != "aaaa\nbbbb\ncccc" {
		t.Fatalf("%v %v", e, err)
	}
	if e, err := p.Next(); err != nil || e.Data != "dddd" {
		t.Fatalf("%v %v", e, err)
	}
	_, err := NewSSEParserWithOptions(strings.NewReader(in), WithMaxEventSize(13)).Next()
	r100provbIsMaxBuffer(t, err)
}

// eventsource-parser 3.1.1: an id field with NUL is ignored, so the id of the
// event stays what an earlier id line set (3.0.8 unset it).
func TestR100provbIDWithNULKeepsEarlierID(t *testing.T) {
	e, err := NewSSEParser(strings.NewReader("id: a\nid: b\x00c\ndata: x\n\n")).Next()
	if err != nil || e.ID != "a" {
		t.Fatalf("%v %v", e, err)
	}
}

// A line that arrives one byte at a time is scanned once, not once per read.
func TestR100provbByteAtATimeLineIsLinear(t *testing.T) {
	line := "data: " + strings.Repeat("y", 300*1024) + "\n\n"
	chunks := make([]string, 0, len(line))
	for i := 0; i < len(line); i++ {
		chunks = append(chunks, line[i:i+1])
	}
	e, err := NewSSEParser(&r100provbChunkReader{chunks: chunks}).Next()
	if err != nil || len(e.Data) != 300*1024 {
		t.Fatalf("%v", err)
	}
}
