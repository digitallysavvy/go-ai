package jsonexact

import (
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

var errTooLarge = errors.New("too large once its shared values are expanded")

func init() {
	// forbiddenPrototype walks a value decoded from bytes: only CheckPrototype
	// reaches it, so a value that cannot be encoded is an error before any walk.
	adversarial.Register(adversarial.Entry{
		Name:  "internal/jsonexact.forbiddenPrototype",
		Check: kindsmatrix.ErrorOnCycle("cycle", adversarial.GroupMarshaler),
		Call: func(v any) (any, error) {
			// the entry encodes its input first (the walker only ever sees decoded
			// bytes): a value whose JSON form expands shared values past the limit
			// is not encoded
			if cycleguard.JSONExceeds(v, cycleguard.WorkLimit) {
				return nil, errTooLarge
			}
			b, err := kindsmatrix.Encode(map[string]any{"constructor": 1, "v": v})
			if err != nil {
				return nil, err
			}
			return nil, CheckPrototype(b)
		},
	})
	// sentinelWalk.value walks the caller's decode target after a decode that
	// met a number beyond the double range.
	adversarial.Register(adversarial.Entry{
		Name: "internal/jsonexact.sentinelWalk.value",
		Call: func(v any) (any, error) {
			return nil, Decode([]byte(`{"a":1e999,"b":[1e999,{"c":-1e999}]}`), v)
		},
	})
}

var references = map[string]string{
	"internal/jsonexact.forbiddenPrototype": kindsmatrix.ReferenceCommit,
	"internal/jsonexact.sentinelWalk.value": kindsmatrix.ReferenceCommit,
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
