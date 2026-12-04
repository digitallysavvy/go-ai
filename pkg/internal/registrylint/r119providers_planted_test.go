package registrylint

import (
	"path/filepath"
	"strings"
	"testing"
)

// Round 119: the typed caller-sweep scan reports every planted unguarded
// shape. Each shape runs a caller's code on an SDK goroutine; the scan must
// name it. The planted file is a virtual overlay (go list -overlay), so
// nothing is written into the tree.
func TestR119providersCallerSweepReportsPlantedShapes(t *testing.T) {
	const src = `package providerutils

import "time"

type plantIface interface{ Poll() }
type plantEmbed struct{ plantIface }
type plantEmbedPtr struct{ *plantEmbed }

type plantC struct {
	cb func()
	t  *time.Timer
}

func (p *plantC) fire() { p.cb() }

func plantParam(cb func(), done chan struct{}) { go func() { cb(); close(done) }() }
func plantEmbedded(e *plantEmbed)              { go func() { e.Poll() }() }
func plantEmbeddedTwice(e plantEmbedPtr)       { go func() { e.Poll() }() }
func plantEmbeddedDirect(e *plantEmbed)        { go e.Poll() }
func plantTimerMethod(p *plantC)               { p.t = time.AfterFunc(time.Second, p.fire) }
func plantTimerField(p *plantC)                { time.AfterFunc(time.Second, p.cb) }
func plantTimerLit(p *plantC)                  { time.AfterFunc(time.Second, func() { p.cb() }) }
func plantLocalAlias(cb func())                { f := cb; go f() }
func plantFieldGo(p *plantC)                   { go p.cb() }
func plantCallResult(mk func() func())         { go mk()() }
func plantGroup(g interface{ Go(func()) }, cb func()) { g.Go(func() { cb() }) }
`
	root := rlRepo(t).root
	file := filepath.Join(root, "pkg", "providerutils", "zz_r119plant.go")
	hits, err := r118csScanOverlay(root, map[string]string{file: src})
	if err != nil {
		t.Fatal(err)
	}
	reported := map[string]bool{}
	for _, h := range hits {
		if strings.HasSuffix(h.File, "zz_r119plant.go") && !h.Guarded && !h.Panic {
			reported[h.Func] = true
		}
	}
	shapes := []string{"plantParam.lit", "plantEmbedded.lit", "plantEmbeddedTwice.lit", "plantEmbeddedDirect", "plantC.fire", "plantTimerField",
		"plantTimerLit.lit", "plantLocalAlias", "plantFieldGo", "plantCallResult", "plantGroup.lit"}
	for _, f := range shapes {
		if !reported[f] {
			t.Errorf("planted shape %s is not reported", f)
		}
	}
	t.Logf("%d shapes", len(shapes))
}
