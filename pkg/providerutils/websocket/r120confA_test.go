package websocket

import (
	"context"
	"errors"
	"io"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

// confA: a cleanup registered while the cleanups run (from a cleanup) or after
// the run ended is not silently dropped: it runs once.
func TestR120confAAtEndRegisteredByACleanupAndAfterTheEnd(t *testing.T) {
	s := NewSession[int](context.Background())
	var nested, late atomic.Int32
	s.Go("run", func() {
		s.AtEnd(func(error) { s.AtEnd(func(error) { nested.Add(1) }) })
	})
	for {
		if _, err := s.Next(); err != nil {
			break
		}
	}
	if nested.Load() != 1 {
		t.Fatalf("a cleanup registered by a cleanup ran %d times, want 1", nested.Load())
	}
	s.AtEnd(func(error) { late.Add(1) })
	if late.Load() != 1 {
		t.Fatalf("a cleanup registered after the end ran %d times, want 1", late.Load())
	}
}

// confA generated matrix: number of cleanups x position of the faulting one x
// fault kind x outcome of the run x re-entry of the faulting / first cleanup x
// consumer timing. Every cleanup runs exactly once, last registered first,
// whatever an earlier one did; Next ends (never a clean end after a fault);
// the run's own fault stays the stream's error.
func TestR120confAAtEndMatrix(t *testing.T) {
	kinds := []struct {
		name string
		fire func()
	}{
		{"none", func() {}},
		{"panic-string", func() { panic("c") }},
		{"panic-nil", func() { panic(nil) }}, //nolint:govet
		{"goexit", func() { runtime.Goexit() }},
	}
	for _, pv := range panicvals.All() {
		v := pv.V
		kinds = append(kinds, struct {
			name string
			fire func()
		}{"panic-" + pv.Name, func() { panic(v) }})
	}
	outcomes := []string{"normal", "panic", "goexit"}
	reentries := []string{"none", "Close", "CancelContext", "AtEnd", "Go"}
	cells := 0
	for n := 1; n <= 4; n++ {
		for pos := 0; pos < n; pos++ {
			for _, k := range kinds {
				for _, oc := range outcomes {
					for _, re := range reentries {
						for _, late := range []bool{false, true} {
							cells++
							name := "n" + string(rune('0'+n)) + "/pos" + string(rune('0'+pos)) + "/" + k.name + "/" + oc + "/" + re
							if late {
								name += "/late"
							}
							n, pos, k, oc, re, late := n, pos, k, oc, re, late
							t.Run(name, func(t *testing.T) {
								t.Parallel()
								s := NewSession[int](context.Background())
								var mu sync.Mutex
								var order []int
								var nestedRan atomic.Int32
								allRan := make(chan struct{})
								s.Go("run", func() {
									for i := 0; i < n; i++ {
										i := i
										s.AtEnd(func(error) {
											mu.Lock()
											order = append(order, i)
											mu.Unlock()
											if i == 0 {
												close(allRan)
											}
											if i == pos {
												switch re {
												case "Close":
													_ = s.Close()
												case "CancelContext":
													s.CancelContext()
												case "AtEnd":
													s.AtEnd(func(error) { nestedRan.Add(1) })
												case "Go":
													s.Go("nested", func() {})
												}
												k.fire()
											}
										})
									}
									switch oc {
									case "panic":
										panic("run fault")
									case "goexit":
										runtime.Goexit()
									}
								})
								res := make(chan error, 1)
								read := func() {
									for {
										if _, err := s.Next(); err != nil {
											res <- err
											return
										}
									}
								}
								if late {
									// wait until every cleanup ran, then read
									for {
										mu.Lock()
										c := len(order)
										mu.Unlock()
										if c == n {
											break
										}
										runtime.Gosched()
									}
								}
								go read()
								var err error
								select {
								case err = <-res:
								case <-time.After(60 * time.Second): // failure net only
									t.Fatal("HANG: Next never ended")
								}
								select {
								case <-allRan: // the last cleanup to run is index 0
								case <-time.After(60 * time.Second): // failure net only
									t.Fatal("HANG: the cleanups did not all run")
								}
								mu.Lock()
								defer mu.Unlock()
								if len(order) != n {
									t.Fatalf("cleanups ran %d times, want %d", len(order), n)
								}
								for i, got := range order {
									if got != n-1-i {
										t.Fatalf("order %v, want last registered first", order)
									}
								}
								if re == "AtEnd" && nestedRan.Load() != 1 {
									t.Fatalf("nested cleanup ran %d times", nestedRan.Load())
								}
								faulted := oc != "normal" || k.name != "none"
								if re == "Close" {
									return // the consumer's own Close: a clean EOF is the contract
								}
								if faulted && errors.Is(err, io.EOF) {
									t.Fatalf("a fault (%s, run %s) and the reader saw a clean end", k.name, oc)
								}
							})
						}
					}
				}
			}
		}
	}
	t.Logf("cells: %d", cells)
}
