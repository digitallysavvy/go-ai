// Package errors defines the error types returned by the SDK and its providers:
// API call errors, rate limits, invalid arguments, unknown models, invalid
// responses, download failures, retries exhausted, and more.
//
// Each type has an Is function that reports whether an error is that kind, even
// when it is wrapped:
//
//	result, err := ai.GenerateText(ctx, opts)
//	if errors.IsRateLimitError(err) {
//		// wait and retry
//	}
//
// A failed provider HTTP call is a *ProviderError (TS APICallError): use
// the standard library errors.As to reach the status code, response headers
// and body, and ResponseHeader for a case-insensitive header lookup:
//
//	var pe *errors.ProviderError
//	if stderrors.As(err, &pe) && pe.StatusCode == 429 {
//		wait := pe.ResponseHeader("retry-after") // "" when absent
//		_ = wait
//	}
//
// A provider error that arrives after the stream started is a
// *StreamProviderError (it carries the provider's type, code, payload and
// IsRetryable, but no response headers):
//
//	var se *errors.StreamProviderError
//	if stderrors.As(err, &se) && se.IsRetryable {
//		// retry the call
//	}
//
// This package is named errors, so import it with an alias when you also need
// the standard library package, for example:
//
//	import (
//		stderrors "errors"
//
//		"github.com/digitallysavvy/go-ai/pkg/provider/errors"
//	)
//
// Guide: https://goaisdk.com/docs/ai-sdk-core/error-handling and
// https://goaisdk.com/docs/reference/types/errors.
package errors
