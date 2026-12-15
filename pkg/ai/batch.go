package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"sync"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/gateway"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	promptutils "github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	toolutil "github.com/digitallysavvy/go-ai/pkg/providerutils/tool"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// BatchTextRequest is one normalized text generation request within a batch.
// Mirrors TypeScript's TextBatchRequest.
type BatchTextRequest struct {
	// ID is an application-provided identifier used to correlate the
	// request with its result. Must be nonempty and unique within the batch.
	ID string

	// Model is the provider-specific model ID for this request.
	Model string

	Prompt   string
	Messages []types.Message
	System   string
	// Instructions is a TypeScript-compatible alias for System (TS
	// TextBatchRequest.instructions, from Prompt). When set, it takes
	// precedence over System.
	Instructions *string
	// InstructionMessages supplies the instructions as system messages (TS
	// instructions: SystemModelMessage | SystemModelMessage[]), keeping each
	// message's ProviderOptions. When non-empty it takes precedence over
	// Instructions and System. Every message must have the system role.
	InstructionMessages []types.Message

	// AllowSystemInMessages permits system-role messages in Messages (TS
	// TextBatchRequest.allowSystemInMessages, from Prompt). Defaults to
	// false: system messages in Messages are rejected.
	AllowSystemInMessages bool

	Temperature      *float64
	MaxTokens        *int
	TopP             *float64
	TopK             *int
	FrequencyPenalty *float64
	PresencePenalty  *float64
	StopSequences    []string
	Seed             *int

	// Tools available for the model to call in this request. Their Execute
	// functions are never invoked by the batch APIs; only the definitions
	// are sent to the provider. Every request in a batch that names the same
	// tool must give it an identical definition.
	Tools      []types.Tool
	ToolChoice types.ToolChoice

	// ToolOrder controls the order tools are sent to the provider for this
	// request. Mirrors TypeScript's TextBatchRequest.toolOrder.
	ToolOrder []string

	// ToolsContext resolves per-tool dynamic descriptions (Tool.DescriptionFunc)
	// before the request is sent. Mirrors TypeScript's
	// TextBatchRequest.toolsContext, threaded through prepareTools.
	ToolsContext map[string]interface{}

	Reasoning      *types.ReasoningLevel
	ResponseFormat *provider.ResponseFormat

	ProviderOptions map[string]interface{}
}

// BatchImageRequest is one image generation request within a batch. Mirrors
// TypeScript's ImageBatchRequest.
type BatchImageRequest struct {
	ID    string
	Model string

	Prompt      string
	N           *int
	Size        string
	AspectRatio string
	Seed        *int
	Files       []provider.ImageFile
	Mask        *provider.ImageFile

	ProviderOptions map[string]interface{}
}

// BatchRequest is one request within a batch, discriminated by which of Text
// or Image is set. Exactly one must be non-nil.
type BatchRequest struct {
	Text  *BatchTextRequest
	Image *BatchImageRequest
}

func (r BatchRequest) requestType() (provider.BatchRequestType, error) {
	switch {
	case r.Text != nil && r.Image == nil:
		return provider.BatchRequestTypeText, nil
	case r.Image != nil && r.Text == nil:
		return provider.BatchRequestTypeImage, nil
	default:
		return "", &providererrors.InvalidArgumentError{
			Field:   "requests",
			Message: "each request must set exactly one of Text or Image",
		}
	}
}

func (r BatchRequest) id() string {
	if r.Text != nil {
		return r.Text.ID
	}
	if r.Image != nil {
		return r.Image.ID
	}
	return ""
}

func (r BatchRequest) model() string {
	if r.Text != nil {
		return r.Text.Model
	}
	if r.Image != nil {
		return r.Image.Model
	}
	return ""
}

// BatchReference is the persisted reference for a batch: enough information
// to resume status/results/cancel operations later without holding a live
// provider.BatchV4 handle. Mirrors TypeScript's BatchReference.
type BatchReference struct {
	Version  int
	ID       string
	Provider string
}

// Batch is a batch reference plus its latest known lifecycle status. Mirrors
// TypeScript's `Batch = BatchReference & BatchStatus`.
type Batch struct {
	BatchReference
	provider.BatchV4Status
}

// StartBatchOptions are options for starting a batch of requests.
type StartBatchOptions struct {
	// Provider is a provider.BatchV4 instance, a provider.BatchProvider (a
	// Provider exposing ExperimentalBatch()), or nil. When nil, batches are
	// processed through the SetDefaultProvider provider, else the AI Gateway
	// (mirrors TypeScript:
	// `globalThis.AI_SDK_DEFAULT_PROVIDER ?? gateway`).
	Provider interface{}

	Requests        []BatchRequest
	ProviderOptions map[string]interface{}

	// Output specifies structured data in the text responses (TS
	// startBatch `output`, 3bea041f28): an Output[T, P] such as
	// ObjectOutput, ArrayOutput, ChoiceOutput or JSONOutput. Its response
	// format is sent with every text request in the batch, replacing the
	// request's ResponseFormat; image requests ignore it. Pass the same
	// specification to GetBatchResults as Output to parse and validate each
	// result.
	Output interface{}

	// WebhookURL, when set, is the URL the provider notifies when the batch
	// reaches a terminal state. Providers that do not support completion
	// webhooks return an unsupported-functionality warning instead of
	// erroring.
	WebhookURL string

	// MaxRetries is kept for v0.5 callers. It is validated (it must not be
	// negative) but not used: TS startBatch takes no maxRetries and calls
	// doStartBatch once, so a failed start is never retried.
	MaxRetries *int
	Headers    map[string]string
	Timeout    *time.Duration
}

// StartBatchResult is the acknowledged batch and warnings produced while
// starting it.
type StartBatchResult struct {
	Batch
	Warnings []provider.BatchV4Warning
}

// ExperimentalStartBatch starts a batch of text and/or image generation
// requests. Experimental: may change in patch releases.
func ExperimentalStartBatch(ctx context.Context, opts StartBatchOptions) (*StartBatchResult, error) {
	if err := validateBatchRequests(opts.Requests); err != nil {
		return nil, err
	}
	if err := validateMaxRetries(opts.MaxRetries); err != nil {
		return nil, err
	}

	batchAPI, err := resolveBatchAPI(opts.Provider)
	if err != nil {
		return nil, err
	}

	callCtx, cancel := withOptionalTimeout(ctx, opts.Timeout)
	defer cancel()

	// Mirrors TypeScript's `const supportedUrls = await batchApi.supportedUrls`
	// in packages/ai/src/batch/batch.ts: URL support is queried from the
	// batch interface itself (requests may target arbitrary per-request
	// models), not from a single provider.LanguageModel.
	urlChecker := SupportedURLCheckerFromPatterns(batchAPI.SupportedURLs())
	if err := context.Cause(callCtx); err != nil { // TS throwIfAborted after supportedUrls
		return nil, err
	}
	outputSpec, err := resolveBatchOutput(callCtx, opts.Output)
	if err != nil {
		return nil, err
	}

	providerRequests := make([]provider.BatchV4Request, 0, len(opts.Requests))
	toolsByName := map[string]interface{}{}
	for _, req := range opts.Requests {
		if err := context.Cause(callCtx); err != nil { // TS throwIfAborted: signal.reason
			return nil, err
		}
		pr, buildErr := buildBatchProviderRequestWithOutput(callCtx, req, urlChecker, toolsByName, outputSpec)
		if buildErr != nil {
			return nil, buildErr
		}
		providerRequests = append(providerRequests, pr)
	}
	// TS `operationAbortSignal?.throwIfAborted()` also runs after the last
	// request is normalized: an abort then never reaches doStartBatch. It
	// throws signal.reason (context.Cause).
	if err := context.Cause(callCtx); err != nil {
		return nil, err
	}

	result, err := batchAPI.DoStartBatch(callCtx, provider.BatchV4StartOptions{
		Requests:        providerRequests,
		ProviderOptions: opts.ProviderOptions,
		Headers:         version.WithUserAgentSuffix(opts.Headers, version.UserAgent()),
		WebhookURL:      opts.WebhookURL,
	})
	if err != nil {
		return nil, wrapGatewayError(err)
	}
	if result == nil {
		// TS destructures the result right here: a provider that resolves
		// without one fails the call instead of crashing it.
		return nil, errBatchNoResult(batchAPI)
	}

	modelByRequestID := make(map[string]string, len(opts.Requests))
	for _, req := range opts.Requests {
		modelByRequestID[req.id()] = req.model()
	}
	for _, w := range result.Warnings {
		model := ""
		if w.RequestID != "" {
			model = modelByRequestID[w.RequestID]
		}
		logModelWarnings([]types.Warning{w.Warning}, batchAPI.Provider(), model)
	}

	return &StartBatchResult{
		Batch: Batch{
			BatchReference: BatchReference{Version: 2, ID: result.BatchID, Provider: batchAPI.Provider()},
			BatchV4Status:  result.BatchV4Status,
		},
		Warnings: result.Warnings,
	}, nil
}

// GetBatchStatusOptions are options for retrieving batch status.
type GetBatchStatusOptions struct {
	Provider        interface{}
	Batch           BatchReference
	ProviderOptions map[string]interface{}
	MaxRetries      *int
	Headers         map[string]string
	Timeout         *time.Duration
}

// ExperimentalGetBatchStatus retrieves the latest normalized status for a
// batch. Experimental: may change in patch releases.
func ExperimentalGetBatchStatus(ctx context.Context, opts GetBatchStatusOptions) (*Batch, error) {
	batchAPI, err := resolveBatchAPI(opts.Provider)
	if err != nil {
		return nil, err
	}
	if err := validateBatchReference(batchAPI, opts.Batch); err != nil {
		return nil, err
	}
	if err := validateMaxRetries(opts.MaxRetries); err != nil {
		return nil, err
	}

	callCtx, cancel := withOptionalTimeout(ctx, opts.Timeout)
	defer cancel()

	headers := version.WithUserAgentSuffix(opts.Headers, version.UserAgent())
	maxRetries := preparedMaxRetries(opts.MaxRetries)

	var status *provider.BatchV4Status
	err = withEmbedRetry(callCtx, maxRetries, func(retryCtx context.Context) error {
		s, callErr := batchAPI.DoGetBatchStatus(retryCtx, provider.BatchV4OperationOptions{
			BatchID:         opts.Batch.ID,
			ProviderOptions: opts.ProviderOptions,
			Headers:         headers,
		})
		if callErr != nil {
			return callErr
		}
		status = s
		return nil
	})
	if err != nil {
		return nil, wrapGatewayError(err)
	}
	if status == nil {
		// TS returns the provider's status as is (undefined, no error); Go
		// keeps the reference with an empty status.
		return &Batch{BatchReference: opts.Batch}, nil
	}

	return &Batch{BatchReference: opts.Batch, BatchV4Status: *status}, nil
}

// GetBatchResultsOptions are options for streaming batch results.
type GetBatchResultsOptions struct {
	Provider        interface{}
	Batch           BatchReference
	ProviderOptions map[string]interface{}
	MaxRetries      *int
	Headers         map[string]string
	Timeout         *time.Duration

	// Tools are the client tool definitions given to the StartBatch requests.
	// They are used only to validate and normalize the tool calls of
	// succeeded text results (TS getBatchResults `tools`): calls to unknown
	// tools or with invalid input come back with Invalid and Error set. Their
	// Execute functions are never invoked.
	Tools []types.Tool

	// Output is the output specification that was given to the StartBatch
	// requests (TS getBatchResults `output`). When set, the text of every
	// succeeded text item is parsed and validated with it, and the item has
	// either Output or OutputError.
	Output interface{}
}

// BatchItemResult is a complete terminal result for one request in a batch.
type BatchItemResult struct {
	Type   provider.BatchRequestType
	ID     string
	Status provider.BatchItemStatus

	// Text is populated when Type is text and Status is succeeded.
	Text *types.GenerateResult

	// Image is populated when Type is image and Status is succeeded.
	Image *types.ImageResult

	// Images are the generated images of a succeeded image result as
	// generated files with detected media types and per-image provider
	// metadata (TS convertImageResult -> DefaultGeneratedFile).
	Images []types.GeneratedFile

	Error            *provider.BatchError
	ProviderMetadata map[string]interface{}

	// Output is the parsed output of a succeeded text item, set only when
	// GetBatchResultsOptions.Output is set and the item's text could be
	// parsed (TS item.output).
	Output interface{}

	// OutputError says why no Output is available: the text was not valid
	// JSON, did not match the schema, or the item did not finish with a
	// complete response (TS item.outputError). A parsing failure does not
	// fail the item: Text and the other results stay available.
	OutputError *provider.BatchError
}

// BatchResultsStream streams terminal results for the requests in a batch.
// Mirrors the Next/Err/Close shape of provider.TextStream: Next returns
// io.EOF when the stream is complete.
type BatchResultsStream struct {
	inner  provider.BatchV4ItemResultStream
	cancel context.CancelFunc
	ctx    context.Context
	tools  []types.Tool
	output outputProcessor

	// end is the stream's terminal outcome (io.EOF or the error that ended
	// it), set once: every later Next returns it, so an error is not skipped
	// over to later items (a TS stream that errors is over).
	endMu sync.Mutex
	end   error
}

// finish records err as the end of the stream, releases the operation
// timeout context (nothing is read after the end, so a caller that never
// calls Close does not keep the timer alive) and returns err.
func (s *BatchResultsStream) finish(err error) error {
	s.endMu.Lock()
	if s.end == nil {
		s.end = err
	}
	err = s.end
	s.endMu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
	return err
}

func (s *BatchResultsStream) ended() error {
	s.endMu.Lock()
	defer s.endMu.Unlock()
	return s.end
}

// Next returns the next item result in the stream. Returns io.EOF when the
// stream is complete. An error ends the stream: later calls return it again.
func (s *BatchResultsStream) Next() (*BatchItemResult, error) {
	if err := s.ended(); err != nil {
		return nil, err
	}
	out, err := s.next()
	if err != nil {
		return nil, s.finish(err)
	}
	return out, nil
}

func (s *BatchResultsStream) next() (*BatchItemResult, error) {
	item, err := s.inner.Next()
	if err != nil {
		if errwalk.Is(err, io.EOF) {
			return nil, err
		}
		return nil, wrapGatewayError(err)
	}
	textResult := item.TextResult
	if textResult != nil && item.Status == provider.BatchItemSucceeded {
		// TS convertGenerateResult runs parseToolCall (no repair) on every
		// tool call against the tools given to getBatchResults.
		parsed, parseErr := parseBatchToolCalls(s.ctx, textResult, s.tools)
		if parseErr != nil {
			return nil, parseErr
		}
		textResult = parsed
	}
	var images []types.GeneratedFile
	if item.ImageResult != nil && item.Status == provider.BatchItemSucceeded {
		files, convErr := generatedFilesFromImageResult(item.ImageResult)
		if convErr != nil {
			return nil, convErr
		}
		images = files
	}
	out := &BatchItemResult{
		Images:           images,
		Type:             item.Type,
		ID:               item.ID,
		Status:           item.Status,
		Text:             textResult,
		Image:            item.ImageResult,
		Error:            item.Error,
		ProviderMetadata: item.ProviderMetadata,
	}
	if s.output != nil && textResult != nil && item.Status == provider.BatchItemSucceeded {
		out.Output, out.OutputError = parseBatchOutput(s.ctx, textResult, s.output)
	}
	return out, nil
}

// Err returns any error that occurred during streaming.
func (s *BatchResultsStream) Err() error {
	return wrapGatewayError(s.inner.Err())
}

// Close releases resources held by the stream, including the operation
// timeout context (if any).
func (s *BatchResultsStream) Close() error {
	err := s.inner.Close()
	if s.cancel != nil {
		s.cancel()
	}
	return err
}

// ExperimentalGetBatchResults streams complete terminal results for the
// requests in a batch. Experimental: may change in patch releases.
func ExperimentalGetBatchResults(ctx context.Context, opts GetBatchResultsOptions) (*BatchResultsStream, error) {
	if err := providerutils.ValidateUniqueToolNames(opts.Tools); err != nil {
		return nil, err
	}
	batchAPI, err := resolveBatchAPI(opts.Provider)
	if err != nil {
		return nil, err
	}
	if err := validateBatchReference(batchAPI, opts.Batch); err != nil {
		return nil, err
	}
	if err := validateMaxRetries(opts.MaxRetries); err != nil {
		return nil, err
	}

	var outputProc outputProcessor
	if opts.Output != nil {
		proc, ok := opts.Output.(outputProcessor)
		if !ok {
			return nil, errInvalidBatchOutput(opts.Output)
		}
		outputProc = proc
	}

	callCtx, cancel := withOptionalTimeout(ctx, opts.Timeout)

	headers := version.WithUserAgentSuffix(opts.Headers, version.UserAgent())
	maxRetries := preparedMaxRetries(opts.MaxRetries)

	var inner provider.BatchV4ItemResultStream
	err = withEmbedRetry(callCtx, maxRetries, func(retryCtx context.Context) error {
		s, callErr := batchAPI.DoGetBatchResults(retryCtx, provider.BatchV4OperationOptions{
			BatchID:         opts.Batch.ID,
			ProviderOptions: opts.ProviderOptions,
			Headers:         headers,
		})
		if callErr != nil {
			return callErr
		}
		inner = s
		return nil
	})
	if err != nil {
		cancel()
		return nil, wrapGatewayError(err)
	}
	if inner == nil {
		// TS pipes the returned stream: a provider that resolves without one
		// fails the call instead of crashing it.
		cancel()
		return nil, errBatchNoResult(batchAPI)
	}

	return &BatchResultsStream{inner: inner, cancel: cancel, ctx: callCtx, tools: opts.Tools, output: outputProc}, nil
}

// parseBatchToolCalls validates the tool calls of a succeeded text result
// against tools and returns a copy of the result carrying the parsed calls.
func parseBatchToolCalls(ctx context.Context, result *types.GenerateResult, tools []types.Tool) (*types.GenerateResult, error) {
	// TS convertGenerateResult -> convertLanguageModelContent downloads
	// URL-backed file parts and rejects a tool-result part that answers no
	// tool call of the same response ("Tool call <id> not found.").
	resolved, err := resolveContentFiles(ctx, result.Content)
	if err != nil {
		return nil, err
	}
	parsedCalls := result.ToolCalls
	if len(parsedCalls) > 0 {
		parsedCalls, _, err = parseToolCalls(ctx, result.ToolCalls, ParseToolCallOptions{Tools: tools})
		if err != nil {
			return nil, err
		}
	}
	if err := validateToolResultPartsOf(resolved, parsedCalls, tools); err != nil {
		return nil, err
	}
	resolved, _ = withDeferredToolResultMetadata(resolved, parsedCalls, toolsByNameOf(tools))
	out := *result
	out.ToolCalls = parsedCalls
	out.Content = resolved
	// The content GenerateText builds (TS convertLanguageModelContent): the
	// parsed calls, and every tool result the model returns provider-executed
	// with its call's input.
	out.Content = generateResultContentParts(&out)
	return &out, nil
}

// batchOutputSpec is the response format of a StartBatch Output.
type batchOutputSpec struct {
	set    bool
	format *provider.ResponseFormat
}

func errInvalidBatchOutput(output interface{}) error {
	return &providererrors.InvalidArgumentError{
		Field:   "Output",
		Value:   output,
		Message: "Output must be an Output specification such as ObjectOutput, ArrayOutput, ChoiceOutput, JSONOutput or TextOutput.",
	}
}

// resolveBatchOutput reads the response format of a StartBatch Output (TS
// `await output?.responseFormat`).
func resolveBatchOutput(ctx context.Context, output interface{}) (batchOutputSpec, error) {
	if output == nil {
		return batchOutputSpec{}, nil
	}
	proc, ok := output.(outputProcessor)
	if !ok {
		return batchOutputSpec{}, errInvalidBatchOutput(output)
	}
	format, err := proc.ResponseFormat(ctx)
	if err != nil {
		return batchOutputSpec{}, err
	}
	return batchOutputSpec{set: true, format: format}, nil
}

// parseBatchOutput parses the structured output of a succeeded text item.
// Failures are reported as an OutputError so that one malformed item does not
// affect the rest of the batch or discard the item's text and usage (TS
// parseBatchOutput, 3bea041f28).
func parseBatchOutput(ctx context.Context, result *types.GenerateResult, output outputProcessor) (interface{}, *provider.BatchError) {
	text := *result
	normalizeGenerateResultText(&text)
	generatedText := text.Text

	// Same conditions as generateText: stop responses and non-empty
	// responses that are not tool calls.
	if !shouldParseFinalOutput(result.FinishReason, generatedText) {
		err := &NoOutputGeneratedError{Message: "No output generated."}
		return nil, &provider.BatchError{Message: err.Error(), Type: "AI_NoOutputGeneratedError"}
	}

	textForOutput := generatedText
	if result.StructuredOutputText != nil {
		if format, err := output.ResponseFormat(ctx); err == nil && format != nil && format.Type == "json" {
			textForOutput = *result.StructuredOutputText
		}
	}

	response := &types.ResponseMetadata{Timestamp: time.Unix(0, 0)}
	if result.ResponseMetadata != nil {
		response.ID = result.ResponseMetadata.ID
		response.ModelID = result.ResponseMetadata.ModelID
		response.Headers = result.ResponseMetadata.Headers
		if !result.ResponseMetadata.Timestamp.IsZero() {
			response.Timestamp = result.ResponseMetadata.Timestamp
		}
	}
	usage := result.Usage
	parsed, err := output.parseCompleteOutput(ctx, ParseCompleteOutputOptions{
		Text:         textForOutput,
		Response:     response,
		Usage:        &usage,
		FinishReason: result.FinishReason,
	})
	if err != nil {
		name := "Error"
		if named, ok := err.(providerutils.ErrorNamer); ok {
			name = named.ErrorName()
		}
		return nil, &provider.BatchError{Message: err.Error(), Type: name}
	}
	return parsed, nil
}

// CancelBatchOptions are options for requesting cancellation of a batch.
type CancelBatchOptions struct {
	Provider        interface{}
	Batch           BatchReference
	ProviderOptions map[string]interface{}
	Headers         map[string]string
	Timeout         *time.Duration
}

// CancelBatchResult is the result of requesting cancellation of a batch.
type CancelBatchResult struct {
	ProviderMetadata map[string]interface{}
}

// ExperimentalCancelBatch requests cancellation of a batch. Experimental: may
// change in patch releases.
func ExperimentalCancelBatch(ctx context.Context, opts CancelBatchOptions) (*CancelBatchResult, error) {
	batchAPI, err := resolveBatchAPI(opts.Provider)
	if err != nil {
		return nil, err
	}
	if err := validateBatchReference(batchAPI, opts.Batch); err != nil {
		return nil, err
	}

	canceller, ok := batchAPI.(provider.BatchV4Canceller)
	if !ok {
		return nil, &providererrors.UnsupportedFunctionalityError{
			Functionality: "batch cancellation",
			Message:       "The provider does not support batch cancellation.",
		}
	}

	callCtx, cancel := withOptionalTimeout(ctx, opts.Timeout)
	defer cancel()

	result, err := canceller.DoCancelBatch(callCtx, provider.BatchV4OperationOptions{
		BatchID:         opts.Batch.ID,
		ProviderOptions: opts.ProviderOptions,
		Headers:         version.WithUserAgentSuffix(opts.Headers, version.UserAgent()),
	})
	if err != nil {
		return nil, wrapGatewayError(err)
	}
	if result == nil {
		// TS returns the provider's result as is; Go reads it.
		return &CancelBatchResult{}, nil
	}
	return &CancelBatchResult{ProviderMetadata: result.ProviderMetadata}, nil
}

// ListBatchesOptions are options for listing batches.
type ListBatchesOptions struct {
	Provider        interface{}
	ProviderOptions map[string]interface{}
	// Limit is optional (nil means unset), mirroring TypeScript's
	// `limit?: number`. An explicit 0 is forwarded to the provider rather
	// than treated as "not set".
	Limit      *int
	Cursor     string
	MaxRetries *int
	Headers    map[string]string
	Timeout    *time.Duration
}

// ListBatchesResult is one page of listed batches.
type ListBatchesResult struct {
	Batches          []Batch
	NextCursor       string
	ProviderMetadata map[string]interface{}
}

// ExperimentalListBatches lists a page of batches. Experimental: may change
// in patch releases.
func ExperimentalListBatches(ctx context.Context, opts ListBatchesOptions) (*ListBatchesResult, error) {
	batchAPI, err := resolveBatchAPI(opts.Provider)
	if err != nil {
		return nil, err
	}

	lister, ok := batchAPI.(provider.BatchV4Lister)
	if !ok {
		return nil, &providererrors.UnsupportedFunctionalityError{
			Functionality: "batch listing",
			Message:       "The provider does not support listing batches.",
		}
	}
	if err := validateMaxRetries(opts.MaxRetries); err != nil {
		return nil, err
	}

	callCtx, cancel := withOptionalTimeout(ctx, opts.Timeout)
	defer cancel()

	headers := version.WithUserAgentSuffix(opts.Headers, version.UserAgent())
	maxRetries := preparedMaxRetries(opts.MaxRetries)

	var result *provider.BatchV4ListResult
	err = withEmbedRetry(callCtx, maxRetries, func(retryCtx context.Context) error {
		r, callErr := lister.DoListBatches(retryCtx, provider.BatchV4ListOptions{
			ProviderOptions: opts.ProviderOptions,
			Headers:         headers,
			Limit:           opts.Limit,
			Cursor:          opts.Cursor,
		})
		if callErr != nil {
			return callErr
		}
		result = r
		return nil
	})
	if err != nil {
		return nil, wrapGatewayError(err)
	}
	if result == nil {
		return nil, errBatchNoResult(batchAPI)
	}

	batches := make([]Batch, 0, len(result.Batches))
	for _, item := range result.Batches {
		batches = append(batches, Batch{
			BatchReference: BatchReference{Version: 2, ID: item.BatchID, Provider: batchAPI.Provider()},
			BatchV4Status:  item.BatchV4Status,
		})
	}
	return &ListBatchesResult{
		Batches:          batches,
		NextCursor:       result.NextCursor,
		ProviderMetadata: result.ProviderMetadata,
	}, nil
}

// errBatchNoResult is the error for a batch provider call that returned
// neither a result nor an error where TS reads the missing result (start
// and list destructure it, results pipe it) and fails with a TypeError.
func errBatchNoResult(batchAPI provider.BatchV4) error {
	return fmt.Errorf("batch provider %s returned no result", batchAPI.Provider())
}

// resolveBatchAPI resolves p (nil, a provider.BatchV4, or a
// provider.BatchProvider) to a provider.BatchV4. nil falls back to the
// SetDefaultProvider provider, then the AI Gateway, mirroring TypeScript's
// `globalThis.AI_SDK_DEFAULT_PROVIDER ?? gateway`.
func resolveBatchAPI(p interface{}) (provider.BatchV4, error) {
	if p == nil {
		// TS `provider ??= globalThis.AI_SDK_DEFAULT_PROVIDER ?? gateway`.
		p = configuredDefaultProvider()
	}
	switch v := p.(type) {
	case nil:
		gw, err := gateway.Gateway()
		if err != nil {
			return nil, fmt.Errorf("failed to resolve the default AI Gateway provider for batch processing: %w", err)
		}
		return gw.ExperimentalBatch(), nil
	case provider.BatchV4:
		return v, nil
	case provider.BatchProvider:
		return v.ExperimentalBatch(), nil
	default:
		return nil, &providererrors.UnsupportedFunctionalityError{
			Functionality: "batch processing",
			Message:       "The provider does not support batch processing. Make sure it exposes an ExperimentalBatch() method.",
		}
	}
}

func validateBatchRequests(requests []BatchRequest) error {
	if len(requests) == 0 {
		return &providererrors.InvalidArgumentError{
			Field:   "requests",
			Value:   requests,
			Message: "requests must not be empty",
		}
	}

	seen := make(map[string]struct{}, len(requests))
	for _, req := range requests {
		if _, err := req.requestType(); err != nil {
			return err
		}
		id := req.id()
		// TS `request.id.trim().length === 0` (JavaScript whitespace).
		if providerutils.JSTrim(id) == "" {
			return &providererrors.InvalidArgumentError{
				Field:   "requests",
				Value:   requests,
				Message: "request IDs must not be empty",
			}
		}
		if _, ok := seen[id]; ok {
			return &providererrors.InvalidArgumentError{
				Field: "requests",
				Value: requests,
				// TS template literal: the ID is not escaped.
				Message: fmt.Sprintf(`request IDs must be unique; duplicate ID "%s"`, id),
			}
		}
		seen[id] = struct{}{}
	}
	return nil
}

// validateCompatibleBatchTools rejects a request whose prepared tools give a
// tool name already seen in an earlier request a different definition
// (TS validateCompatibleTools over the prepareTools output, compared with
// isDeepEqualData). tools are the request's tools after the descriptions are
// resolved and toolOrder is applied; toolsByName carries the definitions of
// the earlier requests.
func validateCompatibleBatchTools(requestID string, tools []types.Tool, toolsByName map[string]interface{}) error {
	for i := range tools {
		def := preparedBatchToolDefinition(&tools[i])
		if prev, ok := toolsByName[tools[i].Name]; ok && !reflect.DeepEqual(prev, def) {
			return &providererrors.InvalidArgumentError{
				Field:   "requests",
				Value:   requestID,
				Message: fmt.Sprintf(`tool "%s" must have the same definition in every batch request`, tools[i].Name),
			}
		}
		toolsByName[tools[i].Name] = def
	}
	return nil
}

// preparedBatchToolDefinition is the provider-facing definition TS
// prepareTools builds for a tool: {type:'provider', name, id, args} for a
// provider tool, else {type:'function', name, inputSchema, description?,
// inputExamples?, providerOptions?, strict?}. It is normalized through JSON so
// that, like isDeepEqualData, object key order and Go value types don't
// matter.
func preparedBatchToolDefinition(tool *types.Tool) interface{} {
	def := map[string]interface{}{"name": tool.Name}
	if tool.Type == types.ToolTypeProviderDefined {
		def["type"] = "provider"
		def["id"] = tool.ProviderID
		def["args"] = tool.ProviderArgs
	} else {
		def["type"] = "function"
		// The schema as sent (toolutil.ResolveToolSchemas output).
		def["inputSchema"] = tool.Parameters
		if tool.Description != "" {
			def["description"] = tool.Description
		}
		if tool.InputExamples != nil {
			def["inputExamples"] = tool.InputExamples
		}
		if tool.ProviderOptions != nil {
			def["providerOptions"] = tool.ProviderOptions
		}
		if tool.Strict != nil {
			def["strict"] = *tool.Strict
		}
	}
	data, err := jsonstr.StdMarshalRecovering(def)
	if err != nil {
		return def
	}
	var normalized interface{}
	if err := json.Unmarshal(data, &normalized); err != nil {
		return def
	}
	return normalized
}

func validateBatchReference(batchAPI provider.BatchV4, batch BatchReference) error {
	if batch.Version != 2 {
		return &providererrors.InvalidArgumentError{
			Field:   "batch",
			Message: "batch must be a supported batch reference",
		}
	}
	if batch.Provider != batchAPI.Provider() {
		return &providererrors.InvalidArgumentError{
			Field:   "provider",
			Value:   batchAPI,
			Message: fmt.Sprintf("provider %s is not compatible with batch provider %s", batchAPI.Provider(), batch.Provider),
		}
	}
	return nil
}

func buildBatchProviderRequest(ctx context.Context, req BatchRequest, urlChecker promptutils.URLSupportChecker, toolsByName map[string]interface{}) (provider.BatchV4Request, error) {
	return buildBatchProviderRequestWithOutput(ctx, req, urlChecker, toolsByName, batchOutputSpec{})
}

func buildBatchProviderRequestWithOutput(ctx context.Context, req BatchRequest, urlChecker promptutils.URLSupportChecker, toolsByName map[string]interface{}, outputSpec batchOutputSpec) (provider.BatchV4Request, error) {
	switch {
	case req.Text != nil:
		t := req.Text
		// Mirrors TypeScript's `convertToLanguageModelPrompt({ prompt: standardizedPrompt,
		// supportedUrls, download: undefined, ... })` in packages/ai/src/batch/batch.ts:
		// batch prompts go through the same download-normalization path as
		// generateText/streamText (using the SDK's default download function,
		// since batch does not expose an experimental_download option), so
		// remote file URLs the batch interface can't consume directly are
		// inlined before the request is sent.
		// TS standardizePrompt(request) runs first: the prompt input and
		// instructions checks, then the system message check.
		instructionMessages := cloneInstructionMessages(t.InstructionMessages)
		if err := validateStandardizedPromptInput(t.Prompt, t.Messages, instructionMessages); err != nil {
			return provider.BatchV4Request{}, err
		}
		system := effectiveSystem(t.System, t.Instructions)
		if len(instructionMessages) > 0 {
			system = ""
		}
		if !t.AllowSystemInMessages {
			for _, m := range t.Messages {
				if m.Role == types.RoleSystem {
					return provider.BatchV4Request{}, &promptutils.UnsupportedSystemMessageError{}
				}
			}
		}
		// Mirrors TypeScript's `prepareTools({ tools, toolOrder, toolsContext })`
		// in packages/ai/src/batch/batch.ts: dynamic tool descriptions are
		// resolved via toolsContext, then tools are reordered per toolOrder.
		// TS then runs validateCompatibleTools on the prepared tools.
		if err := providerutils.ValidateUniqueToolNames(t.Tools); err != nil {
			return provider.BatchV4Request{}, err
		}
		resolvedTools := resolveStepTools(ctx, t.Tools, t.ToolsContext, nil)
		resolvedTools = orderStepTools(resolvedTools, t.ToolOrder)
		if err := validateCompatibleBatchTools(req.id(), toolutil.ResolveToolSchemas(resolvedTools), toolsByName); err != nil {
			return provider.BatchV4Request{}, err
		}
		// TS prepareLanguageModelCallOptions(request), before the prompt is
		// converted.
		if err := validateMaxOutputTokens(t.MaxTokens); err != nil {
			return provider.BatchV4Request{}, err
		}
		requestPrompt := buildPrompt(t.Prompt, t.Messages, system)
		// TS batch.ts convertToLanguageModelPrompt logs the deprecated parts.
		logPromptDeprecations(promptDeprecationWarnings(requestPrompt.Messages))
		normalizedPrompt, normErr := promptutils.NormalizePromptWithDownloadSupport(
			ctx,
			requestPrompt,
			t.AllowSystemInMessages,
			DefaultDownload,
			urlChecker,
		)
		if normErr != nil {
			return provider.BatchV4Request{}, normErr
		}
		// convertToLanguageModelPrompt also rejects a tool call without a
		// result (MissingToolResultsError); batch never executes tools, so the
		// prompt must already be complete.
		if err := validateStepToolResults(normalizedPrompt.Messages, t.Tools); err != nil {
			return provider.BatchV4Request{}, err
		}
		normalizedPrompt = prependInstructionMessages(normalizedPrompt, instructionMessages)
		genOpts := provider.GenerateOptions{
			Prompt:                normalizedPrompt,
			AllowSystemMessages:   t.AllowSystemInMessages,
			AllowSystemInMessages: t.AllowSystemInMessages,
			Temperature:           t.Temperature,
			MaxTokens:             t.MaxTokens,
			TopP:                  t.TopP,
			TopK:                  t.TopK,
			FrequencyPenalty:      t.FrequencyPenalty,
			PresencePenalty:       t.PresencePenalty,
			StopSequences:         t.StopSequences,
			Seed:                  t.Seed,
			Tools:                 toolutil.ResolveToolSchemas(resolvedTools),
			ToolChoice:            preparedToolChoice(t.ToolChoice), // TS prepareToolChoice
			Reasoning:             t.Reasoning,
			ResponseFormat:        t.ResponseFormat,
			ProviderOptions:       t.ProviderOptions,
		}
		if outputSpec.set {
			// TS `responseFormat` of the output specification follows the
			// request options: it is the request's response format.
			genOpts.ResponseFormat = outputSpec.format
		}
		return provider.BatchV4Request{
			Type: provider.BatchRequestTypeText,
			Text: &provider.TextBatchV4Request{ID: t.ID, ModelID: t.Model, Options: genOpts},
		}, nil
	case req.Image != nil:
		i := req.Image
		// TS: `n: request.n ?? 1`.
		n := 1
		if i.N != nil {
			n = *i.N
		}
		// TS normalizeImagePrompt gives every input image a media type.
		imageFiles, imageMask := normalizeImageInputs(i.Files, i.Mask)
		imgOpts := provider.ImageGenerateOptions{
			Prompt:          i.Prompt,
			N:               &n,
			Size:            i.Size,
			AspectRatio:     i.AspectRatio,
			Seed:            i.Seed,
			Files:           imageFiles,
			Mask:            imageMask,
			ProviderOptions: i.ProviderOptions,
		}
		return provider.BatchV4Request{
			Type:  provider.BatchRequestTypeImage,
			Image: &provider.ImageBatchV4Request{ID: i.ID, ModelID: i.Model, Options: imgOpts},
		}, nil
	default:
		return provider.BatchV4Request{}, &providererrors.InvalidArgumentError{
			Field:   "requests",
			Message: "each request must set exactly one of Text or Image",
		}
	}
}

// withOptionalTimeout derives a child context bounded by timeout when
// non-nil. The returned cancel func is always safe to call (and must be
// called, typically via defer, to release resources even when timeout is
// nil).
func withOptionalTimeout(ctx context.Context, timeout *time.Duration) (context.Context, context.CancelFunc) {
	if timeout == nil {
		return ctx, func() {}
	}
	// TS mergeAbortSignals(abortSignal, getTotalTimeoutMs(timeout)): the
	// call's signal aborts with AbortSignal.timeout's TimeoutError.
	return context.WithTimeoutCause(ctx, *timeout, &TimeoutError{Reason: TimeoutReasonTotal, Err: context.DeadlineExceeded, Timeout: *timeout})
}
