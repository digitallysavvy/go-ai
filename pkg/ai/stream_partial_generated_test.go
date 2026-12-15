package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// A generated differential test of AllPartialOutputs. For every built-in output
// kind, delta count around the single-consumer buffer limit, stream shape
// (plain, retry after k chunks, two steps with a tool call) and reader
// behaviour, the sequence of the normal result and of the low-memory result
// must equal an expected sequence computed here from the chunk script by the TS
// rules (createOutputTransformStream): the partial is parsed from the text of
// the step so far, published only when its serialised value changed, and all
// state resets at a stream retry boundary and at every step start. The
// expectation never calls the SDK's output stage; the per-kind partial parsers
// below only handle the shapes the scripts generate.
//
// Every case runs under a watchdog: a case that does not finish fails the test
// with a dump of all goroutines instead of hanging the suite.

// pgKind is one output kind: its Output for n payload deltas, the text chunks
// of one model step, and the partial of the step text so far (chunk is the
// index of the chunk just appended; ok false means nothing to publish).
type pgKind struct {
	name      string
	noOutput  bool // no Output option: normal path yields the step text
	lowUnsupp bool // low-memory path yields the typed unsupported error
	out       func(n int) any
	chunks    func(n int) []string
	partial   func(n int, text string, chunk int) (value any, ok bool)
}

func pgKinds() []pgKind {
	words := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("w%d ", i%10)
		}
		return out
	}
	textPartial := func(_ int, text string, _ int) (any, bool) { return text, true }
	const objPrefix = `{"value":"`
	const choicePrefix = `{"result":"`
	choiceOpts := func(n int) []string {
		return []string{"p" + strings.Repeat("a", max(n-1, 0)), "q"}
	}
	return []pgKind{
		{name: "text", out: func(int) any { return TextOutput() }, chunks: words, partial: textPartial},
		{name: "none", noOutput: true, lowUnsupp: true, out: func(int) any { return nil }, chunks: words, partial: textPartial},
		{
			name: "object",
			out:  func(int) any { return r87cstreambValueOutput() },
			chunks: func(n int) []string {
				c := []string{objPrefix}
				for i := 0; i < n; i++ {
					c = append(c, string(rune('a'+i%26)))
				}
				return append(c, `"}`)
			},
			partial: func(_ int, text string, _ int) (any, bool) {
				payload := strings.TrimSuffix(strings.TrimPrefix(text, objPrefix), `"}`)
				return map[string]any{"value": payload}, true
			},
		},
		{
			name: "json",
			out:  func(int) any { return JSONOutput(JSONOutputOptions{}) },
			chunks: func(n int) []string {
				c := []string{`[`}
				for i := 0; i < n; i++ {
					c = append(c, `7,`)
				}
				return append(c, `7]`)
			},
			partial: func(_ int, text string, _ int) (any, bool) {
				items := make([]int, strings.Count(text, "7"))
				for i := range items {
					items[i] = 7
				}
				return items, true
			},
		},
		{
			name: "array",
			out:  func(int) any { return r87cstreambArrayOutput() },
			chunks: func(n int) []string {
				c := []string{`{"elements":[`}
				for i := 0; i < n; i++ {
					sep := ","
					if i == 0 {
						sep = ""
					}
					c = append(c, fmt.Sprintf(`%s{"content":"c%d"}`, sep, i))
				}
				return append(c, `]}`)
			},
			// An element is published once the next one starts or the array
			// closes; the chunk index says which of the two has happened.
			partial: func(n int, _ string, chunk int) (any, bool) {
				count := 0
				switch {
				case chunk == 0:
				case chunk <= n:
					count = chunk - 1
				default:
					count = n
				}
				els := make([]map[string]any, count)
				for i := range els {
					els[i] = map[string]any{"content": fmt.Sprintf("c%d", i)}
				}
				return els, true
			},
		},
		{
			name: "choice",
			out: func(n int) any {
				return ChoiceOutput[string](ChoiceOutputOptions[string]{Options: choiceOpts(n)})
			},
			chunks: func(n int) []string {
				c := []string{choicePrefix}
				for i := 0; i < n; i++ {
					if i == 0 {
						c = append(c, "p")
					} else {
						c = append(c, "a")
					}
				}
				return append(c, `"}`)
			},
			// A partial result is published when exactly one option starts with
			// it; a closed result only when it is an option.
			partial: func(n int, text string, _ int) (any, bool) {
				rest := strings.TrimPrefix(text, choicePrefix)
				if strings.HasSuffix(rest, `"}`) {
					res := strings.TrimSuffix(rest, `"}`)
					for _, o := range choiceOpts(n) {
						if o == res {
							return o, true
						}
					}
					return nil, false
				}
				var matches []string
				for _, o := range choiceOpts(n) {
					if strings.HasPrefix(o, rest) {
						matches = append(matches, o)
					}
				}
				if len(matches) == 1 {
					return matches[0], true
				}
				return nil, false
			},
		},
	}
}

// pgPublications is the TS output stage over the text chunks of one step
// attempt: a fresh state, a publication whenever the serialised partial
// changes.
func pgPublications(k pgKind, n int, chunks []string) []string {
	var out []string
	var text, last string
	seen := false
	for i, c := range chunks {
		text += c
		v, ok := k.partial(n, text, i)
		if !ok {
			continue
		}
		b, _ := json.Marshal(v)
		if seen && string(b) == last {
			continue
		}
		seen, last = true, string(b)
		out = append(out, string(b))
	}
	return out
}

type pgShape struct {
	name   string
	retryK int // > 0: the first attempt streams this many chunks and fails
	steps  int // 2: a tool call between two steps
}

type pgReader struct {
	name string
	mode string // all, break, late, cancel
	n    int
}

func pgBuildModel(k pgKind, n int, sh pgShape) (*testutil.MockLanguageModel, []string) {
	chunks := k.chunks(n)
	full := pgPublications(k, n, chunks)
	switch {
	case sh.retryK > 0:
		kk := min(sh.retryK, len(chunks))
		want := append(pgPublications(k, n, chunks[:kk]), full...)
		return r3AttemptsModel(r3FailedAttempt("1", chunks[:kk]...), r3OkAttempt("2", chunks...)), want
	case sh.steps == 2:
		step0 := r87cstreambJoin(r87cstreambText("1", chunks...), []provider.StreamChunk{r2Call(), r87cstreambFinish("tool-calls", "")})
		return r3AttemptsModel(step0, zzOkStep("1", chunks...)), append(append([]string{}, full...), full...)
	}
	return r3AttemptsModel(r3OkAttempt("1", chunks...)), full
}

func pgOptions(k pgKind, n int, sh pgShape, model *testutil.MockLanguageModel) StreamTextOptions {
	o := StreamTextOptions{Model: model, Prompt: "test", OnError: func(context.Context, error) {}}
	if !k.noOutput {
		o.Output = k.out(n)
	}
	if sh.retryK > 0 {
		o.StreamRetries = intPtr(2)
		waits := &r112retryWaits{}
		o.Internal = &InternalOptions{retryWait: waits.wait, now: func() time.Time { return r112retryClock }}
	}
	if sh.steps == 2 {
		o.Tools = []types.Tool{r73streamEmptyTool}
		o.StopWhen = []StopCondition{StepCountIs(3)}
	}
	return o
}

// pgRead runs one reader over seq and returns what it saw: the values as
// JSON, the terminal error, and whether the loop was stopped by the reader.
func pgRead(seq func(context.Context) func(func(any, error) bool), rd pgReader, want int) (vals []string, err error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopAfter := rd.n
	if rd.mode == "all" || rd.mode == "late" || want <= rd.n {
		stopAfter = -1
	}
	seq(ctx)(func(v any, e error) bool {
		if e != nil {
			err = e
			return true
		}
		b, _ := json.Marshal(v)
		vals = append(vals, string(b))
		if stopAfter > 0 && len(vals) == stopAfter {
			if rd.mode == "break" {
				return false
			}
			cancel()
		}
		return true
	})
	return vals, err
}

// pgCase runs one case and returns its problems.
func pgCase(k pgKind, n int, sh pgShape, rd pgReader) (problems []string) {
	fail := func(f string, a ...any) { problems = append(problems, fmt.Sprintf(f, a...)) }
	model, want := pgBuildModel(k, n, sh)
	if k.noOutput {
		// Without an Output the normal path publishes the step text; the
		// expectation is the text kind's, which is what the script gives.
	}
	wantJSON := func(vs []string) string { return "[" + strings.Join(vs, ",") + "]" }
	expect := want
	if rd.mode == "break" || rd.mode == "cancel" {
		if len(want) > rd.n {
			expect = want[:rd.n]
		}
	}
	wantErr := rd.mode == "cancel" && len(want) > rd.n
	check := func(path string, got []string, err error) {
		if wantJSON(got) != wantJSON(expect) {
			fail("%s: sequence\n got  %s\n want %s", path, wantJSON(got), wantJSON(expect))
		}
		switch {
		case wantErr && !errors.Is(err, context.Canceled):
			fail("%s: terminal error %v, want context.Canceled", path, err)
		case !wantErr && err != nil:
			fail("%s: terminal error %v, want nil", path, err)
		}
	}
	base := runtime.NumGoroutine()

	// Normal path.
	r, err := StreamText(context.Background(), pgOptions(k, n, sh, model))
	if err != nil {
		return []string{err.Error()}
	}
	if rd.mode == "late" {
		_ = r.ConsumeStream()
	}
	got, rerr := pgRead(func(ctx context.Context) func(func(any, error) bool) { return r.AllPartialOutputs(ctx) }, rd, len(want))
	check("normal", got, rerr)
	if rd.mode == "break" && len(want) > rd.n {
		// Leaving the loop does not touch the result: another loop gets all.
		again, aerr := pgRead(func(ctx context.Context) func(func(any, error) bool) { return r.AllPartialOutputs(ctx) }, pgReader{mode: "all"}, len(want))
		if wantJSON(again) != wantJSON(want) || aerr != nil {
			fail("normal: second loop after a break = %s, %v; want %s", wantJSON(again), aerr, wantJSON(want))
		}
	}
	_ = r.Close()

	// Low-memory path.
	if rd.mode != "late" {
		model2, _ := pgBuildModel(k, n, sh)
		s, err := StreamTextLowMemory(context.Background(), pgOptions(k, n, sh, model2))
		if err != nil {
			return append(problems, err.Error())
		}
		if k.lowUnsupp {
			var unsupp int
			for _, e := range s.AllPartialOutputs(context.Background()) {
				if e != nil {
					unsupp++
				}
			}
			if unsupp != 1 {
				fail("low-memory without Output: %d errors, want 1 typed error", unsupp)
			}
			_ = s.r.Close()
		} else {
			lowGot, lerr := pgRead(func(ctx context.Context) func(func(any, error) bool) { return s.AllPartialOutputs(ctx) }, rd, len(want))
			check("low-memory", lowGot, lerr)
			if rd.mode != "all" && len(want) > rd.n {
				for _, e := range s.AllPartialOutputs(context.Background()) {
					if !errors.Is(e, ErrStreamAlreadyConsumed) {
						fail("low-memory: a second loop after leaving the first returned %v, want ErrStreamAlreadyConsumed", e)
					}
					break
				}
			}
			_ = s.r.Close()
		}
	}

	// No goroutine may stay blocked after Close.
	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > base && time.Now().Before(deadline) {
		runtime.Gosched()
		time.Sleep(time.Millisecond)
	}
	if g := runtime.NumGoroutine(); g > base {
		fail("goroutines after Close: %d, before the case: %d", g, base)
	}
	return problems
}

func TestAllPartialOutputsGenerated(t *testing.T) {
	counts := []int{0, 1, 2, 15, 16, 17, 33, 200}
	shapes := []pgShape{{name: "single"}, {name: "retry1", retryK: 1}, {name: "retry3", retryK: 3}, {name: "retry17", retryK: 17}, {name: "two-steps", steps: 2}}
	readers := []pgReader{
		{name: "all", mode: "all"}, {name: "break1", mode: "break", n: 1}, {name: "break20", mode: "break", n: 20},
		{name: "late", mode: "late"}, {name: "cancel1", mode: "cancel", n: 1}, {name: "cancel20", mode: "cancel", n: 20},
	}
	cases, failures := 0, 0
	for _, k := range pgKinds() {
		for _, n := range counts {
			for _, sh := range shapes {
				for _, rd := range readers {
					// The 200-delta streams cost O(n^2) parsing per case under
					// -race; they run with the shapes and readers that cover
					// the buffer pressure (full read, early stop deep in the
					// stream, late reader) to keep the test under 20 s.
					if n == 200 && !(sh.name == "single" || sh.name == "retry3" || sh.name == "two-steps") ||
						n == 200 && !(rd.name == "all" || rd.name == "break20" || rd.name == "late") {
						continue
					}
					name := fmt.Sprintf("%s/n=%d/%s/%s", k.name, n, sh.name, rd.name)
					cases++
					done := make(chan []string, 1)
					go func() { done <- pgCase(k, n, sh, rd) }()
					select {
					case problems := <-done:
						for _, p := range problems {
							failures++
							if failures <= 15 {
								t.Errorf("%s: %s", name, p)
							}
						}
					case <-time.After(10 * time.Second):
						buf := make([]byte, 1<<20)
						buf = buf[:runtime.Stack(buf, true)]
						t.Fatalf("%s: the case did not finish within 10s (hang); goroutines:\n%s", name, buf)
					}
				}
			}
		}
	}
	t.Logf("%d generated cases, %d problems", cases, failures)
}
