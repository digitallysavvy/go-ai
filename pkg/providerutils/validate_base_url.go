package providerutils

import (
	"context"
	"net/url"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

const emptyBaseURLMessage = "baseURL must be a non-empty string."

// emptyBaseURLError is the ValidateBaseURL failure. Its text is the TS
// InvalidArgumentError message verbatim and errors.As reaches an
// *InvalidArgumentError{Field: "baseURL"}, like the TS error class.
type emptyBaseURLError struct{}

func (emptyBaseURLError) Error() string { return emptyBaseURLMessage }

// As lets callers match the TS InvalidArgumentError type.
func (emptyBaseURLError) As(target interface{}) bool {
	if t, ok := target.(**providererrors.InvalidArgumentError); ok {
		*t = providererrors.NewArgumentError("baseURL", emptyBaseURLMessage, nil)
		return true
	}
	return false
}

// ErrEmptyBaseURL is returned by ValidateBaseURL for a base URL that is set
// but empty after trimming whitespace.
var ErrEmptyBaseURL error = emptyBaseURLError{}

// ValidateBaseURL mirrors validateBaseURL from the TS provider-utils: an unset
// ("") base URL is allowed (the provider default applies), but a base URL made
// only of whitespace is rejected.
func ValidateBaseURL(baseURL string) error {
	if baseURL != "" && JSTrim(baseURL) == "" {
		return ErrEmptyBaseURL
	}
	return nil
}

// ValidateBaseURLHost is the check the base provider constructors add to
// ValidateBaseURL (Go is stricter than TS here). It applies to http and https
// base URLs (and a value without a scheme) only: such a URL must parse and name
// a host. "https://", "https:///v1", "https://:8080/v1", "api.example.com/v1"
// and "https://api example.com/v1" have none (or do not parse), and a request
// built from them would send the credential to the first path segment as a host
// ("https://messages/...") or, after trailing-slash normalisation, fall back to
// a default host.
//
// A URL with any other scheme ("unix:///run/api.sock", "unix:/path", used with a
// custom transport) is passed through unchanged, with two exceptions that cannot
// be an endpoint: a value that does not parse ("127.0.0.1:8080/v1"), and an
// opaque one ("localhost:11434", "localhost:8080/v1": a host and port read as a
// scheme). The error is an InvalidArgumentError on "baseURL". An empty base URL
// is valid here (the caller's default or gate applies); a whitespace-only one is
// ValidateBaseURL's.
func ValidateBaseURLHost(baseURL string) error {
	if baseURL == "" || JSTrim(baseURL) == "" {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return providererrors.NewArgumentError("baseURL", "Invalid URL", err) // the TS message of new URL(baseURL)
	}
	const noHost = "baseURL must be an absolute URL that names a host (for example https://api.example.com/v1)"
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "":
		if u.Host == "" || u.Hostname() == "" {
			return providererrors.NewArgumentError("baseURL", noHost, nil)
		}
	default:
		if u.Opaque != "" {
			return providererrors.NewArgumentError("baseURL", noHost, nil)
		}
	}
	return nil
}

// CheckBaseURL is ValidateBaseURL followed by ValidateBaseURLHost: the whole
// base-URL check of a constructor, on the value as given. A constructor that
// cannot return an error records the result and fails every request with it
// (the headers-function mechanism of the openai and deepseek providers).
func CheckBaseURL(baseURL string) error {
	if err := ValidateBaseURL(baseURL); err != nil {
		return err
	}
	return ValidateBaseURLHost(baseURL)
}

// CheckBaseURLField is CheckBaseURL for a provider that has several endpoint
// fields (videoBaseURL, imageBaseURL, ...): the error names that field. An
// explicitly configured value that fails is NEVER replaced by a default: the
// caller records the error and fails every request that uses the field.
func CheckBaseURLField(field, baseURL string) error {
	err := CheckBaseURL(baseURL)
	if err == nil {
		return nil
	}
	var iae *providererrors.InvalidArgumentError
	if errwalk.AsTarget(err, &iae) {
		return providererrors.NewArgumentError(field, iae.Message, nil)
	}
	return providererrors.NewArgumentError(field, err.Error(), nil)
}

// RequireRealtimeBaseURL is the check every realtime / websocket URL builder
// makes on the base URL it derives the URL from: the scheme must be http, https,
// ws or wss and the URL must name a host. A base URL with any other scheme (it
// can be valid for a custom transport: "unix:///run/api.sock") or without a host
// would give a URL like "wss:///v1/realtime" that a dialer reads as the local
// machine, with the provider's key in the handshake headers; the builder
// returns this InvalidArgumentError instead (no URL, no headers). The error
// names the field "baseURL".
func RequireRealtimeBaseURL(raw string) error {
	return requireRealtime(raw)
}

// RequireRealtimeParts is RequireRealtimeBaseURL for a caller that has already
// parsed the URL (a WHATWG parse): the scheme and the host it found.
func RequireRealtimeParts(scheme, host string) error {
	switch strings.ToLower(scheme) {
	case "http", "https", "ws", "wss":
		if host != "" {
			return nil
		}
	}
	return providererrors.NewArgumentError("baseURL", "a realtime or websocket URL can only be built from an http, https, ws or wss base URL that names a host (for example https://api.example.com/v1)", nil)
}

func requireRealtime(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return providererrors.NewArgumentError("baseURL", "Invalid URL", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "ws", "wss":
		if u.Hostname() != "" {
			return nil
		}
	}
	return providererrors.NewArgumentError("baseURL", "a realtime or websocket URL can only be built from an http, https, ws or wss base URL that names a host (for example https://api.example.com/v1)", nil)
}

// FailingHeadersCtx wraps a per-request headers function so that, when err is
// not nil (an invalid explicit endpoint field recorded by the constructor), every
// request fails with err before anything is sent.
func FailingHeadersCtx(err error, inner func(context.Context) (map[string]string, error)) func(context.Context) (map[string]string, error) {
	if err == nil {
		return inner
	}
	return func(context.Context) (map[string]string, error) { return nil, err }
}
