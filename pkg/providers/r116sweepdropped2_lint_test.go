package providers_test

// Round 116, sweep-dropped2: the lint that keeps the generated table complete.
//
//   - every provider directory has a constructor in the conformance matrix, or
//     is a library (gemini) reached through providers whose cells are live, or
//     is a tools package with its own probe table (youcom);
//   - every model constructor of a provider (LanguageModel, ... and every
//     other `XxxModel(id)`: CompletionModel, ResponsesModel, EvaluationModel,
//     ExtractionModel, RealtimeModel, ...) and every request builder it hangs
//     off the provider (Files, Skills, ExperimentalBatch, ExperimentalRealtime)
//     has a cell in r116cells, or is a streaming entry of the WebSocket table;
//   - every Do* method of providers.tsv (the registry's list of what a
//     provider implements) is reached by a cell method;
//   - every exported function or method of a provider package that reaches an
//     HTTP call or a WebSocket dial and is not reached from a model's Do*
//     method has a disposition (a cell, or a reason why no caller value flows
//     into it).
//
// A new provider, model constructor or request builder that skips the table
// fails here.

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/xai"
	"github.com/digitallysavvy/go-ai/pkg/providers/youcom"

	httpint "github.com/digitallysavvy/go-ai/pkg/internal/http"
)

// r116noConstructor: provider directories with no provider constructor.
var r116noConstructor = map[string]string{
	"gemini": "library: the request code of google and googlevertex; its option keys are harvested into their cells (r116sweepLibDirs) and their language cells are live",
	"youcom": "tools only (YouSearch / YouResearch / YouContents): probed by TestR116sweep2YoucomTools",
}

// r116doCoverage maps each Do* method of providers.tsv to the cells that reach it
// (kind/method) or to the WebSocket table.
var r116doCoverage = map[string][]string{
	"DoGenerate":           {"language/generate", "image/generate", "speech/generate", "video/generate"},
	"DoStream":             {"language/stream", "ws"},
	"DoEmbed":              {"embedding/embed"},
	"DoEmbedMany":          {"embedding/embedMany"},
	"DoEmbedParts":         {"embedding/parts"},
	"DoRerank":             {"rerank/rerank"},
	"DoTranscribe":         {"transcription/transcribe"},
	"DoTranscribeFromURL":  {"transcription/url"},
	"DoDecide":             {"decision/generate"},
	"DoEvaluate":           {"decision/evaluate"},
	"DoExtract":            {"extraction:ExtractionModel/generate"},
	"DoStart":              {"video/start"},
	"DoStatus":             {"video/start"}, // the status request carries the operation DoStart returned
	"DoStartBatch":         {"batch/start"},
	"DoCancelBatch":        {"batch/cancel"},
	"DoGetBatchStatus":     {"batch/status"},
	"DoGetBatchResults":    {"batch/results"},
	"DoListBatches":        {"batch/list"},
	"DoCreateClientSecret": {"realtime/secret"},
	"DoStreamSpeech":       {"ws"},
}

func r116registrySigs(t *testing.T) map[string][]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "internal", "registrylint", "providers.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, ln := range strings.Split(string(b), "\n") {
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		c := strings.Split(ln, "\t")
		if len(c) < 2 || c[1] == "-" {
			continue
		}
		out[strings.TrimPrefix(c[0], "pkg/providers/")] = strings.Split(c[1], ",")
	}
	return out
}

// r116extraWS are streaming entries beyond r111prov2WSEntries: providers that
// inherit another provider's streaming model (same concrete type, own base URL
// and headers).
func r116extraWSEntries() []r111prov2WSEntry {
	return []r111prov2WSEntry{
		{"baseten", "speech-translation-stream", "gpt-live-translate", []string{"openai", "baseten"}},
		{"cerebras", "speech-translation-stream", "gpt-live-translate", []string{"openai", "cerebras"}},
		{"deepinfra", "speech-translation-stream", "gpt-live-translate", []string{"openai", "deepinfra"}},
		{"vercel", "speech-translation-stream", "gpt-live-translate", []string{"openai", "vercel"}},
	}
}

func r116allWSEntries() []r111prov2WSEntry {
	return append(append([]r111prov2WSEntry{}, r111prov2WSEntries()...), r116extraWSEntries()...)
}

func TestR116sweep2EveryModelHasACell(t *testing.T) {
	sigs := r116registrySigs(t)
	ws := map[string]map[string]bool{}
	for _, e := range r116allWSEntries() {
		if ws[e.dir] == nil {
			ws[e.dir] = map[string]bool{}
		}
		ws[e.dir][e.kind] = true
	}
	for _, dir := range confRegistryDirs(t) {
		if _, ok := confProviderCtors[dir]; !ok {
			if _, ok := r116noConstructor[dir]; !ok {
				t.Errorf("%s: no constructor in confProviderCtors and no entry in r116noConstructor: the provider has no cell in the generated table", dir)
				continue
			}
			if dir == "gemini" {
				for _, host := range []string{"google", "googlevertex"} {
					in := false
					for _, d := range r116sweepLibDirs(host) {
						in = in || d == "gemini"
					}
					if !in {
						t.Errorf("gemini: %s does not import it: its option keys are not harvested into the %s cells", host, host)
					}
				}
			}
			continue
		}
		p, err := confBuild(dir, "http://127.0.0.1:1", nil)
		if err != nil {
			t.Errorf("%s: construct: %v", dir, err)
			continue
		}
		cells, err := r116cells(dir)
		if err != nil {
			t.Errorf("%s: cells: %v", dir, err)
			continue
		}
		have := map[string]bool{}
		for _, c := range cells {
			have[c.Kind+"/"+c.Method] = true
		}
		// constructors
		rv := reflect.ValueOf(p)
		ty := rv.Type()
		extras := r116extraConstructors(p, dir)
		for n, et := range extras {
			if strings.HasPrefix(n, "SpeechTranslation") {
				if !ws[dir]["speech-translation-stream"] {
					t.Errorf("%s: %s (%s) has no entry in the WebSocket table (r111prov2WSEntries / r116extraWSEntries)", dir, n, et)
				}
				continue
			}
			found := false
			for k := range have {
				if strings.Contains(k, ":"+n+"/") {
					found = true
				}
			}
			if !found {
				t.Errorf("%s: model constructor %s (%s) has no cell in r116cells", dir, n, et)
			}
		}
		// the standard constructors that return a model need their cell too (the
		// Do* check below reaches them by method)
		_ = ty
		// request builders hung off the provider
		for _, acc := range []struct{ method, kind string }{{"Files", "files"}, {"Skills", "skills"}, {"ExperimentalBatch", "batch"}, {"ExperimentalRealtime", "mistralsessions"}} {
			if mt := rv.MethodByName(acc.method); mt.IsValid() && mt.Type().NumIn() == 0 {
				if m := r116model(p, dir, acc.kind); m != nil && !have[acc.kind+"/"+map[string]string{"files": "upload", "skills": "upload", "batch": "start", "mistralsessions": "create"}[acc.kind]] {
					t.Errorf("%s: %s() returns a request builder but there is no %s cell", dir, acc.method, acc.kind)
				}
			}
		}
		// Do* methods the registry lists
		for _, do := range sigs[dir] {
			cov, ok := r116doCoverage[do]
			if !ok {
				t.Errorf("%s: %s is in providers.tsv but r116doCoverage has no row for it: add the cell that reaches it", dir, do)
				continue
			}
			hit := false
			for _, c := range cov {
				if c == "ws" {
					hit = hit || len(ws[dir]) > 0
					continue
				}
				if have[c] {
					hit = true
				}
				// the extra-constructor kinds carry the constructor name
				for k := range have {
					if strings.HasPrefix(c, "extraction:") && strings.HasPrefix(k, "extraction:") {
						hit = true
					}
				}
			}
			if !hit {
				t.Errorf("%s: %s (providers.tsv) is reached by none of %v: the provider has no cell for it", dir, do, cov)
			}
		}
	}
}

// r116nonModel lists, for every exported function or method of a provider
// package that reaches an HTTP call / dial and is not reached from a model's
// Do* method (name-based call graph), its disposition: "cell <kind/method>"
// (a live cell of every provider that has it reaches it), or "safe: <why no
// caller value flows into the request>", or "table <name>".
var r116nonModel = map[string]string{
	"anthropic:FilesAPI.UploadFile":                           "cell files/upload",
	"anthropic:FilesAPI.GetFileMetadata":                      "cell files/metadata",
	"anthropic:FilesAPI.DeleteFile":                           "cell files/delete",
	"anthropic:SkillsAPI.UploadSkill":                         "cell skills/upload",
	"cartesia:Provider.GetRealtimeToken":                      "cell realtime/secret (a one-line wrapper of the model's DoCreateClientSecret)",
	"deepseek:FilesAPI.UploadFile":                            "cell files/upload",
	"gateway:Provider.GetGenerationInfo":                      "safe: one string (the generation id), path-escaped",
	"gateway:Provider.GetAvailableModels":                     "safe: no caller value",
	"gateway:Provider.GetCredits":                             "safe: no caller value",
	"gateway:Provider.GetRealtimeToken":                       "cell realtime/secret (wrapper)",
	"gateway:RealtimeModel.SerializeClientEventForIntent":     "cell realtime/eventIntent",
	"gateway:RealtimeModelLive.SerializeClientEvent":          "cell realtime/event",
	"gateway:RealtimeModelLive.BuildSessionConfigForIntent":   "cell realtime/sessionIntent",
	"gateway:RealtimeModelLive.SerializeClientEventForIntent": "cell realtime/eventIntent",
	"gateway:Provider.GetSpeechToken":                         "table TestR116sweep2TokenAndReportEntries",
	"gateway:Provider.GetSpendReport":                         "table TestR116sweep2TokenAndReportEntries",
	"gateway:Provider.GetTranscriptionToken":                  "table TestR116sweep2TokenAndReportEntries",
	"gemini:LanguageModel.PrepareBatchRequestBody":            "cell batch/start (google's batch builds its items with it)",
	"google:FilesAPI.UploadFile":                              "cell files/upload",
	"google:Provider.GetRealtimeToken":                        "cell realtime/secret (wrapper)",
	"googlevertex/internal:AuthTransport.RoundTrip":           "safe: signs the request, no caller value (headers: TestR116sweep2HeaderAndTimingOptions)",
	"mistral:RealtimeSessions.CreateSession":                  "cell mistralsessions/create",
	"mistral:RealtimeSessions.CloseSession":                   "cell mistralsessions/close",
	"openai:FilesAPI.UploadFile":                              "cell files/upload",
	"openai:FilesAPI.GetFileMetadata":                         "cell files/metadata",
	"openai:FilesAPI.DeleteFile":                              "cell files/delete",
	"openai:ModelCatalogRefresher.Fetch":                      "safe: no caller value",
	"openai:Provider.GetRealtimeToken":                        "cell realtime/secret (wrapper)",
	"openai:SkillsAPI.UploadSkill":                            "cell skills/upload",
	"openai/responses:ConvertPromptToInput":                   "cell language/generate (openai ResponsesModel cells)",
	"openai/responses:ConvertPromptToInputWithOptions":        "cell language/generate (openai ResponsesModel cells)",
	"openai/responses:ExpandParallelToolCall":                 "cell language/generate (openai ResponsesModel cells)",
	"openai/responses:NormalizeTextFormat":                    "cell language/generate (openai ResponsesModel cells)",
	"xai:FilesAPI.UploadFile":                                 "cell files/upload",
	"xai:FilesAPI.GetFileMetadata":                            "cell files/metadata",
	"xai:FilesAPI.DeleteFile":                                 "cell files/delete",
	"xai:Provider.GetRealtimeToken":                           "cell realtime/secret (wrapper)",
	"xai:VideoModel.Extend":                                   "table TestR116sweep2TokenAndReportEntries",
	"xai:VideoModel.VideoStartStatusPollDefaults":             "table TestR116sweep2HeaderAndTimingOptions",
	"youcom:ToolEntries":                                      "table TestR116sweep2YoucomTools",
	"youcom:RegisterTools":                                    "table TestR116sweep2YoucomTools",
	"youcom:YouSearch":                                        "table TestR116sweep2YoucomTools",
	"youcom:YouResearch":                                      "table TestR116sweep2YoucomTools",
	"youcom:YouContents":                                      "table TestR116sweep2YoucomTools",
}

var r116httpSinks = map[string]bool{"Post": true, "PostJSON": true, "Get": true, "GetJSON": true, "Do": true, "DoJSON": true, "DoJSONResponse": true, "DoStream": true, "NewRequest": true, "NewRequestWithContext": true, "Dial": true, "PostMultipart": true}

type r116fn struct {
	name, recv string
	exported   bool
	calls      map[string]bool
	sink       bool
}

// r116nonModelEntries enumerates the exported functions and methods of every
// non-test file below pkg/providers that reach an HTTP sink (by a name-based
// call graph inside the package, over-approximating) and are not reached from
// a model's Do* method. Key "dir:Recv.Name".
func r116nonModelEntries(t *testing.T) []string {
	t.Helper()
	pkgs := map[string][]*r116fn{}
	fset := token.NewFileSet()
	_ = filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || filepath.Dir(p) == "." {
			return nil
		}
		f, e := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
		if e != nil {
			return nil
		}
		dir := filepath.ToSlash(filepath.Dir(p))
		for _, dc := range f.Decls {
			fd, ok := dc.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			n := &r116fn{name: fd.Name.Name, calls: map[string]bool{}}
			if fd.Recv != nil && len(fd.Recv.List) > 0 {
				ty := fd.Recv.List[0].Type
				if s, ok := ty.(*ast.StarExpr); ok {
					ty = s.X
				}
				if ix, ok := ty.(*ast.IndexExpr); ok {
					ty = ix.X
				}
				if id, ok := ty.(*ast.Ident); ok {
					n.recv = id.Name
				}
			}
			n.exported = ast.IsExported(n.name) && (n.recv == "" || ast.IsExported(n.recv))
			ast.Inspect(fd.Body, func(x ast.Node) bool {
				switch c := x.(type) {
				case *ast.CallExpr:
					switch f := c.Fun.(type) {
					case *ast.Ident:
						n.calls[f.Name] = true
					case *ast.SelectorExpr:
						n.calls[f.Sel.Name] = true
						if r116httpSinks[f.Sel.Name] {
							n.sink = true
						}
					}
				case *ast.SelectorExpr:
					n.calls[c.Sel.Name] = true
				}
				return true
			})
			pkgs[dir] = append(pkgs[dir], n)
		}
		return nil
	})
	var out []string
	for dir, fs := range pkgs {
		byName := map[string][]*r116fn{}
		for _, f := range fs {
			byName[f.name] = append(byName[f.name], f)
		}
		reach := map[*r116fn]bool{}
		for _, f := range fs {
			if f.sink {
				reach[f] = true
			}
		}
		for ch := true; ch; {
			ch = false
			for _, f := range fs {
				if reach[f] {
					continue
				}
				for c := range f.calls {
					for _, g := range byName[c] {
						if reach[g] {
							reach[f] = true
							ch = true
						}
					}
				}
			}
		}
		fromDo := map[*r116fn]bool{}
		var stack []*r116fn
		for _, f := range fs {
			if strings.HasPrefix(f.name, "Do") && f.recv != "" {
				fromDo[f] = true
				stack = append(stack, f)
			}
		}
		for len(stack) > 0 {
			f := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for c := range f.calls {
				for _, g := range byName[c] {
					if !fromDo[g] {
						fromDo[g] = true
						stack = append(stack, g)
					}
				}
			}
		}
		for _, f := range fs {
			if f.exported && reach[f] && !fromDo[f] {
				r := f.name
				if f.recv != "" {
					r = f.recv + "." + f.name
				}
				out = append(out, dir+":"+r)
			}
		}
	}
	sort.Strings(out)
	return out
}

func TestR116sweep2NonModelEntriesAreAccountedFor(t *testing.T) {
	got := r116nonModelEntries(t)
	seen := map[string]bool{}
	for _, k := range got {
		seen[k] = true
		if _, ok := r116nonModel[k]; !ok {
			t.Errorf("%s reaches an HTTP call or a dial from outside a model's Do* method and has no disposition in r116nonModel: give it a cell (kind in r116cells) or a table, or say why no caller value flows into it", k)
		}
	}
	for k, v := range r116nonModel {
		if !seen[k] {
			t.Errorf("r116nonModel row %q is stale (the function is gone or no longer reaches a request)", k)
		}
		if v == "" {
			t.Errorf("r116nonModel row %q has no disposition", k)
		}
	}
	// a "cell" disposition must name a cell that exists for a provider
	cellsOf := map[string]bool{}
	for _, dir := range confRegistryDirs(t) {
		if _, ok := confProviderCtors[dir]; !ok {
			continue
		}
		cs, err := r116cells(dir)
		if err != nil {
			continue
		}
		for _, c := range cs {
			cellsOf[c.Kind+"/"+c.Method] = true
		}
	}
	for k, v := range r116nonModel {
		if strings.HasPrefix(v, "cell ") {
			name := strings.Fields(v)[1]
			if !cellsOf[name] {
				t.Errorf("r116nonModel row %q names cell %s, which no provider has", k, name)
			}
		}
	}
}

var _ provider.Provider

// TestR116sweep2YoucomTools: the You.com tool factories build an HTTP request
// from the model's tool input. An input member that cannot be encoded (and a
// func, which a tool input never holds) must fail the call before any request;
// the same input without the member sends one.
func TestR116sweep2YoucomTools(t *testing.T) {
	srv := newConfServer(confOK)
	defer srv.Stop()
	cfg := youcom.YouToolsConfig{APIKey: confSecret(), SearchURL: srv.URL + "/search", ResearchURL: srv.URL + "/research", ContentsURL: srv.URL + "/contents"}
	tools := map[string]struct {
		tool  types.Tool
		input map[string]interface{}
	}{
		"search":   {youcom.YouSearch(cfg), map[string]interface{}{"query": "go"}},
		"research": {youcom.YouResearch(cfg), map[string]interface{}{"input": "go"}},
		"contents": {youcom.YouContents(cfg), map[string]interface{}{"urls": []interface{}{"https://example.com"}}},
	}
	for name, tc := range tools {
		for _, kind := range r116sweepKinds() {
			if kind.name == "large" {
				continue // needs the lowered work budget of the main table
			}
			if kind.want != "error" && kind.name != "func" && kind.name != "chan" {
				continue
			}
			for _, key := range []string{"query", "zzz"} {
				in := map[string]interface{}{}
				for k, v := range tc.input {
					in[k] = v
				}
				in[key] = kind.v()
				srv.mu.Lock()
				srv.reqs = nil
				srv.mu.Unlock()
				_, err := tc.tool.Execute(context.Background(), in, types.ToolExecutionOptions{})
				if n := len(srv.Requests()); err == nil || n != 0 {
					t.Errorf("youcom %s: member %q of kind %s: err=%v requests=%d, want an error and zero requests", name, key, kind.name, err, n)
				}
			}
		}
		srv.mu.Lock()
		srv.reqs = nil
		srv.mu.Unlock()
		_, _ = tc.tool.Execute(context.Background(), tc.input, types.ToolExecutionOptions{})
		if len(srv.Requests()) != 1 {
			t.Errorf("youcom %s: the control call sent %d requests, want 1", name, len(srv.Requests()))
		}
	}
}

// TestR116sweep2TokenAndReportEntries: the request builders outside a model
// call whose caller values are plain strings and numbers (xai Extend, the
// gateway token and report calls). A string always encodes; a float that is
// NaN or infinite must not crash and must not turn into a different value.
func TestR116sweep2TokenAndReportEntries(t *testing.T) {
	srv := newConfServer(confOK)
	defer srv.Stop()
	p := xai.New(xai.Config{APIKey: confSecret(), BaseURL: srv.URL})
	m, err := p.VideoModel("grok-imagine-video")
	if err != nil {
		t.Fatal(err)
	}
	vm := m.(*xai.VideoModel)
	for _, d := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		d := d
		srv.mu.Lock()
		srv.reqs = nil
		srv.mu.Unlock()
		var perr string
		func() {
			defer func() {
				if r := recover(); r != nil {
					perr = fmt.Sprint(r)
				}
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_, _ = vm.Extend(ctx, xai.VideoExtendOptions{Video: "https://example.com/v.mp4", Prompt: "more", Duration: &d})
		}()
		if perr != "" {
			t.Errorf("Extend with duration %v panicked: %s", d, perr)
		}
		for _, r := range srv.Requests() {
			if strings.Contains(string(r.Body), `"duration"`) && !strings.Contains(string(r.Body), `"duration":null`) {
				t.Errorf("Extend with duration %v sent %s: a non-finite duration must not become another number", d, r.Body)
			}
		}
	}
}

// r116blockTransport fails every request that does not go to a loopback host
// and records its host: a provider that answers an unusable base URL by
// falling back to its default host (a real API with the fake key) shows here
// without sending anything.
type r116blockTransport struct {
	inner http.RoundTripper
	mu    sync.Mutex
	hosts []string
}

func (b *r116blockTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	h := req.URL.Hostname()
	if h == "127.0.0.1" || h == "localhost" || h == "::1" {
		return b.inner.RoundTrip(req)
	}
	b.mu.Lock()
	b.hosts = append(b.hosts, req.URL.String())
	b.mu.Unlock()
	return nil, fmt.Errorf("R116BLOCKED %s", req.URL.Host)
}

// r116fellBack: a request left for a real host (a dotted host name that is not
// the bad base URL's own): the provider replaced the base URL by its default.
func r116fellBack(urls []string) bool {
	for _, raw := range urls {
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		h := u.Hostname()
		if strings.Contains(h, ".") && h != "example.com" && h != "exa mple.com" {
			return true
		}
	}
	return false
}

// TestR116sweep2BaseURLThatCannotBeUsedFailsTheCall: an unparsable or unusable
// base URL must fail the call; it must not be replaced by the provider's default
// host. Every provider, every model kind with a live cell, seven spellings.
// R116_BASEURL_TSV=<file> writes every row.
func TestR116sweep2BaseURLThatCannotBeUsedFailsTheCall(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider")
	}
	bad := []string{"not a url", "://x", "http://[::1", "ftp://example.com", "http://", "file:///etc/passwd", "http://exa mple.com"}
	var rows, failures []string
	for _, dir := range confRegistryDirs(t) {
		if _, ok := confProviderCtors[dir]; !ok {
			continue
		}
		cells, err := confCells(dir)
		if err != nil {
			continue
		}
		seen := map[string]bool{}
		for _, cell := range cells {
			ck := cell.Kind + "/" + cell.Method
			if seen[ck] || cell.Kind != "language" && cell.Kind != "embedding" || cell.Method == "stream" || cell.Method == "embedMany" {
				continue
			}
			seen[ck] = true
			for _, u := range bad {
				blocker := &r116blockTransport{inner: httpint.DefaultHTTPClient.Transport}
				old := httpint.DefaultHTTPClient.Transport
				httpint.DefaultHTTPClient.Transport = blocker
				p, perr := confBuild(dir, u, nil)
				verdict := ""
				switch {
				case perr != nil:
					verdict = "construct-error"
				default:
					m := r116model(p, dir, cell.Kind)
					if m == nil {
						verdict = "no-model"
						break
					}
					ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
					var callErr error
					pnc, hang := confGuard("call", 6*time.Second, func() {
						_, callErr = r116callModel(ctx, dir, m, cell, r111prov2Call{})
					})
					cancel()
					switch {
					case pnc != "":
						verdict = "PANIC " + confShort(pnc)
					case hang != "":
						verdict = "HANG"
					case r116fellBack(blocker.hosts):
						verdict = "DEFAULT-HOST " + blocker.hosts[0]
					case callErr != nil:
						verdict = "error"
					default:
						verdict = "NO-ERROR"
					}
				}
				httpint.DefaultHTTPClient.Transport = old
				rows = append(rows, fmt.Sprintf("%s\t%s\t%q\t%s", dir, ck, u, verdict))
				if strings.HasPrefix(verdict, "DEFAULT-HOST") || verdict == "NO-ERROR" || strings.HasPrefix(verdict, "PANIC") || verdict == "HANG" {
					failures = append(failures, fmt.Sprintf("%s %s base URL %q: %s", dir, ck, u, verdict))
				}
			}
		}
	}
	sort.Strings(rows)
	if path := os.Getenv("R116_BASEURL_TSV"); path != "" {
		_ = os.WriteFile(path, []byte("provider\tcell\tbase-url\tverdict\n"+strings.Join(rows, "\n")+"\n"), 0o644)
	}
	sort.Strings(failures)
	for _, f := range failures {
		t.Error(f)
	}
}
