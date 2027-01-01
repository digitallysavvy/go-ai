package ai

import (
	"errors"
	"math/bits"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS toolSearch rejects a maxResults that is not Number.isSafeInteger, so an
// integer above 2**53-1 is an InvalidArgumentError; 2**53-1 itself is valid.
func TestCore12ToolSearchRejectsMaxResultsAboveMaxSafeInteger(t *testing.T) {
	if bits.UintSize < 64 {
		t.Skip("an int cannot exceed 2**53-1 on this platform")
	}
	const maxSafe = int64(1)<<53 - 1
	call := func(v int64) (err error) {
		defer func() {
			if r := recover(); r != nil {
				e, ok := r.(error)
				if !ok {
					t.Fatalf("panic value %#v is not an error", r)
				}
				err = e
			}
		}()
		ToolSearch(ToolSearchConfig{MaxResults: int(v)})
		return nil
	}
	if err := call(maxSafe); err != nil {
		t.Fatalf("MaxResults 2**53-1: %v, want accepted", err)
	}
	for _, v := range []int64{maxSafe + 1, maxSafe + 2, 1 << 62} {
		var argErr *providererrors.InvalidArgumentError
		if err := call(v); !errors.As(err, &argErr) || argErr.Message != "maxResults must be a positive safe integer." {
			t.Errorf("MaxResults %d: err %v, want the InvalidArgumentError", v, err)
		}
	}
}
