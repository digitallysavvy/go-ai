// Package fmtcheck is the test support for the "format a caller-controlled
// value" class (round 112): code that turns a recovered panic value, a tool
// result or an option value into error or warning text with a fmt verb. fmt
// prints a pointer, map or slice that contains itself without end until the
// stack overflows, which is fatal and cannot be recovered, so such a site
// must format the value with cycleguard.Sprint.
//
// A package that owns a format site adds a test file with
//
//	func init() { fmtcheck.Child(fmtcheck.Entry("pkg.siteName", call)) }
//	func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) } // once per package
//	func TestSite(t *testing.T) { fmtcheck.Run(t, fmtcheck.Entry("pkg.siteName", call)) }
//
// where call takes the hostile value, drives the site through the closest
// public path with it as the thing that panics or is echoed, and returns the
// text the site produced. Run executes call over every adversarial kind and
// over a 1,000,000-level acyclic chain in a child process (adversarial.Run), so
// a fatal overflow is reported as a crash of that kind, not a dead test binary.
//
// The entry is registered only inside the child process: registering it in the
// parent as well would put it into the package's own kinds matrix, which
// expects a references line and a walkers.tsv row for every entry.
package fmtcheck

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// ChainKind is the name Entry gives its extra case: an acyclic chain of
// 1,000,000 nested levels, built inside the call (it is not an adversarial
// kind, so the package's own matrices are unchanged).
const ChainKind = "ordinary-object"

// Entry wraps call as an adversarial entry named name. The result of call is
// the text the site produced. Over every cyclic kind the text must say the
// value was cyclic ("[circular ...]") or too deep.
func Entry(name string, call func(v any) string) adversarial.Entry {
	return adversarial.Entry{
		Name:         name,
		OnCycle:      adversarial.CycleTerminates,
		IncludeHeavy: false,
		Call:         func(v any) (any, error) { return call(v), nil },
		Check: func(k adversarial.Kind, o adversarial.Outcome) error {
			if k.Cyclic && !strings.Contains(o.Out, "[circular") && !strings.Contains(o.Out, "nested more than") {
				return fmt.Errorf("cyclic kind %q formatted as %s: want the \"[circular <type>]\" text", k.Name, o.Out)
			}
			return nil
		},
	}
}

// SilentEntry is Entry for a site whose text is dropped by the code around it
// (the caller never sees it): the cases only prove the call survives. call
// returns a short status that is not checked.
func SilentEntry(name string, call func(v any) string) adversarial.Entry {
	e := Entry(name, call)
	e.Check = nil
	return e
}

// SilentChainEntry is SilentEntry for the 1,000,000-level chain.
func SilentChainEntry(name string, call func(v any) string) adversarial.Entry {
	e := SilentEntry(name, func(any) string { return call(deepChain(1_000_000)) })
	e.Kinds = []string{ChainKind}
	return e
}

// ChainEntry is Entry for a 1,000,000-level acyclic chain: the value handed to
// call is built inside, whatever kind the runner passes.
func ChainEntry(name string, call func(v any) string) adversarial.Entry {
	e := Entry(name, func(any) string { return call(deepChain(1_000_000)) })
	e.Kinds = []string{ChainKind}
	e.Check = func(_ adversarial.Kind, o adversarial.Outcome) error {
		if !strings.Contains(o.Out, "nested more than") {
			return fmt.Errorf("a 1,000,000-level chain formatted as %s: want the \"nested more than\" text", o.Out)
		}
		return nil
	}
	return e
}

func deepChain(n int) any {
	var v any = "leaf"
	for i := 0; i < n; i++ {
		v = []any{v}
	}
	return v
}

// Child registers e when this process is the child the runner started for e.
func Child(e adversarial.Entry) {
	if os.Getenv("ADVERSARIAL_ENTRY") == e.Name {
		adversarial.Register(e)
	}
}

// Run runs e in child processes and fails t for every crash and violation.
func Run(t *testing.T, e adversarial.Entry) {
	t.Helper()
	rep, err := adversarial.Run(e, adversarial.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	adversarial.Check(t, e, rep)
	if len(rep.Outcomes) == 0 {
		t.Fatalf("%s: no kind ran", e.Name)
	}
}
