package telemetry

import (
	"encoding/json"
	"errors"
	"fmt"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116 crcore3: the call ProviderOptions walk, and the mutation survivors
// of redact_credentials.go.

func r116c3sharedBig() []any {
	big := make([]any, 70000)
	for i := range big {
		big[i] = i
	}
	return big
}

// An unreadable gateway value (past the size budget: a shared list inside a
// cycle) comes back from the redaction as the placeholder, not as an options
// object. The entry is replaced by it: it was left as it was, with the BYOK
// credential it holds, for every subscriber.
func TestR116crcore3CallProviderOptionsUnreadableGateway(t *testing.T) {
	big := r116c3sharedBig()
	gw := map[string]any{"a": big, "b": big, "cyc": r116c3cyc(), "byok": map[string]any{"k": r115redactMarker}}
	for name, opts := range map[string]any{
		"any elements":    map[string]any{"gateway": gw, "other": "keep"},
		"typed elements":  map[string]map[string]any{"gateway": gw, "other": {"x": 1}},
		"string elements": map[string]string{"gateway": "x"},
	} {
		rv := reflect.ValueOf(opts)
		out, ch := redactCallProviderOptions(rv)
		if name == "string elements" {
			if ch {
				t.Errorf("%s: a readable string gateway changed", name)
			}
			continue
		}
		if !ch || strings.Contains(r116c3Dump(out.Interface()), r115redactMarker) {
			t.Errorf("%s: changed=%v, credential reached the subscriber: %s", name, ch, r116c3Dump(out.Interface()))
		}
		if !strings.Contains(r116c3Dump(opts), r115redactMarker) {
			t.Errorf("%s: the caller's options were modified", name)
		}
	}
	// the whole event
	ev := redactCredentials(r116c3Event{ProviderOptions: map[string]any{"gateway": gw}})
	if strings.Contains(r116c3Dump(ev.ProviderOptions), r115redactMarker) {
		t.Error("event: credential reached the subscriber")
	}
}

// redactCallProviderOptions:5 / :10: kinds it must pass over, and a gateway
// entry with nothing to redact is not a change.
func TestR116crcore3CallProviderOptionsPassesOver(t *testing.T) {
	var nilMap map[string]any
	var nilPtr *int
	unexported := struct{ m map[string]any }{map[string]any{"gateway": map[string]any{"byok": "x"}}}
	for name, v := range map[string]reflect.Value{
		"invalid":           {},
		"int":               reflect.ValueOf(3),
		"struct":            reflect.ValueOf(struct{ A int }{1}),
		"nil map":           reflect.ValueOf(nilMap),
		"nil pointer":       reflect.ValueOf(nilPtr),
		"non-string keys":   reflect.ValueOf(map[int]any{1: 1}),
		"no gateway":        reflect.ValueOf(map[string]any{"openai": 1}),
		"gateway, no byok":  reflect.ValueOf(map[string]any{"gateway": map[string]any{"order": []any{"a"}}}),
		"gateway scalar":    reflect.ValueOf(map[string]any{"gateway": "x"}),
		"unexported source": reflect.ValueOf(unexported).Field(0),
	} {
		out, ch := redactCallProviderOptions(v)
		if ch {
			t.Errorf("%s: reported a change", name)
		}
		if v.IsValid() && out.IsValid() && out.Kind() == v.Kind() && out.Type() != v.Type() {
			t.Errorf("%s: type changed", name)
		}
	}
}

// redactProviderToolArgsChanged:2: an unreadable args value is replaced by an
// empty map (a nil map is not a map the caller can range over safely as a
// replacement for the args).
func TestR116crcore3ProviderToolArgsUnreadable(t *testing.T) {
	big := r116c3sharedBig()
	args := map[string]any{"a": big, "b": big, "cyc": r116c3cyc(), "authorization": r115redactMarker}
	m, ch := redactProviderToolArgsChanged("openai.mcp", args)
	if !ch || m == nil || len(m) != 0 {
		t.Errorf("changed=%v map=%v (nil=%v)", ch, m, m == nil)
	}
}

type r116c3Named string

// fitValue:c2: a value of the same kind but another defined type is converted
// to the field's type (a defined string type), not dropped.
func TestR116crcore3FitValue(t *testing.T) {
	got := fitValue(reflect.TypeOf(r116c3Named("")), reflect.ValueOf("text"))
	if got.Type() != reflect.TypeOf(r116c3Named("")) || got.String() != "text" {
		t.Errorf("fitValue = %#v", got)
	}
	if z := fitValue(reflect.TypeOf(1), reflect.ValueOf("text")); !z.IsZero() {
		t.Errorf("an unfit value was kept: %#v", z)
	}
	if z := fitValue(reflect.TypeOf(1), reflect.Value{}); !z.IsZero() {
		t.Errorf("an invalid value was kept: %#v", z)
	}
}

type r116c3hiddenOwner struct {
	Name string
	hid  *r116c3baseEvent
}

// redactStructValue:4: only an EMBEDDED unexported struct (or pointer) is part
// of an event's fields; an unexported named field is not visited.
func TestR116crcore3EventUnexportedNamedFieldNotVisited(t *testing.T) {
	hdr := map[string]string{"Authorization": r115redactMarker}
	ev := r116c3hiddenOwner{Name: "n", hid: &r116c3baseEvent{Headers: hdr}}
	out := redactCredentials(ev)
	if out.hid != ev.hid {
		t.Error("an unexported named field was rewritten")
	}
}

// redactTool:7: the provider options of google.mcp_server are not rewritten;
// the options of the other hosted tools are.
func TestR116crcore3ToolOptionsRule(t *testing.T) {
	opts := func() map[string]any {
		return map[string]any{"network_policy": map[string]any{"domain_secrets": []any{map[string]any{"domain": "d", "value": r115redactMarker}}}}
	}
	g, ch := redactTool(types.Tool{ProviderID: "google.mcp_server", ProviderOptions: opts()})
	if ch || !strings.Contains(r116c3Dump(g.ProviderOptions), r115redactMarker) {
		t.Errorf("google.mcp_server options rewritten: %v", g.ProviderOptions)
	}
	s, ch := redactTool(types.Tool{ProviderID: "openai.shell", ProviderOptions: opts()})
	if !ch || strings.Contains(r116c3Dump(s.ProviderOptions), r115redactMarker) {
		t.Errorf("openai.shell options not redacted: %v", s.ProviderOptions)
	}
	if _, ch := redactTool(types.Tool{ProviderID: "openai.shell"}); ch {
		t.Error("nil options reported a change")
	}
}

type r116c3NamedBody string
type r116c3TypedMeta[B any] struct {
	Body    B
	Headers map[string]string
	Status  int
}

// A metadata struct whose Body has a concrete type (not an interface): the
// body is redacted like any other (redactMetadataStruct:6), keeps its Go type
// when it can, and the other members are kept.
func TestR116crcore3TypedBodies(t *testing.T) {
	secretBody := r116c3sse(r115redactMarker)
	check := func(name string, resp any) {
		t.Run(name, func(t *testing.T) {
			before := r116c3Dump(resp)
			out := redactCredentials(r116c3Event{Response: resp})
			if strings.Contains(r116c3Dump(out.Response), r115redactMarker) {
				t.Errorf("credential reached the subscriber: %s", r116c3Dump(out.Response))
			}
			if r116c3Dump(resp) != before {
				t.Errorf("the caller's value was modified")
			}
			if reflect.TypeOf(out.Response) != reflect.TypeOf(resp) {
				t.Errorf("type changed: %T -> %T", resp, out.Response)
			}
		})
	}
	check("string", r116c3TypedMeta[string]{Body: secretBody, Status: 7})
	check("bytes", r116c3TypedMeta[[]byte]{Body: []byte(secretBody), Status: 7})
	check("raw message", r116c3TypedMeta[json.RawMessage]{Body: json.RawMessage(secretBody), Status: 7})
	check("named string", r116c3TypedMeta[r116c3NamedBody]{Body: r116c3NamedBody(secretBody), Status: 7})
	check("map", r116c3TypedMeta[map[string]any]{Body: r116c3Body(), Status: 7})
	check("nil map", r116c3TypedMeta[map[string]any]{Status: 7})
	check("empty string", r116c3TypedMeta[string]{Status: 7})
	// the status survives
	out := redactCredentials(r116c3Event{Response: r116c3TypedMeta[string]{Body: secretBody, Status: 7}})
	if out.Response.(r116c3TypedMeta[string]).Status != 7 {
		t.Error("a non-credential member was lost")
	}
}

// redactTool:4: unreadable provider args are replaced by an empty map, not by a
// nil map.
func TestR116crcore3ToolUnreadableArgsAreAnEmptyMap(t *testing.T) {
	big := r116c3sharedBig()
	tool := types.Tool{ProviderID: "openai.mcp", ProviderArgs: map[string]any{"a": big, "b": big, "cyc": r116c3cyc(), "authorization": r115redactMarker}}
	out, ch := redactTool(tool)
	if !ch || out.ProviderArgs == nil || len(out.ProviderArgs) != 0 {
		t.Errorf("changed=%v args=%#v", ch, out.ProviderArgs)
	}
	if tool.ProviderArgs == nil || len(tool.ProviderArgs) != 4 {
		t.Error("the caller's tool was modified")
	}
}

// A typed nil download error inside a chain: the redaction neither panics out
// of the event dispatch nor leaves the error as it was when it cannot be read
// (errors.As calls the nil error's Unwrap, which panics: the error is replaced
// by the placeholder, as for any error that cannot be read).
func TestR116crcore3ErrorChainWithNilDownloadError(t *testing.T) {
	var nilDownload *providererrors.DownloadError
	for name, err := range map[string]error{
		"wrapped typed nil": fmt.Errorf("wrap: %w", nilDownload),
		"joined typed nil":  errors.Join(errors.New("x"), nilDownload),
	} {
		ev := redactCredentials(r116c3Event{Error: err})
		if ev.Error == nil {
			t.Errorf("%s: the error vanished", name)
		}
	}
}
