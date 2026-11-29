package providers_test

// W8 (regression-test plan section 5, class C6): every registered options
// struct gives the same request as its map form.
//
// For each case in optCases the test builds the provider the struct belongs
// to against a local recording server, calls the real model method and
// compares what the provider sent (or the error it returned):
//
//	typed nil / nil map / nil JSON null   == no option at all
//	one populated field, typed struct     == the same field as a map (JSON form)
//	one populated field, typed struct     != no option (the field has an effect)
//	zero struct                           == its own map form (and == {} when
//	                                         every field is omitempty)
//
// Registry: TestOptionStructsRegistered ties the cases and the rows of
// options_exceptions.tsv to pkg/internal/registrylint/options.tsv; a row with
// neither a case nor an exception fails with the line to add.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/reflectfill"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/assemblyai"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock"
	"github.com/digitallysavvy/go-ai/pkg/providers/cohere"
	"github.com/digitallysavvy/go-ai/pkg/providers/gateway"
)

const optModulePrefix = "github.com/digitallysavvy/go-ai/"

// optSink runs the provider's own request path with the given provider
// options and returns a canonical text of every request it sent plus the
// error it returned. base is the recording server URL.
type optSink func(t *testing.T, rec *optRecorder, po map[string]interface{}) string

// optCase registers one options struct.
type optCase struct {
	// Type is a typed nil pointer of the struct, e.g. (*bfl.VideoModelOptions)(nil).
	Type interface{}
	// Key is the provider options key the struct is read under.
	Key string
	// Wrap, for a struct that is only ever nested in a parent options
	// struct, places a populated *Type in the parent and returns the parent.
	Wrap func(inner interface{}) interface{}
	// Sink drives the provider.
	Sink optSink
	// Set overrides the ordinary value of a field with one the provider
	// accepts (a field name from the struct, a value of its Go type).
	Set map[string]interface{}
	// Reply answers requests the sink needs to get past (upload, create job);
	// nil answers every request with a 400.
	Reply func(r *http.Request, body []byte) (status int, contentType string, resp string)
}

// optRecorder is a local server that records every request.
type optRecorder struct {
	srv   *httptest.Server
	mu    sync.Mutex
	reqs  []string
	reply func(r *http.Request, body []byte) (int, string, string)
}

func newOptRecorder(t *testing.T, reply func(r *http.Request, body []byte) (int, string, string)) *optRecorder {
	t.Helper()
	rec := &optRecorder{reply: reply}
	rec.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		line := r.Method + " " + r.URL.RequestURI() + " " + optCanonBody(r.Header.Get("Content-Type"), body)
		rec.mu.Lock()
		rec.reqs = append(rec.reqs, line)
		rec.mu.Unlock()
		status, ct, resp := http.StatusBadRequest, "application/json", `{"error":{"message":"w8 stop"},"message":"w8 stop"}`
		if rec.reply != nil {
			if s, c, b := rec.reply(r, body); s != 0 {
				status, ct, resp = s, c, b
			}
		}
		w.Header().Set("Content-Type", ct)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, resp)
	}))
	t.Cleanup(rec.srv.Close)
	return rec
}

func (r *optRecorder) URL() string { return r.srv.URL }

// run clears the recording, runs f and returns requests plus the error.
func (r *optRecorder) run(f func() error) string {
	r.mu.Lock()
	r.reqs = nil
	r.mu.Unlock()
	err := f()
	r.mu.Lock()
	defer r.mu.Unlock()
	out := strings.Join(r.reqs, "\n")
	if err != nil {
		out += "\nERR " + strings.ReplaceAll(err.Error(), r.srv.URL, "BASE")
	}
	return out
}

// optCanonBody normalizes a body: JSON is re-marshaled (sorted keys),
// multipart is reduced to its sorted fields without the boundary.
func optCanonBody(contentType string, body []byte) string {
	if len(body) == 0 {
		return ""
	}
	if mt, params, err := mime.ParseMediaType(contentType); err == nil && strings.HasPrefix(mt, "multipart/") {
		mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		var parts []string
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(p)
			parts = append(parts, p.FormName()+"="+string(b))
		}
		sort.Strings(parts)
		return "multipart{" + strings.Join(parts, "&") + "}"
	}
	var v interface{}
	if json.Unmarshal(body, &v) == nil {
		b, _ := json.Marshal(v)
		return string(b)
	}
	return string(body)
}

// optTypeKey is the options.tsv key of a struct type.
func optTypeKey(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return strings.TrimPrefix(t.PkgPath(), optModulePrefix) + "." + t.Name()
}

func optStructType(c optCase) reflect.Type {
	t := reflect.TypeOf(c.Type)
	if t == nil || t.Kind() != reflect.Pointer || t.Elem().Kind() != reflect.Struct {
		panic(fmt.Sprintf("optCase.Type must be a typed nil pointer to a struct, got %T", c.Type))
	}
	return t.Elem()
}

// optJSONMap is the map form of a typed value: its JSON encoding decoded.
func optJSONMap(t *testing.T, v interface{}) map[string]interface{} {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %T: %v", v, err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal %T: %v", v, err)
	}
	if m == nil {
		m = map[string]interface{}{}
	}
	return m
}

// optException is one row of options_exceptions.tsv.
type optException struct{ item, aspect, reason string }

// optExceptions loads options_exceptions.tsv: item TAB aspect TAB reason.
// item is "<pkg dir>.<Type>" or "<pkg dir>.<Type>.<Field>"; aspect is
// "struct" (not a provider option: no map form), "noeffect" (field is not
// sent on this path) or "case" (the whole case is skipped, see the reason).
func optExceptions(t *testing.T) map[string]map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("options_exceptions.tsv"))
	if err != nil {
		t.Fatalf("read options_exceptions.tsv: %v", err)
	}
	out := map[string]map[string]string{}
	for i, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 3 || strings.TrimSpace(f[2]) == "" {
			t.Fatalf("options_exceptions.tsv:%d: want item<TAB>aspect<TAB>reason (reason not empty), got %q", i+1, line)
		}
		switch f[1] {
		case "struct", "noeffect", "case":
		default:
			t.Fatalf("options_exceptions.tsv:%d: aspect %q is not struct|noeffect|case", i+1, f[1])
		}
		if out[f[0]] == nil {
			out[f[0]] = map[string]string{}
		}
		if _, dup := out[f[0]][f[1]]; dup {
			t.Fatalf("options_exceptions.tsv:%d: duplicate row %s %s", i+1, f[0], f[1])
		}
		out[f[0]][f[1]] = f[2]
	}
	return out
}

func optKnownRows(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "internal", "registrylint", "options.tsv"))
	if err != nil {
		t.Fatalf("read options.tsv: %v", err)
	}
	rows := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) >= 3 {
			rows[f[0]] = f[2]
		}
	}
	return rows
}

// TestOptionStructsRegistered ties the W8 cases and exceptions to options.tsv.
func TestOptionStructsRegistered(t *testing.T) {
	rows := optKnownRows(t)
	exc := optExceptions(t)
	cases := map[string]bool{}
	for _, c := range optCases() {
		k := optTypeKey(optStructType(c))
		if cases[k] {
			t.Errorf("optCases lists %s twice", k)
		}
		cases[k] = true
		if _, ok := rows[k]; !ok {
			t.Errorf("optCases has %s but pkg/internal/registrylint/options.tsv has no such row (struct renamed or removed?): delete the case from optCases", k)
		}
		if exc[k]["struct"] != "" {
			t.Errorf("%s is both a case and a \"struct\" exception: remove one", k)
		}
	}
	const me = "pkg/providers:TestOptionStructsEqualMaps"
	var bad []string
	for k, covered := range rows {
		switch {
		case strings.HasPrefix(covered, "uncovered:W8"):
			bad = append(bad, fmt.Sprintf("options.tsv row %s is still uncovered:W8: add an optCases entry in pkg/providers/options_equivalence_test.go and set covered_by to %s, or add `%s<TAB>struct<TAB>reason` to pkg/providers/options_exceptions.tsv and set covered_by to skip:<reason>", k, me, k))
		case cases[k] && !strings.Contains(covered, me):
			bad = append(bad, fmt.Sprintf("options.tsv row %s has an optCases entry: add %s to its covered_by column", k, me))
		case !cases[k] && strings.Contains(covered, me):
			bad = append(bad, fmt.Sprintf("options.tsv row %s names %s in covered_by but optCases has no entry for it: add the case or remove the name", k, me))
		case exc[k]["struct"] != "" && !strings.HasPrefix(covered, "skip:"):
			bad = append(bad, fmt.Sprintf("options.tsv row %s has a \"struct\" exception in options_exceptions.tsv: set its covered_by to skip:<reason>", k))
		}
	}
	sort.Strings(bad)
	for _, b := range bad {
		t.Error(b)
	}
	for item, aspects := range exc {
		typeKey := item
		if !isOptRow(rows, item) {
			typeKey = item[:strings.LastIndex(item, ".")+1]
			typeKey = strings.TrimSuffix(typeKey, ".")
		}
		if _, ok := rows[typeKey]; !ok {
			t.Errorf("options_exceptions.tsv: %s names no options.tsv row (looked for %q): delete the row", item, typeKey)
			continue
		}
		for aspect := range aspects {
			if aspect == "struct" && typeKey != item {
				t.Errorf("options_exceptions.tsv: %s: aspect struct applies to a whole struct, not a field", item)
			}
			if aspect != "struct" && aspect != "case" && typeKey == item {
				t.Errorf("options_exceptions.tsv: %s: aspect %s needs a field (<Type>.<Field>)", item, aspect)
			}
			if aspect == "noeffect" && !cases[typeKey] {
				t.Errorf("options_exceptions.tsv: %s %s: %s has no optCases entry", item, aspect, typeKey)
			}
		}
	}
}

func isOptRow(rows map[string]string, k string) bool { _, ok := rows[k]; return ok }

// TestOptionStructsEqualMaps is the harness (see the file comment).
func TestOptionStructsEqualMaps(t *testing.T) {
	exc := optExceptions(t)
	for _, c := range optCases() {
		st := optStructType(c)
		key := optTypeKey(st)
		if why := exc[key]["case"]; why != "" {
			t.Run(optSubtestName(key), func(t *testing.T) { t.Skip("known exception: " + why) })
			continue
		}
		t.Run(optSubtestName(key), func(t *testing.T) { runOptCase(t, c, st, key, exc) })
	}
}

func runOptCase(t *testing.T, c optCase, st reflect.Type, key string, exc map[string]map[string]string) {
	rec := newOptRecorder(t, c.Reply)
	run := func(v interface{}, hasValue bool) string {
		po := map[string]interface{}{}
		if hasValue {
			po[c.Key] = v
		}
		return c.Sink(t, rec, po)
	}
	// The baseline is an empty, non-nil provider options map: a provider that
	// forwards the whole map (gateway) distinguishes it from a nil one, which
	// is not what an absent option is compared to.
	repro := fmt.Sprintf("reproduce: go test ./pkg/providers -run 'TestOptionStructsEqualMaps/%s' -v", optSubtestName(key))
	wrap := func(inner interface{}) interface{} {
		if c.Wrap != nil {
			return c.Wrap(inner)
		}
		return inner
	}

	base := run(map[string]interface{}{}, false)
	if base == "" {
		t.Fatalf("%s: the sink for %s sent no request and returned no error with no options; fix the sink in optCases", key, key)
	}

	// Absent forms: typed nil pointer, nil map, JSON null, nil typed map.
	for name, v := range map[string]interface{}{
		"typed nil pointer": reflect.Zero(reflect.PointerTo(optParentType(c, st))).Interface(),
		"nil map":           map[string]interface{}(nil),
		"nil string map":    map[string]string(nil),
	} {
		if got := run(v, true); got != base {
			t.Errorf("%s: %s as the %q option differs from no option.\n  want: %s\n  got:  %s\n%s", key, name, c.Key, base, got, repro)
		}
	}

	// Zero struct equals its own map form.
	zero := wrap(reflect.New(st).Interface())
	if a, b := run(zero, true), run(optJSONMap(t, zero), true); a != b {
		t.Errorf("%s: zero struct and its map form differ.\n  typed: %s\n  map:   %s\n%s", key, a, b, repro)
	}

	empty := run(map[string]interface{}{}, true)
	// Nil fields of a typed struct are absent, never null (class L21 / L27):
	// when every field is omitted at zero, the zero struct equals {}.
	if c.Wrap == nil && optAllOmitEmpty(st) {
		if got := run(zero, true); got != empty {
			t.Errorf("%s: zero struct differs from an empty map; nil fields must be absent, not null or zero.\n  empty: %s\n  zero:  %s\n%s", key, empty, got, repro)
		}
	}
	reflectfill.Each(st, reflectfill.Config{Seed: 1}, func(f reflectfill.Field, p interface{}) {
		item := key + "." + f.Path
		if f.JSONKey == "" {
			// json:"-": not a wire option; nothing to compare.
			return
		}
		pv := reflect.ValueOf(p)
		if v, ok := c.Set[f.Path]; ok {
			pv.Elem().FieldByIndex(f.Index).Set(reflect.ValueOf(v))
		}
		typed := wrap(p)
		mapped := optJSONMap(t, typed)
		gotTyped, gotValue, gotMap := run(typed, true), run(optValueOf(typed), true), run(mapped, true)
		if gotTyped != gotMap {
			t.Errorf("%s: field %s (json %q): typed struct and map form give different requests.\n  typed: %s\n  map:   %s\n%s", key, f.Path, f.JSONKey, gotTyped, gotMap, repro)
		}
		if gotValue != gotTyped {
			t.Errorf("%s: field %s: struct value and pointer give different requests.\n  value:   %s\n  pointer: %s\n%s", key, f.Path, gotValue, gotTyped, repro)
		}
		if exc[item]["noeffect"] == "" && gotTyped == empty {
			t.Errorf("%s: field %s (json %q) has no effect on the request: the typed struct is ignored, has no json tag, or the key is not read. Fix the provider, or add `%s<TAB>noeffect<TAB>reason` to pkg/providers/options_exceptions.tsv\n  request: %s\n%s", key, f.Path, f.JSONKey, item, gotTyped, repro)
		}
		if exc[item]["noeffect"] != "" && gotTyped != empty {
			t.Errorf("%s: field %s now has an effect: remove its noeffect row from options_exceptions.tsv", key, f.Path)
		}
	})
}

// optAllOmitEmpty reports whether every wire field of st is dropped at its
// zero value by encoding/json.
func optAllOmitEmpty(st reflect.Type) bool {
	for _, f := range reflectfill.Fields(st) {
		if f.JSONKey != "" && !f.OmitEmpty {
			return false
		}
	}
	return true
}

// optValueOf dereferences a pointer to a struct (the struct value form).
func optValueOf(v interface{}) interface{} {
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer && !rv.IsNil() && rv.Elem().Kind() == reflect.Struct {
		return rv.Elem().Interface()
	}
	return v
}

// optParentType is the type a typed nil pointer is built from: the parent
// struct for a wrapped case, the struct itself otherwise.
func optParentType(c optCase, st reflect.Type) reflect.Type {
	if c.Wrap == nil {
		return st
	}
	return reflect.TypeOf(c.Wrap(reflect.New(st).Interface())).Elem()
}

// ---- sinks ----

func optBedrockEmbed(modelID string) optSink {
	return func(t *testing.T, rec *optRecorder, po map[string]interface{}) string {
		p := bedrock.New(bedrock.Config{APIKey: "w8-key", BaseURL: rec.URL(), Region: "us-east-1"})
		m, err := p.EmbeddingModel(modelID)
		if err != nil {
			t.Fatalf("bedrock EmbeddingModel(%s): %v", modelID, err)
		}
		return rec.run(func() error {
			_, err := m.DoEmbed(context.Background(), "hello", &provider.EmbedModelOptions{ProviderOptions: po})
			return err
		})
	}
}

func optGatewayLanguage(t *testing.T, rec *optRecorder, po map[string]interface{}) string {
	p, err := gateway.New(gateway.Config{APIKey: "w8-key", BaseURL: rec.URL()})
	if err != nil {
		t.Fatalf("gateway.New: %v", err)
	}
	m, err := p.LanguageModel("openai/gpt-5")
	if err != nil {
		t.Fatalf("gateway LanguageModel: %v", err)
	}
	return rec.run(func() error {
		_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{
			Prompt:          types.Prompt{Text: "hi"},
			ProviderOptions: po,
		})
		return err
	})
}

func optAssemblyAITranscribe(t *testing.T, rec *optRecorder, po map[string]interface{}) string {
	p := assemblyai.New(assemblyai.Config{APIKey: "w8-key", BaseURL: rec.URL() + "/v2", SpeechBaseURL: rec.URL()})
	m, err := p.TranscriptionModel("best")
	if err != nil {
		t.Fatalf("assemblyai TranscriptionModel: %v", err)
	}
	return rec.run(func() error {
		_, err := m.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte("w8-audio"), MimeType: "audio/mpeg", ProviderOptions: po})
		return err
	})
}

func optReplyAssemblyAI(r *http.Request, _ []byte) (int, string, string) {
	if strings.HasSuffix(r.URL.Path, "/upload") {
		return 200, "application/json", `{"upload_url":"https://example.invalid/audio"}`
	}
	return 0, "", ""
}

// ---- cases ----

func optCases() []optCase {
	return []optCase{
		// Bedrock reads the Titan / Nova / Cohere keys flat under "bedrock" (TS shape).
		{Type: (*bedrock.TitanEmbeddingOptions)(nil), Key: "bedrock", Sink: optBedrockEmbed("amazon.titan-embed-text-v2:0"),
			Set: map[string]interface{}{"Dimensions": optPtr(256), "Normalize": optPtr(false)}},
		{Type: (*bedrock.NovaEmbeddingOptions)(nil), Key: "bedrock", Sink: optBedrockEmbed("amazon.nova-2-multimodal-embeddings-v1:0"),
			Set: map[string]interface{}{"EmbeddingDimension": optPtr(256), "EmbeddingPurpose": "CLASSIFICATION", "Truncate": cohere.TruncateNone}},
		{Type: (*gateway.GatewayProviderTimeoutOptions)(nil), Key: "gateway", Sink: optGatewayLanguage,
			Wrap: func(in interface{}) interface{} {
				return &gateway.GatewayProviderOptions{ProviderTimeouts: in.(*gateway.GatewayProviderTimeoutOptions)}
			}},
		{Type: (*assemblyai.RedactPiiAudioOptions)(nil), Key: "assemblyai", Sink: optAssemblyAITranscribe, Reply: optReplyAssemblyAI,
			Wrap: func(in interface{}) interface{} {
				return &assemblyai.TranscriptionModelOptions{RedactPiiAudioOptions: in.(*assemblyai.RedactPiiAudioOptions)}
			}},
	}
}

func optPtr[T any](v T) *T { return &v }

// optSubtestName avoids "/" in a subtest name so -run can select it.
func optSubtestName(key string) string { return strings.ReplaceAll(key, "/", "_") }
