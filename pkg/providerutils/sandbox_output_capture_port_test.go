package providerutils

import (
	"errors"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ports create-text-output-capture.test.ts (TS 1d2c2ff2e4).

// TS: packages/provider-utils/src/create-text-output-capture.test.ts :: createTextOutputCapture > counts discarded output while retaining only the prefix across chunks
func TestPortToolsTextOutputCaptureCountsDiscardedAcrossChunks(t *testing.T) {
	c, err := NewTextOutputCapture(4)
	if err != nil {
		t.Fatal(err)
	}
	c.Append("ab")
	c.Append("cdef")
	c.Append("gh")
	if c.Text() != "abcd" || c.Length() != 8 {
		t.Fatalf("text=%q length=%d", c.Text(), c.Length())
	}
}

// TS: packages/provider-utils/src/create-text-output-capture.test.ts :: createTextOutputCapture > preserves empty output and output exactly at the limit
func TestPortToolsTextOutputCaptureEmptyAndExactLimit(t *testing.T) {
	c, _ := NewTextOutputCapture(4)
	c.Append("")
	if c.Text() != "" || c.Length() != 0 {
		t.Fatalf("text=%q length=%d", c.Text(), c.Length())
	}
	c.Append("abcd")
	if c.Text() != "abcd" || c.Length() != 4 {
		t.Fatalf("text=%q length=%d", c.Text(), c.Length())
	}
}

// TS appends 'a😀b\ud800' (maxLength 2) and expects text 'a\ud83d', length 5.
// Go cannot make two of those claims:
//   - a Go string cannot hold an unpaired surrogate, so the input is the
//     nearest expressible one: U+FFFD, which is what a JS string with a lone
//     surrogate becomes when encoded to UTF-8 (TextEncoder). It is one UTF-16
//     unit like the lone surrogate, so the TS length 5 IS asserted.
//   - TS keeps the lone high surrogate of the cut pair ("a\ud83d"); Go cannot
//     hold half a pair, so the pair is dropped whole and Text() is "a". The
//     'a\ud83d' assertion is NOT made.
//
// The raw WTF-8 bytes of U+D800 (ED A0 80) are also written: Write decodes
// bytes the way a WHATWG TextDecoder does, so they are three invalid bytes and
// count as three U+FFFD (length 7, not 5). That is a documented byte-input
// difference, not the TS case.
// TS: packages/provider-utils/src/create-text-output-capture.test.ts :: createTextOutputCapture > uses String.length and preserves a surrogate cut at the limit
func TestPortToolsTextOutputCaptureUsesUTF16Units(t *testing.T) {
	c, _ := NewTextOutputCapture(2)
	c.Append("a\U0001F600b\uFFFD")
	if c.Text() != "a" || c.Length() != 5 {
		t.Fatalf("text=%q length=%d, want %q and 5", c.Text(), c.Length(), "a")
	}
	w, _ := NewTextOutputCapture(2)
	_, _ = w.Write([]byte("a\U0001F600b\xed\xa0\x80"))
	if w.Text() != "a" || w.Length() != 7 {
		t.Fatalf("WTF-8: text=%q length=%d, want %q and 7", w.Text(), w.Length(), "a")
	}
	// A multi-byte sequence split across writes counts once.
	d, _ := NewTextOutputCapture(10)
	_, _ = d.Write([]byte("😀")[:2])
	_, _ = d.Write([]byte("😀")[2:])
	if d.Length() != 2 || d.Text() != "😀" {
		t.Fatalf("text=%q length=%d", d.Text(), d.Length())
	}
}

// TS: packages/provider-utils/src/create-text-output-capture.test.ts :: createTextOutputCapture > does not keep a large source alive through a retained substring
func TestPortToolsTextOutputCaptureBoundsRetainedBytes(t *testing.T) {
	c, _ := NewTextOutputCapture(1000)
	chunk := strings.Repeat("x", 1<<20)
	for range 8 {
		c.Append(chunk)
	}
	if len(c.Text()) != 1000 || c.Length() != 8<<20 {
		t.Fatalf("len=%d length=%d", len(c.Text()), c.Length())
	}
	if cap(c.buf) > 4*1000+4096 {
		t.Fatalf("retained buffer cap %d", cap(c.buf))
	}
}

func TestPortToolsTextOutputCaptureRejectsInvalidLimits(t *testing.T) {
	for _, limit := range []int64{0, -1, 1<<53 - 1 + 1} {
		_, err := NewTextOutputCapture(limit)
		var ia *providererrors.InvalidArgumentError
		if !errors.As(err, &ia) || ia.Field != "maxOutputLength" {
			t.Errorf("limit %d: err = %v", limit, err)
		}
	}
}
