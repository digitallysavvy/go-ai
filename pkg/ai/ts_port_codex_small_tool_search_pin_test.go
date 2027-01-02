package ai

import (
	"reflect"
	"strconv"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Go pin for tool-search.test.ts:53, "rejects an invalid maxResults of %s" (ruling 34).
func TestTSPortCodexSmallToolSearchLimitPin(t *testing.T) {
	t.Run("ZeroUsesDefault", func(t *testing.T) {
		tool := ToolSearch(ToolSearchConfig{MaxResults: 0})
		if got := tool.ToolSearchMaxResults; got != 5 {
			t.Errorf("maxResults = %d, want five", got)
		}
	})
	t.Run("NegativeRejected", func(t *testing.T) {
		defer func() {
			want := &providererrors.InvalidArgumentError{
				Field: "maxResults", Value: -1, Message: "maxResults must be a positive safe integer.",
			}
			if got := recover(); !reflect.DeepEqual(got, want) {
				t.Errorf("panic = %#v, want %#v", got, want)
			}
		}()
		ToolSearch(ToolSearchConfig{MaxResults: -1})
	})
	if strconv.IntSize == 64 {
		t.Run("AboveJSSafeInteger", func(t *testing.T) {
			limit := int64(1) << 53
			if got := ToolSearch(ToolSearchConfig{MaxResults: int(limit)}).ToolSearchMaxResults; int64(got) != limit {
				t.Errorf("maxResults = %d, want %d", got, limit)
			}
		})
	}
}
