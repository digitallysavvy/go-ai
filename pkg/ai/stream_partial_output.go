package ai

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// partialOutputTracker mirrors TS createOutputTransformStream's partial-output
// state: the partial is parsed from the text of the step's FIRST text block
// (the block of the step's first text part) only (later text blocks of the same step are ignored), the state resets at
// every start-step and retry boundary, and a partial is published only when
// its serialised value changes. In the transform path it is fed the chunks
// that leave the experimental_transform chain, so the partial follows the
// transformed text (TS applies the output stage after user transforms).
type partialOutputTracker struct {
	firstTextID string
	hasFirstID  bool
	text        string
	textAcc     *strings.Builder // the bytes of text (growText)
	lastKey     string
	hasLast     bool
	// arrayParser scans a built-in ArrayOutput's elements incrementally
	// (TS createArrayStreamParser, 91a67c2f56); arrayChecked reports that
	// it was set up for this stream state, lastArrayPartial is its last
	// published partial.
	// parsedText is set by observe when the publication it reported was
	// parsed from text (not taken from arrayParser).
	parsedText       bool
	viaArray         bool // the publication was a snapshot of arrayParser
	arrayParser      *arrayOutputStreamParser
	arrayChecked     bool
	lastArrayPartial any
}

func (t *partialOutputTracker) reset() { *t = partialOutputTracker{} }

// observe folds one chunk in and reports a partial to publish, if any.
func (t *partialOutputTracker) observe(ctx context.Context, spec outputProcessor, c provider.StreamChunk) (partial any, publish bool, err error) {
	t.parsedText, t.viaArray = false, false
	switch c.Type {
	case provider.ChunkTypeStartStep:
		t.reset()
		return nil, false, nil
	case provider.ChunkTypeText, provider.ChunkTypeTextStart, provider.ChunkTypeTextEnd:
	default:
		return nil, false, nil
	}
	// TS firstTextChunkId is the id of the step's first text part of any
	// kind (text-start, text-delta or text-end).
	if !t.hasFirstID {
		t.hasFirstID = true
		t.firstTextID = c.ID
	} else if c.ID != t.firstTextID {
		return nil, false, nil
	}
	if c.Type != provider.ChunkTypeText {
		return nil, false, nil
	}
	t.text = growText(&t.textAcc, t.text, c.Text)
	if c.Text == "" && len(c.ProviderMetadata) > 0 {
		return nil, false, nil
	}
	// Built-in arrays publish only changed snapshots, so a growing array is
	// not reparsed, revalidated or serialized on every chunk (TS
	// stream-text.ts createOutputTransformStream, 91a67c2f56).
	if !t.arrayChecked {
		t.arrayChecked = true
		t.arrayParser = newArrayOutputStreamParser(ctx, spec)
	}
	if t.arrayParser != nil {
		partial, publish, fallback := t.arrayParser.feed(ctx, c.Text)
		if !fallback {
			if publish {
				t.lastArrayPartial = partial
				t.viaArray = true
			}
			return partial, publish, nil
		}
		t.arrayParser = nil
		if t.lastArrayPartial != nil {
			if key, ok := partialOutputDedupKey(t.lastArrayPartial); ok {
				t.lastKey, t.hasLast = key, true
			}
		}
	}
	p, ok, perr := spec.parsePartialOutput(ctx, ParsePartialOutputOptions{Text: t.text})
	if perr != nil {
		return nil, false, perr
	}
	if !ok {
		return nil, false, nil
	}
	key, ok := partialOutputDedupKey(p)
	if !ok || (t.hasLast && key == t.lastKey) {
		return nil, false, nil
	}
	t.hasLast = true
	t.lastKey = key
	t.parsedText = true
	return p, true, nil
}

// arrayOutputPkgPath is this package's import path, to recognize the built-in
// ArrayOutput type.
var arrayOutputPkgPath = reflect.TypeOf(partialOutputTracker{}).PkgPath()

// arrayOutputStreamParser is StreamText's ArrayOutput stage of TS
// createArrayOutputStreamParser (util/array-output-stream.ts): it parses and
// validates each delimited element once, keeping the last element pending
// until another starts or the enclosing object closes (as the partial JSON
// parser drops an incomplete last element). A nonstandard envelope or
// malformed JSON falls back to the output's own partial parser. Invalid
// elements are skipped, as ArrayOutput's partial parser does.
type arrayOutputStreamParser struct {
	scanner        arrayElementScanner
	ctx            context.Context
	spec           outputProcessor
	sliceType      reflect.Type
	pending        []reflect.Value
	elements       reflect.Value
	publishedCount int
	published      bool
}

// isBuiltinArrayOutput reports whether v is an ArrayOutput of this package.
func isBuiltinArrayOutput(v any) bool {
	t := reflect.TypeOf(v)
	return t != nil && t.Kind() == reflect.Pointer && t.Elem().PkgPath() == arrayOutputPkgPath && strings.HasPrefix(t.Elem().Name(), "arrayOutput[")
}

// newArrayOutputStreamParser returns the incremental parser for a built-in
// ArrayOutput, or nil for any other output.
func newArrayOutputStreamParser(ctx context.Context, spec outputProcessor) *arrayOutputStreamParser {
	if !isBuiltinArrayOutput(spec) {
		return nil
	}
	empty, ok, err := spec.parsePartialOutput(ctx, ParsePartialOutputOptions{Text: `{"elements":[]}`})
	if err != nil || !ok || empty == nil || reflect.TypeOf(empty).Kind() != reflect.Slice {
		return nil
	}
	sliceType := reflect.TypeOf(empty)
	return &arrayOutputStreamParser{spec: spec, sliceType: sliceType, elements: reflect.MakeSlice(sliceType, 0, 0)}
}

func (p *arrayOutputStreamParser) elementStart() { p.publishPending() }
func (p *arrayOutputStreamParser) closed()       { p.publishPending() }

// elementDone parses and validates the element text once: false means
// malformed JSON (fall back). A schema failure skips the element.
func (p *arrayOutputStreamParser) elementDone(text string) bool {
	if !json.Valid([]byte(text)) {
		return false
	}
	// The output's own partial parser validates (with defaults) and types a
	// one-element array: the element's schema check and conversion, once.
	parsed, ok, err := p.spec.parsePartialOutput(p.ctx, ParsePartialOutputOptions{Text: `{"elements":[` + text + `]}`})
	if err != nil {
		return false
	}
	if ok {
		if v := reflect.ValueOf(parsed); v.Kind() == reflect.Slice && v.Len() == 1 {
			p.pending = []reflect.Value{v.Index(0)}
		}
	}
	return true
}

func (p *arrayOutputStreamParser) publishPending() {
	if len(p.pending) > 0 {
		p.elements = reflect.Append(p.elements, p.pending...)
	}
	p.pending = nil
}

// feed scans textDelta and returns a snapshot to publish when the element
// count changed, or fallback for a nonstandard envelope or malformed JSON.
func (p *arrayOutputStreamParser) feed(ctx context.Context, textDelta string) (partial any, publish bool, fallback bool) {
	p.ctx = ctx
	fallback = p.scanner.scan(textDelta, p)
	p.ctx = nil
	if fallback {
		return nil, false, true
	}
	if p.scanner.inPrefix() || (p.published && p.publishedCount == p.elements.Len()) {
		return nil, false, false
	}
	p.published = true
	p.publishedCount = p.elements.Len()
	// A snapshot keeps later chunks from changing an emitted array.
	snapshot := reflect.MakeSlice(p.sliceType, p.elements.Len(), p.elements.Len())
	reflect.Copy(snapshot, p.elements)
	return snapshot.Interface(), true, false
}

// partialLog records every partial output StreamText's output stage publishes,
// in order, so an element stream reads the same partial sequence TS
// createElementStreamTransform reads from createOutputTransformStream
// (91a67c2f56): parsed incrementally, from the step's first text block, and
// reset at step and stream retry boundaries, which the public stream does not
// mark. Readers replay it from the start and block for values not published
// yet; close ends it with the run's error.
//
// Storage is compact: a publication parsed from text keeps no value, only the
// text it was parsed from (shared with the previous publication of the same
// growing text), and is parsed again when read. A built-in array publication
// keeps a count into one append-only element list. So the log is linear in the
// text and element count, not in their product. For that reason partial
// parsers (partialOutputProcessor.parsePartialOutput, and the element and
// schema validators it calls) must be pure functions of the text: a parser with
// state or side effects would give a reader another value than the one the
// stream published, and a parser that fails on a re-read ends the reader with
// that error. Only this package's outputs can be used (outputProcessor has
// unexported methods) and they are pure.
//
// A single-consumer log (consume) is for StreamTextLowMemory: the one reader
// drops each entry as it reads it, and disable stops (and clears) the log when
// another accessor claims the stream instead. That reader is also the one that
// drains the chunk buffer (StreamTextResult.allPartialOutputs), pulling a chunk
// only when no entry is ready, so the producer's backpressure (the chunk buffer
// limit) bounds the unread entries too: an entry is added before the chunk it
// belongs to is pushed, so at most the chunks that fit the buffer plus the one
// being pushed have entries waiting.
type partialLog struct {
	mu      sync.Mutex
	cond    *sync.Cond
	entries []partialEntry
	base    int // index of entries[0] (consume mode drops read entries)
	// chains holds the texts the lazily stored partials were parsed from: a
	// publication that extends the previous text appends only its new bytes,
	// so n publications of one growing text cost O(text), not O(n * text).
	chains [][]byte
	// arrays holds, per array parser, its element list (append only: the
	// snapshot of a publication is the first n elements).
	arrays     []reflect.Value
	arrayOwner *arrayOutputStreamParser
	spec       outputProcessor
	consume    bool
	disabled   bool
	done       bool
	err        error
	// notify, when set, is called (without l.mu) after an entry is added or
	// the log closes, so a reader that waits on something else (the chunk
	// buffer of a low-memory result) can re-check ready.
	notify func()
}

// partialEntry is a published partial: the value itself, or (lazy) the first
// n bytes of chains[chain] parsed again by the output when it is read, or
// (arr) the first n elements of arrays[chain].
type partialEntry struct {
	v     any
	lazy  bool
	arr   bool
	chain int
	n     int
}

func newPartialLog() *partialLog {
	l := &partialLog{}
	l.cond = sync.NewCond(&l.mu)
	return l
}

// push appends the entry fill builds (under the lock, so a reader never sees
// an entry before its text or elements are in place) and wakes the readers.
func (l *partialLog) push(fill func() partialEntry) {
	l.mu.Lock()
	if !l.disabled {
		l.entries = append(l.entries, fill())
	}
	l.mu.Unlock()
	l.cond.Broadcast()
	if l.notify != nil {
		l.notify()
	}
}

func (l *partialLog) add(v any) {
	if l == nil {
		return
	}
	l.push(func() partialEntry { return partialEntry{v: v} })
}

// addParsed records the partial that spec.parsePartialOutput returned for
// text without keeping the parsed value: the value is parsed again, from the
// same text, when a reader asks for it. Streams of structured or plain text
// output keep one copy of the growing text instead of every partial value.
func (l *partialLog) addParsed(spec outputProcessor, text string) {
	if l == nil {
		return
	}
	l.push(func() partialEntry {
		l.spec = spec
		e := partialEntry{lazy: true, n: len(text)}
		if k := len(l.chains) - 1; k >= 0 && len(text) >= len(l.chains[k]) && text[:len(l.chains[k])] == string(l.chains[k]) {
			l.chains[k] = append(l.chains[k], text[len(l.chains[k]):]...)
			e.chain = k
		} else {
			l.chains = append(l.chains, []byte(text))
			e.chain = len(l.chains) - 1
		}
		return e
	})
}

// addArray records the snapshot of a built-in array parser: its current
// elements, stored once per parser.
func (l *partialLog) addArray(owner *arrayOutputStreamParser, elems reflect.Value) {
	if l == nil {
		return
	}
	l.push(func() partialEntry {
		if l.arrayOwner == owner && len(l.arrays) > 0 {
			l.arrays[len(l.arrays)-1] = elems
		} else {
			l.arrays = append(l.arrays, elems)
			l.arrayOwner = owner
		}
		return partialEntry{arr: true, n: elems.Len(), chain: len(l.arrays) - 1}
	})
}

func (l *partialLog) close(err error) {
	if l == nil {
		return
	}
	l.mu.Lock()
	if !l.done {
		l.done, l.err = true, err
	}
	l.mu.Unlock()
	l.cond.Broadcast()
	if l.notify != nil {
		l.notify()
	}
}

// ready reports whether next(i) would return without waiting: the entry
// exists or the log is closed.
func (l *partialLog) ready(i int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return i-l.base < len(l.entries) || l.done
}

// disable stops recording and drops what was recorded (another accessor took
// the only stream of a low-memory result).
func (l *partialLog) disable() {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.disabled = true
	l.entries, l.chains, l.arrays = nil, nil, nil
	l.mu.Unlock()
}

// wake releases readers blocked in next so they can check stop again. The
// lock is held while broadcasting: the waiters evaluate stop under it, and a
// broadcast made between that evaluation and Wait would be lost.
func (l *partialLog) wake() {
	l.mu.Lock()
	l.cond.Broadcast()
	l.mu.Unlock()
}

// next returns the i-th published partial, blocking until it exists, the log
// closes (ok false, with the run's error) or stop reports true.
func (l *partialLog) next(i int, stop func() bool) (v any, ok bool, err error) {
	l.mu.Lock()
	for i-l.base >= len(l.entries) && !l.done && (stop == nil || !stop()) {
		l.cond.Wait()
	}
	if i-l.base >= len(l.entries) || i < l.base {
		defer l.mu.Unlock()
		return nil, false, l.err
	}
	e, spec := l.entries[i-l.base], l.spec
	var text string
	var arr reflect.Value
	switch {
	case e.lazy:
		text = string(l.chains[e.chain][:e.n])
	case e.arr:
		arr = l.arrays[e.chain]
	}
	if l.consume && i == l.base {
		l.entries[0] = partialEntry{}
		l.entries = l.entries[1:]
		l.base++
	}
	l.mu.Unlock()
	switch {
	case e.arr:
		// A copy: a reader cannot change the log or another reader's slice.
		view := reflect.MakeSlice(arr.Type(), e.n, e.n)
		reflect.Copy(view, arr.Slice(0, e.n))
		return view.Interface(), true, nil
	case e.lazy:
		p, parsed, perr := spec.parsePartialOutput(context.Background(), ParsePartialOutputOptions{Text: text})
		if perr != nil || !parsed {
			if perr == nil {
				perr = errors.New("partial output no longer parses")
			}
			return nil, false, perr
		}
		return p, true, nil
	}
	return e.v, true, nil
}

// partialOutputLog returns the result's partial log when spec is the output
// the call parses its partial outputs with, else nil.
func (r *StreamTextResult) partialOutputLog(spec any) *partialLog {
	if r == nil || r.partials == nil || spec == nil {
		return nil
	}
	if !sameOutputValue(spec, r.partialsOutput) {
		return nil
	}
	return r.partials
}

// sameOutputValue reports a == b for Output values, false when their dynamic
// type is not comparable.
func sameOutputValue(a, b any) (same bool) {
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return a != nil && a == b
}
