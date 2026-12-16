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
	"sync/atomic"
	"testing"
	"time"
)

const cycUnwrapCutoff = 1_000_000

type cycShared struct{ unwraps atomic.Int64 }

func (s *cycShared) step() bool { return s.unwraps.Add(1) <= cycUnwrapCutoff }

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
				if n := shared.unwraps.Load(); n > cycUnwrapCutoff {
					t.Errorf("%s: a %s transport error was walked more than %d times (an unbounded errors.Is/As/Unwrap walk)", dir, shape.name, cycUnwrapCutoff)
				}
			}
		})
	}
}
