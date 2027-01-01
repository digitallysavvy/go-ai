package fileutil

import (
	neturl "net/url"
	"strconv"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
)

// URLForText is raw as the SDK writes it into error text: scheme, host and
// path only (urlnorm.ForText, the one implementation; pkg/provider/errors
// uses it too).
func URLForText(raw string) string { return urlnorm.ForText(raw) }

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
