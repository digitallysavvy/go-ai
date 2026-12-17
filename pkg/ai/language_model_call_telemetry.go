package ai

import (
	"context"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// modelGenerateCall makes one DoGenerate attempt.
type modelGenerateCall func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error)

// modelStreamCall makes one DoStream attempt.
type modelStreamCall func(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error)

// generateInTelemetry runs a DoGenerate attempt inside every
// telemetry.LanguageModelCallExecutor (TS executeLanguageModelCall wrapping
// doGenerate).
func generateInTelemetry(model provider.LanguageModel, e telemetry.LanguageModelCallStartEvent) modelGenerateCall {
	return func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
		return telemetry.ExecuteLanguageModelCall(ctx, e, func(ctx context.Context) (*types.GenerateResult, error) {
			return model.DoGenerate(ctx, opts)
		}, telemetry.GenerateResultView)
	}
}

// streamInTelemetry runs a DoStream attempt inside every
// telemetry.LanguageModelCallExecutor (TS executeLanguageModelCall wrapping
// doStream). event is read when the attempt starts, so a retried open uses
// the start event of its own attempt.
func streamInTelemetry(model provider.LanguageModel, event *telemetry.LanguageModelCallStartEvent) modelStreamCall {
	return func(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
		return telemetry.ExecuteLanguageModelCall(ctx, *event, func(ctx context.Context) (provider.TextStream, error) {
			return model.DoStream(ctx, opts)
		}, textStreamTelemetryView)
	}
}

// textStreamTelemetryView gives executors a stream whose request body,
// request URL and response headers are redacted (TS redacts the doStream
// result's request); its chunks are the original stream's. An executor that
// returns the view gives the application the original stream; one that
// returns another stream (one that wraps the view) gives the application
// that stream, with the original's request metadata (TS: the replaced
// stream on the original result).
var textStreamTelemetryView = telemetry.ModelCallView[provider.TextStream]{
	Redact: func(s provider.TextStream) (provider.TextStream, bool) {
		if s == nil {
			return s, false
		}
		var body interface{}
		if rb, ok := s.(provider.StreamRequestBody); ok {
			body = rb.RequestBody()
		}
		var url string
		if ru, ok := s.(provider.StreamRequestURL); ok {
			url = ru.RequestURL()
		}
		var headers map[string]string
		if rh, ok := s.(provider.StreamResponseHeaders); ok {
			headers = rh.ResponseHeaders()
		}
		body, url, headers = telemetry.RedactModelCallMetadata(body, url, headers)
		return &telemetryStreamView{TextStream: s, body: body, url: url, headers: headers}, true
	},
	Restore: func(original, view, returned provider.TextStream) provider.TextStream {
		if returned == nil {
			return nil
		}
		if sameStream(returned, view) || sameStream(returned, original) {
			return original
		}
		return &telemetryStreamView{TextStream: returned, meta: original}
	},
}

// sameStream reports whether a and b are the same stream value; streams of
// an uncomparable type are never the same.
func sameStream(a, b provider.TextStream) (same bool) {
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return a == b
}

// telemetryStreamView is a stream with replaced request metadata: either
// fixed (redacted) values, or those of meta.
type telemetryStreamView struct {
	provider.TextStream
	meta    provider.TextStream
	body    interface{}
	url     string
	headers map[string]string
}

// RequestBody implements provider.StreamRequestBody.
func (v *telemetryStreamView) RequestBody() interface{} {
	if v.meta != nil {
		if rb, ok := v.meta.(provider.StreamRequestBody); ok {
			return rb.RequestBody()
		}
		return nil
	}
	return v.body
}

// RequestURL implements provider.StreamRequestURL.
func (v *telemetryStreamView) RequestURL() string {
	if v.meta != nil {
		if ru, ok := v.meta.(provider.StreamRequestURL); ok {
			return ru.RequestURL()
		}
		return ""
	}
	return v.url
}

// ResponseHeaders implements provider.StreamResponseHeaders.
func (v *telemetryStreamView) ResponseHeaders() map[string]string {
	if v.meta != nil {
		if rh, ok := v.meta.(provider.StreamResponseHeaders); ok {
			return rh.ResponseHeaders()
		}
		return nil
	}
	return v.headers
}
