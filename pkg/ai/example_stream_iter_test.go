package ai_test

import (
	"context"
	"fmt"
	"io"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// iterExModel streams the given text deltas. In a real program you would use
// a provider model.
func iterExModel(deltas ...string) *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			chunks := []provider.StreamChunk{{Type: provider.ChunkTypeTextStart, ID: "t"}}
			for _, d := range deltas {
				chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeText, ID: "t", Text: d})
			}
			chunks = append(chunks,
				provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "t"},
				provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, Usage: &types.Usage{}},
			)
			return testutil.NewMockTextStream(chunks), nil
		},
	}
}

func ExampleStreamChunks() {
	// Any provider.TextStream works, here a mock one.
	stream := testutil.NewMockTextStream([]provider.StreamChunk{
		{Type: provider.ChunkTypeText, Text: "Hello"},
		{Type: provider.ChunkTypeText, Text: " world"},
	})
	for chunk, err := range ai.StreamChunks(stream) {
		if err != nil {
			fmt.Println("error:", err)
			return
		}
		fmt.Printf("%s %q\n", chunk.Type, chunk.Text)
	}
	// The stream was closed when the loop ended.
	_, err := stream.Next()
	fmt.Println(err == io.EOF)
	// Output:
	// text "Hello"
	// text " world"
	// true
}

func ExampleStreamTextDeltas() {
	stream := testutil.NewMockTextStream([]provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "t"},
		{Type: provider.ChunkTypeText, ID: "t", Text: "Hello"},
		{Type: provider.ChunkTypeText, ID: "t", Text: ", world"},
		{Type: provider.ChunkTypeTextEnd, ID: "t"},
	})
	for text, err := range ai.StreamTextDeltas(stream) {
		if err != nil {
			fmt.Println("error:", err)
			return
		}
		fmt.Print(text)
	}
	fmt.Println()
	// Output: Hello, world
}

func ExampleStreamTextResult_AllChunks() {
	ctx := context.Background()
	result, err := ai.StreamText(ctx, ai.StreamTextOptions{Model: iterExModel("Hi"), Prompt: "Say hi"})
	if err != nil {
		panic(err)
	}
	defer func() { _ = result.Close() }()

	for chunk, err := range result.AllChunks(ctx) {
		if err != nil {
			fmt.Println("error:", err)
			return
		}
		if chunk.Type == provider.ChunkTypeFinish {
			fmt.Println("finished:", chunk.FinishReason)
		}
	}
	// Output: finished: stop
}

func ExampleStreamTextResult_TextDeltas() {
	ctx := context.Background()
	result, err := ai.StreamText(ctx, ai.StreamTextOptions{Model: iterExModel("Hello", ", ", "world"), Prompt: "Greet"})
	if err != nil {
		panic(err)
	}
	defer func() { _ = result.Close() }()

	for text, err := range result.TextDeltas(ctx) {
		if err != nil {
			fmt.Println("error:", err)
			return
		}
		fmt.Print(text)
	}
	fmt.Println()
	// Output: Hello, world
}

func ExampleStreamTextSingleConsumerResult_AllChunks() {
	ctx := context.Background()
	result, err := ai.StreamTextLowMemory(ctx, ai.StreamTextOptions{Model: iterExModel("Hi"), Prompt: "Say hi"})
	if err != nil {
		panic(err)
	}
	defer func() { _ = result.Close() }()

	n := 0
	for _, err := range result.AllChunks(ctx) {
		if err != nil {
			fmt.Println("error:", err)
			return
		}
		n++
	}
	fmt.Println(n > 0)

	// A single-consumer result has one consumer: a second range is refused.
	for _, err := range result.AllChunks(ctx) {
		fmt.Println(err)
	}
	// Output:
	// true
	// AI_StreamAlreadyConsumedError: This result supports one stream consumer. Choose one stream projection or response helper.
}

func ExampleStreamTextSingleConsumerResult_TextDeltas() {
	ctx := context.Background()
	result, err := ai.StreamTextLowMemory(ctx, ai.StreamTextOptions{Model: iterExModel("a", "b", "c"), Prompt: "Spell"})
	if err != nil {
		panic(err)
	}
	defer func() { _ = result.Close() }()

	for text, err := range result.TextDeltas(ctx) {
		if err != nil {
			fmt.Println("error:", err)
			return
		}
		fmt.Print(text)
	}
	fmt.Println()
	// Output: abc
}

func iterExArrayModel() *testutil.MockLanguageModel {
	return iterExModel(`{"elements":[`, `"red",`, `"green",`, `"blue"]}`)
}

var iterExElementSchema = schema.NewSimpleJSONSchema(map[string]interface{}{"type": "string"})

func ExampleAllElements() {
	ctx := context.Background()
	result, err := ai.StreamText(ctx, ai.StreamTextOptions{Model: iterExArrayModel(), Prompt: "Three colors"})
	if err != nil {
		panic(err)
	}
	defer func() { _ = result.Close() }()

	opts := ai.ElementStreamOptions[string]{ElementSchema: iterExElementSchema}
	for elem, err := range ai.AllElements(ctx, result, opts) {
		if err != nil {
			fmt.Println("error:", err)
			return
		}
		fmt.Println(elem.Index, elem.Element)
	}
	// Output:
	// 0 red
	// 1 green
	// 2 blue
}

func ExampleAllElementsWithOutput() {
	ctx := context.Background()
	output := ai.ArrayOutput[string](ai.ArrayOutputOptions[string]{ElementSchema: iterExElementSchema})
	result, err := ai.StreamText(ctx, ai.StreamTextOptions{Model: iterExArrayModel(), Prompt: "Three colors", Output: output})
	if err != nil {
		panic(err)
	}
	defer func() { _ = result.Close() }()

	for elem, err := range ai.AllElementsWithOutput(ctx, result, output) {
		if err != nil {
			fmt.Println("error:", err)
			return
		}
		fmt.Println(elem.Index, elem.Element)
	}
	// Output:
	// 0 red
	// 1 green
	// 2 blue
}

func ExampleAllElementsSingleConsumer() {
	ctx := context.Background()
	result, err := ai.StreamTextLowMemory(ctx, ai.StreamTextOptions{Model: iterExArrayModel(), Prompt: "Three colors"})
	if err != nil {
		panic(err)
	}
	defer func() { _ = result.Close() }()

	opts := ai.ElementStreamOptions[string]{ElementSchema: iterExElementSchema}
	for elem, err := range ai.AllElementsSingleConsumer(ctx, result, opts) {
		if err != nil {
			fmt.Println("error:", err)
			return
		}
		fmt.Println(elem.Index, elem.Element)
	}
	// Output:
	// 0 red
	// 1 green
	// 2 blue
}
