package policy

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// DefaultMaxLateEvaluations bounds the evaluations of one client that are still
// running after their deadline. A PolicyClient must honour its context; one
// that does not leaves a goroutine per timed-out call. Past the bound a new
// call fails closed at once (no new goroutine) until the late ones return.
// OPAPolicyOptions.MaxLateEvaluations and CapabilityMiddlewareOptions
// .MaxLateEvaluations set it per client (zero: this value, negative: no bound).
const DefaultMaxLateEvaluations = 64

// lateExpiryFactor and minLateExpiry set when a late evaluation stops
// counting against the limit: after lateExpiryFactor times the call's timeout
// (at least minLateExpiry). Without the expiry a client that ignores its
// context and never returns would, after MaxLateEvaluations hung calls, make
// the policy object deny every later call for the life of the process, even
// once the policy server is healthy again. An expired evaluation's goroutine
// is abandoned, not stopped (Go cannot stop it): while the client stays hung
// the leak is bounded to at most MaxLateEvaluations goroutines per expiry
// window (20 x the timeout, 3 min with the default 10 s timeout; a 1 min
// floor). Each individual timed-out call is still denied.
const (
	lateExpiryFactor = 20
	minLateExpiry    = time.Minute
)

// policyCaller is the ONE place the SDK calls a PolicyClient (a test lints
// that no other function does). One caller serves one client, so its limiter
// is per client. Its call method:
//
//  1. snapshots the input (an input that cannot be copied, or whose JSON
//     would expand past the shared-container budget, is an error);
//  2. applies the deadline (the caller's context plus the timeout);
//  3. runs the client on a goroutine that owns only the snapshot and its own
//     answer slot, and returns at the deadline: nothing the late goroutine
//     does afterwards is visible to the caller;
//  4. turns a client panic, a transport error, a timeout, a cancel, no result
//     and a refused call into an error.
//
// Every caller maps an error to a denial (enforce) or to a recorded,
// non-blocking denial (Shadow's audit mode): there is no path from an error to
// "approved" or "not applicable". The caller normalises the answer it gets.
type policyCaller struct {
	client  PolicyClient
	path    string
	timeout time.Duration
	maxLate int64
	now     func() time.Time // injectable clock (tests)

	mu       sync.Mutex
	late     map[uint64]time.Time // evaluations running after their deadline, by the time they were abandoned
	nextLate uint64
}

// lateExpiry is how long a late evaluation counts against the limit.
func (c *policyCaller) lateExpiry() time.Duration {
	t := c.timeout
	if t == 0 {
		t = DefaultPolicyTimeout
	}
	if t < 0 {
		t = DefaultPolicyTimeout
	}
	if e := lateExpiryFactor * t; e > minLateExpiry {
		return e
	}
	return minLateExpiry
}

// lateCount is the number of late evaluations that still count; expired ones
// are dropped.
func (c *policyCaller) lateCount() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	cutoff := c.now().Add(-c.lateExpiry())
	for id, at := range c.late {
		if !at.After(cutoff) {
			delete(c.late, id)
		}
	}
	return int64(len(c.late))
}

func (c *policyCaller) abandon() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextLate++
	c.late[c.nextLate] = c.now()
	return c.nextLate
}

func (c *policyCaller) release(id uint64) {
	c.mu.Lock()
	delete(c.late, id)
	c.mu.Unlock()
}

func newPolicyCaller(client PolicyClient, path string, timeout time.Duration, maxLate int) *policyCaller {
	if maxLate == 0 {
		maxLate = DefaultMaxLateEvaluations
	}
	return &policyCaller{client: client, path: path, timeout: timeout, maxLate: int64(maxLate), now: time.Now, late: map[uint64]time.Time{}}
}

var errNoPolicyResult = errors.New("policy returned no result")

type policyAnswer struct {
	result any
	err    error
}

const (
	callRunning int32 = iota
	callDone
	callAbandoned
)

func (c *policyCaller) call(ctx context.Context, input any) (any, error) {
	if c.client == nil {
		return nil, errors.New("policy client is nil")
	}
	// The size check runs first: it is linear in the distinct containers, the
	// copy below must not be the first walk of a value that expands past it.
	if cycleguard.JSONExceeds(input, cycleguard.WorkLimit) {
		return nil, errors.New("policy input is too large once its shared values are expanded")
	}
	// The client may outlive this call and the caller goes on writing what the
	// input holds (the tool arguments, the provider options): it gets a copy.
	input, err := snapshotPolicyInput(input)
	if err != nil {
		return nil, err
	}
	if c.maxLate > 0 {
		if n := c.lateCount(); n >= c.maxLate {
			return nil, fmt.Errorf("policy client has %d evaluations still running past their deadline; refusing another", n)
		}
	}
	timeout := c.timeout
	if timeout == 0 {
		timeout = DefaultPolicyTimeout
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	var state atomic.Int32
	var slot atomic.Uint64 // the late slot of this call, set when it is abandoned
	done := make(chan policyAnswer, 1)
	var answer policyAnswer // written by the evaluation goroutine only
	guard.Go("policy evaluation", func() {
		answer.result, answer.err = c.client.Evaluate(ctx, c.path, input)
	}, func(f *guard.Fault) {
		if f != nil {
			answer = policyAnswer{err: f}
		}
		if state.CompareAndSwap(callRunning, callDone) {
			done <- answer
		} else {
			// abandoned: nobody reads the answer; free the slot (no-op if it expired).
			// The slot is set before the state is, so it is visible here.
			c.release(slot.Load())
		}
	})
	var a policyAnswer
	select {
	case a = <-done:
	case <-ctx.Done():
		id := c.abandon()
		slot.Store(id)
		if state.CompareAndSwap(callRunning, callAbandoned) {
			return nil, context.Cause(ctx)
		}
		c.release(id) // finished at the deadline
		a = <-done
	}
	if err := context.Cause(ctx); err != nil {
		// An answer that is only seen once the deadline (or a cancel) has
		// passed is a late answer, whichever of the two the select above
		// saw first: a client that returns at its deadline would otherwise be
		// approved or denied by a coin flip. Late is a denial.
		return nil, err
	}
	if a.err != nil {
		return nil, a.err
	}
	if a.result == nil {
		return nil, fmt.Errorf("%w for %s", errNoPolicyResult, strconv.Quote(c.path))
	}
	return a.result, nil
}
