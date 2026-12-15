package retry

import (
	"context"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
)

// Ports of packages/ai/src/util/retry-with-exponential-backoff.test.ts
// (retryWithExponentialBackoffRespectingRetryHeaders, ai@7.0.187).
//
// The TS function is configured maxRetries 2, initialDelayInMs 2000,
// backoffFactor 2, shouldRetry = retryable APICallError or GatewayError. The
// Go counterpart is Do with the Config pkg/ai builds for its model calls
// (generate.go doGenerateWithGatewayRetryRaw: MaxRetries 2, InitialDelay 2s,
// Multiplier 2, no jitter), whose wait is calculateDelay. TS uses fake timers
// and asserts "the retry has not happened at delay-100ms and has happened at
// delay+100ms", which pins the wait to the delay; the delay cases assert that
// wait directly (calculateDelay is what Do passes to its timer), which does
// not need seconds of wall clock. The Gateway cases that assert call counts run
// Do for real. TS APICallError is providererrors.ProviderError (isRetryable
// true is Retryable=true).

func tsPC15Cfg() Config {
	return Config{MaxRetries: 2, InitialDelay: 2 * time.Second, Multiplier: 2, Jitter: false, ShouldRetry: IsRetryable}
}

func tsPC15API(status int, headers map[string]string) *providererrors.ProviderError {
	retryable := true
	return &providererrors.ProviderError{Message: "Rate limited", StatusCode: status, ResponseHeaders: headers, Retryable: &retryable}
}

func TestTSPortCore15_RetryHeaderDelays(t *testing.T) {
	cases := []struct {
		name    string
		headers map[string]string
		want    time.Duration
	}{
		// TS: packages/ai/src/util/retry-with-exponential-backoff.test.ts :: retryWithExponentialBackoffRespectingRetryHeaders > should use rate limit header delay when present and reasonable
		{"should use rate limit header delay when present and reasonable", map[string]string{"retry-after-ms": "3000"}, 3000 * time.Millisecond},
		// TS: packages/ai/src/util/retry-with-exponential-backoff.test.ts :: retryWithExponentialBackoffRespectingRetryHeaders > should parse retry-after header in seconds
		{"should parse retry-after header in seconds", map[string]string{"retry-after": "5"}, 5 * time.Second},
		// TS: packages/ai/src/util/retry-with-exponential-backoff.test.ts :: retryWithExponentialBackoffRespectingRetryHeaders > should use exponential backoff when rate limit delay is too long
		{"should use exponential backoff when rate limit delay is too long", map[string]string{"retry-after-ms": "70000"}, 2 * time.Second},
		// TS: packages/ai/src/util/retry-with-exponential-backoff.test.ts :: retryWithExponentialBackoffRespectingRetryHeaders > should fall back to exponential backoff when no rate limit headers
		{"should fall back to exponential backoff when no rate limit headers", map[string]string{}, 2 * time.Second},
		// TS: packages/ai/src/util/retry-with-exponential-backoff.test.ts :: retryWithExponentialBackoffRespectingRetryHeaders > should handle invalid rate limit header values
		{"should handle invalid rate limit header values", map[string]string{"retry-after-ms": "invalid", "retry-after": "not-a-number"}, 2 * time.Second},
		// TS: packages/ai/src/util/retry-with-exponential-backoff.test.ts :: retryWithExponentialBackoffRespectingRetryHeaders > with mocked provider responses > should handle Anthropic 429 response with retry-after-ms header
		{"should handle Anthropic 429 response with retry-after-ms header", map[string]string{"retry-after-ms": "5000", "x-request-id": "req_123456"}, 5 * time.Second},
		// TS: packages/ai/src/util/retry-with-exponential-backoff.test.ts :: retryWithExponentialBackoffRespectingRetryHeaders > with mocked provider responses > should handle OpenAI 429 response with retry-after header
		{"should handle OpenAI 429 response with retry-after header", map[string]string{"retry-after": "30", "x-request-id": "req_abcdef123456"}, 30 * time.Second},
		// TS: packages/ai/src/util/retry-with-exponential-backoff.test.ts :: retryWithExponentialBackoffRespectingRetryHeaders > with mocked provider responses > should prefer retry-after-ms over retry-after when both present
		{"should prefer retry-after-ms over retry-after when both present", map[string]string{"retry-after-ms": "3000", "retry-after": "10"}, 3 * time.Second},
		// TS: packages/ai/src/util/retry-with-exponential-backoff.test.ts :: retryWithExponentialBackoffRespectingRetryHeaders > with mocked provider responses > should fall back to exponential backoff when rate limit delay is negative
		{"should fall back to exponential backoff when rate limit delay is negative", map[string]string{"retry-after-ms": "-1000"}, 2 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := calculateDelay(1, tsPC15Cfg(), tsPC15API(429, tc.headers)); got != tc.want {
				t.Errorf("first retry delay = %v, want %v", got, tc.want)
			}
		})
	}
}

// TS: packages/ai/src/util/retry-with-exponential-backoff.test.ts :: retryWithExponentialBackoffRespectingRetryHeaders > with mocked provider responses > should handle multiple retries with exponential backoff progression
func TestTSPortCore15_RetryMultipleProgression(t *testing.T) {
	// TS advances 5000ms (second call made) then 4000ms more (third call
	// made): the first wait is at most 5000ms, the second at most 4000ms.
	// Header 5000ms is within 60s, so the first wait is exactly 5000ms; header
	// 2000ms is within 60s, so the second wait is 2000ms (the TS comment says
	// the 4000ms exponential delay applies, but getRetryDelayInMs returns the
	// header when it is below 60s; the TS assertion only bounds it by 4000ms).
	cfg := tsPC15Cfg()
	first := calculateDelay(1, cfg, tsPC15API(429, map[string]string{"retry-after-ms": "5000"}))
	second := calculateDelay(2, cfg, tsPC15API(429, map[string]string{"retry-after-ms": "2000"}))
	if first != 5*time.Second {
		t.Errorf("first wait = %v, want 5s", first)
	}
	if second > 4*time.Second {
		t.Errorf("second wait = %v, want at most 4s", second)
	}
	if second != 2*time.Second {
		t.Errorf("second wait = %v, want the 2s header value", second)
	}
}

// TS: packages/ai/src/util/retry-with-exponential-backoff.test.ts :: retryWithExponentialBackoffRespectingRetryHeaders > with mocked provider responses > should handle retry-after header with HTTP date format
func TestTSPortCore15_RetryAfterHTTPDate(t *testing.T) {
	// The base time is 1700000000000 ms; the header is baseTime+5000 as
	// toUTCString. calculateDelay reads the wall clock, so the clock-injected
	// retryHeaderMs it calls is used with that fixed time.
	base := time.UnixMilli(1700000000000)
	header := base.Add(5 * time.Second).UTC().Format(time.RFC1123)
	header = header[:len(header)-3] + "GMT" // RFC1123 prints "UTC"; toUTCString prints GMT
	ms, ok := retryHeaderMs(tsPC15API(429, map[string]string{"retry-after": header}), nil, 2000, base)
	if !ok {
		t.Fatalf("retry-after %q was not used", header)
	}
	if got := msToDuration(ms); got != 5*time.Second {
		t.Errorf("wait = %v, want 5s", got)
	}
}

func tsPC15DoOnce(t *testing.T, first error) (calls int32, elapsed time.Duration, result string, err error) {
	t.Helper()
	start := time.Now()
	err = Do(context.Background(), tsPC15Cfg(), func(ctx context.Context) error {
		if atomic.AddInt32(&calls, 1) == 1 {
			return first
		}
		result = "success"
		return nil
	})
	return calls, time.Since(start), result, err
}

func TestTSPortCore15_RetryGatewayErrors(t *testing.T) {
	// TS: packages/ai/src/util/retry-with-exponential-backoff.test.ts :: retryWithExponentialBackoffRespectingRetryHeaders > with Gateway errors > should retry on GatewayInternalServerError
	t.Run("should retry on GatewayInternalServerError", func(t *testing.T) {
		t.Parallel()
		calls, elapsed, result, err := tsPC15DoOnce(t, gatewayerrors.NewGatewayInternalServerError("Internal server error", 503, nil, ""))
		// TS: not retried at 1900ms, retried by 2100ms. Wall clock: waited at
		// least 1.9s, and well before the 4s second backoff.
		if err != nil || result != "success" || calls != 2 {
			t.Fatalf("err=%v result=%q calls=%d", err, result, calls)
		}
		if elapsed < 1900*time.Millisecond || elapsed > 4*time.Second {
			t.Errorf("retry happened after %v, want about 2s", elapsed)
		}
	})
	// TS: packages/ai/src/util/retry-with-exponential-backoff.test.ts :: retryWithExponentialBackoffRespectingRetryHeaders > with Gateway errors > should retry on GatewayRateLimitError
	t.Run("should retry on GatewayRateLimitError", func(t *testing.T) {
		t.Parallel()
		calls, elapsed, result, err := tsPC15DoOnce(t, gatewayerrors.NewGatewayRateLimitError("Rate limit exceeded", 0, nil, ""))
		if err != nil || result != "success" || calls != 2 {
			t.Fatalf("err=%v result=%q calls=%d", err, result, calls)
		}
		if elapsed < 1900*time.Millisecond || elapsed > 4*time.Second {
			t.Errorf("retry happened after %v, want about 2s", elapsed)
		}
	})
	// TS: packages/ai/src/util/retry-with-exponential-backoff.test.ts :: retryWithExponentialBackoffRespectingRetryHeaders > with Gateway errors > should not retry on non-retryable GatewayAuthenticationError
	t.Run("should not retry on non-retryable GatewayAuthenticationError", func(t *testing.T) {
		var calls int32
		err := Do(context.Background(), tsPC15Cfg(), func(ctx context.Context) error {
			atomic.AddInt32(&calls, 1)
			return gatewayerrors.NewGatewayAuthenticationError("Invalid API key", 0, nil, "")
		})
		if err == nil {
			t.Fatalf("want the authentication error, got %v", err)
		}
		if got := err.Error(); !strings.Contains(got, "Invalid API key") {
			t.Errorf("error %q does not mention Invalid API key", got)
		}
		if calls != 1 {
			t.Errorf("calls = %d, want 1", calls)
		}
	})
	// TS: packages/ai/src/util/retry-with-exponential-backoff.test.ts :: retryWithExponentialBackoffRespectingRetryHeaders > with Gateway errors > should use retry-after headers from APICallError cause
	t.Run("should use retry-after headers from APICallError cause", func(t *testing.T) {
		cause := tsPC15API(503, map[string]string{"retry-after-ms": strconv.Itoa(3000)})
		err := gatewayerrors.NewGatewayInternalServerError("Internal server error", 503, cause, "")
		if got := calculateDelay(1, tsPC15Cfg(), err); got != 3*time.Second {
			t.Errorf("first retry delay = %v, want 3s (the cause's retry-after-ms)", got)
		}
	})
}
