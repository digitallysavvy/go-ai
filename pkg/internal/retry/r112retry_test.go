package retry

import (
	"fmt"
	"math"
	"testing"
	"time"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS a13a1daa1c getRetryDelayInMs: exported with the stream's response
// headers as a fallback; names are matched case-insensitively.

var r112retryNow = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func r112retryErr(h map[string]string) error {
	return &providererrors.ProviderError{Message: "overloaded", StatusCode: 503, ResponseHeaders: h}
}

func TestR112retryStreamDelayHeaders(t *testing.T) {
	const exp = 2000.0
	for _, tc := range []struct {
		name string
		err  error
		fb   map[string]string
		want time.Duration
	}{
		{"no headers", fmt.Errorf("x"), nil, 2 * time.Second},
		{"retry-after seconds", nil, map[string]string{"retry-after": "1"}, time.Second},
		{"retry-after-ms", nil, map[string]string{"retry-after-ms": "125"}, 125 * time.Millisecond},
		{"capitalised names", nil, map[string]string{"Retry-After": "1"}, time.Second},
		{"http date", nil, map[string]string{"retry-after": "Thu, 01 Jan 2026 00:00:01 GMT"}, time.Second},
		{"http date in the past", nil, map[string]string{"retry-after": "Wed, 31 Dec 2025 23:59:59 GMT"}, 2 * time.Second},
		{"ms wins over seconds", nil, map[string]string{"Retry-After-Ms": "125", "retry-after": "1"}, 125 * time.Millisecond},
		{"invalid ms falls to seconds", nil, map[string]string{"retry-after-ms": "x", "retry-after": "1"}, time.Second},
		{"invalid", nil, map[string]string{"retry-after": "invalid"}, 2 * time.Second},
		{"negative ms", nil, map[string]string{"retry-after-ms": "-1"}, 2 * time.Second},
		{"negative seconds", nil, map[string]string{"retry-after": "-5"}, 2 * time.Second},
		{"negative zero", nil, map[string]string{"retry-after-ms": "-0"}, 0},
		{"60 seconds is not below the bound", nil, map[string]string{"retry-after": "60"}, 2 * time.Second},
		{"59.999 seconds", nil, map[string]string{"retry-after": "59.999"}, 59999 * time.Millisecond},
		{"NaN", nil, map[string]string{"retry-after-ms": "NaN"}, 2 * time.Second},
		{"Infinity", nil, map[string]string{"retry-after-ms": "Infinity"}, 2 * time.Second},
		{"-Infinity", nil, map[string]string{"retry-after": "-Infinity"}, 2 * time.Second},
		{"huge ms", nil, map[string]string{"retry-after-ms": "1e300"}, 2 * time.Second},
		{"huge seconds", nil, map[string]string{"retry-after": "9e18"}, 2 * time.Second},
		{"empty values", nil, map[string]string{"retry-after-ms": "", "retry-after": ""}, 2 * time.Second},
		{"error headers win over the stream's", r112retryErr(map[string]string{"Retry-After-Ms": "100"}), map[string]string{"retry-after": "1"}, 100 * time.Millisecond},
		{"error without headers uses the stream's", r112retryErr(nil), map[string]string{"retry-after": "1"}, time.Second},
		{"error with empty headers does not fall back", r112retryErr(map[string]string{}), map[string]string{"retry-after": "1"}, 2 * time.Second},
		{"wrapped error", fmt.Errorf("wrapped: %w", r112retryErr(map[string]string{"retry-after-ms": "7"})), nil, 7 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := StreamDelay(tc.err, tc.fb, exp, r112retryNow); got != tc.want {
				t.Fatalf("delay = %v, want %v", got, tc.want)
			}
		})
	}
}

// A header delay below a huge exponential delay passes the bound; it must not
// overflow Duration, and no input gives a negative duration.
func TestR112retryStreamDelayNeverNegativeOrOverflows(t *testing.T) {
	maxD := time.Duration(math.MaxInt64)
	for _, exp := range []float64{0, -1, math.NaN(), 1, 2000, 1e12, 9.3e18, 1e300, math.MaxFloat64, math.Inf(1), math.Inf(-1)} {
		for _, h := range []map[string]string{
			nil, {"retry-after-ms": "-1"}, {"retry-after-ms": "NaN"}, {"retry-after-ms": "1e15"}, {"retry-after-ms": "9.3e18"},
			{"retry-after": "1e12"}, {"retry-after": "Sat, 01 Jan 275000 00:00:00 GMT"}, {"retry-after": "Mon, 01 Jan 0001 00:00:00 GMT"},
			{"retry-after-ms": "Infinity"}, {"retry-after-ms": "1e308"},
		} {
			d := StreamDelay(nil, h, exp, r112retryNow)
			if d < 0 {
				t.Fatalf("exp %v headers %v: negative delay %v", exp, h, d)
			}
			if exp > 9.3e15 && len(h) == 0 && d != maxD {
				t.Fatalf("exp %v: delay %v does not saturate", exp, d)
			}
		}
	}
	// A header below a 1e15 ms exponential delay is used exactly.
	if got := StreamDelay(nil, map[string]string{"retry-after-ms": "1e12"}, 1e15, r112retryNow); got != time.Duration(1e18) {
		t.Fatalf("delay = %v", got)
	}
	// 9.3e18 ms is more than Duration holds: saturate, never wrap.
	if got := StreamDelay(nil, map[string]string{"retry-after-ms": "9.3e18"}, 1e19, r112retryNow); got != maxD {
		t.Fatalf("delay = %v", got)
	}
}

func TestR112retryMsToDuration(t *testing.T) {
	for in, want := range map[float64]time.Duration{
		math.NaN(): 0, -1: 0, 0: 0, 1.5: 1500 * time.Microsecond,
		math.Inf(1): time.Duration(math.MaxInt64), 1e300: time.Duration(math.MaxInt64),
		math.Inf(-1): 0, -1e300: 0, 0.1: 100 * time.Microsecond, 1e12: time.Duration(1e18),
		// The boundary: the largest delay that fits is used exactly (to the
		// float's precision); one past it and 2^63 ns saturate.
		9223372036854: time.Duration(9223372036854000000),
		float64(math.MaxInt64) / float64(time.Millisecond):                            time.Duration(math.MaxInt64),
		math.Nextafter(float64(math.MaxInt64)/float64(time.Millisecond), math.Inf(1)): time.Duration(math.MaxInt64),
		2 * float64(math.MaxInt64) / float64(time.Millisecond):                        time.Duration(math.MaxInt64),
	} {
		if got := msToDuration(in); got != want {
			t.Errorf("msToDuration(%v) = %v, want %v", in, got, want)
		}
	}
}
