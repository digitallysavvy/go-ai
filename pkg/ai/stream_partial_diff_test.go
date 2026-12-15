package ai

import (
	"context"
	"math/rand"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// r3AttemptsModel streams attempts[i] on the i-th model call (the last one
// repeats).
func r3AttemptsModel(attempts ...[]provider.StreamChunk) *testutil.MockLanguageModel {
	var n atomic.Int64
	return &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id", DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		i := int(n.Add(1)) - 1
		if i >= len(attempts) {
			i = len(attempts) - 1
		}
		return testutil.NewMockTextStream(attempts[i]), nil
	}}
}

func r3FailedAttempt(id string, deltas ...string) []provider.StreamChunk {
	return append([]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart}}, append(r2TextDeltasNoEnd2(id, deltas...), r112retryOverload)...)
}

func r2TextDeltasNoEnd2(id string, deltas ...string) []provider.StreamChunk {
	out := []provider.StreamChunk{{Type: provider.ChunkTypeTextStart, ID: id}}
	for _, d := range deltas {
		out = append(out, provider.StreamChunk{Type: provider.ChunkTypeText, ID: id, Text: d})
	}
	return out
}

func r3OkAttempt(id string, deltas ...string) []provider.StreamChunk {
	return append([]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart}}, zzOkStep(id, deltas...)...)
}

func zzOkStep(id string, deltas ...string) []provider.StreamChunk {
	return r87cstreambJoin(r87cstreambText(id, deltas...), []provider.StreamChunk{r87cstreambFinish("stop", "stop")})
}

// r3BothPaths runs the same options through StreamText and StreamTextLowMemory
// and returns the partial output sequence of each as JSON.
func r3BothPaths(t *testing.T, mk func() StreamTextOptions) (normal, low string) {
	t.Helper()
	prep := func() StreamTextOptions {
		o := mk()
		o.Prompt = "test"
		o.OnError = func(context.Context, error) {}
		o.StreamRetries = intPtr(2)
		waits := &r112retryWaits{}
		o.Internal = &InternalOptions{retryWait: waits.wait, now: func() time.Time { return r112retryClock }}
		return o
	}
	r, err := StreamText(context.Background(), prep())
	if err != nil {
		t.Fatal(err)
	}
	_ = r.ConsumeStream()
	normal = r2Sequence(t, r)
	s, err := StreamTextLowMemory(context.Background(), prep())
	if err != nil {
		t.Fatal(err)
	}
	seq := []interface{}{}
	for v, err := range s.AllPartialOutputs(context.Background()) {
		if err != nil {
			t.Fatalf("low-memory iterator error: %v", err)
		}
		seq = append(seq, v)
	}
	return normal, r71streamJSON(t, seq)
}

// A stream retry resets the output stage (TS createOutputTransformStream,
// resetOutputState on a retry boundary): the retried attempt's partials start
// from its own text. The low-memory iterator yields the same sequence.
func TestAllPartialOutputs_RetryBoundaryMatchesBetweenPaths(t *testing.T) {
	cases := []struct {
		name string
		mk   func() StreamTextOptions
		want string
	}{
		{"text, new block id", func() StreamTextOptions {
			return StreamTextOptions{Model: r3AttemptsModel(r3FailedAttempt("1", "ab", "cd"), r3OkAttempt("2", "xy", "z")), Output: TextOutput()}
		}, `["ab","abcd","xy","xyz"]`},
		{"text, same block id", func() StreamTextOptions {
			return StreamTextOptions{Model: r3AttemptsModel(r3FailedAttempt("1", "ab", "cd"), r3OkAttempt("1", "xy", "z")), Output: TextOutput()}
		}, `["ab","abcd","xy","xyz"]`},
		{"object", func() StreamTextOptions {
			return StreamTextOptions{Model: r3AttemptsModel(r3FailedAttempt("1", `{"value":"ab`, `cd`), r3OkAttempt("2", `{"value":"xy`, `z"}`)), Output: r87cstreambValueOutput()}
		}, `[{"value":"ab"},{"value":"abcd"},{"value":"xy"},{"value":"xyz"}]`},
		{"json same id", func() StreamTextOptions {
			return StreamTextOptions{Model: r3AttemptsModel(r3FailedAttempt("1", `[1,`, `2`), r3OkAttempt("1", `[3`, `,4]`)), Output: JSONOutput(JSONOutputOptions{})}
		}, `[[1],[1,2],[3],[3,4]]`},
		{"array", func() StreamTextOptions {
			return StreamTextOptions{Model: r3AttemptsModel(r3FailedAttempt("1", `{"elements":[{"content":"a"},`, `{"content":"b"},`), r3OkAttempt("2", `{"elements":[{"content":"x"},`, `{"content":"y"}]}`)), Output: r87cstreambArrayOutput()}
		}, ``},
		{"choice", func() StreamTextOptions {
			return StreamTextOptions{Model: r3AttemptsModel(r3FailedAttempt("1", `{"result":"su`), r3OkAttempt("1", `{"result":"rainy"}`)), Output: r87cstreambWeather()}
		}, `["sunny","rainy"]`},
		{"text across two steps", func() StreamTextOptions {
			step0 := r87cstreambJoin(r87cstreambText("1", "ab", "cd"), []provider.StreamChunk{r2Call(), r87cstreambFinish("tool-calls", "")})
			return StreamTextOptions{Model: r3AttemptsModel(step0, zzOkStep("1", "xy", "z")), Output: TextOutput(), Tools: []types.Tool{r73streamEmptyTool}, StopWhen: []StopCondition{StepCountIs(3)}}
		}, `["ab","abcd","xy","xyz"]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			normal, low := r3BothPaths(t, tc.mk)
			if normal != low {
				t.Errorf("low-memory sequence = %s, normal = %s", low, normal)
			}
			if tc.want != "" && normal != tc.want {
				t.Errorf("sequence = %s, want %s", normal, tc.want)
			}
			if normal == "[]" {
				t.Errorf("no publication at all")
			}
		})
	}
}

// Every built-in output: what a reader gets from the log (stored text or
// elements, read back) equals what the output stage published, here taken by
// feeding the same chunks to a fresh partialOutputTracker. Fixed seed, small.
func TestPartialLogReplayEqualsLivePublication(t *testing.T) {
	elem := schema.NewSimpleJSONSchema(map[string]any{"type": "object", "properties": map[string]any{"c": map[string]any{"type": "string"}}, "required": []any{"c"}})
	type kase struct {
		name string
		out  func() any
		text []string
	}
	cases := []kase{
		{"object", func() any { return r87cstreambValueOutput() }, []string{`{ "value": "Hello, world! \u00e9 \"q\"" }`, `{"value":"a"} trailing`, `{"value":`}},
		{"json", func() any { return JSONOutput(JSONOutputOptions{}) }, []string{`{"a":[1,2,3,{"b":"c"}],"d":null}`, `null`, `"str"`, `[1,2,`, `{"a": tru`}},
		{"array", func() any {
			return ArrayOutput[map[string]any](ArrayOutputOptions[map[string]any]{ElementSchema: elem})
		}, []string{
			`{"elements":[{"c":"1"},{"c":"2"},{"c":"3"}]}`, `{"elements":[{"c":"1"},{"c":5},{"c":"3"}]}`, `{"elements":[{"c":"1"},{bad},{"c":"3"}]}`,
			`{"elements":[{"c":"a"}], "x": 1}`, `{"other":[{"c":"a"}]}`, `{"elements":[{"c":"1"},{"c":"2"`}},
		{"choice", func() any {
			return ChoiceOutput[string](ChoiceOutputOptions[string]{Options: []string{"foobar", "foobar2", "x"}})
		}, []string{`{"result":"foobar"}`, `{"result":"foo`, `{"result":"foobar2"}`}},
		{"text", func() any { return TextOutput() }, []string{"hello world hello", "aaaa"}},
	}
	rng := rand.New(rand.NewSource(7))
	for _, c := range cases {
		for _, txt := range c.text {
			for rep := 0; rep < 4; rep++ {
				var deltas []string
				for rest := txt; rest != ""; {
					n := 1 + rng.Intn(7)
					if n > len(rest) {
						n = len(rest)
					}
					deltas, rest = append(deltas, rest[:n]), rest[n:]
				}
				chunks := zzOkStep("1", deltas...)
				out := c.out()
				r, err := StreamText(context.Background(), StreamTextOptions{Model: r71streamModel(nil, chunks), Prompt: "p", Output: out, OnError: func(context.Context, error) {}})
				if err != nil {
					t.Fatal(err)
				}
				_ = r.ConsumeStream()
				got := r2Sequence(t, r)
				var tracker partialOutputTracker
				live := []interface{}{}
				for _, ch := range chunks {
					if p, ok, perr := tracker.observe(context.Background(), out.(outputProcessor), ch); perr == nil && ok {
						live = append(live, p)
					}
				}
				if want := r71streamJSON(t, live); got != want {
					t.Errorf("%s %q chunks %q:\n log  %s\n live %s", c.name, txt, deltas, got, want)
				}
			}
		}
	}
}
