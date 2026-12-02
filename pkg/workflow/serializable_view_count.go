package workflow

import (
	"encoding/json"
	"errors"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// A Go value below a generic map or slice (a typed struct, pointer or map)
// reaches the view through json.Marshal, whose output is one copy of a shared
// value per path: a pointer ladder of k levels is 2^k values of JSON. The
// view of such a value cannot be built in less than its size, so the one
// pre-pass of the budget (cycleguard.Budget.CountJSON) walks every typed
// subtree the way encoding/json does, and a call whose typed subtrees repeat
// more than ajvMaxMarshaledWork values inside re-entered containers fails
// closed. A large plain value is validated as before.
var ajvMaxMarshaledWork = cycleguard.WorkLimit

// errAjvViewTooLarge reports an input whose JSON form repeats shared values
// more than ajvMaxMarshaledWork times in total.
var errAjvViewTooLarge = errors.New("workflow: input view too large")

// marshaledTooLarge walks the typed value v with the call's budget and
// reports whether the call is over it.
func (st *ajvViewState) marshaledTooLarge(v interface{}) bool {
	switch v.(type) {
	case nil, bool, string, float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, json.Number:
		return false
	}
	if st.budget == nil {
		st.budget = cycleguard.NewBudget(ajvMaxMarshaledWork)
	}
	return st.budget.CountJSON(v)
}
