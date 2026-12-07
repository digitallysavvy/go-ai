package moonshot

import (
	"math"
	"testing"
)

func TestMoonshotCreatedTimestamp(t *testing.T) {
	if !moonshotCreatedTimestamp(math.NaN()).IsZero() {
		t.Fatal("NaN should return zero time")
	}
	if moonshotCreatedTimestamp(1700000000).Unix() != 1700000000 {
		t.Fatal("unexpected timestamp")
	}
}
