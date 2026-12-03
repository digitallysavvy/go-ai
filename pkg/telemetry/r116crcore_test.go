package telemetry

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

func r116crcoreTree(d int) any {
	if d == 0 {
		return "x"
	}
	return []any{r116crcoreTree(d - 1), r116crcoreTree(d - 1)}
}

// A plain tree is accepted at any size: an interface slot holding a container
// is not a second entry of it (walkKinds rejected every tree past the limit).
func TestR116crcoreWalkKindsPlainTreeAccepted(t *testing.T) {
	defer cycleguard.SetWorkLimitForTest(50000)()
	v := r116crcoreTree(17)
	if _, _, ok := walkKinds(reflect.ValueOf(v), func(rv reflect.Value) (reflect.Value, bool, bool) { return rv, false, false }); !ok {
		t.Error("walkKinds rejected a plain tree")
	}
	if _, _, ok := mapTools(v); !ok {
		t.Error("mapTools rejected a plain tree")
	}
}
