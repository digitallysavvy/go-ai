package streaming

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

type trackerReplay struct {
	mode         TypeValidation
	generate     []string
	generateOnce bool
	steps        []trackerReplayStep
}

type trackerReplayStep struct {
	delta       string
	flush       bool
	reset       bool
	wantError   string
	wantStart   bool
	wantSilence bool
	check       trackerProjection
	want        string
}

type trackerProjection int

const (
	allParts trackerProjection = iota + 1
	partTypes
	lastPart
	callCount
	toolCalls
	inputStarts
	firstCall
	callInputs
	callIDs
	callNames
	distinctCallIDs
	generatorCount
	noProviderMetadata
	firstCallID
)

func TestStreamingToolCallTrackerTS(t *testing.T) {
	cases := []struct {
		name     string
		variants []trackerReplay
	}{
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should handle a single tool call accumulated across multiple deltas
		{name: "should handle a single tool call accumulated across multiple deltas", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"ci"}}`},
				{check: allParts, want: `[{"type":"tool-input-start","id":"call_1","toolName":"get_weather"},{"type":"tool-input-delta","id":"call_1","delta":"{\"ci"}]`},
				{reset: true},
				{delta: `{"index":0,"function":{"arguments":"ty\": \"San"}}`},
				{check: allParts, want: `[{"type":"tool-input-delta","id":"call_1","delta":"ty\": \"San"}]`},
				{reset: true},
				{delta: `{"index":0,"function":{"arguments":" Francisco\"}"}}`},
				{check: allParts, want: `[{"type":"tool-input-delta","id":"call_1","delta":" Francisco\"}"}]`},
				{reset: true},
				{flush: true},
				{check: allParts, want: `[{"type":"tool-input-end","id":"call_1"},{"type":"tool-call","toolCallId":"call_1","toolName":"get_weather","input":"{\"city\": \"San Francisco\"}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should handle a full tool call in a single chunk
		{name: "should handle a full tool call in a single chunk", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\": \"London\"}"}}`},
				{check: allParts, want: `[{"type":"tool-input-start","id":"call_1","toolName":"get_weather"},{"type":"tool-input-delta","id":"call_1","delta":"{\"city\": \"London\"}"}]`},
				{reset: true},
				{flush: true},
				{check: allParts, want: `[{"type":"tool-input-end","id":"call_1"},{"type":"tool-call","toolCallId":"call_1","toolName":"get_weather","input":"{\"city\": \"London\"}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should not finalize a tool call when its argument prefix is parsable JSON
		{name: "should not finalize a tool call when its argument prefix is parsable JSON", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"search","arguments":"{\"query\": \"test\"}"}}`},
				{check: partTypes, want: `["tool-input-start","tool-input-delta"]`},
				{delta: `{"index":0,"function":{"arguments":", \"limit\": 10}"}}`},
				{flush: true},
				{check: lastPart, want: `{"type":"tool-call","toolCallId":"call_1","toolName":"search","input":"{\"query\": \"test\"}, \"limit\": 10}"}`},
				{check: callCount, want: `1`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should handle multiple concurrent tool calls
		{name: "should handle multiple concurrent tool calls", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":""}}`},
				{delta: `{"index":1,"id":"call_2","type":"function","function":{"name":"get_time","arguments":""}}`},
				{check: allParts, want: `[{"type":"tool-input-start","id":"call_1","toolName":"get_weather"},{"type":"tool-input-start","id":"call_2","toolName":"get_time"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should handle non-zero and non-contiguous indexes
		{name: "should handle non-zero and non-contiguous indexes", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":1,"id":"call_1","type":"function","function":{"name":"fn1","arguments":"{\"value\":1}"}}`},
				{delta: `{"index":3,"id":"call_2","type":"function","function":{"name":"fn2","arguments":"{\"value\":2}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"fn1","input":"{\"value\":1}"},{"type":"tool-call","toolCallId":"call_2","toolName":"fn2","input":"{\"value\":2}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should keep distinct tool calls that reuse an index
		{name: "should keep distinct tool calls that reuse an index", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"fn","arguments":"{\"value\":1}"}}`},
				{delta: `{"index":0,"id":"call_2","type":"function","function":{"name":"fn","arguments":"{\"value\":2}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"fn","input":"{\"value\":1}"},{"type":"tool-call","toolCallId":"call_2","toolName":"fn","input":"{\"value\":2}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should keep same-name calls with empty opening arguments distinct when continuations $description
		{name: "should keep same-name calls with empty opening arguments distinct when continuations $description", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":""}}`},
				{delta: `{"index":0,"id":"call_1","function":{"arguments":"{\"city\":\"Berlin\"}"}}`},
				{delta: `{"index":0,"id":"call_2","type":"function","function":{"name":"get_weather","arguments":""}}`},
				{delta: `{"index":0,"id":"call_2","function":{"arguments":"{\"city\":\"Paris\"}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"get_weather","input":"{\"city\":\"Berlin\"}"},{"type":"tool-call","toolCallId":"call_2","toolName":"get_weather","input":"{\"city\":\"Paris\"}"}]`},
			}},
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":""}}`},
				{delta: `{"index":0,"function":{"arguments":"{\"city\":\"Berlin\"}"}}`},
				{delta: `{"index":0,"id":"call_2","type":"function","function":{"name":"get_weather","arguments":""}}`},
				{delta: `{"index":0,"function":{"arguments":"{\"city\":\"Paris\"}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"get_weather","input":"{\"city\":\"Berlin\"}"},{"type":"tool-call","toolCallId":"call_2","toolName":"get_weather","input":"{\"city\":\"Paris\"}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should retain an incomplete call when its id changes on a named fragment with arguments %j
		{name: "should retain an incomplete call when its id changes on a named fragment with arguments %j", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","function":{"name":"get_weather","arguments":"{\"city\":"}}`},
				{delta: `{"index":0,"id":"alias","function":{"name":"get_weather"}}`},
				{delta: `{"index":0,"id":"alias","function":{"arguments":"\"Berlin\"}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"get_weather","input":"{\"city\":\"Berlin\"}"}]`},
				{check: inputStarts, want: `[{"type":"tool-input-start","id":"call_1","toolName":"get_weather"}]`},
			}},
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","function":{"name":"get_weather","arguments":"{\"city\":"}}`},
				{delta: `{"index":0,"id":"alias","function":{"name":"get_weather","arguments":null}}`},
				{delta: `{"index":0,"id":"alias","function":{"arguments":"\"Berlin\"}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"get_weather","input":"{\"city\":\"Berlin\"}"}]`},
				{check: inputStarts, want: `[{"type":"tool-input-start","id":"call_1","toolName":"get_weather"}]`},
			}},
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","function":{"name":"get_weather","arguments":"{\"city\":"}}`},
				{delta: `{"index":0,"id":"alias","function":{"name":"get_weather","arguments":""}}`},
				{delta: `{"index":0,"id":"alias","function":{"arguments":"\"Berlin\"}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"get_weather","input":"{\"city\":\"Berlin\"}"}]`},
				{check: inputStarts, want: `[{"type":"tool-input-start","id":"call_1","toolName":"get_weather"}]`},
			}},
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","function":{"name":"get_weather","arguments":"{\"city\":"}}`},
				{delta: `{"index":0,"id":"alias","function":{"name":"get_weather","arguments":" \n"}}`},
				{delta: `{"index":0,"id":"alias","function":{"arguments":"\"Berlin\"}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"get_weather","input":"{\"city\": \n\"Berlin\"}"}]`},
				{check: inputStarts, want: `[{"type":"tool-input-start","id":"call_1","toolName":"get_weather"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should use an unlabeled continuation for the only call without complete structured arguments
		{name: "should use an unlabeled continuation for the only call without complete structured arguments", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":""}}`},
				{delta: `{"function":{"arguments":"{\"city\":\"Berlin\"}"}}`},
				{delta: `{"index":1,"id":"call_2","type":"function","function":{"name":"get_weather","arguments":""}}`},
				{delta: `{"function":{"arguments":"{\"city\":\"Paris\"}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"get_weather","input":"{\"city\":\"Berlin\"}"},{"type":"tool-call","toolCallId":"call_2","toolName":"get_weather","input":"{\"city\":\"Paris\"}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should continue the latest tool call when an index is omitted after starting at %s
		{name: "should continue the latest tool call when an index is omitted after starting at %s", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"id":"call_1","type":"function","function":{"name":"fn","arguments":"{\"val"}}`},
				{delta: `{"function":{"arguments":"ue\":1}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"fn","input":"{\"value\":1}"}]`},
			}},
			{steps: []trackerReplayStep{
				{delta: `{"index":7,"id":"call_1","type":"function","function":{"name":"fn","arguments":"{\"val"}}`},
				{delta: `{"function":{"arguments":"ue\":1}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"fn","input":"{\"value\":1}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should use the index when continuation IDs are empty
		{name: "should use the index when continuation IDs are empty", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"fn","arguments":"{\"val"}}`},
				{delta: `{"index":0,"id":"","type":"function","function":{"arguments":"ue\":1}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"fn","input":"{\"value\":1}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should skip deltas for already-finished tool calls
		{name: "should skip deltas for already-finished tool calls", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"fn","arguments":"{}"}}`},
				{flush: true},
				{reset: true},
				{delta: `{"index":0,"function":{"arguments":"extra"}}`},
				{check: allParts, want: `[]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should skip delta emission when arguments are null
		{name: "should skip delta emission when arguments are null", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"fn","arguments":""}}`},
				{reset: true},
				{delta: `{"index":0,"function":{"arguments":null}}`},
				{check: allParts, want: `[]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should use index fallback when index is not provided
		{name: "should use index fallback when index is not provided", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"id":"call_1","type":"function","function":{"name":"fn1","arguments":"{}"}}`},
				{delta: `{"id":"call_2","type":"function","function":{"name":"fn2","arguments":"{}"}}`},
				{check: inputStarts, want: `[{"type":"tool-input-start","id":"call_1","toolName":"fn1"},{"type":"tool-input-start","id":"call_2","toolName":"fn2"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should generate an id when id is missing
		{name: "should generate an id when id is missing", variants: []trackerReplay{
			{generate: []string{"generated-id"}, steps: []trackerReplayStep{
				{delta: `{"index":0,"type":"function","function":{"name":"fn","arguments":"{}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"generated-id","toolName":"fn","input":"{}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should throw when function.name is missing
		{name: "should throw when function.name is missing", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{}}`, wantError: "Expected 'function.name' to be a string."},
			}},
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":null}}`, wantError: "Expected 'function.name' to be a string."},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should ignore a blank function name without preventing prior calls from finalizing
		{name: "should ignore a blank function name without preventing prior calls from finalizing", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"valid_tool","arguments":"{\"value\":1}"}}`},
				{delta: `{"index":1,"id":"call_2","type":"function","function":{"name":"","arguments":"{\"value\":2}"}}`, wantSilence: true},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"valid_tool","input":"{\"value\":1}"}]`},
			}},
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"valid_tool","arguments":"{\"value\":1}"}}`},
				{delta: `{"index":1,"id":"call_2","type":"function","function":{"name":"   ","arguments":"{\"value\":2}"}}`, wantSilence: true},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"valid_tool","input":"{\"value\":1}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should retain continuation arguments for a $description
		{name: "should retain continuation arguments for a $description", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"pa"}}`},
				{delta: `{"id":"call_1","function":{"name":"","arguments":"th\":\"a\"}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"read_file","input":"{\"path\":\"a\"}"}]`},
			}},
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"pa"}}`},
				{delta: `{"index":0,"function":{"name":"   ","arguments":"th\":\"a\"}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"read_file","input":"{\"path\":\"a\"}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should keep id-less calls distinct when an index is reused and type is omitted
		{name: "should keep id-less calls distinct when an index is reused and type is omitted", variants: []trackerReplay{
			{generateOnce: true, generate: []string{"generated-1", "generated-2", "generated-3"}, steps: []trackerReplayStep{
				{delta: `{"index":0,"function":{"name":"read_file","arguments":"{\"path\":\"p0\"}"}}`},
				{delta: `{"index":0,"function":{"name":"write_file","arguments":"{\"path\":\"p1\"}"}}`},
				{delta: `{"index":0,"function":{"name":"read_file","arguments":"{\"path\":\"p2\"}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"generated-1","toolName":"read_file","input":"{\"path\":\"p0\"}"},{"type":"tool-call","toolCallId":"generated-2","toolName":"write_file","input":"{\"path\":\"p1\"}"},{"type":"tool-call","toolCallId":"generated-3","toolName":"read_file","input":"{\"path\":\"p2\"}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should keep complete same-name calls distinct with $description and a reused index
		{name: "should keep complete same-name calls distinct with $description and a reused index", variants: []trackerReplay{
			{generate: []string{"generated-id"}, steps: []trackerReplayStep{
				{delta: `{"index":0,"type":"function","function":{"name":"same_tool","arguments":"{\"value\":1}"}}`},
				{delta: `{"index":0,"type":"function","function":{"name":"same_tool","arguments":"{\"value\":2}"}}`},
				{flush: true},
				{check: callInputs, want: `["{\"value\":1}","{\"value\":2}"]`},
				{check: distinctCallIDs, want: `2`},
			}},
			{generate: []string{"generated-id"}, steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"dup","type":"function","function":{"name":"same_tool","arguments":"{\"value\":1}"}}`},
				{delta: `{"index":0,"id":"dup","type":"function","function":{"name":"same_tool","arguments":"{\"value\":2}"}}`},
				{flush: true},
				{check: callInputs, want: `["{\"value\":1}","{\"value\":2}"]`},
				{check: distinctCallIDs, want: `2`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should keep a partial same-name call distinct with $description and a reused index
		{name: "should keep a partial same-name call distinct with $description and a reused index", variants: []trackerReplay{
			{generate: []string{"generated-id"}, steps: []trackerReplayStep{
				{delta: `{"index":0,"type":"function","function":{"name":"same_tool","arguments":"{\"value\":1}"}}`},
				{delta: `{"index":0,"type":"function","function":{"name":"same_tool","arguments":"{\"value\":"}}`},
				{flush: true},
				{check: callInputs, want: `["{\"value\":1}","{\"value\":"]`},
				{check: distinctCallIDs, want: `2`},
			}},
			{generate: []string{"generated-id"}, steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"dup","type":"function","function":{"name":"same_tool","arguments":"{\"value\":1}"}}`},
				{delta: `{"index":0,"id":"dup","type":"function","function":{"name":"same_tool","arguments":"{\"value\":"}}`},
				{flush: true},
				{check: callInputs, want: `["{\"value\":1}","{\"value\":"]`},
				{check: distinctCallIDs, want: `2`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should keep interleaved same-name calls with distinct ids and a reused index separate
		{name: "should keep interleaved same-name calls with distinct ids and a reused index separate", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"same_tool","arguments":"{\"value\":"}}`},
				{delta: `{"index":0,"id":"call_2","type":"function","function":{"name":"same_tool","arguments":"{\"value\":2}"}}`},
				{delta: `{"index":0,"id":"call_1","function":{"arguments":"1}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"same_tool","input":"{\"value\":1}"},{"type":"tool-call","toolCallId":"call_2","toolName":"same_tool","input":"{\"value\":2}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should ignore an index-only continuation after the index is reused
		{name: "should ignore an index-only continuation after the index is reused", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"first","arguments":"{\"value\":1}"}}`},
				{delta: `{"index":0,"id":"call_2","type":"function","function":{"name":"second","arguments":"{\"value\":2}"}}`},
				{delta: `{"index":0,"function":{"arguments":"{\"unattributed\":true}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"first","input":"{\"value\":1}"},{"type":"tool-call","toolCallId":"call_2","toolName":"second","input":"{\"value\":2}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should use the index when continuation ids are blank
		{name: "should use the index when continuation ids are blank", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"pa"}}`},
				{delta: `{"index":0,"id":"   ","function":{"arguments":"th\":\"a\"}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"read_file","input":"{\"path\":\"a\"}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should generate unique ids for blank and repeated ids
		{name: "should generate unique ids for blank and repeated ids", variants: []trackerReplay{
			{generateOnce: true, generate: []string{"generated-1", "generated-2"}, steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"","type":"function","function":{"name":"read_file","arguments":"{}"}}`},
				{delta: `{"index":1,"id":"dup","type":"function","function":{"name":"read_file","arguments":"{}"}}`},
				{delta: `{"index":2,"id":"dup","type":"function","function":{"name":"write_file","arguments":"{}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"generated-1","toolName":"read_file","input":"{}"},{"type":"tool-call","toolCallId":"dup","toolName":"read_file","input":"{}"},{"type":"tool-call","toolCallId":"generated-2","toolName":"write_file","input":"{}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should keep same-name calls with repeated ids and distinct indices separate
		{name: "should keep same-name calls with repeated ids and distinct indices separate", variants: []trackerReplay{
			{generate: []string{"generated-id"}, steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"dup","type":"function","function":{"name":"same_tool","arguments":"{\"value\":0}"}}`},
				{delta: `{"index":1,"id":"dup","type":"function","function":{"name":"same_tool","arguments":"{\"value\":1}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"dup","toolName":"same_tool","input":"{\"value\":0}"},{"type":"tool-call","toolCallId":"generated-id","toolName":"same_tool","input":"{\"value\":1}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should preserve nonblank ids and function names exactly
		{name: "should preserve nonblank ids and function names exactly", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":" spaced ","type":"function","function":{"name":" same_tool ","arguments":"{\"value\":"}}`},
				{delta: `{"index":0,"id":" spaced ","function":{"arguments":"0}"}}`},
				{delta: `{"index":1,"id":"spaced","type":"function","function":{"name":" same_tool ","arguments":"{\"value\":1}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":" spaced ","toolName":" same_tool ","input":"{\"value\":0}"},{"type":"tool-call","toolCallId":"spaced","toolName":" same_tool ","input":"{\"value\":1}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should create bounded unique ids when generateId returns duplicates
		{name: "should create bounded unique ids when generateId returns duplicates", variants: []trackerReplay{
			{generate: []string{"generated-id"}, steps: []trackerReplayStep{
				{delta: `{"index":0,"type":"function","function":{"name":"first","arguments":"{}"}}`},
				{delta: `{"index":1,"type":"function","function":{"name":"second","arguments":"{}"}}`},
				{delta: `{"index":2,"type":"function","function":{"name":"third","arguments":"{}"}}`},
				{flush: true},
				{check: generatorCount, want: `3`},
				{check: callIDs, want: `["generated-id","generated-id-1","generated-id-2"]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should create usable ids when generateId returns blank values
		{name: "should create usable ids when generateId returns blank values", variants: []trackerReplay{
			{generate: []string{"   "}, steps: []trackerReplayStep{
				{delta: `{"index":0,"type":"function","function":{"name":"first","arguments":"{}"}}`},
				{delta: `{"index":1,"type":"function","function":{"name":"second","arguments":"{}"}}`},
				{flush: true},
				{check: generatorCount, want: `2`},
				{check: callIDs, want: `["tool-call","tool-call-1"]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should ignore unattributable deltas when multiple calls are active
		{name: "should ignore unattributable deltas when multiple calls are active", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a\"}"}}`},
				{delta: `{"index":1,"id":"call_2","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"b\"}"}}`},
				{delta: `{"function":{"arguments":"{\"unattributed\":true}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"read_file","input":"{\"path\":\"a\"}"},{"type":"tool-call","toolCallId":"call_2","toolName":"write_file","input":"{\"path\":\"b\"}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should ignore an ambiguous continuation for a repeated id
		{name: "should ignore an ambiguous continuation for a repeated id", variants: []trackerReplay{
			{generate: []string{"generated-id"}, steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"dup","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a\"}"}}`},
				{delta: `{"index":1,"id":"dup","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"b\"}"}}`},
				{delta: `{"id":"dup","function":{"arguments":"{\"unattributed\":true}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"dup","toolName":"read_file","input":"{\"path\":\"a\"}"},{"type":"tool-call","toolCallId":"generated-id","toolName":"write_file","input":"{\"path\":\"b\"}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should use a matching name and index for an id-less continuation
		{name: "should use a matching name and index for an id-less continuation", variants: []trackerReplay{
			{mode: TypeValidationRequired, steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"pa"}}`},
				{delta: `{"index":0,"function":{"name":"read_file","arguments":"th\":\"a\"}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"read_file","input":"{\"path\":\"a\"}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should use the index when a continuation has an unexpected id
		{name: "should use the index when a continuation has an unexpected id", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"pa"}}`},
				{delta: `{"index":0,"id":"unexpected","function":{"arguments":"th\":\"a\"}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"read_file","input":"{\"path\":\"a\"}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should continue a call when its id changes but its index and name match
		{name: "should continue a call when its id changes but its index and name match", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"pa"}}`},
				{delta: `{"index":0,"id":"unexpected","type":"function","function":{"name":"read_file","arguments":"th\":\"a\"}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"read_file","input":"{\"path\":\"a\"}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should continue a call when all labels repeat after a parsable argument prefix
		{name: "should continue a call when all labels repeat after a parsable argument prefix", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"calculate","arguments":"1"}}`},
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"calculate","arguments":"2"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"calculate","input":"12"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should continue a structured argument when repeated labels precede a nested object
		{name: "should continue a structured argument when repeated labels precede a nested object", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"calculate","arguments":"{\"value\":"}}`},
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"calculate","arguments":"{\"nested\":true}}"}}`},
				{flush: true},
				{check: toolCalls, want: `[{"type":"tool-call","toolCallId":"call_1","toolName":"calculate","input":"{\"value\":{\"nested\":true}}"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should emit tool calls in index order
		{name: "should emit tool calls in index order", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":1,"id":"call_1","type":"function","function":{"name":"second","arguments":"{}"}}`},
				{delta: `{"index":0,"id":"call_0","type":"function","function":{"name":"first","arguments":"{}"}}`},
				{flush: true},
				{check: callNames, want: `["first","second"]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should preserve insertion order when calls mix present and omitted indices
		{name: "should preserve insertion order when calls mix present and omitted indices", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"id":"call_without_index","type":"function","function":{"name":"first","arguments":"{}"}}`},
				{delta: `{"index":0,"id":"call_with_index","type":"function","function":{"name":"second","arguments":"{}"}}`},
				{flush: true},
				{check: callNames, want: `["first","second"]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > processDelta > should throw when function.name is missing from a new call
		{name: "should throw when function.name is missing from a new call", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{}}`, wantError: "Expected 'function.name' to be a string."},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > typeValidation > should not validate type with typeValidation: none
		{name: "should not validate type with typeValidation: none", variants: []trackerReplay{
			{mode: TypeValidationNone, steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"custom","function":{"name":"fn","arguments":""}}`, wantStart: true},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > typeValidation > should validate type when present with typeValidation: if-present
		{name: "should validate type when present with typeValidation: if-present", variants: []trackerReplay{
			{mode: TypeValidationIfPresent, steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"custom","function":{"name":"fn","arguments":""}}`, wantError: "Expected 'function' type."},
				{delta: `{"index":0,"id":"call_1","function":{"name":"fn","arguments":""}}`, wantStart: true},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > typeValidation > should require function type with typeValidation: required
		{name: "should require function type with typeValidation: required", variants: []trackerReplay{
			{mode: TypeValidationRequired, steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","function":{"name":"fn","arguments":""}}`, wantError: "Expected 'function' type."},
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"fn","arguments":""}}`, wantStart: true},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > flush > should finalize unfinished tool calls on flush
		{name: "should finalize unfinished tool calls on flush", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"fn","arguments":"{\"key\": \"val"}}`},
				{reset: true},
				{flush: true},
				{check: allParts, want: `[{"type":"tool-input-end","id":"call_1"},{"type":"tool-call","toolCallId":"call_1","toolName":"fn","input":"{\"key\": \"val"}]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > flush > should not re-finalize already finished tool calls
		{name: "should not re-finalize already finished tool calls", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"fn","arguments":"{}"}}`},
				{flush: true},
				{reset: true},
				{flush: true},
				{check: allParts, want: `[]`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > metadata > should extract and include provider metadata in tool-call events
		{name: "should extract and include provider metadata in tool-call events", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"fn","arguments":"{}"},"extra_content":{"google":{"thought_signature":"sig123"}}}`},
				{flush: true},
				{check: firstCall, want: `{"type":"tool-call","toolCallId":"call_1","toolName":"fn","input":"{}","providerMetadata":{"google":{"thoughtSignature":"sig123"}}}`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > metadata > should include provider metadata for unfinished tool calls finalized in flush
		{name: "should include provider metadata for unfinished tool calls finalized in flush", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"fn","arguments":"{\"incomplete"},"providerMetadata":{"provider":{"custom":{"key":"value"}}}}`},
				{reset: true},
				{flush: true},
				{check: firstCall, want: `{"type":"tool-call","toolCallId":"call_1","toolName":"fn","input":"{\"incomplete","providerMetadata":{"provider":{"custom":{"key":"value"}}}}`},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > metadata > should not include providerMetadata when buildToolCallProviderMetadata returns undefined
		{name: "should not include providerMetadata when buildToolCallProviderMetadata returns undefined", variants: []trackerReplay{
			{steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"fn","arguments":"{}"}}`},
				{flush: true},
				{check: firstCall, want: `{"type":"tool-call","toolCallId":"call_1","toolName":"fn","input":"{}"}`},
				{check: noProviderMetadata},
			}},
		}},
		// TS: provider-utils/src/streaming-tool-call-tracker.test.ts :: StreamingToolCallTracker > generateId > should use custom generateId for tool call IDs when id is missing in fallback
		{name: "should use custom generateId for tool call IDs when id is missing in fallback", variants: []trackerReplay{
			{generate: []string{"custom-id"}, steps: []trackerReplayStep{
				{delta: `{"index":0,"id":"call_1","type":"function","function":{"name":"fn","arguments":"{\"key\": \"val"}}`},
				{reset: true},
				{flush: true},
				{check: firstCallID, want: `"call_1"`},
			}},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for variant, replay := range tc.variants {
				runTrackerReplay(t, variant, replay)
			}
		})
	}
}

func runTrackerReplay(t *testing.T, variant int, replay trackerReplay) {
	t.Helper()

	generatorCalls := 0
	var generate func() string
	if len(replay.generate) != 0 {
		generate = func() string {
			i := generatorCalls
			generatorCalls++
			if replay.generateOnce && i >= len(replay.generate) {
				return ""
			}
			return replay.generate[min(i, len(replay.generate)-1)]
		}
	}
	tracker := NewStreamingToolCallTrackerWithIDGenerator(generate)
	tracker.SetTypeValidation(replay.mode)
	var parts []ToolCallChunk
	for stepIndex, step := range replay.steps {
		switch {
		case step.delta != "":
			chunks, err := tracker.ProcessDelta(decodeTrackerReplayDelta(t, step.delta))
			if step.wantError != "" {
				if len(chunks) != 0 || !providererrors.IsInvalidResponseDataError(err) || err.Error() != step.wantError {
					t.Errorf("variant %d step %d: want only InvalidResponseDataError %q, got chunks=%+v err=%v", variant, stepIndex, step.wantError, chunks, err)
				}
				continue
			}
			if err != nil {
				t.Errorf("variant %d step %d: unexpected error at processDelta: %v", variant, stepIndex, err)
			}
			if step.wantStart && (len(chunks) != 1 || chunks[0].Type != provider.ChunkTypeToolInputStart) {
				t.Errorf("variant %d step %d: valid empty-argument call must emit one tool-input-start, got %+v", variant, stepIndex, chunks)
			}
			if step.wantSilence && len(chunks) != 0 {
				t.Errorf("variant %d step %d: ignored blank-name delta must emit nothing, got %+v", variant, stepIndex, chunks)
			}
			parts = append(parts, chunks...)
		case step.flush:
			parts = append(parts, tracker.Flush()...)
		case step.reset:
			parts = nil
		case step.check != 0:
			got := projectTrackerParts(parts, generatorCalls, step.check)
			want := step.want
			if step.check == noProviderMetadata {
				want = "false"
			}
			var expected any
			if err := json.Unmarshal([]byte(want), &expected); err != nil {
				t.Fatalf("variant %d step %d: invalid expectation: %v", variant, stepIndex, err)
			}
			encoded, err := json.Marshal(got)
			if err != nil {
				t.Fatalf("variant %d step %d: marshal emitted parts: %v", variant, stepIndex, err)
			}
			var actual any
			if err := json.Unmarshal(encoded, &actual); err != nil {
				t.Fatalf("variant %d step %d: decode emitted parts: %v", variant, stepIndex, err)
			}
			if !reflect.DeepEqual(actual, expected) {
				t.Errorf("variant %d step %d: got %s, want %s", variant, stepIndex, encoded, want)
			}
		default:
			t.Fatalf("variant %d step %d: empty replay step", variant, stepIndex)
		}
	}
}

func decodeTrackerReplayDelta(t *testing.T, data string) ToolCallDelta {
	t.Helper()
	var wire struct {
		Index    *int
		ID       *string
		Type     *string
		Function struct {
			Name      WireName
			Arguments *string
		}
		ExtraContent struct {
			Google struct {
				ThoughtSignature string `json:"thought_signature"`
			}
		} `json:"extra_content"`
		ProviderMetadata map[string]any
	}
	if err := json.Unmarshal([]byte(data), &wire); err != nil {
		t.Fatalf("decode delta %s: %v", data, err)
	}

	delta := ToolCallDelta{
		Index:            wire.Index,
		Name:             wire.Function.Name.Value,
		NameAbsent:       !wire.Function.Name.Present,
		NameBlank:        wire.Function.Name.Present && nonBlank(wire.Function.Name.Value) == "",
		ProviderMetadata: wire.ProviderMetadata,
	}
	if wire.Type != nil {
		delta.Type, delta.TypePresent = *wire.Type, true
	}
	if wire.ID != nil {
		delta.ID = *wire.ID
		delta.IDPresent = true
	}
	if wire.Function.Arguments != nil {
		delta.ArgumentsDelta = *wire.Function.Arguments
		delta.ArgumentsPresent = true
	}
	// TS passes the built metadata through callbacks; the Go tracker accepts
	// the resulting provider metadata on the delta.
	if signature := wire.ExtraContent.Google.ThoughtSignature; signature != "" {
		delta.ProviderMetadata = map[string]any{"google": map[string]any{"thoughtSignature": signature}}
	}
	return delta
}

func projectTrackerParts(chunks []ToolCallChunk, calls int, projection trackerProjection) any {
	switch projection {
	case partTypes:
		types := make([]provider.ChunkType, 0, len(chunks))
		for _, chunk := range chunks {
			types = append(types, chunk.Type)
		}
		return types
	case callCount:
		return len(chunksOfType(chunks, provider.ChunkTypeToolCall))
	case callInputs:
		return toolCallInputs(chunks)
	case callIDs:
		return toolCallIDs(chunks)
	case callNames:
		return toolCallNames(chunks)
	case distinctCallIDs:
		ids := toolCallIDs(chunks)
		slices.Sort(ids)
		return len(slices.Compact(ids))
	case generatorCount:
		return calls
	case toolCalls, firstCall, firstCallID, noProviderMetadata:
		chunks = chunksOfType(chunks, provider.ChunkTypeToolCall)
	case inputStarts:
		chunks = chunksOfType(chunks, provider.ChunkTypeToolInputStart)
	}

	pointers := make([]*provider.StreamChunk, len(chunks))
	for i := range chunks {
		pointers[i] = &chunks[i]
	}
	parts := tsfixture.StreamToTS(pointers)
	switch projection {
	case firstCall, firstCallID, noProviderMetadata:
		if len(parts) == 0 {
			return nil
		}
		part := parts[0].(map[string]any)
		if projection == firstCallID {
			return part["toolCallId"]
		}
		if projection == noProviderMetadata {
			_, present := part["providerMetadata"]
			return present
		}
		return part
	case lastPart:
		if len(parts) == 0 {
			return nil
		}
		return parts[len(parts)-1]
	default:
		if len(parts) == 0 {
			return []any{}
		}
		return parts
	}
}
