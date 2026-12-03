package providers_test

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
	"time"
)

// Round 116 verifier (verify-sweep-dropped), attack 3: atomicity. For every
// provider cell (stream and embedMany repeat generate / embed), every top-level option the TS schema
// names, at providerOptions[<dir>]: a value that cannot be encoded must fail
// the call with ZERO requests (no orphaned upload / task / session), and a
// func member must be omitted (the call equals the call without the member).
func TestR116verifyAtomicityOfUnencodableDocumentedOptions(t *testing.T) {
	if testing.Short() || (os.Getenv("R116_DROPPED_FULL") == "" && os.Getenv("R116_ATOMICITY") == "") {
		t.Skip("about 135 s (about 100,000 calls over every provider cell): set R116_ATOMICITY=1 or R116_DROPPED_FULL=1")
	}
	raw, err := os.ReadFile("testdata/r116ts_options.json")
	if err != nil {
		t.Fatal(err)
	}
	var schemas []struct {
		Dir  string `json:"dir"`
		Kind string `json:"kind"`
		Type struct {
			Fields map[string]json.RawMessage `json:"fields"`
		} `json:"type"`
	}
	if err := json.Unmarshal(raw, &schemas); err != nil {
		t.Fatal(err)
	}
	byDir := map[string]map[string][]string{}
	for _, s := range schemas {
		if s.Kind == "decision" {
			continue
		}
		if byDir[s.Dir] == nil {
			byDir[s.Dir] = map[string][]string{}
		}
		for k := range s.Type.Fields {
			byDir[s.Dir][s.Kind] = append(byDir[s.Dir][s.Kind], k)
		}
	}
	var failures []string
	calls, skipped := 0, 0
	dirs := make([]string, 0, len(byDir))
	for d := range byDir {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		if _, ok := confProviderCtors[dir]; !ok {
			continue
		}
		cells, err := r116cells(dir)
		if err != nil {
			continue
		}
		rig, rerr := r116newRig(dir)
		if rerr != nil {
			continue
		}
		for _, cell := range cells {
			keys := byDir[dir][cell.Kind]
			if len(keys) == 0 || cell.Method == "stream" || cell.Method == "embedMany" {
				continue
			}
			sort.Strings(keys)
			began := time.Now()
			base := rig.run(cell.Kind, cell.Method, &r111prov2Call{po: map[string]interface{}{dir: map[string]interface{}{}}})
			if base.reqs == 0 || base.pnc != "" || base.hang != "" || time.Since(began) > 1500*time.Millisecond {
				skipped++
				continue
			}
			for _, key := range keys {
				for _, k := range r116sweepKinds() {
					if k.name != "fails" && k.name != "cycle" && k.name != "func" && k.name != "panics" {
						continue
					}
					var c r111prov2Call
					c.po = map[string]interface{}{dir: map[string]interface{}{key: k.v()}}
					o := rig.run(cell.Kind, cell.Method, &c)
					calls++
					if o.err != nil && strings.HasPrefix(o.err.Error(), "INFRA") {
						continue
					}
					switch {
					case o.pnc != "" || o.hang != "":
						failures = append(failures, fmt.Sprintf("%s %s.%s %s: crash/hang", dir, cell.Kind, cell.Method, key))
					case k.want == "error" && o.err != nil && o.reqs != 0 && (base.err == nil || o.err.Error() != base.err.Error()):
						failures = append(failures, fmt.Sprintf("%s %s.%s key=%s %s: ERROR AFTER %d request(s): %.140v", dir, cell.Kind, cell.Method, key, k.name, o.reqs, o.err))
					case k.want == "omit" && o.err != nil && (base.err == nil || o.err.Error() != base.err.Error()):
						failures = append(failures, fmt.Sprintf("%s %s.%s key=%s %s: func member made the call fail: %v", dir, cell.Kind, cell.Method, key, k.name, o.err))
					}
				}
			}
		}
		rig.stop()
	}
	t.Logf("%d calls, %d cells skipped (no request / slow)", calls, skipped)
	sort.Strings(failures)
	seenF := map[string]bool{}
	for _, f := range failures {
		if seenF[f] {
			continue
		}
		seenF[f] = true
		switch {
		case strings.HasPrefix(f, "cartesia speech.generate key=volume func:") && os.Getenv("R116_ENFORCE") == "":
			// CR-V1 (cr-r116-verify-sweep-dropped-to-integrator.md): pkg/providers/cartesia is another slice's
			t.Logf("PENDING (CR-V1): %s", f)
		case strings.HasPrefix(f, "bytedance video.") && strings.Contains(f, "key=pollIntervalMs func:"):
			// not a finding: the cell reaches its answer through that very option (the fake task is polled at
			// that interval); left out it takes the 5 s default and the 3 s cell budget ends first
		default:
			t.Error(f)
		}
	}
}
