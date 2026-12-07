package registrylint

import (
	"go/parser"
	"go/token"
	"testing"
)

// Round 119: try to fool the operand-level exactcase detector. Every function
// below compares a RAW (not normalised) operand with a literal and must be
// reported; every function in the second list compares a normalised operand and
// must not.
func TestR119coreFailopenOperandFooling(t *testing.T) {
	src := `package x
import "strings"

func allowRawAfterReassign(x, y string) bool { s := strings.ToLower(x); s = y; return s == "deny" }
func allowRawCondReassign(x, y string, c bool) bool { s := strings.ToLower(x); if c { s = y }; return s == "deny" }
func allowCompareBeforeNormalise(x, y string) bool { s := y; ok := s == "deny"; s = strings.ToLower(x); return ok && s != "" }
func allowClosureParamShadow(x, y string) bool { s := strings.ToLower(x); _ = s; return func(s string) bool { return s == "deny" }(y) }
func allowClosureLocalShadow(x, y string) bool { s := strings.ToLower(x); _ = s; return func() bool { s := y; return s == "deny" }() }
func allowMixedConcat(x, y string) bool { return strings.ToLower(x)+y == "deny" }
func allowSprintMixed(x, y string) bool { s := strings.ToLower(x) + y; return s == "deny" }
func allowRawVsLoweredConst(x string) bool { return x == strings.ToLower("DENY") }
func allowParamShadowsOuter(x string) bool { s := strings.ToLower(x); _ = s; f := func(s string) bool { return s != "deny" }; return f(x) }
func allowRangeShadow(xs []string, y string) bool { s := strings.ToLower(y); _ = s; for _, s := range xs { if s == "deny" { return true } }; return false }
func allowFieldOtherBase(a, b struct{ S string }) bool { a.S = strings.ToLower(a.S); return b.S == "deny" }
func allowEqualFoldOtherVar(x, y string) bool { if strings.EqualFold(x, "deny") { return true }; return y == "deny" }
func allowTwoNames(x, y string) bool { s := strings.ToLower(x); return s == y }
func allowTwoCalls(x, y string) bool { return strings.ToLower(x) == y }
func allowTwoFields(a, b struct{ S string }) bool { a.S = strings.TrimSpace(a.S); return a.S == b.S }
func allowTwoNormalised(x, y string) bool { return strings.ToLower(x) == strings.ToLower(y) }
func allowTwoRaw(x, y string) bool { return x == y }
func allowNegatedEqualFold(x string) bool { return !strings.EqualFold(x, "deny") }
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
	for _, fn := range []string{"allowRawAfterReassign", "allowRawCondReassign", "allowCompareBeforeNormalise", "allowClosureParamShadow", "allowClosureLocalShadow", "allowMixedConcat", "allowSprintMixed", "allowRawVsLoweredConst", "allowParamShadowsOuter", "allowRangeShadow", "allowFieldOtherBase", "allowEqualFoldOtherVar", "allowTwoNames", "allowTwoCalls", "allowTwoFields"} {
		if !reported[fn] {
			t.Errorf("%s compares a raw operand and is not reported", fn)
		}
	}
	for _, fn := range []string{"allowTwoNormalised", "allowTwoRaw"} {
		if reported[fn] {
			t.Errorf("%s must not be reported (both operands judged alike)", fn)
		}
	}
	if reported["allowNegatedEqualFold"] {
		t.Errorf("allowNegatedEqualFold has no raw comparison and must not be reported")
	}
}
