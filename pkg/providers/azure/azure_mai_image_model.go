package azure

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"io"
	"math"
	"mime/multipart"
	stdhttp "net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// MAI rejects either side below 768px; 1024x1024 is its default output.
const (
	azureMaiImageMinSide       = 768
	azureMaiImageDefaultPixels = 1024 * 1024
)

// isMAIImageModel reports whether modelID is served by the MAI image API
// (case-insensitive), mirroring TS isMAIImageModel
// (getAzureModelEntry(modelId)?.requestConfig?.image?.api === 'mai').
func isMAIImageModel(modelID string) bool {
	row, ok := getAzureModelEntry(modelID)
	return ok && row.kind == azureKindMAIImage
}

// AzureImageModelOptions is the parsed providerOptions.azure for azure.Image,
// mirroring TS AzureImageModelOptions. Unknown keys are ignored.
type AzureImageModelOptions struct {
	// API selects the backend: "openai" or "mai". Defaults to "mai" for
	// MAI-Image models and "openai" otherwise.
	API string `json:"api,omitempty"`
	// AutoAspectRatio lets the model pick the output aspect ratio from the
	// prompt and any reference images. MAI-Image-2.6 and MAI-Image-2.7
	// models only.
	AutoAspectRatio *bool `json:"autoAspectRatio,omitempty"`
	// WebGrounding grounds generation in Bing web search results.
	// MAI-Image-2.6 and MAI-Image-2.7 models only.
	WebGrounding *bool `json:"webGrounding,omitempty"`
	// Background is the image background: "transparent" or "opaque" on the
	// MAI image API (MAI-Image-2.7 models); OpenAI image deployments also
	// accept "auto", which the MAI API does not (it is dropped with a
	// warning). TS 3a48c5dca4.
	Background string `json:"background,omitempty"`
}

// parseAzureImageProviderOptions parses providerOptions["azure"] for
// azure.Image, mirroring TS azureImageModelOptions (a non-strict object).
// Each key is `.optional()`, not nullish: a present null is invalid.
func parseAzureImageProviderOptions(providerOptions map[string]interface{}) (AzureImageModelOptions, error) {
	var result AzureImageModelOptions
	raw, ok := providerOptions["azure"]
	if !ok || isNilOption(raw) {
		return result, nil
	}
	m, ok := providerutils.NormalizeProviderOptionsObject(raw)
	if !ok {
		return result, invalidAzureOption("providerOptions.azure", "must be an object")
	}
	if v, ok := m["api"]; ok {
		s, ok := v.(string)
		if !ok || (s != "openai" && s != "mai") {
			return result, invalidAzureOption("providerOptions.azure.api", `must be "openai" or "mai"`)
		}
		result.API = s
	}
	if v, ok := m["background"]; ok {
		s, ok := v.(string)
		if !ok || (s != "transparent" && s != "opaque" && s != "auto") {
			return result, invalidAzureOption("providerOptions.azure.background", `must be "transparent", "opaque" or "auto"`)
		}
		result.Background = s
	}
	for _, key := range []string{"autoAspectRatio", "webGrounding"} {
		v, ok := m[key]
		if !ok {
			continue
		}
		b, ok := v.(bool)
		if !ok {
			return result, invalidAzureOption("providerOptions.azure."+key, "must be a boolean")
		}
		if key == "autoAspectRatio" {
			result.AutoAspectRatio = &b
		} else {
			result.WebGrounding = &b
		}
	}
	return result, nil
}

// azureMaiImageOnlyWarnings returns an "unsupported" warning for each
// MAI-only option that was set, used when a call is routed to the OpenAI
// backend (mirrors TS unsupportedOptionWarnings for the image model).
func azureMaiImageOnlyWarnings(opts AzureImageModelOptions) []types.Warning {
	var warnings []types.Warning
	for _, o := range []struct {
		key string
		set bool
	}{
		{"autoAspectRatio", opts.AutoAspectRatio != nil},
		{"webGrounding", opts.WebGrounding != nil},
	} {
		if o.set {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "providerOptions.azure." + o.key,
				Details: "This option requires the MAI image API.",
			})
		}
	}
	return warnings
}

// azureMaiImageModel calls the MAI image generations and edits endpoints
// (`/mai/v1/images/*`) on Azure AI Foundry, mirroring TS AzureMaiImageModel.
// The API returns one PNG per request and takes width/height, not size.
type azureMaiImageModel struct {
	modelID    string
	url        func(path string) (string, error)
	headers    func(ctx context.Context) (map[string]string, error)
	httpClient *stdhttp.Client
	now        func() time.Time
}

type azureMaiImageResponse struct {
	Created *float64 `json:"created"`
	Size    *string  `json:"size"`
	Usage   *struct {
		// z.number(): a fractional count is kept (in the metadata; the
		// ImageUsage int fields truncate the sums).
		NumInputTextTokens  *float64 `json:"num_input_text_tokens"`
		NumInputImageTokens *float64 `json:"num_input_image_tokens"`
		NumOutputTokens     *float64 `json:"num_output_tokens"`
	} `json:"usage"`
	Data []struct {
		B64JSON string `json:"b64_json"`
	} `json:"data"`
}

type azureMaiImageCallResult struct {
	response azureMaiImageResponse
	headers  map[string]string
}

func (m *azureMaiImageModel) doGenerate(ctx context.Context, opts *provider.ImageGenerateOptions, maiOpts AzureImageModelOptions) (*types.ImageResult, error) {
	currentDate := time.Now()
	if m.now != nil {
		currentDate = m.now()
	}
	warnings := []types.Warning{}

	if opts.Seed != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "seed"})
	}
	if opts.Mask != nil {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "mask",
			Details: "MAI image edits do not support masks.",
		})
	}

	var width, height *float64
	if opts.Size != "" {
		width, height = parseAzureMaiImageSize(opts.Size)
	}
	if opts.Size != "" && opts.AspectRatio != "" {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "aspectRatio",
			Details: "aspectRatio is ignored when size is set.",
		})
	} else if opts.AspectRatio != "" {
		if w, h, ok := azureMaiDimensionsForAspectRatio(opts.AspectRatio); ok {
			width, height = &w, &h
		} else {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "aspectRatio",
				Details: fmt.Sprintf("Invalid aspect ratio: %s.", opts.AspectRatio),
			})
		}
	}

	fields := []azureMaiField{
		{"model", m.modelID},
		{"prompt", opts.Prompt},
	}
	// TS sends { model, prompt, width, height, auto_aspect_ratio, web_grounding,
	// background }.
	jsonBody := providerutils.OrderedMap{
		Keys: []string{"model", "prompt"},
		Vals: map[string]interface{}{"model": m.modelID, "prompt": opts.Prompt},
	}
	addField := func(jsonKey string, value interface{}) {
		formValue := cycleguard.Sprint(value)
		if f, ok := value.(float64); ok {
			// TS String(value) in the form; JSON.stringify writes a
			// non-finite number as null.
			formValue = providerutils.JSNumberString(f)
			if math.IsNaN(f) || math.IsInf(f, 0) {
				value = nil
			}
		}
		fields = append(fields, azureMaiField{jsonKey, formValue})
		jsonBody.Keys = append(jsonBody.Keys, jsonKey)
		jsonBody.Vals[jsonKey] = value
	}
	if width != nil {
		addField("width", *width)
	}
	if height != nil {
		addField("height", *height)
	}
	if maiOpts.AutoAspectRatio != nil {
		addField("auto_aspect_ratio", *maiOpts.AutoAspectRatio)
	}
	if maiOpts.WebGrounding != nil {
		addField("web_grounding", *maiOpts.WebGrounding)
	}
	if maiOpts.Background != "" {
		addField("background", maiOpts.Background)
	}

	// TS resolves requestOptions.headers (the API key or token) once, before
	// it downloads the input files.
	baseHeaders, err := m.headers(ctx)
	if err != nil {
		return nil, err
	}
	var images []azureMaiImageFile
	for _, file := range opts.Files {
		img, err := m.fileToImage(ctx, file, len(images)+1)
		if err != nil {
			return nil, err
		}
		images = append(images, img)
	}

	n := 1
	if opts.N != nil && *opts.N > 1 {
		n = *opts.N
	}
	// The API ignores `n`, so a call reached with n > 1 sends one request per
	// image.
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make([]azureMaiImageCallResult, n)
	// TS Promise.all rejects with the first request to fail; the others are
	// cancelled here, so their context errors must not replace it.
	var firstErr error
	var errOnce sync.Once
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		fail := func(err error) {
			errOnce.Do(func() { firstErr = err })
			cancel()
		}
		// The caller's HTTP client runs here: a panic or a runtime.Goexit
		// in its transport or response body is this request's error
		// (round 118), not the end of the process or a missing result.
		guard.Go("HTTP client call", func() {
			var err error
			results[i], err = m.call(callCtx, baseHeaders, opts.Headers, jsonBody, fields, images)
			if err != nil {
				fail(err)
			}
		}, func(f *guard.Fault) {
			if f != nil {
				fail(f)
			}
			wg.Done()
		})
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}

	var (
		usage                            types.ImageUsage
		hasUsage                         bool
		inTotal, outTotal, totalTotal    float64
		inputSeen, outputSeen, totalSeen bool
		allImages                        [][]byte
		allBase64                        []string
		metadata                         = []map[string]interface{}{}
	)
	for _, r := range results {
		resp := r.response
		var textTokens, imageTokens *float64
		if resp.Usage != nil {
			textTokens, imageTokens = resp.Usage.NumInputTextTokens, resp.Usage.NumInputImageTokens
			input, inputOK := addAzureMaiTokens(textTokens, imageTokens)
			output := resp.Usage.NumOutputTokens
			hasUsage = true
			if inputOK {
				inTotal += input
				inputSeen = true
			}
			if output != nil {
				outTotal += *output
				outputSeen = true
			}
			if inputOK || output != nil {
				totalTotal += input + derefFloat(output)
				totalSeen = true
			}
		}
		for _, d := range resp.Data {
			meta := map[string]interface{}{}
			if resp.Created != nil {
				meta["created"] = *resp.Created
			}
			if resp.Size != nil {
				meta["size"] = *resp.Size
			}
			if textTokens != nil {
				meta["textTokens"] = azureMaiJSNumber(*textTokens)
			}
			if imageTokens != nil {
				meta["imageTokens"] = azureMaiJSNumber(*imageTokens)
			}
			metadata = append(metadata, meta)
			// TS returns b64_json as given; a string that is not base64 stays
			// in Base64Images and its Images entry is nil.
			decoded, err := fileutil.ConvertBase64ToBytes(d.B64JSON)
			if err != nil {
				decoded = nil
			}
			allImages = append(allImages, decoded)
			allBase64 = append(allBase64, d.B64JSON)
		}
	}
	// An empty `data` array is returned empty like TS (core retries and then
	// throws NoImageGeneratedError); allImages[0] below is only read when set.
	usage.ImageCount = len(allImages)
	if hasUsage {
		if inputSeen {
			usage.InputTokens = providerutils.WireInt(inTotal)
		}
		if outputSeen {
			usage.OutputTokens = providerutils.WireInt(outTotal)
		}
		if totalSeen {
			usage.TotalTokens = providerutils.WireInt(totalTotal)
		}
	}

	var firstImage []byte
	var firstBase64 string
	if len(allImages) > 0 {
		firstImage, firstBase64 = allImages[0], allBase64[0]
	}
	return &types.ImageResult{
		Image:        firstImage,
		Images:       allImages,
		Base64Image:  firstBase64,
		Base64Images: allBase64,
		MimeType:     "image/png",
		Usage:        usage,
		Warnings:     warnings,
		ProviderMetadata: map[string]interface{}{
			"azure": map[string]interface{}{"images": metadata},
		},
		Response: &types.ResponseMetadata{
			Timestamp: currentDate,
			ModelID:   m.modelID,
			Headers:   results[0].headers,
		},
	}, nil
}

func derefFloat(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

// addAzureMaiTokens mirrors TS addTokens: undefined only when both are.
func addAzureMaiTokens(a, b *float64) (float64, bool) {
	if a == nil && b == nil {
		return 0, false
	}
	return derefFloat(a) + derefFloat(b), true
}

// azureMaiJSNumber is a metadata token count as the JS number TS reports:
// an int when integral, else the exact fraction.
func azureMaiJSNumber(f float64) interface{} {
	// An int only when it fits the platform int (32-bit included); a larger
	// integral count stays float64, which encodes the same.
	if f == math.Trunc(f) && math.Abs(f) <= 1<<53 && f >= math.MinInt && f <= math.MaxInt {
		return int(f)
	}
	return f
}

type azureMaiField struct{ key, value string }

type azureMaiImageFile struct {
	data      []byte
	mediaType string
	name      string
}

func (m *azureMaiImageModel) fileToImage(ctx context.Context, file provider.ImageFile, index int) (azureMaiImageFile, error) {
	var data []byte
	mediaType := file.MediaType
	if file.Type == "url" {
		result, err := fileutil.DownloadWithMetadata(ctx, file.URL, fileutil.NoTimeoutDownloadOptions())
		if err != nil {
			return azureMaiImageFile{}, err
		}
		data = result.Data
		// TS downloadBlob types the Blob with the response content type.
		if result.ContentType != "" {
			mediaType = result.ContentType
		}
	} else {
		data = file.Data
	}
	ext := "png"
	// TS checks blob.type, which the Blob constructor ASCII-lowercases.
	if providerutils.FormDataBlobType(mediaType) == "image/jpeg" {
		ext = "jpg"
	}
	return azureMaiImageFile{data: data, mediaType: mediaType, name: fmt.Sprintf("image-%d.%s", index, ext)}, nil
}

func (m *azureMaiImageModel) call(ctx context.Context, baseHeaders, extra map[string]string, jsonBody providerutils.OrderedMap, fields []azureMaiField, images []azureMaiImageFile) (azureMaiImageCallResult, error) {
	path := "/images/generations"
	if len(images) > 0 {
		path = "/images/edits"
	}
	urlStr, err := m.url(path)
	if err != nil {
		return azureMaiImageCallResult{}, err
	}
	var body io.Reader
	contentType := "application/json"
	if len(images) > 0 {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		for _, f := range fields {
			if err := providerutils.WriteFormDataField(w, f.key, f.value); err != nil {
				return azureMaiImageCallResult{}, err
			}
		}
		for _, img := range images {
			part, err := providerutils.CreateFormDataFile(w, "image", img.name, img.mediaType)
			if err != nil {
				return azureMaiImageCallResult{}, err
			}
			if _, err := part.Write(img.data); err != nil {
				return azureMaiImageCallResult{}, err
			}
		}
		if err := w.Close(); err != nil {
			return azureMaiImageCallResult{}, err
		}
		body = &buf
		contentType = w.FormDataContentType()
	} else {
		raw, err := jsonstr.StdMarshalRecovering(jsonBody)
		if err != nil {
			return azureMaiImageCallResult{}, err
		}
		body = bytes.NewReader(raw)
	}

	req, err := stdhttp.NewRequestWithContext(ctx, stdhttp.MethodPost, urlStr, body)
	if err != nil {
		return azureMaiImageCallResult{}, err
	}
	// TS postJsonToApi / postFormDataToApi append the runtime user-agent tag.
	for k, v := range providerutils.WithUserAgentSuffix(internalhttp.MergeHeaders(baseHeaders, extra), providerutils.RuntimeEnvironmentUserAgent()) {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", contentType)

	resp, err := internalhttp.WithFetchRedirects(m.httpClient).Do(req)
	if err != nil {
		// TS handleFetchError: abort and timeout unchanged, a rejected fetch
		// wrapper unchanged, else the retryable "Cannot connect to API" error.
		return azureMaiImageCallResult{}, internalhttp.TransportErrorCtx(req.Context(), err)
	}
	var respBody []byte
	// The read of the caller's body is guarded too: a Read that panics must not
	// skip the Close below (the old defer closed the body while it unwound).
	readFault := guard.Call("HTTP client call", func() {
		respBody, err = fileutil.ReadResponseWithSizeLimit(resp, urlStr, fileutil.DefaultMaxDownloadSize)
	})
	// The body belongs to the caller's http.Client: its Close is the caller's
	// code, so it is a guarded call after the read, not a defer that would unwind
	// with the fault of this goroutine. A panic of it is this request's failure
	// (it was, as a panic out of the deferred call), named like the goroutine's own
	// fault.
	closeFault := guard.Call("HTTP client call", func() { resp.Body.Close() }) //nolint:errcheck
	if readFault != nil {
		return azureMaiImageCallResult{}, readFault
	}
	if closeFault != nil {
		return azureMaiImageCallResult{}, closeFault
	}
	if err != nil {
		return azureMaiImageCallResult{}, err
	}
	headers := providerutils.ExtractHeaders(resp.Header)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return azureMaiImageCallResult{}, azureMaiImageAPIErrorText(resp.StatusCode, fileutil.ResponseStatusText(resp), headers, respBody)
	}
	respBody = []byte(textdecode.UTF8(respBody)) // TS response.text(): BOM dropped, invalid UTF-8 replaced
	if err := providerutils.MediaResponseValidator("azure.image", providerutils.SchemaAzureMAIImage)(resp.StatusCode, resp.Header, respBody); err != nil {
		return azureMaiImageCallResult{}, err
	}
	var parsed azureMaiImageResponse
	if err := providerutils.UnmarshalChunk(respBody, &parsed); err != nil {
		invalid := providererrors.NewProviderError("azure.image", resp.StatusCode, "", "Invalid JSON response", err)
		_, invalid.ResponseHeaders, _ = (&internalhttp.HTTPStatusError{Headers: resp.Header}).HTTPStatusDetails() // TS APICallError responseHeaders / responseBody
		invalid.ResponseBody = string(respBody)
		return azureMaiImageCallResult{}, invalid
	}
	return azureMaiImageCallResult{response: parsed, headers: headers}, nil
}

// azureMaiImageAPIError builds the error for a non-2xx MAI image response:
// the JSON error message when present, else the HTTP status text with the
// raw body preserved.
func azureMaiImageAPIError(status int, headers map[string]string, body []byte) error {
	message := stdhttp.StatusText(status)
	if message == "" {
		message = "Azure MAI image request failed with status " + strconv.Itoa(status) + "."
	}
	return azureMaiImageAPIErrorText(status, message, headers, body)
}

// azureMaiImageAPIErrorText is azureMaiImageAPIError with the response's
// reason phrase (TS response.statusText) as the off-schema message.
func azureMaiImageAPIErrorText(status int, statusText string, headers map[string]string, body []byte) error {
	body = []byte(textdecode.UTF8(body)) // TS response.text()
	message := statusText
	var data interface{}
	// TS maiErrorSchema: { error: { code?: string | number | null, message:
	// string } }; a body that fails it gets the status text.
	var parsed struct {
		Error *struct {
			Code    json.RawMessage `json:"code"`
			Message *string         `json:"message"`
		} `json:"error"`
	}
	if len(body) > 0 && securejson.Unmarshal(body, &parsed) == nil && parsed.Error != nil && parsed.Error.Message != nil &&
		azureMaiErrorCodeValid(parsed.Error.Code) {
		message = *parsed.Error.Message
		// TS APICallError.data: the maiErrorSchema output.
		var raw map[string]interface{}
		_ = securejson.Unmarshal(body, &raw)
		data = map[string]interface{}{"error": providerutils.PickSchemaKeys(raw["error"], "code", "message")}
	}
	return &providererrors.ProviderError{
		Provider:        "azure.image",
		StatusCode:      status,
		Message:         message,
		ResponseHeaders: headers,
		ResponseBody:    string(body),
		Data:            data,
	}
}

// azureMaiErrorCodeValid is z.union([z.string(), z.number()]).nullish().
func azureMaiErrorCodeValid(code json.RawMessage) bool {
	if len(code) == 0 || string(code) == "null" {
		return true
	}
	var v interface{}
	if jsonexact.Unmarshal(code, &v) != nil {
		return false
	}
	switch x := v.(type) {
	case string:
		return true
	case float64:
		// z.number() rejects the Infinity JSON.parse reads for 1e400.
		return !math.IsInf(x, 0)
	}
	return false
}

// parseAzureMaiImageSize is TS parseSize: const [width, height] =
// size.split('x').map(Number). A part that is not a JS number is NaN, and a
// size without "x" has no height (undefined).
func parseAzureMaiImageSize(size string) (width, height *float64) {
	parts := strings.Split(size, "x")
	dims := make([]float64, len(parts))
	for i, part := range parts {
		f, ok := providerutils.JSNumber(part)
		if !ok {
			f = math.NaN()
		}
		dims[i] = f
	}
	width = &dims[0]
	if len(dims) > 1 {
		height = &dims[1]
	}
	return width, height
}

// azureMaiDimensionsForAspectRatio keeps the default 1024x1024 pixel budget,
// raising the short side to 768, mirroring TS dimensionsForAspectRatio
// (float math, so an infinite part gives the non-finite sizes TS sends as
// null).
func azureMaiDimensionsForAspectRatio(aspectRatio string) (float64, float64, bool) {
	// TS const [w, h] = aspectRatio.split(':').map(Number).
	parts := strings.Split(aspectRatio, ":")
	if len(parts) < 2 {
		return 0, 0, false
	}
	w, okW := providerutils.JSNumber(parts[0])
	h, okH := providerutils.JSNumber(parts[1])
	if !okW || !okH || !(w > 0 && h > 0) {
		return 0, 0, false
	}

	ratio := w / h
	width := math.Sqrt(azureMaiImageDefaultPixels * ratio)
	height := width / ratio
	if math.Min(width, height) < azureMaiImageMinSide {
		if width < height {
			width, height = azureMaiImageMinSide, azureMaiImageMinSide/ratio
		} else {
			width, height = azureMaiImageMinSide*ratio, azureMaiImageMinSide
		}
	}
	floor16 := func(v float64) float64 { return math.Floor(v/16+1e-9) * 16 }
	// JS Math.max(768, x) is NaN for NaN x (Go's math.Max agrees).
	return math.Max(azureMaiImageMinSide, floor16(width)), math.Max(azureMaiImageMinSide, floor16(height)), true
}
