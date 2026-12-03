package telemetry

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Each count / limit / identifier exemption of the credential header rule
// holds on its own: the name mentions a token or key word but is not secret.
// Kills redact_headers.go isCountOrLimitHeader `||` -> `&&`.
func TestR116mutCountOrLimitExemptionsAreIndependent(t *testing.T) {
	for _, n := range []string{"x-ratelimit-token", "x-rate-limit-token", "x_rate_limit_token", "x-idempotency-key", "x-cache-key",
		"sec-websocket-key", "sec-websocket-protocol-key", "x-tokens", "x-token-count", "x-token-ttl", "x-token-limit", "x-token-remaining", "x-token-reset", "x-token-usage"} {
		if IsCredentialHeader(n) {
			t.Errorf("%q must stay visible", n)
		}
	}
	for _, n := range []string{"x-my-token", "x-token-value", "x-token", "x-sec-websocket-key", "x-limit-key", "x-count-token"} {
		if !IsCredentialHeader(n) {
			t.Errorf("%q must be redacted", n)
		}
	}
}

type r116mutHeaderValue string

// A key type whose Go name contains a credential word: reflect's String() of a
// non-string key reads "<pkg.r116mutTokenKey Value>".
type r116mutTokenKey int

// redactHeaderMap leaves everything that is not a string-keyed non-nil map
// alone (no panic), and redacts values of every header value type.
// Kills redact_headers.go redactHeaderMap guard / `||` mutants and
// redactedHeaderValue's string case.
func TestR116mutRedactHeaderMap(t *testing.T) {
	var nilMap map[string]string
	for name, v := range map[string]reflect.Value{
		"invalid": {}, "string": reflect.ValueOf("Authorization"), "nil map": reflect.ValueOf(nilMap),
		"int keys": reflect.ValueOf(map[int]string{1: "secret"}), "int keys of a credential-looking type": reflect.ValueOf(map[r116mutTokenKey]string{1: "v"}), "nil interface map": reflect.ValueOf(map[string]interface{}(nil)),
	} {
		out, changed := redactHeaderMap(v)
		if changed || out.IsValid() != v.IsValid() {
			t.Errorf("%s: changed %v", name, changed)
		}
	}
	out, changed := redactHeaderMap(reflect.ValueOf(map[string]r116mutHeaderValue{"Authorization": "s3cret", "Accept": "x"}))
	got := out.Interface().(map[string]r116mutHeaderValue)
	if !changed || got["Authorization"] != redactedToolValue || got["Accept"] != "x" {
		t.Errorf("named string values: %v", got)
	}
	out, _ = redactHeaderMap(reflect.ValueOf(map[string][]string{"Set-Cookie": {"a", "b"}}))
	if got := out.Interface().(map[string][]string)["Set-Cookie"]; !reflect.DeepEqual(got, []string{redactedToolValue}) {
		t.Errorf("list: %v", got)
	}
	out, _ = redactHeaderMap(reflect.ValueOf(map[string]interface{}{"X-Api-Key": 42}))
	if got := out.Interface().(map[string]interface{})["X-Api-Key"]; got != redactedToolValue {
		t.Errorf("interface: %v", got)
	}
	in := map[string]string{"Authorization": "s3cret"}
	redactHeaderMap(reflect.ValueOf(in))
	if in["Authorization"] != "s3cret" {
		t.Error("input modified")
	}
}

func TestR116mutRedactProviderErrorHeadersNil(t *testing.T) {
	if p, ok := redactProviderErrorHeaders(nil); p != nil || ok {
		t.Fatalf("%v %v", p, ok)
	}
	e := &providererrors.ProviderError{ResponseHeaders: map[string]string{"Set-Cookie": "sid=1", "Accept": "x"}}
	p, ok := redactProviderErrorHeaders(e)
	if !ok || p.ResponseHeaders["Set-Cookie"] != redactedToolValue || e.ResponseHeaders["Set-Cookie"] != "sid=1" {
		t.Fatalf("%v %v", p, ok)
	}
}

// ---- structural credential redaction: every container shape ----

const r116mutSecret = "s3cr3t-r116"

// r116mutHolds reports whether the secret string occurs anywhere in v (maps,
// slices, pointers, interfaces, exported and unexported struct fields).
func r116mutHolds(v any) bool {
	seen := map[uintptr]bool{}
	var walk func(rv reflect.Value, depth int) bool
	walk = func(rv reflect.Value, depth int) bool {
		if depth > 40 || !rv.IsValid() {
			return false
		}
		switch rv.Kind() {
		case reflect.String:
			return strings.Contains(rv.String(), r116mutSecret)
		case reflect.Interface:
			return !rv.IsNil() && walk(rv.Elem(), depth+1)
		case reflect.Pointer:
			if rv.IsNil() || seen[rv.Pointer()] {
				return false
			}
			seen[rv.Pointer()] = true
			return walk(rv.Elem(), depth+1)
		case reflect.Map:
			for it := rv.MapRange(); it.Next(); {
				if walk(it.Key(), depth+1) || walk(it.Value(), depth+1) {
					return true
				}
			}
		case reflect.Slice:
			if rv.Type().Elem().Kind() == reflect.Uint8 {
				return strings.Contains(string(rv.Bytes()), r116mutSecret)
			}
			fallthrough
		case reflect.Array:
			for i := 0; i < rv.Len(); i++ {
				if walk(rv.Index(i), depth+1) {
					return true
				}
			}
		case reflect.Struct:
			for i := 0; i < rv.NumField(); i++ {
				if walk(rv.Field(i), depth+1) {
					return true
				}
			}
		}
		return false
	}
	return walk(reflect.ValueOf(v), 0)
}

func r116mutHeaders() map[string]string { return map[string]string{"Authorization": r116mutSecret} }

func r116mutByokOptions() map[string]any {
	return map[string]any{"gateway": map[string]any{"byok": map[string]any{"openai": []any{map[string]any{"apiKey": r116mutSecret}}}}}
}

func r116mutMCPTool() types.Tool {
	return types.Tool{Name: "mcp", ProviderID: "openai.mcp", ProviderArgs: map[string]interface{}{"authorization": r116mutSecret, "server": "x"}}
}

type r116mutMeta struct {
	Body    any
	Headers map[string]string
}

type r116mutMetaNoBody struct{ Headers map[string]string }
type r116mutMetaTypedBody struct {
	Body    string
	Headers map[string]string
}

type r116mutInner struct {
	Headers map[string]string
}

type r116mutEv struct {
	Tools           any
	StepTools       any
	Request         any
	Response        any
	FinalResponse   any
	ProviderOptions map[string]any
	Headers         map[string]string
	Steps           []any
	FinalStep       any
	Err             error
	Other           r116mutInner
	err             error //nolint:unused // an unexported error field must be skipped
	r116mutInner2
}

type r116mutInner2 struct{ Headers map[string]string }

type R116mutInt int
type R116mutEmbedded struct{ Headers map[string]string }
type r116mutExportedEmbed struct {
	R116mutEmbedded
	Name string
}
type r116mutPtrEmbed struct {
	*R116mutEmbedded
	Name string
}
type r116mutScalarEmbed struct {
	R116mutInt
	Headers map[string]string
}

// Every container shape of every redacted field: nothing of the credential is
// left in the copy, and the caller's event is not modified.
// Kills redact_credentials.go mutants that skip a shape (pointer, interface,
// slice, map, nil element, embedded event).
func TestR116mutRedactCredentialShapes(t *testing.T) {
	meta := r116mutMeta{Body: map[string]any{"providerOptions": r116mutByokOptions()}, Headers: r116mutHeaders()}
	noBody := r116mutMetaNoBody{Headers: r116mutHeaders()}
	metaPtr := &meta
	var nilMeta *r116mutMeta
	cases := map[string]r116mutEv{
		"request struct":            {Request: meta},
		"request pointer":           {Request: &meta},
		"request list":              {Request: []r116mutMeta{meta}},
		"request pointer list":      {Request: []*r116mutMeta{metaPtr, nil}},
		"request interface list":    {Request: []any{meta, nil, &meta}},
		"request without a Body":    {Request: noBody},
		"request nil body":          {Request: r116mutMeta{Headers: r116mutHeaders()}},
		"response":                  {Response: &meta},
		"final response":            {FinalResponse: meta},
		"headers":                   {Headers: r116mutHeaders()},
		"embedded in a step":        {Steps: []any{r116mutEv{Headers: r116mutHeaders()}, &r116mutEv{Request: meta}, nil}},
		"final step":                {FinalStep: r116mutEv{Headers: r116mutHeaders()}},
		"final step pointer":        {FinalStep: &r116mutEv{Headers: r116mutHeaders()}},
		"provider options":          {ProviderOptions: r116mutByokOptions()},
		"embedded unexported event": {r116mutInner2: r116mutInner2{Headers: r116mutHeaders()}},
		"tools list":                {Tools: []types.Tool{r116mutMCPTool()}},
		"tools pointer list":        {Tools: []*types.Tool{ptr(r116mutMCPTool()), nil}},
		"tools map":                 {Tools: map[string]types.Tool{"a": r116mutMCPTool()}},
		"tools pointer map":         {Tools: map[string]*types.Tool{"a": ptr(r116mutMCPTool()), "b": nil}},
		"step tools":                {StepTools: []types.Tool{r116mutMCPTool()}},
		"tool definitions":          {Tools: []any{map[string]any{"id": "openai.mcp", "args": map[string]any{"authorization": r116mutSecret}}}},
	}
	_ = nilMeta
	for name, ev := range cases {
		wantHeld := false
		switch name {
		case "embedded unexported event":
			wantHeld = true // only exported fields are visited; the value is left as it is
		}
		before := r116mutHolds(ev)
		out := redactCredentials(ev)
		if !before {
			t.Errorf("%s: the fixture holds no secret", name)
		}
		if got := r116mutHolds(out); got != wantHeld {
			t.Errorf("%s: secret left in the copy = %v, want %v", name, got, wantHeld)
		}
		if !r116mutHolds(ev) {
			t.Errorf("%s: the caller's event was modified", name)
		}
	}
	// As a pointer to the event, and as an interface holding it.
	ev := r116mutEv{Headers: r116mutHeaders()}
	if out := redactCredentials(&ev); r116mutHolds(out) || !r116mutHolds(&ev) {
		t.Error("pointer event")
	}
	if out := redactCredentials[any](ev); r116mutHolds(out) {
		t.Error("interface event")
	}
	if out := redactCredentials(r116mutExportedEmbed{R116mutEmbedded{r116mutHeaders()}, "n"}); r116mutHolds(out) {
		t.Error("exported embedded event")
	}
	if out := redactCredentials(r116mutPtrEmbed{&R116mutEmbedded{r116mutHeaders()}, "n"}); r116mutHolds(out) {
		t.Error("embedded pointer event")
	}
}

func ptr[T any](v T) *T { return &v }

// Values that need no redaction, or are not what the field expects, come back
// as they were: no panic, no copy, no changed shape.
// Kills the guard mutants of redactAnyValue, redactStructValue,
// redactCallProviderOptions, redactStepsValue, redactMetadataValue and
// redactToolsValue.
func TestR116mutRedactCredentialNoOps(t *testing.T) {
	var nilPtr *r116mutEv
	n := 5
	type anyOpts struct{ ProviderOptions any }
	type intKeyOpts struct{ ProviderOptions map[int]any }
	type strOpts struct{ ProviderOptions map[string]string }
	type stepsMap struct{ Steps map[string]string }
	type stepsStruct struct{ Steps struct{ A int } }
	type reqs struct{ Request any }
	type typedBody struct{ Request r116mutMetaTypedBody }
	type tools struct{ Tools any }
	type unexported struct{ err error }
	type finalStep struct{ FinalStep any }
	for name, v := range map[string]any{
		"nil event pointer":                              nilPtr,
		"event pointer to int":                           &n,
		"provider options any":                           anyOpts{ProviderOptions: r116mutByokOptions()},
		"provider options int keys":                      intKeyOpts{ProviderOptions: map[int]any{1: 1}},
		"provider options nil map":                       r116mutEv{},
		"provider options no byok":                       r116mutEv{ProviderOptions: map[string]any{"openai": map[string]any{"x": 1}}},
		"provider options string":                        strOpts{ProviderOptions: map[string]string{"gateway": "x"}},
		"steps map":                                      stepsMap{Steps: map[string]string{"a": "b"}},
		"steps struct":                                   stepsStruct{},
		"steps nil":                                      r116mutEv{Steps: nil},
		"steps without credentials":                      r116mutEv{Steps: []any{r116mutEv{Headers: map[string]string{"Accept": "x"}}, &n, 3}},
		"request nil":                                    reqs{},
		"request nil pointer":                            reqs{Request: nilMetaPtr()},
		"request pointer to int":                         reqs{Request: &n},
		"request nil list":                               reqs{Request: []r116mutMeta(nil)},
		"request clean list":                             reqs{Request: []r116mutMeta{{Headers: map[string]string{"Accept": "x"}}}},
		"request typed body":                             typedBody{Request: r116mutMetaTypedBody{Body: "not json", Headers: map[string]string{"Accept": "x"}}},
		"request nil interface body":                     reqs{Request: r116mutMeta{Headers: map[string]string{"Accept": "x"}}},
		"tools nil":                                      tools{},
		"tools string":                                   tools{Tools: "none"},
		"tools without credentials":                      tools{Tools: []types.Tool{{Name: "a", ProviderID: "openai.mcp"}, {Name: "b", ProviderArgs: map[string]interface{}{"authorization": "x"}}}},
		"tools map without credentials":                  tools{Tools: map[string]types.Tool{"a": {Name: "a", ProviderID: "openai.mcp", ProviderArgs: map[string]interface{}{"server": "x"}}}},
		"tools pointer map without credentials":          tools{Tools: map[string]*types.Tool{"a": {Name: "a", ProviderID: "openai.mcp"}}},
		"tools pointer list without credentials":         tools{Tools: []*types.Tool{{Name: "a", ProviderID: "openai.mcp"}}},
		"tools prepared definitions without credentials": tools{Tools: []*jsonorder.Object{r116mutCleanDefinition(), nil}},
		"tools with a nil pointer":                       tools{Tools: []*types.Tool{nil}},
		"tools nil pointer map":                          tools{Tools: map[string]*types.Tool{"a": nil}},
		"tools other provider":                           tools{Tools: []types.Tool{{ProviderID: "anthropic.bash", ProviderArgs: map[string]interface{}{"authorization": "x"}}}},
		"unexported error":                               unexported{err: &providererrors.DownloadError{URL: "http://x/?sig=1"}},
		"final step nil":                                 finalStep{},
		"final step pointer to int":                      finalStep{FinalStep: &n},
		"final step nil pointer":                         finalStep{FinalStep: nilPtr},
		"final step int":                                 finalStep{FinalStep: 3},
		// Only the SDK's metadata containers are visited: a named struct field
		// that is not one of them is left as it is (TS visits the same fields).
		"other struct field": r116mutEv{Other: r116mutInner{Headers: r116mutHeaders()}},
		"non-event embedded": r116mutScalarEmbed{R116mutInt: 3},
	} {
		out := redactCredentials(v)
		if !reflect.DeepEqual(out, v) {
			t.Errorf("%s: changed: %#v -> %#v", name, v, out)
		}
	}
	// An unchanged event pointer is returned as it is, not as a copy.
	clean := &r116mutEv{Headers: map[string]string{"Accept": "x"}}
	if out, ok := redactAnyValue(reflect.ValueOf(clean)); ok || out.Interface().(*r116mutEv) != clean {
		t.Errorf("a clean event was copied: ok=%v", ok)
	}
	if out, ok := redactStructValue(reflect.ValueOf(*clean)); ok || !reflect.DeepEqual(out.Interface(), *clean) {
		t.Errorf("a clean struct reported a change: ok=%v", ok)
	}
	// A list of metadata with nothing to redact reports no change.
	if _, ok := redactMetadataValue(reflect.ValueOf([]r116mutMeta{{Headers: map[string]string{"Accept": "x"}}})); ok {
		t.Error("a clean list reported a change")
	}
}

func nilMetaPtr() *r116mutMeta { return nil }

// An authorization that is nil (or a typed nil) is not "a credential present":
// it stays nil, a real one is replaced; an absent / typed-nil headers value is
// left as it is, not turned into an empty record.
// Kills redact_credentials.go redactOpenAIToolArgs `ok && !isNilValue(v)` ->
// `||` and redactHeadersValue's nil guard.
func TestR116mutRedactMCPArgsNil(t *testing.T) {
	var nilStr *string
	var nilHeaders map[string]string
	for name, args := range map[string]map[string]interface{}{
		"nil authorization":       {"authorization": nil},
		"typed nil authorization": {"authorization": nilStr},
		"typed nil headers":       {"headers": nilHeaders},
		"no credentials":          {"server": "x"},
	} {
		out, changed := redactProviderToolArgsChanged("openai.mcp", args)
		if changed || !reflect.DeepEqual(out, args) {
			t.Errorf("%s: changed=%v %#v", name, changed, out)
		}
	}
	out, changed := redactProviderToolArgsChanged("openai.mcp", map[string]interface{}{"authorization": "x", "headers": map[string]interface{}{"A": "b"}})
	if !changed || out["authorization"] != redactedToolValue || !reflect.DeepEqual(out["headers"], map[string]interface{}{"A": redactedToolValue}) {
		t.Errorf("%#v", out)
	}
}

// The typed config of an openai.mcp tool (ProviderOptions) is redacted through
// its JSON form; a tool without a provider id, and a prepared tool definition
// whose id or args are missing, are left alone.
// Kills redactProviderToolOptions `kind == "mcp"`, redactTool and
// redactOrderedToolDefinition mutants.
func TestR116mutRedactToolOptionsAndOrderedDefinitions(t *testing.T) {
	tool := types.Tool{ProviderID: "openai.mcp", ProviderOptions: map[string]interface{}{"authorization": r116mutSecret, "headers": map[string]interface{}{"X": r116mutSecret}}}
	out := redactCredentials(struct{ Tools []types.Tool }{[]types.Tool{tool}})
	if r116mutHolds(out) || !r116mutHolds(tool) {
		t.Errorf("ProviderOptions of an mcp tool: %#v", out)
	}
	noID := types.Tool{ProviderArgs: map[string]interface{}{"authorization": r116mutSecret}}
	if out := redactCredentials(struct{ Tools []types.Tool }{[]types.Tool{noID}}); !r116mutHolds(out) {
		t.Error("a tool without a provider id is not a provider tool: left alone")
	}

	def := jsonorder.New()
	def.Set("type", "provider")
	def.Set("id", "openai.mcp")
	def.Set("args", map[string]interface{}{"authorization": r116mutSecret})
	noArgsID := jsonorder.New()
	noArgsID.Set("args", map[string]interface{}{"authorization": r116mutSecret})
	notRecord := jsonorder.New()
	notRecord.Set("id", "openai.mcp")
	notRecord.Set("args", "plain")
	out2 := redactCredentials(struct{ Tools []*jsonorder.Object }{[]*jsonorder.Object{def, noArgsID, notRecord, nil}})
	if got := out2.Tools[0]; r116mutHolds(got) || got == def {
		t.Error("a prepared definition with id and args must be redacted in a copy")
	}
	if out2.Tools[1] != noArgsID || out2.Tools[2] != notRecord || out2.Tools[3] != nil {
		t.Error("definitions without id / record args are returned as they are")
	}
}

// Request bodies of every Go shape (JSON text as string, bytes or raw
// message, a typed nil, nil) and a Gateway request list with malformed entries.
// Kills redactBody case deletions and the redactGatewayByok / redactProviderOptionsByok guards.
func TestR116mutRedactBodies(t *testing.T) {
	text := `{"providerOptions":{"gateway":{"byok":{"openai":[{"apiKey":"` + r116mutSecret + `"}]}}}}`
	var nilMap map[string]any
	var nilPtrBody *map[string]any
	for name, body := range map[string]any{
		"string":      text,
		"bytes":       []byte(text),
		"raw message": json.RawMessage(text),
		"record":      map[string]any{"providerOptions": r116mutByokOptions()},
		"batch": map[string]any{"requests": []any{"junk", map[string]any{"options": "junk"}, map[string]any{"options": map[string]any{"providerOptions": r116mutByokOptions()}},
			map[string]any{"options": map[string]any{"providerOptions": "junk"}}}},
		"typed list": []map[string]any{{"providerOptions": r116mutByokOptions()}},
	} {
		out, ok := redactBody(body)
		if !ok || r116mutHolds(out) || !r116mutHolds(body) {
			t.Errorf("%s: ok=%v left=%v", name, ok, r116mutHolds(out))
		}
	}
	for name, body := range map[string]any{"nil": nil, "typed nil map": nilMap, "typed nil pointer": nilPtrBody, "int": 4,
		"gateway without byok": map[string]any{"providerOptions": map[string]any{"gateway": map[string]any{"x": 1}}},
		"options not record":   map[string]any{"providerOptions": "junk"},
		"gateway not record":   map[string]any{"providerOptions": map[string]any{"gateway": "junk"}},
		"text without secret":  `{"a":1}`} {
		if out, ok := redactBody(body); ok || !reflect.DeepEqual(out, body) {
			t.Errorf("%s: changed (%v): %#v", name, ok, out)
		}
	}
}

// An object with an escaped member name that holds no credential is left
// byte for byte as it was (only objects that must change are re-encoded); an
// escaped spelling of a credential key is still that key.
// Kills redact_body_text.go objectHoldsCredentials `json.Unmarshal(key, &name) != nil` -> `==`.
func TestR116mutBodyEscapedKeys(t *testing.T) {
	bs := string(rune(92)) // a backslash: the member names below are written with JSON escapes
	plain := []byte(`{"k` + bs + `u0065y" :  1 ,"n":  2}`)
	if out, changed := redactTextBody(plain); changed || string(out) != string(plain) {
		t.Errorf("an unchanged object was re-encoded: %s", out)
	}
	escaped := []byte(`{"` + bs + `u0074ools":[{"type":"mcp","authorization":"` + r116mutSecret + `"}]}`)
	out, changed := redactTextBody(escaped)
	if !changed || strings.Contains(string(out), r116mutSecret) {
		t.Errorf("an escaped credential key was not redacted: %s", out)
	}
}

type r116mutUnreadable struct{}

func (r116mutUnreadable) MarshalJSON() ([]byte, error) { return nil, errors.New("unreadable") }

// A network policy (or container) the redactor cannot read is replaced by the
// marker, never passed on: fail closed.
// Kills redact_credentials.go redactOpenAIToolArgs `failed` -> `false`.
func TestR116mutRedactUnreadablePolicyFailsClosed(t *testing.T) {
	for _, id := range []string{"openai.code_interpreter", "openai.shell"} {
		key := "container"
		if id == "openai.shell" {
			key = "environment"
		}
		args := map[string]interface{}{key: map[string]interface{}{"networkPolicy": r116mutUnreadable{}}}
		out, changed := redactProviderToolArgsChanged(id, args)
		got, _ := out[key].(map[string]interface{})
		if !changed || got["networkPolicy"] != redactedToolValue {
			t.Errorf("%s: unreadable policy: changed=%v %#v", id, changed, out)
		}
		args = map[string]interface{}{key: r116mutUnreadable{}}
		if out, changed := redactProviderToolArgsChanged(id, args); !changed || out[key] != redactedToolValue {
			t.Errorf("%s: unreadable container: changed=%v %#v", id, changed, out)
		}
	}
}

func r116mutCleanDefinition() *jsonorder.Object {
	def := jsonorder.New()
	def.Set("type", "provider")
	def.Set("id", "openai.mcp")
	def.Set("args", map[string]interface{}{"server": "x"})
	return def
}

// A body that is JSON text inside JSON strings (a double-encoded body) is
// opened up to three times: the credential is redacted at every depth up to the
// bound.
// Kills redact_body_text.go redactDecodedTop's bound mutants in one direction
// (see the CR file, CR-5, for the depth beyond the bound).
func TestR116mutBodyDoubleEncodedWithinTheBound(t *testing.T) {
	cur := `{"tools":[{"type":"mcp","authorization":"` + r116mutSecret + `"}]}`
	for wraps := 0; wraps <= maxStringUnwrap; wraps++ {
		out, changed := redactTextBody([]byte(cur))
		if !changed || strings.Contains(string(out), r116mutSecret) {
			t.Errorf("wrapped %d times: changed=%v, secret left=%v", wraps, changed, strings.Contains(string(out), r116mutSecret))
		}
		b, _ := json.Marshal(cur)
		cur = string(b)
	}
}

// A decoded array nested as deep as cycleguard.MaxDepth is still read; one level
// deeper is replaced by the marker (bounded recursion, fail closed). An array
// with nothing to redact comes back unchanged (not as a nil slice).
// Kills redact_body_text.go redactDecoded `depth >= MaxDepth` -> `>` and `out == nil` -> `false`.
func TestR116mutRedactDecodedDepthBoundAndNoOp(t *testing.T) {
	nest := func(levels int) []interface{} {
		var cur interface{} = map[string]interface{}{"tools": []interface{}{map[string]interface{}{"type": "mcp", "authorization": r116mutSecret}}}
		for i := 0; i < levels; i++ {
			cur = []interface{}{cur}
		}
		return cur.([]interface{})
	}
	descend := func(v interface{}) (arrays int, leaf interface{}) {
		for {
			s, ok := v.([]interface{})
			if !ok {
				return arrays, v
			}
			arrays++
			v = s[0]
		}
	}
	for _, c := range []struct {
		levels int
		arrays int
	}{{cycleguard.MaxDepth, cycleguard.MaxDepth}, {cycleguard.MaxDepth + 1, cycleguard.MaxDepth}} {
		out, changed := redactDecoded(nest(c.levels), 0)
		arrays, leaf := descend(out)
		if !changed || arrays != c.arrays {
			t.Errorf("%d levels: changed=%v, %d arrays kept, want %d", c.levels, changed, arrays, c.arrays)
		}
		if r116mutHolds(leaf) {
			t.Errorf("%d levels: the secret is still in %v", c.levels, leaf)
		}
	}
	plain := []interface{}{1, "a", []interface{}{}}
	if out, changed := redactDecoded(plain, 0); changed || !reflect.DeepEqual(out, plain) {
		t.Errorf("an array with nothing to redact changed: %v %#v", changed, out)
	}
}

// Pointers are followed up to maxBodyIndirections from a body to its text or to
// its list; one more is replaced by the marker (a pointer cycle is never
// followed). A list with nothing to redact comes back as it was.
// Kills redact_body_text.go textBodyKind / redactTypedList `i >= maxBodyIndirections`
// -> `>` and redactTypedList `out == nil` -> `false`.
func TestR116mutBodyIndirectionBoundAndNoOpList(t *testing.T) {
	wrap := func(v any, pointers int) any {
		for i := 0; i < pointers; i++ {
			p := reflect.New(reflect.TypeOf(v))
			p.Elem().Set(reflect.ValueOf(v))
			v = p.Interface()
		}
		return v
	}
	if _, isText, tooDeep := textBodyKind(wrap("text", maxBodyIndirections)); !isText || tooDeep {
		t.Errorf("%d pointers: isText=%v tooDeep=%v", maxBodyIndirections, isText, tooDeep)
	}
	if _, isText, tooDeep := textBodyKind(wrap("text", maxBodyIndirections+1)); isText || !tooDeep {
		t.Errorf("%d pointers: isText=%v tooDeep=%v", maxBodyIndirections+1, isText, tooDeep)
	}
	list := []map[string]any{{"providerOptions": r116mutByokOptions()}}
	if out, ok := redactTypedList(wrap(list, maxBodyIndirections)); !ok || r116mutHolds(out) || out == redactedToolValue {
		t.Errorf("a list behind %d pointers must be read and redacted: %v %v", maxBodyIndirections, ok, out)
	}
	if out, ok := redactTypedList(wrap(list, maxBodyIndirections+1)); !ok || out != redactedToolValue {
		t.Errorf("a list behind %d pointers is replaced: %v %v", maxBodyIndirections+1, ok, out)
	}
	clean := []map[string]any{{"a": 1}}
	if out, ok := redactTypedList(clean); ok || !reflect.DeepEqual(out, clean) {
		t.Errorf("a clean list changed: %v %#v", ok, out)
	}
}

// A string inside a JSON body that starts like JSON but is not (prose, `[DONE]`)
// is text: kept when it starts with `[` or a quote, replaced when it starts
// with `{` (a claim of an object that cannot be read).
// Kills redact_body_text.go redactDecodedTop `first != '{'` -> `false`.
func TestR116mutBodyStringThatIsNotJSON(t *testing.T) {
	if out, changed := redactTextBody([]byte(`"[DONE]"`)); changed || string(out) != `"[DONE]"` {
		t.Errorf("prose starting with a bracket must stay: %q %v", out, changed)
	}
	out, changed := redactTextBody([]byte(`"{not json"`))
	if !changed || strings.Contains(string(out), "not json") {
		t.Errorf("an unreadable object claim must be replaced: %q %v", out, changed)
	}
}
