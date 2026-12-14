package errors

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
)

func TestR121ProviderErrorJSONDoor(t *testing.T) {
	faultcell.RunAll(t, []faultcell.Cell{
		{Name: "invalid-response-data-error", Run: func(t *testing.T) {
			loop := new(any)
			*loop = loop
			got := NewInvalidResponseDataError(loop, "").Error()
			const want = "Invalid response data: [circular *interface {}]."
			if got != want {
				t.Fatalf("Error() = %q, want %q", got, want)
			}
		}},
	})
}
