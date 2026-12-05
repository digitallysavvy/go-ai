package providerutils

import (
	"context"
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Round 118: ResolveAPIKey with a credential function. An empty or blank result
// is a LoadAPIKeyError (round 117 ruling), except for an Optional credential
// (the Open Responses key), which resolves to no credential. An error, a panic
// and a good key behave the same either way, and the key never leaks into the
// error text of the empty case.
func TestR118providersResolveAPIKeyFuncEmptyAndOptional(t *testing.T) {
	const key = "r118-" + "secret-key"
	fn := func(v string, err error) APIKeyFunc {
		return func(context.Context) (string, error) { return v, err }
	}
	for _, optional := range []bool{false, true} {
		for _, c := range []struct {
			name string
			fn   APIKeyFunc
			want string // "key", "none" (empty, nil error), "load-error", "error", "panic-error"
		}{
			{"good", fn(key, nil), "key"},
			{"empty", fn("", nil), "none"},
			{"blank", fn(" \t\n", nil), "none"},
			{"error", fn("", errors.New("vault down")), "error"},
			{"panic", func(context.Context) (string, error) { panic("boom " + key) }, "panic-error"},
		} {
			got, err := ResolveAPIKey(context.Background(), ResolveAPIKeyOptions{APIKeyFunc: c.fn, Description: "Test", Optional: optional})
			var lerr *providererrors.LoadAPIKeyError
			switch c.want {
			case "key":
				if err != nil || got != key {
					t.Errorf("optional=%v %s: got %q, %v", optional, c.name, got, err)
				}
			case "none":
				if optional && (err != nil || got != "") {
					t.Errorf("optional=%v %s: got %q, %v, want no credential and no error", optional, c.name, got, err)
				}
				if !optional && (!errors.As(err, &lerr) || got != "") {
					t.Errorf("optional=%v %s: got %q, %v, want a LoadAPIKeyError", optional, c.name, got, err)
				}
			case "error":
				if err == nil || err.Error() != "vault down" {
					t.Errorf("optional=%v %s: err %v", optional, c.name, err)
				}
			case "panic-error":
				if !errors.As(err, &lerr) {
					t.Errorf("optional=%v %s: a panic must be a LoadAPIKeyError, got %v", optional, c.name, err)
				}
			}
		}
	}
}
