package registrylint

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestR118callersweepDump(t *testing.T) {
	out := os.Getenv("R118_CALLERSWEEP_OUT")
	if out == "" {
		t.Skip("set R118_CALLERSWEEP_OUT")
	}
	hits := r118csHitsOnce(t)
	var b strings.Builder
	b.WriteString("key\tline\tkind\tdetail\tentry\tpanic\tguarded\tpath\n")
	for _, h := range hits {
		fmt.Fprintf(&b, "%s\t%d\t%s\t%s\t%s\t%v\t%v\t%s\n", h.Key, h.Line, h.Kind, h.Detail, h.Entry, h.Panic, h.Guarded, h.Path)
	}
	if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d hits", len(hits))
}
