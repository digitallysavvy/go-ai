package ai

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The TS uiMessagesSchema reports, for the first invalid message, the leaf path
// of every failing field (zod objects collect all issues; arrays stop at the
// first invalid element). Each row below is one validated shape; the expected
// paths come from the TS schema (validate-ui-messages.ts, citation.ts) in key
// order, not from Go output. Issues are compared by path; the texts are covered
// by the tests that pin them.
func uiIssuePaths(t *testing.T, messages string) []string {
	t.Helper()
	issues := r100stream3Issues(t, messages)
	var paths []string
	for _, line := range strings.Split(issues, "\n") {
		path := ""
		if strings.HasPrefix(line, "[") {
			path, _, _ = strings.Cut(line, ": ")
		}
		paths = append(paths, path)
	}
	return paths
}

func uiOnePart(role, part string) string {
	return `[{"id":"1","role":"` + role + `","parts":[` + part + `]}]`
}

func TestValidateUIMessagesIssuePathsPerShape(t *testing.T) {
	const p = "[0].parts[0]."
	pathsOf := func(rel ...string) []string {
		out := make([]string, len(rel))
		for i, r := range rel {
			out[i] = p + r
		}
		return out
	}
	rows := []struct {
		name, messages string
		want           []string
	}{
		// messages and message
		{"messages not an array", `{}`, []string{""}},
		{"empty messages", `[]`, []string{""}},
		{"message not an object", `[1]`, []string{"[0]"}},
		{"message missing everything", `[{}]`, []string{"[0].id", "[0].role", "[0].parts"}},
		{"message wrong types", `[{"id":1,"role":"robot","parts":{}}]`, []string{"[0].id", "[0].role", "[0].parts"}},
		{"first invalid message only", `[{"id":"1","role":"user","parts":[{"type":"step-start"}]},{"id":"2"},{}]`, []string{"[1].role", "[1].parts"}},
		{"user message without parts", `[{"id":"1","role":"user","parts":[]}]`, []string{"[0].parts"}},
		{"no parts check after another issue", `[{"id":1,"role":"user","parts":[]}]`, []string{"[0].id"}},
		{"part not an object", `[{"id":"1","role":"user","parts":["x"]}]`, []string{"[0].parts[0]"}},
		{"first invalid part only", `[{"id":"1","role":"user","parts":[{"type":"step-start"},{"type":"text"},{}]}]`, []string{"[0].parts[1].text"}},
		{"unknown part type", uiOnePart("user", `{"type":"nope"}`), pathsOf("type")},
		{"missing part type", uiOnePart("user", `{}`), pathsOf("type")},

		// static parts
		{"text missing text", uiOnePart("user", `{"type":"text"}`), pathsOf("text")},
		{"text wrong types", uiOnePart("user", `{"type":"text","text":1,"citations":1,"state":"x","providerMetadata":[]}`), pathsOf("text", "citations", "state", "providerMetadata")},
		{"text provider is not a record", uiOnePart("user", `{"type":"text","text":"a","providerMetadata":{"b":1,"a":2,"c":{}}}`), pathsOf("providerMetadata.a", "providerMetadata.b")},
		{"citation not an object", uiOnePart("assistant", `{"type":"text","text":"a","citations":[1]}`), pathsOf("citations[0]")},
		{"citation missing source", uiOnePart("assistant", `{"type":"text","text":"a","citations":[{}]}`), pathsOf("citations[0].source")},
		{"citation source type unknown", uiOnePart("assistant", `{"type":"text","text":"a","citations":[{"source":{"sourceType":"x"}}]}`), pathsOf("citations[0].source.sourceType")},
		{"citation url source fields", uiOnePart("assistant", `{"type":"text","text":"a","citations":[{"source":{"type":"x","sourceType":"url","title":1,"providerMetadata":1}}]}`),
			pathsOf("citations[0].source.type", "citations[0].source.id", "citations[0].source.url", "citations[0].source.title", "citations[0].source.providerMetadata")},
		{"citation document source fields", uiOnePart("assistant", `{"type":"text","text":"a","citations":[{"source":{"type":"source","sourceType":"document","filename":1}}]}`),
			pathsOf("citations[0].source.id", "citations[0].source.mediaType", "citations[0].source.title", "citations[0].source.filename")},
		{"citation indexes and cited text", uiOnePart("assistant", `{"type":"text","text":"a","citations":[{"source":{"type":"source","sourceType":"url","id":"1","url":"u"},"startIndex":-1,"endIndex":"x","citedText":1}]}`),
			pathsOf("citations[0].startIndex", "citations[0].endIndex", "citations[0].citedText")},
		{"citation start index fraction", uiOnePart("assistant", `{"type":"text","text":"a","citations":[{"source":{"type":"source","sourceType":"url","id":"1","url":"u"},"startIndex":1.5}]}`),
			pathsOf("citations[0].startIndex")},
		{"first invalid citation only", uiOnePart("assistant", `{"type":"text","text":"a","citations":[{"source":{"type":"source","sourceType":"url","id":"1","url":"u"}},{},{}]}`), pathsOf("citations[1].source")},
		{"reasoning wrong types", uiOnePart("assistant", `{"type":"reasoning","id":1,"state":"x","providerMetadata":1}`), pathsOf("id", "text", "state", "providerMetadata")},
		{"custom missing kind", uiOnePart("assistant", `{"type":"custom"}`), pathsOf("kind")},
		{"source-url wrong types", uiOnePart("assistant", `{"type":"source-url","title":1,"providerMetadata":1}`), pathsOf("sourceId", "url", "title", "providerMetadata")},
		{"source-document wrong types", uiOnePart("assistant", `{"type":"source-document","filename":1,"providerMetadata":1}`), pathsOf("sourceId", "mediaType", "title", "filename", "providerMetadata")},
		{"file wrong types", uiOnePart("assistant", `{"type":"file","filename":1,"providerReference":{"b":1,"a":2},"providerMetadata":1}`), pathsOf("mediaType", "filename", "url", "providerReference.a", "providerReference.b", "providerMetadata")},
		{"file provider reference not a record", uiOnePart("assistant", `{"type":"file","mediaType":"a","url":"u","providerReference":[]}`), pathsOf("providerReference")},
		{"reasoning-file wrong types", uiOnePart("assistant", `{"type":"reasoning-file","providerMetadata":1}`), pathsOf("mediaType", "url", "providerMetadata")},
		{"step-start has no fields", uiOnePart("assistant", `{"type":"step-start"},{"type":"nope"}`), []string{"[0].parts[1].type"}},
		{"steering missing id and parts", uiOnePart("assistant", `{"type":"steering-message"}`), pathsOf("id", "parts")},
		{"steering parts not an array", uiOnePart("assistant", `{"type":"steering-message","id":"s","parts":{}}`), pathsOf("parts")},
		{"steering part not an object", uiOnePart("assistant", `{"type":"steering-message","id":"s","parts":[1]}`), pathsOf("parts[0]")},
		{"steering part unknown type", uiOnePart("assistant", `{"type":"steering-message","id":"s","parts":[{"type":"x"}]}`), pathsOf("parts[0].type")},
		{"steering text part", uiOnePart("assistant", `{"type":"steering-message","id":"s","parts":[{"type":"text","providerMetadata":1}]}`), pathsOf("parts[0].text", "parts[0].providerMetadata")},
		{"steering file part", uiOnePart("assistant", `{"type":"steering-message","id":"s","parts":[{"type":"file","filename":1,"providerReference":{"k":1}}]}`),
			pathsOf("parts[0].mediaType", "parts[0].filename", "parts[0].url", "parts[0].providerReference.k")},
		{"steering id and part together", uiOnePart("assistant", `{"type":"steering-message","id":1,"parts":[{"type":"text"}]}`), pathsOf("id", "parts[0].text")},

		// data parts
		{"data part wrong types", uiOnePart("assistant", `{"type":"data-x","id":1}`), pathsOf("id", "data")},

		// tool parts: every key wrong, in the key order of each state's TS schema
		{"static input-streaming", uiOnePart("assistant", `{"type":"tool-a","state":"input-streaming","toolCallId":1,"title":1,"toolMetadata":[],"providerExecuted":"x","callProviderMetadata":1,"rawInput":1,"inputEncoding":"x","output":1,"errorText":1,"approval":1}`),
			pathsOf("toolCallId", "title", "toolMetadata", "providerExecuted", "callProviderMetadata", "rawInput", "inputEncoding", "output", "errorText", "approval")},
		{"static input-available", uiOnePart("assistant", `{"type":"tool-a","state":"input-available","toolCallId":1,"title":1,"toolMetadata":[],"providerExecuted":"x","output":1,"errorText":1,"callProviderMetadata":1,"approval":1}`),
			pathsOf("toolCallId", "title", "toolMetadata", "providerExecuted", "input", "output", "errorText", "callProviderMetadata", "approval")},
		{"static approval-requested", uiOnePart("assistant", `{"type":"tool-a","state":"approval-requested","toolCallId":1,"providerExecuted":"x","output":1,"errorText":1,"callProviderMetadata":1,"approval":{"id":1,"approved":true,"requestReason":1,"reason":"r","isAutomatic":"x","signature":1}}`),
			pathsOf("toolCallId", "input", "providerExecuted", "output", "errorText", "callProviderMetadata", "approval.id", "approval.approved", "approval.requestReason", "approval.reason", "approval.isAutomatic", "approval.signature")},
		{"static approval-requested without approval", uiOnePart("assistant", `{"type":"tool-a","state":"approval-requested","toolCallId":"1","input":{}}`), pathsOf("approval")},
		{"static approval-responded", uiOnePart("assistant", `{"type":"tool-a","state":"approval-responded","toolCallId":"1","input":{},"approval":{"approved":"x","reason":1}}`),
			pathsOf("approval.id", "approval.approved", "approval.reason")},
		{"static output-available", uiOnePart("assistant", `{"type":"tool-a","state":"output-available","toolCallId":1,"providerExecuted":"x","errorText":1,"callProviderMetadata":1,"resultProviderMetadata":1,"preliminary":"x","approval":{"id":1,"approved":false}}`),
			pathsOf("toolCallId", "providerExecuted", "input", "output", "errorText", "callProviderMetadata", "resultProviderMetadata", "preliminary", "approval.id", "approval.approved")},
		{"static output-error", uiOnePart("assistant", `{"type":"tool-a","state":"output-error","toolCallId":1,"providerExecuted":"x","output":1,"callProviderMetadata":1,"resultProviderMetadata":1,"approval":{"id":1,"approved":false}}`),
			pathsOf("toolCallId", "providerExecuted", "output", "errorText", "callProviderMetadata", "resultProviderMetadata", "approval.id", "approval.approved")},
		{"static output-denied", uiOnePart("assistant", `{"type":"tool-a","state":"output-denied","toolCallId":1,"providerExecuted":"x","output":1,"errorText":1,"callProviderMetadata":1,"approval":{"id":1,"approved":true}}`),
			pathsOf("toolCallId", "providerExecuted", "input", "output", "errorText", "callProviderMetadata", "approval.id", "approval.approved")},
		{"tool state unknown", uiOnePart("assistant", `{"type":"tool-a","state":"x","toolCallId":1}`), pathsOf("state")},
		{"dynamic input-streaming", uiOnePart("assistant", `{"type":"dynamic-tool","dynamic":true,"state":"input-streaming","toolCallId":1,"title":1,"toolMetadata":[],"providerExecuted":"x","callProviderMetadata":1,"rawInput":1,"inputEncoding":"x","output":1,"errorText":1,"approval":1}`),
			pathsOf("dynamic", "toolName", "toolCallId", "title", "toolMetadata", "rawInput", "inputEncoding", "providerExecuted", "callProviderMetadata", "output", "errorText", "approval")},
		{"dynamic input-available", uiOnePart("assistant", `{"type":"dynamic-tool","state":"input-available","toolCallId":1,"providerExecuted":"x","output":1,"errorText":1,"callProviderMetadata":1,"approval":1}`),
			pathsOf("toolName", "toolCallId", "input", "providerExecuted", "output", "errorText", "callProviderMetadata", "approval")},
		{"dynamic approval-responded", uiOnePart("assistant", `{"type":"dynamic-tool","toolName":"a","state":"approval-responded","toolCallId":"1","providerExecuted":"x","output":1,"errorText":1,"callProviderMetadata":1,"approval":{"id":"a","approved":1}}`),
			pathsOf("input", "providerExecuted", "output", "errorText", "callProviderMetadata", "approval.approved")},
		{"dynamic output-available", uiOnePart("assistant", `{"type":"dynamic-tool","toolName":"a","state":"output-available","toolCallId":"1","providerExecuted":"x","errorText":1,"callProviderMetadata":1,"resultProviderMetadata":1,"preliminary":"x","approval":{"id":"a","approved":false}}`),
			pathsOf("input", "providerExecuted", "output", "errorText", "callProviderMetadata", "resultProviderMetadata", "preliminary", "approval.approved")},
		{"dynamic output-error", uiOnePart("assistant", `{"type":"dynamic-tool","toolName":"a","state":"output-error","toolCallId":"1","providerExecuted":"x","output":1,"callProviderMetadata":1,"resultProviderMetadata":1,"approval":{"id":"a","approved":false}}`),
			pathsOf("providerExecuted", "output", "errorText", "callProviderMetadata", "resultProviderMetadata", "approval.approved")},
		{"dynamic output-denied", uiOnePart("assistant", `{"type":"dynamic-tool","toolName":"a","state":"output-denied","toolCallId":"1","providerExecuted":"x","output":1,"errorText":1,"callProviderMetadata":1,"approval":{"id":"a","approved":true}}`),
			pathsOf("input", "providerExecuted", "output", "errorText", "callProviderMetadata", "approval.approved")},
		{"dynamic tool unknown state", uiOnePart("assistant", `{"type":"dynamic-tool","toolName":"a","toolCallId":"1"}`), pathsOf("state")},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			assert.Equal(t, row.want, uiIssuePaths(t, row.messages))
		})
	}
}

func TestValidateUIMessagesNonFiniteNumberPerLocation(t *testing.T) {
	const bad = "1e999"
	nest := func(depth int) string { return strings.Repeat("[", depth) + bad + strings.Repeat("]", depth) }
	rejected := []struct {
		name, messages, wantPath string
	}{
		{"text provider metadata", uiOnePart("user", `{"type":"text","text":"a","providerMetadata":{"p":{"k":[`+bad+`]}}}`), "[0].parts[0].providerMetadata.p.k[0]"},
		{"deep nesting", uiOnePart("user", `{"type":"text","text":"a","providerMetadata":{"p":{"k":`+nest(300)+`}}}`), "[0].parts[0].providerMetadata.p.k" + strings.Repeat("[0]", 300)},
		{"tool metadata", uiOnePart("assistant", `{"type":"dynamic-tool","toolName":"a","toolCallId":"1","state":"input-available","input":{},"toolMetadata":{"k":[[`+bad+`]]}}`), "[0].parts[0].toolMetadata.k[0][0]"},
		{"call provider metadata", uiOnePart("assistant", `{"type":"tool-a","toolCallId":"1","state":"input-available","input":{},"callProviderMetadata":{"p":{"k":`+bad+`}}}`), "[0].parts[0].callProviderMetadata.p.k"},
		{"result provider metadata", uiOnePart("assistant", `{"type":"tool-a","toolCallId":"1","state":"output-available","input":{},"output":1,"resultProviderMetadata":{"p":{"k":`+bad+`}}}`), "[0].parts[0].resultProviderMetadata.p.k"},
		{"citation provider metadata", uiOnePart("assistant", `{"type":"text","text":"a","citations":[{"source":{"type":"source","sourceType":"url","id":"1","url":"u","providerMetadata":{"p":{"k":[`+bad+`]}}}}]}`), "[0].parts[0].citations[0].source.providerMetadata.p.k[0]"},
		{"steering provider metadata", uiOnePart("assistant", `{"type":"steering-message","id":"s","parts":[{"type":"text","text":"a","providerMetadata":{"p":{"k":`+bad+`}}}]}`), "[0].parts[0].parts[0].providerMetadata.p.k"},
		// z.unknown() values TS accepts as they are; a Go UIMessage cannot carry
		// the number, so it is rejected with the path of the number.
		{"message metadata", `[{"id":"1","role":"user","metadata":{"k":[` + bad + `]},"parts":[{"type":"step-start"}]}]`, "[0].metadata.k[0]"},
		{"tool input", uiOnePart("assistant", `{"type":"tool-a","toolCallId":"1","state":"input-available","input":{"k":`+bad+`}}`), "[0].parts[0].input.k"},
		{"data part data", uiOnePart("assistant", `{"type":"data-a","data":[`+bad+`]}`), "[0].parts[0].data[0]"},
	}
	for _, row := range rejected {
		t.Run("rejected "+row.name, func(t *testing.T) {
			assert.Equal(t, []string{row.wantPath}, uiIssuePaths(t, row.messages))
			assert.Contains(t, r100stream3Issues(t, row.messages), uiInvalidJSONValueMessage)
		})
	}

	// TS strips unknown properties without reading them: a non-finite number in
	// one is ignored, at every level.
	t.Run("ignored in unknown properties", func(t *testing.T) {
		raw := `[{"id":"1","role":"assistant","extra":` + bad + `,"parts":[` +
			`{"type":"text","text":"a","extra":[` + bad + `],"citations":[{"extra":` + bad + `,"source":{"type":"source","sourceType":"url","id":"1","url":"u","extra":{"k":` + bad + `}}}]},` +
			`{"type":"tool-a","toolCallId":"1","state":"input-available","input":{},"extra":` + bad + `},` +
			`{"type":"tool-a","toolCallId":"2","state":"output-available","input":{},"output":1,"approval":{"id":"a","approved":true,"extra":` + bad + `}},` +
			`{"type":"data-a","data":1,"extra":` + bad + `}]}]`
		msgs, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: json.RawMessage(raw)})
		require.NoError(t, err)
		encoded, err := json.Marshal(msgs)
		require.NoError(t, err)
		assert.NotContains(t, string(encoded), "extra")
		assert.NotContains(t, string(encoded), "999")
	})

	// A Go value: a NaN in a map is a path-carrying issue in a validated value
	// and ignored in an unknown property; one inside a typed message is reported
	// at the path of its JSON field.
	t.Run("go map values", func(t *testing.T) {
		part := map[string]interface{}{"type": "text", "text": "a", "providerMetadata": map[string]interface{}{"p": map[string]interface{}{"k": []interface{}{math.NaN()}}}}
		_, issues := tsPC12ValidateIssues(t, tsPC12ValidateMessages("user", part))
		assert.True(t, strings.HasPrefix(issues, "[0].parts[0].providerMetadata.p.k[0]: "), issues)
		ignored := map[string]interface{}{"type": "text", "text": "a", "extra": math.Inf(1)}
		_, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: tsPC12ValidateMessages("user", ignored)})
		require.NoError(t, err)
	})
	t.Run("go typed message", func(t *testing.T) {
		msgs := []UIMessage{{ID: "1", Role: "user", Metadata: map[string]interface{}{"score": math.NaN()}, Parts: []UIMessagePart{&TextUIPart{Text: "a"}}}}
		_, issues := tsPC12ValidateIssues(t, msgs)
		assert.True(t, strings.HasPrefix(issues, "[0].metadata.score: "), issues)
	})
}
