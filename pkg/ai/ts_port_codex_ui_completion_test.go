package ai

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTSPortCodexUICompleteWithApprovalResponses(t *testing.T) {
	cases := []struct {
		name     string
		messages string
		want     bool
	}{
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-approval-responses.test.ts :: lastAssistantMessageIsCompleteWithApprovalResponses > should return false if messages is empty
		{"Empty", `[]`, false},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-approval-responses.test.ts :: lastAssistantMessageIsCompleteWithApprovalResponses > should return false if last message is a user message
		{"User", `[
			{"id":"1","role":"user","parts":[]}
			]`, false},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-approval-responses.test.ts :: lastAssistantMessageIsCompleteWithApprovalResponses > should return false if there are no tool invocations in the last step
		{"NoTools", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"text","text":"Hello","state":"done"}
			]}
			]`, false},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-approval-responses.test.ts :: lastAssistantMessageIsCompleteWithApprovalResponses > should return false if no tool has approval-responded state
		{"Unanswered", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"tool-getWeather","toolCallId":"call_1","state":"approval-requested","input":{"city":"Tokyo"},"approval":{"id":"approval_1"}}
			]}
			]`, false},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-approval-responses.test.ts :: lastAssistantMessageIsCompleteWithApprovalResponses > should return false if some tools still have approval-requested state
		{"Pending", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"tool-getWeather","toolCallId":"call_1","state":"approval-responded","input":{"city":"Tokyo"},"approval":{"id":"approval_1","approved":true}},
				{"type":"tool-getWeather","toolCallId":"call_2","state":"approval-requested","input":{"city":"Paris"},"approval":{"id":"approval_2"}}
			]}
			]`, false},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-approval-responses.test.ts :: lastAssistantMessageIsCompleteWithApprovalResponses > should return true when a non-provider-executed tool has approval-responded
		{"Local", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"tool-getWeather","toolCallId":"call_1","state":"approval-responded","input":{"city":"Tokyo"},"approval":{"id":"approval_1","approved":true}}
			]}
			]`, true},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-approval-responses.test.ts :: lastAssistantMessageIsCompleteWithApprovalResponses > should return true when a provider-executed tool has approval-responded
		{"Provider", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"dynamic-tool","toolName":"mcp.shorten_url","toolCallId":"call_1","state":"approval-responded","input":{"url":"https://ai-sdk.dev/"},"approval":{"id":"approval_1","approved":true},"providerExecuted":true}
			]}
			]`, true},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-approval-responses.test.ts :: lastAssistantMessageIsCompleteWithApprovalResponses > should return true when all tools have a terminal state and at least one is approval-responded
		{"Terminal", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"tool-getWeather","toolCallId":"call_1","state":"approval-responded","input":{"city":"Tokyo"},"approval":{"id":"approval_1","approved":true}},
				{"type":"tool-getWeather","toolCallId":"call_2","state":"output-available","input":{"city":"Paris"},"output":{"temperature":20,"weather":"cloudy"}}
			]}
			]`, true},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-approval-responses.test.ts :: lastAssistantMessageIsCompleteWithApprovalResponses > should return false when a tool output is preliminary
		{"Preliminary", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"tool-getWeather","toolCallId":"call_1","state":"approval-responded","input":{"city":"Tokyo"},"approval":{"id":"approval_1","approved":true}},
				{"type":"tool-getWeather","toolCallId":"call_2","state":"output-available","input":{"city":"Paris"},"output":{"progress":50},"preliminary":true}
			]}
			]`, false},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-approval-responses.test.ts :: lastAssistantMessageIsCompleteWithApprovalResponses > should return false when a dynamic tool output is preliminary
		{"DynamicPreliminary", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"tool-getWeather","toolCallId":"call_1","state":"approval-responded","input":{"city":"Tokyo"},"approval":{"id":"approval_1","approved":true}},
				{"type":"dynamic-tool","toolName":"getDynamicWeather","toolCallId":"call_2","state":"output-available","input":{"city":"Paris"},"output":{"progress":50},"preliminary":true}
			]}
			]`, false},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-approval-responses.test.ts :: lastAssistantMessageIsCompleteWithApprovalResponses > should return true when a tool output is denied and another approval has responded
		{"Denied", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"tool-getWeather","toolCallId":"call_1","state":"approval-responded","input":{"city":"Tokyo"},"approval":{"id":"approval_1","approved":true}},
				{"type":"tool-deleteCalendarEvent","toolCallId":"call_2","state":"output-denied","input":{"eventId":"event_1"},"approval":{"id":"approval_2","approved":false}}
			]}
			]`, true},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-approval-responses.test.ts :: lastAssistantMessageIsCompleteWithApprovalResponses > should return true mixing provider-executed (approval-responded) and regular (output-available)
		{"MixedFinal", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"dynamic-tool","toolName":"mcp.shorten_url","toolCallId":"call_1","state":"approval-responded","input":{"url":"https://ai-sdk.dev/"},"approval":{"id":"approval_1","approved":true},"providerExecuted":true},
				{"type":"tool-getWeather","toolCallId":"call_2","state":"output-available","input":{"city":"Tokyo"},"output":{"temperature":25,"weather":"sunny"}}
			]}
			]`, true},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-approval-responses.test.ts :: lastAssistantMessageIsCompleteWithApprovalResponses > should return false when provider-executed tool is approval-responded but regular tool is still approval-requested
		{"MixedPending", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"dynamic-tool","toolName":"mcp.shorten_url","toolCallId":"call_1","state":"approval-responded","input":{"url":"https://ai-sdk.dev/"},"approval":{"id":"approval_1","approved":true},"providerExecuted":true},
				{"type":"tool-getWeather","toolCallId":"call_2","state":"approval-requested","input":{"city":"Tokyo"},"approval":{"id":"approval_2"}}
			]}
			]`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var messages []UIMessage
			require.NoError(t, json.Unmarshal([]byte(tc.messages), &messages))
			require.Equal(t, tc.want, LastAssistantMessageIsCompleteWithApprovalResponses(messages))
		})
	}
}

func TestTSPortCodexUICompleteWithToolCalls(t *testing.T) {
	cases := []struct {
		name     string
		messages string
		want     bool
	}{
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-tool-calls.test.ts :: lastAssistantMessageIsCompleteWithToolCalls > should return false if the last step of a multi-step sequence only has text
		{"TextOnlyStep", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"tool-getLocation","toolCallId":"call_CuEdmzpx4ZldCkg5SVr3ikLz","state":"output-available","input":{},"output":"New York"},
				{"type":"step-start"},
				{"type":"text","text":"The current weather in New York is windy.","state":"done"}
			]}
			]`, false},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-tool-calls.test.ts :: lastAssistantMessageIsCompleteWithToolCalls > should return true when completed text follows the last tool result in the last step
		{"CompletedTrailingText", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"tool-getWeatherInformation","toolCallId":"call_6iy0GxZ9R4VDI5MKohXxV48y","state":"output-available","input":{"city":"New York"},"output":"windy"},
				{"type":"text","text":"The current weather in New York is windy.","state":"done"}
			]}
			]`, true},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-tool-calls.test.ts :: lastAssistantMessageIsCompleteWithToolCalls > should return false when trailing text has no completed stream state
		{"UnfinishedTrailingText", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"tool-getWeatherInformation","toolCallId":"call_6iy0GxZ9R4VDI5MKohXxV48y","state":"output-available","input":{"city":"New York"},"output":{"success":true,"queryResult":"large result"}},
				{"type":"text","text":"Prompt is too long"}
			]}
			]`, false},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-tool-calls.test.ts :: lastAssistantMessageIsCompleteWithToolCalls > should return true when the tool has an output-error state
		{"Error", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"tool-getWeatherInformation","toolCallId":"call_6iy0GxZ9R4VDI5MKohXxV48y","state":"output-error","input":{"city":"New York"},"errorText":"Unable to get weather information"},
				{"type":"text","text":"The current weather in New York is windy.","state":"done"}
			]}
			]`, true},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-tool-calls.test.ts :: lastAssistantMessageIsCompleteWithToolCalls > should return true when text precedes the last completed tool call
		{"LeadingText", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"text","text":"I will check the weather.","state":"done"},
				{"type":"tool-getWeatherInformation","toolCallId":"call_1","state":"output-available","input":{"city":"New York"},"output":"windy"}
			]}
			]`, true},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-tool-calls.test.ts :: lastAssistantMessageIsCompleteWithToolCalls > should return true when dynamic tool call is complete
		{"DynamicFinal", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"dynamic-tool","toolName":"getDynamicWeather","toolCallId":"call_dynamic_123","state":"output-available","input":{"location":"San Francisco"},"output":"sunny"}
			]}
			]`, true},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-tool-calls.test.ts :: lastAssistantMessageIsCompleteWithToolCalls > should return false when a tool output is preliminary
		{"Preliminary", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"tool-getWeatherInformation","toolCallId":"call_1","state":"output-available","input":{"city":"New York"},"output":"checking weather station","preliminary":true}
			]}
			]`, false},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-tool-calls.test.ts :: lastAssistantMessageIsCompleteWithToolCalls > should return false when a dynamic tool output is preliminary
		{"DynamicPreliminary", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"dynamic-tool","toolName":"getDynamicWeather","toolCallId":"call_1","state":"output-available","input":{"location":"San Francisco"},"output":"checking weather station","preliminary":true}
			]}
			]`, false},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-tool-calls.test.ts :: lastAssistantMessageIsCompleteWithToolCalls > should return false when dynamic tool call is still streaming input
		{"DynamicStreaming", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"dynamic-tool","toolName":"getDynamicWeather","toolCallId":"call_dynamic_123","state":"input-streaming","input":{"location":"San Francisco"}}
			]}
			]`, false},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-tool-calls.test.ts :: lastAssistantMessageIsCompleteWithToolCalls > should return false when dynamic tool call has input but no output
		{"DynamicInput", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"dynamic-tool","toolName":"getDynamicWeather","toolCallId":"call_dynamic_123","state":"input-available","input":{"location":"San Francisco"}}
			]}
			]`, false},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-tool-calls.test.ts :: lastAssistantMessageIsCompleteWithToolCalls > should return true when dynamic tool call has an error
		{"DynamicError", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"dynamic-tool","toolName":"getDynamicWeather","toolCallId":"call_dynamic_123","state":"output-error","input":{"location":"San Francisco"},"errorText":"Failed to fetch weather data"}
			]}
			]`, true},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-tool-calls.test.ts :: lastAssistantMessageIsCompleteWithToolCalls > should return true when mixing regular and dynamic tool calls and all are complete
		{"MixedFinal", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"tool-getWeatherInformation","toolCallId":"call_regular_123","state":"output-available","input":{"city":"New York"},"output":"windy"},
				{"type":"dynamic-tool","toolName":"getDynamicWeather","toolCallId":"call_dynamic_123","state":"output-available","input":{"location":"San Francisco"},"output":"sunny"}
			]}
			]`, true},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-tool-calls.test.ts :: lastAssistantMessageIsCompleteWithToolCalls > should return false when mixing regular and dynamic tool calls and some are incomplete
		{"MixedPending", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"tool-getWeatherInformation","toolCallId":"call_regular_123","state":"output-available","input":{"city":"New York"},"output":"windy"},
				{"type":"dynamic-tool","toolName":"getDynamicWeather","toolCallId":"call_dynamic_123","state":"input-available","input":{"location":"San Francisco"}}
			]}
			]`, false},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-tool-calls.test.ts :: lastAssistantMessageIsCompleteWithToolCalls > should return true for multi-step sequence where last step has complete dynamic tool calls
		{"FinalDynamicStep", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"tool-getLocation","toolCallId":"call_location_123","state":"output-available","input":{},"output":"New York"},
				{"type":"step-start"},
				{"type":"dynamic-tool","toolName":"getDynamicWeather","toolCallId":"call_dynamic_456","state":"output-available","input":{"location":"New York"},"output":"cloudy"},
				{"type":"text","text":"The current weather in New York is cloudy.","state":"done"}
			]}
			]`, true},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-tool-calls.test.ts :: lastAssistantMessageIsCompleteWithToolCalls > should return false for multi-step sequence where last step has incomplete dynamic tool calls
		{"PendingDynamicStep", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"tool-getLocation","toolCallId":"call_location_123","state":"output-available","input":{},"output":"New York"},
				{"type":"step-start"},
				{"type":"dynamic-tool","toolName":"getDynamicWeather","toolCallId":"call_dynamic_456","state":"input-streaming","input":{"location":"New York"}}
			]}
			]`, false},
		// TS: packages/ai/src/ui/last-assistant-message-is-complete-with-tool-calls.test.ts :: lastAssistantMessageIsCompleteWithToolCalls > should return false for complete provider executed tool calls
		{"ProviderOnly", `[
			{"id":"1","role":"assistant","parts":[
				{"type":"step-start"},
				{"type":"tool-web_search","input":{"query":"New York weather"},"state":"output-available","output":[],"toolCallId":"srvtoolu_01KSMqkKSbgKhCwGZHQDaV48","providerExecuted":true},
				{"type":"text","text":"The current weather in New York is windy.","state":"done"}
			]}
			]`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var messages []UIMessage
			require.NoError(t, json.Unmarshal([]byte(tc.messages), &messages))
			require.Equal(t, tc.want, LastAssistantMessageIsCompleteWithToolCalls(messages))
		})
	}
}
