package deepseek

import (
	"math"
	"testing"
)

func TestDeepseekCreatedTimestamp(t *testing.T) {
	if !deepseekCreatedTimestamp(math.NaN()).IsZero() {
		t.Fatal("NaN should return zero time")
	}
	if deepseekCreatedTimestamp(1700000000).Unix() != 1700000000 {
		t.Fatal("unexpected timestamp")
	}
}
