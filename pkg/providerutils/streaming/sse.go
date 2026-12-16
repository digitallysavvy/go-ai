package streaming

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
)

// SSEEvent represents a single Server-Sent Event
type SSEEvent struct {
	// Event type (e.g., "message", "error", "done")
	Event string

	// Event data
	Data string

	// Event ID (optional)
	ID string

	// Retry time in milliseconds (optional)
	Retry int
}

// sseScannerInitialBufferSize is the starting size of the per-line buffer
// bufio.Scanner uses while splitting an SSE stream. bufio.Scanner otherwise
// caps every token (here, one SSE line) at bufio.MaxScanTokenSize (64 KiB)
// with no way to opt out, which is far smaller than realistic single-line SSE
// payloads (a large base64 image or audio chunk, a long tool-call-arguments
// delta); the real bound is the maximum event size below.
const sseScannerInitialBufferSize = 64 * 1024

// DefaultMaxEventSize is the default limit of one server-sent event, in
// characters (UTF-16 code units, as eventsource-parser counts them): TS
// parseJsonEventStream DEFAULT_MAX_EVENT_SIZE, 64 * 1024 * 1024 (aa7cb79b9c).
const DefaultMaxEventSize = 64 * 1024 * 1024

// LargeEventMaxSize is the limit TS passes as maxEventSize where one event
// carries every generated base64 result: the gateway video result event
// (MAX_RESULT_EVENT_SIZE) and the OpenAI / xAI Responses streams
// (MAX_RESPONSES_EVENT_SIZE), 512 * 1024 * 1024 characters.
const LargeEventMaxSize = 512 * 1024 * 1024

// SSEParseErrorTypeMaxBufferSizeExceeded is the Type of the error a stream
// fails with when one event is larger than the maximum event size (TS
// eventsource-parser ParseError type 'max-buffer-size-exceeded').
const SSEParseErrorTypeMaxBufferSizeExceeded = "max-buffer-size-exceeded"

// SSEParseError is the Go form of the eventsource-parser ParseError that
// parseJsonEventStream fails with when a single event exceeds the maximum
// event size. Match it with errors.As.
type SSEParseError struct {
	// Type is SSEParseErrorTypeMaxBufferSizeExceeded.
	Type string
	// MaxBufferSize is the limit that was exceeded, in characters.
	MaxBufferSize int
}

// Error returns the eventsource-parser message.
func (e *SSEParseError) Error() string {
	return fmt.Sprintf("Buffered data exceeded max buffer size of %d characters", e.MaxBufferSize)
}

// SSEParserOption configures NewSSEParserWithOptions.
type SSEParserOption func(*SSEParser)

// WithMaxEventSize sets the maximum size of a single event in characters
// (TS parseJsonEventStream maxEventSize). The parser fails with an
// *SSEParseError when the unfinished line plus the data collected for the
// event in progress is larger. A value of zero or less keeps the default,
// DefaultMaxEventSize.
func WithMaxEventSize(maxEventSize int) SSEParserOption {
	return func(p *SSEParser) {
		if maxEventSize > 0 {
			p.maxEventSize = maxEventSize
		}
	}
}

// SSEParser parses Server-Sent Events from a stream
type SSEParser struct {
	scanner *bufio.Scanner
	err     error
	started bool
	// unterminated is set by the split function when the token it just
	// returned is the stream's final line with no line terminator after it.
	unterminated bool

	// maxEventSize is the limit of one event in characters; reader is the
	// source, closed when the limit is exceeded (TS cancels the body).
	maxEventSize int
	reader       io.Reader

	// Incremental state of the line in progress, so a line that arrives in
	// many reads is scanned once: scanned bytes are known to hold no line
	// terminator, lineCounted bytes are counted into lineUnits characters.
	scanned     int
	lineCounted int
	lineUnits   int
	// dataUnits is the length of the data collected for the event in
	// progress (TS `data.length`).
	dataUnits int
}

// utf16Units counts the UTF-16 code units of the complete UTF-8 sequences at
// the start of b and returns how many bytes they take; an incomplete
// sequence at the end is left uncounted. An invalid byte counts as one unit
// (the replacement character it decodes to), so the count never falls below
// what TextDecoderStream hands eventsource-parser.
func utf16Units(b []byte) (units, n int) {
	for n < len(b) {
		if b[n] < utf8.RuneSelf {
			units++
			n++
			continue
		}
		if !utf8.FullRune(b[n:]) {
			break
		}
		r, size := utf8.DecodeRune(b[n:])
		units++
		if r >= 0x10000 {
			units++
		}
		n += size
	}
	return units, n
}

// stringUnits is the UTF-16 length of s (JS `s.length`).
func stringUnits(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r >= 0x10000 {
			n++
		}
	}
	return n
}

// exceeded closes the source and returns the max-buffer-size error (TS
// EventSourceParserStream errors the stream, and the response body is
// cancelled).
func (p *SSEParser) exceeded() error {
	if c, ok := p.reader.(io.Closer); ok {
		_ = c.Close()
	}
	return &SSEParseError{Type: SSEParseErrorTypeMaxBufferSizeExceeded, MaxBufferSize: p.maxEventSize}
}

// needMore is called when the buffered bytes hold no complete line: TS
// checkBufferSize runs at the end of every feed, over the unfinished line
// and the event data collected so far.
func (p *SSEParser) needMore(data []byte, scanned int) (int, []byte, error) {
	p.scanned = scanned
	units, n := utf16Units(data[p.lineCounted:])
	p.lineUnits += units
	p.lineCounted += n
	if p.lineUnits+p.dataUnits > p.maxEventSize {
		return 0, nil, p.exceeded()
	}
	return 0, nil, nil
}

// token returns a finished line and resets the line-in-progress state.
func (p *SSEParser) token(advance int, line []byte) (int, []byte, error) {
	p.scanned, p.lineCounted, p.lineUnits = 0, 0, 0
	return advance, line, nil
}

// scanSSELines splits on "\n", "\r\n" and a bare "\r", the three line
// terminators of the SSE spec (bufio.ScanLines knows only the first two).
// The stream's final bytes with no terminator after them (including a lone
// trailing "\r", which eventsource-parser holds back as a possible CRLF half)
// come back as one last token with p.unterminated set.
func (p *SSEParser) scanSSELines(data []byte, atEOF bool) (advance int, line []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	from := p.scanned
	if from > len(data) {
		from = 0
	}
	i := bytes.IndexAny(data[from:], "\r\n")
	if i < 0 {
		if atEOF {
			p.unterminated = true
			return p.token(len(data), data)
		}
		return p.needMore(data, len(data))
	}
	i += from
	if data[i] == '\n' {
		return p.token(i+1, data[:i])
	}
	// Bare CR or the CR of a CRLF pair: look at the next byte to tell them apart.
	if i+1 < len(data) {
		if data[i+1] == '\n' {
			return p.token(i+2, data[:i])
		}
		return p.token(i+1, data[:i])
	}
	if atEOF {
		p.unterminated = true
		return p.token(i+1, data[:i])
	}
	return p.needMore(data, i)
}

// NewSSEParser creates a new SSE parser for the given reader. A single event
// is limited to DefaultMaxEventSize characters.
func NewSSEParser(r io.Reader) *SSEParser {
	return NewSSEParserWithOptions(r)
}

// NewSSEParserWithOptions creates an SSE parser with options, such as
// WithMaxEventSize (TS parseJsonEventStream { maxEventSize }).
func NewSSEParserWithOptions(r io.Reader, opts ...SSEParserOption) *SSEParser {
	p := &SSEParser{maxEventSize: DefaultMaxEventSize, reader: r}
	for _, opt := range opts {
		opt(p)
	}
	// A line of maxEventSize characters takes at most three bytes a
	// character (an invalid byte counts as one), so the scanner's own limit
	// never fires before the event limit does.
	maxLine := math.MaxInt
	if p.maxEventSize <= (math.MaxInt-64)/3 {
		maxLine = 3*p.maxEventSize + 64
	}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, sseScannerInitialBufferSize), maxLine)
	p.scanner = scanner
	scanner.Split(p.scanSSELines)
	return p
}

// Next returns the next SSE event from the stream
// Returns io.EOF when the stream is complete
func (p *SSEParser) Next() (*SSEEvent, error) {
	if p.err != nil {
		return nil, p.err
	}

	event := &SSEEvent{}
	// The data lines joined with "\n", built as they arrive: a slice of lines
	// would cost a 16-byte header for each line, so a stream of empty data
	// lines (one unit of the limit each) held 16 bytes per unit.
	var data strings.Builder
	dataLines := 0

	for p.scanner.Scan() {
		if p.unterminated {
			// The final line has no terminator: eventsource-parser keeps it
			// as an incomplete line, and EventSourceParserStream (3.1.1, the
			// version TS provider-utils resolves) has no flush, so it is
			// never parsed.
			break
		}
		// TS decodes the whole stream (TextDecoderStream) before
		// eventsource-parser sees it, so every field, not only data, has
		// each maximal invalid UTF-8 subpart as one U+FFFD (a line end
		// always ends an incomplete sequence, so per-line decoding equals
		// the stream decode).
		line := textdecode.ReplaceInvalidString(p.scanner.Text())
		if !p.started {
			// TS TextDecoderStream (ignoreBOM false) drops one leading
			// byte order mark; eventsource-parser then drops a leading
			// mis-decoded BOM "\u00ef\u00bb\u00bf" (the text "ï»¿") at the
			// start of its first chunk.
			p.started = true
			line = strings.TrimPrefix(line, "\ufeff")
			line = strings.TrimPrefix(line, "\u00ef\u00bb\u00bf")
		}

		// Empty line signals end of event. Like eventsource-parser, an event
		// is dispatched only when it has a data field; an empty "data:" line
		// dispatches an event with empty data (the consumer's JSON parse then
		// fails, as in TS), while an event with no data field is dropped.
		if line == "" {
			p.dataUnits = 0
			if dataLines > 0 {
				event.Data = data.String()
				return event, nil
			}
			// Nothing to dispatch: the event type, id and retry are reset.
			event = &SSEEvent{}
			continue
		}

		// Parse the line
		if strings.HasPrefix(line, ":") {
			// Comment line, ignore
			continue
		}

		// Split by first colon
		colonIdx := strings.Index(line, ":")
		field := line
		value := ""
		if colonIdx != -1 {
			// A line without a colon is a field with an empty value.
			field = line[:colonIdx]
			value = line[colonIdx+1:]
		}

		// Remove leading space from value
		if len(value) > 0 && value[0] == ' ' {
			value = value[1:]
		}

		// Process field
		switch field {
		case "event":
			event.Event = value
		case "data":
			if dataLines > 0 {
				p.dataUnits++ // the "\n" that joins the lines
			}
			p.dataUnits += stringUnits(value)
			if p.dataUnits > p.maxEventSize {
				p.err = p.exceeded()
				return nil, p.err
			}
			if dataLines > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(value)
			dataLines++
		case "id":
			// eventsource-parser 3.1.1 ignores an id field that contains
			// NUL: the id of the event stays what it was.
			if !strings.Contains(value, "\x00") {
				event.ID = value
			}
		case "retry":
			// eventsource-parser accepts only ASCII digits (/^\d+$/) and
			// reports anything else as an invalid retry.
			if retry, ok := parseSSERetry(value); ok {
				event.Retry = retry
			}
		}
	}

	// Check for scanner error
	if err := p.scanner.Err(); err != nil {
		if errwalk.Is(err, bufio.ErrTooLong) {
			err = p.exceeded()
		}
		p.err = err
		return nil, err
	}

	// End of stream. An event still pending (data lines with no closing
	// blank line) is dropped: eventsource-parser dispatches only on a blank
	// line, and EventSourceParserStream never flushes or resets the parser
	// when its input ends.
	p.err = io.EOF
	return nil, io.EOF
}

// parseSSERetry parses a retry value made only of ASCII digits (TS
// eventsource-parser /^\d+$/), returning false for anything else or for a
// value that does not fit an int.
func parseSSERetry(value string) (int, bool) {
	if value == "" {
		return 0, false
	}
	n := 0
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		if n > (math.MaxInt-int(c-'0'))/10 {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

// Err returns any error that occurred during parsing
func (p *SSEParser) Err() error {
	if p.err == io.EOF {
		return nil
	}
	return p.err
}

// ParseSSEStream parses an entire SSE stream and returns all events
func ParseSSEStream(r io.Reader) ([]*SSEEvent, error) {
	parser := NewSSEParser(r)
	var events []*SSEEvent

	for {
		event, err := parser.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}

	return events, nil
}

// SSEWriter writes Server-Sent Events to a writer
type SSEWriter struct {
	writer io.Writer
}

// NewSSEWriter creates a new SSE writer
func NewSSEWriter(w io.Writer) *SSEWriter {
	return &SSEWriter{writer: w}
}

// WriteEvent writes an SSE event to the stream
func (w *SSEWriter) WriteEvent(event SSEEvent) error {
	var buf bytes.Buffer

	// Write event type if present
	if event.Event != "" {
		_, _ = fmt.Fprintf(&buf, "event: %s\n", event.Event)
	}

	// Write ID if present
	if event.ID != "" {
		_, _ = fmt.Fprintf(&buf, "id: %s\n", event.ID)
	}

	// Write retry if present
	if event.Retry > 0 {
		_, _ = fmt.Fprintf(&buf, "retry: %d\n", event.Retry)
	}

	// Write data (can be multiple lines)
	if event.Data != "" {
		lines := strings.Split(event.Data, "\n")
		for _, line := range lines {
			_, _ = fmt.Fprintf(&buf, "data: %s\n", line)
		}
	}

	// Write empty line to signal end of event
	buf.WriteString("\n")

	// Write to underlying writer
	_, err := w.writer.Write(buf.Bytes())
	return err
}

// WriteData is a convenience method to write a data-only event
func (w *SSEWriter) WriteData(data string) error {
	return w.WriteEvent(SSEEvent{Data: data})
}

// WriteNamedEvent is a convenience method to write an event with a type and data
func (w *SSEWriter) WriteNamedEvent(eventType, data string) error {
	return w.WriteEvent(SSEEvent{
		Event: eventType,
		Data:  data,
	})
}

// WriteDone writes a "done" event to signal stream completion
func (w *SSEWriter) WriteDone() error {
	return w.WriteEvent(SSEEvent{
		Event: "done",
		Data:  "[DONE]",
	})
}

// RawChunkValue is the value a raw stream part carries for an SSE data
// payload (TS `rawValue: chunk.rawValue` from parseJsonEventStream): the
// parsed JSON, or nil when the payload is not valid JSON, as safeParseJSON
// returns `rawValue: undefined` for a JSONParseError. A payload that parses
// but fails the chunk schema keeps its parsed value.
func RawChunkValue(data string) interface{} {
	// safeParseJSON (secureJsonParse) fails on a forbidden __proto__ /
	// constructor.prototype key: rawValue is undefined.
	if securejson.Check([]byte(data)) != nil {
		return nil
	}
	var raw interface{}
	if err := jsonexact.Unmarshal([]byte(data), &raw); err != nil {
		return nil
	}
	return raw
}

// IsStreamDone reports whether an SSE event is the `[DONE]` sentinel that
// OpenAI-style streams send. Only the data counts: TS parseJsonEventStream
// ignores SSE event names entirely and skips just `data === '[DONE]'`, so a
// frame named `event: done` that carries a JSON payload is an ordinary chunk.
func IsStreamDone(event *SSEEvent) bool {
	return event.Data == "[DONE]"
}
