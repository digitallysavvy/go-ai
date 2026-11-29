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
	"fmt"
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

// tcJSON is the JSON of an event without its Settings pointer (settings hold
// the integration itself).
func tcJSON(e interface{}) string {
	v := reflect.New(reflect.TypeOf(e)).Elem()
	v.Set(reflect.ValueOf(e))
	if f := v.FieldByName("Settings"); f.IsValid() && f.CanSet() {
		f.Set(reflect.Zero(f.Type()))
	}
	data, err := json.Marshal(v.Interface())
	if err != nil {
		// A field JSON cannot carry (a function): fall back to the Go syntax of
		// the contexts only, which is what the boundary is about.
		return fmt.Sprintf("%+v", v.Interface())
	}
	return string(data)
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
}

// tcUncovered lists event types that carry a context but are not produced by a
// GenerateText / StreamText run; each needs its own path (remaining work).
var tcUncovered = map[string]string{}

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
