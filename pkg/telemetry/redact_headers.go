package telemetry

import (
	"reflect"
	"strings"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// IsCredentialHeader reports whether an HTTP header name carries a
// credential, case-insensitively and ignoring surrounding spaces. The rule in
// one sentence: a header is a credential when its name is one of
// authorization, proxy-authorization, cookie, set-cookie, x-api-key, api-key,
// x-goog-api-key, x-amz-security-token, x-auth-token, or contains token,
// secret, password, credential, signature or authorization, or ends in
// the word key or auth (the whole name or after a hyphen: x-signing-key, but
// not monkey) or apikey, unless the name is a count or a limit
// (ratelimit / rate-limit anywhere, a plural "tokens" word, token-count /
// token-ttl / token-limit, an idempotency or cache key, the websocket
// handshake key). Unknown ordinary names stay visible. Telemetry keeps the
// name and replaces the value of such a header by "[redacted]" in every
// event, span attribute and subscriber payload. provider.SerializableConfig
// also drops the entries of a header container that this rule matches, in
// addition to its own credential-name rules.
func IsCredentialHeader(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	switch n {
	case "authorization", "proxy-authorization", "cookie", "set-cookie", "x-api-key", "api-key",
		"x-goog-api-key", "x-amz-security-token", "x-auth-token":
		return true
	}
	n = strings.ReplaceAll(n, "_", "-")
	if isCountOrLimitHeader(n) {
		return false
	}
	for _, w := range []string{"token", "secret", "password", "credential", "signature", "authorization"} {
		if strings.Contains(n, w) {
			return true
		}
	}
	if strings.HasSuffix(n, "apikey") {
		return true
	}
	for _, w := range []string{"key", "auth"} {
		if n == w || strings.HasSuffix(n, "-"+w) {
			return true
		}
	}
	return false
}

// isCountOrLimitHeader reports names that mention a token / key word but carry
// a number or a non-secret identifier (n is lower case, hyphen separated).
func isCountOrLimitHeader(n string) bool {
	if strings.Contains(n, "ratelimit") || strings.Contains(n, "rate-limit") ||
		strings.Contains(n, "idempotency") || strings.Contains(n, "cache-key") ||
		strings.HasPrefix(n, "sec-websocket-") {
		return true
	}
	// Walk the hyphen-separated words without allocating (strings.Split
	// would allocate once per header on every telemetry event).
	prev := ""
	for rest := n; ; {
		seg, tail, more := strings.Cut(rest, "-")
		if seg == "tokens" {
			return true
		}
		if prev == "token" {
			switch seg {
			case "count", "ttl", "limit", "remaining", "reset", "usage":
				return true
			}
		}
		if !more {
			return false
		}
		prev, rest = seg, tail
	}
}

// redactHeaderMap redacts the credential header values of a map keyed by
// header name (map[string]string, http.Header, map[string]interface{}):
// names stay, values become "[redacted]" (a list value becomes a one-element
// list). The input is never modified.
func redactHeaderMap(f reflect.Value) (reflect.Value, bool) {
	if !f.IsValid() || f.Kind() != reflect.Map || f.IsNil() || f.Type().Key().Kind() != reflect.String {
		return f, false
	}
	var out reflect.Value
	it := f.MapRange()
	for it.Next() {
		if !IsCredentialHeader(it.Key().String()) {
			continue
		}
		if !out.IsValid() {
			out = reflect.MakeMapWithSize(f.Type(), f.Len())
			for it2 := f.MapRange(); it2.Next(); {
				out.SetMapIndex(it2.Key(), it2.Value())
			}
		}
		out.SetMapIndex(it.Key(), redactedHeaderValue(f.Type().Elem()))
	}
	if !out.IsValid() {
		return f, false
	}
	return out, true
}

func redactedHeaderValue(t reflect.Type) reflect.Value {
	marker := reflect.ValueOf(redactedToolValue)
	switch {
	case t.Kind() == reflect.String:
		return marker.Convert(t)
	case t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.String:
		s := reflect.MakeSlice(t, 1, 1)
		s.Index(0).Set(marker.Convert(t.Elem()))
		return s
	case marker.Type().AssignableTo(t):
		v := reflect.New(t).Elem()
		v.Set(marker)
		return v
	}
	return reflect.Zero(t)
}

// redactProviderErrorHeaders gives a telemetry-only copy of a provider error
// (found through errors.As) whose response headers have the credential values
// redacted (a Set-Cookie of a failed call). Wrapping errors are dropped, as
// for a download error; errors.As still finds the *ProviderError.
func redactProviderErrorHeaders(p *providererrors.ProviderError) (*providererrors.ProviderError, bool) {
	if p == nil {
		return p, false
	}
	headers, ok := redactHeaderMap(reflect.ValueOf(p.ResponseHeaders))
	if !ok {
		return p, false
	}
	cp := *p
	cp.ResponseHeaders = headers.Interface().(map[string]string)
	return &cp, true
}
