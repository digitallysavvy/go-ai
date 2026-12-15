// Package reach holds the callerreach fixtures: every start marked "want"
// reaches caller code; the others must not be reported.
package reach

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"sync"
	"time"

	"example.com/ext/cb"
	"example.com/ext/wrap"
	"example.com/fx/pkg/api"
	"example.com/fx/pkg/internal/guard"
)

// 1. a direct call of a caller func.
func Direct(o api.Options) {
	go o.Hook() // want callerreach "calls func value o.Hook"
}

// 2. through a helper, two levels down.
func TwoLevels(o api.Options) {
	go func() { step1(o) }() // want callerreach "calls func value f, a caller function \\[origin: pkg/api.Options.OnChunk"
}

func step1(o api.Options)  { step2(o.OnChunk) }
func step2(f func(string)) { f("x") }

// 3. a method value.
func MethodValue(o api.Options) {
	f := o.Closer.Close
	go f() // want callerreach "caller"
}

// 4. a helper that starts the goroutine for a func it is handed.
func Spawn(o api.Options) { spawn(o.Hook) }

func spawn(fn func()) {
	go fn() // want callerreach "a caller function"
}

// 5. a deferred call inside the goroutine.
func Deferred(o api.Options) {
	go func() { // want callerreach "o.Closer.Close"
		defer o.Closer.Close()
	}()
}

// 6. an interface-typed field set from an option.
type session struct{ w io.Writer }

func NewSession(o api.Options) *session { return &session{w: o.Writer} }

func (s *session) Start() {
	go func() { _, _ = s.w.Write(nil) }() // want callerreach "s.w.Write"
}

// 7. a generic wrapper.
type Gen[T io.Closer] struct{ v T }

func Generic(c io.Closer) {
	g := Gen[io.Closer]{v: c}
	go func() { _ = g.v.Close() }() // want callerreach "g.v.Close"
}

// 8. time.AfterFunc through a func variable.
func AfterVar(o api.Options) {
	af := time.AfterFunc
	af(time.Second, func() { o.Hook() }) // want callerreach "o.Hook"
}

// 9. WaitGroup.Go.
func WGGo(o api.Options) {
	var wg sync.WaitGroup
	wg.Go(func() { o.Hook() }) // want callerreach "o.Hook"
	wg.Wait()
}

// 10. sync.OnceFunc, then go.
func Once(o api.Options) {
	f := sync.OnceFunc(func() { o.Hook() })
	go f() // want callerreach "o.Hook"
}

// 11. runtime.AddCleanup.
type res struct{}

func Cleanup(o api.Options) {
	r := &res{}
	runtime.AddCleanup(r, func(c io.Closer) { _ = c.Close() }, o.Closer) // want callerreach "c.Close"
}

// 12. context.AfterFunc closing a caller closer.
func CtxAfter(ctx context.Context, o api.Options) {
	context.AfterFunc(ctx, func() { _ = o.Closer.Close() }) // want callerreach "o.Closer.Close"
}

// 13. a non-module type wrapping a caller value (the RED-1 shape).
func Wrapped(o api.Options) {
	c := wrap.New(o.RWC)
	go func() { _ = c.Close() }() // want callerreach "wrap.Conn.Close"
}

// 14. fmt printing a caller Stringer.
func Printed(o api.Options) {
	go func() { _ = fmt.Sprint(o.Name) }() // want callerreach "fmt.Sprint"
}

// 15. a third-party callback (fixture callback package).
func Registered(o api.Options) {
	cb.Register("x", func() { o.Hook() }) // want callerreach "o.Hook"
}

// 16. a handler net/http serves.
func Serve(o api.Options) {
	http.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { o.Hook() })) // want callerreach "o.Hook"
}

// ---- negatives -------------------------------------------------------

// a. guarded.
func Guarded(o api.Options) {
	guard.Go("hook", o.Hook, func(*guard.Fault) {})
}

// b. SDK-only goroutine.
func Internal() {
	ch := make(chan int)
	go func() { ch <- 1 }()
	<-ch
}

// c. a func field the SDK sets only to its own literal.
type pump struct{ next func() int }

func NewPump() *pump { return &pump{next: func() int { return 1 }} }

func (p *pump) Run() { go func() { _ = p.next() }() }

// d. context: run is called with a caller func elsewhere (synchronously)
// and with an SDK literal on the goroutine.
func Sync(o api.Options) { run(o.Hook) }

func OnGoroutine() { go func() { run(func() {}) }() }

func run(f func()) { f() }

// e. allocation sites: the goroutine uses the SDK default config.
func defaultConfig() api.Config { return api.Config{Transport: func() string { return "sdk" }} }

func Download(c api.Config) string { return c.Transport() } // caller config: synchronous

func Background() {
	cfg := defaultConfig()
	go func() { _ = useConfig(cfg) }()
}

func useConfig(c api.Config) string { return c.Transport() }

// f. accepted by a row (tables/callerreach.tsv).
func Accepted(o api.Options) {
	go o.Hook()
}
