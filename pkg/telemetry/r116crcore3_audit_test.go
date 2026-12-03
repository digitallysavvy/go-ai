package telemetry

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116 crcore3, item 1: the redaction entry points that walk Go values
// (redactCredentials: redactStructValue / redactAnyValue / redactStepsValue /
// redactMetadataValue / redactToolsValue / redactCallProviderOptions /
// redactHeaderMap / redactErrorValue; mapTools and the JSON-tree pipeline
// under redactValue; walkKinds) are each given a credential at every
// position of a generated set of holder types (r116crcore3_fam*_test.go): an
// embedded UNEXPORTED struct or pointer at one and two levels, pointers, arrays,
// slices, maps with struct values, interfaces holding structs by value or by
// pointer, unexported fields exposed by an accessor or a MarshalJSON, named
// containers. The credential must be gone from every string the subscriber
// can reach, non-credential members keep their values, a holder keeps its Go
// type, and the caller's value is never modified.

type r116c3Event struct {
	Tools           any
	StepTools       []types.Tool
	Request         any
	Response        any
	FinalResponse   any
	ProviderOptions map[string]any
	Headers         map[string]string
	RequestHeaders  map[string][]string
	Steps           []types.StepResult
	FinalStep       *types.StepResult
	Error           error
}

// the same event embedded in an unexported struct, and a named event type
type r116c3baseEvent struct {
	Tools           any
	Request         any
	ProviderOptions map[string]any
	Headers         map[string]string
	Error           error
}
type r116c3HiddenEvent struct {
	r116c3baseEvent
	Name string
}
type r116c3HiddenPtrEvent struct {
	*r116c3baseEvent
	Name string
}
type r116c3NamedEvent r116c3Event

func r116c3Secret() string { return r115redactMarker }

func r116c3Dump(v any) string {
	lines := strings.Split(r115redactNormalize(r115redactDump(v)), "\n")
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func r116c3HasSecret(v any) bool { return strings.Contains(r116c3Dump(v), r115redactMarker) }

func r116c3ToolMCP() types.Tool {
	return types.Tool{Name: "mcp-tool", Type: types.ToolTypeProviderDefined, ProviderID: "openai.mcp",
		ProviderArgs: map[string]any{"server_url": "https://x", "authorization": r116c3Secret(), "headers": map[string]any{"X-Key": r116c3Secret()}}}
}

func r116c3ToolShell() types.Tool {
	return types.Tool{Name: "shell-tool", Type: types.ToolTypeProviderDefined, ProviderID: "openai.shell",
		ProviderOptions: map[string]any{"network_policy": map[string]any{"domain_secrets": []any{map[string]any{"domain": "d", "value": r116c3Secret()}}}}}
}

func r116c3Body() map[string]any {
	return map[string]any{"model": "m", "tools": []any{map[string]any{"type": "mcp", "server_label": "l", "authorization": r116c3Secret()}}}
}

func r116c3Defs() any {
	return []any{map[string]any{"type": "provider", "name": "m", "id": "openai.mcp", "args": map[string]any{"authorization": r116c3Secret(), "headers": map[string]any{"K": r116c3Secret()}}}}
}

func r116c3ToolsList() any { return r116c3Body()["tools"] }

func r116c3Byok() map[string]any { return map[string]any{"apiKey": r116c3Secret()} }

// rootHas reports whether the holder's JSON form is an object with key (the
// positions whose rule is a path from a root need a holder with that shape).
func r116c3RootHas(h any, key string, plain any) bool {
	enc, err := json.Marshal(h)
	if err != nil {
		return false
	}
	want, _ := json.Marshal(plain)
	if key == "" { // a list root: the holder is the list
		return string(enc) == string(want)
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(enc, &m) != nil {
		return false
	}
	return string(m[key]) == string(want)
}

func r116c3Names(m map[string]any) []string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

type r116c3Check struct {
	name string
	run  func(t *testing.T, holder any) (out any, in any)
}

// each holder x each position
func TestR116crcore3HolderKindsEveryPosition(t *testing.T) {
	type position struct {
		name    string
		holders map[string]any
		place   func(h any) r116c3Event
		// typed: the holder keeps its Go type; shaped: the holder's JSON form must be an object with key
		typed bool
		shape string
		plain any
		get   func(e r116c3Event) any
	}
	toolsGet := func(e r116c3Event) any { return e.Tools }
	var positions []position
	for _, tc := range []struct {
		n string
		x types.Tool
	}{{"tool mcp args", r116c3ToolMCP()}, {"tool shell options", r116c3ToolShell()}} {
		positions = append(positions,
			position{name: "Tools any / " + tc.n, holders: r116c3HoldersA(tc.x), typed: true,
				place: func(h any) r116c3Event { return r116c3Event{Tools: h} }, get: toolsGet},
			position{name: "Request any / body tool / " + tc.n, holders: r116c3HoldersA(tc.x), typed: true,
				place: func(h any) r116c3Event {
					return r116c3Event{Request: types.StepRequest{Body: h}}
				}, get: func(e r116c3Event) any { return e.Request }})
	}
	positions = append(positions,
		position{name: "Tools any / tool list", holders: r116c3HoldersA([]types.Tool{r116c3ToolMCP(), r116c3ToolShell()}), typed: true,
			place: func(h any) r116c3Event { return r116c3Event{Tools: h} }, get: toolsGet},
		position{name: "Tools any / JSON definitions", holders: r116c3HoldersA(r116c3Defs()), plain: r116c3Defs(),
			place: func(h any) r116c3Event { return r116c3Event{Tools: h} }, get: toolsGet},
		position{name: "Request.Body / wire body", holders: r116c3HoldersA(r116c3ToolsList()), shape: "tools", plain: r116c3ToolsList(),
			place: func(h any) r116c3Event { return r116c3Event{Request: types.StepRequest{Body: h}} },
			get:   func(e r116c3Event) any { return e.Request }},
		position{name: "Response.Body / wire body", holders: r116c3HoldersA(r116c3ToolsList()), shape: "tools", plain: r116c3ToolsList(),
			place: func(h any) r116c3Event { return r116c3Event{Response: types.StepResponse{Body: h}} },
			get:   func(e r116c3Event) any { return e.Response }},
		position{name: "ProviderOptions.gateway / byok", holders: r116c3HoldersB(r116c3Byok()), shape: "byok", plain: r116c3Byok(),
			place: func(h any) r116c3Event { return r116c3Event{ProviderOptions: map[string]any{"gateway": h}} },
			get:   func(e r116c3Event) any { return e.ProviderOptions }},
		position{name: "Request.Body / byok under providerOptions", holders: r116c3HoldersB(r116c3Byok()), shape: "byok", plain: r116c3Byok(),
			place: func(h any) r116c3Event {
				return r116c3Event{Request: types.StepRequest{Body: map[string]any{"providerOptions": map[string]any{"gateway": h}}}}
			},
			get: func(e r116c3Event) any { return e.Request }},
	)
	// metadata structs held by every holder (Request / Response are `any`
	// in some events), credential header + body tools
	meta := types.StepResponse{Body: r116c3Body(), Headers: map[string]string{"Set-Cookie": r116c3Secret(), "X-Keep": r116c3Keep}}
	positions = append(positions,
		position{name: "Response any / metadata holder", holders: r116c3HoldersA(meta), typed: true,
			place: func(h any) r116c3Event { return r116c3Event{Response: h} }, get: func(e r116c3Event) any { return e.Response }},
		position{name: "FinalResponse any / metadata holder", holders: r116c3HoldersA(meta), typed: true,
			place: func(h any) r116c3Event { return r116c3Event{FinalResponse: h} }, get: func(e r116c3Event) any { return e.FinalResponse }},
	)

	runs, skipped := 0, 0
	for _, pos := range positions {
		for _, hn := range r116c3Names(pos.holders) {
			h := pos.holders[hn]
			if pos.plain != nil && !r116c3RootHas(h, pos.shape, pos.plain) {
				skipped++
				continue
			}
			runs++
			t.Run(pos.name+"/"+hn, func(t *testing.T) {
				ev := pos.place(h)
				if !r116c3HasSecret(pos.get(ev)) {
					// a holder with nothing in it (nil embedded pointer): must not panic
					_ = redactCredentials(ev)
					return
				}
				before := r116c3Dump(ev)
				out := redactCredentials(ev)
				got := pos.get(out)
				if r116c3HasSecret(got) {
					t.Errorf("credential reached the subscriber: %s", r116c3Dump(got))
				}
				if after := r116c3Dump(ev); after != before {
					t.Errorf("the caller's value was modified")
				}
				if strings.Contains(before, r116c3Keep) && !strings.Contains(r116c3Dump(got), r116c3Keep) {
					t.Errorf("a non-credential member was lost")
				}
				if pos.typed && reflect.TypeOf(got) != reflect.TypeOf(pos.get(ev)) {
					t.Errorf("Go type changed: %T -> %T", pos.get(ev), got)
				}
			})
		}
	}
	if runs < 250 {
		t.Fatalf("only %d runs (%d shape-skipped)", runs, skipped)
	}
}

// holder kinds of the event itself, and fixed-type positions
func TestR116crcore3EventHolderKinds(t *testing.T) {
	tool := r116c3ToolMCP()
	tools := []types.Tool{tool}
	body := types.StepRequest{Body: r116c3Body()}
	hdr := map[string]string{"Authorization": r116c3Secret(), "X-Keep": r116c3Keep}
	base := r116c3baseEvent{Tools: tools, Request: body, ProviderOptions: map[string]any{"gateway": map[string]any{"byok": r116c3Byok()}}, Headers: hdr}
	events := map[string]any{
		"event embedded unexported struct": r116c3HiddenEvent{r116c3baseEvent: base, Name: r116c3Keep},
		"event embedded unexported ptr":    r116c3HiddenPtrEvent{r116c3baseEvent: &base, Name: r116c3Keep},
		"pointer to hidden event":          &r116c3HiddenEvent{r116c3baseEvent: base, Name: r116c3Keep},
		"named event type": r116c3NamedEvent{Tools: tools, Request: body, ProviderOptions: base.ProviderOptions, Headers: hdr,
			StepTools: tools, Steps: []types.StepResult{{Request: body}}, FinalStep: &types.StepResult{Request: body},
			RequestHeaders: map[string][]string{"Cookie": {r116c3Secret()}}, Response: types.StepResponse{Headers: hdr}},
		"steps and final step": r116c3Event{Steps: []types.StepResult{{Request: body, Response: types.StepResponse{Headers: hdr}}}, FinalStep: &types.StepResult{Request: body}, StepTools: tools},
		"error with provider headers": r116c3Event{Error: fmt.Errorf("wrap: %w", &providererrors.ProviderError{Provider: "p", Message: "m",
			ResponseHeaders: map[string]string{"Set-Cookie": r116c3Secret()}})},
		"joined error": r116c3Event{Error: errors.Join(errors.New("x"), &providererrors.ProviderError{Provider: "p", Message: "m",
			ResponseHeaders: map[string]string{"Set-Cookie": r116c3Secret()}})},
		"event pointer":     &r116c3Event{StepTools: tools, RequestHeaders: map[string][]string{"Cookie": {r116c3Secret()}}},
		"any holding event": any(r116c3Event{Tools: tools}),
	}
	for name, ev := range events {
		t.Run(name, func(t *testing.T) {
			if !r116c3HasSecret(ev) {
				t.Fatal("plants nothing")
			}
			before := r116c3Dump(ev)
			var out any
			switch e := ev.(type) {
			case r116c3HiddenEvent:
				out = redactCredentials(e)
			case r116c3HiddenPtrEvent:
				out = redactCredentials(e)
			case *r116c3HiddenEvent:
				out = redactCredentials(e)
			case r116c3NamedEvent:
				out = redactCredentials(e)
			case r116c3Event:
				out = redactCredentials(e)
			case *r116c3Event:
				out = redactCredentials(e)
			}
			if r116c3HasSecret(out) {
				t.Errorf("credential reached the subscriber: %s", r116c3Dump(out))
			}
			if r116c3Dump(ev) != before {
				t.Errorf("the caller's value was modified")
			}
			if reflect.TypeOf(out) != reflect.TypeOf(ev) {
				t.Errorf("type changed")
			}
		})
	}
}

// header map types the walk must understand
func TestR116crcore3HeaderMapTypes(t *testing.T) {
	type named map[string]string
	type namedKey string
	for name, h := range map[string]any{
		"string map":      map[string]string{"Authorization": r116c3Secret(), "X-Keep": r116c3Keep},
		"named":           named{"Authorization": r116c3Secret(), "X-Keep": r116c3Keep},
		"list valued":     map[string][]string{"Cookie": {r116c3Secret()}, "X-Keep": {r116c3Keep}},
		"http.Header":     http.Header{"Authorization": {r116c3Secret()}, "X-Keep": {r116c3Keep}},
		"named key":       map[namedKey]string{"Authorization": r116c3Secret(), "X-Keep": r116c3Keep},
		"any valued":      map[string]any{"Authorization": r116c3Secret(), "X-Keep": r116c3Keep},
		"any list valued": map[string]any{"Authorization": []string{r116c3Secret()}, "X-Keep": r116c3Keep},
	} {
		t.Run(name, func(t *testing.T) {
			rv := reflect.ValueOf(h)
			out, ch := redactHeaderMap(rv)
			if !ch || r116c3HasSecret(out.Interface()) {
				t.Fatalf("changed=%v: %s", ch, r116c3Dump(out.Interface()))
			}
			if !strings.Contains(r116c3Dump(out.Interface()), r116c3Keep) || out.Type() != rv.Type() {
				t.Errorf("non-credential member or type lost")
			}
			if !r116c3HasSecret(h) {
				t.Errorf("input modified")
			}
		})
	}
}

// The same holders through the real dispatch: the call tools and the request /
// response body of every event of a run reach no span, integration or
// subscriber with the credential.
func TestR116crcore3HolderKindsThroughDispatch(t *testing.T) {
	n := 0
	for _, tc := range []struct {
		name string
		x    any
	}{{"mcp tool", r116c3ToolMCP()}, {"shell tool", r116c3ToolShell()}} {
		holders := r116c3HoldersA(tc.x)
		for _, hn := range r116c3Names(holders) {
			h := holders[hn]
			n++
			spans, integ, diag := r115redactFlow(t, fmt.Sprintf("r116c3-%d", n), r115redactInput{ToolsAny: h})
			if r115redactHas(spans) || r115redactHas(integ) || r115redactHas(diag) {
				t.Errorf("%s / %s: credential reached spans=%v integration=%v subscriber=%v", tc.name, hn, r115redactHas(spans), r115redactHas(integ), r115redactHas(diag))
			}
		}
	}
	holders := r116c3HoldersA(r116c3ToolsList())
	for _, hn := range r116c3Names(holders) {
		if !r116c3RootHas(holders[hn], "tools", r116c3ToolsList()) {
			continue
		}
		n++
		spans, integ, diag := r115redactFlow(t, fmt.Sprintf("r116c3-%d", n), r115redactInput{Body: holders[hn]})
		if r115redactHas(spans) || r115redactHas(integ) || r115redactHas(diag) {
			t.Errorf("body holder %s: credential reached spans=%v integration=%v subscriber=%v", hn, r115redactHas(spans), r115redactHas(integ), r115redactHas(diag))
		}
	}
}

type r116c3metaInner struct {
	Body    any
	Headers map[string]string
}
type R116c3MetaInnerExp struct {
	Body    any
	Headers map[string]string
}
type r116c3MetaEmbPtr struct {
	*r116c3metaInner
	Status int
}
type r116c3MetaEmbVal struct {
	r116c3metaInner
	Status int
}
type r116c3MetaEmbExpPtr struct {
	*R116c3MetaInnerExp
	Status int
}
type r116c3MetaEmbNil struct {
	*r116c3metaInner
	Status int
}

// A metadata struct whose Body / Headers are promoted from an embedded struct
// or pointer (exported or not, nil): redacted on a copy, the caller's struct
// is never written, a nil embedded pointer does not panic.
func TestR116crcore3MetadataPromotedFields(t *testing.T) {
	hdr := func() map[string]string { return map[string]string{"Set-Cookie": r116c3Secret(), "X-Keep": r116c3Keep} }
	for name, resp := range map[string]any{
		"embedded unexported ptr": r116c3MetaEmbPtr{&r116c3metaInner{r116c3Body(), hdr()}, 1},
		"embedded unexported val": r116c3MetaEmbVal{r116c3metaInner{r116c3Body(), hdr()}, 1},
		"embedded exported ptr":   r116c3MetaEmbExpPtr{&R116c3MetaInnerExp{r116c3Body(), hdr()}, 1},
		"pointer to metadata":     &r116c3MetaEmbPtr{&r116c3metaInner{r116c3Body(), hdr()}, 1},
		"nil embedded ptr":        r116c3MetaEmbNil{nil, 1},
	} {
		t.Run(name, func(t *testing.T) {
			planted := r116c3HasSecret(resp)
			before := r116c3Dump(resp)
			out := redactCredentials(r116c3Event{Response: resp})
			if r116c3HasSecret(out.Response) {
				t.Errorf("credential reached the subscriber: %s", r116c3Dump(out.Response))
			}
			if r116c3Dump(resp) != before {
				t.Errorf("the caller's value was modified")
			}
			if planted && !strings.Contains(r116c3Dump(out.Response), r116c3Keep) {
				t.Errorf("non-credential member lost")
			}
		})
	}
}
