package telemetry

import (
	"reflect"
	"strings"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// IsCredentialHeader reports whether an HTTP header name carries a
// credential, case-insensitively: authorization, proxy-authorization, cookie,
// set-cookie, x-api-key, api-key, x-goog-api-key, x-amz-security-token,
// x-auth-token; any name containing token, secret, password, credential or
// signature; any name ending in -key, _key or apikey (names containing
// "idempotency" are not credentials). Telemetry keeps the name and replaces
// the value of such a header by "[redacted]" in every event, span attribute
// and subscriber payload. This is the single list: pkg/provider imports this
// package, so its config sanitizer can call it (CR) instead of keeping its
// own.
func IsCredentialHeader(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	switch n {
	case "authorization", "proxy-authorization", "cookie", "set-cookie", "x-api-key", "api-key",
		"x-goog-api-key", "x-amz-security-token", "x-auth-token":
		return true
	}
	if strings.Contains(n, "idempotency") {
		return false
	}
	for _, w := range []string{"token", "secret", "password", "credential", "signature"} {
		if strings.Contains(n, w) {
			return true
		}
	}
	return strings.HasSuffix(n, "-key") || strings.HasSuffix(n, "_key") || strings.HasSuffix(n, "apikey")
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
