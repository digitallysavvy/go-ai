package prodia

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"net/http"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// ProdiaVideoModel implements the provider.VideoModelV3 interface for the
// Prodia Wan 2.2 Lightning text-to-video and image-to-video models.
//
// MaxVideosPerCall is 1 — the Prodia API generates one video per request.
// For text-to-video (txt2vid) the request body is JSON.
// For image-to-video (img2vid) the request body is multipart/form-data.
type ProdiaVideoModel struct {
	prov    *Provider
	modelID string
}

// NewVideoModel creates a new ProdiaVideoModel for the given model ID.
func NewVideoModel(prov *Provider, modelID string) *ProdiaVideoModel {
	return &ProdiaVideoModel{prov: prov, modelID: modelID}
}

// SpecificationVersion returns "v4" to match the TypeScript Prodia video model.
func (m *ProdiaVideoModel) SpecificationVersion() string { return "v4" }

// Provider returns the provider identifier for this model type.
// Matches the TypeScript SDK's config.provider value: "prodia.video".
func (m *ProdiaVideoModel) Provider() string { return "prodia.video" }

// ModelID returns the model identifier.
func (m *ProdiaVideoModel) ModelID() string { return m.modelID }

// MaxVideosPerCall returns 1 — Prodia generates at most one video per call.
func (m *ProdiaVideoModel) MaxVideosPerCall() *int {
	n := 1
	return &n
}

// ProdiaVideoProviderOptions contains Prodia-specific options for video
// generation.
type ProdiaVideoProviderOptions struct {
	// Resolution specifies the output video resolution (e.g. "480p", "720p").
	Resolution string `json:"resolution,omitempty"`

	// resolutionSet records that the option map carried a resolution string,
	// even "": TS `prodiaOptions?.resolution !== undefined` forwards it.
	resolutionSet bool
}

// extractVideoProviderOptions reads Prodia-specific options from the provider
// options map supplied in VideoModelV3CallOptions.
func extractVideoProviderOptions(opts *provider.VideoModelV3CallOptions) *ProdiaVideoProviderOptions {
	if opts.ProviderOptions == nil {
		return nil
	}
	raw, ok := opts.ProviderOptions["prodia"]
	if !ok || raw == nil {
		return nil
	}
	b, err := jsonstr.StdMarshalOmittingUnsupported(raw)
	if err != nil {
		return nil
	}
	var o ProdiaVideoProviderOptions
	if err := json.Unmarshal(jsonexact.Filter(b, &o), &o); err != nil {
		return nil
	}
	var rawMap map[string]interface{}
	if json.Unmarshal(b, &rawMap) == nil {
		if _, ok := rawMap["resolution"].(string); ok {
			o.resolutionSet = true
		}
	}
	return &o
}

// DoGenerate generates a video from the given options.
//
// When opts.Image is nil, a text-to-video request is sent as JSON.
// When opts.Image is non-nil, an image-to-video request is sent as
// multipart/form-data.
func (m *ProdiaVideoModel) DoGenerate(ctx context.Context, opts *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
	if opts == nil {
		opts = &provider.VideoModelV3CallOptions{}
	}
	if err := validateVideoOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	if err := providerutils.CheckProviderOptionsEncodable(opts.ProviderOptions, "prodia"); err != nil {
		return nil, err
	}
	provOpts := extractVideoProviderOptions(opts)
	currentDate := time.Now() // TS: taken before the request is built and sent

	jobConfig := map[string]interface{}{}
	if opts.PromptSet || opts.Prompt != "" {
		jobConfig["prompt"] = opts.Prompt
	}
	if opts.Seed != nil {
		jobConfig["seed"] = *opts.Seed
	}
	if provOpts != nil && (provOpts.Resolution != "" || provOpts.resolutionSet) {
		jobConfig["resolution"] = provOpts.Resolution
	}

	body := map[string]interface{}{
		"type":   m.modelID,
		"config": jobConfig,
	}

	var (
		respBodyBytes []byte
		respHeaders   http.Header
		reqErr        error
	)

	if opts.Image != nil {
		// img2vid: multipart/form-data request. TS resolves config.headers
		// (loadApiKey, an apiKey function) before it downloads the image,
		// and throws that error as is.
		client, err := m.prov.resolvedClient(ctx)
		if err != nil {
			return nil, err
		}
		imageData, imageMIME, err := resolveVideoImage(ctx, opts.Image)
		if err != nil {
			return nil, err // TS: downloadBlob's DownloadError propagates unchanged
		}

		buf, contentType, err := buildMultipartJobRequest(body, imageData, imageMIME)
		if err != nil {
			return nil, fmt.Errorf("prodia: failed to build multipart request: %w", err)
		}

		respBodyBytes, respHeaders, reqErr = postMultipartToProdia(ctx, client, buf, contentType, "multipart/form-data; video/mp4", opts.Headers)
	} else {
		// txt2vid: JSON request.
		orderedBody, err := providerutils.StringifyOrderedErr(body, prodiaJobBodyOrder)
		if err != nil {
			return nil, err
		}
		resp, err := m.prov.client.Do(ctx, internalhttp.Request{
			Method: "POST",
			Path:   "/job",
			// TS postToApi content JSON.stringify(body): {type, config:
			// {prompt, seed, resolution}} in that key order.
			Body:    bytes.NewBufferString(orderedBody),
			Query:   map[string]string{"price": "true"},
			Headers: internalhttp.MergeHeaders(opts.Headers, map[string]string{"Accept": "multipart/form-data; video/mp4", "Content-Type": "application/json"}),
		})
		if err != nil {
			reqErr = internalhttp.UnwrapFetchRejection(err) // TS postToApi lets a transport failure propagate unchanged
		} else if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			reqErr = newProdiaProviderErrorFrom(resp.StatusError(resp.Body))
		} else {
			respBodyBytes = resp.Body
			respHeaders = resp.Headers
		}
	}

	if reqErr != nil {
		return nil, internalhttp.UnwrapFetchRejection(reqErr) // TS postFormDataToApi: a rejected headers()/fetch error propagates as is
	}

	// TS response.headers.get('content-type') ?? '' (repeated lines joined,
	// each byte one character): without a boundary in the header the
	// response fails (the body is not sniffed).
	respCT := ""
	if respHeaders != nil {
		respCT = providerutils.FetchHeaderText(respHeaders, "Content-Type")
	}

	jobResp, videoData, videoMIME, err := parseMultipartResponse(respCT, respBodyBytes)
	if err != nil {
		return nil, err
	}

	// TS `!videoBytes`: an empty output part is still an output.
	if videoData == nil {
		return nil, errors.New("Prodia multipart response missing output video") //nolint:staticcheck // matches TS SDK's exact error text
	}
	// TS keeps the video/mp4 default unless the part's Content-Type is video/*.
	if !strings.HasPrefix(videoMIME, "video/") {
		videoMIME = "video/mp4"
	}

	// TS response.headers.forEach: repeated lines joined with ", ".
	headerMap := providerutils.ExtractHeaders(respHeaders)

	return &provider.VideoModelV3Response{
		Videos: []provider.VideoModelV3VideoData{
			{
				Type:      "binary",
				Binary:    videoData,
				MediaType: videoMIME,
			},
		},
		ProviderMetadata: map[string]interface{}{
			"prodia": map[string]interface{}{
				"videos": []interface{}{buildProdiaProviderMetadata(jobResp)},
			},
		},
		Response: provider.VideoModelV3ResponseInfo{
			Timestamp: currentDate,
			ModelID:   m.modelID,
			Headers:   headerMap,
		},
	}, nil
}

func newProdiaProviderError(statusCode int, body []byte, headers http.Header) *providererrors.ProviderError {
	return newProdiaProviderErrorFrom(&internalhttp.HTTPStatusError{StatusCode: statusCode, Headers: headers, Body: body})
}

// newProdiaProviderErrorFrom is newProdiaProviderError for the failed
// response's status error (its reason phrase is the TS statusText fallback).
func newProdiaProviderErrorFrom(cause *internalhttp.HTTPStatusError) *providererrors.ProviderError {
	body := cause.Body
	message := prodiaErrorMessageText(cause.Text(), body)
	perr := providererrors.NewProviderErrorFromResponse("prodia", 0, "", message, cause)
	perr.Data = prodiaErrorData(body)
	return perr
}

// prodiaErrorMessage mirrors TS prodiaFailedResponseHandler: the body must
// match {message?: string, detail?: unknown, error?: string}, else the HTTP
// status text is the message. Then: a string detail, else the compact JSON of
// any non-null detail, else `error ?? message ?? 'Unknown Prodia error'`.
func prodiaErrorMessage(statusCode int, body []byte) string {
	return prodiaErrorMessageText(http.StatusText(statusCode), body)
}

// prodiaErrorMessageText is prodiaErrorMessage with the response's reason
// phrase (TS response.statusText) as the off-schema message.
func prodiaErrorMessageText(statusText string, body []byte) string {
	body = []byte(textdecode.UTF8(body)) // TS response.text()
	var fields map[string]json.RawMessage
	if trimmed := bytes.TrimSpace(body); len(trimmed) == 0 || trimmed[0] != '{' || securejson.Unmarshal(body, &fields) != nil {
		return statusText
	}
	optionalString := func(key string) (string, bool, bool) {
		raw, present := fields[key]
		if !present {
			return "", false, true
		}
		var s string
		// z.string().optional() accepts absent but not null.
		if string(bytes.TrimSpace(raw)) == "null" || json.Unmarshal(raw, &s) != nil {
			return "", false, false
		}
		return s, true, true
	}
	message, hasMessage, ok := optionalString("message")
	if !ok {
		return statusText
	}
	errorField, hasError, ok := optionalString("error")
	if !ok {
		return statusText
	}
	if raw, present := fields["detail"]; present && string(bytes.TrimSpace(raw)) != "null" {
		var detail string
		if json.Unmarshal(raw, &detail) == nil {
			return detail
		}
		// JSON.stringify(detail): numbers via a double, strings re-escaped.
		if tree, ok := jsonorder.Parse(raw); ok {
			return jsonorder.Stringify(tree)
		}
	}
	if hasError {
		return errorField
	}
	if hasMessage {
		return message
	}
	return "Unknown Prodia error"
}

// resolveVideoImage resolves a VideoModelV3File to raw bytes and a MIME type.
// For "file" type the data is used directly.
// For "url" type the URL is fetched using the shared DefaultHTTPClient.
func resolveVideoImage(ctx context.Context, file *provider.VideoModelV3File) ([]byte, string, error) {
	switch file.Type {
	case "file":
		// TS new Blob([...], {type: file.mediaType}): no default; an empty
		// type is sent as application/octet-stream with filename "input".
		data := file.Data
		if data == nil {
			data = []byte{} // TS appends the input part even for empty data
		}
		return data, file.MediaType, nil
	case "url":
		download, err := fileutil.DownloadWithMetadata(ctx, file.URL, videoImageDownloadOptions())
		if err != nil {
			return nil, "", err
		}
		mimeType := download.ContentType
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		return download.Data, mimeType, nil
	default:
		return nil, "", fmt.Errorf("unsupported image file type %q", file.Type)
	}
}

// videoImageDownloadOptions returns the options for fetching an img2vid input
// URL: the SSRF-validated download path with no timeout (TS download sets
// none). A variable so tests can reach a loopback httptest server.
var videoImageDownloadOptions = fileutil.NoTimeoutDownloadOptions

// prodiaErrorData is TS APICallError.data: the prodiaErrorSchema output
// ({message?: string, detail?: unknown, error?: string}, only the present
// declared keys) for a matching body, else nil.
func prodiaErrorData(body []byte) interface{} {
	body = []byte(textdecode.UTF8(body))
	var obj map[string]interface{}
	if trimmed := bytes.TrimSpace(body); len(trimmed) == 0 || trimmed[0] != '{' || securejson.Unmarshal(body, &obj) != nil || obj == nil {
		return nil
	}
	out := map[string]interface{}{}
	for _, key := range []string{"message", "error"} {
		if v, present := obj[key]; present {
			s, ok := v.(string)
			if !ok {
				return nil // z.string().optional() rejects null and other types
			}
			out[key] = s
		}
	}
	if v, present := obj["detail"]; present {
		out["detail"] = v
	}
	return out
}
