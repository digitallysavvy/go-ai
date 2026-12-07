package langchain

import (
	"context"
	"strings"
	"testing"
	"time"
)

// r101sseByteReader returns one byte per Read, like the smallest network reads.
type r101sseByteReader struct {
	s      string
	closed bool
}

func (r *r101sseByteReader) Read(p []byte) (int, error) {
	if r.s == "" {
		return 0, context.Canceled
	}
	p[0] = r.s[0]
	r.s = r.s[1:]
	return 1, nil
}
func (r *r101sseByteReader) Close() error { r.closed = true; return nil }

// A line that arrives in many small reads is scanned once, not once per
// read: 300 KiB one byte at a time finishes in well under the deadline (the
// per-read rescan is quadratic, tens of seconds).
func TestR101sseLineInSmallReadsIsLinear(t *testing.T) {
	payload := strings.Repeat("a", 300*1024)
	in := "event: values\ndata: \"" + payload + "\"\n\n"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ch := readRemoteGraphEvents(ctx, &r101sseByteReader{s: in})
	select {
	case ev := <-ch:
		if ev.Err != nil || ev.Mode != "values" {
			t.Fatalf("got %+v", ev)
		}
	case <-ctx.Done():
		t.Fatal("line scan is not linear: no event within the deadline")
	}
}

func TestR101sseSplitterCRLFAcrossReads(t *testing.T) {
	// CR at the end of one read and LF at the start of the next is one
	// terminator, not an empty line (which would dispatch the event early).
	in := "event: values\r\ndata: [1,\r\ndata: 2]\r\n\r\n"
	got := r100langchainCollect(t, &r101sseByteReader{s: in})
	// the event, then the reader's read error
	if len(got) != 2 || got[0].Err != nil || got[0].Mode != "values" {
		t.Fatalf("got %+v", got)
	}
}

// The "\n" that joins data lines counts toward the limit (the joined data is
// what is held): "[1," + "\n" + "2]" is 6 bytes.
func TestR101sseJoinNewlineCountsTowardLimit(t *testing.T) {
	in := "event: values\ndata: [1,\ndata: 2]\n\n"
	r100langchainSetLimit(t, 6)
	got := r100langchainCollect(t, &r100langchainBody{r: strings.NewReader(in)})
	if len(got) != 1 || got[0].Err != nil {
		t.Fatalf("at the limit: %+v", got)
	}
	r100langchainSetLimit(t, 5)
	got = r100langchainCollect(t, &r100langchainBody{r: strings.NewReader(in)})
	if len(got) != 1 || got[0].Err == nil || !strings.Contains(got[0].Err.Error(), "limit of 5") {
		t.Fatalf("over the limit: %+v", got)
	}
}
