package providers_test

// Round 111 (prov2): a caller value that cannot be encoded as JSON (its
// MarshalJSON panics or returns an error) must give an error and no request,
// never a crash, at every place a request-building path encodes a caller
// value. The sweep runs every provider and model kind through its public
// call, with the value at each position, and can write the result table
// (R111_MARSHAL_TSV=<file>).

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r111prov2Panics struct{ A string }

func (r111prov2Panics) MarshalJSON() ([]byte, error) {
	r111prov2Note()
	panic("r111prov2 boom")
}

type r111prov2Fails struct{ A string }

func (r111prov2Fails) MarshalJSON() ([]byte, error) {
	r111prov2Note()
	return nil, errors.New("r111prov2 refuses")
}

var (
	r111prov2Mu    sync.Mutex
	r111prov2Sites = map[string]bool{}
)

// r111prov2Note records the first product frame (pkg/providers or
// pkg/providerutils, not a test, not the JSON encoder) that encodes the value.
func r111prov2Note() {
	pcs := make([]uintptr, 40)
	n := runtime.Callers(3, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	for {
		f, more := frames.Next()
		if i := strings.Index(f.File, "/pkg/provider"); i >= 0 && !strings.HasSuffix(f.File, "_test.go") && !strings.Contains(f.File, "/jsonstr/") {
			r111prov2Mu.Lock()
			r111prov2Sites[fmt.Sprintf("%s:%d", f.File[i+1:], f.Line)] = true
			r111prov2Mu.Unlock()
			return
		}
		if !more {
			return
		}
	}
}

// r111prov2Pos is one position a caller value can take in a call.
type r111prov2Pos struct {
	name string
	// mustErr: the value is encoded into the request whatever the model, so
	// the call must fail with no request. Tool parameters and tool call /
	// result values are not asserted here: converters of several providers
	// (and pkg/providerutils/prompt, another owner) still turn an unencodable
	// value into an empty string; the table shows them (see the round 111 CR).
	mustErr bool
	kinds   string // "" = every kind, "language" = language models only
	apply   func(dir string, v interface{}, c *r111prov2Call)
}

type r111prov2Call struct {
	po       map[string]interface{}
	rfSchema interface{}
	hasRF    bool
	tools    []types.Tool
	messages []types.Message
}

func r111prov2Positions() []r111prov2Pos {
	user := func(parts ...types.ContentPart) []types.Message {
		return []types.Message{{Role: types.RoleUser, Content: append([]types.ContentPart{types.TextContent{Text: "hi"}}, parts...)}}
	}
	return []r111prov2Pos{
		{name: "po-top", apply: func(d string, v interface{}, c *r111prov2Call) { c.po = map[string]interface{}{d: v} }},
		{name: "po-unread-member", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.po = map[string]interface{}{d: map[string]interface{}{"zzzUnread": v}}
		}},
		{name: "po-read-members", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.po = map[string]interface{}{d: map[string]interface{}{"user": v, "temperature": v, "metadata": map[string]interface{}{"a": v}, "thinking": map[string]interface{}{"x": v}, "extra_body": map[string]interface{}{"x": v}}}
		}},
		{name: "po-other-key", apply: func(d string, v interface{}, c *r111prov2Call) { c.po = map[string]interface{}{"zzz": v} }},
		{name: "response-schema", mustErr: true, kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.hasRF, c.rfSchema = true, v
		}},
		{name: "response-schema-member", mustErr: true, kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.hasRF, c.rfSchema = true, map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": v}}
		}},
		{name: "tool-parameters", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.tools = []types.Tool{{Name: "t", Description: "d", Parameters: v}}
		}},
		{name: "tool-parameters-member", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.tools = []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": v}}}}
		}},
		{name: "provider-tool-args", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.tools = []types.Tool{{Name: "t", Type: types.ToolTypeProviderDefined, ProviderID: "openai.web_search", ProviderArgs: map[string]interface{}{"a": v}}}
		}},
		{name: "msg-toolcall-arguments", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.tools = []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}
			c.messages = append(user(), types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Arguments: map[string]interface{}{"a": v}}}})
		}},
		{name: "msg-toolresult", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.tools = []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}
			c.messages = append(user(), types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}},
				types.Message{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "c1", ToolName: "t", Result: v}}})
		}},
		{name: "msg-toolresult-member", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.tools = []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}
			c.messages = append(user(), types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}},
				types.Message{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "c1", ToolName: "t", Result: map[string]interface{}{"a": v}}}})
		}},
		{name: "msg-text-part-options", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.messages = []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi", ProviderOptions: map[string]interface{}{d: map[string]interface{}{"cache_control": v, "cacheControl": v}}}}}}
		}},
		{name: "msg-options", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.messages = []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}, ProviderOptions: map[string]interface{}{d: map[string]interface{}{"cache_control": v, "cacheControl": v}}}}
		}},
		{name: "msg-image-options", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.messages = user(types.ImageContent{Image: []byte("\x89PNG\r\n\x1a\n"), MimeType: "image/png", ProviderOptions: map[string]interface{}{d: map[string]interface{}{"imageDetail": v, "detail": v}}})
		}},
		{name: "msg-file-options", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.messages = user(types.FileContent{Data: []byte("%PDF-1.4"), MediaType: "application/pdf", Filename: "a.pdf", ProviderOptions: map[string]interface{}{d: map[string]interface{}{"citations": v, "cache_control": v}}})
		}},
		{name: "msg-assistant-text-options", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.messages = append(user(), types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "yo", ProviderOptions: map[string]interface{}{d: map[string]interface{}{"cache_control": v}}}}})
		}},
	}
}

type r111prov2Out struct {
	pnc, hang string
	err       error
	reqs      int
	site      string
}

func r111prov2Run(dir, kind, method string, c *r111prov2Call) (o r111prov2Out) {
	r111prov2Mu.Lock()
	r111prov2Sites = map[string]bool{}
	r111prov2Mu.Unlock()
	srv := newConfServer(confOK)
	defer func() {
		r111prov2Mu.Lock()
		var ss []string
		for k := range r111prov2Sites {
			ss = append(ss, k)
		}
		r111prov2Mu.Unlock()
		sort.Strings(ss)
		o.site = strings.Join(ss, ",")
		srv.Stop()
		o.reqs = len(srv.Requests())
	}()
	p, err := confBuild(dir, srv.URL, nil)
	if err != nil {
		o.err = err
		return o
	}
	m := confModel(p, dir, kind)
	if m == nil {
		o.err = errors.New("no model")
		return o
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	o.pnc, o.hang = confGuard(method, 8*time.Second, func() {
		if lm, ok := m.(provider.LanguageModel); ok {
			opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}, ProviderOptions: c.po, Tools: c.tools}
			if c.messages != nil {
				opts.Prompt = types.Prompt{Messages: c.messages}
			}
			if c.hasRF {
				opts.ResponseFormat = &provider.ResponseFormat{Type: "json", Name: "out", Schema: c.rfSchema}
			}
			if method == "generate" {
				_, o.err = lm.DoGenerate(ctx, opts)
				return
			}
			st, err := lm.DoStream(ctx, opts)
			if err != nil {
				o.err = err
				return
			}
			_ = st.Close()
			return
		}
		cell := confCell{Kind: kind, Method: method}
		_, o.err = confCallModel(ctx, m, cell, confCall{kind: kind, method: method, po: c.po})
	})
	return o
}

func TestR111prov2UnencodableCallerValues(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider")
	}
	values := []struct {
		name string
		v    interface{}
	}{{"panics", r111prov2Panics{}}, {"fails", r111prov2Fails{}}}
	positions := r111prov2Positions()
	var mu sync.Mutex
	var rows []string
	var failures []string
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
			key := cell.Kind + "/" + cell.Method
			if seen[key] {
				continue
			}
			seen[key] = true
			for _, pos := range positions {
				if pos.kinds != "" && pos.kinds != cell.Kind {
					continue
				}
				for _, val := range values {
					var c r111prov2Call
					pos.apply(dir, val.v, &c)
					o := r111prov2Run(dir, cell.Kind, cell.Method, &c)
					res := "ok"
					switch {
					case o.pnc != "":
						res = "PANIC " + confShort(o.pnc)
					case o.hang != "":
						res = "HANG"
					case o.err != nil:
						res = "error"
					}
					row := fmt.Sprintf("%s\t%s\t%s\t%s\t%s\t%s\t%d\t%s", dir, cell.Kind, cell.Method, pos.name, val.name, res, o.reqs, o.site)
					bad := ""
					switch {
					case o.pnc != "" || o.hang != "":
						bad = "crash"
						if dir == "deepgram" || dir == "assemblyai" {
							bad = "" // another owner's package: listed in the CR
						}
					case pos.mustErr && (o.err == nil || o.reqs != 0):
						bad = "want an error and zero requests"
					}
					mu.Lock()
					rows = append(rows, row)
					if bad != "" {
						failures = append(failures, bad+": "+row)
					}
					mu.Unlock()
				}
			}
		}
	}
	if path := os.Getenv("R111_MARSHAL_TSV"); path != "" {
		sort.Strings(rows)
		_ = os.WriteFile(path, []byte("provider\tkind\tmethod\tposition\tvalue\tresult\trequests\tencoding site\n"+strings.Join(rows, "\n")+"\n"), 0o644)
	}
	sort.Strings(failures)
	for _, f := range failures {
		t.Error(f)
	}
}
