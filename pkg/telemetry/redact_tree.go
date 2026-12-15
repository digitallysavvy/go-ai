package telemetry

import (
	"bytes"
	"context"
	"encoding"
	"encoding/base64"
	"encoding/json"
	"io"
	"reflect"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// Credential redaction in one pipeline: normalise, redact, keep the original
// when nothing changed.
//
//  1. Normalise. Any Go value becomes the JSON tree the SDK's own encoder
//     writes for it (jsonView: the safe encoder, guarded by the size budget,
//     then a decode). Pointers at any depth, interfaces, typed structs and
//     lists, json.RawMessage, marshalers: all of them collapse here, so no
//     rule below knows a Go holder. Text is normalised too: a string or byte
//     slice that holds JSON, JSON Lines, concatenated JSON values or server
//     sent events is opened into its decoded values (redactText), up to
//     maxStringUnwrap strings deep.
//  2. Redact. One recursive function over the tree applies the rule table
//     (credentialRules, toolRules); a text that looks structured but cannot
//     be read completely is replaced (fail closed).
//  3. Keep. When nothing changed, the ORIGINAL Go value is returned untouched
//     (same type, same pointer). When something changed, a text layer is
//     re-encoded in its own form and key order, and any other value becomes
//     the redacted tree (a plain map / list tree), except a map[string]any
//     whose untouched members keep their Go values.
//
// What "looks structured" means (the one grammar): after an optional UTF-8
// byte order mark and JSON whitespace, a text is
//   - JSON when it starts with `{`, `[` or `"`: one or more JSON values
//     separated by whitespace. The outermost text (layer 0) must read
//     completely; a text inside a string (layer 1 to maxStringUnwrap) that
//     does not read is kept only when it holds no `{` (`[DONE]`, prose);
//   - SSE when it is not JSON and has a `data:` line: each event's data
//     payload follows the JSON rule (the payload `[DONE]` is kept);
//   - past maxStringUnwrap layers, JSON that starts with `{`, is valid or
//     holds a `{`, and SSE with a structured payload, is unreadable;
//   - anything else is plain text and is never read.
//
// An unreadable text is replaced by the string "[redacted]".

const redactedToolValue = "[redacted]"

// maxStringUnwrap bounds how many strings that hold JSON are opened inside
// the outermost text.
const maxStringUnwrap = 3

// placeholderJSON is what replaces an unreadable outermost text.
var placeholderJSON = []byte(`"` + redactedToolValue + `"`)

// ------------------------------------------------------------------ tree

// obj is a decoded JSON object: keys in text order. A repeated key keeps its
// first position and its last value (what every decoder reads); dup lists the
// repeated keys, because the raw text still carries the earlier values.
type obj struct {
	keys []string
	vals map[string]any
	dup  []string
}

func decodeTree(raw []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	v, ok := readNode(dec, 0)
	if !ok {
		return nil, false
	}
	_, err := dec.Token()
	return v, err == io.EOF
}

func readNode(dec *json.Decoder, depth int) (any, bool) {
	tok, err := dec.Token()
	if err != nil {
		return nil, false
	}
	d, isDelim := tok.(json.Delim)
	if !isDelim {
		return tok, true
	}
	if depth >= cycleguard.MaxDepth {
		return nil, false
	}
	if d == '{' {
		o := &obj{vals: map[string]any{}}
		for dec.More() {
			kt, err := dec.Token()
			key, isKey := kt.(string)
			if err != nil || !isKey {
				return nil, false
			}
			v, ok := readNode(dec, depth+1)
			if !ok {
				return nil, false
			}
			if _, seen := o.vals[key]; seen {
				o.dup = append(o.dup, key)
			} else {
				o.keys = append(o.keys, key)
			}
			o.vals[key] = v
		}
		_, err := dec.Token()
		return o, err == nil
	}
	list := []any{}
	for dec.More() {
		v, ok := readNode(dec, depth+1)
		if !ok {
			return nil, false
		}
		list = append(list, v)
	}
	_, err = dec.Token()
	return list, err == nil
}

// encodeTree writes a tree in its own key order and number text, without HTML
// escaping.
func encodeTree(buf *bytes.Buffer, v any) {
	switch x := v.(type) {
	case *obj:
		buf.WriteByte('{')
		for i, k := range x.keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			encodeTree(buf, k)
			buf.WriteByte(':')
			encodeTree(buf, x.vals[k])
		}
		buf.WriteByte('}')
	case []any:
		buf.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				buf.WriteByte(',')
			}
			encodeTree(buf, e)
		}
		buf.WriteByte(']')
	case json.Number:
		buf.WriteString(string(x))
	default:
		b, _ := marshalNoHTMLEscape(x)
		buf.Write(b)
	}
}

func marshalNoHTMLEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := jsonstr.StdEncode(enc, v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// plain gives a tree as map[string]any / []any, the shape callers read.
func plain(v any) any {
	switch x := v.(type) {
	case *obj:
		m := make(map[string]any, len(x.vals))
		for k, e := range x.vals {
			m[k] = plain(e)
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = plain(e)
		}
		return out
	}
	return v
}

// ------------------------------------------------------------------ rules

type action int

const (
	actValue   action = iota // replace the value (unless null or already redacted)
	actMembers               // keep an object's names, replace every member value
	actLeaves                // keep objects and lists, replace every leaf
	actTool                  // each element is a tool definition (toolItem)
)

// seg is one step of a rule path: any of keys, then each element when list.
type seg struct {
	keys []string
	list bool
}

// path parses "a.(b|c)[].d": `[]` selects every element of a list, `(b|c)`
// is either key.
func path(s string) []seg {
	var out []seg
	for _, part := range strings.Split(s, ".") {
		sg := seg{}
		if strings.HasSuffix(part, "[]") {
			sg.list, part = true, strings.TrimSuffix(part, "[]")
		}
		sg.keys = strings.Split(strings.Trim(part, "()"), "|")
		out = append(out, sg)
	}
	return out
}

type scope int

const (
	scopeBody    scope = iota // a request / response body (root of a body position)
	scopeOptions              // an event's ProviderOptions (root is the options object)
	scopeTools                // an event's Tools (root is a list of tool definitions)
	// scopeGateway is a Gateway options object met as an unexported member of
	// a holder at the gateway entry of the options (root is that object)
	scopeGateway
)

type credentialRule struct {
	scope scope
	path  []seg
	act   action
}

// credentialRules is the contract: where a credential lives in a body.
//
//   - body tools[]: provider tool definitions a gateway forwards, and the
//     OpenAI Responses wire tools (toolRules), TS redactBody / redactTools;
//   - Gateway BYOK (TS withGatewayRequestTelemetryRedaction): every leaf under
//     providerOptions.gateway.byok of a body, of each batch request's options,
//     and of a call's ProviderOptions; names and structure stay;
//   - event Tools: definitions {id, args} (toolRules by id).
var credentialRules = []credentialRule{
	{scopeBody, path("tools[]"), actTool},
	{scopeBody, path("providerOptions.gateway.byok"), actLeaves},
	{scopeBody, path("requests[].options.providerOptions.gateway.byok"), actLeaves},
	{scopeOptions, path("gateway.byok"), actLeaves},
	{scopeGateway, path("byok"), actLeaves},
}

// toolRule applies to the object of a tool of that kind (the item itself for a
// wire tool with that `type`, its `args` for a definition with that id's kind,
// a provider tool's ProviderArgs / ProviderOptions).
type toolRule struct {
	kind string
	path []seg
	act  action
}

const domainSecretValues = "(network_policy|networkPolicy).(domain_secrets|domainSecrets)[].value"

// toolRules is TS redactOpenAIToolArgs / redactGoogleToolArgs: an MCP tool's
// authorization and every header value; the value of each domain secret of a
// code interpreter container or shell environment (SDK and wire spellings).
var toolRules = []toolRule{
	{"mcp", path("authorization"), actValue},
	{"mcp", path("headers"), actMembers},
	{"mcp_server", path("headers"), actMembers},
	{"code_interpreter", path("container." + domainSecretValues), actValue},
	{"shell", path("environment." + domainSecretValues), actValue},
}

// optionRules: the typed config of an OpenAI tool (Tool.ProviderOptions) may
// be the container itself.
var optionRules = []toolRule{
	{"code_interpreter", path(domainSecretValues), actValue},
	{"shell", path(domainSecretValues), actValue},
}

// toolKinds maps a provider tool id to its rule kind.
var toolKinds = map[string]string{
	"openai.mcp": "mcp", "openai.code_interpreter": "code_interpreter",
	"openai.shell": "shell", "google.mcp_server": "mcp_server",
}

// applyPath runs act at the end of the path below node; it reports whether
// anything changed. node is modified in place (the tree is the redactor's own).
func applyPath(node any, segs []seg, act action, wire bool) bool {
	o, ok := node.(*obj)
	if !ok {
		return false
	}
	changed := false
	for _, key := range segs[0].keys {
		v, has := o.vals[key]
		if !has {
			continue
		}
		for _, d := range o.dup {
			if d == key {
				changed = true // the earlier values live on in the text
			}
		}
		if !segs[0].list {
			if nv, ch := replaceAt(v, segs[1:], act, wire); ch {
				o.vals[key], changed = nv, true
			}
			continue
		}
		list, _ := v.([]any)
		for i, e := range list {
			if nv, ch := replaceAt(e, segs[1:], act, wire); ch {
				list[i], changed = nv, true
			}
		}
	}
	return changed
}

// replaceAt is applyPath for a value that the action may replace.
func replaceAt(v any, segs []seg, act action, wire bool) (any, bool) {
	if len(segs) > 0 {
		return v, applyPath(v, segs, act, wire)
	}
	switch act {
	case actValue: // a null value is not a credential
		if v == nil || v == redactedToolValue {
			return v, false
		}
		return redactedToolValue, true
	case actLeaves:
		return redactLeaves(v)
	}
	return v, applyAction(v, act, wire)
}

func applyAction(v any, act action, wire bool) bool {
	switch act {
	case actMembers:
		o, ok := v.(*obj)
		if !ok {
			return false
		}
		changed := len(o.dup) > 0
		for k, m := range o.vals {
			if m != redactedToolValue {
				o.vals[k], changed = redactedToolValue, true
			}
		}
		return changed
	case actTool:
		return toolItem(v, wire)
	}
	return false
}

// redactLeaves replaces every leaf of v (a null included) in place; it reports
// whether any leaf was not redacted already.
func redactLeaves(v any) (any, bool) {
	changed := false
	switch x := v.(type) {
	case *obj:
		changed = len(x.dup) > 0
		for k, e := range x.vals {
			ne, ch := redactLeaves(e)
			x.vals[k], changed = ne, changed || ch
		}
		return x, changed
	case []any:
		for i, e := range x {
			ne, ch := redactLeaves(e)
			x[i], changed = ne, changed || ch
		}
		return x, changed
	}
	return redactedToolValue, v != redactedToolValue
}

// toolItem redacts one tool definition: the wire rules by its `type` when wire
// is set (a body), and the rules of its provider id on its `args`.
func toolItem(v any, wire bool) bool {
	o, ok := v.(*obj)
	if !ok {
		return false
	}
	changed := len(o.dup) > 0
	if kind, _ := o.vals["type"].(string); wire && kind != "" {
		changed = applyKind(o, kind, toolRules) || changed
	}
	if id, _ := o.vals["id"].(string); id != "" {
		changed = applyKind(o.vals["args"], toolKinds[id], toolRules) || changed
	}
	return changed
}

func applyKind(node any, kind string, rules []toolRule) bool {
	changed := false
	for _, r := range rules {
		if r.kind == kind {
			changed = applyPath(node, r.path, r.act, false) || changed
		}
	}
	return changed
}

// redactRoot applies the rules of sc to a tree's root. touched lists the root
// members that were rewritten.
func redactRoot(tree any, sc scope) (touched []string, changed bool) {
	if sc == scopeTools {
		list, _ := tree.([]any)
		for _, e := range list {
			changed = toolItem(e, false) || changed
		}
		return nil, changed
	}
	o, ok := tree.(*obj)
	if !ok {
		return nil, false
	}
	for _, r := range credentialRules {
		if r.scope == sc && applyPath(o, r.path, r.act, true) {
			touched = append(touched, r.path[0].keys...)
		}
	}
	return touched, len(touched) > 0
}

// bodyNode redacts a body position: an object (rules), a list of bodies, or a
// string that may hold a body (a text layer). layer is the text layer the
// node was read from.
func bodyNode(v any, layer, depth int) (any, bool) {
	switch x := v.(type) {
	case *obj:
		_, changed := redactRoot(x, scopeBody)
		return x, changed
	case []any:
		if depth >= cycleguard.MaxDepth {
			return redactedToolValue, true
		}
		changed := false
		for i, e := range x {
			ne, ch := bodyNode(e, layer, depth+1)
			x[i], changed = ne, changed || ch
		}
		return x, changed
	case string:
		out, changed := redactString(x, layer+1)
		return out, changed
	}
	return v, false
}

// ------------------------------------------------------------------ pre-filter

// mayRedact is a sound test on the ENCODED form (never on Go holders): false
// means no rule can fire, so the value is not decoded. A rule fires only below
// one of words (a key spelled in plain letters or with \u escapes), or at a
// body position reached through lists: a text that is a list or a string.
func mayRedact(enc []byte, listRoot bool, words ...string) bool {
	if len(enc) == 0 || (listRoot && enc[0] != '{') {
		return true
	}
	for _, w := range words {
		if bytes.Contains(enc, []byte(w)) {
			return true
		}
	}
	for rest := enc; ; {
		i := bytes.Index(rest, []byte(`\u`))
		if i < 0 {
			return false
		}
		rest = rest[i+2:]
		if len(rest) < 4 {
			return true
		}
		// the escapes the SDK's encoder writes for HTML and line separators
		// cannot spell a key
		switch string(rest[:4]) {
		case "003c", "003e", "0026", "2028", "2029", "003C", "003E":
		default:
			return true
		}
	}
}

var bodyWords = []string{`"tools"`, `"requests"`, `"providerOptions"`}

// ------------------------------------------------------------------ text layers

// redactText redacts a text (see the grammar above) at the given layer. out is
// meaningful when changed.
func redactText(text []byte, layer int) (out []byte, changed bool) {
	start, end := trimJSONSpace(text)
	if start >= end {
		return text, false
	}
	body := text[start:end]
	first := body[0]
	jsonFirst := first == '{' || first == '[' || first == '"'
	unreadable := func() ([]byte, bool) {
		if layer == 0 {
			return placeholderJSON, true
		}
		return []byte(redactedToolValue), true
	}
	if layer > maxStringUnwrap {
		if jsonFirst && (first == '{' || json.Valid(body) || bytes.IndexByte(body, '{') >= 0) || !jsonFirst && sseStructured(body) {
			return unreadable()
		}
		return text, false
	}
	var mid []byte
	var ok, ch bool
	if jsonFirst {
		mid, ch, ok = redactJSONValues(body, layer)
		if !ok {
			if layer == 0 || first == '{' || bytes.IndexByte(body, '{') >= 0 {
				return unreadable()
			}
			return text, false
		}
	} else if mid, ch, ok = redactSSE(body, layer); !ok {
		return text, false
	}
	if !ch {
		return text, false
	}
	return splice(text, start, end, mid), true
}

// maxBase64Layers bounds base64 text that decodes to base64 text.
const maxBase64Layers = 3

// redactString is redactText for a string value; a string that is not
// structured text but is base64 of such a text (a []byte the encoder wrote, in
// any of the four alphabets) is read as that text. The decoded text is read by
// the same grammar, so base64 of base64 of JSON is read too, up to
// maxBase64Layers deep; past that a base64 text is unreadable and replaced.
func redactString(s string, layer int) (string, bool) {
	return redactStringB(s, layer, 0)
}

func redactStringB(s string, layer, b64 int) (string, bool) {
	if s == redactedToolValue {
		return s, false // the placeholder is not a text to read
	}
	if mayBeText(s) {
		if out, ch := redactText([]byte(s), layer); ch {
			return string(out), true
		}
	}
	raw, ok := decodeBase64Text(s)
	if !ok {
		return s, false
	}
	if b64 >= maxBase64Layers {
		return redactedToolValue, true
	}
	if out, ch := redactStringB(string(raw), layer, b64+1); ch {
		return out, true
	}
	return s, false
}

// mayBeText is the cheap test before redactText copies a string: the grammar
// reads a text only when it starts with { [ or " (after a BOM and whitespace)
// or holds a data line.
func mayBeText(s string) bool {
	start := 0
	if strings.HasPrefix(s, "\xef\xbb\xbf") {
		start = 3
	}
	for start < len(s) && isJSONSpace(s[start]) {
		start++
	}
	if start == len(s) {
		return false
	}
	if c := s[start]; c == '{' || c == '[' || c == '"' {
		return true
	}
	return strings.Contains(s, "data")
}

// redactBytesB64 gives the base64 reading of a text body held as bytes (the
// bytes are the base64 text): the head is tested before the body is copied.
func redactBytesB64(t []byte, layer int) (string, bool) {
	if !base64Head(t) {
		return "", false
	}
	out, ch := redactString(string(t), layer)
	return out, ch
}

// base64Head is the cheap test before a base64 decode of a whole text: the
// first 64 characters belong to one base64 alphabet and decode to text-like
// bytes (an image, audio or archive is binary at once and is never decoded).
func base64Head[T ~string | ~[]byte](s T) bool {
	_, ok := base64Alphabet(s)
	return ok
}

// base64Alphabet names the alphabet of the head of s: the URL-safe one when
// the head holds - or _, the standard one otherwise; ok is false when the head
// is not base64 that decodes to text-like bytes. Line breaks are skipped.
func base64Alphabet[T ~string | ~[]byte](s T) (url, ok bool) {
	head := make([]byte, 0, 64)
	std := false
	for i := 0; i < len(s) && len(head) < 64; i++ {
		switch c := s[i]; {
		case c == '\r' || c == '\n':
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			head = append(head, c)
		case c == '+' || c == '/':
			std = true
			head = append(head, c)
		case c == '-' || c == '_':
			url = true
			head = append(head, c)
		default:
			return false, false
		}
	}
	if len(head) < 4 || std && url {
		return false, false
	}
	head = head[:len(head)/4*4]
	enc := base64.StdEncoding
	if url {
		enc = base64.URLEncoding
	}
	dec := make([]byte, enc.DecodedLen(len(head)))
	n, err := enc.Decode(dec, head)
	if err != nil {
		return false, false
	}
	for _, c := range dec[:n] {
		if c < 0x20 && !isJSONSpace(c) || c == 0x7f {
			return false, false
		}
	}
	return url, true
}

// decodeBase64Text reads s as base64 text of any alphabet, padded or not.
func decodeBase64Text(s string) ([]byte, bool) {
	if _, ok := base64Alphabet(s); !ok {
		return nil, false
	}
	// the alphabet is that of the whole text (the head may use neither + / nor - _)
	url := strings.ContainsAny(s, "-_")
	if url && strings.ContainsAny(s, "+/") {
		return nil, false
	}
	encs := []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding}
	if url {
		encs = []*base64.Encoding{base64.URLEncoding, base64.RawURLEncoding}
	}
	// the padded form has a length divisible by 4 (line breaks are skipped
	// by the decoder, so only a text without them decides by length)
	if !strings.ContainsAny(s, "\r\n") && len(s)%4 != 0 {
		encs = encs[1:]
	}
	for _, enc := range encs {
		if raw, err := enc.DecodeString(s); err == nil && looksText(raw) {
			return raw, true
		}
	}
	return nil, false
}

func looksText(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	for _, c := range b {
		if c < 0x20 && !isJSONSpace(c) {
			return false
		}
	}
	return true
}

// redactJSONValues redacts a text of one or more JSON values separated by
// whitespace. ok is false when text is not exactly that. Values that do not
// change keep their bytes, formatting included.
func redactJSONValues(text []byte, layer int) (out []byte, changed, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(text))
	var res []byte
	last := 0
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
		for valueStart < valueEnd && isJSONSpace(text[valueStart]) {
			valueStart++
		}
		if raw[0] == '{' && !mayRedact(raw, false, bodyWords...) {
			continue
		}
		tree, ok := decodeTree(raw)
		if !ok {
			return nil, false, false
		}
		tree, ch := bodyNode(tree, layer, 0)
		if !ch {
			continue
		}
		var buf bytes.Buffer
		encodeTree(&buf, tree)
		res = append(append(res, text[last:valueStart]...), buf.Bytes()...)
		last, changed = valueEnd, true
	}
	if !changed {
		return nil, false, true
	}
	return append(res, text[last:]...), true, true
}

// ------------------------------------------------------------------ values

// jsonView is the one normaliser: the JSON text the SDK's safe encoder writes
// for v (func and chan members omitted, a panicking marshaler, a cycle and a
// value past the size budget are errors). A non-finite number is written as
// null, as every other reader of the SDK's values does. ok is false when v has
// no JSON form; the caller then replaces it.
func jsonView(v any) ([]byte, bool) {
	var enc []byte
	var err error
	encode := func() {
		enc, err = jsonstr.StdMarshalOmittingUnsupported(v)
		var unsupported *json.UnsupportedValueError
		if errwalk.AsTarget(err, &unsupported) {
			enc, err = jsonstr.Marshal(v)
		}
	}
	// A plain scalar runs no caller code (the walk of unexported members asks
	// for each one): encoded inline, no helper goroutine per value.
	if !mayRunCallerCode(v) {
		encode()
		return enc, err == nil
	}
	// the caller's marshalers run on a helper goroutine: a runtime.Goexit in one
	// is an unreadable value like a panic, never the end of this goroutine
	if f := guard.CallIsolated(context.Background(), "marshaler", encode, nil); f != nil {
		return nil, false
	}
	return enc, err == nil
}

// mayRunCallerCode reports whether encoding v can call a function of the
// caller's: false only for a string, bool or number whose type has no JSON or
// text marshaler (encoding/json calls nothing else on a scalar).
func mayRunCallerCode(v any) bool {
	switch v.(type) {
	case json.Marshaler, encoding.TextMarshaler:
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return false
	}
	return true
}

// partialView is jsonView for a value with unreadable members: the maps (string
// keys), lists and pointers on the way down are written as the encoder writes
// them, and every member that cannot be written (a cycle, an unsupported type,
// a marshaler that fails or panics, past the size budget) becomes the string
// "[redacted]" instead of discarding its readable neighbours. lossy is true
// when a member was replaced; a struct or a marshaler is one member (never
// walked). ok is false when v is itself unreadable and not a container.
// partialWorkLimit is the size budget of the partial view: each unit costs a
// reflect step and often an encode, so it is far below cycleguard.WorkLimit
// (a value past it is replaced whole).
var partialWorkLimit = 1 << 16

func partialView(v any) (enc []byte, lossy, ok bool) {
	w := partialWalk{b: cycleguard.NewBudget(partialWorkLimit), path: cycleguard.New()}
	var buf bytes.Buffer
	w.write(&buf, reflect.ValueOf(v))
	if w.b.Exceeded() {
		return nil, false, false
	}
	return buf.Bytes(), w.lossy, true
}

type partialWalk struct {
	b     *cycleguard.Budget
	path  *cycleguard.Path
	lossy bool
}

func (w *partialWalk) leaf(buf *bytes.Buffer, rv reflect.Value) {
	// past the budget nothing is encoded any more (each encode of a shared
	// value counts its whole JSON form first)
	if rv.IsValid() && rv.CanInterface() && !w.b.Exceeded() {
		if k := rv.Kind(); k == reflect.String || k == reflect.Bool || k >= reflect.Int && k <= reflect.Uint64 {
			// a scalar needs no guard: encode it directly
			if enc, err := jsonstr.StdMarshal(rv.Interface()); err == nil {
				buf.Write(enc)
				return
			}
		}
		// a leaf that is a struct (or any value the walk does not descend into)
		// is encoded whole by the encoder, under its own budget: count its JSON
		// form into this walk's budget first, so the sum of the leaves stays
		// within the limit of the view (a value past it is replaced whole)
		if !w.b.CountJSONEntered(rv.Interface()) {
			if enc, ok := jsonView(rv.Interface()); ok {
				buf.Write(enc)
				return
			}
		}
	}
	w.lossy = true
	buf.WriteString(`"` + redactedToolValue + `"`)
}

func (w *partialWalk) write(buf *bytes.Buffer, rv reflect.Value) {
	// one unit per value: an interface slot that holds a value is not a unit of its
	// own (the value it holds is counted when the walk reaches it)
	if !rv.IsValid() || rv.Kind() != reflect.Interface || rv.IsNil() {
		w.b.Work(1)
	}
	if !rv.IsValid() || w.b.Exceeded() {
		w.leaf(buf, rv)
		return
	}
	switch rv.Kind() {
	case reflect.Interface, reflect.Pointer, reflect.Slice, reflect.Map:
		if rv.IsNil() {
			buf.WriteString("null")
			return
		}
	}
	if rv.CanInterface() {
		switch rv.Interface().(type) {
		case json.Marshaler, encoding.TextMarshaler, json.RawMessage:
			w.leaf(buf, rv)
			return
		}
	}
	descend := rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer ||
		rv.Kind() == reflect.Map && rv.Type().Key().Kind() == reflect.String ||
		(rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) && rv.Type().Elem().Kind() != reflect.Uint8
	if !descend {
		w.leaf(buf, rv)
		return
	}
	if rv.Kind() != reflect.Array {
		ref, err := w.path.EnterValue(rv)
		if err != nil {
			w.lossy = true
			buf.WriteString(`"` + redactedToolValue + `"`)
			return
		}
		// an interface is only a slot: the box it holds (a struct or array) is a
		// container of its own, a pointer, map or slice inside is entered when the
		// walk reaches it (entering it here as well counted every container held by
		// an interface as met twice: a plain tree past the limit was rejected)
		enter := w.b.EnterValue
		if rv.Kind() == reflect.Interface {
			enter = w.b.EnterBox
		}
		tok := enter(rv)
		defer w.b.Leave(tok)
		defer w.path.Leave(ref)
	}
	switch rv.Kind() {
	case reflect.Interface, reflect.Pointer:
		w.write(buf, rv.Elem())
	case reflect.Map:
		keys := rv.MapKeys()
		sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			kb, _ := json.Marshal(k.String())
			buf.Write(kb)
			buf.WriteByte(':')
			w.write(buf, rv.MapIndex(k))
		}
		buf.WriteByte('}')
	default:
		buf.WriteByte('[')
		for i := 0; i < rv.Len(); i++ {
			if i > 0 {
				buf.WriteByte(',')
			}
			w.write(buf, rv.Index(i))
		}
		buf.WriteByte(']')
	}
}

// redactValue is the whole pipeline for a value of any Go type at a sink of
// the given scope. changed is false when nothing was redacted; out is then v
// itself.
func redactValue(v any, sc scope) (out any, changed bool) {
	out, changed = redactValueJSON(v, sc)
	// What the JSON form of a holder omits (an unexported field read by the
	// holder's own accessor, String, Error, LogValue or Format) still reaches
	// whoever holds the value: the unexported members are redacted too.
	switch reflect.ValueOf(out).Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Struct, reflect.Map, reflect.Slice, reflect.Array:
		rv, ch, ok := walkHiddenKinds(out, sc)
		if !ok {
			return redactedToolValue, true
		}
		if ch {
			return rv, true
		}
	}
	return out, changed
}

// walkHiddenKinds redacts the unexported members of every struct v holds (see
// walkHiddenField); the copy keeps v's Go types, a member that cannot hold the
// redacted shape becomes its zero value. ok is false when v cannot be walked.
func walkHiddenKinds(v any, sc scope) (any, bool, bool) {
	out, ch, ok := walkKinds(reflect.ValueOf(v),
		func(rv reflect.Value) (reflect.Value, bool, bool) {
			// time.Time keeps its clock in unexported fields, none a credential
			return rv, false, rv.Type() == timeType
		},
		func(rv reflect.Value) (reflect.Value, bool) {
			if !rv.CanInterface() || isNilValue(rv.Interface()) {
				return rv, false
			}
			r, ch := redactValueJSON(rv.Interface(), sc)
			if sc == scopeOptions {
				// the holder may be the gateway entry itself: its members are
				// the gateway object
				r2, ch2 := redactValueJSON(r, scopeGateway)
				r, ch = r2, ch || ch2
			}
			if !ch {
				return rv, false
			}
			return fitValue(rv.Type(), reflect.ValueOf(r)), true
		})
	if !ok {
		return v, false, false
	}
	if !ch {
		return v, false, true
	}
	return out.Interface(), true, true
}

var timeType = reflect.TypeOf(time.Time{})

func redactValueJSON(v any, sc scope) (out any, changed bool) {
	if isNilValue(v) {
		return v, false
	}
	if sc == scopeBody {
		// A text body keeps its own Go type (string, []byte, json.RawMessage).
		switch t := v.(type) {
		case string:
			if res, ch := redactString(t, 0); ch {
				return res, true
			}
			return v, false
		case []byte:
			if res, ch := redactText(t, 0); ch {
				return res, true
			}
			if res, ch := redactBytesB64(t, 0); ch {
				return []byte(res), true
			}
			return v, false
		case json.RawMessage:
			if res, ch := redactText(t, 0); ch {
				return json.RawMessage(res), true
			}
			return v, false
		}
	} else if _, isString := v.(string); isString {
		return v, false
	}
	enc, ok := jsonView(v)
	lossy := false
	if !ok {
		// One unreadable member must not discard the readable ones: write the
		// rest and replace that member.
		if enc, lossy, ok = partialView(v); !ok {
			return redactedToolValue, true
		}
	}
	cur, goChanged := v, false
	// A Tool keeps credentials in members its JSON form omits, and a holder may
	// marshal without the tool's id: the tool list of an event is always walked.
	if !lossy && (sc == scopeTools || holdsHostedToolID(enc)) {
		next, ch, ok := mapTools(v)
		if !ok {
			return redactedToolValue, true
		}
		if ch {
			if enc, ok = jsonView(next); !ok {
				return redactedToolValue, true
			}
			cur, goChanged = next, true
		}
	}
	words := bodyWords
	switch sc {
	case scopeOptions, scopeGateway:
		words = []string{`"byok"`}
	case scopeTools:
		words = []string{`"args"`}
	}
	if !lossy && !mayRedact(enc, sc == scopeBody, words...) {
		return cur, goChanged
	}
	tree, ok := decodeTree(enc)
	if !ok {
		return redactedToolValue, true
	}
	if lossy {
		// The Go value holds members the view replaced: the redacted tree is
		// the result, never the original (which still shows them).
		if s, isString := tree.(string); isString && sc == scopeBody {
			if s == redactedToolValue {
				return s, true
			}
			res, _ := redactString(s, 0)
			return res, true
		}
		if _, isString := tree.(string); !isString {
			if _, isList := tree.([]any); isList && sc == scopeBody {
				tree, _ = bodyNode(tree, 0, 0)
			} else {
				redactRoot(tree, sc)
			}
		}
		return plain(tree), true
	}
	if s, isString := tree.(string); isString {
		if sc != scopeBody {
			return cur, goChanged
		}
		res, ch := redactString(s, 0)
		if !ch {
			return cur, goChanged
		}
		return res, true
	}
	var touched []string
	if sc == scopeBody {
		if _, isList := tree.([]any); isList {
			tree, changed = bodyNode(tree, 0, 0)
		} else {
			touched, changed = redactRoot(tree, sc)
		}
	} else {
		touched, changed = redactRoot(tree, sc)
	}
	if !changed {
		return cur, goChanged
	}
	// A map[string]any keeps the Go values of the members that were not
	// rewritten; any other value becomes the redacted tree.
	if m, isMap := cur.(map[string]any); isMap && len(touched) > 0 {
		o := tree.(*obj)
		cp := make(map[string]any, len(m))
		for k, e := range m {
			cp[k] = e
		}
		for _, k := range touched {
			if e, has := o.vals[k]; has {
				cp[k] = plain(e)
			}
		}
		return cp, true
	}
	return plain(tree), true
}

func holdsHostedToolID(enc []byte) bool {
	if !bytes.Contains(enc, []byte(`"providerId":"`)) {
		return false
	}
	for id := range toolKinds {
		if bytes.Contains(enc, []byte(`"providerId":"`+id+`"`)) {
			return true
		}
	}
	return false
}

// redactArgs redacts the args / options object of a provider tool by the
// tool's id (nil kind: unchanged). options selects the Tool.ProviderOptions
// rules, where the config may be the container itself. An unreadable value is
// replaced.
func redactArgs(id string, args any, options bool) (any, bool) {
	kind := toolKinds[id]
	if kind == "" || isNilValue(args) {
		return args, false
	}
	enc, ok := jsonView(args)
	lossy := false
	if !ok {
		if enc, lossy, ok = partialView(args); !ok {
			return redactedToolValue, true
		}
	}
	tree, ok := decodeTree(enc)
	if !ok {
		return redactedToolValue, true
	}
	changed := lossy || applyKind(tree, kind, toolRules)
	if options {
		changed = applyKind(tree, kind, optionRules) || changed
	}
	if !changed {
		return args, false
	}
	return plain(tree), true
}

// redactByokValue keeps objects and lists and replaces every leaf; a value
// that cannot be read is replaced whole.
func redactByokValue(v any) any {
	enc, ok := jsonView(v)
	if !ok {
		if enc, _, ok = partialView(v); !ok {
			return redactedToolValue
		}
	}
	tree, ok := decodeTree(enc)
	if !ok {
		return redactedToolValue
	}
	tree, _ = redactLeaves(tree)
	return plain(tree)
}

// ------------------------------------------------------------------ typed tools

var toolType = reflect.TypeOf(types.Tool{})

// mapTools redacts every types.Tool value held anywhere in v (any holder:
// the walk is over Go kinds, not over cases), because a Tool keeps credentials
// in members its JSON form omits (ProviderOptions). Values are copied only
// along the changed path and keep their Go types. ok is false when v cannot be
// walked within the budget.
func mapTools(v any) (out any, changed, ok bool) {
	rv, ch, ok := walkKinds(reflect.ValueOf(v), func(rv reflect.Value) (reflect.Value, bool, bool) {
		if rv.Type() == toolType {
			t, ch := redactTool(rv.Interface().(types.Tool))
			return reflect.ValueOf(t), ch, true
		}
		// a defined type with a Tool's layout (type T types.Tool)
		if rv.Kind() == reflect.Struct && rv.Type().ConvertibleTo(toolType) && toolType.ConvertibleTo(rv.Type()) {
			t, ch := redactTool(rv.Convert(toolType).Interface().(types.Tool))
			if !ch {
				return rv, false, true
			}
			return reflect.ValueOf(t).Convert(rv.Type()), true, true
		}
		return rv, false, false
	})
	if !ok || !ch {
		return v, false, ok
	}
	return rv.Interface(), true, true
}

// walkKinds copies a Go value along the path to the structs that leaf
// rewrites (leaf reports handled; a struct it does not handle is walked field
// by field): pointers, interfaces, lists, arrays, maps and exported struct
// fields at any depth, within the cycle guard and the size budget. The input
// is never modified.
func walkKinds(rv reflect.Value, leaf func(reflect.Value) (reflect.Value, bool, bool), hidden ...func(reflect.Value) (reflect.Value, bool)) (reflect.Value, bool, bool) {
	w := kindWalk{b: cycleguard.NewBudget(cycleguard.WorkLimit), path: cycleguard.New(), leaf: leaf}
	if len(hidden) > 0 {
		w.hidden = hidden[0]
	}
	out, ch := w.walk(rv)
	return out, ch, !w.b.Exceeded() && !w.failed
}

type kindWalk struct {
	b      *cycleguard.Budget
	path   *cycleguard.Path
	leaf   func(reflect.Value) (reflect.Value, bool, bool)
	failed bool
	// hidden, when set, redacts the value of each unexported field that is not
	// an embedded struct before the walk descends into it
	hidden func(reflect.Value) (reflect.Value, bool)
	// free is the number of values the next walk calls do not count as a unit:
	// the promoted fields of an embedded struct belong to the outer object, so
	// the embedded struct (and the pointer to it) is not a value of its own.
	free int
}

func (w *kindWalk) walk(rv reflect.Value) (reflect.Value, bool) {
	// one unit per value: an interface slot that holds a value is not a unit of its
	// own (the value it holds is counted when the walk reaches it)
	if w.free > 0 {
		w.free--
	} else if !rv.IsValid() || rv.Kind() != reflect.Interface || rv.IsNil() {
		w.b.Work(1)
	}
	if !rv.IsValid() || w.b.Exceeded() || w.failed {
		return rv, false
	}
	switch rv.Kind() {
	case reflect.Interface, reflect.Pointer, reflect.Slice, reflect.Map:
		if rv.IsNil() {
			return rv, false
		}
		if rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() <= reflect.Float64 {
			return rv, false // a list of scalars
		}
		ref, err := w.path.EnterValue(rv)
		if err != nil {
			w.failed = true
			return rv, false
		}
		// an interface is only a slot: the box it holds (a struct or array) is a
		// container of its own, a pointer, map or slice inside is entered when the
		// walk reaches it (entering it here as well counted every container held by
		// an interface as met twice: a plain tree past the limit was rejected)
		enter := w.b.EnterValue
		if rv.Kind() == reflect.Interface {
			enter = w.b.EnterBox
		}
		tok := enter(rv)
		defer w.b.Leave(tok)
		defer w.path.Leave(ref)
	}
	switch rv.Kind() {
	case reflect.Interface:
		in, ch := w.walk(rv.Elem())
		if !ch {
			return rv, false
		}
		out := reflect.New(rv.Type()).Elem()
		out.Set(in)
		return out, true
	case reflect.Pointer:
		in, ch := w.walk(rv.Elem())
		if !ch {
			return rv, false
		}
		out := reflect.New(rv.Type().Elem())
		out.Elem().Set(in)
		return out, true
	case reflect.Struct:
		return w.walkStruct(rv)
	case reflect.Slice, reflect.Array:
		var out reflect.Value
		for i := 0; i < rv.Len(); i++ {
			if e, ch := w.walk(rv.Index(i)); ch {
				if !out.IsValid() {
					out = reflect.New(rv.Type()).Elem()
					if rv.Kind() == reflect.Slice {
						out.Set(reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len()))
					}
					reflect.Copy(out, rv)
				}
				out.Index(i).Set(e)
			}
		}
		return out, out.IsValid()
	case reflect.Map:
		var out reflect.Value
		for it := rv.MapRange(); it.Next(); {
			if e, ch := w.walk(it.Value()); ch {
				if !out.IsValid() {
					out = reflect.MakeMapWithSize(rv.Type(), rv.Len())
					for it2 := rv.MapRange(); it2.Next(); {
						out.SetMapIndex(it2.Key(), it2.Value())
					}
				}
				out.SetMapIndex(it.Key(), e)
			}
		}
		return out, out.IsValid()
	}
	return rv, false
}

func (w *kindWalk) walkStruct(rv reflect.Value) (reflect.Value, bool) {
	if out, ch, handled := w.leaf(rv); handled {
		return out, ch
	}
	var out reflect.Value
	for i := 0; i < rv.NumField(); i++ {
		if sf := rv.Type().Field(i); !sf.IsExported() {
			// encoding/json promotes the exported fields of an embedded
			// unexported struct (or pointer to one) into the outer object, so a
			// value in one is part of the tree: walk it as the exported
			// embedded struct would be. Any other unexported field is read by
			// the holder's own methods (an accessor, a MarshalJSON) and so
			// reaches whoever holds the value: it is walked as well.
			w.walkHiddenField(rv, i, &out)
			continue
		}
		if f, ch := w.walk(rv.Field(i)); ch {
			if !out.IsValid() {
				out = reflect.New(rv.Type()).Elem()
				out.Set(rv)
			}
			out.Field(i).Set(f)
		}
	}
	return out, out.IsValid()
}

// hiddenKind reports whether a value of kind k can hold nothing the walk looks
// for (no nested container, struct or interface).
func hiddenKind(k reflect.Kind) bool {
	return k <= reflect.Complex128 || k == reflect.String || k == reflect.Func || k == reflect.Chan || k == reflect.UnsafePointer
}

// addressableCopy returns rv itself when it is addressable, else an addressable
// copy (the value the caller holds is never written).
func addressableCopy(rv reflect.Value) reflect.Value {
	if rv.CanAddr() {
		return rv
	}
	cp := reflect.New(rv.Type()).Elem()
	cp.Set(rv)
	return cp
}

// hiddenField returns field i of the addressable struct rv as a value that can
// be read and set: reflect marks an unexported field read-only, and the walk
// must see (and rewrite, on its copy) what the holder's methods expose.
func hiddenField(rv reflect.Value, i int) reflect.Value {
	f := rv.Field(i)
	return reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem()
}

// walkHiddenField walks unexported field i of rv. For an embedded struct (or
// pointer to a struct) its promoted fields belong to the outer object. The field
// is read and written through its address, on a copy of rv when rv is not
// addressable, so the value the caller holds is never written.
func (w *kindWalk) walkHiddenField(rv reflect.Value, i int, out *reflect.Value) {
	sf := rv.Type().Field(i)
	if hiddenKind(sf.Type.Kind()) {
		return
	}
	ft := sf.Type
	embedded := false
	if sf.Anonymous {
		st := ft
		if st.Kind() == reflect.Pointer {
			st = st.Elem()
		}
		embedded = st.Kind() == reflect.Struct
	}
	src := addressableCopy(rv)
	read := hiddenField(src, i)
	w.free = 0
	if embedded {
		w.free = 1
		if ft.Kind() == reflect.Pointer {
			w.free = 2
		}
	}
	var f reflect.Value
	ch := false
	if w.hidden != nil && !embedded {
		f, ch = w.hidden(read)
		if ch {
			read = f
		}
	}
	if f2, ch2 := w.walk(read); ch2 {
		f, ch = f2, true
	}
	w.free = 0
	if !ch {
		return
	}
	if !out.IsValid() {
		*out = reflect.New(rv.Type()).Elem()
		out.Set(rv)
	}
	hiddenField(*out, i).Set(f)
}
