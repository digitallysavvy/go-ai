package providers_test

// Every provider of the registry that takes an HTTPClient must return from
// every model call when the caller's RoundTripper returns an error whose
// Unwrap chain is cyclic: errors.Is, errors.As and hand-written Unwrap loops
// have no bound, so such an error never ends in them. The test builds each
// provider through its New function (the generator of
// redirect_credentials_test.go), calls every model kind and method, and counts
// the Unwrap calls on the planted error: a walk that reads the error more than
// cycUnwrapCutoff times was unbounded (the cycle is cut at that point so the
// test itself ends; a watchdog covers any other hang).

import (
	"context"
	"net/http"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const cycUnwrapCutoff = 1_000_000

// cycCoreOffenders are the functions outside pkg/providers and
// pkg/providerutils (pkg/provider/errors, owned by core) that still read an
// error chain without a bound. A call that reaches one is not a failure of
// this area; the entry goes when core moves the function to errwalk (change
// request in the v060-providers-2 report), and a stale entry fails the test.
var cycCoreOffenders = map[string]bool{
	"github.com/digitallysavvy/go-ai/pkg/provider/errors.IsLoadAPIKeyError": true,
	"github.com/digitallysavvy/go-ai/pkg/provider/errors.newProviderError":  true,
	"github.com/digitallysavvy/go-ai/pkg/provider/errors.IsProviderError":   true,
}

// cycShared counts the Unwrap calls of one planted error. When a walk passes
// cycUnwrapCutoff the walker is recorded (its first SDK frame) and the count
// starts again, so the next unbounded walker is found too; the cycle is cut
// only for the walk that reached the cutoff.
type cycShared struct {
	unwraps atomic.Int64
	mu      sync.Mutex
	sites   map[string]bool
}

func (s *cycShared) step() bool {
	n := s.unwraps.Add(1)
	if n < cycUnwrapCutoff {
		return true
	}
	if n == cycUnwrapCutoff {
		pcs := make([]uintptr, 32)
		frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
		site := "unknown"
		for {
			f, more := frames.Next()
			fn := f.Function
			if strings.HasPrefix(fn, "github.com/digitallysavvy/go-ai/") && !strings.Contains(fn, "providers_test.") {
				site = fn
				break
			}
			if !more {
				break
			}
		}
		s.mu.Lock()
		if s.sites == nil {
			s.sites = map[string]bool{}
		}
		s.sites[site] = true
		s.mu.Unlock()
		s.unwraps.Store(0)
	}
	return false
}

// cycSelf is an error whose Unwrap returns itself.
type cycSelf struct{ s *cycShared }

func (e *cycSelf) Error() string { return "self-wrapping transport error" }
func (e *cycSelf) Unwrap() error {
	if e.s.step() {
		return e
	}
	return nil
}

// cycNode is one of two errors that wrap each other.
type cycNode struct {
	s    *cycShared
	name string
	next *cycNode
}

func (e *cycNode) Error() string { return "cyclic transport error " + e.name }
func (e *cycNode) Unwrap() error {
	if e.s.step() {
		return e.next
	}
	return nil
}

type cycTransport struct{ err error }

func (c cycTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, c.err }

func TestEveryProviderReturnsOnCyclicTransportErrors(t *testing.T) {
	shapes := []struct {
		name string
		mk   func(s *cycShared) error
	}{
		{"self-wrapping", func(s *cycShared) error { return &cycSelf{s} }},
		{"two-node cycle", func(s *cycShared) error {
			a, b := &cycNode{s: s, name: "a"}, &cycNode{s: s, name: "b"}
			a.next, b.next = b, a
			return a
		}},
	}
	hdr := map[string]string{"X-Conf-Proxy-Token": confSecret() + "-header"}
	coreSeen := map[string]bool{}
	defer func() {
		for site := range cycCoreOffenders {
			if !coreSeen[site] && !t.Failed() {
				t.Errorf("stale core offender %q: no provider call reaches it any more; remove the entry", site)
			}
		}
	}()
	for _, dir := range confRegistryDirs(t) {
		fn := confProviderCtors[dir]
		if fn == nil || !configHasHTTPClient(fn) {
			continue
		}
		dir := dir
		t.Run(dir, func(t *testing.T) {
			for _, shape := range shapes {
				shared := &cycShared{}
				planted := shape.mk(shared)
				done := make(chan struct{})
				calls := 0
				go func() {
					defer close(done)
					for _, kind := range confKinds {
						for _, method := range confMethods(kind) {
							p, err := confBuildWith(dir, "https://"+redirOrigin, hdr, func(cfg reflect.Value) {
								if f := cfg.FieldByName("HTTPClient"); f.IsValid() && f.CanSet() {
									f.Set(reflect.ValueOf(&http.Client{Transport: cycTransport{planted}}))
								}
							})
							if err != nil {
								return
							}
							prev, had := confModelIDs[dir]
							if ids := fetchOptionModelIDs[dir]; ids != nil {
								confModelIDs[dir] = ids
							}
							model := confModel(p, dir, kind)
							if had {
								confModelIDs[dir] = prev
							} else {
								delete(confModelIDs, dir)
							}
							if model == nil {
								continue
							}
							ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
							_, _ = fetchOptionCall(ctx, dir, model, kind, method)
							cancel()
							calls++
						}
					}
				}()
				select {
				case <-done:
				case <-time.After(60 * time.Second):
					t.Errorf("%s: a call did not return within 60s on a %s transport error (hang)", dir, shape.name)
					continue
				}
				if calls == 0 {
					continue
				}
				shared.mu.Lock()
				for site := range shared.sites {
					if cycCoreOffenders[site] {
						coreSeen[site] = true
						continue
					}
					t.Errorf("%s: %s reads a %s transport error without a bound (more than %d Unwrap calls in one walk)", dir, site, shape.name, cycUnwrapCutoff)
				}
				shared.mu.Unlock()
			}
		})
	}
}
