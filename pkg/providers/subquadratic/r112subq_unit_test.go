package subquadratic

import (
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"regexp"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The incremental matcher accepts exactly what the TS regular expressions
// accept: every string over a small alphabet up to length 7, in one piece and
// split at every offset.
func TestR112subqTraceMatcherEqualsTSRegexps(t *testing.T) {
	prefix := regexp.MustCompile(`^(?:r(?:t(?:1(?:\.(?:\d+(?:\.[A-Za-z0-9+/=]*)?)?)?)?)?)?$`)
	alphabet := []string{"r", "t", "1", ".", "0", "A", "=", "-"}
	var walk func(s string, depth int)
	count := 0
	walk = func(s string, depth int) {
		count++
		var m traceMatcher
		ok := m.add(s)
		if ok != prefix.MatchString(s) {
			t.Fatalf("prefix(%q): matcher %v, regexp %v", s, ok, prefix.MatchString(s))
		}
		if ok && m.complete() != encryptedReasoning.MatchString(s) {
			t.Fatalf("complete(%q): matcher %v, regexp %v", s, m.complete(), encryptedReasoning.MatchString(s))
		}
		if !ok && encryptedReasoning.MatchString(s) {
			t.Fatalf("%q is a trace but not a prefix", s)
		}
		for cut := 0; cut <= len(s); cut++ {
			var split traceMatcher
			if got := split.add(s[:cut]) && split.add(s[cut:]); got != ok {
				t.Fatalf("split %q at %d: %v, whole %v", s, cut, got, ok)
			}
			if ok && split.text.String() != s {
				t.Fatalf("held text %q, want %q", split.text.String(), s)
			}
		}
		if depth == 0 {
			return
		}
		for _, a := range alphabet {
			walk(s+a, depth-1)
		}
	}
	walk("", 6)
	if count < 100000 {
		t.Fatalf("only %d strings checked", count)
	}
	// Non-ASCII bytes never match.
	var m traceMatcher
	if m.add("rt1.0.é") {
		t.Fatal("non-ASCII accepted")
	}
}

type r112subqFakeStream struct {
	chunks  []*provider.StreamChunk
	err     error
	closed  int
	body    interface{}
	url     string
	headers map[string]string
}

func (s *r112subqFakeStream) Next() (*provider.StreamChunk, error) {
	if len(s.chunks) == 0 {
		if s.err != nil {
			return nil, s.err
		}
		return nil, io.EOF
	}
	c := s.chunks[0]
	s.chunks = s.chunks[1:]
	return c, nil
}
func (s *r112subqFakeStream) Err() error                         { return s.err }
func (s *r112subqFakeStream) Close() error                       { s.closed++; return nil }
func (s *r112subqFakeStream) RequestBody() interface{}           { return s.body }
func (s *r112subqFakeStream) RequestURL() string                 { return s.url }
func (s *r112subqFakeStream) ResponseHeaders() map[string]string { return s.headers }

func r112subqDeltas(id string, deltas ...string) []*provider.StreamChunk {
	out := []*provider.StreamChunk{{Type: provider.ChunkTypeReasoningStart, ID: id}}
	for _, d := range deltas {
		out = append(out, &provider.StreamChunk{Type: provider.ChunkTypeReasoning, ID: id, Reasoning: d})
	}
	return append(out, &provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: id})
}

func r112subqRun(t *testing.T, chunks []*provider.StreamChunk) []string {
	t.Helper()
	s := &encryptedReasoningStream{inner: &r112subqFakeStream{chunks: chunks}, held: map[string]*traceMatcher{}}
	var out []string
	for {
		c, err := s.Next()
		if err != nil {
			if err != io.EOF {
				t.Fatal(err)
			}
			return out
		}
		switch c.Type {
		case provider.ChunkTypeReasoningStart:
			out = append(out, "start "+c.ID)
		case provider.ChunkTypeReasoning:
			out = append(out, "delta "+c.ID+" "+c.Reasoning)
		case provider.ChunkTypeReasoningEnd:
			out = append(out, "end "+c.ID+" "+string(c.ProviderMetadata))
		default:
			out = append(out, string(c.Type))
		}
	}
}

// TS createEncryptedReasoningTransform, case by case.
func TestR112subqEncryptedReasoningStreamTransform(t *testing.T) {
	enc := func(trace string) string { return `{"subquadratic":{"encryptedContent":"` + trace + `"}}` }
	for _, c := range []struct {
		name   string
		chunks []*provider.StreamChunk
		want   []string
	}{
		{"trace split in three", r112subqDeltas("r", "rt", "1.0", ".AB=="), []string{"start r", "end r " + enc("rt1.0.AB==")}},
		{"trace one delta", r112subqDeltas("r", "rt1.0.AB=="), []string{"start r", "end r " + enc("rt1.0.AB==")}},
		{"plain text released at once", r112subqDeltas("r", "think", "ing"), []string{"start r", "delta r think", "delta r ing", "end r "}},
		{"prefix then divergence is one delta", r112subqDeltas("r", "rt", "x", "more"), []string{"start r", "delta r rtx", "delta r more", "end r "}},
		{"prefix released at the end", r112subqDeltas("r", "rt1."), []string{"start r", "delta r rt1.", "end r "}},
		{"incomplete trace released at the end", r112subqDeltas("r", "rt1.0."), []string{"start r", "delta r rt1.0.", "end r "}},
		{"trace then more text is text", r112subqDeltas("r", "rt1.0.AB", " tail"), []string{"start r", "delta r rt1.0.AB tail", "end r "}},
		{"empty reasoning", r112subqDeltas("r"), []string{"start r", "end r "}},
		{"empty delta is held", r112subqDeltas("r", "", "rt1.0.A"), []string{"start r", "end r " + enc("rt1.0.A")}},
		{"delta without start passes through", []*provider.StreamChunk{{Type: provider.ChunkTypeReasoning, ID: "x", Reasoning: "rt1."}, {Type: provider.ChunkTypeReasoningEnd, ID: "x"}}, []string{"delta x rt1.", "end x "}},
		{"two blocks interleaved", []*provider.StreamChunk{
			{Type: provider.ChunkTypeReasoningStart, ID: "a"}, {Type: provider.ChunkTypeReasoningStart, ID: "b"},
			{Type: provider.ChunkTypeReasoning, ID: "a", Reasoning: "rt1.0."}, {Type: provider.ChunkTypeReasoning, ID: "b", Reasoning: "hello"},
			{Type: provider.ChunkTypeReasoningEnd, ID: "b"}, {Type: provider.ChunkTypeReasoningEnd, ID: "a"}, {Type: provider.ChunkTypeFinish},
		}, []string{"start a", "start b", "delta b hello", "end b ", "delta a rt1.0.", "end a ", "finish"}},
		{"other chunks pass through", []*provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "t"}, {Type: provider.ChunkTypeStreamStart}}, []string{"text", "stream-start"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := r112subqRun(t, c.chunks)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %q\nwant %q", got, c.want)
			}
		})
	}

	// The end chunk keeps its own metadata keys.
	end := &provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: "r", ProviderMetadata: json.RawMessage(`{"other":{"a":1},"subquadratic":{"keep":true}}`)}
	s := &encryptedReasoningStream{inner: &r112subqFakeStream{chunks: []*provider.StreamChunk{
		{Type: provider.ChunkTypeReasoningStart, ID: "r"}, {Type: provider.ChunkTypeReasoning, ID: "r", Reasoning: "rt1.0.AA"}, end}}, held: map[string]*traceMatcher{}}
	var last *provider.StreamChunk
	for {
		c, err := s.Next()
		if err != nil {
			break
		}
		last = c
	}
	if string(last.ProviderMetadata) != `{"other":{"a":1},"subquadratic":{"encryptedContent":"rt1.0.AA","keep":true}}` {
		t.Fatalf("metadata %s", last.ProviderMetadata)
	}
	if string(end.ProviderMetadata) != `{"other":{"a":1},"subquadratic":{"keep":true}}` {
		t.Fatal("the inner chunk was modified")
	}
}

// The wrapper forwards the optional stream interfaces, Close and the errors.
func TestR112subqEncryptedReasoningStreamDelegates(t *testing.T) {
	boom := errors.New("boom")
	inner := &r112subqFakeStream{body: map[string]interface{}{"a": 1}, url: "https://x/y", headers: map[string]string{"h": "v"}, err: boom}
	s := &encryptedReasoningStream{inner: inner, held: map[string]*traceMatcher{}}
	if s.RequestURL() != "https://x/y" || s.ResponseHeaders()["h"] != "v" || !reflect.DeepEqual(s.RequestBody(), inner.body) || s.Err() != boom {
		t.Fatal("not forwarded")
	}
	if _, err := s.Next(); err != boom {
		t.Fatalf("next err %v", err)
	}
	_ = s.Close()
	_ = s.Close()
	if inner.closed != 2 {
		t.Fatalf("closed %d", inner.closed)
	}
	bare := &encryptedReasoningStream{inner: bareStream{}, held: map[string]*traceMatcher{}}
	if bare.RequestURL() != "" || bare.ResponseHeaders() != nil || bare.RequestBody() != nil {
		t.Fatal("bare stream")
	}
}

type bareStream struct{}

func (bareStream) Next() (*provider.StreamChunk, error) { return nil, io.EOF }
func (bareStream) Err() error                           { return nil }
func (bareStream) Close() error                         { return nil }

// TS withEncryptedContent keeps the other metadata and the other subquadratic keys.
func TestR112subqWithEncryptedContent(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{``, `{"subquadratic":{"encryptedContent":"T"}}`},
		{`null`, `{"subquadratic":{"encryptedContent":"T"}}`},
		{`not json`, `{"subquadratic":{"encryptedContent":"T"}}`},
		{`{"openai":{"id":"x"}}`, `{"openai":{"id":"x"},"subquadratic":{"encryptedContent":"T"}}`},
		{`{"subquadratic":{"id":"x"}}`, `{"subquadratic":{"encryptedContent":"T","id":"x"}}`},
		{`{"subquadratic":"scalar"}`, `{"subquadratic":{"encryptedContent":"T"}}`},
		{`{"subquadratic":{"encryptedContent":"old"}}`, `{"subquadratic":{"encryptedContent":"T"}}`},
	} {
		got, err := withEncryptedContent(json.RawMessage(c.in), "T")
		if err != nil || string(got) != c.want {
			t.Errorf("%q: %s %v, want %s", c.in, got, err, c.want)
		}
	}
}

// Only a string encryptedContent under providerOptions.subquadratic of an
// assistant reasoning part replaces the text; every other part is untouched
// and the caller's prompt is never modified.
func TestR112subqEncryptedReasoningAsText(t *testing.T) {
	reasoning := func(po map[string]interface{}) types.ReasoningContent {
		return types.ReasoningContent{Text: "orig", ProviderOptions: po}
	}
	sub := func(v interface{}) map[string]interface{} {
		return map[string]interface{}{"subquadratic": map[string]interface{}{"encryptedContent": v}}
	}
	assistant := func(parts ...types.ContentPart) types.Message {
		return types.Message{Role: types.RoleAssistant, Content: parts}
	}
	prompt := types.Prompt{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{reasoning(sub("USER"))}},
		assistant(reasoning(sub("ENC")), reasoning(sub(5)), reasoning(map[string]interface{}{"other": sub("X")}), reasoning(nil), types.TextContent{Text: "t"}),
		assistant(&types.ReasoningContent{Text: "ptr", ProviderOptions: sub("PTR")}, (*types.ReasoningContent)(nil), reasoning(map[string]interface{}{"subquadratic": nil}),
			reasoning(map[string]interface{}{"subquadratic": map[string]string{"encryptedContent": "STR"}}),
			reasoning(map[string]interface{}{"subquadratic": struct {
				EncryptedContent string `json:"encryptedContent"`
			}{"STRUCT"}})),
	}}
	out := withEncryptedReasoningAsText(&provider.GenerateOptions{Prompt: prompt})
	text := func(p types.ContentPart) string {
		switch r := p.(type) {
		case types.ReasoningContent:
			return r.Text
		case *types.ReasoningContent:
			if r == nil {
				return "<nil>"
			}
			return r.Text
		}
		return "-"
	}
	var got []string
	for _, m := range out.Prompt.Messages {
		for _, p := range m.Content {
			got = append(got, text(p))
		}
	}
	want := []string{"orig", "ENC", "orig", "orig", "orig", "-", "PTR", "<nil>", "orig", "STR", "STRUCT"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	// The caller's messages are unchanged.
	if text(prompt.Messages[1].Content[0]) != "orig" || text(prompt.Messages[2].Content[0]) != "ptr" {
		t.Fatal("caller prompt modified")
	}
	// Nothing to replace: the same options come back.
	plain := &provider.GenerateOptions{Prompt: types.Prompt{Text: "x"}}
	if withEncryptedReasoningAsText(plain) != plain {
		t.Fatal("copied without need")
	}
	if withEncryptedReasoningAsText(nil) == nil {
		t.Fatal("nil options")
	}
}

// TS transformSubquadraticRequestBody, over the body forms a Go caller can
// produce (passthrough options carry any Go number type).
func TestR112subqTransformRequestBody(t *testing.T) {
	tool := func(name string) map[string]interface{} {
		return map[string]interface{}{"type": "function", "function": map[string]interface{}{"name": name}}
	}
	named := map[string]interface{}{"type": "function", "function": map[string]interface{}{"name": "b"}}
	for _, c := range []struct {
		name         string
		body         map[string]interface{}
		want         map[string]interface{}
		warnFeatures []string
	}{
		{"temperature 1 float", map[string]interface{}{"temperature": float64(1)}, map[string]interface{}{"temperature": float64(1)}, nil},
		{"temperature 1 int", map[string]interface{}{"temperature": 1}, map[string]interface{}{"temperature": 1}, nil},
		{"temperature json number 1.0", map[string]interface{}{"temperature": json.Number("1.0")}, map[string]interface{}{"temperature": json.Number("1.0")}, nil},
		{"temperature 0.2", map[string]interface{}{"temperature": 0.2, "x": 1}, map[string]interface{}{"x": 1}, []string{"temperature"}},
		{"temperature 0", map[string]interface{}{"temperature": 0}, map[string]interface{}{}, []string{"temperature"}},
		{"temperature string 1", map[string]interface{}{"temperature": "1"}, map[string]interface{}{}, []string{"temperature"}},
		{"temperature null", map[string]interface{}{"temperature": nil}, map[string]interface{}{}, nil},
		{"no temperature", map[string]interface{}{"x": 1}, map[string]interface{}{"x": 1}, nil},
		{"auto", map[string]interface{}{"tool_choice": "auto"}, map[string]interface{}{"tool_choice": "auto"}, nil},
		{"none", map[string]interface{}{"tool_choice": "none"}, map[string]interface{}{"tool_choice": "none"}, nil},
		{"required without tools", map[string]interface{}{"tool_choice": "required"}, map[string]interface{}{"tool_choice": "auto"}, []string{"toolChoice"}},
		{"named, typed tools", map[string]interface{}{"tool_choice": named, "tools": []map[string]interface{}{tool("a"), tool("b")}},
			map[string]interface{}{"tool_choice": "auto", "tools": []map[string]interface{}{tool("b")}}, []string{"toolChoice"}},
		{"named, generic tools", map[string]interface{}{"tool_choice": named, "tools": []interface{}{tool("a"), "junk", tool("b")}},
			map[string]interface{}{"tool_choice": "auto", "tools": []interface{}{tool("b")}}, []string{"toolChoice"}},
		{"named, no match leaves an empty array", map[string]interface{}{"tool_choice": named, "tools": []map[string]interface{}{tool("a")}},
			map[string]interface{}{"tool_choice": "auto", "tools": []map[string]interface{}{}}, []string{"toolChoice"}},
		{"named, no tools key", map[string]interface{}{"tool_choice": named}, map[string]interface{}{"tool_choice": "auto"}, []string{"toolChoice"}},
		{"object without a function", map[string]interface{}{"tool_choice": map[string]interface{}{"type": "x"}, "tools": []interface{}{tool("a")}},
			map[string]interface{}{"tool_choice": map[string]interface{}{"type": "x"}, "tools": []interface{}{tool("a")}}, nil},
		{"function without a name", map[string]interface{}{"tool_choice": map[string]interface{}{"function": map[string]interface{}{}}},
			map[string]interface{}{"tool_choice": map[string]interface{}{"function": map[string]interface{}{}}}, nil},
		{"other choice string", map[string]interface{}{"tool_choice": "weird"}, map[string]interface{}{"tool_choice": "weird"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := map[string]interface{}{}
			for k, v := range c.body {
				in[k] = v
			}
			got, warnings := transformRequestBody(in)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %#v\nwant %#v", got, c.want)
			}
			if !reflect.DeepEqual(in, c.body) {
				t.Fatal("the input body was modified")
			}
			var features []string
			for _, w := range warnings {
				if w.Type != "unsupported" {
					t.Fatalf("warning %+v", w)
				}
				features = append(features, w.Feature)
			}
			if !reflect.DeepEqual(features, c.warnFeatures) {
				t.Fatalf("warnings %v", features)
			}
		})
	}
}

// The reasoning hook maps through the SubQ effort map, mutating nothing else.
func TestR112subqMapReasoningHook(t *testing.T) {
	for level, want := range map[types.ReasoningLevel]string{
		"minimal": "low", "low": "low", "medium": "high", "high": "high", "xhigh": "max", "max": "max", "none": "low",
	} {
		var warnings []types.Warning
		got, ok := mapReasoning(level, &warnings)
		if !ok || got != want {
			t.Errorf("%s: %q %v", level, got, ok)
		}
		if (len(warnings) == 1) != (string(level) != want) {
			t.Errorf("%s: warnings %+v", level, warnings)
		}
	}
}
