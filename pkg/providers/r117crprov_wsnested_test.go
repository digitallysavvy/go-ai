package providers_test

// Round 117 CR (crprov item 5): the WebSocket streaming entry points below the
// first level. Every identifier-like key of the provider package is used as a
// member of providerOptions[<family>] and of providerOptions[<family>].streaming
// whose value is an object {"zz": v} or a list [v]. Where a string probe shows
// in the dialed request (URL or headers) at that depth, the nested position
// reaches the wire and an unencodable value there (fails / panics / cycle)
// must fail the call with zero dials. R117_CRPROV_WS_FULL=1 runs it (about as
// long as TestR116sweepWSOptionMembers).

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

func TestR117crprovWSNestedOptionMembers(t *testing.T) {
	if testing.Short() || os.Getenv("R117_CRPROV_WS_FULL") == "" {
		t.Skip("about 3 minutes (every identifier of 17 streaming entry points, nested): set R117_CRPROV_WS_FULL=1")
	}
	var failures []string
	reach := 0
	for _, e := range r111prov2WSEntries() {
		keys, fams := r116sweepHarvest(e.dir)
		famList := append([]string{e.dir}, e.keys...)
		famList = append(famList, fams...)
		nest := []struct {
			name string
			wrap func(v interface{}) interface{}
		}{
			{"object", func(v interface{}) interface{} { return map[string]interface{}{"zz": v} }},
			{"list", func(v interface{}) interface{} { return []interface{}{v} }},
		}
		pos := []struct {
			name string
			wrap func(v interface{}, k string) map[string]interface{}
		}{
			{"member", func(v interface{}, k string) map[string]interface{} { return r116sweepPO(famList, v, k) }},
			{"streaming-member", func(v interface{}, k string) map[string]interface{} {
				po := map[string]interface{}{}
				for _, f := range famList {
					po[f] = map[string]interface{}{"streaming": map[string]interface{}{k: v}}
				}
				return po
			}},
		}
		for _, p := range pos {
			for _, n := range nest {
				for _, key := range keys {
					o := r111prov2WSCall(e, p.wrap(n.wrap("R116PROBE"), key))
					if o.reqs == 0 || o.err != nil && strings.Contains(o.err.Error(), "R116PROBE") || !strings.Contains(o.bodies, "R116PROBE") {
						continue
					}
					reach++
					for _, k := range r116sweepKinds() {
						if k.want != "error" || k.name == "large" {
							continue
						}
						bad := r111prov2WSCall(e, p.wrap(n.wrap(k.v()), key))
						if bad.pnc != "" || bad.hang != "" || bad.err == nil || bad.reqs != 0 {
							failures = append(failures, fmt.Sprintf("%s/%s %s %s key=%q %s: want an error and zero dials (err=%v, dials=%d, panic=%q)", e.dir, e.kind, p.name, n.name, key, k.name, bad.err, bad.reqs, bad.pnc))
						}
					}
				}
			}
		}
	}
	t.Logf("%d nested websocket option positions reach the dial", reach)
	sort.Strings(failures)
	for _, f := range failures {
		t.Error("CELL FAIL " + f)
	}
}
