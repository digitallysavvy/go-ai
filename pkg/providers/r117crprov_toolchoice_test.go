package providers_test

// Round 117 CR phase, slice crprov, item 1. Ruling: a tool choice that names a
// tool that is not in the tool list, or an empty tool name, is an ERROR with
// zero requests in every provider (a restriction the caller wrote is never
// silently dropped). Cross product: provider x constructor x generate / stream
// x {named tool present, absent, empty name, provider-defined tool present by
// its name, name differing only in case}.
// R117_CRPROV_TC_TSV=<file> writes every violating row.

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

type r117crprovTCShape struct {
	name     string
	tc       types.ToolChoice
	mustFail bool
	pd       bool // add a provider-defined tool named pdx
	pdPrefix bool // ... named "<dir>.pdx" (the Go spelling of a provider tool), chosen as "pdx"
}

func r117crprovTCShapes() []r117crprovTCShape {
	return []r117crprovTCShape{
		{"present", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "t1"}, false, false, false},
		{"absent", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "zzz"}, true, false, false},
		{"empty-name", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: ""}, true, false, false},
		{"case-differs", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "T1"}, true, false, false},
		{"provider-defined", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "pdx"}, false, true, false},
		{"provider-defined-prefixed", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "pdx"}, false, true, true},
		{"provider-defined-case", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "PDX"}, true, true, true},
	}
}

func r117crprovTCRun(rig *r116rig, dir string, m provider.LanguageModel, sh r117crprovTCShape, noChoice, stream bool) (reqs int, bodies string, warns int, err error) {
	rig.srv.mu.Lock()
	rig.srv.reqs = nil
	rig.srv.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	tools := []types.Tool{
		{Name: "t1", Description: "d", Parameters: map[string]interface{}{"type": "object"}},
		{Name: "t2", Description: "d", Parameters: map[string]interface{}{"type": "object"}},
	}
	if sh.pd {
		name := "pdx"
		if sh.pdPrefix {
			name = dir + ".pdx"
		}
		tools = append(tools, types.Tool{Type: types.ToolTypeProviderDefined, ProviderID: dir + ".pdx", Name: name})
	}
	opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}, Tools: tools}
	if !noChoice {
		opts.ToolChoice = sh.tc
	}
	pnc, hang := confGuard("tc", 8*time.Second, func() {
		if stream {
			st, e := m.DoStream(ctx, opts)
			if e != nil {
				err = e
				return
			}
			for i := 0; i < 200; i++ {
				ch, nerr := st.Next()
				if nerr != nil || ch == nil {
					break
				}
				warns += len(ch.Warnings)
			}
			_ = st.Close()
			return
		}
		res, e := m.DoGenerate(ctx, opts)
		err = e
		if res != nil {
			warns = len(res.Warnings)
		}
	})
	if pnc != "" || hang != "" {
		err = fmt.Errorf("PANIC/HANG %s %s", pnc, hang)
	}
	reqs = len(rig.srv.Requests())
	bodies = r116normBodies(confBodies(rig.srv.Requests()))
	return
}

// providers with no tool support at all: the tool choice is a warning there.
func r117crprovTCNoTools(dir string) bool {
	switch dir {
	case "perplexity", "prodia", "replicate":
		return true
	}
	return false
}

func TestR117crprovToolChoiceNamedToolMustExist(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider")
	}
	var rows []string
	checked := 0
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
		for _, ctor := range []string{"LanguageModel", "ChatModel", "ResponsesModel", "Interactions", "AnthropicModel", "DeepSeekModel", "ConversationModel"} {
			mt := reflect.ValueOf(rig.p).MethodByName(ctor)
			if !mt.IsValid() || mt.Type().NumIn() != 1 {
				continue
			}
			func() {
				defer func() { _ = recover() }()
				out := mt.Call([]reflect.Value{reflect.ValueOf("m")})
				if lm, _ := out[0].Interface().(provider.LanguageModel); lm != nil && (len(out) < 2 || out[1].IsNil()) {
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
				for _, sh := range r117crprovTCShapes() {
					breqs, base, _, _ := r117crprovTCRun(rig, dir, nm.lm, sh, true, stream)
					if breqs == 0 {
						continue
					}
					checked++
					reqs, bodies, warns, err := r117crprovTCRun(rig, dir, nm.lm, sh, false, stream)
					row := func(why string) {
						rows = append(rows, fmt.Sprintf("%s\t%s\t%s\t%s", dir, mode, sh.name, why))
					}
					if strings.HasPrefix(fmt.Sprint(err), "PANIC/HANG") {
						row(fmt.Sprint(err))
						continue
					}
					if r117crprovTCNoTools(dir) {
						continue
					}
					switch {
					case sh.mustFail:
						if err == nil || reqs != 0 {
							row(fmt.Sprintf("want error with zero requests; err=%v reqs=%d", err != nil, reqs))
						}
					case err != nil && reqs == 0:
						// a provider-defined tool this provider does not know: an error is fine
					case warns > 0:
					case dir == "xai" && sh.pd && !stream && !sh.mustFail:
						// resolveXAIResponsesToolChoice warns (the API cannot force a server-side tool); the
						// warning is lost behind the fake server's unparsable generate reply (the stream row sees it)
					case bodies == base:
						row("IDENTICAL to no tool choice, no warning")
					}
				}
			}
		}
		rig.stop()
	}
	sort.Strings(rows)
	if out := os.Getenv("R117_CRPROV_TC_TSV"); out != "" {
		_ = os.WriteFile(out, []byte(strings.Join(rows, "\n")+"\n"), 0o644)
	}
	t.Logf("%d cells checked, %d rows", checked, len(rows))
	if len(rows) > 0 {
		t.Errorf("%d violations; first: %s", len(rows), rows[0])
	}
}
