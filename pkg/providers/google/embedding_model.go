package google

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"math"
	"net/http"
	"reflect"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/gemini"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// EmbeddingPart is implemented by TextEmbeddingPart and ImageEmbeddingPart.
// The unexported marker method seals the interface within this package.
type EmbeddingPart interface {
	embeddingPart()
}

// TextEmbeddingPart is a text part for multimodal embedding.
type TextEmbeddingPart struct {
	Text string
}

func (TextEmbeddingPart) embeddingPart() {}

// ImageEmbeddingPart is an image part for multimodal embedding.
type ImageEmbeddingPart struct {
	// MimeType is the MIME type of the image (e.g., "image/jpeg").
	MimeType string
	// Data is the raw image bytes.
	Data []byte
}

func (ImageEmbeddingPart) embeddingPart() {}

type rawInlineDataEmbeddingPart struct {
	MimeType string
	Data     string
}

func (rawInlineDataEmbeddingPart) embeddingPart() {}

// FileDataEmbeddingPart is a provider-reference file part for multimodal embedding.
// It maps to the Google API's `fileData` shape.
type FileDataEmbeddingPart struct {
	// MimeType is the MIME type of the file (e.g. "application/pdf", "image/png").
	MimeType string
	// FileURI is the provider reference URI returned by the Google Files API.
	FileURI string
}

func (FileDataEmbeddingPart) embeddingPart() {}

// GoogleEmbeddingProviderOptions contains Google-specific options for embedding.
type GoogleEmbeddingProviderOptions struct {
	// Parts provides additional multimodal content parts alongside the text input.
	// Each element corresponds to a single embedding value and is appended to that
	// value's content.parts in the API request.
	Parts []EmbeddingPart

	// Content provides TypeScript-compatible per-value multimodal content. Each
	// entry corresponds to the embedding value at the same index. A nil entry is
	// text-only; a non-nil entry must contain at least one part.
	Content [][]EmbeddingPart

	// OutputDimensionality optionally truncates the embedding vector length.
	OutputDimensionality *int

	// TaskType maps to the Google embedding taskType request field.
	TaskType string

	outputDimensionality interface{}
}

// EmbeddingModel implements the provider.EmbeddingModel interface for Google
type EmbeddingModel struct {
	provider *Provider
	modelID  string
}

// NewEmbeddingModel creates a new Google embedding model
func NewEmbeddingModel(provider *Provider, modelID string) *EmbeddingModel {
	return &EmbeddingModel{
		provider: provider,
		modelID:  modelID,
	}
}

// SpecificationVersion returns the specification version
func (m *EmbeddingModel) SpecificationVersion() string {
	return "v4"
}

// Provider returns the provider name
func (m *EmbeddingModel) Provider() string {
	return m.provider.Name()
}

// ModelID returns the model ID
func (m *EmbeddingModel) ModelID() string {
	return m.modelID
}

// MaxEmbeddingsPerCall returns the maximum number of embeddings per call.
// The Gemini batchEmbedContents endpoint accepts at most 100 requests; this
// matches the TS SDK's GoogleEmbeddingModel.maxEmbeddingsPerCall. ai.EmbedMany
// automatically splits larger inputs into batches of this size.
func (m *EmbeddingModel) MaxEmbeddingsPerCall() int {
	return 100
}

// TransformEmbeddingProviderOptions implements
// provider.EmbeddingModelProviderOptionsTransformer. When the "google"
// provider options carry per-value multimodal Content, it validates that the
// content length matches the full EmbedMany input and slices it to the batch
// [StartIndex:EndIndex] so each batch keeps value/content alignment.
// Other option shapes are returned unchanged; schema validation is left to
// DoEmbed/DoEmbedMany (after middleware transforms options).
func (m *EmbeddingModel) TransformEmbeddingProviderOptions(_ context.Context, input provider.EmbeddingProviderOptionsTransformInput) (map[string]interface{}, error) {
	return transformGoogleEmbeddingProviderOptions(input)
}

func transformGoogleEmbeddingProviderOptions(input provider.EmbeddingProviderOptionsTransformInput) (map[string]interface{}, error) {
	raw, ok := input.ProviderOptions["google"]
	if !ok || isNilOption(raw) {
		return input.ProviderOptions, nil
	}
	checkLength := func(n int) error {
		if n != len(input.Values) {
			return fmt.Errorf("The number of multimodal content entries (%d) must match the number of values (%d).", n, len(input.Values)) //nolint:staticcheck // matches TS SDK's exact error text
		}
		return nil
	}
	var sliced interface{}
	switch v := raw.(type) {
	case GoogleEmbeddingProviderOptions:
		if v.Content == nil {
			return input.ProviderOptions, nil
		}
		if err := checkLength(len(v.Content)); err != nil {
			return nil, err
		}
		v.Content = v.Content[input.StartIndex:input.EndIndex]
		sliced = v
	case *GoogleEmbeddingProviderOptions:
		if v == nil || v.Content == nil {
			return input.ProviderOptions, nil
		}
		if err := checkLength(len(v.Content)); err != nil {
			return nil, err
		}
		cp := *v
		cp.Content = cp.Content[input.StartIndex:input.EndIndex]
		sliced = &cp
	case map[string]interface{}:
		content, ok := v["content"]
		if !ok || content == nil {
			return input.ProviderOptions, nil
		}
		rv := reflect.ValueOf(content)
		if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
			return input.ProviderOptions, nil
		}
		if err := checkLength(rv.Len()); err != nil {
			return nil, err
		}
		cp := make(map[string]interface{}, len(v))
		for k, val := range v {
			cp[k] = val
		}
		cp["content"] = rv.Slice(input.StartIndex, input.EndIndex).Interface()
		sliced = cp
	default:
		return input.ProviderOptions, nil
	}
	out := make(map[string]interface{}, len(input.ProviderOptions))
	for k, val := range input.ProviderOptions {
		out[k] = val
	}
	out["google"] = sliced
	return out, nil
}

// SupportsParallelCalls returns whether parallel calls are supported
func (m *EmbeddingModel) SupportsParallelCalls() bool {
	return true
}

// DoEmbed performs embedding for a single input
func (m *EmbeddingModel) DoEmbed(ctx context.Context, input string, opts *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
	if opts == nil {
		opts = &provider.EmbedModelOptions{}
	}
	if opts != nil {
		if err := providerutils.CheckOptionCycle("google", opts.ProviderOptions["google"]); err != nil {
			return nil, err
		}
	}
	googleOpts, err := parseEmbeddingProviderOptions(opts)
	if err != nil {
		return nil, err
	}
	contentParts, err := embeddingPartsForValue(input, 0, 1, googleOpts)
	if err != nil {
		return nil, err
	}
	reqBody := map[string]interface{}{
		"model": fmt.Sprintf("models/%s", m.modelID),
		"content": map[string]interface{}{
			"parts": contentParts,
		},
	}
	addEmbeddingModelOptions(reqBody, googleOpts)
	path := fmt.Sprintf("/models/%s:embedContent", m.modelID)

	var response googleEmbeddingResponse
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: googleValidator(zGoogleSingleEmbedding),
		Method:           http.MethodPost,
		Path:             path,
		Body:             reqBody,
		Headers:          optsHeaders(opts),
	}, &response)
	if err != nil {
		return nil, m.handleError(err)
	}

	// TS returns `embeddings: [response.embedding.values]` (the schema
	// requires the values array; an empty one is returned as is) and
	// `usage: undefined`.
	var embedding []float64
	if response.Embedding != nil {
		embedding = response.Embedding.Values
		if embedding == nil {
			embedding = []float64{}
		}
	}

	return &types.EmbeddingResult{
		Embedding: embedding,
		Usage:     types.EmbeddingUsage{},
		Response:  types.EmbeddingResponse{Headers: providerutils.ExtractHeaders(httpResp.Headers), Body: json.RawMessage(httpResp.Body)},
	}, nil
}

// DoEmbedMany performs embedding for multiple inputs in a batch
func (m *EmbeddingModel) DoEmbedMany(ctx context.Context, inputs []string, opts *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
	if opts == nil {
		opts = &provider.EmbedModelOptions{}
	}
	if opts != nil {
		if err := providerutils.CheckOptionCycle("google", opts.ProviderOptions["google"]); err != nil {
			return nil, err
		}
	}
	googleOpts, err := parseEmbeddingProviderOptions(opts)
	if err != nil {
		return nil, err
	}
	if len(inputs) > m.MaxEmbeddingsPerCall() {
		return nil, &providererrors.TooManyEmbeddingValuesForCallError{
			Provider:             m.Provider(),
			ModelID:              m.modelID,
			MaxEmbeddingsPerCall: m.MaxEmbeddingsPerCall(),
			Values:               inputs,
		}
	}
	if len(inputs) == 1 {
		one, err := m.DoEmbed(ctx, inputs[0], opts)
		if err != nil {
			return nil, err
		}
		return &types.EmbeddingsResult{
			Embeddings: [][]float64{one.Embedding},
			Usage:      one.Usage,
			Warnings:   one.Warnings,
			Responses:  []types.EmbeddingResponse{one.Response},
		}, nil
	}

	if googleOpts.Content != nil && len(googleOpts.Content) != len(inputs) {
		return nil, fmt.Errorf("The number of multimodal content entries (%d) must match the number of values (%d).", len(googleOpts.Content), len(inputs)) //nolint:staticcheck // matches TS SDK's exact error text
	}
	requests := make([]map[string]interface{}, 0, len(inputs))
	for i, input := range inputs {
		parts, err := embeddingPartsForValue(input, i, len(inputs), googleOpts)
		if err != nil {
			return nil, err
		}
		request := map[string]interface{}{
			"model": fmt.Sprintf("models/%s", m.modelID),
			"content": map[string]interface{}{
				"role":  "user",
				"parts": parts,
			},
		}
		addEmbeddingModelOptions(request, googleOpts)
		requests = append(requests, request)
	}

	reqBody := map[string]interface{}{"requests": requests}
	path := fmt.Sprintf("/models/%s:batchEmbedContents", m.modelID)

	var response googleBatchEmbeddingResponse
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: googleValidator(zGoogleBatchEmbedding),
		Method:           http.MethodPost,
		Path:             path,
		Body:             reqBody,
		Headers:          optsHeaders(opts),
	}, &response)
	if err != nil {
		return nil, m.handleError(err)
	}
	// TS maps `response.embeddings.map(item => item.values)` without
	// checking the count or the values (embedMany compares the count with
	// the values) and returns `usage: undefined`.
	embeddings := make([][]float64, len(response.Embeddings))
	for i, item := range response.Embeddings {
		embeddings[i] = item.Values
		if embeddings[i] == nil {
			embeddings[i] = []float64{}
		}
	}

	return &types.EmbeddingsResult{
		Embeddings: embeddings,
		Usage:      types.EmbeddingUsage{},
		Responses:  []types.EmbeddingResponse{{Headers: providerutils.ExtractHeaders(httpResp.Headers), Body: json.RawMessage(httpResp.Body)}},
	}, nil
}

// DoEmbedParts performs embedding for a single input with optional multimodal parts.
// The text parameter provides the primary text content; parts provides additional
// content (e.g. an image) to embed alongside it.
func (m *EmbeddingModel) DoEmbedParts(ctx context.Context, text string, parts []EmbeddingPart) (*types.EmbeddingResult, error) {
	apiParts, err := buildEmbeddingAPIParts(text, parts)
	if err != nil {
		return nil, err
	}

	reqBody := map[string]interface{}{
		"model": fmt.Sprintf("models/%s", m.modelID),
		"content": map[string]interface{}{
			"parts": apiParts,
		},
	}
	path := fmt.Sprintf("/models/%s:embedContent", m.modelID)

	var response googleEmbeddingResponse
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		ValidateResponse: googleValidator(zGoogleSingleEmbedding),
		Method:           http.MethodPost,
		Path:             path,
		Body:             reqBody,
	}, &response)
	if err != nil {
		return nil, m.handleError(err)
	}

	if response.Embedding == nil || len(response.Embedding.Values) == 0 {
		return nil, fmt.Errorf("no embedding data in response")
	}

	return &types.EmbeddingResult{
		Embedding: response.Embedding.Values,
		Usage:     types.EmbeddingUsage{},
		Response:  types.EmbeddingResponse{Headers: providerutils.ExtractHeaders(httpResp.Headers), Body: json.RawMessage(httpResp.Body)},
	}, nil
}

// buildEmbeddingAPIParts converts a text string plus optional EmbeddingParts to the
// list of content.parts expected by the Google embedContent API.
func buildEmbeddingAPIParts(text string, parts []EmbeddingPart) ([]map[string]interface{}, error) {
	apiParts := []map[string]interface{}{
		{"text": text},
	}
	extra, err := embeddingAPIParts(parts)
	if err != nil {
		return nil, err
	}
	apiParts = append(apiParts, extra...)
	return apiParts, nil
}

func embeddingAPIParts(parts []EmbeddingPart) ([]map[string]interface{}, error) {
	apiParts := make([]map[string]interface{}, 0, len(parts))
	for _, p := range parts {
		switch v := p.(type) {
		case TextEmbeddingPart:
			apiParts = append(apiParts, map[string]interface{}{"text": v.Text})
		case ImageEmbeddingPart:
			if v.MimeType == "" {
				return nil, fmt.Errorf("image embedding part mime type cannot be empty")
			}
			if len(v.Data) == 0 {
				return nil, fmt.Errorf("image embedding part data cannot be empty")
			}
			apiParts = append(apiParts, map[string]interface{}{
				"inlineData": map[string]interface{}{
					"mimeType": v.MimeType,
					"data":     base64.StdEncoding.EncodeToString(v.Data),
				},
			})
		case rawInlineDataEmbeddingPart:
			if v.MimeType == "" {
				return nil, fmt.Errorf("inlineData embedding part mime type cannot be empty")
			}
			if v.Data == "" {
				return nil, fmt.Errorf("inlineData embedding part data cannot be empty")
			}
			apiParts = append(apiParts, map[string]interface{}{
				"inlineData": map[string]interface{}{
					"mimeType": v.MimeType,
					"data":     v.Data,
				},
			})
		case FileDataEmbeddingPart:
			if v.MimeType == "" {
				return nil, fmt.Errorf("fileData embedding part mime type cannot be empty")
			}
			if v.FileURI == "" {
				return nil, fmt.Errorf("fileData embedding part file URI cannot be empty")
			}
			apiParts = append(apiParts, map[string]interface{}{
				"fileData": map[string]interface{}{
					"mimeType": v.MimeType,
					"fileUri":  v.FileURI,
				},
			})
		}
	}
	return apiParts, nil
}

func embeddingPartsForValue(text string, index, valueCount int, opts GoogleEmbeddingProviderOptions) ([]map[string]interface{}, error) {
	if opts.Content != nil {
		if len(opts.Content) != valueCount {
			return nil, fmt.Errorf("The number of multimodal content entries (%d) must match the number of values (%d).", len(opts.Content), valueCount) //nolint:staticcheck // matches TS SDK's exact error text
		}
		textParts := make([]map[string]interface{}, 0, 1+len(opts.Content[index]))
		if text != "" {
			textParts = append(textParts, map[string]interface{}{"text": text})
		}
		if opts.Content[index] == nil {
			if len(textParts) == 0 {
				textParts = append(textParts, map[string]interface{}{"text": text})
			}
			return textParts, nil
		}
		if len(opts.Content[index]) == 0 {
			return nil, fmt.Errorf("google embedding content entry %d must contain at least one part or be nil", index)
		}
		extra, err := embeddingAPIParts(opts.Content[index])
		if err != nil {
			return nil, err
		}
		return append(textParts, extra...), nil
	}
	return buildEmbeddingAPIParts(text, opts.Parts)
}

func addEmbeddingModelOptions(body map[string]interface{}, opts GoogleEmbeddingProviderOptions) {
	if opts.outputDimensionality != nil {
		body["outputDimensionality"] = opts.outputDimensionality
	} else if opts.OutputDimensionality != nil {
		body["outputDimensionality"] = *opts.OutputDimensionality
	}
	if opts.TaskType != "" {
		body["taskType"] = opts.TaskType
	}
}

// parseEmbeddingProviderOptions parses the google provider options and falls
// back to the top-level dimensions setting for outputDimensionality when the
// provider option is unset (TS #22338).
func parseEmbeddingProviderOptions(opts *provider.EmbedModelOptions) (GoogleEmbeddingProviderOptions, error) {
	out, err := parseEmbeddingProviderOptionsRaw(opts)
	if err != nil {
		// TS parseProviderOptions: InvalidArgumentError "invalid google
		// provider options" wrapping the schema failure.
		return out, invalidGoogleFilesOptions(err)
	}
	if out.OutputDimensionality == nil && out.outputDimensionality == nil && opts != nil && opts.Dimensions != nil {
		d := *opts.Dimensions
		out.OutputDimensionality = &d
		out.outputDimensionality = d
	}
	return out, nil
}

func parseEmbeddingProviderOptionsRaw(opts *provider.EmbedModelOptions) (GoogleEmbeddingProviderOptions, error) {
	if opts == nil || opts.ProviderOptions == nil {
		return GoogleEmbeddingProviderOptions{}, nil
	}
	raw, ok := opts.ProviderOptions["google"]
	if !ok || isNilOption(raw) {
		return GoogleEmbeddingProviderOptions{}, nil
	}
	switch v := raw.(type) {
	case GoogleEmbeddingProviderOptions:
		if err := validateEmbeddingProviderOptions(v); err != nil {
			return GoogleEmbeddingProviderOptions{}, err
		}
		if v.OutputDimensionality != nil {
			v.outputDimensionality = *v.OutputDimensionality
		}
		return v, nil
	case *GoogleEmbeddingProviderOptions:
		if v == nil {
			return GoogleEmbeddingProviderOptions{}, nil
		}
		if err := validateEmbeddingProviderOptions(*v); err != nil {
			return GoogleEmbeddingProviderOptions{}, err
		}
		out := *v
		if out.OutputDimensionality != nil {
			out.outputDimensionality = *out.OutputDimensionality
		}
		return out, nil
	case map[string]interface{}:
		return parseEmbeddingOptionsMap(withoutFuncMembers(v))
	default:
		// Typed-option ruling: another Go-typed object (map[string]string, a
		// struct) is read in its JSON form.
		if m, isMap := providerutils.NormalizeOptionsJSON(map[string]interface{}{"google": raw})["google"].(map[string]interface{}); isMap {
			return parseEmbeddingOptionsMap(m)
		}
		return GoogleEmbeddingProviderOptions{}, cycleguard.Errorf("google embedding provider options must be GoogleEmbeddingProviderOptions or map[string]interface{}, got %T", raw)
	}
}

// withoutFuncMembers leaves out the func and chan members of the options (a
// typed nil of either too), as JSON.stringify does, so one such member does
// not fail the call or discard the other options (round 116 verify, class
// "a func / chan member of provider options is omitted"). Other members stay
// as given: the readers below take typed content parts as they are.
func withoutFuncMembers(raw map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(raw))
	for k, v := range raw {
		if v != nil {
			if kind := reflect.ValueOf(v).Kind(); kind == reflect.Func || kind == reflect.Chan {
				continue
			}
		}
		out[k] = v
	}
	return out
}

func parseEmbeddingOptionsMap(raw map[string]interface{}) (GoogleEmbeddingProviderOptions, error) {
	var opts GoogleEmbeddingProviderOptions
	if v, ok := raw["outputDimensionality"]; ok {
		// z.number(): every Go integer kind, or a finite float (sent as is).
		rv := reflect.ValueOf(v)
		switch {
		case v == nil:
			return opts, fmt.Errorf("google embedding outputDimensionality must be a number")
		case rv.Kind() >= reflect.Int && rv.Kind() <= reflect.Int64:
			i := int(rv.Int())
			opts.OutputDimensionality = &i
			opts.outputDimensionality = v
		case rv.Kind() >= reflect.Uint && rv.Kind() <= reflect.Uint64:
			i := int(rv.Uint())
			opts.OutputDimensionality = &i
			opts.outputDimensionality = v
		case rv.Kind() == reflect.Float32 || rv.Kind() == reflect.Float64:
			if f := rv.Float(); math.IsNaN(f) || math.IsInf(f, 0) {
				return opts, fmt.Errorf("google embedding outputDimensionality must be a number")
			}
			opts.outputDimensionality = v
		default:
			return opts, fmt.Errorf("google embedding outputDimensionality must be a number")
		}
	}
	if v, ok := raw["taskType"]; ok {
		task, ok := v.(string)
		if !ok {
			return opts, fmt.Errorf("google embedding taskType must be a string")
		}
		if !validGoogleEmbeddingTaskType(task) {
			return opts, fmt.Errorf("google embedding taskType %q is not supported", task)
		}
		opts.TaskType = task
	}
	if v, ok := raw["content"]; ok {
		content, err := parseEmbeddingContent(v)
		if err != nil {
			return opts, err
		}
		opts.Content = content
	}
	return opts, nil
}

func validateEmbeddingProviderOptions(opts GoogleEmbeddingProviderOptions) error {
	if opts.TaskType != "" && !validGoogleEmbeddingTaskType(opts.TaskType) {
		return fmt.Errorf("google embedding taskType %q is not supported", opts.TaskType)
	}
	for i, parts := range opts.Content {
		if parts != nil && len(parts) == 0 {
			return fmt.Errorf("google embedding content entry %d must contain at least one part or be nil", i)
		}
	}
	return nil
}

func validGoogleEmbeddingTaskType(task string) bool {
	switch task {
	case "SEMANTIC_SIMILARITY", "CLASSIFICATION", "CLUSTERING", "RETRIEVAL_DOCUMENT", "RETRIEVAL_QUERY", "QUESTION_ANSWERING", "FACT_VERIFICATION", "CODE_RETRIEVAL_QUERY":
		return true
	default:
		return false
	}
}

func parseEmbeddingContent(raw interface{}) ([][]EmbeddingPart, error) {
	// TS parses the JSON value: Go-typed lists ([][]interface{},
	// []map[string]interface{} parts) read like their JSON form.
	values, ok := embeddingAnySlice(raw)
	if !ok {
		if typed, ok := raw.([][]EmbeddingPart); ok {
			return typed, nil
		}
		return nil, fmt.Errorf("google embedding content must be an array")
	}
	out := make([][]EmbeddingPart, len(values))
	for i, entry := range values {
		if entry == nil {
			continue
		}
		items, ok := embeddingAnySlice(entry)
		if !ok {
			return nil, fmt.Errorf("google embedding content entry %d must be an array or nil", i)
		}
		if len(items) == 0 {
			return nil, fmt.Errorf("google embedding content entry %d must contain at least one part or be nil", i)
		}
		parts := make([]EmbeddingPart, 0, len(items))
		for _, item := range items {
			part, err := parseEmbeddingContentPart(item)
			if err != nil {
				return nil, fmt.Errorf("google embedding content entry %d: %w", i, err)
			}
			parts = append(parts, part)
		}
		out[i] = parts
	}
	return out, nil
}

// embeddingAnySlice returns a list value's elements: a []interface{} as is,
// any other slice element by element (a [][]EmbeddingPart is handled by the
// caller first). A typed slice's []EmbeddingPart entries keep their parts.
func embeddingAnySlice(v interface{}) ([]interface{}, bool) {
	if list, ok := v.([]interface{}); ok {
		return list, true
	}
	if parts, ok := v.([]EmbeddingPart); ok {
		out := make([]interface{}, len(parts))
		for i, p := range parts {
			out[i] = p
		}
		return out, true
	}
	rv := reflect.ValueOf(v)
	if v == nil || rv.Kind() != reflect.Slice {
		return nil, false
	}
	out := make([]interface{}, rv.Len())
	for i := range out {
		out[i] = rv.Index(i).Interface()
	}
	return out, true
}

func parseEmbeddingContentPart(raw interface{}) (EmbeddingPart, error) {
	if part, ok := raw.(EmbeddingPart); ok {
		switch part.(type) {
		case TextEmbeddingPart, ImageEmbeddingPart, FileDataEmbeddingPart:
			return part, nil
		}
	}
	if m, ok := raw.(map[string]interface{}); ok {
		// Nested Go-typed values (a map[string]string inlineData) read like
		// their JSON form.
		optsChecked1, optsErr1 := providerutils.NormalizeOptionsJSONChecked(m)
		if optsErr1 != nil {
			return nil, optsErr1
		}
		raw = optsChecked1
	} else if rv := reflect.ValueOf(raw); raw != nil && rv.Kind() == reflect.Map && rv.Type().Key().Kind() == reflect.String {
		if b, err := jsonstr.StdMarshalOmittingUnsupported(raw); err == nil {
			var normalized map[string]interface{}
			if json.Unmarshal(b, &normalized) == nil {
				raw = normalized
			}
		}
	}
	switch v := raw.(type) {
	case TextEmbeddingPart, ImageEmbeddingPart, FileDataEmbeddingPart:
		return v.(EmbeddingPart), nil
	case map[string]interface{}:
		if text, ok := v["text"]; ok {
			s, ok := text.(string)
			if !ok {
				return nil, fmt.Errorf("text part text must be a string")
			}
			return TextEmbeddingPart{Text: s}, nil
		}
		if inline, ok := v["inlineData"].(map[string]interface{}); ok {
			mime, _ := inline["mimeType"].(string)
			data, _ := inline["data"].(string)
			if mime == "" || data == "" {
				return nil, fmt.Errorf("inlineData part requires mimeType and data")
			}
			return rawInlineDataEmbeddingPart{MimeType: mime, Data: data}, nil
		}
		if fileData, ok := v["fileData"].(map[string]interface{}); ok {
			mime, _ := fileData["mimeType"].(string)
			uri, _ := fileData["fileUri"].(string)
			if mime == "" || uri == "" {
				return nil, fmt.Errorf("fileData part requires mimeType and fileUri")
			}
			return FileDataEmbeddingPart{MimeType: mime, FileURI: uri}, nil
		}
	}
	return nil, cycleguard.Errorf("unsupported embedding content part %T", raw)
}

// handleError converts various errors to provider errors
func (m *EmbeddingModel) handleError(err error) error {
	if providerutils.IsInvalidJSONResponse(err) {
		return err // TS createJsonResponseHandler failure is an APICallError as is
	}
	if cause, ok := internalhttp.FetchRejectionCause(err); ok {
		return cause // TS: a rejected fetch wrapper or headers() resolution is returned unchanged
	}
	if noResp, ok := internalhttp.NoResponseError(err); ok {
		return noResp // TS handleFetchError: an abort or timeout is returned unchanged
	}
	var loadKeyErr *providererrors.LoadAPIKeyError
	if errwalk.AsTarget(err, &loadKeyErr) {
		return err // TS throws LoadAPIKeyError unwrapped
	}
	var statusErr *internalhttp.HTTPStatusError
	if errwalk.AsTarget(err, &statusErr) {
		// Preserve the HTTP status and headers so retries follow the TS
		// APICallError semantics (429/5xx retryable, retry-after).
		return gemini.GoogleHTTPError("google", statusErr.StatusCode, statusErr.Headers, statusErr.Body, err)
	}
	return providererrors.NewProviderError("google", 0, "", err.Error(), err)
}

// optsHeaders extracts the Headers map from EmbedModelOptions (nil-safe).
func optsHeaders(opts *provider.EmbedModelOptions) map[string]string {
	if opts == nil {
		return nil
	}
	return opts.Headers
}

// googleEmbeddingResponse represents the Google embeddings API response
type googleEmbeddingResponse struct {
	Embedding *struct {
		Values []float64 `json:"values"`
	} `json:"embedding"`
}

type googleBatchEmbeddingResponse struct {
	Embeddings []struct {
		Values []float64 `json:"values"`
	} `json:"embeddings"`
}
