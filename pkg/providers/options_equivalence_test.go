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
	"github.com/digitallysavvy/go-ai/pkg/providers/alibaba"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/assemblyai"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock"
	"github.com/digitallysavvy/go-ai/pkg/providers/bfl"
	"github.com/digitallysavvy/go-ai/pkg/providers/bytedance"
	"github.com/digitallysavvy/go-ai/pkg/providers/cartesia"
	"github.com/digitallysavvy/go-ai/pkg/providers/cohere"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepgram"
	"github.com/digitallysavvy/go-ai/pkg/providers/elevenlabs"
	"github.com/digitallysavvy/go-ai/pkg/providers/fireworks"
	"github.com/digitallysavvy/go-ai/pkg/providers/fishaudio"
	"github.com/digitallysavvy/go-ai/pkg/providers/gateway"
	"github.com/digitallysavvy/go-ai/pkg/providers/gladia"
	"github.com/digitallysavvy/go-ai/pkg/providers/google"
	"github.com/digitallysavvy/go-ai/pkg/providers/heygen"
	"github.com/digitallysavvy/go-ai/pkg/providers/hume"
	"github.com/digitallysavvy/go-ai/pkg/providers/klingai"
	"github.com/digitallysavvy/go-ai/pkg/providers/lmnt"
	"github.com/digitallysavvy/go-ai/pkg/providers/luma"
	"github.com/digitallysavvy/go-ai/pkg/providers/minimax"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providers/openresponses"
	"github.com/digitallysavvy/go-ai/pkg/providers/prodia"
	"github.com/digitallysavvy/go-ai/pkg/providers/quiverai"
	"github.com/digitallysavvy/go-ai/pkg/providers/revai"
	"github.com/digitallysavvy/go-ai/pkg/providers/tencent"
	"github.com/digitallysavvy/go-ai/pkg/providers/topaz"
	"github.com/digitallysavvy/go-ai/pkg/providers/xai"
	"github.com/digitallysavvy/go-ai/pkg/providers/zai"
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
	// Forms are other public routes from the typed value to provider options
	// (for example a ToProviderOptions method); each must give the request
	// of the map form.
	Forms map[string]func(typed interface{}) map[string]interface{}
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
	runPO := func(po map[string]interface{}) string {
		return optSafely(t, key, func() string { return c.Sink(t, rec, po) })
	}
	run := func(v interface{}, hasValue bool) string {
		po := map[string]interface{}{}
		if hasValue {
			po[c.Key] = v
		}
		return runPO(po)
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
	// Each field is tried with an ordinary value and three adversarial ones:
	// typed and map forms must agree on every try, and at least one try must
	// change the request or the error (a validator that rejects the value
	// also proves the field is read).
	tries := []reflectfill.Config{{Seed: 1}, {Mode: reflectfill.Adversarial, Seed: 1}, {Mode: reflectfill.Adversarial, Seed: 2}, {Mode: reflectfill.Adversarial, Seed: 3}}
	effect := map[string]bool{}
	fields := map[string]reflectfill.Field{}
	for ti, cfg := range tries {
		reflectfill.Each(st, cfg, func(f reflectfill.Field, p interface{}) {
			item := key + "." + f.Path
			if f.JSONKey == "" {
				// json:"-": not a wire option; nothing to compare.
				return
			}
			fields[item] = f
			pv := reflect.ValueOf(p)
			if v, ok := c.Set[f.Path]; ok {
				pv.Elem().FieldByIndex(f.Index).Set(reflect.ValueOf(v))
			}
			optClampInts(pv)
			typed := wrap(p)
			mapped := optJSONMap(t, typed)
			gotTyped, gotValue, gotMap := run(typed, true), run(optValueOf(typed), true), run(mapped, true)
			if gotTyped != gotMap {
				t.Errorf("%s: field %s (json %q, try %d): typed struct and map form give different requests.\n  typed: %s\n  map:   %s\n%s", key, f.Path, f.JSONKey, ti, gotTyped, gotMap, repro)
			}
			for name, form := range c.Forms {
				if got := runPO(form(typed)); got != gotMap {
					t.Errorf("%s: field %s (try %d): %s and the map form give different requests.\n  %s: %s\n  map: %s\n%s", key, f.Path, ti, name, name, got, gotMap, repro)
				}
			}
			if gotValue != gotTyped {
				t.Errorf("%s: field %s (try %d): struct value and pointer give different requests.\n  value:   %s\n  pointer: %s\n%s", key, f.Path, ti, gotValue, gotTyped, repro)
			}
			if gotTyped != empty {
				effect[item] = true
			}
		})
	}
	var items []string
	for item := range fields {
		items = append(items, item)
	}
	sort.Strings(items)
	for _, item := range items {
		f := fields[item]
		if exc[item]["noeffect"] == "" && !effect[item] {
			t.Errorf("%s: field %s (json %q) has no effect on the request or the error for any tried value: the typed struct is ignored, the field has no json tag, or the key is not read. Fix the provider, or add `%s<TAB>noeffect<TAB>reason` to pkg/providers/options_exceptions.tsv\n%s", key, f.Path, f.JSONKey, item, repro)
		}
		if exc[item]["noeffect"] != "" && effect[item] {
			t.Errorf("%s: field %s now has an effect: remove its noeffect row from options_exceptions.tsv", key, f.Path)
		}
	}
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

// ---- providers ----

const optKeyName = "w8-key"

func optBFL(b string) provider.Provider {
	return bfl.New(bfl.Config{APIKey: optKeyName, BaseURL: b, PollIntervalMillis: 1, PollTimeoutMillis: 50})
}
func optHeyGen(b string) provider.Provider {
	return heygen.New(heygen.Config{APIKey: optKeyName, BaseURL: b, PollIntervalMillis: 1, PollTimeoutMillis: 50})
}
func optKling(b string) provider.Provider {
	p, err := klingai.New(klingai.Config{APIKey: optKeyName, BaseURL: b})
	if err != nil {
		panic(err)
	}
	return p
}
func optMiniMax(b string) provider.Provider {
	return minimax.New(minimax.Config{APIKey: optKeyName, BaseURL: b, VideoBaseURL: b, ImageBaseURL: b})
}
func optTencent(b string) provider.Provider {
	return tencent.New(tencent.Config{APIKey: optKeyName, BaseURL: b, VodBaseURL: b})
}
func optAlibaba(b string) provider.Provider {
	return alibaba.New(alibaba.Config{APIKey: optKeyName, BaseURL: b, VideoBaseURL: b, EmbeddingBaseURL: b})
}
func optXAI(b string) provider.Provider { return xai.New(xai.Config{APIKey: optKeyName, BaseURL: b}) }
func optTopaz(b string) provider.Provider {
	return topaz.New(topaz.Config{APIKey: optKeyName, BaseURL: b, VideoPollIntervalMillis: 1, VideoPollTimeoutMillis: 50})
}
func optProdia(b string) provider.Provider {
	return prodia.New(prodia.Config{APIKey: optKeyName, BaseURL: b})
}
func optLuma(b string) provider.Provider {
	return luma.New(luma.Config{APIKey: optKeyName, BaseURL: b})
}
func optByteDance(b string) provider.Provider {
	p, err := bytedance.New(bytedance.Config{APIKey: optKeyName, BaseURL: b})
	if err != nil {
		panic(err)
	}
	return p
}
func optQuiver(b string) provider.Provider {
	return quiverai.New(quiverai.Config{APIKey: optKeyName, BaseURL: b})
}
func optZAI(b string) provider.Provider { return zai.New(zai.Config{APIKey: optKeyName, BaseURL: b}) }
func optRevAI(b string) provider.Provider {
	return revai.New(revai.Config{APIKey: optKeyName, BaseURL: b})
}
func optHume(b string) provider.Provider {
	return hume.New(hume.Config{APIKey: optKeyName, BaseURL: b})
}
func optLMNT(b string) provider.Provider {
	return lmnt.New(lmnt.Config{APIKey: optKeyName, BaseURL: b})
}
func optEleven(b string) provider.Provider {
	return elevenlabs.New(elevenlabs.Config{APIKey: optKeyName, BaseURL: b})
}
func optCartesia(b string) provider.Provider {
	return cartesia.New(cartesia.Config{APIKey: optKeyName, BaseURL: b})
}
func optDeepgram(b string) provider.Provider {
	return deepgram.New(deepgram.Config{APIKey: optKeyName, BaseURL: b})
}
func optFish(b string) provider.Provider {
	return fishaudio.New(fishaudio.Config{APIKey: optKeyName, BaseURL: b})
}
func optGladia(b string) provider.Provider {
	return gladia.New(gladia.Config{APIKey: optKeyName, BaseURL: b})
}

func optOpenResponses(b string) provider.Provider {
	return openresponses.New(openresponses.Config{Name: "openresponses", APIKey: optKeyName, BaseURL: b + "/v1/responses"})
}
func optFireworks(b string) provider.Provider {
	return fireworks.New(fireworks.Config{APIKey: optKeyName, BaseURL: b})
}
func optGoogle(b string) provider.Provider {
	return google.New(google.Config{APIKey: optKeyName, BaseURL: b})
}
func optOpenAI(b string) provider.Provider {
	return openai.New(openai.Config{APIKey: optKeyName, BaseURL: b})
}
func optAnthropic(b string) provider.Provider {
	return anthropic.New(anthropic.Config{APIKey: optKeyName, BaseURL: b})
}
func optXAIResponses(b string) provider.Provider { return optXAI(b) }

func optReplyGladia(r *http.Request, _ []byte) (int, string, string) {
	if strings.HasSuffix(r.URL.Path, "/upload") {
		return 200, "application/json", `{"audio_url":"https://example.invalid/audio"}`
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
		// video
		{Type: (*bfl.VideoModelOptions)(nil), Key: "blackForestLabs", Sink: optKind("video", "flux-3-video", optBFL)},
		{Type: (*heygen.VideoModelOptions)(nil), Key: "heygen", Sink: optKind("video", "heygen-video-1", optHeyGen)},
		{Type: (*klingai.ProviderOptions)(nil), Key: "klingai", Sink: optKind("video", "kling-v2.6-t2v", optKling)},
		{Type: (*tencent.VideoModelOptions)(nil), Key: "tencent", Sink: optKind("video", "kling-video-v3", optTencent)},
		{Type: (*minimax.VideoModelOptions)(nil), Key: "minimax", Sink: optKind("video", "MiniMax-H3", optMiniMax)},
		{Type: (*topaz.VideoModelOptions)(nil), Key: "topaz", Sink: optKind("video", "proteus", optTopaz)},
		{Type: (*prodia.ProdiaVideoProviderOptions)(nil), Key: "prodia", Sink: optKind("video", "inference.wan2-2.txt2vid.v1", optProdia)},
		{Type: (*alibaba.AlibabaVideoModelOptions)(nil), Key: "alibaba", Sink: optKind("video", "wan2.6-t2v", optAlibaba)},
		{Type: (*xai.XAIVideoProviderOptions)(nil), Key: "xai", Sink: optKind("video", "grok-imagine-video", optXAI)},
		// image
		{Type: (*luma.ImageModelOptions)(nil), Key: "luma", Sink: optKind("image", "photon-1", optLuma)},
		{Type: (*prodia.ProdiaImageProviderOptions)(nil), Key: "prodia", Sink: optKind("image", "inference.flux-fast.schnell.txt2img.v2", optProdia)},
		{Type: (*minimax.MiniMaxImageModelOptions)(nil), Key: "minimax", Sink: optKind("image", "image-01", optMiniMax)},
		{Type: (*bytedance.ImageModelOptions)(nil), Key: "bytedance", Sink: optKind("image", "seedream-4-5-251128", optByteDance)},
		{Type: (*quiverai.QuiverAIImageModelOptions)(nil), Key: "quiverai", Sink: optKind("image", "arrow-1.1", optQuiver)},
		{Type: (*topaz.ImageModelOptions)(nil), Key: "topaz", Sink: optKind("image", "Standard V2", optTopaz)},
		{Type: (*xai.XAIImageProviderOptions)(nil), Key: "xai", Sink: optKind("image", "grok-imagine-image", optXAI)},
		// language
		{Type: (*zai.LanguageModelChatOptions)(nil), Key: "zai", Sink: optKind("language", "glm-4.6", optZAI)},
		{Type: (*quiverai.QuiverAILanguageModelOptions)(nil), Key: "quiverai", Sink: optKind("language", "arrow-1.1", optQuiver)},
		{Type: (*xai.XAIResponsesProviderOptions)(nil), Key: "xai", Sink: optKind("language", "grok-4", optXAIResponses)},
		// speech and transcription
		{Type: (*hume.SpeechModelOptions)(nil), Key: "hume", Sink: optKind("speech", "octave", optHume)},
		{Type: (*lmnt.SpeechModelOptions)(nil), Key: "lmnt", Sink: optKind("speech", "blizzard", optLMNT)},
		{Type: (*elevenlabs.SpeechModelOptions)(nil), Key: "elevenlabs", Sink: optKind("speech", "eleven_multilingual_v2", optEleven)},
		{Type: (*elevenlabs.TranscriptionModelOptions)(nil), Key: "elevenlabs", Sink: optKind("transcribe", "scribe_v1", optEleven)},
		{Type: (*cartesia.SpeechModelOptions)(nil), Key: "cartesia", Sink: optKind("speech", "sonic-2", optCartesia)},
		{Type: (*cartesia.TranscriptionModelOptions)(nil), Key: "cartesia", Sink: optKind("transcribe", "ink-whisper", optCartesia)},
		{Type: (*deepgram.SpeechModelOptions)(nil), Key: "deepgram", Sink: optKind("speech", "aura-2-helena-en", optDeepgram)},
		{Type: (*deepgram.TranscriptionModelOptions)(nil), Key: "deepgram", Sink: optKind("transcribe", "nova-3", optDeepgram)},
		{Type: (*fishaudio.SpeechModelOptions)(nil), Key: "fishAudio", Sink: optKind("speech", "s1", optFish)},
		{Type: (*fishaudio.TranscriptionModelOptions)(nil), Key: "fishAudio", Sink: optKind("transcribe", "default", optFish)},
		{Type: (*gladia.TranscriptionModelOptions)(nil), Key: "gladia", Sink: optKind("transcribe", "default", optGladia), Reply: optReplyGladia},
		{Type: (*revai.TranscriptionModelOptions)(nil), Key: "revai", Sink: optKind("transcribe", "machine", optRevAI)},
		{Type: (*xai.XAISpeechProviderOptions)(nil), Key: "xai", Sink: optKind("speech", "grok-tts", optXAI)},
		{Type: (*xai.XAITranscriptionProviderOptions)(nil), Key: "xai", Sink: optKind("transcribe", "grok-stt", optXAI)},
		// second batch
		{Type: (*openresponses.OpenResponsesProviderOptions)(nil), Key: "openresponses", Sink: optKind("language", "m", optOpenResponses)},
		{Type: (*fireworks.FireworksLanguageModelOptions)(nil), Key: "fireworks", Sink: optKind("language", "accounts/fireworks/models/kimi-k2-thinking", optFireworks)},
		{Type: (*google.GoogleVideoModelOptions)(nil), Key: "google", Sink: optKind("video", "veo-3.0-generate-001", optGoogle)},
		{Type: (*google.GoogleSpeechModelOptions)(nil), Key: "google", Sink: optKind("speech", "gemini-2.5-flash-preview-tts", optGoogle)},
		{Type: (*openai.OpenAIImageModelOptions)(nil), Key: "openai", Sink: optKind("image", "gpt-image-1", optOpenAI)},
		{Type: (*anthropic.ModelOptions)(nil), Key: "anthropic", Sink: optKind("language", "claude-sonnet-4-5", optAnthropic),
			// the filler cannot build a ContextManagementEdit interface value
			Set: map[string]interface{}{"ContextManagement": &anthropic.ContextManagement{Edits: []anthropic.ContextManagementEdit{&anthropic.ClearToolUsesEdit{}}}}},
		{Type: (*alibaba.AlibabaEmbeddingModelOptions)(nil), Key: "alibaba", Sink: optKind("embed", "text-embedding-v4", optAlibaba)},
		{Type: (*gateway.GatewayProviderOptions)(nil), Key: "gateway", Sink: optGatewayLanguage,
			Forms: map[string]func(interface{}) map[string]interface{}{
				"ToProviderOptions": func(v interface{}) map[string]interface{} {
					return v.(*gateway.GatewayProviderOptions).ToProviderOptions()
				},
			}},
	}
}

func optPtr[T any](v T) *T { return &v }

// optSubtestName avoids "/" in a subtest name so -run can select it.
func optSubtestName(key string) string { return strings.ReplaceAll(key, "/", "_") }

// ---- generic sinks by model kind ----

// optNewProvider builds the provider against the recording server.
type optNewProvider func(base string) provider.Provider

type optVideoProvider interface {
	VideoModel(modelID string) (provider.VideoModelV3, error)
}

func optKind(kind, model string, np optNewProvider) optSink {
	return func(t *testing.T, rec *optRecorder, po map[string]interface{}) string {
		t.Helper()
		p := np(rec.URL())
		ctx := context.Background()
		fatal := func(err error) {
			if err != nil {
				t.Fatalf("%s model %q: %v", kind, model, err)
			}
		}
		switch kind {
		case "language":
			m, err := p.LanguageModel(model)
			fatal(err)
			return rec.run(func() error {
				_, err := m.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "w8 prompt"}, ProviderOptions: po})
				return err
			})
		case "embed":
			m, err := p.EmbeddingModel(model)
			fatal(err)
			return rec.run(func() error {
				_, err := m.DoEmbed(ctx, "w8 text", &provider.EmbedModelOptions{ProviderOptions: po})
				return err
			})
		case "image":
			m, err := p.ImageModel(model)
			fatal(err)
			return rec.run(func() error {
				_, err := m.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "w8 prompt", ProviderOptions: po})
				return err
			})
		case "video":
			vp, ok := p.(optVideoProvider)
			if !ok {
				t.Fatalf("provider %T has no VideoModel", p)
			}
			m, err := vp.VideoModel(model)
			fatal(err)
			return rec.run(func() error {
				_, err := m.DoGenerate(ctx, &provider.VideoModelV3CallOptions{Prompt: "w8 prompt", PromptSet: true, N: 1, ProviderOptions: po})
				return err
			})
		case "speech":
			m, err := p.SpeechModel(model)
			fatal(err)
			return rec.run(func() error {
				_, err := m.DoGenerate(ctx, &provider.SpeechGenerateOptions{Text: "w8 text", Voice: "w8voice", ProviderOptions: po})
				return err
			})
		case "transcribe":
			m, err := p.TranscriptionModel(model)
			fatal(err)
			return rec.run(func() error {
				_, err := m.DoTranscribe(ctx, &provider.TranscriptionOptions{Audio: []byte("w8-audio"), MimeType: "audio/mpeg", ProviderOptions: po})
				return err
			})
		}
		t.Fatalf("unknown kind %q", kind)
		return ""
	}
}

// optClampInts limits every integer to the range a JSON number (a float64,
// and a JS number) carries exactly, 2^53-1: the map form of a wider integer
// is a different value, which is not a typed-versus-map defect.
func optClampInts(v reflect.Value) {
	const maxSafe = 1<<53 - 1
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if v.CanSet() {
			switch n := v.Int(); {
			case n > maxSafe && !v.OverflowInt(maxSafe):
				v.SetInt(maxSafe)
			case n < -maxSafe && !v.OverflowInt(-maxSafe):
				v.SetInt(-maxSafe)
			}
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if v.CanSet() && v.Uint() > maxSafe && !v.OverflowUint(maxSafe) {
			v.SetUint(maxSafe)
		}
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			optClampInts(v.Elem())
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			optClampInts(v.Field(i))
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			optClampInts(v.Index(i))
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			e := v.MapIndex(k)
			if e.Kind() == reflect.Int || e.Kind() == reflect.Int64 || e.Kind() == reflect.Interface || e.Kind() == reflect.Pointer || e.Kind() == reflect.Struct {
				c := reflect.New(e.Type()).Elem()
				c.Set(e)
				optClampInts(c)
				v.SetMapIndex(k, c)
			}
		}
	}
}

// optSafely turns a panic in the provider into a test error that names the
// struct, so one panicking case does not hide the others.
func optSafely(t *testing.T, key string, f func() string) (out string) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%s: the provider panicked on this option value: %v (class C2: a guard that fails on an input kind)", key, r)
			out = "PANIC"
		}
	}()
	return f()
}
