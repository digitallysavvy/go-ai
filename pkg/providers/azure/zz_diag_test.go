package azure

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsmap"
)

var diagPh = regexp.MustCompile(`%[sdifjoOp#%]|\$\{[^}]*\}|\$#|\$[A-Za-z_][A-Za-z0-9_.]*`)

func TestZZDiag(t *testing.T) {
	recs, err := tsmap.ReadRecordings("../testdata/tswire")
	if err != nil {
		t.Fatal(err)
	}
	wire, err := tsmap.WireSuites("../../..")
	if err != nil {
		t.Fatal(err)
	}
	w := wire["azure"]
	f, _ := os.Open("../../internal/tsmap/map/azure.tsv")
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	out, _ := os.Create(os.Getenv("DIAG_OUT"))
	for sc.Scan() {
		c := strings.Split(sc.Text(), "\t")
		if len(c) < 4 || c[3] != "missing" {
			continue
		}
		chain := c[2]
		var rx *regexp.Regexp
		if diagPh.MatchString(chain) {
			parts := diagPh.Split(chain, -1)
			var b strings.Builder
			b.WriteString("^")
			for i, p := range parts {
				if i > 0 {
					b.WriteString(".+")
				}
				b.WriteString(regexp.QuoteMeta(tsmap.Norm(p)))
			}
			b.WriteString("$")
			rx = regexp.MustCompile(b.String())
		}
		n := 0
		reasons := map[string]int{}
		for _, e := range recs {
			if e.TSPath != c[1] {
				continue
			}
			ok := false
			if rx != nil {
				ok = rx.MatchString(tsmap.Norm(e.Test))
			} else {
				ok = tsmap.Norm(e.Test) == tsmap.Norm(chain)
			}
			if ok {
				n++
				r := w.NotReplayed(e)
				if r == "" {
					r = "REPLAYED"
				}
				reasons[r]++
			}
		}
		fmt.Fprintf(out, "%s\t%s\t%d\t%v\t%s\n", c[0], c[1][strings.LastIndex(c[1], "/")+1:], n, reasons, chain)
	}
	out.Close()
}
