package jsonorder

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
)

func TestR121JSONOrderDeath(t *testing.T) {
	faultcell.RunAll(t, []faultcell.Cell{
		{Name: "Hinted-MarshalJSON-pointer-loop", Run: func(t *testing.T) {
			loop := new(any)
			*loop = loop
			_, err := (Hinted{V: loop}).MarshalJSON()
			var unsupported *json.UnsupportedValueError
			if !errors.As(err, &unsupported) {
				t.Fatalf("MarshalJSON returned %v, want a cycle error", err)
			}
		}},
	})
}
