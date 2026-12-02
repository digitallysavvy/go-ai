package workflow

import (
	"encoding/json"
	"errors"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// A Go value below a generic map or slice (a typed struct, pointer or map)
// reaches the view through json.Marshal, whose output is one copy of a shared
// value per path: a pointer ladder of k levels is 2^k values of JSON. The
// view of such a value cannot be built in less than its size, so the values
// its JSON form REPEATS (cycleguard.SharedRepeats: linear in the distinct
// values; 0 for a tree of any size) are counted first, and a call whose typed
// subtrees repeat more than ajvMaxMarshaledValues values fails closed. A large
// plain value is validated as before.
var ajvMaxMarshaledValues = 1 << 23

// errAjvViewTooLarge reports an input whose JSON form repeats shared values
// more than ajvMaxMarshaledValues times in total.
var errAjvViewTooLarge = errors.New("workflow: input view too large")

// marshaledValues is the number of values the JSON form of v repeats because
// a container is shared, saturated just above the budget.
func (st *ajvViewState) marshaledValues(v interface{}) int {
	switch v.(type) {
	case nil, bool, string, float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, json.Number:
		return 1
	}
	return cycleguard.SharedRepeats(v, ajvMaxMarshaledValues)
}
