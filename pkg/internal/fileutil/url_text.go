package fileutil

import (
	neturl "net/url"
	"strconv"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
)

// URLForText is raw as the SDK writes it into error text: scheme, host and
// path only. Userinfo, the query and the fragment are left out; the error
// keeps the URL as given in its own field (DownloadError.URL, *url.Error).
// TS formats the whole URL into some messages (readResponseWithSizeLimit,
// validateDownloadUrl, download-error); Go is stricter there.
func URLForText(raw string) string {
	if u, err := neturl.Parse(raw); err == nil && (u.Scheme != "" || u.Host != "") {
		u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
		return u.String()
	}
	// Not parseable: drop what may be userinfo (up to the last '@' before the
	// first '/' of the authority), then everything from the first '?' or '#'.
	s := raw
	if i := strings.Index(s, "//"); i >= 0 {
		rest := s[i+2:]
		end := strings.IndexByte(rest, '/')
		if end < 0 {
			end = len(rest)
		}
		if at := strings.LastIndexByte(rest[:end], '@'); at >= 0 {
			s = s[:i+2] + rest[at+1:]
		}
	}
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	return s
}

// ScrubURLText returns text with every URL carried by a *url.Error in err's
// chain (quoted, as url.Error writes it, or bare) in its URLForText form.
func ScrubURLText(text string, err error) string {
	_, _ = errwalk.Walk(err, errwalk.TypedDepth, func(e error) bool {
		ue, ok := e.(*neturl.Error)
		if !ok || ue == nil || ue.URL == "" {
			return false
		}
		clean := URLForText(ue.URL)
		if clean != ue.URL {
			text = strings.ReplaceAll(text, strconv.Quote(ue.URL), strconv.Quote(clean))
			text = strings.ReplaceAll(text, ue.URL, clean)
		}
		return false
	})
	return text
}

// WithURLText returns err, or, when err is a *url.Error whose URL carries
// userinfo, a query or a fragment, err under the text of ScrubURLText.
// errors.Is and errors.As reach err (and its URL) unchanged.
func WithURLText(err error) error {
	ue, ok := err.(*neturl.Error)
	if !ok || ue == nil || URLForText(ue.URL) == ue.URL {
		return err
	}
	return &urlTextError{err: err}
}

// urlTextError is an error whose text names its URL's host and path only.
type urlTextError struct{ err error }

func (e *urlTextError) Error() string { return ScrubURLText(e.err.Error(), e.err) }
func (e *urlTextError) Unwrap() error { return e.err }

// Timeout and Temporary forward the net.Error view of the wrapped error.
func (e *urlTextError) Timeout() bool {
	t, ok := e.err.(interface{ Timeout() bool })
	return ok && t.Timeout()
}

func (e *urlTextError) Temporary() bool {
	t, ok := e.err.(interface{ Temporary() bool })
	return ok && t.Temporary()
}
