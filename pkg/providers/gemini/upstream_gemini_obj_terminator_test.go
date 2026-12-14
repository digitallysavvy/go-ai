package gemini

// Port of TS 57416636f6 (#25808) google-json-accumulator.test.ts cases.

import (
	"encoding/json"
	"testing"
)

func upstreamAcc(t *testing.T, chunksJSON string) (string, string) {
	var chunks [][]PartialArg
	if err := json.Unmarshal([]byte(chunksJSON), &chunks); err != nil {
		t.Fatal(err)
	}
	return accumulateChunks(chunks)
}

func TestUpstream25808ObjectTerminators(t *testing.T) {
	cases := []struct{ name, chunks, want string }{
		{"root object terminator", `[[{"jsonPath":"$.key","boolValue":true}],[{"jsonPath":"${}"}]]`, `{"key":true}`},
		{"path ending in {} ends an object", `[
			[{"jsonPath":"$.destination.to","stringValue":"board","willContinue":true}],
			[{"jsonPath":"$.destination.to","stringValue":""}],
			[{"jsonPath":"$.destination{}"}],
			[{"jsonPath":"$.items[0].name","stringValue":"a","willContinue":true}],
			[{"jsonPath":"$.items[0].name","stringValue":""}],
			[{"jsonPath":"$.items[0]{}"}],
			[{"jsonPath":"$.options{}"}],
			[{"jsonPath":"$.prompt","stringValue":"a fox","willContinue":true}],
			[{"jsonPath":"$.prompt","stringValue":""}]]`,
			`{"destination":{"to":"board"},"items":[{"name":"a"}],"options":{},"prompt":"a fox"}`},
		{"nested empty objects and empty objects in arrays", `[
			[{"jsonPath":"$.nested.empty{}"}],
			[{"jsonPath":"$.nested{}"}],
			[{"jsonPath":"$.items[0]{}"}],
			[{"jsonPath":"$.items[1]{}"}],
			[{"jsonPath":"$.items[]"}]]`,
			`{"nested":{"empty":{}},"items":[{},{}]}`},
		{"value-carrying {} key kept", `[[{"jsonPath":"$.key{}","stringValue":"a"}]]`, `{"key{}":"a"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, final := upstreamAcc(t, tc.chunks)
			if final != tc.want || text != final {
				t.Errorf("final=%s text=%s; want %s", final, text, tc.want)
			}
		})
	}
}
