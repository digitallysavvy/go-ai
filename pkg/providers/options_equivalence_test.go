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
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/reflectfill"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/alibaba"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/assemblyai"
	"github.com/digitallysavvy/go-ai/pkg/providers/azure"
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
	"github.com/digitallysavvy/go-ai/pkg/providers/googlevertex"
	"github.com/digitallysavvy/go-ai/pkg/providers/heygen"
	"github.com/digitallysavvy/go-ai/pkg/providers/hume"
	"github.com/digitallysavvy/go-ai/pkg/providers/klingai"
	"github.com/digitallysavvy/go-ai/pkg/providers/liquid"
	"github.com/digitallysavvy/go-ai/pkg/providers/lmnt"
	"github.com/digitallysavvy/go-ai/pkg/providers/luma"
	"github.com/digitallysavvy/go-ai/pkg/providers/minimax"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providers/openresponses"
	"github.com/digitallysavvy/go-ai/pkg/providers/parallel"
	"github.com/digitallysavvy/go-ai/pkg/providers/perplexity"
	"github.com/digitallysavvy/go-ai/pkg/providers/prodia"
	"github.com/digitallysavvy/go-ai/pkg/providers/quiverai"
	"github.com/digitallysavvy/go-ai/pkg/providers/revai"
	"github.com/digitallysavvy/go-ai/pkg/providers/scaledown"
	"github.com/digitallysavvy/go-ai/pkg/providers/subquadratic"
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
	// Prep sets the options a field cannot be sent without (a required
	// companion). It runs on the typed value before each try, except for the
	// field under test, and the request of the prepared struct alone is the
	// baseline for "has an effect".
	Prep func(typed interface{}, field string)
	// Alt are further sinks (another model, an input image) through which a
	// field may reach the wire; a field has an effect if any sink shows one.
	Alt []optSink
	// Set overrides the ordinary value of a field with one the provider
	// accepts (a field name from the struct, a value of its Go type).
	Set map[string]interface{}
	// Forms are other public routes from the typed value to provider options
	// (for example a ToProviderOptions method); each must give the request
	// of the map form.
	Forms map[string]func(typed interface{}) map[string]interface{}
	// MapForm builds the map form of a typed struct whose fields carry no json
	// tags (the provider reads it by type, the map form uses camelCase keys);
	// nil means the struct's JSON encoding.
	MapForm func(typed interface{}) map[string]interface{}
	// Reply answers requests the sink needs to get past (upload, create job);
	// nil answers every request with a 400.
	Reply func(r *http.Request, body []byte) (status int, contentType string, resp string)
}

// optRecorder records every request of one sink. All recorders share one
// local server (optShared) and the SDK's pooled keep-alive client, so the
// thousands of calls of TestOptionStructsEqualMaps reuse a handful of TCP
// connections instead of opening about 900 per run: with several test
// binaries on the machine, a fresh server and fresh connections per case ran
// the loopback ephemeral port range out (TIME_WAIT, "can't assign requested
// address") and a case that missed its request differed. Each recorder owns
// the path prefix "/o<id>" of its URL; the prefix is stripped before the
// request is recorded, so the recorded lines are the same as with a server
// of its own. A request without a known prefix (a client that keeps only the
// host of its base URL, such as a WebSocket dial) goes to the recorder whose
// run is active (the cases run one at a time).
type optRecorder struct {
	id    string
	base  string
	mu    sync.Mutex
	reqs  []string
	reply func(r *http.Request, body []byte) (int, string, string)
}

// optSharedServer is the one server behind every optRecorder.
type optSharedServer struct {
	once   sync.Once
	srv    *httptest.Server
	mu     sync.Mutex
	nextID int
	byID   map[string]*optRecorder
	active *optRecorder
}

var optShared optSharedServer

func (s *optSharedServer) start() {
	s.once.Do(func() {
		s.byID = map[string]*optRecorder{}
		s.srv = httptest.NewUnstartedServer(http.HandlerFunc(s.serve))
		// Providers that build a transport per instance (gateway clones one)
		// leave their idle keep-alive connections behind; the server closes a
		// connection idle for a second, so they never pile up (each would hold
		// a client port) and the close is the server's.
		s.srv.Config.IdleTimeout = time.Second
		s.srv.Start()
	})
}

func (s *optSharedServer) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	rec := s.active
	if seg, rest, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/"); ok || seg != "" {
		if byID := s.byID[seg]; byID != nil {
			rec = byID
			r.URL.Path = "/" + rest
			r.URL.RawPath = ""
		}
	}
	s.mu.Unlock()
	if rec == nil {
		http.Error(w, "no recorder", http.StatusBadRequest)
		return
	}
	rec.serve(w, r)
}

func newOptRecorder(t *testing.T, reply func(r *http.Request, body []byte) (int, string, string)) *optRecorder {
	t.Helper()
	optShared.start()
	optShared.mu.Lock()
	optShared.nextID++
	rec := &optRecorder{id: fmt.Sprintf("o%d", optShared.nextID), reply: reply}
	rec.base = optShared.srv.URL + "/" + rec.id
	optShared.byID[rec.id] = rec
	optShared.mu.Unlock()
	t.Cleanup(func() {
		optShared.mu.Lock()
		delete(optShared.byID, rec.id)
		if optShared.active == rec {
			optShared.active = nil
		}
		optShared.mu.Unlock()
	})
	return rec
}

func (rec *optRecorder) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	line := r.Method + " " + r.URL.RequestURI() + " " + optCanonBody(r.Header.Get("Content-Type"), body)
	if beta := r.Header.Get("Anthropic-Beta"); beta != "" {
		line += " [anthropic-beta: " + beta + "]"
	}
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
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		// A refused WebSocket dial cannot reuse its connection: close it from
		// the server side first, so the TIME_WAIT is the server's (one listen
		// port), not one of the client's ephemeral ports per dial.
		w.Header().Set("Connection", "close")
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, resp)
}

func (r *optRecorder) URL() string { return r.base }

// run clears the recording, runs f and returns requests plus the error.
func (r *optRecorder) run(f func() error) string {
	optShared.mu.Lock()
	optShared.active = r
	optShared.mu.Unlock()
	r.mu.Lock()
	r.reqs = nil
	r.mu.Unlock()
	err := f()
	r.mu.Lock()
	out := strings.Join(r.reqs, "\n")
	r.mu.Unlock()
	if err != nil {
		msg := strings.ReplaceAll(err.Error(), r.base, "BASE")
		out += "\nERR " + strings.ReplaceAll(msg, optShared.srv.URL, "BASE")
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
		case "struct", "noeffect", "case", "literal":
		default:
			t.Fatalf("options_exceptions.tsv:%d: aspect %q is not struct|noeffect|case|literal", i+1, f[1])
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
			if aspect == "noeffect" && typeKey == item {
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
	effect := map[string]bool{}
	fields := map[string]reflectfill.Field{}
	for i, sink := range append([]optSink{c.Sink}, c.Alt...) {
		runOptSink(t, c, st, key, exc, sink, i == 0, effect, fields)
	}
	var items []string
	for item := range fields {
		items = append(items, item)
	}
	sort.Strings(items)
	repro := fmt.Sprintf("reproduce: go test ./pkg/providers -run 'TestOptionStructsEqualMaps/%s' -v", optSubtestName(key))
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

// runOptSink runs every typed-versus-map check of a case through one sink and
// records which fields changed the request in effect.
func runOptSink(t *testing.T, c optCase, st reflect.Type, key string, exc map[string]map[string]string, sink optSink, primary bool, effect map[string]bool, fields map[string]reflectfill.Field) {
	rec := newOptRecorder(t, c.Reply)
	runPO := func(po map[string]interface{}) string {
		return optSafely(t, key, func() string { return sink(t, rec, po) })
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

	_ = primary
	mapOf := func(v interface{}) map[string]interface{} {
		if c.MapForm != nil {
			return c.MapForm(v)
		}
		return optJSONMap(t, v)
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
	if a, b := run(zero, true), run(mapOf(zero), true); a != b {
		t.Errorf("%s: zero struct and its map form differ.\n  typed: %s\n  map:   %s\n%s", key, a, b, repro)
	}

	empty := run(map[string]interface{}{}, true)
	if c.Prep != nil {
		z := reflect.New(st)
		c.Prep(z.Interface(), "")
		empty = run(wrap(z.Interface()), true)
	}
	// Nil fields of a typed struct are absent, never null (class L21 / L27):
	// when every field is omitted at zero, the zero struct equals {}.
	if c.Wrap == nil && c.Prep == nil && optAllOmitEmpty(st) {
		if got := run(zero, true); got != empty {
			t.Errorf("%s: zero struct differs from an empty map; nil fields must be absent, not null or zero.\n  empty: %s\n  zero:  %s\n%s", key, empty, got, repro)
		}
	}
	// Each field is tried with an ordinary value and two adversarial ones:
	// typed and map forms must agree on every try, and at least one try must
	// change the request or the error (a validator that rejects the value
	// also proves the field is read).
	wrapRoot := func(v interface{}) reflect.Value { return reflect.ValueOf(v) }
	tries := []reflectfill.Config{{Seed: 1}, {Mode: reflectfill.Adversarial, Seed: 1}, {Mode: reflectfill.Adversarial, Seed: 2}}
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
			if c.Prep != nil {
				c.Prep(p, f.Path)
			}
			optClampInts(pv)
			typed := wrap(p)
			mapped := mapOf(typed)
			gotTyped, gotMap := run(typed, true), run(mapped, true)
			gotValue := gotTyped
			if ti == 0 {
				gotValue = run(optValueOf(typed), true)
			}
			if gotTyped != gotMap {
				t.Errorf("%s: field %s (json %q, try %d): typed struct and map form give different requests.\n  typed: %s\n  map:   %s\n%s", key, f.Path, f.JSONKey, ti, gotTyped, gotMap, repro)
			}
			for name, form := range c.Forms {
				if got := runPO(form(typed)); got != gotMap {
					t.Errorf("%s: field %s (try %d): %s and the map form give different requests.\n  %s: %s\n  map: %s\n%s", key, f.Path, ti, name, name, got, gotMap, repro)
				}
			}
			skipLit := exc[item]["literal"] != "" || exc[key]["literal"] != ""
			if c.Wrap == nil && !skipLit && c.MapForm == nil {
				// Go-literal map form: the member keeps its Go type ([]string,
				// []map[string]interface{}, int) instead of its JSON shape (L15 / L22).
				fv := pv.Elem().FieldByIndex(f.Index)
				dropped := f.OmitEmpty && fv.IsZero() // omitempty drops it in the JSON form
				if fv.Kind() == reflect.Pointer && !fv.IsNil() && fv.Elem().Kind() != reflect.Struct {
					fv = fv.Elem() // a literal says 1.5, not &1.5
				}
				switch fv.Kind() { // a literal says "x", not tier("x")
				case reflect.String:
					fv = fv.Convert(reflect.TypeOf(""))
				case reflect.Int:
					fv = fv.Convert(reflect.TypeOf(0))
				case reflect.Float64:
					fv = fv.Convert(reflect.TypeOf(0.0))
				case reflect.Bool:
					fv = fv.Convert(reflect.TypeOf(true))
				}
				lit := map[string]interface{}{}
				if c.Prep != nil && f.Path != "Source" {
					z := reflect.New(st)
					c.Prep(z.Interface(), f.Path)
					lit = mapOf(z.Interface())
				}
				if !dropped {
					lit[f.JSONKey] = fv.Interface()
				}
				if got := runPO(map[string]interface{}{c.Key: lit}); got != gotMap {
					t.Errorf("%s: field %s (try %d): a Go-literal map {%q: %T} (or add `<item>\tliteral\treason` to options_exceptions.tsv) and the JSON map form give different requests.\n  literal: %s\n  json:    %s\n%s", key, f.Path, ti, f.JSONKey, lit[f.JSONKey], got, gotMap, repro)
				}
			}
			if ti == 0 {
				// Class L21 / L27: every nested pointer, map, slice or element
				// set to typed nil is absent, never null.
				optEachNestedNil(wrapRoot(typed), func(desc string) {
					got := runPO(map[string]interface{}{c.Key: typed})
					want := runPO(map[string]interface{}{c.Key: optPruneNulls(mapOf(typed))})
					if got != want {
						t.Errorf("%s: field %s with nested %s set to typed nil: the typed struct differs from its map form without the nil member (nil must be absent, not null).\n  typed: %s\n  map:   %s\n%s", key, f.Path, desc, got, want, repro)
					}
				})
			}
			if gotValue != gotTyped {
				t.Errorf("%s: field %s (try %d): struct value and pointer give different requests.\n  value:   %s\n  pointer: %s\n%s", key, f.Path, ti, gotValue, gotTyped, repro)
			}
			if gotTyped != empty {
				effect[item] = true
			}
		})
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

// optCamelMap is the map form of a struct whose fields have no json tags: the
// camelCase field names as keys, zero members left out.
func optCamelMap(typed interface{}) map[string]interface{} {
	v := reflect.ValueOf(typed)
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return map[string]interface{}{}
		}
		v = v.Elem()
	}
	out := map[string]interface{}{}
	for i := 0; i < v.NumField(); i++ {
		sf := v.Type().Field(i)
		f := v.Field(i)
		if !sf.IsExported() || f.IsZero() {
			continue
		}
		if f.Kind() == reflect.Pointer {
			f = f.Elem()
		}
		out[strings.ReplaceAll(strings.ToLower(sf.Name[:1])+sf.Name[1:], "ID", "Id")] = f.Interface()
	}
	return out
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
func optTencentVod(b string) provider.Provider {
	return tencent.New(tencent.Config{APIKey: optKeyName, BaseURL: b, VodBaseURL: b, SubAppID: "1400000001", SecretID: "w8-id", SecretKey: "w8-secret"})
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

func optAzure(b string) provider.Provider {
	p, err := azure.New(azure.Config{APIKey: optKeyName, ResourceName: "w8res", BaseURL: b, SpeechBaseURL: b, MaiBaseURL: b})
	if err != nil {
		panic(err)
	}
	return p
}

func optParallel(b string) provider.Provider {
	return parallel.New(parallel.Config{APIKey: optKeyName, BaseURL: b})
}
func optLiquid(b string) provider.Provider {
	return liquid.New(liquid.Config{APIKey: optKeyName, BaseURL: b})
}

func optSubquadratic(b string) provider.Provider {
	return subquadratic.New(subquadratic.Config{APIKey: optKeyName, BaseURL: b})
}

func optScaleDown(b string) provider.Provider {
	return scaledown.New(scaledown.Config{APIKey: optKeyName, BaseURL: b})
}

func optVertex(b string) provider.Provider {
	p, err := googlevertex.New(googlevertex.Config{APIKey: optKeyName, BaseURL: b, Project: "w8proj", Location: "us-central1"})
	if err != nil {
		panic(err)
	}
	return p
}

func optAssemblyAI(b string) provider.Provider {
	return assemblyai.New(assemblyai.Config{APIKey: optKeyName, BaseURL: b + "/v2", SpeechBaseURL: b})
}

// optAssemblyAIStream points the streaming host at the recorder (http on a
// loopback host is the one cleartext form StreamingBaseURL accepts).
func optAssemblyAIStream(b string) provider.Provider {
	return assemblyai.New(assemblyai.Config{APIKey: optKeyName, BaseURL: b + "/v2", SpeechBaseURL: b, StreamingBaseURL: b})
}

// optAnthropicToolOptions sends the option under test as the per-tool provider
// options (types.Tool.ProviderOptions): the typed struct itself, or a map form
// nested under "anthropic".
func optAnthropicToolOptions(t *testing.T, rec *optRecorder, po map[string]interface{}) string {
	m, err := optAnthropic(rec.URL()).LanguageModel("claude-sonnet-4-5")
	if err != nil {
		t.Fatalf("anthropic LanguageModel: %v", err)
	}
	return rec.run(func() error {
		call := &provider.GenerateOptions{Prompt: types.Prompt{Text: "w8 prompt"}}
		optTool(call)
		if v, ok := po["anthropic"]; ok {
			if mv, isMap := v.(map[string]interface{}); isMap {
				call.Tools[0].ProviderOptions = map[string]interface{}{"anthropic": mv}
			} else {
				call.Tools[0].ProviderOptions = v
			}
		}
		_, err := m.DoGenerate(context.Background(), call)
		return err
	})
}

func optGoogleInteractions(agent bool) optSink {
	return func(t *testing.T, rec *optRecorder, po map[string]interface{}) string {
		p := google.New(google.Config{APIKey: optKeyName, BaseURL: rec.URL()})
		var m provider.LanguageModel
		var err error
		if agent {
			m, err = p.InteractionsAgent("deep-research-pro-preview-12-2025")
		} else {
			m, err = p.Interactions("gemini-2.5-flash")
		}
		if err != nil {
			t.Fatalf("google interactions: %v", err)
		}
		return rec.run(func() error {
			_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "w8 prompt"}, ProviderOptions: po})
			return err
		})
	}
}

func optBedrock(b string) provider.Provider {
	return bedrock.New(bedrock.Config{APIKey: optKeyName, BaseURL: b, Region: "us-east-1"})
}

func optBedrockRerank(t *testing.T, rec *optRecorder, po map[string]interface{}) string {
	p := bedrock.New(bedrock.Config{APIKey: optKeyName, BaseURL: rec.URL(), Region: "us-east-1"})
	m, err := p.RerankingModel("amazon.rerank-v1:0")
	if err != nil {
		t.Fatalf("bedrock RerankingModel: %v", err)
	}
	return rec.run(func() error {
		_, err := m.DoRerank(context.Background(), &provider.RerankOptions{Query: "q", Documents: []string{"a", "b"}, ProviderOptions: po})
		return err
	})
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
func optCohere(b string) provider.Provider {
	return cohere.New(cohere.Config{APIKey: optKeyName, BaseURL: b})
}
func optPerplexity(b string) provider.Provider {
	return perplexity.New(perplexity.Config{APIKey: optKeyName, BaseURL: b})
}
func optXAIResponses(b string) provider.Provider { return optXAI(b) }

func optReplyCartesia(r *http.Request, _ []byte) (int, string, string) {
	if strings.Contains(r.URL.Path, "token") {
		return 200, "application/json", `{"token":"w8-token"}`
	}
	return 0, "", ""
}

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
		{Type: (*klingai.ProviderOptions)(nil), Key: "klingai", Sink: optKind("video", "kling-v2.6-t2v", optKling),
			Alt: []optSink{optKind("video", "kling-v2.6-i2v", optKling, optVideoImage), optKind("video", "kling-v3.0-motion-control", optKling, optVideoImage, optVideoInput)},
			// motion control needs videoUrl, characterOrientation and mode together
			Prep: func(typed interface{}, field string) {
				o := typed.(*klingai.ProviderOptions)
				if field != "CharacterOrientation" {
					o.CharacterOrientation = optPtr("video")
				}
				if field != "Mode" {
					o.Mode = optPtr("std")
				}
			}},
		{Type: (*tencent.VideoModelOptions)(nil), Key: "tencent", Sink: optKind("video", "kling-video-v3", optTencent),
			Alt: []optSink{optKind("video", "kling-video-v3-omni", optTencent), optKind("video", "vod/Kling/3.0", optTencentVod), optKind("video", "vod/Kling/3.0", optTencentVod, optVideoImage)}},
		{Type: (*minimax.VideoModelOptions)(nil), Key: "minimax", Sink: optKind("video", "MiniMax-H3", optMiniMax),
			Alt: []optSink{optKind("video", "MiniMax-H3", optMiniMax, optVideoInput), optKind("video", "MiniMax-H3", optMiniMax, optVideoImage)}},
		{Type: (*topaz.VideoModelOptions)(nil), Key: "topaz", Sink: optKind("video", "proteus", optTopaz),
			Alt: []optSink{optKind("videostart", "starlight-precise-2.6", optTopaz, optVideoInput)},
			Prep: func(typed interface{}, field string) {
				if o := typed.(*topaz.VideoModelOptions); field != "Source" {
					o.Source = &topaz.VideoSource{Width: optPtr(1920), Height: optPtr(1080), Duration: optPtr(10.0), FrameRate: optPtr(30.0), FrameCount: optPtr(300)}
				}
			}},
		{Type: (*prodia.ProdiaVideoProviderOptions)(nil), Key: "prodia", Sink: optKind("video", "inference.wan2-2.txt2vid.v1", optProdia)},
		{Type: (*alibaba.AlibabaVideoModelOptions)(nil), Key: "alibaba", Sink: optKind("video", "wan2.6-t2v", optAlibaba),
			Alt: []optSink{optKind("video", "wan2.6-r2v", optAlibaba), optKind("video", "wan2.6-r2v", optAlibaba, optVideoInput), optKind("video", "wan2.6-i2v", optAlibaba, optVideoImage)}},
		{Type: (*xai.XAIVideoProviderOptions)(nil), Key: "xai", Sink: optKind("video", "grok-imagine-video", optXAI)},
		// image
		{Type: (*luma.ImageModelOptions)(nil), Key: "luma", Sink: optKind("image", "photon-1", optLuma)},
		{Type: (*prodia.ProdiaImageProviderOptions)(nil), Key: "prodia", Sink: optKind("image", "inference.flux-fast.schnell.txt2img.v2", optProdia)},
		{Type: (*minimax.MiniMaxImageModelOptions)(nil), Key: "minimax", Sink: optKind("image", "image-01", optMiniMax)},
		{Type: (*bytedance.ImageModelOptions)(nil), Key: "bytedance", Sink: optKind("image", "seedream-4-5-251128", optByteDance)},
		{Type: (*quiverai.QuiverAIImageModelOptions)(nil), Key: "quiverai", Sink: optKind("image", "arrow-1.1", optQuiver),
			Alt: []optSink{optKind("image", "arrow-1.1", optQuiver, optImageFile),
				// autoCrop is a vectorize option; generation warns it is unsupported
				optCompanion(optKind("image", "arrow-1.1", optQuiver, optImageFile), "quiverai", map[string]interface{}{"operation": "vectorize"})}},
		{Type: (*topaz.ImageModelOptions)(nil), Key: "topaz", Sink: optKind("image", "Standard V2", optTopaz),
			Alt: []optSink{optKind("image", "Standard V2", optTopaz, optImageFile)}},
		{Type: (*xai.XAIImageProviderOptions)(nil), Key: "xai", Sink: optKind("image", "grok-imagine-image", optXAI)},
		// language
		{Type: (*zai.LanguageModelChatOptions)(nil), Key: "zai", Sink: optKind("language", "glm-4.6", optZAI)},
		{Type: (*quiverai.QuiverAILanguageModelOptions)(nil), Key: "quiverai", Sink: optKind("language", "arrow-1.1", optQuiver)},
		{Type: (*xai.XAIResponsesProviderOptions)(nil), Key: "xai", Sink: optKind("language", "grok-4", optXAIResponses),
			Set: map[string]interface{}{"Store": optPtr(false)}},
		// speech and transcription
		{Type: (*hume.SpeechModelOptions)(nil), Key: "hume", Sink: optKind("speech", "octave", optHume)},
		{Type: (*lmnt.SpeechModelOptions)(nil), Key: "lmnt", Sink: optKind("speech", "blizzard", optLMNT)},
		{Type: (*elevenlabs.SpeechModelOptions)(nil), Key: "elevenlabs", Sink: optKind("speech", "eleven_multilingual_v2", optEleven),
			Alt: []optSink{optKind("speech", "music_v1", optEleven), optKind("speech", "eleven_text_to_sound_v2", optEleven)}},
		{Type: (*elevenlabs.TranscriptionModelOptions)(nil), Key: "elevenlabs", Sink: optKind("transcribe", "scribe_v1", optEleven),
			// the defaults are true: a false value is what reaches the wire
			Set: map[string]interface{}{"Diarize": optPtr(false), "TagAudioEvents": optPtr(false)}},
		{Type: (*cartesia.SpeechModelOptions)(nil), Key: "cartesia", Sink: optKind("speech", "sonic-2", optCartesia)},
		{Type: (*cartesia.TranscriptionModelOptions)(nil), Key: "cartesia", Sink: optKind("transcribe", "ink-whisper", optCartesia)},
		{Type: (*deepgram.SpeechModelOptions)(nil), Key: "deepgram", Sink: optKind("speech", "aura-2-helena-en", optDeepgram),
			// Flux speech (/v2/speak, Expressivity sent) and the Flux speech
			// stream (DoStreamSpeech) read the same options (round 110).
			Alt: []optSink{optKind("speech", "flux-haley-en", optDeepgram), optKind("speechstream", "flux-haley-en", optDeepgram)},
			Set: map[string]interface{}{"SampleRate": optPtr(24000)},
			// container and sampleRate only apply together with an encoding
			Prep: func(typed interface{}, field string) {
				if field != "Encoding" {
					typed.(*deepgram.SpeechModelOptions).Encoding = "linear16"
				}
			}},
		{Type: (*deepgram.TranscriptionModelOptions)(nil), Key: "deepgram", Sink: optKind("transcribe", "nova-3", optDeepgram)},
		{Type: (*fishaudio.SpeechModelOptions)(nil), Key: "fishAudio", Sink: optKind("speech", "s1", optFish),
			Alt: []optSink{optKind("speech", "s2-pro", optFish)}},
		{Type: (*fishaudio.TranscriptionModelOptions)(nil), Key: "fishAudio", Sink: optKind("transcribe", "default", optFish)},
		{Type: (*gladia.TranscriptionModelOptions)(nil), Key: "gladia", Sink: optKind("transcribe", "default", optGladia), Reply: optReplyGladia},
		{Type: (*revai.TranscriptionModelOptions)(nil), Key: "revai", Sink: optKind("transcribe", "machine", optRevAI)},
		{Type: (*xai.XAISpeechProviderOptions)(nil), Key: "xai", Sink: optKind("speech", "grok-tts", optXAI)},
		{Type: (*xai.XAITranscriptionProviderOptions)(nil), Key: "xai", Sink: optKind("transcribe", "grok-stt", optXAI)},

		// third batch: structs that were only on a named test
		{Type: (*cohere.EmbeddingOptions)(nil), Key: "cohere", Sink: optKind("embed", "embed-english-v3.0", optCohere)},
		{Type: (*bedrock.CohereEmbeddingOptions)(nil), Key: "bedrock", Sink: optBedrockEmbed("cohere.embed-english-v3")},
		{Type: (*perplexity.PerplexityEmbeddingModelOptions)(nil), Key: "perplexity", Sink: optKind("embed", "pplx-embed-v1-0.6b", optPerplexity)},
		{Type: (*fireworks.ThinkingOptions)(nil), Key: "fireworks", Sink: optKind("language", "accounts/fireworks/models/kimi-k2-thinking", optFireworks),
			Wrap: func(in interface{}) interface{} {
				return &fireworks.FireworksLanguageModelOptions{Thinking: in.(*fireworks.ThinkingOptions)}
			}},
		{Type: (*xai.XAIVideoStorageOptions)(nil), Key: "xai", Sink: optKind("video", "grok-imagine-video", optXAI),
			Wrap: func(in interface{}) interface{} {
				return &xai.XAIVideoProviderOptions{StorageOptions: in.(*xai.XAIVideoStorageOptions)}
			}},
		{Type: (*assemblyai.SpeakerOptions)(nil), Key: "assemblyai", Sink: optAssemblyAITranscribe, Reply: optReplyAssemblyAI,
			Wrap: func(in interface{}) interface{} {
				return &assemblyai.TranscriptionModelOptions{SpeakerOptions: in.(*assemblyai.SpeakerOptions)}
			}},
		{Type: (*assemblyai.LanguageDetectionOptions)(nil), Key: "assemblyai", Sink: optAssemblyAITranscribe, Reply: optReplyAssemblyAI,
			Wrap: func(in interface{}) interface{} {
				return &assemblyai.TranscriptionModelOptions{LanguageDetectionOptions: in.(*assemblyai.LanguageDetectionOptions)}
			}},
		{Type: (*assemblyai.TranscriptionModelOptions)(nil), Key: "assemblyai", Sink: optAssemblyAITranscribe, Reply: optReplyAssemblyAI},
		{Type: (*xai.XAIVideoPublicURLOptions)(nil), Key: "xai", Sink: optKind("video", "grok-imagine-video", optXAI),
			Wrap: func(in interface{}) interface{} {
				return &xai.XAIVideoProviderOptions{StorageOptions: &xai.XAIVideoStorageOptions{PublicURL: in}}
			}},
		{Type: (*elevenlabs.DialogueOptions)(nil), Key: "elevenlabs", Sink: optKind("speech", "eleven_v3", optEleven),
			Wrap: func(in interface{}) interface{} {
				return &elevenlabs.SpeechModelOptions{Dialogue: in.(*elevenlabs.DialogueOptions)}
			}},
		// Azure: image (MAI route), speech and transcription (Azure Speech route)
		{Type: (*azure.AzureImageModelOptions)(nil), Key: "azure", Sink: optKind("image", "mai-image-2.7", optAzure),
			Alt: []optSink{optKind("image", "gpt-image-1", optAzure)}},
		{Type: (*azure.AzureSpeechModelOptions)(nil), Key: "azure", Sink: optKind("speech", "mai-voice-2.1", optAzure)},
		{Type: (*azure.AzureSpeechModelSpeechOptions)(nil), Key: "azure", Sink: optKind("speech", "mai-voice-2.1", optAzure),
			Wrap: func(in interface{}) interface{} {
				return &azure.AzureSpeechModelOptions{AzureSpeechModelSpeechOptions: *in.(*azure.AzureSpeechModelSpeechOptions)}
			}},
		{Type: (*azure.AzureTranscriptionModelOptions)(nil), Key: "azure", Sink: optKind("transcribe", "mai-transcribe-2", optAzure),
			// language is an OpenAI-route option (the MAI realtime route is a websocket)
			Alt: []optSink{optKind("transcribe", "whisper-1", optAzure)}},
		{Type: (*azure.AzureSpeechTranscriptionOptions)(nil), Key: "azure", Sink: optKind("transcribe", "mai-transcribe-2", optAzure),
			Wrap: func(in interface{}) interface{} {
				return &azure.AzureTranscriptionModelOptions{AzureSpeechTranscriptionOptions: *in.(*azure.AzureSpeechTranscriptionOptions)}
			}},
		{Type: (*azure.AzureDiarizationOptions)(nil), Key: "azure", Sink: optKind("transcribe", "mai-transcribe-2", optAzure),
			Wrap: func(in interface{}) interface{} {
				return &azure.AzureTranscriptionModelOptions{AzureSpeechTranscriptionOptions: azure.AzureSpeechTranscriptionOptions{Diarization: in.(*azure.AzureDiarizationOptions)}}
			}},
		{Type: (*azure.AzurePhraseListOptions)(nil), Key: "azure", Sink: optKind("transcribe", "mai-transcribe-2", optAzure),
			Wrap: func(in interface{}) interface{} {
				return &azure.AzureTranscriptionModelOptions{AzureSpeechTranscriptionOptions: azure.AzureSpeechTranscriptionOptions{PhraseList: in.(*azure.AzurePhraseListOptions)}}
			}},
		// Bedrock: language, image and reranking read these under "bedrock"
		{Type: (*bedrock.ModelOptions)(nil), Key: "bedrock", Sink: optKind("language", "amazon.nova-pro-v1:0", optBedrock),
			Alt: []optSink{optKind("language", "anthropic.claude-sonnet-4-5-20250929-v1:0", optBedrock), optKind("language", "anthropic.claude-sonnet-4-5-20250929-v1:0", optBedrock, optJSONFormat, optTool)}},
		{Type: (*bedrock.ImageModelOptions)(nil), Key: "bedrock", Sink: optKind("image", "amazon.nova-canvas-v1:0", optBedrock),
			Alt: []optSink{optKind("image", "amazon.nova-canvas-v1:0", optBedrock, optImageData)}},
		{Type: (*bedrock.RerankingOptions)(nil), Key: "bedrock", Sink: optBedrockRerank},
		{Type: (*bytedance.ProviderOptions)(nil), Key: "bytedance", Sink: optKind("video", "dreamina-seedance-2-0-260128", optByteDance),
			Alt: []optSink{optKind("video", "dreamina-seedance-2-0-260128", optByteDance, optVideoImage)}},
		// streaming transcription and speech: options travel in the websocket handshake
		{Type: (*cartesia.StreamingOptions)(nil), Key: "cartesia", Sink: optKind("transcribestream", "ink-2", optCartesia), Reply: optReplyCartesia,
			// the default is true: false is what reaches the wire
			Set: map[string]interface{}{"TurnDetection": optPtr(false)},
			Wrap: func(in interface{}) interface{} {
				return &cartesia.TranscriptionModelOptions{Streaming: in.(*cartesia.StreamingOptions)}
			}},
		{Type: (*deepgram.StreamingOptions)(nil), Key: "deepgram", Sink: optKind("transcribestream", "nova-3", optDeepgram),
			// Flux streaming (/v2/listen) sends EotThreshold, EagerEotThreshold,
			// EotTimeoutMs and LanguageHints (flux-general-multi) (round 110)
			Alt: []optSink{optKind("transcribestream", "flux-general-multi", optDeepgram)},
			Wrap: func(in interface{}) interface{} {
				return &deepgram.TranscriptionModelOptions{Streaming: in.(*deepgram.StreamingOptions)}
			}},
		{Type: (*assemblyai.StreamingOptions)(nil), Key: "assemblyai", Sink: optKind("transcribestream", "assemblyai-stt-3-7-realtime", optAssemblyAIStream),
			Wrap: func(in interface{}) interface{} {
				return &assemblyai.TranscriptionModelOptions{Streaming: in.(*assemblyai.StreamingOptions)}
			}},
		{Type: (*elevenlabs.StreamingOptions)(nil), Key: "elevenlabs", Sink: optKind("transcribestream", "scribe_v2_realtime", optEleven),
			Wrap: func(in interface{}) interface{} {
				return &elevenlabs.TranscriptionModelOptions{Streaming: in.(*elevenlabs.StreamingOptions)}
			}},
		{Type: (*xai.XAIStreamingTranscriptionOptions)(nil), Key: "xai", Sink: optKind("transcribestream", "grok-stt", optXAI),
			Wrap: func(in interface{}) interface{} {
				return &xai.XAITranscriptionProviderOptions{Streaming: in.(*xai.XAIStreamingTranscriptionOptions)}
			}},
		{Type: (*elevenlabs.StreamingSpeechOptions)(nil), Key: "elevenlabs", Sink: optKind("speechstream", "eleven_multilingual_v2", optEleven),
			Wrap: func(in interface{}) interface{} {
				return &elevenlabs.SpeechModelOptions{Streaming: in.(*elevenlabs.StreamingSpeechOptions)}
			}},
		// decision models
		{Type: (*openai.DecisionModelOptions)(nil), Key: "openai", Sink: optKind("decision", "gpt-5.4", optOpenAI)},
		{Type: (*parallel.DecisionModelOptions)(nil), Key: "parallel", Sink: optKind("decision", "fast", optParallel)},
		{Type: (*perplexity.DecisionModelOptions)(nil), Key: "perplexity", Sink: optKind("decision", "pplx-decider-v1.3", optPerplexity)},
		{Type: (*liquid.DecisionModelOptions)(nil), Key: "liquid", Sink: optKind("decision", "d1.2", optLiquid)},
		{Type: (*subquadratic.DecisionModelOptions)(nil), Key: "subquadratic", Sink: optKind("decision", "subq-snap-1.2", optSubquadratic)},
		{Type: (*scaledown.ExtractionModelOptions)(nil), Key: "scaledown", Sink: optKind("extract", "extract-1", optScaleDown)},
		{Type: (*prodia.ProdiaLanguageProviderOptions)(nil), Key: "prodia", Sink: optKind("language", "inference.nano-banana.img2img.v2", optProdia)},
		{Type: (*assemblyai.SpeechModelOptions)(nil), Key: "assemblyai", Sink: optKind("speech", "default", optAssemblyAI)},
		{Type: (*googlevertex.GoogleVertexVideoModelOptions)(nil), Key: "vertex", Sink: optKind("video", "veo-3.0-generate-001", optVertex)},
		{Type: (*anthropic.ToolOptions)(nil), Key: "anthropic", Sink: optAnthropicToolOptions},
		// structs without json tags: the provider reads the typed value by type
		{Type: (*google.GoogleEmbeddingProviderOptions)(nil), Key: "google", Sink: optKind("embed", "gemini-embedding-001", optGoogle),
			// Parts is a Go-only convenience (TS has only content); for one value it is
			// the same wire as a one-entry content, so its map form is that content
			MapForm: func(typed interface{}) map[string]interface{} {
				m := optCamelMap(typed)
				if parts, ok := m["parts"]; ok {
					delete(m, "parts")
					if _, has := m["content"]; !has {
						m["content"] = [][]google.EmbeddingPart{parts.([]google.EmbeddingPart)}
					}
				}
				return m
			},
			// the filler cannot build an EmbeddingPart interface value; one entry per value
			Set: map[string]interface{}{"Parts": []google.EmbeddingPart{google.TextEmbeddingPart{Text: "w8 part"}},
				"Content": [][]google.EmbeddingPart{{google.TextEmbeddingPart{Text: "w8 content"}}}}},
		{Type: (*google.GoogleInteractionsProviderOptions)(nil), Key: "google", Sink: optGoogleInteractions(false), MapForm: optCamelMap,
			Alt: []optSink{optGoogleInteractions(true)},
			// TS zod shapes: a typed value skips that validation, so the filler's arbitrary entries are not valid input
			Set: map[string]interface{}{"ResponseFormat": []map[string]interface{}{{"type": "text", "mimeType": "text/plain"}}, "Environment": "w8-env"}},
		{Type: (*googlevertex.VertexEmbeddingProviderOptions)(nil), Key: "vertex", Sink: optKind("embed", "text-embedding-005", optVertex), MapForm: optCamelMap},
		// second batch
		{Type: (*openresponses.OpenResponsesProviderOptions)(nil), Key: "openresponses", Sink: optKind("language", "m", optOpenResponses),
			Alt: []optSink{optKind("language", "m", optOpenResponses, optJSONFormat, optTool)},
			Set: map[string]interface{}{"StrictJSONSchema": optPtr(false)}},
		{Type: (*fireworks.FireworksLanguageModelOptions)(nil), Key: "fireworks", Sink: optKind("language", "accounts/fireworks/models/kimi-k2-thinking", optFireworks)},
		{Type: (*google.GoogleVideoModelOptions)(nil), Key: "google", Sink: optKind("video", "veo-3.0-generate-001", optGoogle)},
		{Type: (*google.GoogleSpeechModelOptions)(nil), Key: "google", Sink: optKind("speech", "gemini-2.5-flash-preview-tts", optGoogle)},
		{Type: (*openai.OpenAIImageModelOptions)(nil), Key: "openai", Sink: optKind("image", "gpt-image-1", optOpenAI),
			Alt: []optSink{optKind("image", "gpt-image-1", optOpenAI, optImageFile), optKind("image", "gpt-image-1", optOpenAI, optImageData)},
			// markup is a URL or data URL; a data URL needs no download
			Set: map[string]interface{}{"Markup": "data:image/png;base64,iVBORw0KGgo="}},
		{Type: (*anthropic.ModelOptions)(nil), Key: "anthropic", Sink: optKind("language", "claude-sonnet-4-5", optAnthropic),
			Alt: []optSink{optKind("language", "claude-sonnet-4-5", optAnthropic, optTool), optKind("languagestream", "claude-sonnet-4-5", optAnthropic, optTool), optKind("language", "claude-sonnet-4-5", optAnthropic, optHistory)},
			// the filler cannot build a ContextManagementEdit interface value
			Set: map[string]interface{}{"ContextManagement": &anthropic.ContextManagement{Edits: []anthropic.ContextManagementEdit{&anthropic.ClearToolUsesEdit{}}},
				// the defaults are true: false is what reaches the wire
				"SendReasoning": optPtr(false), "ToolStreaming": optPtr(false)}},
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

// optKind builds a sink for one model kind. mods adjust the call options
// (a *provider.VideoModelV3CallOptions, *provider.ImageGenerateOptions, ...)
// before the call, to reach a field that needs an input file or a mode.
func optKind(kind, model string, np optNewProvider, mods ...func(call interface{})) optSink {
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
				call := &provider.GenerateOptions{Prompt: types.Prompt{Text: "w8 prompt"}, ProviderOptions: po}
				for _, mod := range mods {
					mod(call)
				}
				_, err := m.DoGenerate(ctx, call)
				return err
			})
		case "languagestream":
			m, err := p.LanguageModel(model)
			fatal(err)
			return rec.run(func() error {
				call := &provider.GenerateOptions{Prompt: types.Prompt{Text: "w8 prompt"}, ProviderOptions: po}
				for _, mod := range mods {
					mod(call)
				}
				st, err := m.DoStream(ctx, call)
				if st != nil {
					_ = st.Close()
				}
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
				call := &provider.ImageGenerateOptions{Prompt: "w8 prompt", ProviderOptions: po}
				for _, mod := range mods {
					mod(call)
				}
				_, err := m.DoGenerate(ctx, call)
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
				call := &provider.VideoModelV3CallOptions{Prompt: "w8 prompt", PromptSet: true, N: 1, ProviderOptions: po}
				for _, mod := range mods {
					mod(call)
				}
				_, err := m.DoGenerate(ctx, call)
				return err
			})
		case "videostart":
			vp, ok := p.(optVideoProvider)
			if !ok {
				t.Fatalf("provider %T has no VideoModel", p)
			}
			m, err := vp.VideoModel(model)
			fatal(err)
			st, ok := m.(provider.VideoModelStarter)
			if !ok {
				t.Fatalf("video model %T has no DoStart", m)
			}
			return rec.run(func() error {
				call := &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: provider.VideoModelV3CallOptions{Prompt: "w8 prompt", PromptSet: true, N: 1, ProviderOptions: po}}
				for _, mod := range mods {
					mod(&call.VideoModelV3CallOptions)
				}
				_, err := st.DoStart(ctx, call)
				return err
			})
		case "speech":
			m, err := p.SpeechModel(model)
			fatal(err)
			return rec.run(func() error {
				call := &provider.SpeechGenerateOptions{Text: "w8 text", Voice: "w8voice", ProviderOptions: po}
				for _, mod := range mods {
					mod(call)
				}
				_, err := m.DoGenerate(ctx, call)
				return err
			})
		case "decision":
			dp, ok := p.(interface {
				DecisionModel(modelID string) (provider.DecisionModel, error)
			})
			if !ok {
				t.Fatalf("provider %T has no DecisionModel", p)
			}
			m, err := dp.DecisionModel(model)
			fatal(err)
			return rec.run(func() error {
				_, err := m.DoDecide(ctx, provider.DecisionCallOptions{
					State:           []provider.DecisionStatePart{provider.DecisionTextPart("w8 state")},
					Questions:       map[string]provider.DecisionQuestion{"q": {Type: "boolean", Instructions: "w8?"}},
					QuestionOrder:   []string{"q"},
					ProviderOptions: po,
				})
				return err
			})
		case "extract":
			ep, ok := p.(provider.ExtractionModelProvider)
			if !ok {
				t.Fatalf("provider %T has no ExtractionModel", p)
			}
			m, err := ep.ExtractionModel(model)
			fatal(err)
			return rec.run(func() error {
				_, err := m.DoExtract(ctx, provider.ExtractionCallOptions{
					State:           []provider.DecisionStatePart{provider.DecisionTextPart("w8 state")},
					Fields:          map[string]provider.ExtractionField{"f": {Type: "text"}},
					FieldOrder:      []string{"f"},
					ProviderOptions: po,
				})
				return err
			})
		case "speechstream":
			m, err := p.SpeechModel(model)
			fatal(err)
			st, ok := m.(provider.SpeechStreamer)
			if !ok {
				t.Fatalf("speech model %T has no DoStreamSpeech", m)
			}
			return rec.run(func() error {
				res, err := st.DoStreamSpeech(ctx, &provider.SpeechStreamOptions{
					Text:            &optTextStream{parts: []string{"w8 text"}},
					Voice:           "w8voice",
					ProviderOptions: po,
				})
				if err != nil {
					return err
				}
				defer func() { _ = res.Stream.Close() }()
				for {
					if _, err := res.Stream.Next(); err != nil {
						if err == io.EOF {
							return res.Stream.Err()
						}
						return err
					}
				}
			})
		case "transcribestream":
			// the streaming options go in the websocket handshake URL, which the
			// recording server records and refuses
			m, err := p.TranscriptionModel(model)
			fatal(err)
			st, ok := m.(provider.TranscriptionStreamer)
			if !ok {
				t.Fatalf("transcription model %T has no DoStream", m)
			}
			return rec.run(func() error {
				rate := 16000
				call := &provider.TranscriptionStreamOptions{
					Audio:            &optAudioStream{chunks: [][]byte{[]byte("w8-audio")}},
					InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate},
					ProviderOptions:  po,
				}
				res, err := st.DoStream(ctx, call)
				if err != nil {
					return err
				}
				defer func() { _ = res.Stream.Close() }()
				for {
					if _, err := res.Stream.Next(); err != nil {
						if err == io.EOF {
							return res.Stream.Err()
						}
						return err
					}
				}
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

// optPruneNulls drops null members and null elements, the absent form of nil.
func optPruneNulls(v interface{}) map[string]interface{} {
	out, _ := optPrune(v).(map[string]interface{})
	if out == nil {
		out = map[string]interface{}{}
	}
	return out
}

func optPrune(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		m := map[string]interface{}{}
		for k, e := range x {
			if e != nil {
				m[k] = optPrune(e)
			}
		}
		return m
	case []interface{}:
		var l []interface{}
		for _, e := range x {
			if e != nil {
				l = append(l, optPrune(e))
			}
		}
		if l == nil {
			l = []interface{}{}
		}
		return l
	}
	return v
}

// optEachNestedNil sets, one at a time, every pointer, map, slice or
// interface member below the direct fields of the root struct (and every
// pointer value of a map) to its typed nil, calls fn, and
// restores it. root is a pointer to a struct.
func optEachNestedNil(root reflect.Value, fn func(desc string)) {
	var walk func(v reflect.Value, path string, depth int)
	nilable := func(k reflect.Kind) bool {
		return k == reflect.Pointer || k == reflect.Map || k == reflect.Slice || k == reflect.Interface
	}
	walk = func(v reflect.Value, path string, depth int) {
		switch v.Kind() {
		case reflect.Pointer, reflect.Interface:
			if !v.IsNil() {
				walk(v.Elem(), path, depth)
			}
		case reflect.Struct:
			if v.CanAddr() && v.Addr().Type().Implements(reflect.TypeOf((*json.Marshaler)(nil)).Elem()) {
				return // custom encoding: the member set is the type's own
			}
			for i := 0; i < v.NumField(); i++ {
				f := v.Field(i)
				if !f.CanSet() || v.Type().Field(i).Tag.Get("json") == "-" {
					continue
				}
				fp := path + "." + v.Type().Field(i).Name
				if depth >= 1 && nilable(f.Kind()) && !f.IsNil() {
					old := reflect.New(f.Type()).Elem()
					old.Set(f)
					f.Set(reflect.Zero(f.Type()))
					fn(fp)
					f.Set(old)
				}
				walk(f, fp, depth+1)
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				e := v.Index(i)
				// A nil list element is a null element, not an absent member:
				// providers may reject it, so only walk into the elements.
				walk(e, fmt.Sprintf("%s[%d]", path, i), depth+1)
			}
		case reflect.Map:
			for _, k := range v.MapKeys() {
				e := v.MapIndex(k)
				if e.Kind() == reflect.Pointer && !e.IsNil() {
					v.SetMapIndex(k, reflect.Zero(e.Type()))
					fn(fmt.Sprintf("%s[%v]", path, k))
					v.SetMapIndex(k, e)
				}
				walk(e, fmt.Sprintf("%s[%v]", path, k), depth+1)
			}
		}
	}
	walk(root, "", 0)
}

// optNilShapes are option structs written the way a caller may write them:
// no omitempty, nil pointers, maps and nested pointers. A typed nil member is
// an absent option (classes L21 / L27), so each request must equal the one for
// the map form without that member.
type optNilInner struct {
	BYOK    map[string]*int `json:"byok"`
	Missing *int            `json:"missing"`
}

type optNilGateway struct {
	Only              []string     `json:"only"`
	ZeroDataRetention *bool        `json:"zeroDataRetention"`
	Order             []string     `json:"order"`
	ProviderTimeouts  *optNilInner `json:"providerTimeouts"`
}

type optNilBedrock struct {
	Dimensions *int  `json:"dimensions"`
	Normalize  *bool `json:"normalize"`
}

// TestOptionStructsNestedTypedNil is the harness for typed nil members that
// have no omitempty and sit inside nested structs, maps and slices, through a
// provider that forwards options verbatim (gateway) and one that validates
// them (bedrock).
func TestOptionStructsNestedTypedNil(t *testing.T) {
	ten := 10
	yes := true
	cases := []struct {
		name  string
		sink  optSink
		key   string
		typed interface{}
		mapp  map[string]interface{}
	}{
		{"gateway all nil", optGatewayLanguage, "gateway", &optNilGateway{}, map[string]interface{}{}},
		{"gateway nil nested pointer", optGatewayLanguage, "gateway",
			&optNilGateway{ZeroDataRetention: &yes, ProviderTimeouts: &optNilInner{BYOK: map[string]*int{"a": &ten, "b": nil}}},
			map[string]interface{}{"zeroDataRetention": true, "providerTimeouts": map[string]interface{}{"byok": map[string]interface{}{"a": float64(10)}}}},
		{"gateway nil map value only", optGatewayLanguage, "gateway",
			&optNilGateway{ProviderTimeouts: &optNilInner{BYOK: map[string]*int{"b": nil}}},
			map[string]interface{}{"providerTimeouts": map[string]interface{}{"byok": map[string]interface{}{}}}},
		{"bedrock nil members", optBedrockEmbed("amazon.titan-embed-text-v2:0"), "bedrock", &optNilBedrock{}, map[string]interface{}{}},
		{"bedrock one nil member", optBedrockEmbed("amazon.titan-embed-text-v2:0"), "bedrock", &optNilBedrock{Normalize: &yes}, map[string]interface{}{"normalize": true}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := newOptRecorder(t, nil)
			got := c.sink(t, rec, map[string]interface{}{c.key: c.typed})
			want := c.sink(t, rec, map[string]interface{}{c.key: c.mapp})
			if got != want {
				t.Errorf("%s: typed nil members must be absent, not null.\n  typed: %s\n  map:   %s\nreproduce: go test ./pkg/providers -run 'TestOptionStructsNestedTypedNil/%s' -v", c.name, got, want, strings.ReplaceAll(c.name, " ", "_"))
			}
		})
	}
}

// optAudioStream is a finite provider.AudioStream.
type optAudioStream struct {
	chunks [][]byte
}

func (s *optAudioStream) Next(context.Context) ([]byte, error) {
	if len(s.chunks) == 0 {
		return nil, io.EOF
	}
	c := s.chunks[0]
	s.chunks = s.chunks[1:]
	return c, nil
}

func (s *optAudioStream) Cancel(error) {}

// optTextStream is a finite provider.SpeechTextStream.
type optTextStream struct {
	parts []string
}

func (s *optTextStream) Next(context.Context) (*provider.SpeechStreamTextPart, error) {
	if len(s.parts) == 0 {
		return nil, io.EOF
	}
	p := s.parts[0]
	s.parts = s.parts[1:]
	return &provider.SpeechStreamTextPart{Text: p}, nil
}

func (s *optTextStream) Cancel(error) {}

// optVideoImage gives a video call an input image (image-to-video).
func optVideoImage(call interface{}) {
	call.(*provider.VideoModelV3CallOptions).Image = &provider.VideoModelV3File{Type: "url", URL: "https://example.invalid/i.png"}
}

// optVideoInput gives a video call an input video (video-to-video, motion control).
func optVideoInput(call interface{}) {
	call.(*provider.VideoModelV3CallOptions).InputReferences = []provider.VideoModelV3File{{Type: "url", URL: "https://example.invalid/v.mp4", MediaType: "video/mp4"}}
}

// optImageFile gives an image call an input image (edit / upscale).
func optImageFile(call interface{}) {
	call.(*provider.ImageGenerateOptions).Files = []provider.ImageFile{{Type: "url", URL: "https://example.invalid/i.png", MediaType: "image/png"}}
}

// optJSONFormat asks a language call for a JSON schema response.
func optJSONFormat(call interface{}) {
	call.(*provider.GenerateOptions).ResponseFormat = &provider.ResponseFormat{Type: "json", Schema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "string"}}}}
}

// optTool gives a language call one function tool.
func optTool(call interface{}) {
	call.(*provider.GenerateOptions).Tools = []types.Tool{{Name: "w8tool", Description: "w8", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "string"}}}}}
}

// optCompanion wraps a sink so the option value under key is sent in its JSON
// form with extra members added: a field that only applies together with
// another one is reached without that member being a field of the struct.
func optCompanion(sink optSink, key string, extra map[string]interface{}) optSink {
	return func(t *testing.T, rec *optRecorder, po map[string]interface{}) string {
		m := map[string]interface{}{}
		if v, ok := po[key]; ok && v != nil {
			if b, err := json.Marshal(v); err == nil {
				var decoded map[string]interface{}
				if json.Unmarshal(b, &decoded) == nil && decoded != nil {
					m = decoded
				}
			}
		}
		for k, v := range extra {
			m[k] = v
		}
		return sink(t, rec, map[string]interface{}{key: m})
	}
}

// optHistory gives a language call a conversation with assistant reasoning
// and a system message after the first turn.
func optHistory(call interface{}) {
	call.(*provider.GenerateOptions).Prompt = types.Prompt{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "one"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.ReasoningContent{Text: "think", Signature: "sig"}, types.TextContent{Text: "two"}}},
		{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "mid"}}},
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "three"}}},
	}}
	call.(*provider.GenerateOptions).AllowSystemMessages = true
}

// optImageData gives an image call an inline input image (no download).
func optImageData(call interface{}) {
	call.(*provider.ImageGenerateOptions).Files = []provider.ImageFile{{Type: "file", Data: []byte("\x89PNG\r\n\x1a\n"), MediaType: "image/png"}}
}

// TestOptionStructsW8Findings pins the round-108 fixes of cr-th-W8.md.
// W8-1: a nil map element of a Go-literal []map option list is JSON null and
// is rejected like the JSON form (TS z.array(z.record(...)) /
// z.array(z.object(...)) reject a null element). W8-3: a typed
// GoogleInteractionsProviderOptions gets the zod shape checks of
// responseFormat and environment that its map form gets.
func TestOptionStructsW8Findings(t *testing.T) {
	type pair struct {
		name      string
		sink      optSink
		key       string
		literal   map[string]interface{}
		jsonForm  string
		wantError string
	}
	pairs := []pair{
		{"topaz additionalFilters nil element", optKind("video", "proteus", optTopaz), "topaz",
			map[string]interface{}{"additionalFilters": []map[string]interface{}{nil, {"model": "prob-4"}}},
			`{"additionalFilters":[null,{"model":"prob-4"}]}`, "invalid topaz provider options"},
		{"revai customVocabularies nil element", optKind("transcribe", "machine", optRevAI), "revai",
			map[string]interface{}{"custom_vocabularies": []map[string]interface{}{nil}},
			`{"custom_vocabularies":[null]}`, "invalid revai provider options"},
	}
	for _, p := range pairs {
		t.Run(p.name, func(t *testing.T) {
			var decoded map[string]interface{}
			if err := json.Unmarshal([]byte(p.jsonForm), &decoded); err != nil {
				t.Fatal(err)
			}
			rec := newOptRecorder(t, nil)
			lit := optSafely(t, p.name, func() string { return p.sink(t, rec, map[string]interface{}{p.key: p.literal}) })
			js := optSafely(t, p.name, func() string { return p.sink(t, rec, map[string]interface{}{p.key: decoded}) })
			if lit != js {
				t.Errorf("Go literal and JSON form differ:\n  literal: %s\n  json:    %s", lit, js)
			}
			if !strings.Contains(lit, p.wantError) || strings.Contains(lit, "POST ") {
				t.Errorf("want a validation error %q and no request, got:\n%s", p.wantError, lit)
			}
		})
	}

	// W8-3: invalid responseFormat / environment, typed vs map form.
	invalid := []struct {
		name  string
		typed google.GoogleInteractionsProviderOptions
		m     map[string]interface{}
	}{
		{"responseFormat unknown type",
			google.GoogleInteractionsProviderOptions{ResponseFormat: []map[string]interface{}{{"type": "w8-bogus"}}},
			map[string]interface{}{"responseFormat": []interface{}{map[string]interface{}{"type": "w8-bogus"}}}},
		{"responseFormat nil entry",
			google.GoogleInteractionsProviderOptions{ResponseFormat: []map[string]interface{}{nil}},
			map[string]interface{}{"responseFormat": []interface{}{nil}}},
		{"responseFormat bad aspectRatio",
			google.GoogleInteractionsProviderOptions{ResponseFormat: []map[string]interface{}{{"type": "image", "aspectRatio": "7:7"}}},
			map[string]interface{}{"responseFormat": []interface{}{map[string]interface{}{"type": "image", "aspectRatio": "7:7"}}}},
		{"environment number",
			google.GoogleInteractionsProviderOptions{Environment: 42},
			map[string]interface{}{"environment": 42}},
		{"environment object without remote type",
			google.GoogleInteractionsProviderOptions{Environment: map[string]interface{}{"type": "local"}},
			map[string]interface{}{"environment": map[string]interface{}{"type": "local"}}},
	}
	sink := optGoogleInteractions(false)
	for _, c := range invalid {
		t.Run("google interactions "+c.name, func(t *testing.T) {
			rec := newOptRecorder(t, nil)
			typed := optSafely(t, c.name, func() string { return sink(t, rec, map[string]interface{}{"google": c.typed}) })
			ptr := optSafely(t, c.name, func() string { return sink(t, rec, map[string]interface{}{"google": &c.typed}) })
			mapped := optSafely(t, c.name, func() string { return sink(t, rec, map[string]interface{}{"google": c.m}) })
			if !strings.Contains(mapped, "ERR invalid google provider options") || strings.Contains(mapped, "POST ") {
				t.Fatalf("map form: want a validation error and no request, got:\n%s", mapped)
			}
			if typed != mapped || ptr != mapped {
				t.Errorf("typed form differs from the map form:\n  typed: %s\n  ptr:   %s\n  map:   %s", typed, ptr, mapped)
			}
		})
	}
	// Valid TS-shaped values still reach the wire the same way typed and map.
	rec := newOptRecorder(t, nil)
	typed := sink(t, rec, map[string]interface{}{"google": google.GoogleInteractionsProviderOptions{
		ResponseFormat: []map[string]interface{}{{"type": "text", "mimeType": "text/plain"}},
		Environment:    map[string]interface{}{"type": "remote", "sources": []map[string]interface{}{}},
	}})
	mapped := sink(t, rec, map[string]interface{}{"google": map[string]interface{}{
		"responseFormat": []interface{}{map[string]interface{}{"type": "text", "mimeType": "text/plain"}},
		"environment":    map[string]interface{}{"type": "remote", "sources": []interface{}{}},
	}})
	if typed != mapped || !strings.Contains(typed, "POST ") {
		t.Errorf("valid values: typed and map differ or no request:\n  typed: %s\n  map:   %s", typed, mapped)
	}
}
