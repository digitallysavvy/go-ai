package registrylint

import (
	"go/parser"
	"go/token"
	"testing"
)

// Round 118, second pass over the exactcase change: the operand-level judgement
// on planted comparisons. Normalised through a local variable, a method value, a
// different normaliser or an if-init: not reported. Raw, but sharing a name
// with a normalised variable of another block or a closure: reported.
func TestR118infraFailopenOperandJudgement(t *testing.T) {
	src := `package x
import ("strings"; "unicode")
var _ = unicode.ToLower

func allowLocal(x string) bool { s := strings.ToLower(x); return s == "deny" }
func allowLocalVar(x string) bool { var s = strings.TrimSpace(x); return s != "deny" }
func allowMethodValue(x string) bool { f := strings.ToLower; s := f(x); return s == "deny" }
func allowDirectMethodValue(x string) bool { f := strings.ToUpper; return f(x) == "DENY" }
func allowOtherNormaliser(x string) bool { return strings.ToUpper(x) == "DENY" || strings.TrimSpace(x) == "deny" || strings.ToTitle(x) == "DENY" }
func allowIfInit(x string) bool { if s := strings.ToLower(x); s == "deny" { return true }; return false }
func allowSwitch(x string) bool { switch strings.ToLower(x) { case "deny": return true }; return false }
func allowRange(x string) bool { for _, p := range strings.Fields(strings.ToLower(x)) { if p == "deny" { return true } }; return false }
func allowChain(x string) bool { s := strings.ToLower(x); t := s; return t == "deny" }
func allowField(h struct{ S string }) bool { h.S = strings.ToLower(h.S); return h.S == "deny" }

func allowOtherBlock(x, y string) bool {
	{
		s := strings.ToLower(x)
		_ = s
	}
	s := y
	return s == "deny"
}
func allowClosureScope(x, y string) bool {
	func() { s := strings.ToLower(x); _ = s }()
	s := y
	return s == "deny"
}
func allowIfScope(x, y string) bool {
	if s := strings.ToLower(x); s != "" {
		_ = s
	}
	s := y
	return s == "deny"
}
func allowRaw(x string) bool { return x == "deny" }
func allowRawSwitch(x string) bool { switch x { case "deny": return true }; return false }
`
	f, err := parser.ParseFile(token.NewFileSet(), "x.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	reported := map[string]bool{}
	for _, h := range failopenFile(token.NewFileSet(), f, "pkg/x/x.go") {
		if h.kind == "exactcase" {
			reported[h.fn] = true
		}
	}
	for _, fn := range []string{"allowLocal", "allowLocalVar", "allowMethodValue", "allowDirectMethodValue", "allowOtherNormaliser", "allowIfInit", "allowSwitch", "allowRange", "allowChain", "allowField"} {
		if reported[fn] {
			t.Errorf("%s compares a normalised operand and must not be reported", fn)
		}
	}
	for _, fn := range []string{"allowOtherBlock", "allowClosureScope", "allowIfScope", "allowRaw", "allowRawSwitch"} {
		if !reported[fn] {
			t.Errorf("%s compares a raw operand and must be reported", fn)
		}
	}
}
