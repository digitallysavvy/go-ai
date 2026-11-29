package mcp

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// r102mcpSameJSON reports whether a and b are the same JSON value (object key
// order aside).
func r102mcpSameJSON(t *testing.T, a, b string) bool {
	t.Helper()
	var x, y interface{}
	if err := json.Unmarshal([]byte(a), &x); err != nil {
		t.Fatalf("%s: %v", a, err)
	}
	if err := json.Unmarshal([]byte(b), &y); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	return reflect.DeepEqual(x, y)
}

// r102mcpDuplicateKeys returns the object keys that appear twice in one
// object of the JSON text.
func r102mcpDuplicateKeys(t *testing.T, text string) []string {
	t.Helper()
	var dups []string
	var walk func(dec *json.Decoder)
	walk = func(dec *json.Decoder) {
		tok, err := dec.Token()
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		d, ok := tok.(json.Delim)
		if !ok {
			return
		}
		switch d {
		case '{':
			seen := map[string]bool{}
			for dec.More() {
				kt, _ := dec.Token()
				k := kt.(string)
				if seen[k] {
					dups = append(dups, k)
				}
				seen[k] = true
				walk(dec)
			}
			_, _ = dec.Token()
		case '[':
			for dec.More() {
				walk(dec)
			}
			_, _ = dec.Token()
		}
	}
	walk(json.NewDecoder(strings.NewReader(text)))
	return dups
}

// TS keeps a member a loose object carries with an empty value (`title: ""`,
// `_meta: {}`, `required: false`, `text: ""`) when it re-stringifies the parsed
// result; omitempty fields used to drop it, which turns `{type: "text", text:
// ""}` into a content block TS itself rejects.
func TestR102mcpEmptyMembersSurviveDecodeAndEncode(t *testing.T) {
	cases := []struct {
		method string
		in     string
		out    func() interface{}
	}{
		{"initialize", `{"protocolVersion":"p","capabilities":{"tools":{"listChanged":false},"resources":{"subscribe":false,"listChanged":false},"prompts":{"listChanged":false},"logging":{},"completions":{},"experimental":{},"events":{"listChanged":null},"elicitation":{"applyDefaults":false},"extensions":{}},"serverInfo":{"name":"s","version":"1","title":""},"instructions":"","_meta":{},"resultType":""}`, func() interface{} { return &InitializeResult{} }},
		{"tools/list", `{"tools":[],"nextCursor":"","_meta":{},"resultType":""}`, func() interface{} { return &ListToolsResult{} }},
		{"resources/list", `{"resources":[{"uri":"a","name":"b","title":"","description":"","mimeType":"","size":0,"_meta":{},"metadata":null}],"nextCursor":""}`, func() interface{} { return &ListResourcesResult{} }},
		{"resources/read", `{"contents":[{"uri":"a","name":"","title":"","mimeType":"","text":"","_meta":{}},{"uri":"a","blob":""}]}`, func() interface{} { return &ReadResourceResult{} }},
		{"resources/templates/list", `{"resourceTemplates":[{"uriTemplate":"a","name":"b","title":"","description":"","mimeType":"","_meta":{}}]}`, func() interface{} { return &ListResourceTemplatesResult{} }},
		{"prompts/list", `{"prompts":[{"name":"a","title":"","description":"","arguments":[],"template":"","metadata":{}},{"name":"b","arguments":[{"name":"x","description":"","required":false}]}]}`, func() interface{} { return &ListPromptsResult{} }},
		{"prompts/get", `{"description":"","messages":[{"role":"user","content":{"type":"text","text":""}},{"role":"user","content":{"type":"image","data":"","mimeType":""}},{"role":"user","content":{"type":"resource_link","uri":"","name":"","description":"","mimeType":""}}]}`, func() interface{} { return &GetPromptResult{} }},
		{"completion/complete", `{"completion":{"values":[],"total":0,"hasMore":false}}`, func() interface{} { return &CompleteResult{} }},
		{"server/discover", `{"supportedVersions":[],"capabilities":{},"instructions":"","ttlMs":0,"cacheScope":"public","resultType":"","_meta":{}}`, func() interface{} { return &DiscoverResult{} }},
		{"events/list", `{"events":[{"name":"n","description":null,"delivery":["push"],"inputSchema":true,"payloadSchema":{}}],"nextCursor":null,"_meta":{},"resultType":""}`, func() interface{} { return &ListEventsResult{} }},
	}
	for _, c := range cases {
		got := r101mcpRoundTrip(t, c.method, c.in, c.out())
		if !r102mcpSameJSON(t, c.in, got) {
			t.Errorf("%s\n  in : %s\n  out: %s", c.method, c.in, got)
		}
		if dups := r102mcpDuplicateKeys(t, got); len(dups) > 0 {
			t.Errorf("%s: duplicate keys %v in %s", c.method, dups, got)
		}
	}
}

// Clearing a decoded member after the decode wins over what the wire carried
// (the recorded empty member is written from the field's current value).
func TestR102mcpEmptyMemberFollowsTheFieldAfterDecode(t *testing.T) {
	var r MCPResource
	if err := unmarshalPlainJSON([]byte(`{"uri":"a","name":"b","title":"","size":5}`), &r); err != nil {
		t.Fatal(err)
	}
	r.Title = "t"
	r.Size = nil
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if !r102mcpSameJSON(t, string(b), `{"uri":"a","name":"b","title":"t"}`) {
		t.Fatalf("got %s", b)
	}
}

// TS ListEventsResultSchema, SubscribeEventResultSchema and the event
// definition and control schemas are loose objects: _meta, resultType and every
// other member pass through the parse, and a null the schema allows stays null.
func TestR102mcpEventResultsAndDefinitionsKeepLooseMembers(t *testing.T) {
	var list ListEventsResult
	in := `{"events":[{"name":"n","delivery":["push"],"inputSchema":true,"payloadSchema":{},"title":"T","_meta":{"a":1}}],"nextCursor":null,"_meta":{"m":1},"resultType":"complete","extra":[1]}`
	got := r101mcpRoundTrip(t, "events/list", in, &list)
	if !r102mcpSameJSON(t, in, got) {
		t.Fatalf("events/list: %s", got)
	}
	if list.Meta["m"] != float64(1) || list.ResultType != "complete" || list.Extra["extra"] == nil ||
		list.Events[0].Extra["title"] != "T" || list.NextCursor != nil {
		t.Fatalf("list = %+v", list)
	}

	var sub SubscribeEventResult
	in = `{"id":"i","refreshBefore":null,"cursor":"c","truncated":false,"_meta":{"m":1},"resultType":"complete","extra":{"x":1}}`
	got = r101mcpRoundTrip(t, "events/subscribe", in, &sub)
	if !r102mcpSameJSON(t, in, got) || sub.Meta["m"] != float64(1) || sub.ResultType != "complete" || sub.Extra["extra"] == nil {
		t.Fatalf("subscribe: %s %+v", got, sub)
	}
	// cursor is normalized to null, as the TS transform does.
	got = r101mcpRoundTrip(t, "events/subscribe", `{"id":"i","refreshBefore":null,"truncated":true}`, &SubscribeEventResult{})
	if !r102mcpSameJSON(t, got, `{"id":"i","refreshBefore":null,"cursor":null,"truncated":true}`) {
		t.Fatalf("subscribe without cursor: %s", got)
	}

	gap, _, err := parseMCPEventControl(map[string]json.RawMessage{"type": json.RawMessage(`"gap"`), "cursor": json.RawMessage(`"c"`), "truncated": json.RawMessage(`false`), "why": json.RawMessage(`"x"`)})
	if err != nil {
		t.Fatal(err)
	}
	if gap.Extra()["why"] != "x" || !gap.Truncated {
		t.Fatalf("gap = %+v", gap)
	}
	b, _ := json.Marshal(gap)
	if !r102mcpSameJSON(t, string(b), `{"type":"gap","cursor":"c","truncated":true,"why":"x"}`) {
		t.Fatalf("gap = %s", b)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(`{"type":"terminated","reason":1,"error":{"code":5,"message":"m","data":null,"more":{"a":1}}}`), &obj); err != nil {
		t.Fatal(err)
	}
	_, term, err := parseMCPEventControl(obj)
	if err != nil {
		t.Fatal(err)
	}
	if term.Extra()["reason"] != float64(1) || term.Error.Extra()["more"] == nil {
		t.Fatalf("termination = %+v", term)
	}
	b, _ = json.Marshal(term)
	if !r102mcpSameJSON(t, string(b), `{"type":"terminated","reason":1,"error":{"code":5,"message":"m","data":null,"more":{"a":1}}}`) {
		t.Fatalf("termination = %s", b)
	}
}

// ResultSchema applies to every events/* result: _meta is an object, resultType
// a string; events/list nextCursor is nullish.
func TestR102mcpEventResultsValidateResultBase(t *testing.T) {
	for _, c := range []struct{ method, in string }{
		{"events/list", `{"events":[],"_meta":5}`},
		{"events/list", `{"events":[],"resultType":5}`},
		{"events/subscribe", `{"id":"i","refreshBefore":null,"truncated":true,"_meta":[]}`},
		{"events/unsubscribe", `{"_meta":"x"}`},
		{"events/unsubscribe", `{"resultType":null}`},
	} {
		if err := validateMCPResultShape(c.method, json.RawMessage(c.in)); err == nil {
			t.Errorf("%s %s accepted", c.method, c.in)
		}
	}
	for _, c := range []struct{ method, in string }{
		{"events/list", `{"events":[],"nextCursor":null}`},
		{"events/unsubscribe", `{"_meta":{"a":1},"anything":2}`},
	} {
		if err := validateMCPResultShape(c.method, json.RawMessage(c.in)); err != nil {
			t.Errorf("%s %s: %v", c.method, c.in, err)
		}
	}
	var s SubscribeEventResult
	if err := json.Unmarshal([]byte(`{"id":"i","refreshBefore":null,"truncated":true,"_meta":5}`), &s); err == nil {
		t.Error("subscribe result with a non-object _meta decoded")
	}
}

// TS completion.total is z.optional(z.number().int()): null fails, and int()
// is a safe integer (2^53 fails).
func TestR102mcpCompleteTotalIsASafeInteger(t *testing.T) {
	for _, total := range []string{"null", "9007199254740992", "-9007199254740992", "1.5", `"5"`, "true"} {
		in := `{"completion":{"values":[],"total":` + total + `}}`
		if err := validateMCPResultShape("completion/complete", json.RawMessage(in)); err == nil {
			t.Errorf("validate accepted total %s", total)
		}
		var c CompleteResultCompletion
		if err := json.Unmarshal([]byte(`{"values":[],"total":`+total+`}`), &c); err == nil {
			t.Errorf("decode accepted total %s", total)
		}
	}
	for _, total := range []string{"0", "-5", "100", "1e2", "5.0", "9007199254740991"} {
		in := `{"completion":{"values":[],"total":` + total + `}}`
		if strconv.IntSize == 32 && total == "9007199254740991" {
			continue
		}
		var r CompleteResult
		r101mcpRoundTrip(t, "completion/complete", in, &r)
		if r.Completion.Total == nil {
			t.Errorf("total %s dropped", total)
		}
	}
	if strconv.IntSize == 32 {
		var c CompleteResultCompletion
		if err := json.Unmarshal([]byte(`{"values":[],"total":3000000000}`), &c); err == nil {
			t.Error("a total beyond int32 wrapped silently")
		}
	}
}

// A loose type that holds a non-finite number (1e400, Infinity in JS) in a
// declared field and another in Extra encodes both as null, as JSON.stringify
// does, instead of failing the whole value.
func TestR102mcpMarshalNonFiniteInDeclaredFieldAndExtra(t *testing.T) {
	var res ListResourcesResult
	in := `{"resources":[{"uri":"a","name":"b","extra":1e400,"_meta":{"k":1e400}}],"zz":1e400,"_meta":{"j":-1e400}}`
	if err := unmarshalPlainJSON([]byte(in), &res); err != nil {
		t.Fatal(err)
	}
	if !math.IsInf(res.Resources[0].Extra["extra"].(float64), 1) {
		t.Fatalf("extra = %v", res.Resources[0].Extra)
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if !r102mcpSameJSON(t, string(b), `{"resources":[{"uri":"a","name":"b","extra":null,"_meta":{"k":null}}],"zz":null,"_meta":{"j":null}}`) {
		t.Fatalf("got %s", b)
	}
}

// TS `serverInfo as Configuration` holds the whole object: a number beyond the
// double range stays Infinity.
func TestR102mcpDiscoverServerInfoKeepsInfinity(t *testing.T) {
	var disc DiscoverResult
	in := `{"supportedVersions":["2026-07-28"],"capabilities":{},"_meta":{"io.modelcontextprotocol/serverInfo":{"name":"s","version":"1","title":"","x":1e400,"y":[-1e400]}}}`
	if err := unmarshalPlainJSON([]byte(in), &disc); err != nil {
		t.Fatal(err)
	}
	info, ok := DiscoverResultServerInfo(disc)
	if !ok {
		t.Fatal("no server info")
	}
	if x, _ := info.Extra()["x"].(float64); !math.IsInf(x, 1) {
		t.Fatalf("extra = %v", info.Extra())
	}
	if y, _ := info.Extra()["y"].([]interface{}); len(y) != 1 || !math.IsInf(y[0].(float64), -1) {
		t.Fatalf("extra = %v", info.Extra())
	}
	b, _ := json.Marshal(info)
	if !bytes.Contains(b, []byte(`"title":""`)) {
		t.Fatalf("an empty title was dropped: %s", b)
	}
}

// A member that fits no declared field is kept in Extra and written once,
// under its own name, never next to a declared field of the same name.
func TestR102mcpLooseMembersNeverDuplicateDeclaredKeys(t *testing.T) {
	for _, c := range []struct {
		in  string
		out func() interface{}
	}{
		{`{"uri":"a","name":"b","title":5,"_meta":[1],"metadata":null,"size":null,"Title":"x"}`, func() interface{} { return &MCPResource{} }},
		{`{"uriTemplate":"a","name":"b","_meta":null,"title":{}}`, func() interface{} { return &MCPResourceTemplate{} }},
		{`{"name":"a","template":5,"metadata":"x","title":[]}`, func() interface{} { return &MCPPrompt{} }},
		{`{"uri":"a","text":null,"blob":"x","_meta":5,"name":null}`, func() interface{} { return &ResourceContent{} }},
		{`{"type":"text","text":"a","title":5,"resource":null,"uri":[],"name":{}}`, func() interface{} { return &PromptContent{} }},
	} {
		out := c.out()
		if err := unmarshalPlainJSON([]byte(c.in), out); err != nil {
			t.Errorf("%s: %v", c.in, err)
			continue
		}
		b, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		if dups := r102mcpDuplicateKeys(t, string(b)); len(dups) > 0 {
			t.Errorf("%s: duplicate keys %v in %s", c.in, dups, b)
		}
		if !r102mcpSameJSON(t, c.in, string(b)) {
			t.Errorf("in : %s\nout: %s", c.in, b)
		}
	}
}

// MCPEvent members (TS looseObject) beyond the envelope keep a number beyond
// the double range as Infinity, and the event still encodes (null, as
// JSON.stringify).
func TestR102mcpEventKeepsInfinityMembers(t *testing.T) {
	var ev MCPEvent
	in := `{"eventId":"e","name":"n","timestamp":"2026-11-29T00:00:00Z","data":{"a":1e400},"x":1e400}`
	if err := json.Unmarshal([]byte(in), &ev); err != nil {
		t.Fatal(err)
	}
	if x, _ := ev.Extra["x"].(float64); !math.IsInf(x, 1) {
		t.Fatalf("extra = %v", ev.Extra)
	}
	b, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	if !r102mcpSameJSON(t, string(b), `{"eventId":"e","name":"n","timestamp":"2026-11-29T00:00:00Z","data":{"a":null},"x":null}`) {
		t.Fatalf("got %s", b)
	}
}
