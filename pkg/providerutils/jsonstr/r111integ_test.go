package jsonstr

import (
	"errors"
	"net/http"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

type r111integPanics struct{ v interface{} }

func (p r111integPanics) MarshalJSON() ([]byte, error) { panic(p.v) }

// Both recovering encoders report a caller panic with the shared sentinel
// cycleguard.ErrMarshalPanic and let http.ErrAbortHandler through, as
// cycleguard.CatchMarshal does (core and prov of round 111 each wrote one).
func TestR111integRecoveringMatchesCatchMarshal(t *testing.T) {
	for name, enc := range map[string]func(interface{}) ([]byte, error){"Marshal": Marshal, "StdMarshalRecovering": StdMarshalRecovering} {
		_, err := enc(map[string]interface{}{"x": r111integPanics{"boom"}})
		var mpe *MarshalPanicError
		if !errors.As(err, &mpe) || !errors.Is(err, cycleguard.ErrMarshalPanic) {
			t.Errorf("%s: err = %v, want a MarshalPanicError wrapping cycleguard.ErrMarshalPanic", name, err)
		}
		func() {
			defer func() {
				if r := recover(); r != http.ErrAbortHandler { //nolint:errorlint // the sentinel itself
					t.Errorf("%s: recovered %v, want http.ErrAbortHandler", name, r)
				}
			}()
			_, _ = enc(r111integPanics{http.ErrAbortHandler})
			t.Errorf("%s: ErrAbortHandler was swallowed", name)
		}()
	}
}
