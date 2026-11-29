package providerutils

import (
	"math"
	"strings"
	"sync"
	"unicode/utf8"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// maxSafeOutputLength is Number.MAX_SAFE_INTEGER; TS createTextOutputCapture
// rejects a larger maxLength.
const maxSafeOutputLength int64 = 1<<53 - 1

// TextOutputCapture keeps a prefix of a text stream written to it while
// counting every UTF-16 code unit, like a JS string length. Output past the
// prefix is not retained, so a noisy command cannot exhaust memory. It is the
// Go twin of TS createTextOutputCapture (1d2c2ff2e4) and is safe for
// concurrent use.
//
// The bytes written are decoded as UTF-8 the way a streaming TextDecoder
// does: a sequence split across writes counts once, and every invalid or
// truncated sequence becomes one U+FFFD (so the retained text is valid UTF-8
// and its length is the length of the decoded JS string).
//
// Text copies the retained prefix, so a result built from it does not keep the
// capture's buffer alive.
type TextOutputCapture struct {
	mu       sync.Mutex
	maxChars int64
	maxBytes int64
	buf      []byte
	total    int64

	// Streaming UTF-8 decoder state (WHATWG): the bytes of the sequence in
	// progress, how many continuation bytes it still needs and the bounds of
	// the next one.
	pend         [utf8.UTFMax]byte
	npend, need  int
	lower, upper byte
}

// outputCaptureMaxScaled is the largest maxLength whose byte budget is
// maxLength*utf8.UTFMax without overflowing int on a 32-bit platform.
var outputCaptureMaxScaled = min(int64(1<<62)/utf8.UTFMax, int64(math.MaxInt)/utf8.UTFMax)

// NewTextOutputCapture returns a capture that retains at most maxLength UTF-16
// code units. maxLength must be a positive safe integer, otherwise it returns
// an *InvalidArgumentError for "maxOutputLength".
func NewTextOutputCapture(maxLength int64) (*TextOutputCapture, error) {
	if maxLength < 1 || maxLength > maxSafeOutputLength {
		return nil, &providererrors.InvalidArgumentError{Field: "maxOutputLength", Value: maxLength, Message: "Must be a positive safe integer."}
	}
	maxBytes := maxLength
	if maxLength <= outputCaptureMaxScaled {
		maxBytes = maxLength * utf8.UTFMax
	}
	if maxBytes > int64(math.MaxInt) {
		maxBytes = int64(math.MaxInt)
	}
	return &TextOutputCapture{maxChars: maxLength, maxBytes: maxBytes}, nil
}

// Write appends a chunk of output. It never fails.
func (c *TextOutputCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := 0; i < len(p); {
		b := p[i]
		if c.need > 0 {
			if b < c.lower || b > c.upper {
				// The sequence is cut short: one replacement character, and
				// the byte starts over.
				c.need, c.npend = 0, 0
				c.emit([]byte(string(utf8.RuneError)), 1)
				continue
			}
			c.lower, c.upper = 0x80, 0xBF
			c.pend[c.npend] = b
			c.npend++
			c.need--
			i++
			if c.need == 0 {
				units := int64(1)
				if c.npend == utf8.UTFMax {
					units = 2 // a 4-byte sequence is a surrogate pair
				}
				c.emit(c.pend[:c.npend], units)
				c.npend = 0
			}
			continue
		}
		switch {
		case b < 0x80:
			j := i + 1
			for j < len(p) && p[j] < 0x80 {
				j++
			}
			c.emit(p[i:j], int64(j-i))
			i = j
			continue
		case b >= 0xC2 && b <= 0xDF:
			c.need, c.lower, c.upper = 1, 0x80, 0xBF
		case b >= 0xE0 && b <= 0xEF:
			c.need, c.lower, c.upper = 2, 0x80, 0xBF
			if b == 0xE0 {
				c.lower = 0xA0
			}
			if b == 0xED {
				c.upper = 0x9F
			}
		case b >= 0xF0 && b <= 0xF4:
			c.need, c.lower, c.upper = 3, 0x80, 0xBF
			if b == 0xF0 {
				c.lower = 0x90
			}
			if b == 0xF4 {
				c.upper = 0x8F
			}
		default:
			c.emit([]byte(string(utf8.RuneError)), 1)
			i++
			continue
		}
		c.pend[0], c.npend = b, 1
		i++
	}
	return len(p), nil
}

// emit counts units UTF-16 code units and retains their (valid UTF-8) bytes
// while the buffer has room. A sequence that does not fit is dropped whole.
func (c *TextOutputCapture) emit(bytes []byte, units int64) {
	c.total += units
	room := c.maxBytes - int64(len(c.buf))
	if room >= int64(len(bytes)) {
		c.buf = append(c.buf, bytes...)
		return
	}
	// ASCII runs may be kept in part; a multi-byte sequence never is.
	if len(bytes) == int(units) && room > 0 {
		c.buf = append(c.buf, bytes[:room]...)
	}
}

// Append appends a string chunk.
func (c *TextOutputCapture) Append(chunk string) { _, _ = c.Write([]byte(chunk)) }

// snapshot is the retained text and the length a flush of the decoder would
// give now: a sequence still waiting for bytes counts as one U+FFFD.
func (c *TextOutputCapture) snapshot() (string, int64) {
	text, total := string(c.buf), c.total
	if c.npend > 0 {
		text += string(utf8.RuneError)
		total++
	}
	return text, total
}

// Text returns a copy of the retained prefix: at most maxLength UTF-16 code
// units. A surrogate pair the cut would split is dropped whole, since UTF-8
// cannot carry the lone half.
func (c *TextOutputCapture) Text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	text, total := c.snapshot()
	if total <= c.maxChars {
		return text
	}
	var seen int64
	end := len(text)
	for i, r := range text {
		units := int64(1)
		if r >= 0x10000 {
			units = 2
		}
		if seen+units > c.maxChars {
			end = i
			break
		}
		seen += units
	}
	return strings.Clone(text[:end])
}

// Length is the number of UTF-16 code units written, retained or not.
func (c *TextOutputCapture) Length() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, total := c.snapshot()
	return total
}
