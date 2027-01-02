package ai

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

const naportResumePrefix = `[
	{"type":"start-step"},
	{"type":"reasoning-start","id":"reasoning-1"},
	{"type":"reasoning-delta","id":"reasoning-1","delta":"Thinking"},
	{"type":"text-start","id":"text-1"},
	{"type":"text-delta","id":"text-1","delta":"Hello"}
]`

const naportResumeSuffix = `[
	{"type":"reasoning-delta","id":"reasoning-1","delta":" done."},
	{"type":"reasoning-end","id":"reasoning-1"},
	{"type":"text-delta","id":"text-1","delta":" world!"},
	{"type":"text-end","id":"text-1"},
	{"type":"finish-step"},
	{"type":"finish"}
]`

const naportResumeExpected = `{"id":"answer-1","role":"assistant","parts":[
	{"type":"step-start"},
	{"type":"reasoning","id":"reasoning-1","text":"Thinking done.","state":"done"},
	{"type":"text","text":"Hello world!","state":"done"}
]}`

func naportUISeed(t *testing.T, raw string) *UIMessage {
	t.Helper()
	var seed UIMessage
	require.NoError(t, json.Unmarshal([]byte(raw), &seed))
	return &seed
}

func naportResumeInterrupted(t *testing.T) *UIMessage {
	t.Helper()
	started := v060c3Read(t, ReadUIMessagesOptions{
		Stream: v060c3Chunks(t, `[{"type":"start","messageId":"answer-1"},`+naportResumePrefix[1:]),
	})
	require.NotEmpty(t, started)
	seed := naportUISeed(t, started[len(started)-1])
	require.Len(t, seed.Parts, 3)
	return seed
}

func naportResumeCompare(t *testing.T, opts ReadUIMessagesOptions, want string) {
	t.Helper()
	snapshots := v060c3Read(t, opts)
	require.NotEmpty(t, snapshots)
	require.JSONEq(t, want, snapshots[len(snapshots)-1])
}

// TS key: d71a9eea11da
// TS: packages/ai/src/ui/chat.test.ts :: Chat > DefaultChatTransport resume after disconnect > rebuilds replayed parts with start message ID %s
func TestTSPortCodexNaportUIReplaysInterruptedMessage(t *testing.T) {
	for _, start := range []struct {
		name  string
		chunk string
	}{
		{"ExplicitID", `{"type":"start","messageId":"answer-1"}`},
		{"OmittedID", `{"type":"start"}`},
	} {
		t.Run(start.name, func(t *testing.T) {
			seed := naportResumeInterrupted(t)
			next := "[" + start.chunk + "," + naportResumePrefix[1:len(naportResumePrefix)-1] + "," + naportResumeSuffix[1:]
			naportResumeCompare(t, ReadUIMessagesOptions{
				Message: seed, ResetStateOnFirstMessageStart: true, Stream: v060c3Chunks(t, next),
			}, naportResumeExpected)
		})
	}
}

// TS key: a6b08d061cfe
// TS: packages/ai/src/ui/chat.test.ts :: Chat > should not copy the previous assistant message when resuming a stream
func TestTSPortCodexNaportUIResumeDoesNotCopyPreviousAssistant(t *testing.T) {
	seed := naportUISeed(t, `{"id":"assistant-1","role":"assistant","parts":[{"type":"text","text":"The previous result was 42."}]}`)
	naportResumeCompare(t, ReadUIMessagesOptions{
		Message: seed,
		Stream: v060c3Chunks(t, `[
			{"type":"start","messageId":"assistant-2"},
			{"type":"text-start","id":"text-1"},
			{"type":"text-delta","id":"text-1","delta":"The resumed result is 43."},
			{"type":"text-end","id":"text-1"},{"type":"finish"}
		]`),
	}, `{"id":"assistant-2","role":"assistant","parts":[{"type":"text","text":"The resumed result is 43.","state":"done"}]}`)
	original, err := json.Marshal(seed)
	require.NoError(t, err)
	require.JSONEq(t, `{"id":"assistant-1","role":"assistant","parts":[{"type":"text","text":"The previous result was 42."}]}`, string(original))
}

// TS key: e49affb29484
// TS: packages/ai/src/ui/chat.test.ts :: Chat > should start a separate resumed message after an answered approval
func TestTSPortCodexNaportUIResumeSeparatesAnsweredApproval(t *testing.T) {
	const prior = `{"id":"assistant-1","role":"assistant","metadata":{"label":"previous response"},"parts":[
		{"type":"text","text":"Please approve."},
		{"type":"tool-updateProduct","toolCallId":"call-1","state":"approval-responded","input":{"price":12},"approval":{"id":"approval-1","approved":true}}
	]}`
	seed := naportUISeed(t, prior)
	naportResumeCompare(t, ReadUIMessagesOptions{
		Message: seed,
		Stream: v060c3Chunks(t, `[
			{"type":"start","messageId":"assistant-2"},
			{"type":"text-start","id":"text-1"},
			{"type":"text-delta","id":"text-1","delta":"Updated."},
			{"type":"text-end","id":"text-1"},{"type":"finish"}
		]`),
	}, `{"id":"assistant-2","role":"assistant","parts":[{"type":"text","text":"Updated.","state":"done"}]}`)
	original, err := json.Marshal(seed)
	require.NoError(t, err)
	require.JSONEq(t, prior, string(original))
}

// TS key: 6d50c330fdf1
// TS: packages/ai/src/ui/chat.test.ts :: Chat > should continue a hydrated partial static tool call across repeated stream interruptions
func TestTSPortCodexNaportUIToolContinuesAcrossTwoInterruptions(t *testing.T) {
	seed := naportUISeed(t, `{"id":"assistant-1","role":"assistant","parts":[
		{"type":"tool-createDocument","toolCallId":"tool-1","state":"input-streaming","input":{"title":"Hel"},"rawInput":"{\"title\":\"Hel"}
	]}`)
	first, err := sendChunks(t, seed, []UIMessageChunk{
		{"type": "tool-input-delta", "toolCallId": "tool-1", "inputTextDelta": "lo"},
	})
	require.NoError(t, err)
	require.Len(t, first, 1)
	require.Equal(t, "assistant-1", first[0].ID)
	part := findToolUIMessagePart(first[0], "tool-createDocument")
	require.NotNil(t, part)
	require.Equal(t, "tool-1", part.ToolCallID)
	require.Equal(t, ToolStateInputStreaming, part.State)
	require.Equal(t, map[string]interface{}{"title": "Hello"}, part.Input)
	require.Equal(t, `{"title":"Hello`, part.RawInput)

	second, err := sendChunks(t, &first[0], []UIMessageChunk{
		{"type": "tool-input-delta", "toolCallId": "tool-1", "inputTextDelta": `"}`},
		{"type": "tool-input-available", "toolCallId": "tool-1", "toolName": "createDocument", "input": map[string]interface{}{"title": "Hello"}},
	})
	require.NoError(t, err)
	require.Len(t, second, 2)
	require.Equal(t, "assistant-1", second[1].ID)
	require.Len(t, second[1].Parts, 1)
	part = findToolUIMessagePart(second[1], "tool-createDocument")
	require.NotNil(t, part)
	require.Equal(t, "tool-1", part.ToolCallID)
	require.Equal(t, ToolStateInputAvailable, part.State)
	require.Equal(t, map[string]interface{}{"title": "Hello"}, part.Input)
	require.Nil(t, part.RawInput)
}

func naportResumeToolVariants(t *testing.T, seed, suffix, expected string) {
	t.Helper()
	for _, tc := range []struct {
		name   string
		prefix string
	}{
		{"OmittedStart", ""},
		{"SameIDStart", `{"type":"start","messageId":"assistant-1"},`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			naportResumeCompare(t, ReadUIMessagesOptions{
				Message: naportUISeed(t, seed),
				Stream:  v060c3Chunks(t, "["+tc.prefix+suffix[1:]),
			}, expected)
		})
	}
}

// TS key: 762b48c25b13
// TS: packages/ai/src/ui/chat.test.ts :: Chat > should resume an approved tool result in the existing assistant message with start ID %s
func TestTSPortCodexNaportUIResumeApprovedToolResult(t *testing.T) {
	const seed = `{"id":"assistant-1","role":"assistant","parts":[
		{"type":"tool-updateProduct","toolCallId":"call-1","state":"approval-responded","input":{"price":12},
		 "approval":{"id":"approval-1","approved":true}}
	]}`
	const suffix = `[
		{"type":"tool-output-available","toolCallId":"call-1","output":{"price":12}},
		{"type":"text-start","id":"text-1"},
		{"type":"text-delta","id":"text-1","delta":"Updated."},
		{"type":"text-end","id":"text-1"},{"type":"finish"}
	]`
	const want = `{"id":"assistant-1","role":"assistant","parts":[
		{"type":"tool-updateProduct","toolCallId":"call-1","state":"output-available","input":{"price":12},
		 "output":{"price":12},"approval":{"id":"approval-1","approved":true}},
		{"type":"text","text":"Updated.","state":"done"}
	]}`
	naportResumeToolVariants(t, seed, suffix, want)
}

// TS key: af7ae5208041
// TS: packages/ai/src/ui/chat.test.ts :: Chat > should resume a provider-executed tool result in the existing assistant message with start ID %s
func TestTSPortCodexNaportUIResumeProviderExecutedToolResult(t *testing.T) {
	const seed = `{"id":"assistant-1","role":"assistant","parts":[
		{"type":"tool-updateProduct","toolCallId":"call-1","state":"input-available","input":{"price":12},
		 "providerExecuted":true}
	]}`
	const suffix = `[
		{"type":"tool-output-available","toolCallId":"call-1","output":{"price":12},"providerExecuted":true},
		{"type":"finish"}
	]`
	const want = `{"id":"assistant-1","role":"assistant","parts":[
		{"type":"tool-updateProduct","toolCallId":"call-1","state":"output-available","input":{"price":12},
		 "output":{"price":12},"providerExecuted":true}
	]}`
	naportResumeToolVariants(t, seed, suffix, want)
}
