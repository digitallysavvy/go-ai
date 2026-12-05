package registrylint

import (
	"path/filepath"
	"strings"
	"testing"
)

// Round 120: the typed caller-sweep scan recognises only the guard package,
// with the Rooting rule. The planted file is a virtual overlay (go list
// -overlay): nothing is written into the tree.
func TestR120mprovCallerSweepRootingAndWrappers(t *testing.T) {
	const src = `package providerutils

import (
	"context"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

type plantIface interface{ Poll() }
type plantEmbed struct{ plantIface }

type plantC struct {
	cb func()
	t  *time.Timer
}

// not routed: each reaches a caller function on a goroutine that no guard roots.
func plantCallUnderBareGo(cb func())     { go func() { _ = guard.Call("x", cb) }() }
func plantCallUnderTimer(cb func())      { time.AfterFunc(time.Second, func() { _ = guard.Call("x", cb) }) }
func plantEmbedded(e *plantEmbed)        { go func() { e.Poll() }() }
func plantEmbeddedDirect(e *plantEmbed)  { go e.Poll() }
func plantCallResult(mk func() func())   { go mk()() }
func plantTimerField(p *plantC)          { time.AfterFunc(time.Second, p.cb) }
func plantParam(cb func(), d chan int)   { go func() { cb(); close(d) }() }
func plantLookalike(what string, body func(), done func(*guard.Fault)) { go func() { body(); done(nil) }() }
func plantLookalikeUse(cb func())        { plantLookalike("x", cb, func(*guard.Fault) {}) }

// a function that takes a body and does not hand it to guard.Go is not a guard
func plantFakeGo(what string, body func()) { go body() }
func plantFakeGoUse(cb func())             { plantFakeGo("x", cb) }

// routed: none of these may be reported.
func okGo(cb func(), d chan int)                      { guard.Go("x", cb, func(*guard.Fault) { close(d) }) }
func okGoDone(cb func(), onErr func(error))           { guard.Go("x", func() {}, func(f *guard.Fault) { onErr(f) }) }
func okGoCall(cb func(), d chan int)                  { guard.Go("x", func() { _ = guard.Call("y", cb) }, func(*guard.Fault) { close(d) }) }
func okIsolated(ctx context.Context, cb func())       { go func() { _ = guard.CallIsolated(ctx, "x", cb, nil) }() }
func okWorker(w *guard.Worker, cb func())             { go func() { _ = w.Do(cb) }() }
func okPass(what string, body func())                 { guard.Go(what, body, func(*guard.Fault) {}) }
func okPassUse(cb func())                             { okPass("x", func() { cb() }) }
`
	root := rlRepo(t).root
	file := filepath.Join(root, "pkg", "providerutils", "zz_r120plant.go")
	hits, err := r118csScanOverlay(root, map[string]string{file: src})
	if err != nil {
		t.Fatal(err)
	}
	reported := map[string]bool{}
	for _, h := range hits {
		if strings.HasSuffix(h.File, "zz_r120plant.go") && !h.Guarded {
			reported[h.Func] = true
		}
	}
	for _, f := range []string{"plantCallUnderBareGo.lit", "plantCallUnderTimer.lit", "plantEmbedded.lit", "plantEmbeddedDirect", "plantCallResult",
		"plantTimerField", "plantParam.lit", "plantLookalike.lit", "plantFakeGo"} {
		if !reported[f] {
			t.Errorf("planted shape %s is not reported", f)
		}
	}
	for f := range reported {
		if strings.HasPrefix(f, "ok") {
			t.Errorf("guarded shape %s is reported", f)
		}
	}
	for _, h := range hits {
		if strings.HasSuffix(h.File, "zz_r120plant.go") && strings.HasPrefix(h.Func, "ok") && (!h.Guarded || !h.Panic) {
			t.Errorf("guarded shape %s: hit %s is not marked guarded", h.Func, h.Key)
		}
	}
}
