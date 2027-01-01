//go:build tsportred

package ai

import (
	"fmt"
	"reflect"
	"strconv"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS: packages/ai/src/tool-search/tool-search.test.ts :: toolSearch options > rejects an invalid maxResults of %s
func TestTSPortCodexSmallInvalidToolSearchLimit(t *testing.T) {
	limits := []int{0, -1}
	var beyondSafe int64 = 1 << 53
	if strconv.IntSize == 64 {
		limits = append(limits, int(beyondSafe))
	}
	// A Go int cannot express the fractional, NaN or infinite TS inputs.
	for _, limit := range limits {
		t.Run(fmt.Sprintf("limit=%d", limit), func(t *testing.T) {
			defer func() {
				got := recover()
				want := &providererrors.InvalidArgumentError{
					Field: "maxResults", Value: limit, Message: "maxResults must be a positive safe integer.",
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("panic = %#v, want %#v", got, want)
				}
			}()
			ToolSearch(ToolSearchConfig{MaxResults: limit})
		})
	}
}
