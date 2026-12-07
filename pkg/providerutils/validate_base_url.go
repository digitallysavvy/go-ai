package providerutils

import (
	"net/url"
	"strings"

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
// ValidateBaseURL (Go is stricter than TS here): a non-empty base URL must
// name a host. "https://", "http://", "/", a relative URL ("api.example.com/v1")
// and "localhost:8080/v1" (parsed as a scheme) have none, and a request built
// from them would send the credential to the first path segment as a host
// ("https://messages/...") or, after trailing-slash normalisation, fall back
// to a default host. The error is an InvalidArgumentError on "baseURL". An
// empty base URL is valid here (the caller's default or gate applies); a
// whitespace-only one is ValidateBaseURL's.
func ValidateBaseURLHost(baseURL string) error {
	if baseURL == "" || JSTrim(baseURL) == "" {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return providererrors.NewArgumentError("baseURL", "Invalid URL", err) // the TS message of new URL(baseURL)
	}
	if u.Host == "" || u.Hostname() == "" {
		return providererrors.NewArgumentError("baseURL", "baseURL must be an absolute URL that names a host (for example https://api.example.com/v1)", nil)
	}
	return nil
}
