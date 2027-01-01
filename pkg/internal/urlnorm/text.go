// Package urlnorm holds URL helpers shared by leaf packages.
package urlnorm

import (
	"errors"
	neturl "net/url"
	"strconv"
	"strings"
)

// ForText is raw as the SDK writes it into error text: scheme, host and
// path only. Userinfo, the query and the fragment are left out; the error
// keeps the URL as given in its own field (DownloadError.URL, *url.Error).
func ForText(raw string) string {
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

// ScrubErrorText returns text with the URL of the first *url.Error in err's
// chain (quoted, as url.Error writes it, or bare) in its ForText form.
func ScrubErrorText(text string, err error) string {
	var ue *neturl.Error
	if !errors.As(err, &ue) || ue == nil || ue.URL == "" {
		return text
	}
	clean := ForText(ue.URL)
	if clean == ue.URL {
		return text
	}
	text = strings.ReplaceAll(text, strconv.Quote(ue.URL), strconv.Quote(clean))
	return strings.ReplaceAll(text, ue.URL, clean)
}
