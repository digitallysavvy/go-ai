package telemetry_test

// W11a (telemetry): the step-context boundary on every path.
//
// Boundary: a runtime or tools context value reaches a telemetry integration
// only when the call's Settings include its key, and never when
// SensitiveRuntimeContext is set (runtime context). The events that carry a
// step's contexts are the step start / end events, the root start / end events
// (Steps and FinalStep) and the abort event (Steps).
//
// Paths (the rows): generate and stream x {one step, tool step then answer,
// model error, tool error, abort during a later step}. Include settings (the
// columns): nothing included, keys included, keys included with
// SensitiveRuntimeContext. Oracle: the whole JSON of every event every hook of
// the integration receives is searched for the secret values; included values
// must show up in the events that carry the context of a finished step.
//
// A failure names the path, the setting, the hook and the leaked value. To run
// one row:
//
//	go test ./pkg/telemetry -run 'TestBoundaryPaths/telemetry-step-contexts/<path>' -v
//
// TestBoundaryPathsEventRegistry fails when the telemetry package gains an event
// type that carries a context or step results and is not listed in tcEvents.

import (
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	promptutils "github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// The values: secrets are never allowed in an event; keep values only when the
// setting includes them.
const (
	tcRuntimeSecret = "tc-runtime-secret-value"
	tcRuntimeKeep   = "tc-runtime-keep-value"
	tcToolsSecret   = "tc-tools-secret-value"
	tcToolsKeep     = "tc-tools-keep-value"
)

// tcRecorder records the JSON of every event of every hook.
type tcRecorder struct {
	telemetry.NoopTelemetryIntegration
	mu     sync.Mutex
	events []tcEvent
}

type tcEvent struct {
	hook string
	json string
}

// tcJSON is the text an integration could read from an event, without its
// Settings pointer (settings hold the integration itself): its JSON and a
// reflective dump of every string in it. The JSON alone could miss a value in
// a field encoding/json skips (unexported, tagged "-") or fails on (a
// function), and the old Go-syntax fallback prints a nested pointer as an
// address, so a leak there passed unseen; the dump reads them all.
func tcJSON(e interface{}) string {
	v := reflect.New(reflect.TypeOf(e)).Elem()
	v.Set(reflect.ValueOf(e))
	if f := v.FieldByName("Settings"); f.IsValid() && f.CanSet() {
		f.Set(reflect.Zero(f.Type()))
	}
	data, err := json.Marshal(v.Interface())
	if err != nil {
		data = nil
	}
	var sb strings.Builder
	sb.Write(data)
	sb.WriteString("\n")
	tcDump(&sb, v, map[uintptr]bool{}, 0)
	return sb.String()
}

// tcDump writes every string (and map key, and number) reachable from v,
// unexported fields and pointers included.
func tcDump(sb *strings.Builder, v reflect.Value, seen map[uintptr]bool, depth int) {
	if !v.IsValid() || depth > 64 {
		return
	}
	switch v.Kind() {
	case reflect.String:
		sb.WriteString(v.String())
		sb.WriteByte('\n')
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return
		}
		if v.Kind() == reflect.Pointer {
			if seen[v.Pointer()] {
				return
			}
			seen[v.Pointer()] = true
		}
		tcDump(sb, v.Elem(), seen, depth+1)
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8 {
			sb.Write(v.Bytes())
			sb.WriteByte('\n')
			return
		}
		for i := 0; i < v.Len(); i++ {
			tcDump(sb, v.Index(i), seen, depth+1)
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			tcDump(sb, it.Key(), seen, depth+1)
			tcDump(sb, it.Value(), seen, depth+1)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			tcDump(sb, v.Field(i), seen, depth+1)
		}
	}
}

func (r *tcRecorder) add(hook string, e interface{}) {
	s := tcJSON(e)
	r.mu.Lock()
	r.events = append(r.events, tcEvent{hook, s})
	r.mu.Unlock()
}

func (r *tcRecorder) OnStart(ctx context.Context, e telemetry.TelemetryStartEvent) context.Context {
	r.add("OnStart", e)
	return ctx
}
func (r *tcRecorder) OnStepStart(ctx context.Context, e telemetry.TelemetryStepStartEvent) context.Context {
	r.add("OnStepStart", e)
	return ctx
}
func (r *tcRecorder) OnStepEnd(_ context.Context, e telemetry.TelemetryStepEndEvent) {
	r.add("OnStepEnd", e)
}
func (r *tcRecorder) OnEnd(_ context.Context, e telemetry.TelemetryFinishEvent) { r.add("OnEnd", e) }
func (r *tcRecorder) OnFinish(_ context.Context, e telemetry.TelemetryFinishEvent) {
	r.add("OnFinish", e)
}
func (r *tcRecorder) OnAbort(_ context.Context, e telemetry.TelemetryAbortEvent) {
	r.add("OnAbort", e)
}
func (r *tcRecorder) OnError(_ context.Context, e telemetry.TelemetryErrorEvent) {
	r.add("OnError", e)
}
func (r *tcRecorder) OnStepError(_ context.Context, e telemetry.TelemetryErrorEvent) {
	r.add("OnStepError", e)
}
func (r *tcRecorder) OnToolExecutionStart(ctx context.Context, e telemetry.TelemetryToolCallStartEvent) context.Context {
	r.add("OnToolExecutionStart", e)
	return ctx
}
func (r *tcRecorder) OnToolExecutionEnd(_ context.Context, e telemetry.TelemetryToolCallFinishEvent) {
	r.add("OnToolExecutionEnd", e)
}

func (r *tcRecorder) hooks() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]int{}
	for _, e := range r.events {
		out[e.hook]++
	}
	return out
}

// tcPath is one row: how the run goes. model(stream) builds the model; the run
// may cancel the context (abort).
type tcPath struct {
	name string
	// steps is the number of finished steps the events must show (included keys).
	steps int
	// wantHooks are hooks that must have fired in both modes; wantAny holds
	// hooks of which at least one must have fired (generate and stream report
	// an abort or a model error through different hooks); wantStream holds
	// hooks that must have fired in a stream run (a path that fires none is
	// not testing anything).
	wantHooks, wantAny, wantStream []string
	build                          func(cancel context.CancelFunc) (*testutil.MockLanguageModel, []types.Tool)
}

func tcToolCall() types.ToolCall {
	return types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}
}

// tcCancelStream is a stream that cancels the call while it is being read.
type tcCancelStream struct {
	provider.TextStream
	cancel context.CancelFunc
}

func (s tcCancelStream) Next() (*provider.StreamChunk, error) {
	s.cancel()
	return nil, context.Canceled
}

func tcStepModel(cancelOnSecond context.CancelFunc, failSecond bool) *testutil.MockLanguageModel {
	return tcStepModelIn(cancelOnSecond, failSecond, false)
}

// tcStepModelIn: cancelInStream cancels while the second step's stream is read
// (the model call itself succeeded) instead of failing the model call.
func tcStepModelIn(cancelOnSecond context.CancelFunc, failSecond, cancelInStream bool) *testutil.MockLanguageModel {
	calls := 0
	return &testutil.MockLanguageModel{
		ProviderName: "prov", ModelName: "mod",
		DoGenerateFunc: func(ctx context.Context, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
			calls++
			if calls == 1 {
				return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{tcToolCall()}}, nil
			}
			if cancelOnSecond != nil {
				cancelOnSecond()
				return nil, context.Canceled
			}
			if failSecond {
				return nil, errors.New("model failed")
			}
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
		},
		DoStreamFunc: func(ctx context.Context, _ *provider.GenerateOptions) (provider.TextStream, error) {
			calls++
			if calls == 1 {
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeToolCall, ToolCall: func() *types.ToolCall { c := tcToolCall(); return &c }()},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
				}), nil
			}
			if cancelOnSecond != nil && cancelInStream {
				return tcCancelStream{TextStream: testutil.NewMockTextStream(nil), cancel: cancelOnSecond}, nil
			}
			if cancelOnSecond != nil {
				cancelOnSecond()
				return nil, context.Canceled
			}
			if failSecond {
				return nil, errors.New("model failed")
			}
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeText, Text: "done"},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			}), nil
		},
	}
}

func tcTool(fail bool) types.Tool {
	return types.Tool{Name: "t", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			if fail {
				return nil, errors.New("tool failed")
			}
			return "ok", nil
		}}
}

func tcPaths() []tcPath {
	return []tcPath{
		{name: "one step", steps: 1, wantHooks: []string{"OnStart", "OnStepStart", "OnStepEnd", "OnEnd"},
			build: func(context.CancelFunc) (*testutil.MockLanguageModel, []types.Tool) {
				return &testutil.MockLanguageModel{ProviderName: "prov", ModelName: "mod",
					DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
						return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
					},
					DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
						return testutil.NewMockTextStream([]provider.StreamChunk{
							{Type: provider.ChunkTypeText, Text: "done"},
							{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
						}), nil
					}}, nil
			}},
		{name: "tool step then answer", steps: 2, wantHooks: []string{"OnStart", "OnStepEnd", "OnToolExecutionStart", "OnToolExecutionEnd", "OnEnd"},
			build: func(context.CancelFunc) (*testutil.MockLanguageModel, []types.Tool) {
				return tcStepModel(nil, false), []types.Tool{tcTool(false)}
			}},
		{name: "tool error", steps: 2, wantHooks: []string{"OnToolExecutionEnd", "OnEnd"},
			build: func(context.CancelFunc) (*testutil.MockLanguageModel, []types.Tool) {
				return tcStepModel(nil, false), []types.Tool{tcTool(true)}
			}},
		{name: "model error in a later step", steps: 1, wantHooks: []string{"OnStepEnd"}, wantAny: []string{"OnError", "OnStepError"},
			build: func(context.CancelFunc) (*testutil.MockLanguageModel, []types.Tool) {
				return tcStepModel(nil, true), []types.Tool{tcTool(false)}
			}},
		{name: "abort while a later step's stream is read", steps: 1, wantHooks: []string{"OnStepEnd"}, wantAny: []string{"OnAbort", "OnError", "OnStepError"},
			build: func(cancel context.CancelFunc) (*testutil.MockLanguageModel, []types.Tool) {
				return tcStepModelIn(cancel, false, true), []types.Tool{tcTool(false)}
			}},
		{name: "abort during a later step", steps: 1, wantHooks: []string{"OnStepEnd"}, wantAny: []string{"OnAbort", "OnError", "OnStepError"}, wantStream: []string{"OnAbort"},
			build: func(cancel context.CancelFunc) (*testutil.MockLanguageModel, []types.Tool) {
				return tcStepModel(cancel, false), []types.Tool{tcTool(false)}
			}},
	}
}

// tcSetting is a column: what the call includes.
type tcSetting struct {
	name      string
	options   func() *telemetry.Options
	sensitive bool
	// wantRuntimeKeep / wantToolsKeep: the keep value must appear in the events
	// that carry a finished step's context.
	wantRuntimeKeep, wantToolsKeep bool
}

func tcSettings() []tcSetting {
	return []tcSetting{
		{name: "nothing included", options: func() *telemetry.Options { return &telemetry.Options{} }},
		{name: "keys included", options: func() *telemetry.Options {
			return &telemetry.Options{
				IncludeRuntimeContext: map[string]bool{"keep": true},
				IncludeToolsContext:   map[string]map[string]bool{"t": {"keep": true}},
			}
		}, wantRuntimeKeep: true, wantToolsKeep: true},
		{name: "keys included, sensitive runtime context", sensitive: true, options: func() *telemetry.Options {
			return &telemetry.Options{
				IncludeRuntimeContext: map[string]bool{"keep": true, "apiKey": true},
				IncludeToolsContext:   map[string]map[string]bool{"t": {"keep": true}},
			}
		}, wantToolsKeep: true},
	}
}

// tcRun runs one cell and returns the recorder.
func tcRun(t *testing.T, p tcPath, s tcSetting, stream bool) *tcRecorder {
	t.Helper()
	rec := &tcRecorder{}
	opts := s.options()
	opts.Integrations = []telemetry.TelemetryIntegration{rec}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	model, tools := p.build(cancel)
	rc := map[string]interface{}{"apiKey": tcRuntimeSecret, "keep": tcRuntimeKeep}
	tc := map[string]interface{}{"t": map[string]interface{}{"token": tcToolsSecret, "keep": tcToolsKeep}}
	if stream {
		r, err := ai.StreamText(ctx, ai.StreamTextOptions{Model: model, Prompt: "hi", Telemetry: opts, Tools: tools,
			StopWhen: []ai.StopCondition{ai.IsStepCount(3)}, RuntimeContext: rc, SensitiveRuntimeContext: s.sensitive, ToolsContext: tc})
		if err != nil {
			t.Fatalf("StreamText: %v", err)
		}
		_ = r.ConsumeStream() // an error or abort is part of the path
	} else {
		// the error of a failing path is part of the path
		_, _ = ai.GenerateText(ctx, ai.GenerateTextOptions{Model: model, Prompt: "hi", Telemetry: opts, Tools: tools,
			StopWhen: []ai.StopCondition{ai.IsStepCount(3)}, RuntimeContext: rc, SensitiveRuntimeContext: s.sensitive, ToolsContext: tc})
	}
	return rec
}

func TestBoundaryPaths(t *testing.T) {
	t.Run("telemetry-step-contexts", func(t *testing.T) {
		for _, p := range tcPaths() {
			for _, stream := range []bool{false, true} {
				mode := "generate"
				if stream {
					mode = "stream"
				}
				for _, s := range tcSettings() {
					t.Run(p.name+"/"+mode+"/"+s.name, func(t *testing.T) {
						rec := tcRun(t, p, s, stream)
						hooks := rec.hooks()
						for _, h := range p.wantHooks {
							if hooks[h] == 0 {
								t.Fatalf("path %q (%s): hook %s never fired (hooks: %v): the row tests nothing", p.name, mode, h, hooks)
							}
						}
						if len(p.wantAny) > 0 {
							fired := false
							for _, h := range p.wantAny {
								fired = fired || hooks[h] > 0
							}
							if !fired {
								t.Fatalf("path %q (%s): none of %v fired (hooks: %v): the row tests nothing", p.name, mode, p.wantAny, hooks)
							}
						}
						if stream {
							for _, h := range p.wantStream {
								if hooks[h] == 0 {
									t.Fatalf("path %q (stream): hook %s never fired (hooks: %v): the row tests nothing", p.name, h, hooks)
								}
							}
						}
						var keepRuntime, keepTools int
						rec.mu.Lock()
						defer rec.mu.Unlock()
						for _, e := range rec.events {
							for _, secret := range []string{tcRuntimeSecret, tcToolsSecret} {
								if strings.Contains(e.json, secret) {
									t.Errorf("path %q (%s), setting %q: %s carries the secret %q:\n%s", p.name, mode, s.name, e.hook, secret, e.json)
								}
							}
							if strings.Contains(e.json, tcRuntimeKeep) {
								keepRuntime++
								if !s.wantRuntimeKeep {
									t.Errorf("path %q (%s), setting %q: %s carries a runtime context value that is not included (or sensitive):\n%s", p.name, mode, s.name, e.hook, e.json)
								}
							}
							if strings.Contains(e.json, tcToolsKeep) {
								keepTools++
								if !s.wantToolsKeep {
									t.Errorf("path %q (%s), setting %q: %s carries a tools context value that is not included:\n%s", p.name, mode, s.name, e.hook, e.json)
								}
							}
						}
						if s.wantRuntimeKeep && keepRuntime == 0 {
							t.Errorf("path %q (%s), setting %q: the included runtime context value reached no event", p.name, mode, s.name)
						}
						if s.wantToolsKeep && keepTools == 0 && p.steps > 1 {
							t.Errorf("path %q (%s), setting %q: the included tools context value reached no event", p.name, mode, s.name)
						}
					})
				}
			}
		}
	})
}

// tcEvents lists the telemetry event types that carry a runtime / tools context
// or step results, with the hooks the recorder above sees them on.
var tcEvents = map[string]string{
	"TelemetryStartEvent":      "OnStart",
	"TelemetryStepStartEvent":  "OnStepStart",
	"TelemetryStepFinishEvent": "OnStepEnd (TelemetryStepEndEvent is its alias)",
	"TelemetryFinishEvent":     "OnEnd / OnFinish (Steps, FinalStep)",
	"TelemetryAbortEvent":      "OnAbort (Steps)",
	"TelemetryErrorEvent":      "OnStepError (RuntimeContext, ToolsContext, Steps; OnError leaves them nil)",
}

// tcOps are the event types covered by TestBoundaryPathsDecideExtract.
var tcOps = map[string]string{
	"DecideStartEvent":  "OnDecideStart (ai.ExperimentalDecide)",
	"ExtractStartEvent": "OnExtractStart (ai.ExperimentalExtract)",
}

func tcContextEventTypes(t *testing.T) []string {
	t.Helper()
	files := tcParseFiles(t, ".")
	var out []string
	for range 1 {
		for _, file := range files {
			for _, decl := range file.Decls {
				gd, ok := decl.(*ast.GenDecl)
				if !ok {
					continue
				}
				for _, spec := range gd.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok || !strings.HasSuffix(ts.Name.Name, "Event") {
						continue
					}
					st, ok := ts.Type.(*ast.StructType)
					if !ok {
						continue
					}
					for _, f := range st.Fields.List {
						for _, n := range f.Names {
							switch n.Name {
							case "RuntimeContext", "ToolsContext", "Steps", "FinalStep":
								out = append(out, ts.Name.Name)
							}
						}
					}
				}
			}
		}
	}
	sort.Strings(out)
	// one entry per type
	uniq := out[:0]
	for i, n := range out {
		if i == 0 || n != out[i-1] {
			uniq = append(uniq, n)
		}
	}
	return uniq
}

func TestBoundaryPathsEventRegistry(t *testing.T) {
	found := map[string]bool{}
	for _, name := range tcContextEventTypes(t) {
		found[name] = true
		if _, ok := tcOps[name]; ok {
			continue
		}
		if _, ok := tcEvents[name]; !ok {
			t.Errorf("telemetry.%s carries a runtime / tools context or step results but is not in tcEvents (pkg/telemetry/boundary_paths_test.go): add  %q: \"<hook that receives it>\",  and make sure tcRecorder records that hook and a tcPath fires it", name, name)
		}
	}
	for name := range tcOps {
		if !found[name] {
			t.Errorf("tcOps lists %s, which no longer carries a context or step results: remove the line", name)
		}
	}
	for name := range tcEvents {
		if !found[name] {
			t.Errorf("tcEvents lists %s, which no longer carries a context or step results: remove or rename the line", name)
		}
	}
}

// tcParseFiles parses the non-test Go files of dir.
func tcParseFiles(t *testing.T, dir string) map[string]*ast.File {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files[name] = f
	}
	return files
}

// ---- Decide / Extract: the runtime-context boundary on their start and end events ----

// tcOpsRecorder records every event of the Decide / Extract hooks and the
// shared error hook.
type tcOpsRecorder struct {
	telemetry.NoopTelemetryIntegration
	mu     sync.Mutex
	events []tcEvent
}

func (r *tcOpsRecorder) add(hook string, e interface{}) {
	s := tcJSON(e)
	r.mu.Lock()
	r.events = append(r.events, tcEvent{hook, s})
	r.mu.Unlock()
}

func (r *tcOpsRecorder) OnDecideStart(ctx context.Context, e telemetry.DecideStartEvent) context.Context {
	r.add("OnDecideStart", e)
	return ctx
}
func (r *tcOpsRecorder) OnDecideEnd(_ context.Context, e telemetry.DecideEndEvent) {
	r.add("OnDecideEnd", e)
}
func (r *tcOpsRecorder) OnExtractStart(ctx context.Context, e telemetry.ExtractStartEvent) context.Context {
	r.add("OnExtractStart", e)
	return ctx
}
func (r *tcOpsRecorder) OnExtractEnd(_ context.Context, e telemetry.ExtractEndEvent) {
	r.add("OnExtractEnd", e)
}
func (r *tcOpsRecorder) OnError(_ context.Context, e telemetry.TelemetryErrorEvent) {
	r.add("OnError", e)
}

type tcDecisionModel struct{ fail bool }

func (tcDecisionModel) SpecificationVersion() string     { return "v4" }
func (tcDecisionModel) Provider() string                 { return "prov" }
func (tcDecisionModel) ModelID() string                  { return "mod" }
func (tcDecisionModel) SupportedQuestionTypes() []string { return []string{"boolean"} }
func (m tcDecisionModel) DoDecide(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error) {
	if m.fail {
		return nil, errors.New("decide failed")
	}
	p := 0.9
	return &provider.DecisionResult{Answers: map[string]provider.DecisionAnswer{"q": {Type: "boolean", Probability: &p}}}, nil
}

// TestBoundaryPaths/telemetry-decide-extract-contexts: ai.ExperimentalDecide and
// ai.ExperimentalExtract x {success, model error} x the three settings. The
// start and end events carry the runtime context filtered by the include list,
// and nothing when SensitiveRuntimeContext is not available (they have no such
// option: the include list alone is the boundary).
func TestBoundaryPathsDecideExtract(t *testing.T) {
	rc := map[string]interface{}{"apiKey": tcRuntimeSecret, "keep": tcRuntimeKeep}
	for _, op := range []string{"decide", "extract"} {
		for _, fail := range []bool{false, true} {
			for _, s := range tcSettings()[:2] { // nothing included, keys included
				name := op + "/success/" + s.name
				if fail {
					name = op + "/model error/" + s.name
				}
				t.Run(name, func(t *testing.T) {
					rec := &tcOpsRecorder{}
					opts := s.options()
					opts.Integrations = []telemetry.TelemetryIntegration{rec}
					var err error
					if op == "decide" {
						_, err = ai.ExperimentalDecide(context.Background(), ai.DecideOptions{
							Model: tcDecisionModel{fail: fail}, State: "hello", Telemetry: opts, RuntimeContext: rc,
							Questions: map[string]provider.DecisionQuestion{"q": {Type: "boolean", Instructions: "Yes?", Criteria: map[string]interface{}{"true": nil, "false": nil}}},
						})
					} else {
						model := &testutil.MockExtractionModel{DoExtractFunc: func(context.Context, provider.ExtractionCallOptions) (*provider.ExtractionResult, error) {
							if fail {
								return nil, errors.New("extract failed")
							}
							return &provider.ExtractionResult{Answers: map[string]provider.ExtractionAnswer{"name": {Type: "text", Value: "Ana"}}}, nil
						}}
						_, err = ai.ExperimentalExtract(context.Background(), ai.ExtractOptions{
							Model: model, State: "hello", Telemetry: opts, RuntimeContext: rc,
							Fields: map[string]provider.ExtractionField{"name": {Type: "text", Instructions: "Name"}},
						})
					}
					if (err != nil) != fail {
						t.Fatalf("%s: err = %v, want failure = %v", op, err, fail)
					}
					want := map[string]bool{"OnDecideStart": op == "decide", "OnExtractStart": op == "extract"}
					if !fail {
						want["OnDecideEnd"], want["OnExtractEnd"] = op == "decide", op == "extract"
					}
					got := map[string]bool{}
					rec.mu.Lock()
					defer rec.mu.Unlock()
					keep := 0
					for _, e := range rec.events {
						got[e.hook] = true
						if strings.Contains(e.json, tcRuntimeSecret) {
							t.Errorf("%s (%s): %s carries the runtime secret:\n%s", op, s.name, e.hook, e.json)
						}
						if strings.Contains(e.json, tcRuntimeKeep) {
							keep++
							if !s.wantRuntimeKeep {
								t.Errorf("%s (%s): %s carries a runtime value that is not included:\n%s", op, s.name, e.hook, e.json)
							}
						}
					}
					for h, w := range want {
						if w && !got[h] {
							t.Errorf("%s (%s): hook %s never fired (got %v): the row tests nothing", op, s.name, h, got)
						}
					}
					if s.wantRuntimeKeep && keep == 0 {
						t.Errorf("%s (%s): the included runtime value reached no event", op, s.name)
					}
				})
			}
		}
	}
}

// ---- Decide / Extract: the event sequence and what each event carries (TS decide.ts / extract.ts) ----
//
// TS decide.ts and extract.ts notify, per call: onStart (-> experimental_onDecideStart
// / ExtractStart) before anything else, the model-call start event after the
// state is prepared, the model-call end event only after the answers validated
// (a refusal or a validation error fires none), onEnd last, and onError
// ({callId, error}) for every failure after the start event. Extract's
// dispatcher drops headers and provider options and redacts file locations
// from the state on all four events; decide's passes them through. With
// recordInputs false the state, questions / fields, referenceDate and provider
// options are emptied; with recordOutputs false the answers are; isEnabled
// false emits nothing.

const (
	tcOpsHeaderSecret  = "tc-ops-header-secret"
	tcOpsOptionsSecret = "tc-ops-provider-options-secret"
	tcOpsFileURL       = "https://files.example.test/tc-ops-private.png"
)

// tcSeq records, in order, the hook names and the typed events.
type tcSeq struct {
	telemetry.NoopTelemetryIntegration
	mu      sync.Mutex
	hooks   []string
	dStart  []telemetry.DecideStartEvent
	dEnd    []telemetry.DecideEndEvent
	dMStart []telemetry.DecisionModelCallStartEvent
	dMEnd   []telemetry.DecisionModelCallEndEvent
	eStart  []telemetry.ExtractStartEvent
	eEnd    []telemetry.ExtractEndEvent
	eMStart []telemetry.ExtractionModelCallStartEvent
	eMEnd   []telemetry.ExtractionModelCallEndEvent
	errs    []telemetry.TelemetryErrorEvent
}

func (r *tcSeq) hook(name string) { r.hooks = append(r.hooks, name) }

func (r *tcSeq) OnDecideStart(ctx context.Context, e telemetry.DecideStartEvent) context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hook("OnDecideStart")
	r.dStart = append(r.dStart, e)
	return ctx
}
func (r *tcSeq) OnDecideEnd(_ context.Context, e telemetry.DecideEndEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hook("OnDecideEnd")
	r.dEnd = append(r.dEnd, e)
}
func (r *tcSeq) OnDecisionModelCallStart(_ context.Context, e telemetry.DecisionModelCallStartEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hook("OnDecisionModelCallStart")
	r.dMStart = append(r.dMStart, e)
}
func (r *tcSeq) OnDecisionModelCallEnd(_ context.Context, e telemetry.DecisionModelCallEndEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hook("OnDecisionModelCallEnd")
	r.dMEnd = append(r.dMEnd, e)
}
func (r *tcSeq) OnExtractStart(ctx context.Context, e telemetry.ExtractStartEvent) context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hook("OnExtractStart")
	r.eStart = append(r.eStart, e)
	return ctx
}
func (r *tcSeq) OnExtractEnd(_ context.Context, e telemetry.ExtractEndEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hook("OnExtractEnd")
	r.eEnd = append(r.eEnd, e)
}
func (r *tcSeq) OnExtractionModelCallStart(_ context.Context, e telemetry.ExtractionModelCallStartEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hook("OnExtractionModelCallStart")
	r.eMStart = append(r.eMStart, e)
}
func (r *tcSeq) OnExtractionModelCallEnd(_ context.Context, e telemetry.ExtractionModelCallEndEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hook("OnExtractionModelCallEnd")
	r.eMEnd = append(r.eMEnd, e)
}
func (r *tcSeq) OnError(_ context.Context, e telemetry.TelemetryErrorEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hook("OnError")
	r.errs = append(r.errs, e)
}

// tcOpsFailure is how a row makes the call fail.
type tcOpsFailure int

const (
	tcOpsOK            tcOpsFailure = iota
	tcOpsModelError                 // the model returns an error
	tcOpsRefusal                    // the model refuses every question / field
	tcOpsInvalidAnswer              // the model answers with a wrong type
	tcOpsDownloadError              // the state download fails (extract, before the model call)
)

type tcOpsRow struct {
	name string
	op   string // "decide" or "extract"
	fail tcOpsFailure
	// wantHooks is the TS sequence of hooks.
	wantHooks []string
}

func tcOpsRows() []tcOpsRow {
	dOK := []string{"OnDecideStart", "OnDecisionModelCallStart", "OnDecisionModelCallEnd", "OnDecideEnd"}
	eOK := []string{"OnExtractStart", "OnExtractionModelCallStart", "OnExtractionModelCallEnd", "OnExtractEnd"}
	return []tcOpsRow{
		{"decide success", "decide", tcOpsOK, dOK},
		{"decide model error", "decide", tcOpsModelError, []string{"OnDecideStart", "OnDecisionModelCallStart", "OnError"}},
		{"decide refusal", "decide", tcOpsRefusal, []string{"OnDecideStart", "OnDecisionModelCallStart", "OnError"}},
		{"decide invalid answer", "decide", tcOpsInvalidAnswer, []string{"OnDecideStart", "OnDecisionModelCallStart", "OnError"}},
		{"extract success", "extract", tcOpsOK, eOK},
		{"extract model error", "extract", tcOpsModelError, []string{"OnExtractStart", "OnExtractionModelCallStart", "OnError"}},
		{"extract refusal", "extract", tcOpsRefusal, []string{"OnExtractStart", "OnExtractionModelCallStart", "OnError"}},
		{"extract invalid answer", "extract", tcOpsInvalidAnswer, []string{"OnExtractStart", "OnExtractionModelCallStart", "OnError"}},
		{"extract download error", "extract", tcOpsDownloadError, []string{"OnExtractStart", "OnError"}},
	}
}

type tcOpsCallbacks struct {
	userStart, userEnd int
	userHeaders        map[string]string
	userState          interface{}
}

// tcOpsRun runs a row with the options and returns the recorder, the error and
// what the user callbacks saw.
func tcOpsRun(t *testing.T, row tcOpsRow, opts *telemetry.Options) (*tcSeq, *tcOpsCallbacks, error) {
	t.Helper()
	rec := &tcSeq{}
	opts.Integrations = []telemetry.TelemetryIntegration{rec}
	cb := &tcOpsCallbacks{}
	rc := map[string]interface{}{"apiKey": tcRuntimeSecret, "keep": tcRuntimeKeep}
	headers := map[string]string{"X-Secret": tcOpsHeaderSecret}
	po := map[string]interface{}{"p": map[string]interface{}{"k": tcOpsOptionsSecret}}
	state := []provider.DecisionStatePart{
		{Type: "text", Text: "hello", ProviderOptions: map[string]interface{}{"p": tcOpsOptionsSecret + "-part"}},
		{Type: "file", File: &types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: tcOpsFileURL, MediaType: "image/png"}, MediaType: "image/png"}},
	}
	download := func(_ context.Context, reqs []promptutils.DownloadRequest) ([]*promptutils.DownloadResult, error) {
		if row.fail == tcOpsDownloadError {
			return nil, errors.New("download failed")
		}
		out := make([]*promptutils.DownloadResult, len(reqs))
		for i := range reqs {
			out[i] = &promptutils.DownloadResult{Data: []byte{1, 2, 3}, MediaType: "image/png"}
		}
		return out, nil
	}
	var err error
	if row.op == "decide" {
		p := 0.9
		answer := provider.DecisionAnswer{Type: "boolean", Probability: &p}
		switch row.fail {
		case tcOpsRefusal:
			answer = provider.DecisionAnswer{Type: "refusal"}
		case tcOpsInvalidAnswer:
			answer = provider.DecisionAnswer{Type: "no-such-type"}
		}
		model := &tcDecisionModelFixed{fail: row.fail == tcOpsModelError, answer: answer}
		_, err = ai.ExperimentalDecide(context.Background(), ai.DecideOptions{
			Model: model, State: state, Telemetry: opts, RuntimeContext: rc, Headers: headers, ProviderOptions: po,
			ExperimentalDownload: download,
			Questions:            map[string]provider.DecisionQuestion{"q": {Type: "boolean", Instructions: "Yes?", Criteria: map[string]interface{}{"true": nil, "false": nil}}},
			OnStart: func(e ai.DecideOnStartEvent) {
				cb.userStart++
				cb.userHeaders = e.Headers
				cb.userState = e.State
			},
			OnEnd: func(ai.DecideOnEndEvent) { cb.userEnd++ },
		})
	} else {
		model := &testutil.MockExtractionModel{DoExtractFunc: func(context.Context, provider.ExtractionCallOptions) (*provider.ExtractionResult, error) {
			switch row.fail {
			case tcOpsModelError:
				return nil, errors.New("extract failed")
			case tcOpsRefusal:
				return &provider.ExtractionResult{Answers: map[string]provider.ExtractionAnswer{"name": {Type: "refusal"}}}, nil
			case tcOpsInvalidAnswer:
				return &provider.ExtractionResult{Answers: map[string]provider.ExtractionAnswer{"name": {Type: "no-such-type"}}}, nil
			}
			return &provider.ExtractionResult{Answers: map[string]provider.ExtractionAnswer{"name": {Type: "text", Value: "Ana"}}}, nil
		}}
		_, err = ai.ExperimentalExtract(context.Background(), ai.ExtractOptions{
			Model: model, State: state, Telemetry: opts, RuntimeContext: rc, Headers: headers, ProviderOptions: po,
			ExperimentalDownload: download, ReferenceDate: "2026-01-02", ReferenceDateSet: true,
			Fields: map[string]provider.ExtractionField{"name": {Type: "text", Instructions: "Name"}},
			OnStart: func(e ai.ExtractOnStartEvent) {
				cb.userStart++
				cb.userHeaders = e.Headers
				cb.userState = e.State
			},
			OnEnd: func(ai.ExtractOnEndEvent) { cb.userEnd++ },
		})
	}
	return rec, cb, err
}

// tcDecisionModelFixed returns one fixed answer for question "q".
type tcDecisionModelFixed struct {
	fail   bool
	answer provider.DecisionAnswer
}

func (tcDecisionModelFixed) SpecificationVersion() string     { return "v4" }
func (tcDecisionModelFixed) Provider() string                 { return "prov" }
func (tcDecisionModelFixed) ModelID() string                  { return "mod" }
func (tcDecisionModelFixed) SupportedQuestionTypes() []string { return []string{"boolean"} }
func (m *tcDecisionModelFixed) DoDecide(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error) {
	if m.fail {
		return nil, errors.New("decide failed")
	}
	return &provider.DecisionResult{Answers: map[string]provider.DecisionAnswer{"q": m.answer}}, nil
}

// TestBoundaryPaths/telemetry-decide-extract-events: sequence, ids and names.
func TestBoundaryPathsDecideExtractEvents(t *testing.T) {
	for _, row := range tcOpsRows() {
		t.Run(row.name, func(t *testing.T) {
			rec, cb, err := tcOpsRun(t, row, &telemetry.Options{})
			if (err != nil) != (row.fail != tcOpsOK) {
				t.Fatalf("err = %v, want failure = %v", err, row.fail != tcOpsOK)
			}
			rec.mu.Lock()
			defer rec.mu.Unlock()
			if !reflect.DeepEqual(rec.hooks, row.wantHooks) {
				t.Fatalf("hooks = %v, want %v (TS: start, model-call start, model-call end only after validation, end; onError for every failure after start)", rec.hooks, row.wantHooks)
			}
			var ids []string
			op, mop := "ai.decide", "ai.decide.doDecide"
			if row.op == "extract" {
				op, mop = "ai.extract", "ai.extract.doExtract"
			}
			for _, e := range rec.dStart {
				ids = append(ids, e.CallID)
				if e.OperationID != op || e.ModelProvider != "prov" && e.ModelProvider != "" {
					t.Errorf("decide start: operation %q provider %q", e.OperationID, e.ModelProvider)
				}
			}
			for _, e := range rec.eStart {
				ids = append(ids, e.CallID)
				if e.OperationID != op {
					t.Errorf("extract start: operation %q, want %q", e.OperationID, op)
				}
			}
			for _, e := range rec.dMStart {
				ids = append(ids, e.CallID)
				if e.OperationID != mop {
					t.Errorf("model call start: operation %q, want %q", e.OperationID, mop)
				}
			}
			for _, e := range rec.eMStart {
				ids = append(ids, e.CallID)
				if e.OperationID != mop {
					t.Errorf("model call start: operation %q, want %q", e.OperationID, mop)
				}
			}
			for _, e := range rec.dMEnd {
				ids = append(ids, e.CallID)
				if e.OperationID != mop {
					t.Errorf("model call end: operation %q, want %q", e.OperationID, mop)
				}
			}
			for _, e := range rec.eMEnd {
				ids = append(ids, e.CallID)
			}
			for _, e := range rec.dEnd {
				ids = append(ids, e.CallID)
				if e.OperationID != op {
					t.Errorf("end: operation %q, want %q", e.OperationID, op)
				}
			}
			for _, e := range rec.eEnd {
				ids = append(ids, e.CallID)
				if e.OperationID != op {
					t.Errorf("end: operation %q, want %q", e.OperationID, op)
				}
			}
			for _, e := range rec.errs {
				ids = append(ids, e.CallID) // TS onError({callId, error})
				if e.Error == nil {
					t.Errorf("OnError carries no error")
				}
			}
			if len(ids) == 0 || ids[0] == "" {
				t.Fatalf("no call id: %v", ids)
			}
			for _, id := range ids {
				if id != ids[0] {
					t.Errorf("call ids differ across the events of one call: %v", ids)
					break
				}
			}
			// The user callbacks: onStart always, onEnd only on success.
			wantEnd := 0
			if row.fail == tcOpsOK {
				wantEnd = 1
			}
			if cb.userStart != 1 || cb.userEnd != wantEnd {
				t.Errorf("user callbacks: start %d end %d, want 1 and %d", cb.userStart, cb.userEnd, wantEnd)
			}
		})
	}
}

// TestBoundaryPaths/telemetry-decide-extract-redaction: what the events carry.
func TestBoundaryPathsDecideExtractRedaction(t *testing.T) {
	for _, row := range tcOpsRows() {
		if row.fail != tcOpsOK && row.fail != tcOpsModelError {
			continue
		}
		t.Run(row.name, func(t *testing.T) {
			rec, cb, _ := tcOpsRun(t, row, &telemetry.Options{})
			rec.mu.Lock()
			defer rec.mu.Unlock()
			// The user callback gets the unredacted event (TS notify onStart with startEvent).
			if cb.userHeaders["X-Secret"] != tcOpsHeaderSecret {
				t.Errorf("the user OnStart callback lost its headers: %v", cb.userHeaders)
			}
			if parts, ok := cb.userState.([]provider.DecisionStatePart); !ok || len(parts) != 2 || parts[1].File.FileData.URL != tcOpsFileURL {
				t.Errorf("the user OnStart callback state was modified: %#v", cb.userState)
			}
			var starts []interface{}
			var all []tcEvent
			for _, e := range rec.eStart {
				starts = append(starts, e)
				all = append(all, tcEvent{"OnExtractStart", tcJSON(e)})
				if e.Headers != nil || len(e.ProviderOptions) != 0 {
					t.Errorf("extract start carries headers %v / provider options %v: TS toTelemetryEvent drops both", e.Headers, e.ProviderOptions)
				}
			}
			for _, e := range rec.eEnd {
				all = append(all, tcEvent{"OnExtractEnd", tcJSON(e)})
				if e.Headers != nil || len(e.ProviderOptions) != 0 {
					t.Errorf("extract end carries headers or provider options")
				}
			}
			for _, e := range rec.eMStart {
				all = append(all, tcEvent{"OnExtractionModelCallStart", tcJSON(e)})
			}
			for _, e := range rec.eMEnd {
				all = append(all, tcEvent{"OnExtractionModelCallEnd", tcJSON(e)})
			}
			_ = starts
			if row.op == "extract" {
				for _, e := range all {
					for _, secret := range []string{tcOpsHeaderSecret, tcOpsOptionsSecret, tcOpsFileURL, tcRuntimeSecret, tcRuntimeKeep} {
						if strings.Contains(e.json, secret) {
							t.Errorf("%s carries %q:\n%s", e.hook, secret, e.json)
						}
					}
					// The state hook events must still carry the shape: the text part and the redaction marker.
					if !strings.Contains(e.json, "hello") {
						t.Errorf("%s lost the text part of the state:\n%s", e.hook, e.json)
					}
				}
				return
			}
			// Decide: TS's dispatcher passes headers and provider options through and does not touch the state.
			for _, e := range rec.dStart {
				// Go redacts credential header values (round 115): the name stays.
				if v, ok := e.Headers["X-Secret"]; !ok || v != "[redacted]" {
					t.Errorf("decide start headers: want X-Secret kept with a redacted value: %v", e.Headers)
				}
				if len(e.ProviderOptions) == 0 {
					t.Errorf("decide start lost its provider options (TS keeps them)")
				}
				if strings.Contains(tcJSON(e), tcRuntimeSecret) || strings.Contains(tcJSON(e), tcRuntimeKeep) {
					t.Errorf("decide start carries a runtime value although none is included:\n%s", tcJSON(e))
				}
			}
		})
	}
}

// tcHasDecisionProbability compares structured output values, so clock
// timestamps in the event cannot match a model answer by substring.
func tcHasDecisionProbability(value interface{}) bool {
	switch v := value.(type) {
	case []interface{}:
		for _, item := range v {
			if tcHasDecisionProbability(item) {
				return true
			}
		}
	case map[string]interface{}:
		for _, item := range v {
			if tcHasDecisionProbability(item) {
				return true
			}
		}
	case float64:
		return v == 0.9
	case string:
		var decoded interface{}
		if json.Unmarshal([]byte(v), &decoded) == nil {
			return tcHasDecisionProbability(decoded)
		}
	}
	return false
}

// TestBoundaryPaths/telemetry-decide-extract-record: recordInputs / recordOutputs / isEnabled.
func TestBoundaryPathsDecideExtractRecord(t *testing.T) {
	no := false
	for _, op := range []string{"decide", "extract"} {
		row := tcOpsRow{name: op + " success", op: op}
		t.Run(op+"/recordInputs false", func(t *testing.T) {
			rec, _, _ := tcOpsRun(t, row, &telemetry.Options{RecordInputs: &no})
			rec.mu.Lock()
			defer rec.mu.Unlock()
			if len(rec.hooks) != 4 {
				t.Fatalf("hooks = %v, want the four lifecycle hooks (recordInputs does not turn events off)", rec.hooks)
			}
			var js []string
			for _, e := range rec.dStart {
				js = append(js, tcJSON(e))
				if len(e.ProviderOptions) != 0 {
					t.Errorf("decide start provider options not emptied: %v", e.ProviderOptions)
				}
			}
			for _, e := range rec.dMStart {
				js = append(js, tcJSON(e))
			}
			for _, e := range rec.eStart {
				js = append(js, tcJSON(e))
				if e.ReferenceDate != "" || e.ReferenceDateSet {
					t.Errorf("extract start referenceDate not cleared: %q", e.ReferenceDate)
				}
			}
			for _, e := range rec.eMStart {
				js = append(js, tcJSON(e))
			}
			for _, j := range js {
				for _, in := range []string{"hello", "Yes?", "Name", "2026-01-02", tcOpsOptionsSecret} {
					if strings.Contains(j, in) {
						t.Errorf("recordInputs=false: event still carries input %q:\n%s", in, j)
					}
				}
			}
			// outputs are still recorded
			var out []string
			for _, e := range rec.dEnd {
				out = append(out, tcJSON(e))
			}
			for _, e := range rec.eEnd {
				out = append(out, tcJSON(e))
			}
			for _, j := range out {
				if !strings.Contains(j, "Ana") && op == "extract" {
					t.Errorf("recordInputs=false removed the answers (outputs are still recorded):\n%s", j)
				}
			}
		})
		t.Run(op+"/recordOutputs false", func(t *testing.T) {
			rec, _, _ := tcOpsRun(t, row, &telemetry.Options{RecordOutputs: &no})
			rec.mu.Lock()
			defer rec.mu.Unlock()
			var js []string
			var decisionOutputs []interface{}
			for _, e := range rec.dEnd {
				js = append(js, tcJSON(e))
				decisionOutputs = append(decisionOutputs, e.Answers, e.Response, e.ProviderMetadata)
				if len(e.Answers.(map[string]provider.DecisionAnswer)) != 0 {
					t.Errorf("decide end answers not emptied: %v", e.Answers)
				}
			}
			for _, e := range rec.dMEnd {
				decisionOutputs = append(decisionOutputs, e.Answers, e.Response, e.ProviderMetadata)
				js = append(js, tcJSON(e))
			}
			for _, e := range rec.eEnd {
				js = append(js, tcJSON(e))
			}
			for _, e := range rec.eMEnd {
				js = append(js, tcJSON(e))
			}
			if len(js) != 2 {
				t.Fatalf("end events = %d, want 2 (recordOutputs does not turn events off)", len(js))
			}
			for _, j := range js {
				if strings.Contains(j, "Ana") {
					t.Errorf("recordOutputs=false: event still carries extraction output:\n%s", j)
				}
			}
			data, err := json.Marshal(decisionOutputs)
			if err != nil {
				t.Fatal(err)
			}
			var outputs interface{}
			if err := json.Unmarshal(data, &outputs); err != nil {
				t.Fatal(err)
			}
			if tcHasDecisionProbability(outputs) {
				t.Errorf("recordOutputs=false: event still carries the decision probability: %s", data)
			}
		})
		// TS filterTelemetryEvent: when inputs or outputs are hidden, the error
		// of an onError event becomes "AI SDK operation failed" (it may carry either).
		for _, hide := range []string{"recordInputs", "recordOutputs"} {
			t.Run(op+"/"+hide+" false/error text", func(t *testing.T) {
				o := &telemetry.Options{}
				if hide == "recordInputs" {
					o.RecordInputs = &no
				} else {
					o.RecordOutputs = &no
				}
				rec, _, err := tcOpsRun(t, tcOpsRow{name: op + " model error", op: op, fail: tcOpsModelError}, o)
				if err == nil {
					t.Fatal("want an error")
				}
				rec.mu.Lock()
				defer rec.mu.Unlock()
				if len(rec.errs) != 1 {
					t.Fatalf("OnError events = %d, want 1", len(rec.errs))
				}
				if got := rec.errs[0].Error; got == nil || got.Error() != "AI SDK operation failed" {
					t.Errorf("OnError error = %v, want \"AI SDK operation failed\" (TS replaces it when inputs or outputs are hidden)", got)
				}
			})
		}
		t.Run(op+"/isEnabled false", func(t *testing.T) {
			rec, cb, err := tcOpsRun(t, row, &telemetry.Options{IsEnabled: &no})
			if err != nil {
				t.Fatal(err)
			}
			rec.mu.Lock()
			defer rec.mu.Unlock()
			if len(rec.hooks) != 0 {
				t.Errorf("isEnabled=false: hooks = %v, want none", rec.hooks)
			}
			if cb.userStart != 1 || cb.userEnd != 1 {
				t.Errorf("isEnabled=false must not silence the user callbacks: %d, %d", cb.userStart, cb.userEnd)
			}
		})
	}
}
