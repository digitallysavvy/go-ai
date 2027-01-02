package errors

import (
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"net/http"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// Error types for the AI SDK
var (
	// ErrInvalidInput indicates invalid input parameters
	ErrInvalidInput = errors.New("invalid input")

	// ErrModelNotFound indicates the requested model was not found
	ErrModelNotFound = errors.New("model not found")

	// ErrProviderNotFound indicates the requested provider was not found
	ErrProviderNotFound = errors.New("provider not found")

	// ErrToolNotFound indicates the requested tool was not found
	ErrToolNotFound = errors.New("tool not found")

	// ErrValidationFailed indicates schema validation failed
	ErrValidationFailed = errors.New("validation failed")

	// ErrUnsupportedFeature indicates a feature is not supported by the provider
	ErrUnsupportedFeature = errors.New("unsupported feature")
)

// ProviderError represents an error from an AI provider
type ProviderError struct {
	// Provider name
	Provider string

	// HTTP status code (if applicable)
	StatusCode int

	// Provider-specific error code
	ErrorCode string

	// Error message
	Message string

	// Underlying cause
	Cause error

	// ResponseHeaders are response headers from the failed provider call, when available.
	ResponseHeaders map[string]string

	// ResponseBody is the raw provider response body or stream error frame, when available.
	ResponseBody string

	// Data is provider-specific structured error data, when available.
	Data interface{}

	// Retryable overrides the default status-code-based retryability
	// classification in IsRetryable, when set. Providers use this for
	// errors whose HTTP status isn't in the default retryable set but that
	// TS still treats as retryable (e.g. Bedrock's modelStreamErrorException
	// at 424), or the reverse (a normally-retryable status that a provider
	// knows is not, in a given case). Hand-off: "ProviderError Retryable
	// override".
	Retryable *bool
}

// RetryErrorReason identifies why retrying stopped.
type RetryErrorReason string

const (
	// RetryReasonMaxRetriesExceeded means all retry attempts were exhausted.
	RetryReasonMaxRetriesExceeded RetryErrorReason = "maxRetriesExceeded"
	// RetryReasonErrorNotRetryable means a later attempt failed with a
	// non-retryable error after at least one retryable failure.
	RetryReasonErrorNotRetryable RetryErrorReason = "errorNotRetryable"
	// RetryReasonAbort means retrying stopped because the operation was aborted.
	RetryReasonAbort RetryErrorReason = "abort"
)

// RetryError mirrors the TypeScript AI SDK RetryError shape for callers that
// need to inspect retry failure reason and attempt history.
type RetryError struct {
	Message   string
	Reason    RetryErrorReason
	LastError error
	Errors    []error
}

func (e *RetryError) Error() string {
	return e.Message
}

func (e *RetryError) Unwrap() error {
	return e.LastError
}

// IsRetryError checks if an error is a RetryError.
func IsRetryError(err error) bool {
	var retryErr *RetryError
	return errwalk.AsTarget(err, &retryErr)
}

// Error implements the error interface
func (e *ProviderError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s provider error (%d): %s - %s (caused by: %v)",
			e.Provider, e.StatusCode, e.ErrorCode, e.Message, e.Cause)
	}
	return fmt.Sprintf("%s provider error (%d): %s - %s",
		e.Provider, e.StatusCode, e.ErrorCode, e.Message)
}

// Unwrap returns the underlying cause
func (e *ProviderError) Unwrap() error {
	return e.Cause
}

// ResponseHeader returns the response header value for name, matched
// case-insensitively, or "" when absent. Use it instead of indexing
// ResponseHeaders directly: NewProviderErrorFromResponse keeps the v0.5.2
// Go canonical keys ("Retry-After") while every other constructor uses the
// TS lower-case keys ("retry-after").
func (e *ProviderError) ResponseHeader(name string) string {
	if e == nil || len(e.ResponseHeaders) == 0 {
		return ""
	}
	if v, ok := e.ResponseHeaders[strings.ToLower(name)]; ok {
		return v
	}
	if v, ok := e.ResponseHeaders[http.CanonicalHeaderKey(name)]; ok {
		return v
	}
	for k, v := range e.ResponseHeaders {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

// IsRetryable reports whether the provider error represents a retryable
// condition, following the TypeScript APICallError default: an explicit
// Retryable override wins; otherwise 408 (request timeout), 409 (conflict),
// 429 and 5xx responses are retryable. An error without a status code
// (StatusCode 0) is not retryable unless its Cause classifies itself as
// retryable (for example a failure to connect to the API). This is the same
// rule the SDK's retry loop applies.
func (e *ProviderError) IsRetryable() bool {
	if e == nil {
		return false
	}
	if e.Retryable != nil {
		return *e.Retryable
	}
	if e.StatusCode == 0 {
		if e.Cause != nil {
			var retryable interface{ IsRetryable() bool }
			if errwalk.AsTarget(e.Cause, &retryable) {
				return retryable.IsRetryable()
			}
		}
		return false
	}
	return e.StatusCode == 408 || e.StatusCode == 409 || e.StatusCode == 429 || e.StatusCode >= 500
}

// IsProviderError checks if an error is a ProviderError
func IsProviderError(err error) bool {
	var providerErr *ProviderError
	return errwalk.AsTarget(err, &providerErr)
}

// InvalidJSONResponseMessage is the TS createJsonResponseHandler failure
// message (an APICallError for a successful body that fails its schema).
const InvalidJSONResponseMessage = "Invalid JSON response"

// HTTPStatusDetails is implemented by errors that carry a non-2xx HTTP
// response (internal/http.HTTPStatusError). NewProviderError uses it to
// populate the status code, response headers and body, mirroring the data TS
// APICallError carries.
type HTTPStatusDetails interface {
	error
	HTTPStatusDetails() (statusCode int, headers map[string]string, body []byte)
}

// HTTPStatusTextDetails is implemented by an HTTP status cause that can
// carry the response's reason phrase (TS response.statusText). fromResponse
// reports that text came from a status line (it may then be empty).
type HTTPStatusTextDetails interface {
	HTTPStatusText() (text string, fromResponse bool)
}

// StatusText is TS response.statusText for a failed response: the reason
// phrase carried by cause (see HTTPStatusTextDetails), else the standard
// text for code. TS createJsonErrorResponseHandler and
// createStatusCodeErrorResponseHandler fall back to it.
func StatusText(cause error, code int) string {
	if text, ok := responseStatusText(cause); ok {
		return text
	}
	return http.StatusText(code)
}

// ResponseStatusText is the reason phrase cause carries (see
// HTTPStatusTextDetails); ok is false when it carries none.
func ResponseStatusText(cause error) (text string, ok bool) {
	return responseStatusText(cause)
}

func responseStatusText(cause error) (string, bool) {
	var st HTTPStatusTextDetails
	if cause == nil || !errwalk.AsTarget(cause, &st) {
		return "", false
	}
	return st.HTTPStatusText()
}

// NewProviderError creates a new provider error.
//
// When statusCode is 0 and the cause chain carries an HTTP error response,
// the status code, response headers and body are taken from it, and a message
// that is just the raw cause text is replaced by the message extracted from
// the JSON error body (TS failedResponseHandler behavior). This keeps
// retryability honest: a 401 must not be classified as a retryable
// no-status error.
func NewProviderError(provider string, statusCode int, errorCode, message string, cause error) *ProviderError {
	return newProviderError(provider, statusCode, errorCode, message, cause, true, false)
}

// NewProviderErrorFromResponse is NewProviderError for a caller that has
// already applied its provider's failed-response handler to the body: the
// message is final and is kept verbatim, even when it is empty (TS
// APICallError keeps "" from a body such as {"error":{"message":""}}). The
// status code, headers and body are still taken from the HTTP cause.
func NewProviderErrorFromResponse(provider string, statusCode int, errorCode, message string, cause error) *ProviderError {
	return newProviderError(provider, statusCode, errorCode, message, cause, false, true)
}

// newProviderError builds a ProviderError. replaceEmpty replaces an empty or
// raw-cause message with the body's message; canonicalHeaders keeps the
// v0.5.2 Go canonical ResponseHeaders keys (NewProviderErrorFromResponse
// only). Every other constructor uses the TS lower-case keys
// (extract-response-headers.ts: Object.fromEntries(response.headers)).
func newProviderError(provider string, statusCode int, errorCode, message string, cause error, replaceEmpty, canonicalHeaders bool) *ProviderError {
	// A body that failed its response schema (TS createJsonResponseHandler)
	// is already the final APICallError "Invalid JSON response", and a
	// successful response without a body is the final APICallError "Failed
	// to process successful response" (internalhttp.DoStream); neither is
	// re-wrapped. The latter is built without a provider name, so it takes
	// the handler's.
	var inner *ProviderError
	if errwalk.AsTarget(cause, &inner) && isFinalResponseError(inner) {
		if inner.Provider == "" && provider != "" {
			named := *inner
			named.Provider = provider
			return &named
		}
		return inner
	}
	e := &ProviderError{
		Provider:   provider,
		StatusCode: statusCode,
		ErrorCode:  errorCode,
		Message:    message,
		Cause:      cause,
	}
	if statusCode != 0 || cause == nil {
		return e
	}
	var hs HTTPStatusDetails
	if !errwalk.AsTarget(cause, &hs) {
		return e
	}
	code, headers, body := hs.HTTPStatusDetails()
	if code == 0 {
		return e
	}
	e.StatusCode = code
	e.ResponseHeaders = headers
	if canonicalHeaders {
		// NewProviderErrorFromResponse replaces provider code that built
		// ResponseHeaders with Go canonical keys and comma-joined values in
		// v0.5.2; keep that shape (accepted deviation from TS lower-case keys).
		e.ResponseHeaders = canonicalResponseHeaders(cause, headers)
	}
	// TS createJsonErrorResponseHandler reads response.text(): a leading
	// BOM is dropped and each maximal invalid UTF-8 subpart is one U+FFFD.
	if textdecode.HasBOM(body) || !utf8.Valid(body) {
		body = []byte(textdecode.UTF8(body))
	}
	e.ResponseBody = string(body)
	if len(body) > 0 {
		var data interface{}
		// TS safeParseJSON: a body with a __proto__ / constructor.prototype
		// key does not parse (no data, status text message).
		if securejson.Unmarshal(body, &data) == nil {
			e.Data = data
		}
	}
	if message == cause.Error() || message == hs.Error() || (replaceEmpty && message == "") {
		if msg := ExtractAPIErrorMessage(body); msg != "" {
			e.Message = msg
		} else if text, ok := responseStatusText(cause); ok {
			// TS createJsonErrorResponseHandler: response.statusText, the
			// server's reason phrase (empty when the line has none).
			e.Message = text
		} else if text := http.StatusText(code); text != "" {
			// TS createJsonErrorResponseHandler: an empty or unparseable
			// body falls back to the response status text. The body stays
			// available on ResponseBody.
			e.Message = text
		}
	}
	return e
}

// canonicalResponseHeaders returns the response headers with Go canonical keys
// (the v0.5.2 ResponseHeaders shape) and repeated values joined by ", ",
// except Set-Cookie, whose last line wins (TS extractResponseHeaders,
// Object.fromEntries over fetch's Headers iterator). It uses the raw header
// when the cause keeps one, else canonicalizes headers.
func canonicalResponseHeaders(cause error, headers map[string]string) map[string]string {
	var raw interface{ HTTPResponseHeader() http.Header }
	if errwalk.AsTarget(cause, &raw) {
		if h := raw.HTTPResponseHeader(); len(h) > 0 {
			out := make(map[string]string, len(h))
			for k, vs := range h {
				out[http.CanonicalHeaderKey(k)] = fetchHeaderEntry(k, vs)
			}
			return out
		}
	}
	if len(headers) == 0 {
		return headers
	}
	out := make(map[string]string, len(headers))
	for k, v := range headers {
		out[http.CanonicalHeaderKey(k)] = v
	}
	return out
}

// ErrorSchema is a provider's TS error response schema with its
// errorToMessage: given the securely parsed JSON body, it reports whether the
// body matches the schema, the message, and the parsed data (zod output, with
// undeclared keys stripped).
type ErrorSchema func(body interface{}) (message string, data interface{}, ok bool)

// NewSchemaProviderError builds the error of a provider whose TS model uses
// createJsonErrorResponseHandler({errorSchema, errorToMessage}). For an HTTP
// status cause it keeps the status, response headers and body; Message and
// Data come from schema when the body is JSON that matches it, and otherwise
// Message is the HTTP status text and Data is nil, exactly as TS. A schema of
// nil gives the TS createStatusCodeErrorResponseHandler shape (status text,
// no data). Any other cause gives NewProviderError(provider, 0, "",
// cause.Error(), cause). ResponseHeaders has the TS lower-case keys.
func NewSchemaProviderError(provider string, cause error, schema ErrorSchema) *ProviderError {
	e := newProviderError(provider, 0, "", cause.Error(), cause, false, false)
	var hs HTTPStatusDetails
	if e.StatusCode == 0 || !errwalk.AsTarget(cause, &hs) || isFinalResponseError(e) {
		return e
	}
	e.Message, e.Data = StatusText(cause, e.StatusCode), nil
	if schema == nil || strings.TrimSpace(e.ResponseBody) == "" {
		return e
	}
	var parsed interface{}
	if securejson.Unmarshal([]byte(e.ResponseBody), &parsed) != nil {
		return e
	}
	if msg, data, ok := schema(parsed); ok {
		e.Message, e.Data = msg, data
	}
	return e
}

// ExtractAPIErrorMessage pulls a human-readable message out of a JSON error
// body using the shapes common to provider APIs: {"error":{"message"}},
// {"error":"msg"}, {"message"}, {"detail"}, {"errors":[{"message"}]}.
// It returns "" when no message is found. The message is returned as sent,
// without trimming, like the TS providers' errorToMessage (for example
// openai-compatible `data.error.message`).
func ExtractAPIErrorMessage(body []byte) string {
	var v map[string]interface{}
	if err := securejson.Unmarshal(body, &v); err != nil {
		return ""
	}
	str := func(x interface{}) string {
		s, _ := x.(string)
		return s
	}
	switch e := v["error"].(type) {
	case map[string]interface{}:
		if m := str(e["message"]); m != "" {
			return m
		}
	case string:
		if m := str(e); m != "" {
			return m
		}
	}
	if m := str(v["message"]); m != "" {
		return m
	}
	switch d := v["detail"].(type) {
	case string:
		if m := str(d); m != "" {
			return m
		}
	case []interface{}:
		if len(d) > 0 {
			if first, ok := d[0].(map[string]interface{}); ok {
				if m := str(first["msg"]); m != "" {
					return m
				}
				if m := str(first["message"]); m != "" {
					return m
				}
			}
		}
	}
	if arr, ok := v["errors"].([]interface{}); ok && len(arr) > 0 {
		if first, ok := arr[0].(map[string]interface{}); ok {
			if m := str(first["message"]); m != "" {
				return m
			}
		}
	}
	return ""
}

// ValidationContext provides detailed context for validation errors
type ValidationContext struct {
	// Field path in dot notation (e.g., "message.parts[3].data")
	Field string

	// Entity name (e.g., "tool_call", "message")
	EntityName string

	// Entity identifier (e.g., "call_abc123", message ID)
	EntityID string
}

// ValidationError represents a validation error
type ValidationError struct {
	// Field that failed validation (deprecated, use Context.Field instead)
	Field string

	// Error message
	Message string

	// Underlying cause
	Cause error

	// Validation context with field path, entity name, and entity ID
	Context *ValidationContext

	// Value that failed validation (for debugging)
	Value interface{}
}

// TypeValidationError is a compatibility alias used by TS parity docs.
type TypeValidationError = ValidationError

// InvalidArgumentError signals invalid caller-provided arguments/options.
type InvalidArgumentError struct {
	Field   string
	Message string
	Cause   error
	// Value is the TS error's `value`: the argument value that was rejected,
	// when the check reports one (for example ai.CosineSimilarity's
	// {vector1Length, vector2Length}). It is not part of Error().
	Value interface{}

	// bare marks the @ai-sdk/provider class (NewArgumentError): Error() is
	// the message alone.
	bare bool
}

// NewArgumentError is TS `@ai-sdk/provider` `new InvalidArgumentError({
// argument, message, cause })`, which providers throw: its Error() is the
// message alone, without the `Invalid argument for parameter <x>: ` prefix
// of the `ai` package's class (a struct literal). Field holds the argument.
// The type, its fields and errors.As matching are the same for both.
func NewArgumentError(argument, message string, cause error) *InvalidArgumentError {
	return &InvalidArgumentError{Field: argument, Message: message, Cause: cause, bare: true}
}

func (e *InvalidArgumentError) Error() string {
	if e.bare {
		return e.Message
	}
	if e.Field == "" {
		return "Invalid argument: " + e.Message
	}
	// TS InvalidArgumentError: `Invalid argument for parameter ${parameter}: ${message}`.
	return fmt.Sprintf("Invalid argument for parameter %s: %s", e.Field, e.Message)
}

func (e *InvalidArgumentError) Unwrap() error { return e.Cause }

// IsInvalidArgumentError checks if an error is an InvalidArgumentError.
func IsInvalidArgumentError(err error) bool {
	var target *InvalidArgumentError
	return errwalk.AsTarget(err, &target)
}

// InvalidPromptError signals an invalid prompt (TS AI_InvalidPromptError):
// the standardizePrompt checks (neither or both of prompt and messages,
// empty messages, system messages without the opt-in).
type InvalidPromptError struct {
	// Prompt is the offending prompt value, when there is one.
	Prompt  interface{}
	Message string
	Cause   error
}

func (e *InvalidPromptError) Error() string { return "Invalid prompt: " + e.Message }

func (e *InvalidPromptError) Unwrap() error { return e.Cause }

// IsInvalidPromptError checks if an error is an InvalidPromptError.
func IsInvalidPromptError(err error) bool {
	var target *InvalidPromptError
	return errwalk.AsTarget(err, &target)
}

// LoadAPIKeyError signals that a required API key was neither passed
// explicitly nor found in its environment variable (TS AI_LoadAPIKeyError).
type LoadAPIKeyError struct {
	Message string
}

func (e *LoadAPIKeyError) Error() string { return e.Message }

// NewLoadAPIKeyError builds the TS loadApiKey error text:
// "<description> API key is missing. Pass it using the 'apiKey' parameter or
// the <ENV> environment variable."
func NewLoadAPIKeyError(description, envVar string) *LoadAPIKeyError {
	return &LoadAPIKeyError{Message: fmt.Sprintf("%s API key is missing. Pass it using the 'apiKey' parameter or the %s environment variable.", description, envVar)}
}

// IsLoadAPIKeyError checks if an error is a LoadAPIKeyError.
func IsLoadAPIKeyError(err error) bool {
	var target *LoadAPIKeyError
	return errwalk.AsTarget(err, &target)
}

// LoadSettingError signals that a required provider setting was neither
// passed explicitly nor found in its environment variable (TS
// AI_LoadSettingError).
type LoadSettingError struct {
	Message string
}

func (e *LoadSettingError) Error() string { return e.Message }

// NewLoadSettingError builds the TS loadSetting error text:
// "<description> setting is missing. Pass it using the '<settingName>'
// parameter or the <ENV> environment variable."
func NewLoadSettingError(description, settingName, envVar string) *LoadSettingError {
	return &LoadSettingError{Message: fmt.Sprintf("%s setting is missing. Pass it using the '%s' parameter or the %s environment variable.", description, settingName, envVar)}
}

// IsLoadSettingError checks if an error is a LoadSettingError.
func IsLoadSettingError(err error) bool {
	var target *LoadSettingError
	return errwalk.AsTarget(err, &target)
}

// TooManyEmbeddingValuesForCallError signals that a provider embedding model
// received more values than it supports in one request.
type TooManyEmbeddingValuesForCallError struct {
	Provider             string
	ModelID              string
	MaxEmbeddingsPerCall int
	Values               []string
}

func (e *TooManyEmbeddingValuesForCallError) Error() string {
	return fmt.Sprintf("Too many values for a single embedding call. The %s model %q can only embed up to %d values per call, but %d values were provided.", e.Provider, e.ModelID, e.MaxEmbeddingsPerCall, len(e.Values))
}

// IsTooManyEmbeddingValuesForCallError checks if an error is a TooManyEmbeddingValuesForCallError.
func IsTooManyEmbeddingValuesForCallError(err error) bool {
	var target *TooManyEmbeddingValuesForCallError
	return errwalk.AsTarget(err, &target)
}

// UnsupportedFunctionalityError signals that the requested SDK/provider
// functionality cannot be represented by the current interface.
type UnsupportedFunctionalityError struct {
	Functionality string
	Message       string
}

// Is reports a match with ErrUnsupportedFeature so callers that matched the
// sentinel keep working when a provider raises the typed error.
func (e *UnsupportedFunctionalityError) Is(target error) bool {
	return target == ErrUnsupportedFeature
}

func (e *UnsupportedFunctionalityError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("'%s' functionality not supported.", e.Functionality)
}

// IsUnsupportedFunctionalityError checks if an error is an UnsupportedFunctionalityError.
func IsUnsupportedFunctionalityError(err error) bool {
	var target *UnsupportedFunctionalityError
	return errwalk.AsTarget(err, &target)
}

// Error implements the error interface
func (e *ValidationError) Error() string {
	var contextPrefix string

	// Use new context if available, otherwise fall back to Field for backward compatibility
	if e.Context != nil {
		contextPrefix = "Type validation failed"

		// Add field path if present
		if e.Context.Field != "" {
			contextPrefix += fmt.Sprintf(" for %s", e.Context.Field)
		}

		// Add entity information in parentheses
		if e.Context.EntityName != "" || e.Context.EntityID != "" {
			contextPrefix += " ("
			var parts []string
			if e.Context.EntityName != "" {
				parts = append(parts, e.Context.EntityName)
			}
			if e.Context.EntityID != "" {
				// TS: `id: "${entityId}"` (no escaping).
				parts = append(parts, `id: "`+e.Context.EntityID+`"`)
			}
			for i, part := range parts {
				if i > 0 {
					contextPrefix += ", "
				}
				contextPrefix += part
			}
			contextPrefix += ")"
		}

		contextPrefix += ":"

		// Format the full error message
		msg := contextPrefix
		if e.Value != nil {
			// TS: `${contextPrefix}: Value: ${JSON.stringify(value)}.\n...`
			msg += " Value: " + validationValueText(e.Value) + "."
		}
		if e.Message != "" {
			msg += fmt.Sprintf("\nError message: %s", e.Message)
		} else if e.Cause != nil {
			msg += fmt.Sprintf("\nError message: %v", e.Cause)
		}
		return msg
	}

	// Backward compatibility path
	if e.Field != "" {
		return fmt.Sprintf("validation error on field '%s': %s", e.Field, e.Message)
	}
	return fmt.Sprintf("validation error: %s", e.Message)
}

// validationValueText renders the failing value like TS's JSON.stringify(value)
// in TypeValidationError's message. A string is used as-is because callers pass
// the already-compacted JSON text of the value there.
func validationValueText(value interface{}) string {
	if s, ok := value.(string); ok {
		return s
	}
	if b, err := jsonstr.Marshal(value); err == nil {
		return string(b)
	}
	return cycleguard.Sprint(value)
}

// Unwrap returns the underlying cause
func (e *ValidationError) Unwrap() error {
	return e.Cause
}

// IsValidationError checks if an error is a ValidationError
func IsValidationError(err error) bool {
	var validationErr *ValidationError
	return errwalk.AsTarget(err, &validationErr)
}

// NewValidationError creates a new validation error (backward compatible)
func NewValidationError(field, message string, cause error) *ValidationError {
	return &ValidationError{
		Field:   field,
		Message: message,
		Cause:   cause,
	}
}

// NewValidationErrorWithContext creates a new validation error with context
func NewValidationErrorWithContext(value interface{}, message string, cause error, context *ValidationContext) *ValidationError {
	return &ValidationError{
		Value:   value,
		Message: message,
		Cause:   cause,
		Context: context,
	}
}

// WrapValidationError wraps an error with validation context
// Returns existing error if it's already a ValidationError with matching context
func WrapValidationError(value interface{}, cause error, context *ValidationContext) *ValidationError {
	// Check if it's already a ValidationError with matching context
	var existingErr *ValidationError
	// TS: cause.value === value && cause.context?.field === context?.field
	// && ... (type-validation-error.ts 109-115). A nil context reads as
	// all-undefined fields, and the value comparison must never panic on
	// uncomparable dynamic types (maps, slices, funcs).
	if errwalk.AsTarget(cause, &existingErr) &&
		sameJSValue(existingErr.Value, value) &&
		sameValidationContext(existingErr.Context, context) {
		return existingErr
	}

	// Create new ValidationError with context
	message := ""
	if existingErr != nil && existingErr.Message != "" {
		message = existingErr.Message
	}

	return &ValidationError{
		Value:   value,
		Message: message,
		Cause:   cause,
		Context: context,
	}
}

// sameValidationContext compares two contexts like TS optional chaining:
// a nil context has empty (undefined) fields.
func sameValidationContext(a, b *ValidationContext) bool {
	var za, zb ValidationContext
	if a != nil {
		za = *a
	}
	if b != nil {
		zb = *b
	}
	return za.Field == zb.Field && za.EntityName == zb.EntityName && za.EntityID == zb.EntityID
}

// sameJSValue reports whether a and b are the same value in the sense of
// JS ===: comparable values compare with ==, while maps, slices, funcs
// and pointers-like references compare by identity. It never panics.
func sameJSValue(a, b interface{}) (same bool) {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	if va.Type() != vb.Type() {
		return false
	}
	switch va.Kind() {
	case reflect.Map, reflect.Func, reflect.Chan, reflect.Pointer, reflect.UnsafePointer:
		return va.Pointer() == vb.Pointer()
	case reflect.Slice:
		return va.Pointer() == vb.Pointer() && va.Len() == vb.Len()
	}
	if !va.Type().Comparable() {
		return false
	}
	// A comparable struct or array can still hold an uncomparable value in
	// an interface field; == panics then. Treat that as "not the same".
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return a == b
}

// ToolExecutionError represents an error during tool execution
type ToolExecutionError struct {
	// Name of the tool that failed
	ToolName string

	// Tool call ID
	ToolCallID string

	// Error message
	Message string

	// Underlying cause
	Cause error
}

// Error implements the error interface
func (e *ToolExecutionError) Error() string {
	if e.ToolCallID != "" {
		return fmt.Sprintf("tool execution error for '%s' (call ID: %s): %s",
			e.ToolName, e.ToolCallID, e.Message)
	}
	return fmt.Sprintf("tool execution error for '%s': %s", e.ToolName, e.Message)
}

// Unwrap returns the underlying cause
func (e *ToolExecutionError) Unwrap() error {
	return e.Cause
}

// IsToolExecutionError checks if an error is a ToolExecutionError
func IsToolExecutionError(err error) bool {
	var toolErr *ToolExecutionError
	return errwalk.AsTarget(err, &toolErr)
}

// NewToolExecutionError creates a new tool execution error
func NewToolExecutionError(toolName, toolCallID, message string, cause error) *ToolExecutionError {
	return &ToolExecutionError{
		ToolName:   toolName,
		ToolCallID: toolCallID,
		Message:    message,
		Cause:      cause,
	}
}

// StreamError represents an error during streaming
type StreamError struct {
	// Error message
	Message string

	// Underlying cause
	Cause error
}

// Error implements the error interface
func (e *StreamError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("stream error: %s (caused by: %v)", e.Message, e.Cause)
	}
	return fmt.Sprintf("stream error: %s", e.Message)
}

// Unwrap returns the underlying cause
func (e *StreamError) Unwrap() error {
	return e.Cause
}

// IsStreamError checks if an error is a StreamError
func IsStreamError(err error) bool {
	var streamErr *StreamError
	return errwalk.AsTarget(err, &streamErr)
}

// NewStreamError creates a new stream error
func NewStreamError(message string, cause error) *StreamError {
	return &StreamError{
		Message: message,
		Cause:   cause,
	}
}

// RateLimitError represents a rate limit error from a provider.
//
// Deprecated: the SDK never constructs a RateLimitError, and TS has no such
// class (it retries on APICallError.isRetryable and reads the retry-after
// response headers). A provider's 429 is a *ProviderError: test it with
// errors.As and StatusCode == 429, or IsRateLimitError, and read the wait
// with ProviderError.ResponseHeader("retry-after").
type RateLimitError struct {
	// Provider name
	Provider string

	// Retry after duration in seconds (if provided by the provider)
	RetryAfterSeconds *int

	// Error message
	Message string

	// Underlying cause
	Cause error
}

// Error implements the error interface
func (e *RateLimitError) Error() string {
	if e.RetryAfterSeconds != nil {
		return fmt.Sprintf("rate limit exceeded for %s (retry after %d seconds): %s",
			e.Provider, *e.RetryAfterSeconds, e.Message)
	}
	return fmt.Sprintf("rate limit exceeded for %s: %s", e.Provider, e.Message)
}

// Unwrap returns the underlying cause
func (e *RateLimitError) Unwrap() error {
	return e.Cause
}

// IsRateLimitError reports whether err is a rate limit failure: a
// *RateLimitError, or an HTTP 429 response such as a *ProviderError with
// StatusCode 429 (what every provider returns for a rate limit) or any error
// in the chain that exposes a 429 through HTTPStatusDetails. Read the
// suggested wait with ProviderError.ResponseHeader("retry-after").
func IsRateLimitError(err error) bool {
	var rateLimitErr *RateLimitError
	if errwalk.AsTarget(err, &rateLimitErr) {
		return true
	}
	var providerErr *ProviderError
	if errwalk.AsTarget(err, &providerErr) && providerErr.StatusCode == http.StatusTooManyRequests {
		return true
	}
	var details HTTPStatusDetails
	if errwalk.AsTarget(err, &details) {
		code, _, _ := details.HTTPStatusDetails()
		return code == http.StatusTooManyRequests
	}
	return false
}

// NewRateLimitError creates a new rate limit error.
//
// Deprecated: see RateLimitError. Return a *ProviderError with StatusCode 429
// (NewProviderError) so errors.As reaches the status, headers and body.
func NewRateLimitError(provider, message string, retryAfter *int, cause error) *RateLimitError {
	return &RateLimitError{
		Provider:          provider,
		RetryAfterSeconds: retryAfter,
		Message:           message,
		Cause:             cause,
	}
}

// DownloadError represents an error during file download
type DownloadError struct {
	// URL that was being downloaded
	URL string

	// HTTP status code (if applicable)
	StatusCode int

	// HTTP status text
	StatusText string

	// Error message
	Message string

	// Underlying cause
	Cause error

	// Body is a bounded prefix of the response body for non-2xx HTTP
	// responses, when captured. Callers that poll a JSON status endpoint
	// (e.g. fileutil.PollJSON) rather than download a binary file need this
	// to decode a provider's structured error envelope; plain file/media
	// downloads leave it nil. Nil also when the error never reached an HTTP
	// response (network/validation errors).
	Body []byte

	// Headers are the response headers for non-2xx HTTP responses, when
	// captured. See Body.
	Headers map[string][]string
}

// SSRFError represents a blocked URL due to SSRF protections.
type SSRFError struct {
	// URL that was rejected.
	URL string

	// Reason explains which SSRF rule triggered the block.
	Reason string

	// Underlying cause, if any.
	Cause error
}

// Error implements the error interface.
func (e *SSRFError) Error() string {
	if e.Reason != "" {
		return e.Reason
	}
	if e.Cause != nil {
		return fmt.Sprintf("url %s blocked by SSRF protection: %v", e.URL, e.Cause)
	}
	return fmt.Sprintf("url %s blocked by SSRF protection", e.URL)
}

// Unwrap returns the underlying cause.
func (e *SSRFError) Unwrap() error {
	return e.Cause
}

// IsSSRFError checks if an error is an SSRFError.
func IsSSRFError(err error) bool {
	var ssrfErr *SSRFError
	return errwalk.AsTarget(err, &ssrfErr)
}

// NewSSRFError creates a new SSRF error.
func NewSSRFError(url, reason string, cause error) *SSRFError {
	return &SSRFError{
		URL:    url,
		Reason: reason,
		Cause:  cause,
	}
}

// Error implements the error interface
func (e *DownloadError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	// TS download-error.ts 19-21: the cause wins whenever it is set; the
	// status line is the default only without a cause. The URL is named by
	// scheme, host and path (known difference K10), a data: URL as
	// "data: URL"; e.URL keeps it as given.
	u := urlnorm.ForText(e.URL)
	if len(e.URL) >= 5 && strings.EqualFold(e.URL[:5], "data:") {
		// a data: URL is its payload: the text names it (ruling 55)
		u = "data: URL"
	}
	if e.Cause != nil {
		return fmt.Sprintf("Failed to download %s: %v", u, e.Cause)
	}
	if e.StatusCode > 0 {
		return fmt.Sprintf("Failed to download %s: %d %s", u, e.StatusCode, e.StatusText)
	}
	return fmt.Sprintf("Failed to download %s", u)
}

// Unwrap returns the underlying cause
func (e *DownloadError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// IsDownloadError checks if an error is a DownloadError
func IsDownloadError(err error) bool {
	var downloadErr *DownloadError
	return errwalk.AsTarget(err, &downloadErr)
}

// NewDownloadError creates a new download error
func NewDownloadError(url string, statusCode int, statusText, message string, cause error) *DownloadError {
	return &DownloadError{
		URL:        url,
		StatusCode: statusCode,
		StatusText: statusText,
		Message:    message,
		Cause:      cause,
	}
}

// fetchHeaderEntry is providerutils.FetchHeaderEntry (this package cannot
// import providerutils): the last Set-Cookie line, every other repeated
// header joined with ", ".
func fetchHeaderEntry(name string, values []string) string {
	if len(values) > 0 && strings.EqualFold(name, "Set-Cookie") {
		return values[len(values)-1]
	}
	return strings.Join(values, ", ")
}
