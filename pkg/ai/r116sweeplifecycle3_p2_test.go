package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Round 116 sweep-lifecycle3 (P2): the func-typed exported fields of the pkg/ai
// option structs that the sweep-lifecycle2a reflection matrix
// (TestR116SweepLifecycle2aCallbackPanic: StreamTextOptions, GenerateTextOptions,
// StreamObjectOptions, GenerateObjectOptions, UIMessageStreamOptions,
// UIMessageStreamResultOptions) does not cover, made to panic (cbcell). The
// cell passes when the process survives and the entry point returned,
// reported an error, or let the caller recover the panic; a hang fails.

func r116sl3Catch(fn func() string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = "recovered in the caller"
		}
	}()
	return fn()
}

// r116sl3Drain reads a channel to its close, failing on a stall.
func r116sl3DrainDone[T any](ch <-chan T) string {
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return "closed"
			}
		case <-time.After(10 * time.Second):
			return "STALLED"
		}
	}
}

func r116sl3Tool() types.Tool {
	return types.Tool{
		Name: "t", Description: "d",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "number"}}},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		},
	}
}

func r116sl3TextModel(text string) *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{Text: text, FinishReason: types.FinishReasonStop}, nil
		},
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeText, Text: text},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			}), nil
		},
	}
}

// r116sl3ToolModel calls the tool "name" in step 1 and ends in step 2.
func r116sl3ToolModel(name string) *testutil.MockLanguageModel {
	return r116sl3ToolModelArgs(name, map[string]interface{}{"a": 1})
}

func r116sl3ToolModelArgs(name string, args map[string]interface{}) *testutil.MockLanguageModel {
	step := 0
	call := func() *types.ToolCall {
		return &types.ToolCall{ID: "c1", ToolName: name, Arguments: args}
	}
	return &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			step++
			if step == 1 {
				return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{*call()}}, nil
			}
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
		},
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			step++
			if step == 1 {
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeToolInputStart, ToolCall: call()},
					{Type: provider.ChunkTypeToolCall, ToolCall: call()},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
				}), nil
			}
			return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "done"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}), nil
		},
	}
}

func r116sl3Step(out *[]string, name string, fn func() error) {
	if r := r116sl3Catch(func() string {
		if err := fn(); err != nil {
			return "error: " + err.Error()
		}
		return "ok"
	}); strings.HasPrefix(r, "recovered") {
		*out = append(*out, name+": "+r)
	} else if r == "STALLED" {
		*out = append(*out, name+": STALLED")
	}
}

func r116sl3Result(out []string) string { return "returned; " + strings.Join(out, "; ") }

// ---- fake models for the typed entry points ----

type r116sl3Decision struct{}

func (r116sl3Decision) SpecificationVersion() string     { return "v4" }
func (r116sl3Decision) Provider() string                 { return "p" }
func (r116sl3Decision) ModelID() string                  { return "m" }
func (r116sl3Decision) SupportedQuestionTypes() []string { return []string{"boolean"} }
func (r116sl3Decision) DoDecide(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error) {
	p := 0.9
	return &provider.DecisionResult{Answers: map[string]provider.DecisionAnswer{"q": {Type: "boolean", Probability: &p}}}, nil
}

type r116sl3Video struct{ poll bool }

func (r116sl3Video) SpecificationVersion() string { return "v4" }
func (r116sl3Video) Provider() string             { return "p" }
func (r116sl3Video) ModelID() string              { return "m" }
func (r116sl3Video) MaxVideosPerCall() *int       { return nil }
func (r116sl3Video) DoGenerate(context.Context, *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
	return &provider.VideoModelV3Response{Videos: []provider.VideoModelV3VideoData{{Type: provider.VideoDataTypeURL, URL: "https://example.invalid/v.mp4", MediaType: "video/mp4"}}}, nil
}
func (v r116sl3Video) DoStart(context.Context, *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
	return &provider.VideoModelV3OperationStartResult{Operation: []byte(`"op"`)}, nil
}

func (v r116sl3Video) HandleWebhookOption(ctx context.Context, f provider.VideoWebhookFactory) (string, provider.VideoWebhookReceived, error) {
	return f(ctx)
}

var r116sl3VideoStatus int

func (v r116sl3Video) DoStatus(context.Context, *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
	r116sl3VideoStatus++
	if r116sl3VideoStatus == 1 {
		return &provider.VideoModelV3OperationStatusResult{Status: provider.VideoOperationStatusPending}, nil
	}
	return &provider.VideoModelV3OperationStatusResult{Status: provider.VideoOperationStatusCompleted,
		Videos: []provider.VideoModelV3VideoData{{Type: provider.VideoDataTypeURL, URL: "https://example.invalid/v.mp4", MediaType: "video/mp4"}}}, nil
}

type r116sl3SpeechModel struct{}

func (r116sl3SpeechModel) SpecificationVersion() string { return "v4" }
func (r116sl3SpeechModel) Provider() string             { return "p" }
func (r116sl3SpeechModel) ModelID() string              { return "m" }
func (r116sl3SpeechModel) DoGenerate(context.Context, *provider.SpeechGenerateOptions) (*types.SpeechResult, error) {
	return nil, errors.New("not implemented")
}
func (r116sl3SpeechModel) DoStreamSpeech(context.Context, *provider.SpeechStreamOptions) (*provider.SpeechStreamResult, error) {
	return &provider.SpeechStreamResult{Stream: &r116sl3SpeechStream{parts: []provider.SpeechStreamPart{
		{Type: provider.SpeechStreamPartTypeError, Err: errors.New("provider error part")},
		{Type: provider.SpeechStreamPartTypeAudio, Audio: []byte{1, 2}},
		{Type: provider.SpeechStreamPartTypeFinish},
	}}}, nil
}

type r116sl3SpeechStream struct {
	parts []provider.SpeechStreamPart
	i     int
}

func (s *r116sl3SpeechStream) Next() (*provider.SpeechStreamPart, error) {
	if s.i >= len(s.parts) {
		return nil, io.EOF
	}
	p := s.parts[s.i]
	s.i++
	return &p, nil
}
func (s *r116sl3SpeechStream) Err() error   { return nil }
func (s *r116sl3SpeechStream) Close() error { return nil }

// r116sl3NoDownload leaves every URL as it is (a nil result), so no cell reaches the network.
func r116sl3NoDownload(_ context.Context, reqs []DownloadRequest) ([]*DownloadResult, error) {
	return make([]*DownloadResult, len(reqs)), nil
}

func r116sl3URLState() []provider.DecisionStatePart {
	return []provider.DecisionStatePart{
		{Type: "text", Text: "state"},
		{Type: "file", File: &types.FileContent{MediaType: "image/png", FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.invalid/a.png"}}},
	}
}

// ---- the table ----

var r116sl3Table = cbcell.Table{
	"ConvertToModelMessagesOptions": {Zero: ConvertToModelMessagesOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var o ConvertToModelMessagesOptions
		plug(&o)
		var out []string
		r116sl3Step(&out, "convert", func() error {
			_, err := ConvertToModelMessages(context.Background(), []UIMessage{{ID: "1", Role: "user", Parts: []UIMessagePart{
				TextUIPart{Text: "hi"}, DataUIPart{Type: "data-x", Data: map[string]interface{}{"k": 1}},
			}}}, o)
			return err
		})
		return r116sl3Result(out)
	}},
	"DecideOptions": {Zero: DecideOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		o := DecideOptions{Model: r116sl3Decision{}, State: r116sl3URLState(), Questions: map[string]provider.DecisionQuestion{"q": {Type: "boolean", Instructions: "ok?"}}}
		o.ExperimentalDownload = r116sl3NoDownload
		plug(&o)
		var out []string
		r116sl3Step(&out, "decide", func() error { _, err := ExperimentalDecide(context.Background(), o); return err })
		return r116sl3Result(out)
	}},
	"ExtractOptions": {Zero: ExtractOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		o := ExtractOptions{State: r116sl3URLState(), Fields: map[string]provider.ExtractionField{"name": {Type: "text"}},
			Model: &testutil.MockExtractionModel{DoExtractFunc: func(context.Context, provider.ExtractionCallOptions) (*provider.ExtractionResult, error) {
				return &provider.ExtractionResult{Answers: map[string]provider.ExtractionAnswer{"name": {Type: "text", Value: "x"}}}, nil
			}}}
		o.ExperimentalDownload = r116sl3NoDownload
		plug(&o)
		var out []string
		r116sl3Step(&out, "extract", func() error { _, err := ExperimentalExtract(context.Background(), o); return err })
		return r116sl3Result(out)
	}},
	"EmbedOptions": {Zero: EmbedOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		o := EmbedOptions{Model: &testutil.MockEmbeddingModel{}, Input: "x"}
		plug(&o)
		var out []string
		r116sl3Step(&out, "embed", func() error { _, err := Embed(context.Background(), o); return err })
		return r116sl3Result(out)
	}},
	"EmbedManyOptions": {Zero: EmbedManyOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		o := EmbedManyOptions{Model: &testutil.MockEmbeddingModel{}, Inputs: []string{"x", "y"}}
		plug(&o)
		var out []string
		r116sl3Step(&out, "embedMany", func() error { _, err := EmbedMany(context.Background(), o); return err })
		return r116sl3Result(out)
	}},
	"RerankOptions": {Zero: RerankOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		o := RerankOptions{Model: &testutil.MockRerankingModel{}, Documents: []string{"a", "b"}, Query: "q"}
		plug(&o)
		var out []string
		r116sl3Step(&out, "rerank", func() error { _, err := Rerank(context.Background(), o); return err })
		return r116sl3Result(out)
	}},
	"GenerateVideoOptions": {Zero: GenerateVideoOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		o := GenerateVideoOptions{Model: r116sl3Video{}, Prompt: VideoPrompt{Text: "x"}}
		plug(&o)
		var out []string
		r116sl3Step(&out, "generateVideo", func() error { _, err := GenerateVideo(context.Background(), o); return err })
		return r116sl3Result(out)
	}},
	"VideoPollOptions": {Zero: VideoPollOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var poll VideoPollOptions
		plug(&poll)
		r116sl3VideoStatus = 0
		ms := 1
		poll.IntervalMs = &ms
		o := GenerateVideoOptions{Model: r116sl3Video{poll: true}, Prompt: VideoPrompt{Text: "x"}, Poll: &poll,
			Download: func(context.Context, string) ([]byte, error) { return []byte("v"), nil }}
		var out []string
		r116sl3Step(&out, "generateVideo", func() error { _, err := GenerateVideo(context.Background(), o); return err })
		return r116sl3Result(out)
	}},
	"TranscribeOptions": {Zero: TranscribeOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		o := TranscribeOptions{Model: &testutil.MockTranscriptionModel{}, AudioURL: "https://example.invalid/a.wav"}
		plug(&o)
		var out []string
		r116sl3Step(&out, "transcribe", func() error { _, err := Transcribe(context.Background(), o); return err })
		return r116sl3Result(out)
	}},
	"StreamSpeechOptions": {Zero: StreamSpeechOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		o := StreamSpeechOptions{Model: r116sl3SpeechModel{}, Text: "hi"}
		plug(&o)
		var out []string
		r116sl3Step(&out, "streamSpeech", func() error {
			res, err := ExperimentalStreamSpeech(context.Background(), o)
			if err != nil {
				return err
			}
			fs, err := res.FullStream()
			if err != nil {
				return err
			}
			for {
				if _, err := fs.Next(); err != nil {
					return nil
				}
			}
		})
		return r116sl3Result(out)
	}},
	"PruneOptions": {Zero: PruneOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		o := PruneOptions{MaxTokens: 1}
		plug(&o)
		var out []string
		r116sl3Step(&out, "prune", func() error {
			_, err := PruneMessages(context.Background(), []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hello"}}}}, o)
			return err
		})
		return r116sl3Result(out)
	}},
	"RepairOptions": {Zero: RepairOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		o := RepairOptions{MaxAttempts: 1}
		plug(&o)
		var out []string
		r116sl3Step(&out, "repair", func() error {
			_, err := RepairToolCall(context.Background(), types.ToolCall{ID: "c", ToolName: "t"}, errors.New("bad"), o)
			return err
		})
		return r116sl3Result(out)
	}},
	"ParseToolCallOptions": {Zero: ParseToolCallOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		o := ParseToolCallOptions{ToolCall: types.ToolCall{ID: "c", ToolName: "nope", Arguments: map[string]interface{}{}}, Tools: []types.Tool{r116sl3Tool()}}
		plug(&o)
		var out []string
		r116sl3Step(&out, "parse", func() error { _, err := ParseToolCall(context.Background(), o); return err })
		return r116sl3Result(out)
	}},
	"ToolSearchConfig": {Zero: ToolSearchConfig{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var cfg ToolSearchConfig
		plug(&cfg)
		search := ToolSearch(cfg)
		deferred := types.Tool{Name: "v", Description: "find me", DeferLoading: true, Parameters: map[string]interface{}{"type": "object"},
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return "ok", nil
			}}
		query := map[string]interface{}{"query": "find"}
		model := r116sl3ToolModelArgs(search.Name, query)
		var out []string
		r116sl3Step(&out, "generate", func() error {
			_, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "p", Tools: []types.Tool{search, deferred}})
			return err
		})
		model = r116sl3ToolModelArgs(search.Name, query)
		r116sl3Step(&out, "stream", func() error {
			res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "p", Tools: []types.Tool{search, deferred}})
			if err != nil {
				return err
			}
			_, err = res.ReadAll()
			return err
		})
		return r116sl3Result(out)
	}},
	"InternalOptions": {Zero: InternalOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var internal InternalOptions
		plug(&internal)
		approval := r116sl3Tool()
		approval.ToolApproval = types.ToolApprovalStatusUserApproval
		var out []string
		r116sl3Step(&out, "generate", func() error {
			_, err := GenerateText(context.Background(), GenerateTextOptions{Model: r116sl3ToolModel("t"), Prompt: "p", Tools: []types.Tool{approval}, Internal: &internal})
			return err
		})
		r116sl3Step(&out, "stream", func() error {
			res, err := StreamText(context.Background(), StreamTextOptions{Model: r116sl3ToolModel("t"), Prompt: "p", Tools: []types.Tool{approval}, Internal: &internal})
			if err != nil {
				return err
			}
			_, err = res.ReadAll()
			return err
		})
		return r116sl3Result(out)
	}},
	"ResumeToolApprovalsOptions": {Zero: ResumeToolApprovalsOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		tool := r116sl3Tool()
		tool.ToolApproval = types.ToolApprovalStatusUserApproval
		args := map[string]interface{}{"a": 1}
		o := ResumeToolApprovalsOptions{Tools: []types.Tool{tool}, Messages: []types.Message{
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "go"}}},
			{Role: types.RoleAssistant, Content: []types.ContentPart{
				types.ToolCallContent{ToolCallID: "call-1", ToolName: "t", Arguments: args},
				types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCallID: "call-1"},
			}},
			{Role: types.RoleTool, Content: []types.ContentPart{types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: true}}},
		}}
		plug(&o)
		var out []string
		r116sl3Step(&out, "resume", func() error { _, err := ResumeToolApprovals(context.Background(), o); return err })
		return r116sl3Result(out)
	}},
	"ExternalStreamOptions": {Zero: ExternalStreamOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var o ExternalStreamOptions
		plug(&o)
		var out []string
		r116sl3Step(&out, "external", func() error {
			src := testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeStreamStart},
				{Type: provider.ChunkTypeText, Text: "a"},
				{Type: provider.ChunkTypeFinishStep, FinishReason: types.FinishReasonStop},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			})
			res := NewStreamTextResultFromParts(context.Background(), src, o)
			_, err := res.ReadAll()
			if err == nil {
				err = res.Err()
			}
			<-res.processingDone // OnStep / OnEnd run after the stream's last read
			return err
		})
		return r116sl3Result(out)
	}},
	"ElementStreamOptions": {Zero: ElementStreamOptions[string]{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var out []string
		for _, sc := range []string{"ok", "stream-error", "max-items"} {
			var o ElementStreamOptions[string]
			plug(&o)
			o.ElementSchema = schema.NewSimpleJSONSchema(map[string]interface{}{"type": "string"})
			model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
				if sc == "stream-error" {
					return testutil.NewMockTextStream([]provider.StreamChunk{
						{Type: provider.ChunkTypeText, Text: `{"elements":["a",`},
						{Type: provider.ChunkTypeError, Err: errors.New("provider failed")},
					}), nil
				}
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeText, Text: `{"elements":["a","b"]}`},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
				}), nil
			}}
			if sc == "max-items" {
				one := 1
				o.MaxItems = &one
			}
			r116sl3Step(&out, "elements/"+sc, func() error {
				res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "p"})
				if err != nil {
					return err
				}
				if s := r116sl3DrainDone(ElementStream[string](res, o)); s != "closed" {
					return errors.New(s)
				}
				return nil
			})
		}
		return r116sl3Result(out)
	}},
	"ReadUIMessagesOptions": {Zero: ReadUIMessagesOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var o ReadUIMessagesOptions
		plug(&o)
		var out []string
		r116sl3Step(&out, "readUIMessages", func() error {
			ch := make(chan UIMessageChunk, 8)
			// a text delta for a text part that was never started makes the
			// reader report a processing error through OnError
			ch <- UIMessageChunk{"type": "start", "messageId": "m"}
			ch <- UIMessageChunk{"type": "text-delta", "id": "missing", "delta": "x"}
			ch <- UIMessageChunk{"type": "finish"}
			close(ch)
			o.Stream = ch
			msgs, errs := ReadUIMessages(context.Background(), o)
			if s := r116sl3DrainDone(msgs); s != "closed" {
				return errors.New(s)
			}
			if s := r116sl3DrainDone(errs); s != "closed" {
				return errors.New(s)
			}
			return nil
		})
		return r116sl3Result(out)
	}},
	"UIMessageStreamResponseInit": {Zero: UIMessageStreamResponseInit{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var init UIMessageStreamResponseInit
		plug(&init)
		var out []string
		r116sl3Step(&out, "createResponse", func() error {
			res, err := StreamText(context.Background(), StreamTextOptions{Model: r116sl3TextModel("hi"), Prompt: "p"})
			if err != nil {
				return err
			}
			resp, err := CreateUIMessageStreamResponseWithInit(context.Background(), res, &init)
			if err != nil {
				return err
			}
			_, err = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			return err
		})
		r116sl3Step(&out, "pipeChunks", func() error {
			ch := make(chan UIMessageChunk, 4)
			ch <- UIMessageChunk{"type": "start"}
			ch <- UIMessageChunk{"type": "finish"}
			close(ch)
			return PipeUIMessageChunksToResponse(ch, io.Discard, &init)
		})
		r116sl3Step(&out, "chunksResponse", func() error {
			ch := make(chan UIMessageChunk, 4)
			ch <- UIMessageChunk{"type": "start"}
			ch <- UIMessageChunk{"type": "finish"}
			close(ch)
			resp, err := CreateUIMessageChunksResponse(ch, &init)
			if err != nil {
				return err
			}
			_, err = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			return err
		})
		return r116sl3Result(out)
	}},
}

func TestR116SweepLifecycle3P2CallbackCellChild(t *testing.T) { cbcell.Child(t, r116sl3Table) }

func TestR116SweepLifecycle3P2CallbackCells(t *testing.T) {
	cbcell.Parent(t, r116sl3Table, "TestR116SweepLifecycle3P2CallbackCellChild")
}

func TestR116SweepLifecycle3P2CallbackLint(t *testing.T) {
	const covered2a = "covered by TestR116SweepLifecycle2aCallbackPanic (pkg/ai/r116sweeplifecycle2a_panic_test.go), which finds every func field of this struct by reflection"
	cbcell.Lint(t, ".", r116sl3Table, map[string]string{
		"StreamTextOptions":            covered2a,
		"GenerateTextOptions":          covered2a,
		"StreamObjectOptions":          covered2a,
		"GenerateObjectOptions":        covered2a,
		"UIMessageStreamOptions":       covered2a,
		"UIMessageStreamResultOptions": covered2a,
		"ToolCallRepairOptions":        "InputSchema is created by the library and handed to the caller's RepairToolCall function (an output of the library, not a caller input)",
		// Round 118: the refiner maps only cbcell.LintExtended sees (LintIsExtended).
		"ValidateApprovedToolApprovalsOptions": "RefineToolInput: covered by TestR118coreRefineToolInputCells (pkg/ai/r118core_refine_test.go): none / error / block / goexit / panic cells for every refiner entry point",
		"ValidateUIMessagesOptions":            "ExperimentalRefineToolInput: covered by TestR118coreRefineToolInputCells (pkg/ai/r118core_refine_test.go): none / error / block / goexit / panic cells for every refiner entry point",
	})
}

var _ = fmt.Sprint
var _ http.Handler

// ---- Goexit and routing: deterministic tests for the callbacks that run on a
// goroutine the library started ----

func r116sl3p2Within(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: hung", what)
	}
}

func r116sl3ElementResult(t *testing.T) *StreamTextResult {
	t.Helper()
	model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeText, Text: `{"elements":["a","b"]}`},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
		}), nil
	}}
	res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// A panic in OnElement or OnComplete is reported to OnError (the type's error
// callback) and the element stream still ends; a panic in OnError is dropped.
func TestR116SweepLifecycle3P2ElementStreamPanicRouting(t *testing.T) {
	for _, which := range []string{"OnElement", "OnComplete"} {
		t.Run(which, func(t *testing.T) {
			var errs []error
			o := ElementStreamOptions[string]{ElementSchema: r116sl3StringSchema(), OnError: func(err error) { errs = append(errs, err) }}
			if which == "OnElement" {
				o.OnElement = func(ElementStreamResult[string]) { panic("boom") }
			} else {
				o.OnComplete = func() { panic("boom") }
			}
			r116sl3p2Within(t, which, func() {
				for range ElementStream[string](r116sl3ElementResult(t), o) {
				}
			})
			if len(errs) == 0 || !strings.Contains(errs[0].Error(), "panicked: boom") {
				t.Fatalf("OnError got %v, want the recovered panic", errs)
			}
		})
	}
}

// runtime.Goexit in a callback that runs on a library goroutine must leave no
// waiter blocked: every channel / result the caller waits on settles.
func TestR116SweepLifecycle3P2CallbackGoexit(t *testing.T) {
	t.Run("ElementStream.OnElement", func(t *testing.T) {
		r116sl3p2Within(t, "OnElement", func() {
			for range ElementStream[string](r116sl3ElementResult(t), ElementStreamOptions[string]{ElementSchema: r116sl3StringSchema(), OnElement: func(ElementStreamResult[string]) { runtime.Goexit() }}) {
			}
		})
	})
	t.Run("ElementStream.OnComplete", func(t *testing.T) {
		r116sl3p2Within(t, "OnComplete", func() {
			for range ElementStream[string](r116sl3ElementResult(t), ElementStreamOptions[string]{ElementSchema: r116sl3StringSchema(), OnComplete: func() { runtime.Goexit() }}) {
			}
		})
	})
	t.Run("ElementStream.OnError", func(t *testing.T) {
		model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStreamWithError(errors.New("provider failed")), nil
		}}
		res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "p"})
		if err != nil {
			t.Fatal(err)
		}
		r116sl3p2Within(t, "OnError", func() {
			for range ElementStream[string](res, ElementStreamOptions[string]{ElementSchema: r116sl3StringSchema(), OnError: func(error) { runtime.Goexit() }}) {
			}
		})
	})
	t.Run("ReadUIMessages.OnError", func(t *testing.T) {
		ch := make(chan UIMessageChunk, 4)
		ch <- UIMessageChunk{"type": "start", "messageId": "m"}
		ch <- UIMessageChunk{"type": "text-delta", "id": "missing", "delta": "x"}
		ch <- UIMessageChunk{"type": "finish"}
		close(ch)
		msgs, errs := ReadUIMessages(context.Background(), ReadUIMessagesOptions{Stream: ch, OnError: func(error) { runtime.Goexit() }})
		r116sl3p2Within(t, "ReadUIMessages", func() {
			for range msgs {
			}
			for range errs {
			}
		})
	})
	t.Run("ConsumeSSEStream", func(t *testing.T) {
		chunks := make(chan UIMessageChunk, 4)
		for i := 0; i < 3; i++ {
			chunks <- UIMessageChunk{"type": "start"}
		}
		close(chunks)
		r116sl3p2Within(t, "ConsumeSSEStream", func() {
			if err := PipeUIMessageChunksToResponse(chunks, io.Discard, &UIMessageStreamResponseInit{ConsumeSSEStream: func(io.Reader) error { runtime.Goexit(); return nil }}); err != nil {
				t.Error(err)
			}
		})
	})
	for _, which := range []string{"OnChunk", "OnFinish", "OnEnd", "OnStep"} {
		t.Run("External."+which, func(t *testing.T) {
			goexit := func() { runtime.Goexit() }
			o := ExternalStreamOptions{}
			switch which {
			case "OnChunk":
				o.OnChunk = func(provider.StreamChunk) { goexit() }
			case "OnFinish":
				o.OnFinish = func(*StreamTextResult) { goexit() }
			case "OnEnd":
				o.OnEnd = func(*StreamTextResult) { goexit() }
			case "OnStep":
				o.OnStep = func(types.StepResult) { goexit() }
			}
			src := testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeText, Text: "a"},
				{Type: provider.ChunkTypeFinishStep, FinishReason: types.FinishReasonStop},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			})
			res := NewStreamTextResultFromParts(context.Background(), src, o)
			r116sl3p2Within(t, which, func() {
				_, _ = res.ReadAll()
				_ = res.Err()
				<-res.processingDone
			})
		})
	}
}

// The stream-speech OnError callback runs on its own goroutine; a panic in it
// is dropped and the stream still completes.
func TestR116SweepLifecycle3P2StreamSpeechOnErrorPanic(t *testing.T) {
	called := make(chan struct{})
	res, err := ExperimentalStreamSpeech(context.Background(), StreamSpeechOptions{Model: r116sl3SpeechModel{}, Text: "hi",
		OnError: func(error) { close(called); panic("boom") }})
	if err != nil {
		t.Fatal(err)
	}
	r116sl3p2Within(t, "speech", func() {
		fs, err := res.FullStream()
		if err != nil {
			t.Error(err)
			return
		}
		for {
			if _, err := fs.Next(); err != nil {
				break
			}
		}
		<-called
	})
}

func r116sl3StringSchema() schema.Schema {
	return schema.NewSimpleJSONSchema(map[string]interface{}{"type": "string"})
}
