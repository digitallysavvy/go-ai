package middleware

import (
	"context"
	"fmt"
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Round 116 sweep-lifecycle3 (P2): every func-typed exported field of the
// middleware option structs made to panic (cbcell). All middleware hooks run
// synchronously on the caller's goroutine, so the contract is: the panic
// reaches the caller (who can recover it) or becomes the call's error; the
// process survives and nothing blocks.

func r116sl3mCatch(fn func() string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fmt.Sprint("recovered in the caller: ", r)
		}
	}()
	return fn()
}

func r116sl3mTextStreamChunks() []provider.StreamChunk {
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeText, ID: "1", Text: "```json\n{\"a\":1}\n```"},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
	}
}

func r116sl3mLM(mw *LanguageModelMiddleware) string {
	model := &testutil.MockLanguageModel{
		ProviderName: "p", ModelName: "m",
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream(r116sl3mTextStreamChunks()), nil
		},
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{Text: "```json\n{}\n```", FinishReason: types.FinishReasonStop}, nil
		},
	}
	w := WrapLanguageModel(model, []*LanguageModelMiddleware{mw}, nil, nil)
	opts := &provider.GenerateOptions{Tools: []types.Tool{{Name: "t", Description: "d", InputExamples: []types.ToolInputExample{{Input: map[string]interface{}{"a": 1}}}}}}
	var out string
	step := func(name string, fn func() error) {
		if r := r116sl3mCatch(func() string {
			if err := fn(); err != nil {
				return "error: " + err.Error()
			}
			return "ok"
		}); r != "ok" {
			out += name + ": " + r + "; "
		}
	}
	step("generate", func() error { _, err := w.DoGenerate(context.Background(), opts); return err })
	step("stream", func() error {
		s, err := w.DoStream(context.Background(), opts)
		if err != nil {
			return err
		}
		defer func() { _ = s.Close() }()
		for {
			if _, err := s.Next(); err != nil {
				if err == io.EOF {
					return nil
				}
				return err
			}
		}
	})
	step("identity", func() error {
		_ = w.Provider()
		_ = w.ModelID()
		_ = w.SupportsTools()
		if u, ok := w.(interface{ SupportedURLs() map[string][]string }); ok {
			_ = u.SupportedURLs()
		}
		return nil
	})
	return "returned: " + out
}

func r116sl3mEmbed(mw *EmbeddingModelMiddleware) string {
	model := &testutil.MockEmbeddingModel{ProviderName: "p", ModelName: "m", MaxBatchSize: 2}
	w := WrapEmbeddingModel(model, []*EmbeddingModelMiddleware{mw}, nil, nil)
	var out string
	step := func(name string, fn func() error) {
		if r := r116sl3mCatch(func() string {
			if err := fn(); err != nil {
				return "error: " + err.Error()
			}
			return "ok"
		}); r != "ok" {
			out += name + ": " + r + "; "
		}
	}
	step("embed", func() error { _, err := w.DoEmbed(context.Background(), "x", nil); return err })
	step("embedMany", func() error { _, err := w.DoEmbedMany(context.Background(), []string{"x", "y"}, nil); return err })
	step("identity", func() error {
		_ = w.Provider()
		_ = w.ModelID()
		_ = w.MaxEmbeddingsPerCall()
		_ = w.SupportsParallelCalls()
		return nil
	})
	return "returned: " + out
}

func r116sl3mImage(mw *ImageModelMiddleware) string {
	model := &testutil.MockImageModel{ProviderName: "p", ModelName: "m", MaxImages: 2}
	w := WrapImageModel(model, []*ImageModelMiddleware{mw}, nil, nil)
	var out string
	step := func(name string, fn func() error) {
		if r := r116sl3mCatch(func() string {
			if err := fn(); err != nil {
				return "error: " + err.Error()
			}
			return "ok"
		}); r != "ok" {
			out += name + ": " + r + "; "
		}
	}
	step("generate", func() error {
		_, err := w.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "x"})
		return err
	})
	step("identity", func() error {
		_ = w.Provider()
		_ = w.ModelID()
		if c, ok := w.(interface{ MaxImagesPerCall() int }); ok {
			_ = c.MaxImagesPerCall()
		}
		if c, ok := w.(interface{ SupportsFileInputs() *bool }); ok {
			_ = c.SupportsFileInputs()
		}
		if c, ok := w.(interface{ SupportsMaskInputs() *bool }); ok {
			_ = c.SupportsMaskInputs()
		}
		return nil
	})
	return "returned: " + out
}

var r116sl3mTable = cbcell.Table{
	"LanguageModelMiddleware": {Zero: LanguageModelMiddleware{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var mw LanguageModelMiddleware
		plug(&mw)
		return r116sl3mLM(&mw)
	}},
	"EmbeddingModelMiddleware": {Zero: EmbeddingModelMiddleware{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var mw EmbeddingModelMiddleware
		plug(&mw)
		return r116sl3mEmbed(&mw)
	}},
	"ImageModelMiddleware": {Zero: ImageModelMiddleware{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var mw ImageModelMiddleware
		plug(&mw)
		return r116sl3mImage(&mw)
	}},
	"ExtractJSONOptions": {Zero: ExtractJSONOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var o ExtractJSONOptions
		plug(&o)
		return r116sl3mLM(ExtractJSONMiddleware(&o))
	}},
	"AddToolInputExamplesOptions": {Zero: AddToolInputExamplesOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var o AddToolInputExamplesOptions
		plug(&o)
		return r116sl3mLM(AddToolInputExamplesMiddleware(&o))
	}},
}

func TestR116SweepLifecycle3P2MiddlewareCallbackCellChild(t *testing.T) {
	cbcell.Child(t, r116sl3mTable)
}

func TestR116SweepLifecycle3P2MiddlewareCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116sl3mTable, "TestR116SweepLifecycle3P2MiddlewareCallbackCellChild")
}

func TestR116SweepLifecycle3P2MiddlewareCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116sl3mTable, map[string]string{})
}
