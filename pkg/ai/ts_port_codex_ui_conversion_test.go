package ai

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestTSPortCodexUIConvert(t *testing.T) {
	cases := []struct {
		name             string
		messages         string
		expected         string
		ignoreIncomplete bool
	}{
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > system message > should convert a system message with Anthropic cache control metadata
		{"SystemMetadata", `[
				{"id":"system","role":"system","parts":[
					{"type":"text","text":"You are a helpful assistant.","providerMetadata":{"anthropic":{"cacheControl":{"type":"ephemeral"}}}}
				]}
			]`, `[
				{"role":"system","providerOptions":{"anthropic":{"cacheControl":{"type":"ephemeral"}}},"content":[
					{"type":"text","text":"You are a helpful assistant."}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > user message > should convert a simple user message with provider metadata
		{"UserTextMetadata", `[
				{"role":"user","parts":[
					{"text":"Hello, AI!","type":"text","providerMetadata":{"testProvider":{"signature":"1234567890"}}}
				]}
			]`, `[
				{"role":"user","content":[
					{"providerOptions":{"testProvider":{"signature":"1234567890"}},"text":"Hello, AI!","type":"text"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > user message > should handle user message file parts with provider metadata
		{"UserFileMetadata", `[
				{"role":"user","parts":[
					{"type":"file","mediaType":"image/jpeg","url":"https://example.com/image.jpg","providerMetadata":{"testProvider":{"signature":"1234567890"}}},
					{"type":"text","text":"Check this image"}
				]}
			]`, `[
				{"role":"user","content":[
					{"type":"file","mediaType":"image/jpeg","data":{"type":"url","url":"https://example.com/image.jpg"},"providerOptions":{"testProvider":{"signature":"1234567890"}}},
					{"type":"text","text":"Check this image"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > should not include filename for user file parts when not provided
		{"UserFileWithoutName", `[
				{"role":"user","parts":[
					{"type":"file","mediaType":"image/jpeg","url":"https://example.com/image.jpg"}
				]}
			]`, `[
				{"role":"user","content":[
					{"type":"file","mediaType":"image/jpeg","data":{"type":"url","url":"https://example.com/image.jpg"}}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > assistant message > should convert a simple assistant text message with provider metadata
		{"AssistantTextMetadata", `[
				{"role":"assistant","parts":[
					{"type":"text","text":"Hello, human!","state":"done","providerMetadata":{"testProvider":{"signature":"1234567890"}}}
				]}
			]`, `[
				{"role":"assistant","content":[
					{"providerOptions":{"testProvider":{"signature":"1234567890"}},"text":"Hello, human!","type":"text"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > assistant message > should convert an assistant message with file parts
		{"AssistantFile", `[
				{"role":"assistant","parts":[
					{"type":"file","mediaType":"image/png","url":"data:image/png;base64,dGVzdA=="}
				]}
			]`, `[
				{"role":"assistant","content":[
					{"type":"file","mediaType":"image/png","data":{"type":"url","url":"data:image/png;base64,dGVzdA=="}}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > assistant message > should include filename for assistant file parts when provided
		{"AssistantFileName", `[
				{"role":"assistant","parts":[
					{"type":"file","mediaType":"image/png","url":"data:image/png;base64,dGVzdA==","filename":"test.png"}
				]}
			]`, `[
				{"role":"assistant","content":[
					{"type":"file","mediaType":"image/png","data":{"type":"url","url":"data:image/png;base64,dGVzdA=="},"filename":"test.png"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > assistant message > should handle assistant message file parts with provider metadata
		{"AssistantFileMetadata", `[
				{"role":"assistant","parts":[
					{"type":"file","mediaType":"image/png","url":"data:image/png;base64,dGVzdA==","providerMetadata":{"testProvider":{"signature":"test-signature"}}}
				]}
			]`, `[
				{"role":"assistant","content":[
					{"type":"file","mediaType":"image/png","data":{"type":"url","url":"data:image/png;base64,dGVzdA=="},"providerOptions":{"testProvider":{"signature":"test-signature"}}}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > assistant message > should use providerReference as data for assistant file parts
		{"AssistantFileReference", `[
				{"role":"assistant","parts":[
					{"type":"file","mediaType":"application/pdf","filename":"doc.pdf","url":"data:application/pdf;base64,xyz","providerReference":{"anthropic":"file-xyz789"}}
				]}
			]`, `[
				{"role":"assistant","content":[
					{"type":"file","mediaType":"application/pdf","filename":"doc.pdf","data":{"type":"reference","reference":{"anthropic":"file-xyz789"}}}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > assistant message > tool output error > should preserve result provider metadata on a failed tool call when call metadata is unavailable
		{"FailedCallMetadata", `[
				{"role":"assistant","parts":[
					{"type":"tool-createWidget","state":"output-error","toolCallId":"call1","rawInput":{},"errorText":"Invalid input","resultProviderMetadata":{"openai":{"namespace":"widget_tools"}}}
				]}
			]`, `[
				{"role":"assistant","content":[
					{"type":"tool-call","toolCallId":"call1","toolName":"createWidget","input":{},"providerOptions":{"openai":{"namespace":"widget_tools"}}}
				]},
				{"role":"tool","content":[
					{"type":"tool-result","toolCallId":"call1","toolName":"createWidget","output":{"type":"error-text","value":"Invalid input"}}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > assistant message > tool output error > should handle assistant message with tool output error that has no raw input
		{"ErrorWithoutRawInput", `[
				{"role":"assistant","parts":[
					{"type":"step-start"},
					{"type":"text","text":"Let me calculate that for you.","state":"done"},
					{"type":"tool-calculator","state":"output-error","toolCallId":"call1","input":{"operation":"add","numbers":[1,2]},"errorText":"Error: Invalid input"}
				]}
			]`, `[
				{"role":"assistant","content":[
					{"text":"Let me calculate that for you.","type":"text"},
					{"input":{"numbers":[1,2],"operation":"add"},"toolCallId":"call1","toolName":"calculator","type":"tool-call"}
				]},
				{"role":"tool","content":[
					{"output":{"type":"error-text","value":"Error: Invalid input"},"toolCallId":"call1","toolName":"calculator","type":"tool-result"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > assistant message > should handle assistant message with tool invocations that have multi-part responses
		{"MultiPartToolResponse", `[
				{"role":"assistant","parts":[
					{"type":"step-start"},
					{"type":"text","text":"Let me calculate that for you.","state":"done"},
					{"type":"tool-screenshot","state":"output-available","toolCallId":"call1","input":{},"output":"imgbase64"}
				]}
			]`, `[
				{"role":"assistant","content":[
					{"text":"Let me calculate that for you.","type":"text"},
					{"input":{},"toolCallId":"call1","toolName":"screenshot","type":"tool-call"}
				]},
				{"role":"tool","content":[
					{"output":{"type":"text","value":"imgbase64"},"toolCallId":"call1","toolName":"screenshot","type":"tool-result"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > assistant message > should handle conversation with an assistant message that has empty tool invocations
		{"EmptyInvocations", `[
				{"role":"user","parts":[
					{"type":"text","text":"text1"}
				]},
				{"role":"assistant","parts":[
					{"type":"text","text":"text2","state":"done"}
				]}
			]`, `[
				{"role":"user","content":[
					{"text":"text1","type":"text"}
				]},
				{"role":"assistant","content":[
					{"text":"text2","type":"text"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > assistant message > should handle conversation with multiple tool invocations that have step information
		{"ToolSteps", `[
				{"role":"assistant","parts":[
					{"type":"step-start"},
					{"type":"text","text":"response","state":"done"},
					{"type":"tool-screenshot","state":"output-available","toolCallId":"call-1","input":{"value":"value-1"},"output":"result-1"},
					{"type":"step-start"},
					{"type":"tool-screenshot","state":"output-available","toolCallId":"call-2","input":{"value":"value-2"},"output":"result-2"},
					{"type":"tool-screenshot","state":"output-available","toolCallId":"call-3","input":{"value":"value-3"},"output":"result-3"},
					{"type":"step-start"},
					{"type":"tool-screenshot","state":"output-available","toolCallId":"call-4","input":{"value":"value-4"},"output":"result-4"}
				]}
			]`, `[
				{"role":"assistant","content":[
					{"text":"response","type":"text"},
					{"input":{"value":"value-1"},"toolCallId":"call-1","toolName":"screenshot","type":"tool-call"}
				]},
				{"role":"tool","content":[
					{"output":{"type":"text","value":"result-1"},"toolCallId":"call-1","toolName":"screenshot","type":"tool-result"}
				]},
				{"role":"assistant","content":[
					{"input":{"value":"value-2"},"toolCallId":"call-2","toolName":"screenshot","type":"tool-call"},
					{"input":{"value":"value-3"},"toolCallId":"call-3","toolName":"screenshot","type":"tool-call"}
				]},
				{"role":"tool","content":[
					{"output":{"type":"text","value":"result-2"},"toolCallId":"call-2","toolName":"screenshot","type":"tool-result"},
					{"output":{"type":"text","value":"result-3"},"toolCallId":"call-3","toolName":"screenshot","type":"tool-result"}
				]},
				{"role":"assistant","content":[
					{"input":{"value":"value-4"},"toolCallId":"call-4","toolName":"screenshot","type":"tool-call"}
				]},
				{"role":"tool","content":[
					{"output":{"type":"text","value":"result-4"},"toolCallId":"call-4","toolName":"screenshot","type":"tool-result"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > assistant message > should handle conversation with mix of tool invocations and text
		{"ToolTextSteps", `[
				{"role":"assistant","parts":[
					{"type":"step-start"},
					{"type":"text","text":"i am gonna use tool1","state":"done"},
					{"type":"tool-screenshot","state":"output-available","toolCallId":"call-1","input":{"value":"value-1"},"output":"result-1"},
					{"type":"step-start"},
					{"type":"text","text":"i am gonna use tool2 and tool3","state":"done"},
					{"type":"tool-screenshot","state":"output-available","toolCallId":"call-2","input":{"value":"value-2"},"output":"result-2"},
					{"type":"tool-screenshot","state":"output-available","toolCallId":"call-3","input":{"value":"value-3"},"output":"result-3"},
					{"type":"step-start"},
					{"type":"tool-screenshot","state":"output-available","toolCallId":"call-4","input":{"value":"value-4"},"output":"result-4"},
					{"type":"step-start"},
					{"type":"text","text":"final response","state":"done"}
				]}
			]`, `[
				{"role":"assistant","content":[
					{"text":"i am gonna use tool1","type":"text"},
					{"input":{"value":"value-1"},"toolCallId":"call-1","toolName":"screenshot","type":"tool-call"}
				]},
				{"role":"tool","content":[
					{"output":{"type":"text","value":"result-1"},"toolCallId":"call-1","toolName":"screenshot","type":"tool-result"}
				]},
				{"role":"assistant","content":[
					{"text":"i am gonna use tool2 and tool3","type":"text"},
					{"input":{"value":"value-2"},"toolCallId":"call-2","toolName":"screenshot","type":"tool-call"},
					{"input":{"value":"value-3"},"toolCallId":"call-3","toolName":"screenshot","type":"tool-call"}
				]},
				{"role":"tool","content":[
					{"output":{"type":"text","value":"result-2"},"toolCallId":"call-2","toolName":"screenshot","type":"tool-result"},
					{"output":{"type":"text","value":"result-3"},"toolCallId":"call-3","toolName":"screenshot","type":"tool-result"}
				]},
				{"role":"assistant","content":[
					{"input":{"value":"value-4"},"toolCallId":"call-4","toolName":"screenshot","type":"tool-call"}
				]},
				{"role":"tool","content":[
					{"output":{"type":"text","value":"result-4"},"toolCallId":"call-4","toolName":"screenshot","type":"tool-result"}
				]},
				{"role":"assistant","content":[
					{"text":"final response","type":"text"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > steering messages > should add steering messages as user messages between the steps of an assistant message
		{"Steering", `[
				{"role":"user","parts":[
					{"type":"text","text":"What is the weather in Paris?"}
				]},
				{"role":"assistant","parts":[
					{"type":"step-start"},
					{"type":"tool-weather","state":"output-available","toolCallId":"call-1","input":{"city":"Paris"},"output":"sunny"},
					{"type":"steering-message","id":"steer-1","parts":[{"type":"text","text":"I meant Paris, Texas."},{"type":"file","mediaType":"image/png","url":"https://example.com/map.png"},{"type":"file","mediaType":"application/pdf","url":"","providerReference":{"openai":"file-1"}}]},
					{"type":"step-start"},
					{"type":"text","text":"It is hot in Texas.","state":"done"}
				]}
			]`, `[
				{"role":"user","content":[
					{"text":"What is the weather in Paris?","type":"text"}
				]},
				{"role":"assistant","content":[
					{"input":{"city":"Paris"},"toolCallId":"call-1","toolName":"weather","type":"tool-call"}
				]},
				{"role":"tool","content":[
					{"output":{"type":"text","value":"sunny"},"toolCallId":"call-1","toolName":"weather","type":"tool-result"}
				]},
				{"role":"user","content":[
					{"text":"I meant Paris, Texas.","type":"text"},
					{"data":{"type":"url","url":"https://example.com/map.png"},"mediaType":"image/png","type":"file"},
					{"data":{"reference":{"openai":"file-1"},"type":"reference"},"mediaType":"application/pdf","type":"file"}
				]},
				{"role":"assistant","content":[
					{"text":"It is hot in Texas.","type":"text"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > multiple messages > should handle a conversation with multiple messages
		{"Conversation", `[
				{"role":"user","parts":[
					{"type":"text","text":"What's the weather like?"}
				]},
				{"role":"assistant","parts":[
					{"type":"text","text":"I'll check that for you.","state":"done"}
				]},
				{"role":"user","parts":[
					{"type":"text","text":"Thanks!"}
				]}
			]`, `[
				{"role":"user","content":[
					{"text":"What's the weather like?","type":"text"}
				]},
				{"role":"assistant","content":[
					{"text":"I'll check that for you.","type":"text"}
				]},
				{"role":"user","content":[
					{"text":"Thanks!","type":"text"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > multiple messages > should handle conversation with multiple tool invocations and user message at the end
		{"ToolStepsToUser", `[
				{"role":"assistant","parts":[
					{"type":"step-start"},
					{"type":"tool-screenshot","state":"output-available","toolCallId":"call-1","input":{"value":"value-1"},"output":"result-1"},
					{"type":"step-start"},
					{"type":"tool-screenshot","state":"output-available","toolCallId":"call-2","input":{"value":"value-2"},"output":"result-2"},
					{"type":"tool-screenshot","state":"output-available","toolCallId":"call-3","input":{"value":"value-3"},"output":"result-3"},
					{"type":"step-start"},
					{"type":"tool-screenshot","state":"output-available","toolCallId":"call-4","input":{"value":"value-4"},"output":"result-4"},
					{"type":"step-start"},
					{"type":"text","text":"response","state":"done"}
				]},
				{"role":"user","parts":[
					{"type":"text","text":"Thanks!"}
				]}
			]`, `[
				{"role":"assistant","content":[
					{"input":{"value":"value-1"},"toolCallId":"call-1","toolName":"screenshot","type":"tool-call"}
				]},
				{"role":"tool","content":[
					{"output":{"type":"text","value":"result-1"},"toolCallId":"call-1","toolName":"screenshot","type":"tool-result"}
				]},
				{"role":"assistant","content":[
					{"input":{"value":"value-2"},"toolCallId":"call-2","toolName":"screenshot","type":"tool-call"},
					{"input":{"value":"value-3"},"toolCallId":"call-3","toolName":"screenshot","type":"tool-call"}
				]},
				{"role":"tool","content":[
					{"output":{"type":"text","value":"result-2"},"toolCallId":"call-2","toolName":"screenshot","type":"tool-result"},
					{"output":{"type":"text","value":"result-3"},"toolCallId":"call-3","toolName":"screenshot","type":"tool-result"}
				]},
				{"role":"assistant","content":[
					{"input":{"value":"value-4"},"toolCallId":"call-4","toolName":"screenshot","type":"tool-call"}
				]},
				{"role":"tool","content":[
					{"output":{"type":"text","value":"result-4"},"toolCallId":"call-4","toolName":"screenshot","type":"tool-result"}
				]},
				{"role":"assistant","content":[
					{"text":"response","type":"text"}
				]},
				{"role":"user","content":[
					{"text":"Thanks!","type":"text"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > when ignoring incomplete tool calls > should handle conversation with multiple tool invocations and user message at the end
		{"IgnoreIncomplete", `[
				{"role":"assistant","parts":[
					{"type":"step-start"},
					{"type":"tool-screenshot","state":"output-available","toolCallId":"call-1","input":{"value":"value-1"},"output":"result-1"},
					{"type":"step-start"},
					{"type":"tool-screenshot","state":"input-streaming","toolCallId":"call-2","input":{"value":"value-2"}},
					{"type":"tool-screenshot","state":"input-available","toolCallId":"call-3","input":{"value":"value-3"}},
					{"type":"dynamic-tool","toolName":"tool-screenshot2","state":"input-available","toolCallId":"call-3","input":{"value":"value-3"}},
					{"type":"text","text":"response","state":"done"}
				]},
				{"role":"user","parts":[
					{"type":"text","text":"Thanks!"}
				]}
			]`, `[
				{"role":"assistant","content":[
					{"input":{"value":"value-1"},"toolCallId":"call-1","toolName":"screenshot","type":"tool-call"}
				]},
				{"role":"tool","content":[
					{"output":{"type":"text","value":"result-1"},"toolCallId":"call-1","toolName":"screenshot","type":"tool-result"}
				]},
				{"role":"assistant","content":[
					{"text":"response","type":"text"}
				]},
				{"role":"user","content":[
					{"text":"Thanks!","type":"text"}
				]}
			]`, true},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > when converting dynamic tool invocations > should convert a dynamic tool invocation
		{"Dynamic", `[
				{"role":"assistant","parts":[
					{"type":"step-start"},
					{"type":"dynamic-tool","toolName":"screenshot","state":"output-available","toolCallId":"call-1","input":{"value":"value-1"},"output":"result-1"}
				]},
				{"role":"user","parts":[
					{"type":"text","text":"Thanks!"}
				]}
			]`, `[
				{"role":"assistant","content":[
					{"input":{"value":"value-1"},"toolCallId":"call-1","toolName":"screenshot","type":"tool-call"}
				]},
				{"role":"tool","content":[
					{"output":{"type":"text","value":"result-1"},"toolCallId":"call-1","toolName":"screenshot","type":"tool-result"}
				]},
				{"role":"user","content":[
					{"text":"Thanks!","type":"text"}
				]}
			]`, true},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > when converting tool approval request responses > should convert an approved tool approval request (static tool)
		{"StaticApproved", `[
				{"role":"user","parts":[
					{"text":"What is the weather in Tokyo?","type":"text"}
				]},
				{"role":"assistant","parts":[
					{"type":"step-start"},
					{"approval":{"approved":true,"id":"approval-1"},"input":{"city":"Tokyo"},"state":"approval-responded","toolCallId":"call-1","type":"tool-weather"}
				]}
			]`, `[
				{"role":"user","content":[
					{"text":"What is the weather in Tokyo?","type":"text"}
				]},
				{"role":"assistant","content":[
					{"input":{"city":"Tokyo"},"toolCallId":"call-1","toolName":"weather","type":"tool-call"},
					{"approvalId":"approval-1","toolCallId":"call-1","type":"tool-approval-request"}
				]},
				{"role":"tool","content":[
					{"approvalId":"approval-1","approved":true,"type":"tool-approval-response"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > when converting tool approval request responses > should convert an approved tool approval request (dynamic tool)
		{"DynamicApproved", `[
				{"role":"user","parts":[
					{"text":"What is the weather in Tokyo?","type":"text"}
				]},
				{"role":"assistant","parts":[
					{"type":"step-start"},
					{"approval":{"approved":true,"id":"approval-1"},"input":{"city":"Tokyo"},"state":"approval-responded","toolCallId":"call-1","type":"dynamic-tool","toolName":"weather"}
				]}
			]`, `[
				{"role":"user","content":[
					{"text":"What is the weather in Tokyo?","type":"text"}
				]},
				{"role":"assistant","content":[
					{"input":{"city":"Tokyo"},"toolCallId":"call-1","toolName":"weather","type":"tool-call"},
					{"approvalId":"approval-1","toolCallId":"call-1","type":"tool-approval-request"}
				]},
				{"role":"tool","content":[
					{"approvalId":"approval-1","approved":true,"type":"tool-approval-response"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > when converting tool approval request responses > should preserve automatic approval metadata for approved tool results
		{"AutomaticApproval", `[
				{"role":"user","parts":[
					{"text":"What is the weather in Tokyo?","type":"text"}
				]},
				{"role":"assistant","parts":[
					{"type":"step-start"},
					{"approval":{"approved":true,"id":"approval-1","isAutomatic":true,"reason":"trusted internal tool"},"input":{"city":"Tokyo"},"output":{"weather":"Sunny"},"state":"output-available","toolCallId":"call-1","type":"tool-weather"}
				]}
			]`, `[
				{"role":"user","content":[
					{"text":"What is the weather in Tokyo?","type":"text"}
				]},
				{"role":"assistant","content":[
					{"input":{"city":"Tokyo"},"toolCallId":"call-1","toolName":"weather","type":"tool-call"},
					{"approvalId":"approval-1","isAutomatic":true,"toolCallId":"call-1","type":"tool-approval-request"}
				]},
				{"role":"tool","content":[
					{"approvalId":"approval-1","approved":true,"reason":"trusted internal tool","type":"tool-approval-response"},
					{"output":{"type":"json","value":{"weather":"Sunny"}},"toolCallId":"call-1","toolName":"weather","type":"tool-result"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > when converting tool approval request responses > should convert a denied tool approval request and follow up text (static tool)
		{"StaticApprovalDenied", `[
				{"role":"user","parts":[
					{"text":"What is the weather in Tokyo?","type":"text"}
				]},
				{"role":"assistant","parts":[
					{"type":"step-start"},
					{"approval":{"approved":false,"id":"approval-1","reason":"I don't want to approve this"},"input":{"city":"Tokyo"},"state":"approval-responded","toolCallId":"call-1","type":"tool-weather"},
					{"type":"step-start"},
					{"type":"text","text":"I was not able to retrieve the weather.","state":"done"}
				]}
			]`, `[
				{"role":"user","content":[
					{"text":"What is the weather in Tokyo?","type":"text"}
				]},
				{"role":"assistant","content":[
					{"input":{"city":"Tokyo"},"toolCallId":"call-1","toolName":"weather","type":"tool-call"},
					{"approvalId":"approval-1","toolCallId":"call-1","type":"tool-approval-request"}
				]},
				{"role":"tool","content":[
					{"approvalId":"approval-1","approved":false,"reason":"I don't want to approve this","type":"tool-approval-response"},
					{"output":{"reason":"I don't want to approve this","type":"execution-denied"},"toolCallId":"call-1","toolName":"weather","type":"tool-result"}
				]},
				{"role":"assistant","content":[
					{"text":"I was not able to retrieve the weather.","type":"text"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > when converting tool approval request responses > should convert a denied tool approval request and follow up text (dynamic tool)
		{"DynamicApprovalDenied", `[
				{"role":"user","parts":[
					{"text":"What is the weather in Tokyo?","type":"text"}
				]},
				{"role":"assistant","parts":[
					{"type":"step-start"},
					{"approval":{"approved":false,"id":"approval-1","reason":"I don't want to approve this"},"input":{"city":"Tokyo"},"state":"approval-responded","toolCallId":"call-1","type":"dynamic-tool","toolName":"weather"},
					{"type":"step-start"},
					{"type":"text","text":"I was not able to retrieve the weather.","state":"done"}
				]}
			]`, `[
				{"role":"user","content":[
					{"text":"What is the weather in Tokyo?","type":"text"}
				]},
				{"role":"assistant","content":[
					{"input":{"city":"Tokyo"},"toolCallId":"call-1","toolName":"weather","type":"tool-call"},
					{"approvalId":"approval-1","toolCallId":"call-1","type":"tool-approval-request"}
				]},
				{"role":"tool","content":[
					{"approvalId":"approval-1","approved":false,"reason":"I don't want to approve this","type":"tool-approval-response"},
					{"output":{"reason":"I don't want to approve this","type":"execution-denied"},"toolCallId":"call-1","toolName":"weather","type":"tool-result"}
				]},
				{"role":"assistant","content":[
					{"text":"I was not able to retrieve the weather.","type":"text"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > when converting tool approval request responses > should convert tool output denied without approval (static tool)
		{"StaticOutputDenied", `[
				{"role":"user","parts":[
					{"text":"What is the weather in Tokyo?","type":"text"}
				]},
				{"role":"assistant","parts":[
					{"input":{"city":"Tokyo"},"state":"output-denied","toolCallId":"call-1","type":"tool-weather"}
				]}
			]`, `[
				{"role":"user","content":[
					{"text":"What is the weather in Tokyo?","type":"text"}
				]},
				{"role":"assistant","content":[
					{"input":{"city":"Tokyo"},"toolCallId":"call-1","toolName":"weather","type":"tool-call"}
				]},
				{"role":"tool","content":[
					{"output":{"type":"error-text","value":"Tool call execution denied."},"toolCallId":"call-1","toolName":"weather","type":"tool-result"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > when converting tool approval request responses > should convert tool output denied (dynamic tool)
		{"DynamicOutputDenied", `[
				{"role":"user","parts":[
					{"text":"What is the weather in Tokyo?","type":"text"}
				]},
				{"role":"assistant","parts":[
					{"type":"step-start"},
					{"approval":{"approved":false,"id":"approval-1","reason":"I don't want to approve this"},"input":{"city":"Tokyo"},"state":"output-denied","toolCallId":"call-1","type":"dynamic-tool","toolName":"weather"}
				]}
			]`, `[
				{"role":"user","content":[
					{"text":"What is the weather in Tokyo?","type":"text"}
				]},
				{"role":"assistant","content":[
					{"input":{"city":"Tokyo"},"toolCallId":"call-1","toolName":"weather","type":"tool-call"},
					{"approvalId":"approval-1","toolCallId":"call-1","type":"tool-approval-request"}
				]},
				{"role":"tool","content":[
					{"approvalId":"approval-1","approved":false,"reason":"I don't want to approve this","type":"tool-approval-response"},
					{"output":{"type":"error-text","value":"I don't want to approve this"},"toolCallId":"call-1","toolName":"weather","type":"tool-result"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > when converting tool approval request responses > should convert tool output result with approval and follow up text (static tool)
		{"ApprovedOutput", `[
				{"role":"user","parts":[
					{"text":"What is the weather in Tokyo?","type":"text"}
				]},
				{"role":"assistant","parts":[
					{"type":"step-start"},
					{"approval":{"approved":true,"id":"approval-1"},"input":{"city":"Tokyo"},"output":{"weather":"Sunny","temperature":"20°C"},"state":"output-available","toolCallId":"call-1","type":"tool-weather"},
					{"type":"step-start"},
					{"type":"text","text":"The weather in Tokyo is sunny.","state":"done"}
				]}
			]`, `[
				{"role":"user","content":[
					{"text":"What is the weather in Tokyo?","type":"text"}
				]},
				{"role":"assistant","content":[
					{"input":{"city":"Tokyo"},"toolCallId":"call-1","toolName":"weather","type":"tool-call"},
					{"approvalId":"approval-1","toolCallId":"call-1","type":"tool-approval-request"}
				]},
				{"role":"tool","content":[
					{"approvalId":"approval-1","approved":true,"type":"tool-approval-response"},
					{"output":{"type":"json","value":{"temperature":"20°C","weather":"Sunny"}},"toolCallId":"call-1","toolName":"weather","type":"tool-result"}
				]},
				{"role":"assistant","content":[
					{"text":"The weather in Tokyo is sunny.","type":"text"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > when converting tool approval request responses > should convert tool error result with approval and follow up text (static tool)
		{"ApprovedError", `[
				{"role":"user","parts":[
					{"text":"What is the weather in Tokyo?","type":"text"}
				]},
				{"role":"assistant","parts":[
					{"type":"step-start"},
					{"approval":{"approved":true,"id":"approval-1"},"input":{"city":"Tokyo"},"errorText":"Error: Fetching weather data failed","state":"output-error","toolCallId":"call-1","type":"tool-weather"},
					{"type":"step-start"},
					{"type":"text","text":"The weather in Tokyo is sunny.","state":"done"}
				]}
			]`, `[
				{"role":"user","content":[
					{"text":"What is the weather in Tokyo?","type":"text"}
				]},
				{"role":"assistant","content":[
					{"input":{"city":"Tokyo"},"toolCallId":"call-1","toolName":"weather","type":"tool-call"},
					{"approvalId":"approval-1","toolCallId":"call-1","type":"tool-approval-request"}
				]},
				{"role":"tool","content":[
					{"approvalId":"approval-1","approved":true,"type":"tool-approval-response"},
					{"output":{"type":"error-text","value":"Error: Fetching weather data failed"},"toolCallId":"call-1","toolName":"weather","type":"tool-result"}
				]},
				{"role":"assistant","content":[
					{"text":"The weather in Tokyo is sunny.","type":"text"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > data part conversion > in user messages > should skip data parts when no converter provided
		{"SkipUserData", `[
				{"role":"user","parts":[
					{"type":"text","text":"Hello"},
					{"type":"data-url","data":{"url":"https://example.com"}}
				]}
			]`, `[
				{"role":"user","content":[
					{"text":"Hello","type":"text"}
				]}
			]`, false},
		// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > data part conversion > in assistant messages > should skip data parts when no converter provided
		{"SkipAssistantData", `[
				{"role":"assistant","parts":[
					{"type":"text","text":"Hello"},
					{"type":"data-url","data":{"url":"https://example.com"}}
				]}
			]`, `[
				{"role":"assistant","content":[
					{"text":"Hello","type":"text"}
				]}
			]`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var input []UIMessage
			require.NoError(t, json.Unmarshal([]byte(tc.messages), &input))
			result, err := ConvertToModelMessages(t.Context(), input, ConvertToModelMessagesOptions{
				IgnoreIncompleteToolCalls: tc.ignoreIncomplete,
			})
			require.NoError(t, err)
			for _, message := range result {
				for _, part := range message.Content {
					if file, ok := part.(types.FileContent); ok {
						require.Contains(t, []types.FileDataType{types.FileDataTypeURL, types.FileDataTypeReference}, file.FileData.Type)
					}
				}
			}
			got, err := json.Marshal(r72genTSMessages(t, result))
			require.NoError(t, err)
			require.JSONEq(t, tc.expected, string(got))
		})
	}
}
