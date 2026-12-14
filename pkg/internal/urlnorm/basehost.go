package urlnorm

import (
	neturl "net/url"
	"strings"
)

// BaseURLProblem says why a base URL cannot address a request.
type BaseURLProblem struct {
	// Message is the InvalidArgumentError message ("Invalid URL" for a value that
	// does not parse, the TS text of new URL(baseURL)).
	Message string
	// Cause is the parse error, when there is one.
	Cause error
}

const baseURLNoHost = "baseURL must be an absolute URL that names a host (for example https://api.example.com/v1)"

// CheckBaseURLHost is the one rule for the host of a provider base URL (Go is
// stricter than TS here). It applies to http and https base URLs, and to a
// value without a scheme: such a URL must parse and name a host. "https://",
// "https:///v1", "https://:8080/v1", "//", "/" and "api.example.com/v1" name
// none, and a request built from them would send the credential to the first
// path segment read as a host. A URL with any other scheme ("unix:///run/api.sock",
// used with a custom transport) passes unchanged, except a value that does not
// parse ("127.0.0.1:8080/v1") or an opaque one ("localhost:11434": a host and
// port read as a scheme). An empty base URL is valid (the caller's default
// applies); a whitespace-only one is the empty-base-URL check's, not this one's. It returns nil when the base
// URL is acceptable. It never panics.
func CheckBaseURLHost(baseURL string) *BaseURLProblem {
	if strings.TrimSpace(baseURL) == "" {
		return nil // empty: the default applies; whitespace-only is the empty-base-URL check's
	}
	u, err := neturl.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return &BaseURLProblem{Message: "Invalid URL", Cause: err}
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "":
		if u.Host == "" || u.Hostname() == "" {
			return &BaseURLProblem{Message: baseURLNoHost}
		}
	default:
		if u.Opaque != "" {
			return &BaseURLProblem{Message: baseURLNoHost}
		}
	}
	return nil
}
