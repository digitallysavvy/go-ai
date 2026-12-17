package schema_test

// W11d: the closed / open parse-path matrix.
//
// Rule (migration guide "Struct schemas are closed", round 103): the schema the
// model is sent closes every struct object (additionalProperties false), the
// schema that validates a reply is open, and the value every parse path returns
// has no undeclared key (zod strips unknown keys). A hand-written schema keeps
// unknown keys. Missing required keys, nulls and wrong types are still errors.
//
// The matrix: one document with an undeclared key at every placement (root,
// case-variant of a declared key, nested struct, pointer, array item, map value,
// recursive struct) and open members that must keep their keys (map[string]any,
// any), run through every path that parses a reply. The oracle is one expected
// document, compared as JSON. A failure names the path and prints both
// documents. To run one path:
//
//	go test ./pkg/schema -run 'TestSchemaClosedOpenMatrix/<path>' -v
//
// To add a parse path: add a coPath line to coPaths. TestSchemaClosedOpenPathsRegistry
// fails when a public parse entry point of pkg/ai that takes a schema has no path.

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type coInner struct {
	V int `json:"v"`
}

// coBase is embedded: its keys are promoted and declared.
type coBase struct {
	ID int `json:"id"`
}

type coRec struct {
	Name string  `json:"name"`
	Kids []coRec `json:"kids"`
}

type coDoc struct {
	coBase
	Name  string             `json:"fullName"`
	Inner coInner            `json:"inner"`
	Ptr   *coInner           `json:"ptr"`
	Items []coInner          `json:"items"`
	ByKey map[string]coInner `json:"byKey"`
	Loose map[string]any     `json:"loose"`
	Free  any                `json:"free"`
	Rec   coRec              `json:"rec"`
	When  time.Time          `json:"when"`
}

// coReply is what the model sends. "fullname" differs from the declared
// "fullName" only in case and sorts after it (a decoded map is re-marshaled with
// sorted keys): encoding/json matches keys ignoring case and the last one wins,
// so an unstripped "fullname" overwrites the declared value in a typed result.
const coReply = `{"extra":1,"id":7,"fullName":"right",
 "inner":{"v":1,"extra":2},
 "ptr":{"v":2,"extra":3},
 "items":[{"v":3,"extra":4},{"v":4}],
 "byKey":{"k":{"v":5,"extra":6}},
 "loose":{"anything":{"nested":1,"extra":true}},
 "free":{"k":[1,{"x":2}]},
 "rec":{"name":"r","kids":[{"name":"k1","kids":[{"name":"k2","kids":[],"deep":1}],"mid":2}],"top":3},
 "when":"2026-10-27T01:02:03Z",
 "fullname":"wrong"}`

// coWant is coReply as zod's parse returns it: undeclared keys gone, open
// members (loose, free) untouched.
const coWant = `{"id":7,"fullName":"right",
 "inner":{"v":1},
 "ptr":{"v":2},
 "items":[{"v":3},{"v":4}],
 "byKey":{"k":{"v":5}},
 "loose":{"anything":{"nested":1,"extra":true}},
 "free":{"k":[1,{"x":2}]},
 "rec":{"name":"r","kids":[{"name":"k1","kids":[{"name":"k2","kids":[]}]}]},
 "when":"2026-10-27T01:02:03Z"}`

// coPath is one way a reply is parsed. run returns the parsed value (any Go
// value; it is compared as JSON) for the reply text.
type coPath struct {
	name string
	run  func(t *testing.T, reply string) interface{}
	// want overrides coWant for a path that documents a different result.
	want string
}

func coObjectOutput() ai.Output[coDoc, coDoc] {
	return ai.ObjectOutput[coDoc](ai.ObjectOutputOptions{Schema: ai.SchemaFor[coDoc]()})
}

func coTextModel(text string) *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{
		StructuredSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{Text: text, FinishReason: types.FinishReasonStop}, nil
		},
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			// the reply split in two chunks, as a model streams it
			mid := len(text) / 2
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeText, Text: text[:mid]},
				{Type: provider.ChunkTypeText, Text: text[mid:]},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			}), nil
		},
	}
}

// coToolModel returns a model that calls tool "t" with the reply as arguments.
func coToolModel(reply string) *testutil.MockLanguageModel {
	var args map[string]interface{}
	_ = json.Unmarshal([]byte(reply), &args)
	calls := 0
	return &testutil.MockLanguageModel{
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			calls++
			if calls > 1 {
				return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
			}
			return &types.GenerateResult{
				FinishReason: types.FinishReasonToolCalls,
				ToolCalls:    []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: args}},
			}, nil
		},
	}
}

func coPaths() []coPath {
	ctx := context.Background()
	return []coPath{
		{name: "ObjectOutput.ParseCompleteOutput", run: func(t *testing.T, reply string) interface{} {
			got, err := coObjectOutput().ParseCompleteOutput(ctx, ai.ParseCompleteOutputOptions{Text: reply})
			if err != nil {
				t.Fatalf("ParseCompleteOutput: %v", err)
			}
			return got
		}},
		{name: "ObjectOutput.ParsePartialOutput", run: func(t *testing.T, reply string) interface{} {
			got, err := coObjectOutput().ParsePartialOutput(ctx, ai.ParsePartialOutputOptions{Text: reply})
			if err != nil || got == nil {
				t.Fatalf("ParsePartialOutput: %v, %v", got, err)
			}
			return got.Partial
		}},
		{name: "ArrayOutput.ParseCompleteOutput", run: func(t *testing.T, reply string) interface{} {
			out := ai.ArrayOutput[coDoc](ai.ArrayOutputOptions[coDoc]{ElementSchema: ai.SchemaFor[coDoc]()})
			got, err := out.ParseCompleteOutput(ctx, ai.ParseCompleteOutputOptions{Text: `{"elements":[` + reply + `]}`})
			if err != nil || len(got) != 1 {
				t.Fatalf("ParseCompleteOutput: %v, %v", got, err)
			}
			return got[0]
		}},
		{name: "ArrayOutput.ParsePartialOutput", run: func(t *testing.T, reply string) interface{} {
			out := ai.ArrayOutput[coDoc](ai.ArrayOutputOptions[coDoc]{ElementSchema: ai.SchemaFor[coDoc]()})
			got, err := out.ParsePartialOutput(ctx, ai.ParsePartialOutputOptions{Text: `{"elements":[` + reply + `]}`})
			if err != nil || got == nil || len(got.Partial) < 1 {
				t.Fatalf("ParsePartialOutput: %v, %v", got, err)
			}
			return got.Partial[0]
		}},
		{name: "GenerateObject (object)", run: func(t *testing.T, reply string) interface{} {
			res, err := ai.GenerateObject(ctx, ai.GenerateObjectOptions{Model: coTextModel(reply), Prompt: "p", Schema: ai.SchemaFor[coDoc]()}) //nolint:staticcheck // the legacy object API is the path under test
			if err != nil {
				t.Fatalf("GenerateObject: %v", err)
			}
			return res.Object
		}},
		{name: "GenerateObject (array elements)", run: func(t *testing.T, reply string) interface{} {
			res, err := ai.GenerateObject(ctx, ai.GenerateObjectOptions{ //nolint:staticcheck // the legacy object API is the path under test
				Model: coTextModel(`{"elements":[` + reply + `]}`), Prompt: "p", Schema: ai.SchemaFor[coDoc](), OutputMode: ai.ObjectModeArray,
			})
			if err != nil || len(res.Array) != 1 {
				t.Fatalf("GenerateObject array: %+v, %v", res, err)
			}
			return res.Array[0]
		}},
		{name: "StreamObject final object", run: func(t *testing.T, reply string) interface{} {
			res, err := ai.StreamObject(ctx, ai.StreamObjectOptions{Model: coTextModel(reply), Prompt: "p", Schema: ai.SchemaFor[coDoc]()}) //nolint:staticcheck // the legacy object API is the path under test
			if err != nil {
				t.Fatalf("StreamObject: %v", err)
			}
			return res.Object
		}},
		// An object partial is published as parsed and validated only at the end,
		// as TS streamObject does (array elements are validated, so stripped).
		{name: "StreamObject last partial object", want: coReply, run: func(t *testing.T, reply string) interface{} {
			var last interface{}
			_, err := ai.StreamObject(ctx, ai.StreamObjectOptions{ //nolint:staticcheck // the legacy object API is the path under test
				Model: coTextModel(reply), Prompt: "p", Schema: ai.SchemaFor[coDoc](),
				OnChunk: func(p interface{}) { last = p },
			})
			if err != nil || last == nil {
				t.Fatalf("StreamObject: last = %v, %v", last, err)
			}
			return last
		}},
		{name: "StreamObject array elements", run: func(t *testing.T, reply string) interface{} {
			res, err := ai.StreamObject(ctx, ai.StreamObjectOptions{ //nolint:staticcheck // the legacy object API is the path under test
				Model: coTextModel(`{"elements":[` + reply + `]}`), Prompt: "p", Schema: ai.SchemaFor[coDoc](), OutputMode: ai.ObjectModeArray,
			})
			if err != nil || len(res.Array) != 1 {
				t.Fatalf("StreamObject array: %+v, %v", res, err)
			}
			return res.Array[0]
		}},
		{name: "StreamObject array partial elements", run: func(t *testing.T, reply string) interface{} {
			var last interface{}
			_, err := ai.StreamObject(ctx, ai.StreamObjectOptions{ //nolint:staticcheck // the legacy object API is the path under test
				Model: coTextModel(`{"elements":[` + reply + `,` + reply + `]}`), Prompt: "p", Schema: ai.SchemaFor[coDoc](), OutputMode: ai.ObjectModeArray,
				OnChunk: func(p interface{}) { last = p },
			})
			arr, ok := last.([]interface{})
			if err != nil || !ok || len(arr) < 1 {
				t.Fatalf("StreamObject array: last partial = %v, %v", last, err)
			}
			return arr[0]
		}},
		{name: "StreamObject array partial elements (fallback parser)", run: func(t *testing.T, reply string) interface{} {
			var last interface{}
			_, err := ai.StreamObject(ctx, ai.StreamObjectOptions{ //nolint:staticcheck // the legacy object API is the path under test
				Model: coTextModel(`{"other":1,"elements":[` + reply + `,` + reply + `]}`), Prompt: "p", Schema: ai.SchemaFor[coDoc](), OutputMode: ai.ObjectModeArray,
				OnChunk: func(p interface{}) { last = p },
			})
			arr, ok := last.([]interface{})
			if err != nil || !ok || len(arr) < 1 {
				t.Fatalf("StreamObject array: last partial = %v, %v", last, err)
			}
			return arr[0]
		}},
		{name: "GenerateText Output", run: func(t *testing.T, reply string) interface{} {
			res, err := ai.GenerateText(ctx, ai.GenerateTextOptions{Model: coTextModel(reply), Prompt: "p", Output: coObjectOutput()})
			if err != nil {
				t.Fatalf("GenerateText: %v", err)
			}
			return res.Output
		}},
		{name: "StreamText Output", run: func(t *testing.T, reply string) interface{} {
			res, err := ai.StreamText(ctx, ai.StreamTextOptions{Model: coTextModel(reply), Prompt: "p", Output: coObjectOutput()})
			if err != nil {
				t.Fatalf("StreamText: %v", err)
			}
			if err := res.ConsumeStream(); err != nil {
				t.Fatalf("ConsumeStream: %v", err)
			}
			return res.Output()
		}},
		{name: "tool input (types.Tool with SchemaFor Parameters)", run: func(t *testing.T, reply string) interface{} {
			var got interface{}
			tool := types.Tool{Name: "t", Parameters: ai.SchemaFor[coDoc](),
				Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
					got = in
					return "ok", nil
				}}
			if _, err := ai.GenerateText(ctx, ai.GenerateTextOptions{Model: coToolModel(reply), Prompt: "p", Tools: []types.Tool{tool}}); err != nil {
				t.Fatalf("GenerateText: %v", err)
			}
			if got == nil {
				t.Fatal("the tool was not called")
			}
			return got
		}},
		// The approved-input revalidation strips, then compares with the input
		// that was approved: a call that carries the stripped input passes, one
		// that still carries undeclared keys no longer matches its own schema
		// output and is reported invalid ("never change the operation approved").
		{name: "ValidateApprovedToolApprovals (stripped input)", run: func(t *testing.T, reply string) interface{} {
			return coApproval(t, coDecode(t, coWant).(map[string]interface{}), true)
		}},
		{name: "ValidateApprovedToolApprovals (undeclared keys)", want: `"invalid"`, run: func(t *testing.T, reply string) interface{} {
			return coApproval(t, coDecode(t, reply).(map[string]interface{}), false)
		}},
		// ValidateUIMessages validates against the schema and returns the
		// messages as given (TS returns the input messages, not the parsed value).
		{name: "ValidateUIMessages tool input", want: coReply, run: func(t *testing.T, reply string) interface{} {
			tool := types.Tool{Name: "t", Parameters: ai.SchemaFor[coDoc]()}
			msgs := `[{"id":"m1","role":"assistant","parts":[{"type":"tool-t","toolCallId":"c1","state":"input-available","input":` + reply + `}]}]`
			out, err := ai.ValidateUIMessages(context.Background(), ai.ValidateUIMessagesOptions{Messages: msgs, Tools: []types.Tool{tool}})
			if err != nil {
				t.Fatalf("ValidateUIMessages must accept undeclared keys in a tool input (open schema): %v", err)
			}
			part, ok := out[0].Parts[0].(ai.ToolUIPart)
			if !ok {
				if pp, ok2 := out[0].Parts[0].(*ai.ToolUIPart); ok2 {
					return pp.Input
				}
				t.Fatalf("part is %T", out[0].Parts[0])
			}
			return part.Input
		}},
		{name: "typed tool (ai.NewTool)", run: func(t *testing.T, reply string) interface{} {
			var got interface{}
			tool, err := ai.NewTool("t", "d", func(_ context.Context, in coDoc, _ types.ToolExecutionOptions) (string, error) {
				got = in
				return "ok", nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ai.GenerateText(ctx, ai.GenerateTextOptions{Model: coToolModel(reply), Prompt: "p", Tools: []types.Tool{tool}}); err != nil {
				t.Fatalf("GenerateText: %v", err)
			}
			if got == nil {
				t.Fatal("the tool was not called")
			}
			return got
		}},
	}
}

// coApproval runs ValidateApprovedToolApprovals for one approved call of a
// SchemaFor tool and returns the approved arguments ("approved" case) or the
// string "invalid".
func coApproval(t *testing.T, args map[string]interface{}, wantApproved bool) interface{} {
	t.Helper()
	tool := types.Tool{Name: "t", Parameters: ai.SchemaFor[coDoc](),
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		}}
	call := types.ToolCall{ID: "c1", ToolName: "t", Arguments: args}
	res, err := ai.ValidateApprovedToolApprovals(context.Background(), ai.ValidateApprovedToolApprovalsOptions{
		ApprovedToolApprovals: []ai.CollectedToolApproval{{
			ToolCall:         call,
			ApprovalRequest:  types.ToolApprovalRequestContent{ApprovalID: "a1", ToolCall: call},
			ApprovalResponse: types.ToolApprovalResponseContent{ApprovalID: "a1", Approved: true},
		}},
		Tools: []types.Tool{tool},
	})
	if err != nil {
		t.Fatalf("ValidateApprovedToolApprovals: %v", err)
	}
	if len(res.InvalidToolApprovals) > 0 {
		if wantApproved {
			t.Fatalf("the stripped input was reported invalid: %v", res.InvalidToolApprovals[0].Error)
		}
		return "invalid"
	}
	if len(res.ApprovedToolApprovals) != 1 {
		t.Fatalf("approved = %d, denied = %d", len(res.ApprovedToolApprovals), len(res.DeniedToolApprovals))
	}
	return res.ApprovedToolApprovals[0].ToolCall.Arguments
}

// coNormalize returns v as a decoded JSON document.
func coNormalize(t *testing.T, v interface{}) interface{} {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %T: %v", v, err)
	}
	var out interface{}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func coDecode(t *testing.T, doc string) interface{} {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal([]byte(doc), &v); err != nil {
		t.Fatalf("fixture is not JSON: %v", err)
	}
	return v
}

func TestSchemaClosedOpenMatrix(t *testing.T) {
	want := coDecode(t, coWant)
	seen := map[string]bool{}
	for _, p := range coPaths() {
		if seen[p.name] {
			t.Fatalf("duplicate path %q", p.name)
		}
		seen[p.name] = true
		t.Run(p.name, func(t *testing.T) {
			wantDoc := want
			if p.want != "" {
				wantDoc = coDecode(t, p.want)
			}
			got := coNormalize(t, p.run(t, coReply))
			if !reflect.DeepEqual(got, wantDoc) {
				gb, _ := json.MarshalIndent(got, "", " ")
				wb, _ := json.MarshalIndent(wantDoc, "", " ")
				t.Errorf("path %q returned a value with undeclared keys or without declared ones.\n got: %s\nwant: %s", p.name, gb, wb)
			}
		})
	}
}

// ---- Validate (the open schema) and the schema sent (the closed one) ----

// coSet sets or deletes ("delete" sentinel) the member at a dotted path
// ("items.0.v") of a decoded document.
type coDelete struct{}

func coSet(t *testing.T, doc interface{}, path string, value interface{}) {
	t.Helper()
	parts := strings.Split(path, ".")
	cur := doc
	for i, p := range parts {
		last := i == len(parts)-1
		switch n := cur.(type) {
		case map[string]interface{}:
			if last {
				if _, del := value.(coDelete); del {
					delete(n, p)
				} else {
					n[p] = value
				}
				return
			}
			cur = n[p]
		case []interface{}:
			var idx int
			if _, err := fmt.Sscanf(p, "%d", &idx); err != nil || idx >= len(n) {
				t.Fatalf("bad path %q", path)
			}
			if last {
				n[idx] = value
				return
			}
			cur = n[idx]
		default:
			t.Fatalf("path %q leaves the document at %q", path, p)
		}
	}
}

func TestSchemaClosedOpenValidate(t *testing.T) {
	validator := ai.SchemaFor[coDoc]().Validator()

	// The schema the model is sent is closed everywhere; the one that validates is open.
	data, err := json.Marshal(ai.SchemaFor[coDoc]())
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]interface{}
	_ = json.Unmarshal(data, &wire)
	sfCheckStructure(t, "SchemaFor[coDoc] (sent to the model)", wire)
	if wire["additionalProperties"] != false {
		t.Errorf("the schema sent to the model is not closed at the root: %s", data)
	}
	if err := validator.Validate(coDecode(t, coReply)); err != nil {
		t.Errorf("Validate must accept undeclared keys at every placement (it is the open schema): %v", err)
	}
	if err := validator.Validate(coDecode(t, coWant)); err != nil {
		t.Errorf("Validate rejects the expected document: %v", err)
	}
	after, _ := json.Marshal(ai.SchemaFor[coDoc]())
	if string(after) != string(data) {
		t.Errorf("validating changed the schema sent to the model:\n before %s\n after  %s", data, after)
	}

	// Still errors: missing required key, null, wrong type, at each placement
	// (nested, array item, map value, recursive definition).
	for _, c := range []struct {
		name  string
		path  string
		value interface{}
		ok    bool
	}{
		{"missing root fullName", "fullName", coDelete{}, false},
		{"missing id (promoted from the embedded struct)", "id", coDelete{}, false},
		{"missing nested v", "inner.v", coDelete{}, false},
		{"wrong type nested v", "inner.v", "x", false},
		{"null nested struct", "inner", nil, false},
		{"null pointer field is allowed", "ptr", nil, true},
		{"missing pointer target v", "ptr.v", coDelete{}, false},
		{"missing array item v", "items.1.v", coDelete{}, false},
		{"wrong type array item v", "items.0.v", true, false},
		{"missing map value v", "byKey.k.v", coDelete{}, false},
		{"missing recursive name", "rec.kids.0.name", coDelete{}, false},
		{"missing deep recursive kids", "rec.kids.0.kids.0.kids", coDelete{}, false},
		{"wrong type deep recursive name", "rec.kids.0.kids.0.name", float64(1), false},
		{"null loose map is not an object", "loose", nil, false},
		{"any accepts anything", "free", "text", true},
		{"extra key in a recursive definition", "rec.kids.0.kids.0.zzz", float64(1), true},
		{"case variant of a declared key", "fullname", "x", true},
	} {
		doc := coDecode(t, coReply)
		coSet(t, doc, c.path, c.value)
		err := validator.Validate(doc)
		if c.ok && err != nil {
			t.Errorf("%s: Validate(reply with %s) = %v, want nil", c.name, c.path, err)
		}
		if !c.ok && err == nil {
			t.Errorf("%s: Validate(reply with %s changed) = nil, want an error", c.name, c.path)
		}
	}
}

// ---- hand-written schemas keep what they are given ----

func TestSchemaClosedOpenHandWritten(t *testing.T) {
	open := schema.NewSimpleJSONSchema(map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{"name": map[string]interface{}{"type": "string"}},
	})
	closed := schema.NewSimpleJSONSchema(map[string]interface{}{
		"type":                 "object",
		"properties":           map[string]interface{}{"name": map[string]interface{}{"type": "string"}},
		"required":             []interface{}{"name"},
		"additionalProperties": false,
	})
	ctx := context.Background()
	reply := `{"name":"a","extra":1,"NAME":"b"}`

	t.Run("open: Validate accepts and GenerateObject keeps unknown keys", func(t *testing.T) {
		if err := open.Validator().Validate(coDecode(t, reply)); err != nil {
			t.Errorf("Validate: %v", err)
		}
		res, err := ai.GenerateObject(ctx, ai.GenerateObjectOptions{Model: coTextModel(reply), Prompt: "p", Schema: open}) //nolint:staticcheck // the legacy object API is the path under test
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(coNormalize(t, res.Object), coDecode(t, reply)) {
			t.Errorf("a hand-written schema must keep unknown keys: got %v", res.Object)
		}
		// the same through a tool's input
		var got map[string]interface{}
		tool := types.Tool{Name: "t", Parameters: open, Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			got = in
			return "ok", nil
		}}
		if _, err := ai.GenerateText(ctx, ai.GenerateTextOptions{Model: coToolModel(reply), Prompt: "p", Tools: []types.Tool{tool}}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(coNormalize(t, got), coDecode(t, reply)) {
			t.Errorf("a hand-written schema's tool input must keep unknown keys: got %v", got)
		}
	})
	t.Run("closed: Validate rejects an extra key", func(t *testing.T) {
		if err := closed.Validator().Validate(coDecode(t, `{"name":"a"}`)); err != nil {
			t.Errorf("Validate of a valid document: %v", err)
		}
		if err := closed.Validator().Validate(coDecode(t, reply)); err == nil {
			t.Error("a hand-written closed schema must reject an undeclared key")
		}
	})
	t.Run("SchemaFor and hand-written differ only by the closing", func(t *testing.T) {
		type named struct {
			Name string `json:"name"`
		}
		sentWithMarker, err := json.Marshal(ai.SchemaFor[named]())
		if err != nil {
			t.Fatal(err)
		}
		// SchemaFor also writes the draft-07 root marker TS zodSchema writes.
		var root map[string]interface{}
		if err := json.Unmarshal(sentWithMarker, &root); err != nil {
			t.Fatal(err)
		}
		if root["$schema"] != "http://json-schema.org/draft-07/schema#" {
			t.Errorf("SchemaFor $schema = %v", root["$schema"])
		}
		delete(root, "$schema")
		sent, err := json.Marshal(root)
		if err != nil {
			t.Fatal(err)
		}
		sentClosed, _ := json.Marshal(closed)
		if !sfSameJSON(sent, sentClosed) {
			t.Errorf("SchemaFor sends %s; the hand-written closed schema is %s", sent, sentClosed)
		}
	})
}

// ---- open members of a SchemaFor type stay open ----

func TestSchemaClosedOpenOpenMembers(t *testing.T) {
	type holder struct {
		M map[string]any  `json:"m"`
		A any             `json:"a"`
		R json.RawMessage `json:"r"`
		T map[string]struct {
			K int `json:"k"`
		} `json:"t"`
	}
	data, err := json.Marshal(ai.SchemaFor[holder]())
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]interface{}
	_ = json.Unmarshal(data, &wire)
	props := wire["properties"].(map[string]interface{})
	if m := props["m"].(map[string]interface{}); m["additionalProperties"] != true {
		t.Errorf("map[string]any must stay open (additionalProperties true): %v", m)
	}
	for _, name := range []string{"a", "r"} {
		if len(props[name].(map[string]interface{})) != 0 {
			t.Errorf("property %q (any / RawMessage) must accept any value: %v", name, props[name])
		}
	}
	tv := props["t"].(map[string]interface{})["additionalProperties"].(map[string]interface{})
	if tv["additionalProperties"] != false {
		t.Errorf("a struct inside a map value is closed: %v", tv)
	}
	out := ai.ObjectOutput[holder](ai.ObjectOutputOptions{Schema: ai.SchemaFor[holder]()})
	got, err := out.ParseCompleteOutput(context.Background(), ai.ParseCompleteOutputOptions{
		Text: `{"m":{"x":{"y":1}},"a":{"keep":1},"r":{"keep":2},"t":{"k1":{"k":1,"drop":2}}}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	gotDoc := coNormalize(t, got)
	wantDoc := coDecode(t, `{"m":{"x":{"y":1}},"a":{"keep":1},"r":{"keep":2},"t":{"k1":{"k":1}}}`)
	if !reflect.DeepEqual(gotDoc, wantDoc) {
		t.Errorf("open members must keep their keys and struct map values lose theirs:\n got  %v\n want %v", gotDoc, wantDoc)
	}
}

// coSites lists every function of pkg/ai that strips undeclared keys from a
// parsed value (a call of sfStripUnknown), with the paths of coPaths that reach
// it. The scan below fails when a new site appears or an old one disappears.
var coSites = map[string][]string{
	"object.go: parseStreamFinal":                                    {"GenerateObject (object)", "GenerateObject (array elements)", "StreamObject final object", "StreamObject array elements"},
	"object.go: parseStreamPartial":                                  {"StreamObject last partial object", "StreamObject array elements"},
	"object_array_stream.go: objectArrayStreamParser.elementDone":    {"StreamObject array elements"},
	"output.go: objectOutput.ParseCompleteOutput":                    {"ObjectOutput.ParseCompleteOutput", "GenerateText Output", "StreamText Output"},
	"output.go: objectOutput.ParsePartialOutput":                     {"ObjectOutput.ParsePartialOutput"},
	"output.go: arrayOutput.ParseCompleteOutput":                     {"ArrayOutput.ParseCompleteOutput"},
	"output.go: arrayOutput.ParsePartialOutput":                      {"ArrayOutput.ParsePartialOutput"},
	"provider_tool_input_strip.go: stripUndeclaredProviderToolInput": {"tool input (types.Tool with SchemaFor Parameters)", "ValidateApprovedToolApprovals (stripped input)", "ValidateApprovedToolApprovals (undeclared keys)", "ValidateUIMessages tool input"},
	"typed_tool.go: newTypedTool":                                    {"typed tool (ai.NewTool)"},
}

// coStripSites returns "<file>: <function>" for every function of the non-test
// files of pkg/ai that calls sfStripUnknown.
func coStripSites(t *testing.T) []string {
	t.Helper()
	dir := filepath.Join("..", "ai")
	files := coParseFiles(t, dir)
	var sites []string
	for range 1 {
		for fname, file := range files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				found := false
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok {
						if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "sfStripUnknown" {
							found = true
						}
					}
					return true
				})
				if !found || fn.Name.Name == "sfStripUnknown" {
					continue
				}
				name := fn.Name.Name
				if fn.Recv != nil && len(fn.Recv.List) == 1 {
					rt := fn.Recv.List[0].Type
					if star, ok := rt.(*ast.StarExpr); ok {
						rt = star.X
					}
					if ix, ok := rt.(*ast.IndexExpr); ok {
						rt = ix.X
					}
					if id, ok := rt.(*ast.Ident); ok {
						name = id.Name + "." + name
					}
				}
				sites = append(sites, filepath.Base(fname)+": "+name)
			}
		}
	}
	sort.Strings(sites)
	return sites
}

// TestSchemaClosedOpenStripSitesRegistry fails when a function of pkg/ai strips
// keys (calls sfStripUnknown) and is not in coSites, or a listed site is gone,
// or a site names a path that coPaths does not have.
func TestSchemaClosedOpenStripSitesRegistry(t *testing.T) {
	have := map[string]bool{}
	for _, p := range coPaths() {
		have[p.name] = true
	}
	found := coStripSites(t)
	foundSet := map[string]bool{}
	for _, s := range found {
		foundSet[s] = true
		paths, ok := coSites[s]
		if !ok {
			t.Errorf("pkg/ai %s strips undeclared keys but is not in coSites (pkg/schema/closed_open_test.go): add the line  %q: {<path names>},  and a coPaths entry that reaches it", s, s)
		}
		if ok && len(paths) == 0 {
			t.Errorf("coSites[%q] names no path", s)
		}
	}
	for s, paths := range coSites {
		if !foundSet[s] {
			t.Errorf("coSites lists %q, but no such function calls sfStripUnknown any more: remove or rename the line", s)
		}
		for _, p := range paths {
			if !have[p] {
				t.Errorf("coSites[%q] names path %q, which is not in coPaths", s, p)
			}
		}
	}
}

// coParseFiles parses the non-test Go files of dir.
func coParseFiles(t *testing.T, dir string) map[string]*ast.File {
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
