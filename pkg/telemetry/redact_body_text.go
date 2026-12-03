package telemetry

import (
	"bytes"
	"encoding/json"
	"io"
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// maxStringUnwrap bounds how many times a JSON string that itself holds JSON
// (a double-encoded body) is opened.
const maxStringUnwrap = 3

// placeholderJSON is what replaces a text the redactor cannot read.
var placeholderJSON = []byte(`"` + redactedToolValue + `"`)

// redactTextBody redacts a request or response body held as text or bytes.
// The decision is made on the structure of the text, never on substrings:
//
//  1. Strip a UTF-8 byte order mark and JSON whitespace (space, tab, CR, LF)
//     at both ends. An empty rest is returned unchanged.
//  2. First byte `{`, `[` or `"` (the text claims to be JSON): it must be
//     one or more JSON values separated by JSON whitespace (one value, JSON
//     Lines, concatenated values). Each value is decoded, redacted on the
//     decoded tree (redactDecoded) and, only when something changed,
//     re-encoded in place; every other byte (formatting, key order, number
//     spelling, escapes) is kept. A text that does not decode (truncated,
//     trailing garbage, nested deeper than the decoder allows, a value that
//     the decoder rejects) is replaced whole by the JSON string "[redacted]":
//     the redactor cannot prove it is free of credentials.
//  3. Otherwise, text made only of server-sent-event lines (`data:`,
//     `event:`, `id:`, `retry:`, comments): each event's data payload is
//     handled as in rule 2 when its first byte claims JSON (payload replaced
//     by the string "[redacted]" when it does not decode), else kept. The
//     payload `[DONE]` (the end-of-stream sentinel) is kept.
//  4. Anything else (binary, multipart, form, plain text) is returned
//     unchanged: it carries no structure under which a tool or BYOK
//     credential lives (those exist only in JSON bodies).
//
// Duplicate object keys: the decoded view keeps the last value of a repeated
// key. A value with a repeated key anywhere is therefore re-encoded from the
// decoded view (the earlier values are dropped), never returned raw, because
// the raw text still carries them. Invalid UTF-8 in a changed value becomes
// U+FFFD (the decoder's view). Numbers keep their spelling (json.Number).
// Every step is linear in the size of the text.
func redactTextBody(raw []byte) ([]byte, bool) {
	start, end := trimJSONSpace(raw)
	if start >= end {
		return raw, false
	}
	body := raw[start:end]
	switch body[0] {
	case '{', '[', '"':
		out, changed, ok := redactJSONValues(body, 0)
		if !ok {
			return placeholderJSON, true
		}
		if !changed {
			return raw, false
		}
		return splice(raw, start, end, out), true
	}
	if out, changed, ok := redactSSE(body); ok {
		if !changed {
			return raw, false
		}
		return splice(raw, start, end, out), true
	}
	return raw, false
}

func splice(raw []byte, start, end int, mid []byte) []byte {
	out := make([]byte, 0, start+len(mid)+len(raw)-end)
	out = append(out, raw[:start]...)
	out = append(out, mid...)
	return append(out, raw[end:]...)
}

func isJSONSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// trimJSONSpace returns the bounds of raw without a leading BOM and JSON
// whitespace at either end.
func trimJSONSpace(raw []byte) (int, int) {
	start, end := 0, len(raw)
	if bytes.HasPrefix(raw, []byte("\xef\xbb\xbf")) {
		start = 3
	}
	for start < end && isJSONSpace(raw[start]) {
		start++
	}
	for end > start && isJSONSpace(raw[end-1]) {
		end--
	}
	return start, end
}

// redactJSONValues redacts a text of one or more JSON values. ok is false
// when text is not exactly that (nothing is returned then). out is only
// meaningful when changed.
func redactJSONValues(text []byte, unwrap int) (out []byte, changed, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(text))
	var res []byte
	last := 0 // end of the text already copied into res
	for {
		var raw json.RawMessage
		valueStart := int(dec.InputOffset())
		err := dec.Decode(&raw)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false, false
		}
		valueEnd := int(dec.InputOffset())
		// The value starts at the first non-space byte after the previous
		// value.
		for valueStart < valueEnd && isJSONSpace(text[valueStart]) {
			valueStart++
		}
		enc, vChanged, vOK := redactJSONValue(raw, unwrap, false)
		if !vOK {
			return nil, false, false
		}
		if !vChanged {
			continue
		}
		res = append(res, text[last:valueStart]...)
		res = append(res, enc...)
		last = valueEnd
		changed = true
	}
	if !changed {
		return nil, false, true
	}
	res = append(res, text[last:]...)
	return res, true, true
}

// credentialBodyKeys are the keys of a body object the redaction reads
// (redactBody): provider tool definitions, and the Gateway request options.
var credentialBodyKeys = map[string]bool{"tools": true, "providerOptions": true, "requests": true}

// redactJSONValue redacts one valid JSON value (raw has no surrounding
// space). Only the credential keys of an object are decoded; the rest of an
// ordinary body is skipped over, so an unchanged body costs one scan, not a
// decode. When something changes, the value is decoded whole, redacted on the
// tree and re-encoded (out is that encoding). A repeated key inside the
// credential positions is a change too: the earlier values are dropped (the
// decoded view keeps the last), never left in raw text. probe only reports
// whether anything would change, without building the result, so a nested
// array is not decoded and re-encoded once per level of nesting.
func redactJSONValue(raw []byte, unwrap int, probe bool) (out []byte, changed, ok bool) {
	switch raw[0] {
	case '{':
		if !objectHoldsCredentials(raw) {
			return nil, false, true
		}
		if probe {
			return nil, true, true
		}
	case '[':
		_, anyChanged := probeArray(raw, 0, unwrap)
		if !anyChanged {
			return nil, false, true
		}
		if probe {
			return nil, true, true
		}
	case '"':
		var v string
		if json.Unmarshal(raw, &v) != nil {
			return nil, false, false
		}
		red, c, vOK := redactDecodedTop(v, unwrap)
		if !vOK || !c {
			return nil, false, vOK
		}
		enc, err := marshalNoHTMLEscape(red)
		return enc, err == nil, err == nil
	default:
		return nil, false, true
	}
	// Changed (or duplicated credential keys): the whole value, decoded.
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var tree interface{}
	if dec.Decode(&tree) != nil {
		return nil, false, false
	}
	red, c := redactDecoded(tree, 0, unwrap)
	if !c {
		red = tree // duplicated keys only: the decoded view
	}
	enc, err := marshalNoHTMLEscape(red)
	if err != nil {
		return nil, false, false
	}
	return enc, true, true
}

// probeArray reports whether any element of the array text that starts at
// raw[i] would change, and the index after the array when none does. It is one
// pass over the text, nested arrays included: the work is linear in the size
// of the text however deep the arrays nest.
func probeArray(raw []byte, i, unwrap int) (end int, changed bool) {
	for i++; ; {
		i = skipSpace(raw, i)
		if raw[i] == ']' {
			return i + 1, false
		}
		if raw[i] == '[' {
			e, c := probeArray(raw, i, unwrap)
			if c {
				return 0, true
			}
			i = e
		} else {
			e := skipValue(raw, i)
			if raw[i] == '{' || raw[i] == '"' {
				if _, c, _ := redactJSONValue(raw[i:e], unwrap, true); c {
					return 0, true
				}
			}
			i = e
		}
		i = skipSpace(raw, i)
		if raw[i] == ',' {
			i++
		}
	}
}

// objectHoldsCredentials reports whether the object text raw must be
// re-encoded: one of its credential keys is repeated, holds a repeated key,
// or is redacted by redactBody. Other members are skipped, not decoded.
func objectHoldsCredentials(raw []byte) bool {
	partial := map[string]interface{}{}
	seen := map[string]bool{}
	for i := 1; ; {
		i = skipSpace(raw, i)
		if raw[i] == '}' {
			break
		}
		keyEnd := skipValue(raw, i)
		key := raw[i:keyEnd]
		i = skipSpace(raw, keyEnd) + 1 // the colon
		i = skipSpace(raw, i)
		end := skipValue(raw, i)
		var name string
		if bytes.IndexByte(key, '\\') < 0 {
			name = string(key[1 : len(key)-1])
		} else if json.Unmarshal(key, &name) != nil {
			return true
		}
		if credentialBodyKeys[name] {
			if seen[name] || hasDuplicateKeys(raw[i:end]) {
				return true
			}
			seen[name] = true
			dec := json.NewDecoder(bytes.NewReader(raw[i:end]))
			dec.UseNumber()
			var v interface{}
			if dec.Decode(&v) != nil {
				return true
			}
			partial[name] = v
		}
		i = skipSpace(raw, end)
		if raw[i] == ',' {
			i++
		}
	}
	_, changed := redactBody(partial)
	return changed
}

func skipSpace(b []byte, i int) int {
	for i < len(b) && isJSONSpace(b[i]) {
		i++
	}
	return i
}

// skipValue returns the index after the JSON value that starts at b[i] (b is
// valid JSON, checked by the decoder before).
func skipValue(b []byte, i int) int {
	switch b[i] {
	case '"':
		return skipString(b, i)
	case '{', '[':
		depth := 0
		for ; i < len(b); i++ {
			switch b[i] {
			case '"':
				i = skipString(b, i) - 1
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1
				}
			}
		}
		return i
	}
	for i < len(b) && b[i] != ',' && b[i] != '}' && b[i] != ']' && !isJSONSpace(b[i]) {
		i++
	}
	return i
}

func skipString(b []byte, i int) int {
	for i++; i < len(b); i++ {
		switch b[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return i
}

func marshalNoHTMLEscape(v interface{}) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// redactDecodedTop redacts one decoded top-level value: an object or array
// (redactDecoded), or a string that itself holds JSON (a double-encoded body,
// opened up to maxStringUnwrap times; a string whose first byte is `{` and
// does not decode is replaced, one starting with `[` or a quote is kept). Other scalars are not credentials
// containers. ok is false only when a nested text cannot be read and the
// caller must replace the whole text.
func redactDecodedTop(v interface{}, unwrap int) (interface{}, bool, bool) {
	s, isString := v.(string)
	if !isString {
		out, changed := redactDecoded(v, 0, unwrap)
		return out, changed, true
	}
	text := []byte(s)
	start, end := trimJSONSpace(text)
	if start >= end {
		return v, false, true
	}
	first := text[start]
	if first != '{' && first != '[' && first != '"' {
		return v, false, true
	}
	if unwrap >= maxStringUnwrap {
		// Past the opening limit: a string that is still JSON, or that claims
		// to be an object (a cut-off one), is replaced, never passed on unread.
		if first == '{' || json.Valid(text) || bytes.IndexByte(text, '{') >= 0 {
			return redactedToolValue, true, true
		}
		return v, false, true
	}
	inner, changed, ok := redactJSONValues(text, unwrap+1)
	if !ok {
		if first != '{' && bytes.IndexByte(text, '{') < 0 {
			// Text inside a string that starts like an array or a string, does
			// not decode and holds no object (`[DONE]`, prose): it is text, not
			// a claim. One that holds an object may be a cut-off list of tools.
			return v, false, true
		}
		return redactedToolValue, true, true
	}
	if !changed {
		return v, false, true
	}
	return string(inner), true, true
}

// redactDecoded redacts a decoded JSON object or array: an object is a body
// (redactBody: provider tool credentials in `tools`, gateway BYOK values), an
// array is a list of bodies (each element object, array or string that holds
// JSON, opened as a double-encoded body would be, is redacted the same way;
// unwrap counts the strings already opened). A nesting past cycleguard.MaxDepth is replaced. The input is
// never modified.
func redactDecoded(v interface{}, depth, unwrap int) (interface{}, bool) {
	switch x := v.(type) {
	case map[string]interface{}:
		out, changed := redactBody(x)
		return out, changed
	case string:
		// A list element: a double-encoded body.
		out, changed, ok := redactDecodedTop(x, unwrap)
		if !ok {
			return redactedToolValue, true
		}
		return out, changed
	case []interface{}:
		if depth >= cycleguard.MaxDepth {
			return redactedToolValue, true
		}
		var out []interface{}
		for i, item := range x {
			r, changed := redactDecoded(item, depth+1, unwrap)
			if !changed {
				continue
			}
			if out == nil {
				out = append([]interface{}(nil), x...)
			}
			out[i] = r
		}
		if out == nil {
			return v, false
		}
		return out, true
	}
	return v, false
}

// maxBodyIndirections bounds how many pointers / interfaces are followed from
// a body to its text (a pointer cycle is replaced, never followed).
const maxBodyIndirections = 8

// textBodyKind unwraps pointers and reports whether body is text: a string or
// a byte slice of any named type (json.RawMessage included).
func textBodyKind(body interface{}) (rv reflect.Value, isText, tooDeep bool) {
	rv = reflect.ValueOf(body)
	for i := 0; ; i++ {
		if rv.Kind() != reflect.Pointer && rv.Kind() != reflect.Interface {
			break
		}
		if rv.IsNil() {
			return rv, false, false
		}
		if i >= maxBodyIndirections {
			return rv, false, true
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.String:
		return rv, true, false
	case reflect.Slice:
		return rv, rv.Type().Elem().Kind() == reflect.Uint8, false
	}
	return rv, false, false
}

// redactTextKind redacts a body that is text held in a named string / byte
// slice type or behind pointers (the plain string, []byte and RawMessage are
// handled by redactBody before). The result has the dynamic type of the
// text (pointers are dropped). handled is false when body is not such text.
func redactTextKind(body interface{}) (out interface{}, changed, handled bool) {
	rv, isText, tooDeep := textBodyKind(body)
	if tooDeep {
		return redactedToolValue, true, true
	}
	if !isText {
		return body, false, false
	}
	var text []byte
	if rv.Kind() == reflect.String {
		text = []byte(rv.String())
	} else {
		text = rv.Bytes()
	}
	res, ok := redactTextBody(text)
	if !ok {
		return body, false, true
	}
	if rv.Kind() == reflect.String {
		return reflect.ValueOf(string(res)).Convert(rv.Type()).Interface(), true, true
	}
	cp := reflect.MakeSlice(rv.Type(), len(res), len(res))
	reflect.Copy(cp, reflect.ValueOf(res))
	return cp.Interface(), true, true
}

// redactTypedList redacts a Go list or array of bodies: an element that is
// text (string, bytes, json.RawMessage, named or behind pointers) is redacted
// as a text body; any other element is read through its JSON form (an element
// that cannot be encoded is replaced) and walked as a decoded tree. A list
// that holds nothing to redact is returned as it is.
func redactTypedList(body interface{}) (interface{}, bool) {
	rv := reflect.ValueOf(body)
	for i := 0; rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface; i++ {
		if rv.IsNil() {
			return body, false
		}
		if i >= maxBodyIndirections {
			return redactedToolValue, true
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return body, false
	}
	var out []interface{}
	for i := 0; i < rv.Len(); i++ {
		e := rv.Index(i)
		if !e.CanInterface() {
			continue
		}
		item := e.Interface()
		var r interface{}
		var changed bool
		if _, isText, tooDeep := textBodyKind(item); isText || tooDeep {
			r, changed = redactBody(item)
		} else {
			r, changed = redactTypedElement(item)
		}
		if !changed {
			continue
		}
		if out == nil {
			out = make([]interface{}, rv.Len())
			for j := range out {
				out[j] = rv.Index(j).Interface()
			}
		}
		out[i] = r
	}
	if out == nil {
		return body, false
	}
	return out, true
}

func redactTypedElement(item interface{}) (interface{}, bool) {
	rv := reflect.ValueOf(item)
	for i := 0; rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface; i++ {
		if rv.IsNil() {
			return item, false
		}
		if i >= maxBodyIndirections {
			// Behind more pointers than are followed: not readable, so replaced.
			return redactedToolValue, true
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Map, reflect.Struct, reflect.Slice, reflect.Array:
	default:
		return item, false
	}
	b, err := jsonstr.StdMarshalOmittingUnsupported(item)
	if err != nil {
		return redactedToolValue, true
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var tree interface{}
	if dec.Decode(&tree) != nil {
		return redactedToolValue, true
	}
	out, changed := redactDecoded(tree, 0, 0)
	if !changed {
		return item, false
	}
	return out, true
}

// redactSSE redacts the data payloads of a server-sent-event text. ok is
// false when text has no data line. Every other line is an SSE line: a field
// the redaction does not read, or an unknown or cut-off one, which the SSE
// rules ignore (a stream cut in the middle of a line is still a stream).
func redactSSE(text []byte) (out []byte, changed, ok bool) {
	lines := splitSSELines(text)
	hasData := false
	for _, l := range lines {
		switch sseField(l.text) {
		case sseData:
			hasData = true
		}
	}
	if !hasData {
		return nil, false, false
	}
	var res bytes.Buffer
	for i := 0; i < len(lines); {
		if sseField(lines[i].text) != sseData {
			res.Write(lines[i].text)
			res.Write(lines[i].term)
			i++
			continue
		}
		// One event's data lines are contiguous data lines (any other field
		// line or a blank line ends the group, which keeps the rewrite local;
		// the SSE data of an event is the lines joined by "\n").
		j := i
		var payload []byte
		for j < len(lines) && sseField(lines[j].text) == sseData {
			if j > i {
				payload = append(payload, '\n')
			}
			payload = append(payload, ssePayload(lines[j].text)...)
			j++
		}
		repl, rChanged := redactSSEPayload(payload)
		if !rChanged {
			for k := i; k < j; k++ {
				res.Write(lines[k].text)
				res.Write(lines[k].term)
			}
		} else {
			changed = true
			res.WriteString("data: ")
			res.Write(repl)
			res.Write(lines[j-1].term)
		}
		i = j
	}
	if !changed {
		return nil, false, true
	}
	return res.Bytes(), true, true
}

func redactSSEPayload(payload []byte) ([]byte, bool) {
	start, end := trimJSONSpace(payload)
	if start >= end {
		return nil, false
	}
	switch payload[start] {
	case '{', '[', '"':
	default:
		return nil, false
	}
	if string(payload[start:end]) == "[DONE]" {
		// The end-of-stream sentinel of the OpenAI-style streams.
		return nil, false
	}
	out, changed, ok := redactJSONValues(payload, 0)
	if !ok {
		return placeholderJSON, true
	}
	if !changed {
		return nil, false
	}
	// An SSE data line cannot hold a newline: the re-encoded values are
	// compact, but formatting kept from the raw payload could carry one.
	return bytes.ReplaceAll(bytes.ReplaceAll(out, []byte("\r"), nil), []byte("\n"), []byte(" ")), true
}

type sseLine struct{ text, term []byte }

// splitSSELines splits on CRLF, LF and CR (the SSE line terminators),
// keeping each terminator.
func splitSSELines(b []byte) []sseLine {
	var lines []sseLine
	start := 0
	for i := 0; i < len(b); i++ {
		if b[i] != '\r' && b[i] != '\n' {
			continue
		}
		end := i + 1
		if b[i] == '\r' && i+1 < len(b) && b[i+1] == '\n' {
			end = i + 2
		}
		lines = append(lines, sseLine{b[start:i], b[i:end]})
		start, i = end, end-1
	}
	if start < len(b) {
		lines = append(lines, sseLine{b[start:], nil})
	}
	return lines
}

type sseKind int

const (
	sseBlank sseKind = iota
	sseData
	sseOther // event, id, retry, comment, or any other field name (ignored)
)

func sseField(line []byte) sseKind {
	if len(line) == 0 {
		return sseBlank
	}
	if line[0] == ':' {
		return sseOther
	}
	name := line
	if i := bytes.IndexByte(line, ':'); i >= 0 {
		name = line[:i]
	}
	if string(name) == "data" {
		return sseData
	}
	return sseOther
}

// ssePayload is the value of a data line: after the first colon, minus one
// leading space.
func ssePayload(line []byte) []byte {
	i := bytes.IndexByte(line, ':')
	if i < 0 {
		return nil
	}
	v := line[i+1:]
	if len(v) > 0 && v[0] == ' ' {
		v = v[1:]
	}
	return v
}

// hasDuplicateKeys reports whether any object in the JSON text repeats a key
// (compared after decoding). A text that does not tokenize reports true (not
// provably clean).
func hasDuplicateKeys(text []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(text))
	type frame struct {
		keys    map[string]struct{}
		isObj   bool
		wantKey bool
	}
	var stack []frame
	for {
		tok, err := dec.Token()
		if err != nil {
			return err != io.EOF
		}
		if d, ok := tok.(json.Delim); ok {
			switch d {
			case '{':
				stack = append(stack, frame{keys: map[string]struct{}{}, isObj: true, wantKey: true})
				continue
			case '[':
				stack = append(stack, frame{})
				continue
			default:
				stack = stack[:len(stack)-1]
			}
		} else if n := len(stack); n > 0 && stack[n-1].isObj && stack[n-1].wantKey {
			k, _ := tok.(string)
			if _, dup := stack[n-1].keys[k]; dup {
				return true
			}
			stack[n-1].keys[k] = struct{}{}
			stack[n-1].wantKey = false
			continue
		}
		// a value ended (scalar or closed container): the enclosing object
		// wants a key next
		if n := len(stack); n > 0 && stack[n-1].isObj {
			stack[n-1].wantKey = true
		}
	}
}

// kindBehindPointers is the kind of body after its pointers / interfaces
// (at most maxBodyIndirections; a deeper chain or a nil pointer reports
// reflect.Invalid). A list behind two pointers is still a list of bodies.
func kindBehindPointers(body interface{}) reflect.Kind {
	rv := reflect.ValueOf(body)
	for i := 0; rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface; i++ {
		if rv.IsNil() || i >= maxBodyIndirections {
			return reflect.Invalid
		}
		rv = rv.Elem()
	}
	return rv.Kind()
}
