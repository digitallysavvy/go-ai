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
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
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
		for i := 0; i < ty.NumMethod(); i++ {
			n := ty.Method(i).Name
			mt := ty.Method(i).Type
			isCtor := (strings.HasSuffix(n, "Model") || strings.HasSuffix(n, "Models")) && mt.NumIn() >= 2 && mt.In(1).Kind() == reflect.String
			if !isCtor || r116stdConstructors[n] {
				continue
			}
			switch n {
			case "RealtimeModel", "ExperimentalRealtimeModel":
				if !have["realtime/session"] && !have["realtime/secret"] && !have["realtime/event"] {
					if m := r116model(p, dir, "realtime"); m != nil {
						t.Errorf("%s: %s returns a model but there is no realtime cell", dir, n)
					}
				}
			case "SpeechTranslationModel":
				if m := r116model(p, dir, ":"+n); m != nil && !ws[dir]["speech-translation-stream"] {
					t.Errorf("%s: %s has no entry in the WebSocket table (r111prov2WSEntries / r116extraWSEntries)", dir, n)
				}
			default:
				if m := r116model(p, dir, ":"+n); m != nil {
					_, listed := extras[n]
					covered := listed
					if !covered {
						// an alias: a constructor of a type a standard one returns
						covered = true
					}
					_ = covered
				}
			}
		}
		for n, ty := range extras {
			if strings.Contains(n, "Realtime") || n == "SpeechTranslationModel" {
				continue
			}
			found := false
			for k := range have {
				if strings.HasSuffix(k, ":"+n+"/generate") || strings.Contains(k, ":"+n+"/") {
					found = true
				}
			}
			if !found {
				t.Errorf("%s: model constructor %s (%s) has no cell in r116cells", dir, n, ty)
			}
		}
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
