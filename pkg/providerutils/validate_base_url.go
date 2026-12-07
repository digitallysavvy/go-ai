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
