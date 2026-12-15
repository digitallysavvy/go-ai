package retry

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
)

// The retry classification reads the model error, which can come from caller
// code and have a cyclic Unwrap chain, so it uses the bounded errwalk instead
// of errors.Is / errors.As. The legacy functions below are the previous
// implementation (unbounded errors package), kept only as the oracle: for every
// acyclic chain within errwalk.TypedDepth levels the two must agree on every
// decision (abort or not, retryable or not, which headers are read, range
// error or not). Beyond the bound they deliberately differ: the new walk does
// not read below level 64 (TestRetryErrwalkBeyondTheBound).

func legacyIsAbort(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func legacyIsRetryable(err error) bool {
	if err == nil {
		return false
	}
	if legacyIsAbort(err) {
		return false
	}
	var gatewayErr gatewayerrors.GatewayError
	if errors.As(err, &gatewayErr) {
		return gatewayErr.IsRetryable()
	}
	var providerErr *providererrors.ProviderError
	if errors.As(err, &providerErr) {
		return providerErr.IsRetryable()
	}
	var retryable interface{ IsRetryable() bool }
	if errors.As(err, &retryable) {
		return retryable.IsRetryable()
	}
	var httpErr providererrors.HTTPStatusDetails
	if errors.As(err, &httpErr) {
		code, _, _ := httpErr.HTTPStatusDetails()
		if code != 0 {
			return code == 408 || code == 409 || code == 429 || code >= 500
		}
	}
	return false
}

func legacyRetryHeaderMs(err error, fallback map[string]string, now time.Time) (float64, bool) {
	headers := fallback
	var providerErr *providererrors.ProviderError
	if errors.As(err, &providerErr) && providerErr.ResponseHeaders != nil {
		headers = providerErr.ResponseHeaders
	}
	return retryHeaderMs(errors.New("plain"), headers, 2000, now)
}

type selfRetryable struct{ v bool }

func (e selfRetryable) Error() string     { return "self " + strconv.FormatBool(e.v) }
func (e selfRetryable) IsRetryable() bool { return e.v }

type httpOnly struct{ code int }

func (e httpOnly) Error() string { return "http " + strconv.Itoa(e.code) }
func (e httpOnly) HTTPStatusDetails() (int, map[string]string, []byte) {
	return e.code, nil, nil
}

type customWrap struct{ err error }

func (e customWrap) Error() string { return "custom: " + e.err.Error() }
func (e customWrap) Unwrap() error { return e.err }

func diffLeaves() map[string]error {
	prov := func(status int, headers map[string]string) *providererrors.ProviderError {
		e := providererrors.NewProviderError("p", status, "", "m", nil)
		e.ResponseHeaders = headers
		return e
	}
	return map[string]error{
		"plain":            errors.New("plain"),
		"canceled":         context.Canceled,
		"deadline":         context.DeadlineExceeded,
		"gateway-retry":    gatewayerrors.NewGatewayInternalServerError("g", 500, nil, ""),
		"gateway-noretry":  gatewayerrors.NewGatewayAuthenticationError("g", 401, nil, ""),
		"provider-503":     prov(503, map[string]string{"retry-after-ms": "1500"}),
		"provider-400":     prov(400, nil),
		"provider-429-hdr": prov(429, map[string]string{"retry-after": "3"}),
		"self-true":        selfRetryable{true},
		"self-false":       selfRetryable{false},
		"http-429":         httpOnly{429},
		"http-404":         httpOnly{404},
		"http-0":           httpOnly{0},
	}
}

var diffWraps = map[string]func(error) error{
	"w":      func(e error) error { return fmt.Errorf("w: %w", e) },
	"custom": func(e error) error { return customWrap{e} },
	"join":   func(e error) error { return errors.Join(errors.New("sibling"), e) },
	"join2":  func(e error) error { return errors.Join(e, selfRetryable{true}) },
}

// diffChains generates acyclic chains: every leaf under every sequence of up to
// 3 wrappers (of the 4 kinds), the same leaf pairs side by side in a joined
// error (order matters: errors.As takes the first match depth first), and each
// leaf under n plain wrappers for n up to errwalk.TypedDepth-1.
func diffChains() map[string]error {
	out := map[string]error{}
	leaves := diffLeaves()
	wrapNames := []string{"w", "custom", "join", "join2"}
	var seqs [][]string
	seqs = append(seqs, nil)
	for _, a := range wrapNames {
		seqs = append(seqs, []string{a})
		for _, b := range wrapNames {
			seqs = append(seqs, []string{a, b})
			for _, c := range wrapNames {
				seqs = append(seqs, []string{a, b, c})
			}
		}
	}
	for ln, leaf := range leaves {
		for _, seq := range seqs {
			e := leaf
			name := ln
			for _, w := range seq {
				e = diffWraps[w](e)
				name += "/" + w
			}
			out[name] = e
		}
		for n := 1; n < errwalk.TypedDepth; n += 7 {
			e := leaf
			for i := 0; i < n; i++ {
				e = diffWraps["w"](e)
			}
			out[fmt.Sprintf("%s/deep%d", ln, n)] = e
		}
		for ln2, leaf2 := range leaves {
			out[ln+"+"+ln2] = errors.Join(leaf, leaf2)
			out[ln+"+nested+"+ln2] = errors.Join(diffWraps["w"](leaf), diffWraps["custom"](leaf2))
		}
	}
	return out
}

func TestRetryErrwalkMatchesErrorsOnAcyclicChains(t *testing.T) {
	chains := diffChains()
	if len(chains) < 1000 {
		t.Fatalf("only %d chains generated", len(chains))
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	fallback := map[string]string{"retry-after-ms": "777"}
	for name, err := range chains {
		if got, want := IsRetryable(err), legacyIsRetryable(err); got != want {
			t.Errorf("%s: IsRetryable = %v, errors package says %v", name, got, want)
		}
		wantAbort := legacyIsAbort(err)
		gotAbort := errwalk.Is(err, context.Canceled) || errwalk.Is(err, context.DeadlineExceeded)
		if gotAbort != wantAbort {
			t.Errorf("%s: abort decision = %v, errors package says %v", name, gotAbort, wantAbort)
		}
		gotMs, gotOK := retryHeaderMs(err, fallback, 2000, now)
		wantMs, wantOK := legacyRetryHeaderMs(err, fallback, now)
		if gotMs != wantMs || gotOK != wantOK {
			t.Errorf("%s: retryHeaderMs = (%v,%v), errors package says (%v,%v)", name, gotMs, gotOK, wantMs, wantOK)
		}
	}
}

// Do with a context cancelled during the call: the abort decision is made by the same
// walk, so the call returns the error as is exactly when errors.Is said so.
func TestRetryDoAbortDecisionMatchesErrors(t *testing.T) {
	for name, err := range diffChains() {
		ctx, cancel := context.WithCancel(context.Background())
		got := Do(ctx, Config{MaxRetries: 1, InitialDelay: time.Nanosecond, MaxDelay: time.Nanosecond, Multiplier: 1, ShouldRetry: func(error) bool { return true }}, func(context.Context) error {
			cancel() // the context is cancelled during the call
			return err
		})
		// An abort is returned as is; any other error is retried, and the loop
		// then sees the cancelled context before the next attempt.
		asIs := fmt.Sprint(got) == fmt.Sprint(err)
		if wantAbort := legacyIsAbort(err); wantAbort && !asIs || !wantAbort && got != context.Canceled {
			t.Errorf("%s: returned %v, errors.Is abort = %v", name, got, wantAbort)
		}
	}
}

// Deliberate difference: errors.Is / errors.As read a chain of any depth (and
// never end on a cycle); the new walk reads errwalk.TypedDepth levels. Below
// that, a cause is not seen, so the call falls back to "not retryable" / "not
// an abort" / no headers instead of hanging.
func TestRetryErrwalkBeyondTheBound(t *testing.T) {
	deep := func(leaf error, levels int) error {
		e := leaf
		for i := 0; i < levels; i++ {
			e = fmt.Errorf("w: %w", e)
		}
		return e
	}
	retryable := providererrors.NewProviderError("p", 503, "", "m", nil)
	// leaf at level 62 (inside: 64 levels are read) is seen, at 100 it is not.
	if !IsRetryable(deep(retryable, errwalk.TypedDepth-2)) {
		t.Error("retryable error 62 levels down must be seen")
	}
	if !legacyIsRetryable(deep(retryable, 100)) {
		t.Fatal("oracle: the errors package sees 100 levels down")
	}
	if IsRetryable(deep(retryable, 100)) {
		t.Error("retryable error 100 levels down must not be seen (bound)")
	}
}

// A cyclic error from caller code ends in every decision of this package.
func TestRetryCyclicErrorsEnd(t *testing.T) {
	self := &cyclicErr{}
	self.next = self
	a, b := &cyclicErr{}, &cyclicErr{}
	a.next, b.next = b, a
	for name, err := range map[string]error{"self": self, "two": a, "joined": &joinCycle{}} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = IsRetryable(err)
			_, _ = retryHeaderMs(err, nil, 2000, time.Now())
			ctx, cancel := context.WithCancel(context.Background())
			_ = Do(ctx, Config{MaxRetries: 2, InitialDelay: time.Nanosecond, MaxDelay: time.Nanosecond, Multiplier: 1, ShouldRetry: IsRetryable}, func(context.Context) error { cancel(); return err })
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: a cyclic error did not end", name)
		}
	}
}

type cyclicErr struct{ next error }

func (e *cyclicErr) Error() string { return "cyclic" }
func (e *cyclicErr) Unwrap() error { return e.next }

type joinCycle struct{}

func (e *joinCycle) Error() string   { return "join cycle" }
func (e *joinCycle) Unwrap() []error { return []error{e, e} }
