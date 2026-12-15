package middleware

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func core21RS(id string) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeReasoningStart, ID: id}
}

// core21Seq renders the block-level chunks (text and reasoning start/delta/end) as "type:id:text".
// Go idiom: the streamText wrapper parts of the TS snapshot (start, start-step, finish-step, finish)
// are not produced by the middleware and are not compared.
func core21Seq(out []*provider.StreamChunk) []string {
	var s []string
	for _, c := range out {
		switch c.Type {
		case provider.ChunkTypeTextStart, provider.ChunkTypeTextEnd, provider.ChunkTypeReasoningStart, provider.ChunkTypeReasoningEnd:
			s = append(s, fmt.Sprintf("%s:%s", c.Type, c.ID))
		case provider.ChunkTypeText:
			s = append(s, fmt.Sprintf("%s:%s:%s", c.Type, c.ID, c.Text))
		case provider.ChunkTypeReasoning:
			s = append(s, fmt.Sprintf("%s:%s:%s", c.Type, c.ID, c.Reasoning))
		}
	}
	return s
}

func core21ReasoningGen(t *testing.T, opts *ExtractReasoningOptions, parts ...types.ContentPart) *types.GenerateResult {
	t.Helper()
	return core21Gen(t, ExtractReasoningMiddleware(opts), core21GenResult(parts...))
}

// core21PerID returns the concatenated text, and the concatenated reasoning, of each block id in order of first appearance, joined.
func core21Joined(out []*provider.StreamChunk, ty provider.ChunkType) string {
	var order []string
	byID := map[string]*strings.Builder{}
	for _, c := range out {
		if c.Type != ty {
			continue
		}
		b := byID[c.ID]
		if b == nil {
			b = &strings.Builder{}
			byID[c.ID] = b
			order = append(order, c.ID)
		}
		if ty == provider.ChunkTypeReasoning {
			b.WriteString(c.Reasoning)
		} else {
			b.WriteString(c.Text)
		}
	}
	var sb strings.Builder
	for _, id := range order {
		sb.WriteString(byID[id].String())
	}
	return sb.String()
}

func core21Reasoning(t *testing.T, content []types.ContentPart) (reasoning string, has bool) {
	t.Helper()
	for _, p := range content {
		if r, ok := p.(types.ReasoningContent); ok {
			reasoning += r.Text
			has = true
		}
	}
	return
}

type core21Delim struct {
	name      string
	opts      *ExtractReasoningOptions
	input     string
	reasoning string
	hasReason bool
	text      string
}

func core21DelimCases() []core21Delim {
	gemma := &ReasoningDelimiters{Opening: "<|channel>thought\n", Closing: "<channel|>"}
	return []core21Delim{
		{"Gemma thought channel", &ExtractReasoningOptions{Delimiters: gemma}, "<|channel>thought\nChecking the sum.\nIt is four.<channel|>4", "Checking the sum.\nIt is four.", true, "4"},
		{"empty Gemma thought channel", &ExtractReasoningOptions{Delimiters: gemma}, "<|channel>thought\n<channel|>4", "", true, "4"},
		{"omitted opening delimiter", &ExtractReasoningOptions{Delimiters: gemma, StartWithReasoning: true}, "Checking the sum.<channel|>4", "Checking the sum.", true, "4"},
		{"literal regex metacharacters", &ExtractReasoningOptions{Delimiters: &ReasoningDelimiters{Opening: "[.*+?^${}()|\\]", Closing: "(end.*+?^${}|\\)"}},
			"[.*+?^${}()|\\]Checking the sum.(end.*+?^${}|\\)4", "Checking the sum.", true, "4"},
		{"multiple reasoning blocks and a custom separator", &ExtractReasoningOptions{Delimiters: gemma, Separator: " / "},
			"Before<|channel>thought\nFirst<channel|>Between<|channel>thought\nSecond<channel|>After", "First / Second", true, "Before / Between / After"},
		{"text without delimiters", &ExtractReasoningOptions{Delimiters: gemma}, "4", "", false, "4"},
		{"literal regex metacharacters in a string tag name", &ExtractReasoningOptions{TagName: "think|reason"},
			"<think|reason>Checking the sum.</think|reason>4", "Checking the sum.", true, "4"},
	}
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > custom delimiters > $name > extracts reasoning in generateText
func TestTSPortCore21ExtractReasoningDelimitersGenerate(t *testing.T) {
	for _, c := range core21DelimCases() {
		t.Run(c.name, func(t *testing.T) {
			out := core21ReasoningGen(t, c.opts, types.TextContent{Text: c.input})
			if out.Text != c.text {
				t.Fatalf("text = %q, want %q", out.Text, c.text)
			}
			r, has := core21Reasoning(t, out.Content)
			if r != c.reasoning || has != c.hasReason {
				t.Fatalf("reasoning = %q (present %v), want %q (present %v)", r, has, c.reasoning, c.hasReason)
			}
			if c.hasReason && c.reasoning == "" {
				// TS: result.reasoning toEqual [{type:'reasoning', text:''}]
				var rs []types.ContentPart
				for _, p := range out.Content {
					if _, ok := p.(types.ReasoningContent); ok {
						rs = append(rs, p)
					}
				}
				if !reflect.DeepEqual(rs, []types.ContentPart{types.ReasoningContent{Text: ""}}) {
					t.Fatalf("reasoning parts = %#v", rs)
				}
			}
		})
	}
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > custom delimiters > $name > extracts reasoning when every delimiter character is streamed separately
func TestTSPortCore21ExtractReasoningDelimitersStreamedPerChar(t *testing.T) {
	for _, c := range core21DelimCases() {
		t.Run(c.name, func(t *testing.T) {
			chunks := []provider.StreamChunk{core21TS("text-0")}
			for _, r := range c.input {
				chunks = append(chunks, core21TD("text-0", string(r)))
			}
			chunks = append(chunks, core21TE("text-0"), core21Finish())
			out := core21Drain(t, ExtractReasoningMiddleware(c.opts), chunks)
			if n := core21Count(out, provider.ChunkTypeError); n != 0 {
				t.Fatalf("error chunks = %d", n)
			}
			if got := core21Joined(out, provider.ChunkTypeText); got != c.text {
				t.Fatalf("text = %q, want %q", got, c.text)
			}
			if got := core21Joined(out, provider.ChunkTypeReasoning); got != c.reasoning {
				t.Fatalf("reasoning = %q, want %q", got, c.reasoning)
			}
			if c.hasReason {
				var starts, ends []string
				for _, ch := range out {
					switch ch.Type {
					case provider.ChunkTypeReasoningStart:
						starts = append(starts, ch.ID)
					case provider.ChunkTypeReasoningEnd:
						ends = append(ends, ch.ID)
					}
				}
				if len(starts) == 0 || !reflect.DeepEqual(starts, ends) {
					t.Fatalf("reasoning-start ids %v, reasoning-end ids %v", starts, ends)
				}
			}
		})
	}
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > custom delimiters > rejects empty delimiters: %j
func TestTSPortCore21ExtractReasoningRejectsEmptyDelimiters(t *testing.T) {
	for _, d := range []*ReasoningDelimiters{{Opening: "", Closing: "<channel|>"}, {Opening: "<|channel>thought\n", Closing: ""}} {
		t.Run(fmt.Sprintf("%q_%q", d.Opening, d.Closing), func(t *testing.T) {
			defer func() {
				r := recover()
				e, ok := r.(*providererrors.InvalidArgumentError)
				if !ok || !strings.Contains(e.Error(), "Reasoning delimiters must not be empty.") {
					t.Fatalf("recovered %v, want InvalidArgumentError containing the TS message", r)
				}
			}()
			ExtractReasoningMiddleware(&ExtractReasoningOptions{Delimiters: d})
			t.Fatal("no panic")
		})
	}
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > wrapGenerate > should extract $name from structured output text without losing other content
func TestTSPortCore21ExtractReasoningStructuredOutputText(t *testing.T) {
	gemma := &ReasoningDelimiters{Opening: "<|channel>thought\n", Closing: "<channel|>"}
	cases := []struct {
		name                 string
		opts                 *ExtractReasoningOptions
		input, text, reasons string
	}{
		{"reasoning tags", &ExtractReasoningOptions{TagName: "think"}, `<think>Checking</think>{"value":"final"}`, `{"value":"final"}`, "Checking"},
		{"an omitted custom opening delimiter", &ExtractReasoningOptions{Delimiters: gemma, StartWithReasoning: true}, `Checking<channel|>{"value":"final"}`, `{"value":"final"}`, "Checking"},
		{"multiple reasoning blocks with a custom separator", &ExtractReasoningOptions{TagName: "think", Separator: " "}, `{<think>First</think>"value":"final"<think>Second</think>}`, `{ "value":"final" }`, "First Second"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := c.input
			res := core21GenResult(types.TextContent{Text: `{"value":"draft"}`}, types.TextContent{Text: in})
			res.StructuredOutputText = &in
			out := core21Gen(t, ExtractReasoningMiddleware(c.opts), res)
			// Go idiom: no Output.json parse here; the TS result.output {value:'final'} is checked as the
			// structured output text with the reasoning removed.
			wantStructured := c.text
			if out.StructuredOutputText == nil || *out.StructuredOutputText != wantStructured {
				t.Fatalf("StructuredOutputText = %v, want %q", out.StructuredOutputText, wantStructured)
			}
			if out.Text != `{"value":"draft"}`+c.text {
				t.Fatalf("text = %q", out.Text)
			}
			want := []types.ContentPart{types.TextContent{Text: `{"value":"draft"}`}, types.ReasoningContent{Text: c.reasons}, types.TextContent{Text: c.text}}
			if !reflect.DeepEqual(out.Content, want) {
				t.Fatalf("content = %#v, want %#v", out.Content, want)
			}
		})
	}
}

func core21ThinkContent(t *testing.T, opts *ExtractReasoningOptions, in string, want []types.ContentPart) {
	t.Helper()
	out := core21ReasoningGen(t, opts, types.TextContent{Text: in})
	if !reflect.DeepEqual(out.Content, want) {
		t.Fatalf("content = %#v, want %#v", out.Content, want)
	}
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > wrapGenerate > should extract reasoning from <think> tags
func TestTSPortCore21ExtractReasoningGenerateThink(t *testing.T) {
	core21ThinkContent(t, &ExtractReasoningOptions{TagName: "think"}, "<think>analyzing the request</think>Here is the response",
		[]types.ContentPart{types.ReasoningContent{Text: "analyzing the request"}, types.TextContent{Text: "Here is the response"}})
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > wrapGenerate > should extract reasoning from <think> tags when there is no text
func TestTSPortCore21ExtractReasoningGenerateNoText(t *testing.T) {
	core21ThinkContent(t, &ExtractReasoningOptions{TagName: "think"}, "<think>analyzing the request\n</think>",
		[]types.ContentPart{types.ReasoningContent{Text: "analyzing the request\n"}, types.TextContent{Text: ""}})
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > wrapGenerate > should extract reasoning from multiple <think> tags
func TestTSPortCore21ExtractReasoningGenerateMultiple(t *testing.T) {
	core21ThinkContent(t, &ExtractReasoningOptions{TagName: "think"},
		"<think>analyzing the request</think>Here is the response<think>thinking about the response</think>more",
		[]types.ContentPart{types.ReasoningContent{Text: "analyzing the request\nthinking about the response"}, types.TextContent{Text: "Here is the response\nmore"}})
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > wrapGenerate > should prepend <think> tag IFF startWithReasoning is true
func TestTSPortCore21ExtractReasoningGeneratePrependIFF(t *testing.T) {
	in := "analyzing the request</think>Here is the response"
	core21ThinkContent(t, &ExtractReasoningOptions{TagName: "think", StartWithReasoning: true}, in,
		[]types.ContentPart{types.ReasoningContent{Text: "analyzing the request"}, types.TextContent{Text: "Here is the response"}})
	core21ThinkContent(t, &ExtractReasoningOptions{TagName: "think"}, in,
		[]types.ContentPart{types.TextContent{Text: "analyzing the request</think>Here is the response"}})
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > wrapGenerate > should preserve reasoning property even when rest contains other properties
func TestTSPortCore21ExtractReasoningGeneratePreserveReasoningProperty(t *testing.T) {
	// The TS input also carries `reasoning: undefined` as a stray result property; Go's result has no
	// such free-form property, so that input detail is not reproduced. Expected content is verbatim.
	core21ThinkContent(t, &ExtractReasoningOptions{TagName: "think"}, "<think>analyzing the request</think>Here is the response",
		[]types.ContentPart{types.ReasoningContent{Text: "analyzing the request"}, types.TextContent{Text: "Here is the response"}})
}

func core21ThinkStream(t *testing.T, opts *ExtractReasoningOptions, chunks []provider.StreamChunk) []string {
	t.Helper()
	return core21Seq(core21Drain(t, ExtractReasoningMiddleware(opts), chunks))
}

func core21Check(t *testing.T, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sequence\n got  %q\n want %q", got, want)
	}
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > wrapStream > should extract reasoning from split <think> tags
func TestTSPortCore21ExtractReasoningStreamSplitTags(t *testing.T) {
	chunks := core21Fenced("1", "<think>", "ana", "lyzing the request", "</think>", "Here", " is the response")
	core21Check(t, core21ThinkStream(t, &ExtractReasoningOptions{TagName: "think"}, chunks), []string{
		"reasoning-start:reasoning-0", "reasoning:reasoning-0:ana", "reasoning:reasoning-0:lyzing the request", "reasoning-end:reasoning-0",
		"text-start:1", "text:1:Here", "text:1: is the response", "text-end:1",
	})
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > wrapStream > should extract reasoning from single chunk with multiple <think> tags
func TestTSPortCore21ExtractReasoningStreamSingleChunkMultiple(t *testing.T) {
	chunks := core21Fenced("1", "<think>analyzing the request</think>Here is the response<think>thinking about the response</think>more")
	core21Check(t, core21ThinkStream(t, &ExtractReasoningOptions{TagName: "think"}, chunks), []string{
		"reasoning-start:reasoning-0", "reasoning:reasoning-0:analyzing the request", "reasoning-end:reasoning-0",
		"text-start:1", "text:1:Here is the response",
		"reasoning-start:reasoning-1", "reasoning:reasoning-1:\nthinking about the response", "reasoning-end:reasoning-1",
		"text:1:\nmore", "text-end:1",
	})
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > wrapStream > should extract reasoning from <think> when there is no text
func TestTSPortCore21ExtractReasoningStreamNoText(t *testing.T) {
	chunks := core21Fenced("1", "<think>", "ana", "lyzing the request\n", "</think>")
	core21Check(t, core21ThinkStream(t, &ExtractReasoningOptions{TagName: "think"}, chunks), []string{
		"reasoning-start:reasoning-0", "reasoning:reasoning-0:ana", "reasoning:reasoning-0:lyzing the request\n", "reasoning-end:reasoning-0",
		"text-start:1", "text-end:1",
	})
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > wrapStream > should prepend <think> tag if startWithReasoning is true
func TestTSPortCore21ExtractReasoningStreamStartWithReasoning(t *testing.T) {
	chunks := core21Fenced("1", "ana", "lyzing the request\n", "</think>", "this is the response")
	core21Check(t, core21ThinkStream(t, &ExtractReasoningOptions{TagName: "think", StartWithReasoning: true}, chunks), []string{
		"reasoning-start:reasoning-0", "reasoning:reasoning-0:ana", "reasoning:reasoning-0:lyzing the request\n", "reasoning-end:reasoning-0",
		"text-start:1", "text:1:this is the response", "text-end:1",
	})
	core21Check(t, core21ThinkStream(t, &ExtractReasoningOptions{TagName: "think"}, chunks), []string{
		"text-start:1", "text:1:ana", "text:1:lyzing the request\n", "text:1:</think>", "text:1:this is the response", "text-end:1",
	})
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > wrapStream > should keep original text when <think> tag is not present
func TestTSPortCore21ExtractReasoningStreamNoThink(t *testing.T) {
	chunks := []provider.StreamChunk{core21TS("1"), core21TD("1", "this is the response"), core21TE("1"), core21Finish()}
	core21Check(t, core21ThinkStream(t, &ExtractReasoningOptions{TagName: "think"}, chunks), []string{
		"text-start:1", "text:1:this is the response", "text-end:1",
	})
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > wrapStream > should preserve a partial tag in $location when the text part ends
func TestTSPortCore21ExtractReasoningStreamPartialTagAtEnd(t *testing.T) {
	cases := []struct {
		location, delta, text, reasoning string
		hasReasoning                     bool
	}{
		{"text", "Use the <th", "Use the <th", "", false},
		{"reasoning", "<think>a </th", "", "a </th", true},
	}
	for _, c := range cases {
		t.Run(c.location, func(t *testing.T) {
			out := core21Drain(t, ExtractReasoningMiddleware(&ExtractReasoningOptions{TagName: "think"}),
				[]provider.StreamChunk{core21TS("1"), core21TD("1", c.delta), core21TE("1"), core21Finish()})
			if got := core21Joined(out, provider.ChunkTypeText); got != c.text {
				t.Fatalf("text = %q, want %q", got, c.text)
			}
			if got := core21Joined(out, provider.ChunkTypeReasoning); got != c.reasoning {
				t.Fatalf("reasoning = %q, want %q", got, c.reasoning)
			}
			if (core21Count(out, provider.ChunkTypeReasoning) > 0) != c.hasReasoning {
				t.Fatalf("reasoning chunks = %d, want present=%v (TS undefined reasoningText)", core21Count(out, provider.ChunkTypeReasoning), c.hasReasoning)
			}
		})
	}
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > wrapStream > should preserve overlapping text parts
func TestTSPortCore21ExtractReasoningStreamOverlappingText(t *testing.T) {
	chunks := []provider.StreamChunk{
		core21TS("a"), core21TS("b"), core21TD("a", "Alpha."), core21TD("b", "Beta."), core21TE("a"), core21TE("b"), core21Finish(),
	}
	out := core21Drain(t, ExtractReasoningMiddleware(&ExtractReasoningOptions{TagName: "think"}), chunks)
	if n := core21Count(out, provider.ChunkTypeError); n != 0 {
		t.Fatalf("error chunks = %d", n)
	}
	if got := core21Joined(out, provider.ChunkTypeText); got != "Alpha.Beta." {
		t.Fatalf("text = %q, want %q", got, "Alpha.Beta.")
	}
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > wrapStream > should preserve reasoning from overlapping text parts
func TestTSPortCore21ExtractReasoningStreamOverlappingReasoning(t *testing.T) {
	chunks := []provider.StreamChunk{
		core21TS("a"), core21TS("b"),
		core21TD("a", "<think>A"), core21TD("b", "<think>B"), core21TD("a", "1</think>Alpha."), core21TD("b", "2</think>Beta."),
		core21TE("a"), core21TE("b"), core21Finish(),
	}
	out := core21Drain(t, ExtractReasoningMiddleware(&ExtractReasoningOptions{TagName: "think"}), chunks)
	if n := core21Count(out, provider.ChunkTypeError); n != 0 {
		t.Fatalf("error chunks = %d", n)
	}
	if got := core21Joined(out, provider.ChunkTypeReasoning); got != "A1B2" {
		t.Fatalf("reasoning = %q, want A1B2", got)
	}
	if got := core21Joined(out, provider.ChunkTypeText); got != "Alpha.Beta." {
		t.Fatalf("text = %q, want %q", got, "Alpha.Beta.")
	}
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > wrapStream > should handle empty <think></think> tags without crashing
func TestTSPortCore21ExtractReasoningStreamEmptyThink(t *testing.T) {
	out := core21Drain(t, ExtractReasoningMiddleware(&ExtractReasoningOptions{TagName: "think"}),
		core21Fenced("1", "<think></think>", " This is the answer."))
	start, end := -1, -1
	for i, c := range out {
		if c.Type == provider.ChunkTypeReasoningStart && c.ID == "reasoning-0" && start < 0 {
			start = i
		}
		if c.Type == provider.ChunkTypeReasoningEnd && c.ID == "reasoning-0" && end < 0 {
			end = i
		}
	}
	if start < 0 || end < 0 || end <= start {
		t.Fatalf("reasoning-start index %d, reasoning-end index %d", start, end)
	}
}
