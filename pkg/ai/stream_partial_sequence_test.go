package ai

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// r2PartialSequence runs StreamText over one model step with the test seam
// that logs every publication of the output stage (InternalOptions.
// recordPartials), consumes the stream and returns the whole publication
// sequence as JSON, so a published JSON null, a published empty string and no
// publication at all are distinct ("[null]", `[""]`, "[]"). The public
// PartialOutput() accessor cannot show this (see
// TestStreamText_PartialOutputShowsPublishedNull).
func r2PartialSequence(t *testing.T, chunks []provider.StreamChunk, output interface{}) (string, *StreamTextResult) {
	t.Helper()
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model: r71streamModel(nil, chunks), Prompt: "prompt", Output: output,
		Internal: &InternalOptions{recordPartials: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	seq := []interface{}{}
	for i := 0; ; i++ {
		v, ok, perr := r.partials.next(i, nil)
		if perr != nil {
			t.Fatalf("partial log error: %v", perr)
		}
		if !ok {
			break
		}
		seq = append(seq, v)
	}
	b, err := json.Marshal(seq)
	if err != nil {
		t.Fatal(err)
	}
	return string(b), r
}

func r2AssertSequence(t *testing.T, chunks []provider.StreamChunk, output interface{}, want string) {
	t.Helper()
	got, _ := r2PartialSequence(t, chunks, output)
	if got != want {
		t.Errorf("partial output sequence = %s, want %s", got, want)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > text output (default) > should send partial output stream
func TestStreamText_DefaultTextPartialOutputSequence(t *testing.T) {
	r2AssertSequence(t, r87cstreambHelloWorldStep(), nil, `["Hello, ","Hello, world!"]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > text output > should send partial output stream
func TestStreamText_TextPartialOutputSequence(t *testing.T) {
	r2AssertSequence(t, r87cstreambHelloWorldStep(), TextOutput(), `["Hello, ","Hello, world!"]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > object output > should send partial output stream
func TestStreamText_ObjectPartialOutputSequence(t *testing.T) {
	r2AssertSequence(t, r87cstreambObjectStep(r87cstreambSixDeltas...), r87cstreambValueOutput(),
		`[{},{"value":"Hello, "},{"value":"Hello, world"},{"value":"Hello, world!"}]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > object output > should send partial output stream when last chunk contains content
func TestStreamText_ObjectPartialOutputSequenceLastChunkContent(t *testing.T) {
	r2AssertSequence(t, r87cstreambObjectStep(`{ `, `"value": `, `"Hello, `, `world!" }`), r87cstreambValueOutput(),
		`[{},{"value":"Hello, "},{"value":"Hello, world!"}]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > array output > array with 3 elements > should stream only complete objects in partialObjectStream
func TestStreamText_Array3PartialOutputSequence(t *testing.T) {
	r2AssertSequence(t, r87cstreambObjectStep(r87cstreambArray3...), r87cstreambArrayOutput(),
		`[[],[{"content":"element 1"}],[{"content":"element 1"},{"content":"element 2"}],[{"content":"element 1"},{"content":"element 2"},{"content":"element 3"}]]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > array output > array with 2 elements streamed in 1 chunk > should stream only complete objects in partialObjectStream
func TestStreamText_Array2PartialOutputSequence(t *testing.T) {
	r2AssertSequence(t, r87cstreambObjectStep(r87cstreambArray2...), r87cstreambArrayOutput(),
		`[[{"content":"element 1"},{"content":"element 2"}]]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > json output > should stream null and empty string values
func TestStreamText_JSONOutputNullAndEmptyStringSequence(t *testing.T) {
	cases := []struct {
		text    string
		wantSeq string
		want    interface{}
	}{
		{text: "null", wantSeq: `[null]`, want: nil},
		{text: `""`, wantSeq: `[""]`, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.text, func(t *testing.T) {
			got, r := r2PartialSequence(t, r87cstreambObjectStep(tc.text), JSONOutput(JSONOutputOptions{}))
			if got != tc.wantSeq {
				t.Errorf("partial output sequence = %s, want %s", got, tc.wantSeq)
			}
			if r.OutputErr() != nil || r.Output() != tc.want {
				t.Errorf("output = %#v, error = %v, want %#v", r.Output(), r.OutputErr(), tc.want)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > choice output > should stream an choice value
func TestStreamText_ChoicePartialOutputSequence(t *testing.T) {
	r2AssertSequence(t, r87cstreambObjectStep(r87cstreambSunny...), r87cstreambWeather(), `["sunny"]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > choice output > should handle non-ambiguous values
func TestStreamText_ChoiceNonAmbiguousPartialOutputSequence(t *testing.T) {
	r2AssertSequence(t, r87cstreambObjectStep(`{ `, `"result": `, `"foo`, `bar`, `"`, ` }`),
		ChoiceOutput[string](ChoiceOutputOptions[string]{Options: []string{"foobar", "barfoo"}}), `["foobar"]`)
}

// Product finding: the public accessor cannot tell a published JSON null from
// no publication. TS partialOutputStream yields [null] for a model that
// streams `null` and [] for one that streams nothing; PartialOutput() returns
// nil in both cases. This test keeps failing until Go exposes the sequence.
func TestStreamText_PartialOutputShowsPublishedNull(t *testing.T) {
	published := r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, r87cstreambObjectStep("null")), Prompt: "prompt", Output: JSONOutput(JSONOutputOptions{})})
	none := r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, r87cstreambObjectStep()), Prompt: "prompt", Output: JSONOutput(JSONOutputOptions{})})
	if published.PartialOutput() == nil && none.PartialOutput() == nil {
		t.Errorf("PartialOutput() is nil both after a published JSON null and after no publication; the public API cannot show the TS partialOutputStream sequence [null]")
	}
}
