package providers_test

// Round 118, verifier slice providers. Contract: for every provider directory x
// language-model constructor x generate / stream x tool list {none, two tools} x
// tool choice {named missing, named empty, unknown type, tool-typed but empty
// name with a stray name, required / none / auto}: the call either fails with
// zero requests, or the request body differs from the no-choice request (the
// choice reached the wire / was honoured), or a warning was returned. A choice
// the caller wrote that vanishes without error, difference or warning is a
// silently dropped restriction. R118_PROV_TC_TSV=<file> writes the full table
// (dir, mode, tools, choice, outcome) for the v0.5.3 comparison.

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r118provTCChoice struct {
	name string
	tc   types.ToolChoice
	// restrictive: the choice restricts the model (a drop is a defect when a
	// tool list is present).
	restrictive bool
}

func r118provTCChoices() []r118provTCChoice {
	return []r118provTCChoice{
		{"tool-missing", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "zzz"}, true},
		{"tool-empty", types.ToolChoice{Type: types.ToolChoiceTool}, true},
		{"unknown-type", types.ToolChoice{Type: "bogus"}, true},
		{"unknown-type-named", types.ToolChoice{Type: "Tool", ToolName: "t1"}, true},
		{"required", types.ToolChoice{Type: types.ToolChoiceRequired}, true},
		{"none", types.ToolChoice{Type: types.ToolChoiceNone}, false},
		{"auto", types.ToolChoice{Type: types.ToolChoiceAuto}, false},
		{"stray-name", types.ToolChoice{Type: types.ToolChoiceAuto, ToolName: "zzz"}, false},
	}
}

func TestR118providersToolChoiceMatrix(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider")
	}
	var table, bad []string
	cells := 0
	for _, dir := range confRegistryDirs(t) {
		if _, ok := confProviderCtors[dir]; !ok {
			continue
		}
		rig, err := r116newRig(dir)
		if err != nil {
			continue
		}
		type namedModel struct {
			ctor string
			lm   provider.LanguageModel
		}
		var models []namedModel
		// Every method of the provider with the shape (string) (provider.LanguageModel, error)
		// is a constructor of this matrix: generated from the method set, so a new
		// constructor (or a new provider) cannot skip it.
		lmType := reflect.TypeOf((*provider.LanguageModel)(nil)).Elem()
		pt := reflect.TypeOf(rig.p)
		for i := 0; i < pt.NumMethod(); i++ {
			mt := pt.Method(i)
			ft := mt.Type // receiver is the first parameter
			if ft.NumIn() != 2 || ft.In(1).Kind() != reflect.String || ft.NumOut() != 2 || !ft.Out(0).Implements(lmType) {
				continue
			}
			ctor := mt.Name
			func() {
				defer func() { _ = recover() }()
				out := reflect.ValueOf(rig.p).Method(i).Call([]reflect.Value{reflect.ValueOf("m")})
				if lm, _ := out[0].Interface().(provider.LanguageModel); lm != nil && !confIsNil(lm) && out[1].IsNil() {
					models = append(models, namedModel{ctor, lm})
				}
			}()
		}
		for _, nm := range models {
			for _, stream := range []bool{false, true} {
				mode := nm.ctor + "/generate"
				if stream {
					mode = nm.ctor + "/stream"
				}
				for _, withTools := range []bool{false, true} {
					tl := "no-tools"
					if withTools {
						tl = "tools"
					}
					base := r118provTCRun(rig, nm.lm, withTools, nil, stream)
					if base.reqs == 0 {
						continue
					}
					for _, ch := range r118provTCChoices() {
						tc := ch.tc
						got := r118provTCRun(rig, nm.lm, withTools, &tc, stream)
						cells++
						outcome := "wire-differs"
						switch {
						case strings.HasPrefix(got.errText, "PANIC/HANG"):
							outcome = got.errText
						case got.err && got.reqs == 0:
							outcome = "error-zero-requests"
						case got.warns > 0:
							outcome = "warning"
						case got.bodies == base.bodies:
							outcome = "DROPPED-silently"
						}
						table = append(table, fmt.Sprintf("%s\t%s\t%s\t%s\t%s", dir, mode, tl, ch.name, outcome))
						row := table[len(table)-1]
						switch {
						case strings.HasPrefix(outcome, "PANIC"):
							bad = append(bad, row)
						case !withTools:
							// documented: with no tools nothing is checked (TS returns before the switch)
						case ch.name == "tool-missing" || ch.name == "tool-empty" || ch.name == "unknown-type" || ch.name == "unknown-type-named":
							if outcome == "error-zero-requests" {
								break
							}
							switch {
							case r118provTCNoChoiceProvider[dir] || r118provTCNoToolCtor[nm.ctor]:
								// the model has no tool choice on the wire at all (warns or has no tools)
							case r118provTCSendsUnknown[dir] && strings.HasPrefix(ch.name, "unknown-type"):
								// TS sends a choice type it does not know as given (migration entry unknown-tool-choice-type)
							default:
								bad = append(bad, row)
							}
						case ch.name == "required" && outcome == "DROPPED-silently" && !stream && r118provTCWarnsOnStreamOnly[nm.ctor]:
							// see r118provTCWarnsOnStreamOnly
						case ch.name == "required" && outcome == "DROPPED-silently" && !r118provTCNoChoiceProvider[dir] && !r118provTCNoToolCtor[nm.ctor]:
							bad = append(bad, row)
						}
					}
				}
			}
		}
		rig.stop()
	}
	sort.Strings(table)
	sort.Strings(bad)
	if out := os.Getenv("R118_PROV_TC_TSV"); out != "" {
		_ = os.WriteFile(out, []byte(strings.Join(table, "\n")+"\n"), 0o644)
	}
	t.Logf("%d cells, %d flagged", cells, len(bad))
	if len(bad) > 0 {
		t.Errorf("%d flagged; first: %s", len(bad), strings.Join(bad[:min(len(bad), 40)], "\n"))
	}
}

// The legacy completion models of the OpenAI-compatible providers have no tools at all.
var r118provTCNoToolCtor = map[string]bool{"CompletionModel": true, "Completion": true}

// Agent models cannot carry a tool choice (it lives in generation_config); the warning that
// says so is on the stream rows, and lost behind the canned reply the generate call cannot parse.
var r118provTCWarnsOnStreamOnly = map[string]bool{"InteractionsAgent": true, "InteractionsManagedAgent": true}

// Providers whose model sends no tool choice: perplexity (Agent API picks tools;
// warns), prodia (no tools; warns), replicate (no tools).
var r118provTCNoChoiceProvider = map[string]bool{"perplexity": true, "prodia": true, "replicate": true}

// Providers that send a tool choice type they do not know as given, as TS does.
var r118provTCSendsUnknown = map[string]bool{"openresponses": true, "quiverai": true}

type r118provTCOut struct {
	err     bool
	errText string
	reqs    int
	bodies  string
	warns   int
}

func r118provTCRun(rig *r116rig, lm provider.LanguageModel, withTools bool, tc *types.ToolChoice, stream bool) (o r118provTCOut) {
	rig.srv.mu.Lock()
	rig.srv.reqs = nil
	rig.srv.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}}
	if withTools {
		opts.Tools = []types.Tool{
			{Name: "t1", Description: "d", Parameters: map[string]interface{}{"type": "object"}},
			{Name: "t2", Description: "d", Parameters: map[string]interface{}{"type": "object"}},
		}
	}
	if tc != nil {
		opts.ToolChoice = *tc
	}
	var err error
	pnc, hang := confGuard("tc118", 8*time.Second, func() {
		if stream {
			st, e := lm.DoStream(ctx, opts)
			if e != nil {
				err = e
				return
			}
			for i := 0; i < 200; i++ {
				ch, nerr := st.Next()
				if nerr != nil || ch == nil {
					break
				}
				o.warns += len(ch.Warnings)
			}
			_ = st.Close()
			return
		}
		res, e := lm.DoGenerate(ctx, opts)
		err = e
		if res != nil {
			o.warns = len(res.Warnings)
		}
	})
	if pnc != "" || hang != "" {
		o.err, o.errText = true, "PANIC/HANG "+pnc+hang
	} else if err != nil {
		o.err = true
	}
	o.reqs = len(rig.srv.Requests())
	o.bodies = r116normBodies(confBodies(rig.srv.Requests()))
	return o
}
