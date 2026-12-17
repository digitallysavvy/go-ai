package mistral

import (
	"math"
	"testing"
	"time"
)

// TS createLanguageModelResponseMetadata is new Date(created * 1000). A value
// whose milliseconds lie outside the JS Date range (|t| > 8.64e15) is an
// Invalid Date: no timestamp, as every other provider's copy of this
// conversion already returns. Converting the overflowing value gave a
// platform-dependent time instead.
func TestMistralCreatedTimestampOutsideTheJSDateRangeIsNoTimestamp(t *testing.T) {
	for _, created := range []float64{1e300, -1e300, 8.64e12 + 1, math.MaxFloat64} {
		c := created
		if got := mistralCreatedTimestamp(&c); !got.IsZero() {
			t.Errorf("created %v: timestamp %v, want none", created, got)
		}
	}
	for _, tc := range []struct {
		created float64
		want    time.Time
	}{
		{0, time.UnixMilli(0)},
		{1.5, time.UnixMilli(1500)},
		{8.64e12, time.UnixMilli(8.64e15)},
		{-8.64e12, time.UnixMilli(-8.64e15)},
	} {
		c := tc.created
		if got := mistralCreatedTimestamp(&c); !got.Equal(tc.want) {
			t.Errorf("created %v: timestamp %v, want %v", tc.created, got, tc.want)
		}
	}
	if got := mistralCreatedTimestamp(nil); !got.IsZero() {
		t.Errorf("absent created: timestamp %v, want none", got)
	}
}
