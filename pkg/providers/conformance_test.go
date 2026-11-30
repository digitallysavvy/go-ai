package providers_test

// W5: provider conformance matrix.
//
//	TestConformance/<provider>/<kind>/<method>/<axis>/<variant>
//
// Every provider row of pkg/internal/registrylint/providers.tsv is run, for each
// model kind it exposes, through the axes in conformance_cells_test.go (A response
// schema kind, B tool parameters kind, C provider options, D headers, E lifecycle).
// Cells of one provider run in a child process (this test binary, re-executed):
// a fatal stack overflow cannot be recovered, so the parent reads the child's
// BEGIN / END lines, names the cell the child died in and restarts the child
// without it. A cell that hangs fails by name through the watchdog in the child.
//
// Skips live in conformance_skip.tsv (glob<TAB>reason); a stale line fails.
// Reproduce one provider in process (no crash isolation):
//
//	CONF_INPROC=1 go test ./pkg/providers -run 'TestConformance/<provider>/'

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---- registry and skip table ----

func confRegistryDirs(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "internal", "registrylint", "providers.tsv"))
	if err != nil {
		t.Fatalf("read providers.tsv: %v", err)
	}
	var out []string
	for _, ln := range strings.Split(string(b), "\n") {
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		out = append(out, strings.TrimPrefix(strings.SplitN(ln, "\t", 2)[0], "pkg/providers/"))
	}
	return out
}

type confSkipLine struct {
	glob, reason string
	re           *regexp.Regexp
	line         int
	used         bool
}

func confLoadSkips(tb testing.TB) []*confSkipLine {
	tb.Helper()
	b, err := os.ReadFile("conformance_skip.tsv")
	if err != nil {
		tb.Fatalf("read conformance_skip.tsv: %v", err)
	}
	var out []*confSkipLine
	for i, ln := range strings.Split(string(b), "\n") {
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		f := strings.SplitN(ln, "\t", 2)
		if len(f) != 2 || strings.TrimSpace(f[1]) == "" {
			tb.Fatalf("conformance_skip.tsv:%d: want `glob<TAB>reason` with a non-empty reason", i+1)
		}
		re := regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(f[0]), `\*`, ".*") + "$")
		out = append(out, &confSkipLine{glob: f[0], reason: f[1], re: re, line: i + 1})
	}
	return out
}

// confRanNothing is the "did the matrix do any work" check: every provider
// constructor yields at least one cell, so fewer cells than constructors means
// an empty registry, a table that parsed to nothing or a child that ran nothing.
func confRanNothing(cells, ctors int) string {
	if cells < ctors || cells == 0 {
		return fmt.Sprintf("conformance ran %d cells for %d provider constructors: the matrix ran (almost) nothing", cells, ctors)
	}
	return ""
}

func confSkipReason(skips []*confSkipLine, id string) string {
	for _, s := range skips {
		if s.re.MatchString(id) {
			s.used = true
			return s.reason
		}
	}
	return ""
}

// ---- child process ----

const confEnvChild, confEnvDone = "CONF_CHILD", "CONF_DONE"

// TestConformanceChild is the child half; it does nothing in a normal run.
func TestConformanceChild(t *testing.T) {
	dir := os.Getenv(confEnvChild)
	if dir == "" {
		t.Skip("child of TestConformance only")
	}
	debug.SetMaxStack(16 << 20)
	done := map[string]bool{}
	for _, id := range strings.Split(os.Getenv(confEnvDone), ",") {
		done[id] = true
	}
	confRunProvider(t, dir, done, func(id, msg string) {
		fmt.Printf("@@CONF\t%s\t%s\n", id, base64.StdEncoding.EncodeToString([]byte(msg)))
	}, func(id string) { fmt.Printf("@@BEGIN\t%s\n", id) })
}

func confRunProvider(t testing.TB, dir string, done map[string]bool, emit func(id, msg string), begin func(id string)) {
	cells, err := confCells(dir)
	if err != nil {
		emit(dir+"/construct", "construct: "+err.Error())
		return
	}
	skips := confLoadSkips(t)
	for _, c := range cells {
		if done[c.ID] || confSkipReason(skips, c.ID) != "" {
			continue
		}
		begin(c.ID)
		emit(c.ID, confRunCell(dir, c))
	}
}

type confChildResult struct {
	msgs    map[string]string
	crashes map[string]string
	raw     string
}

func confRunChild(dir string, done []string) confChildResult {
	res := confChildResult{msgs: map[string]string{}, crashes: map[string]string{}}
	doneSet := map[string]bool{}
	for _, d := range done {
		doneSet[d] = true
	}
	for attempt := 0; attempt < 12; attempt++ {
		var ids []string
		for id := range doneSet {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestConformanceChild$", "-test.count=1", "-test.timeout=160s")
		cmd.Env = append(os.Environ(), confEnvChild+"="+dir, confEnvDone+"="+strings.Join(ids, ","))
		cmd.Stdin = nil
		out, err := cmd.CombinedOutput()
		cancel()
		var last string
		sc := bufio.NewScanner(bytes.NewReader(out))
		sc.Buffer(make([]byte, 1<<20), 1<<24)
		for sc.Scan() {
			f := strings.Split(sc.Text(), "\t")
			switch {
			case f[0] == "@@BEGIN" && len(f) == 2:
				last = f[1]
			case f[0] == "@@CONF" && len(f) == 3:
				b, _ := base64.StdEncoding.DecodeString(f[2])
				res.msgs[f[1]] = string(b)
				doneSet[f[1]] = true
				if last == f[1] {
					last = ""
				}
			}
		}
		if err == nil {
			return res
		}
		res.raw = string(out)
		if last == "" {
			res.crashes["<child>"] = "child failed outside a cell: " + err.Error() + "\n" + confTail(res.raw)
			return res
		}
		why := "FATAL: child process died in this cell"
		if i := strings.Index(res.raw, "fatal error:"); i >= 0 {
			why += ": " + strings.SplitN(res.raw[i:], "\n", 2)[0]
		} else if i := strings.Index(res.raw, "panic:"); i >= 0 {
			why += ": " + strings.SplitN(res.raw[i:], "\n", 2)[0]
		}
		if fr := confTopFrames([]byte(res.raw)); fr != "" {
			why += " in " + fr
		}
		res.crashes[last] = why
		doneSet[last] = true
	}
	res.crashes["<child>"] = "child restarted 12 times"
	return res
}

func confTail(s string) string {
	if len(s) > 1500 {
		s = s[len(s)-1500:]
	}
	return s
}

// ---- the tests ----

// TestConformanceRegistry: every provider row has constructor cells or a skip
// line, every constructor has a row, every skip line still matches something.
func TestConformanceRegistry(t *testing.T) {
	rows := confRegistryDirs(t)
	skips := confLoadSkips(t)
	inReg := map[string]bool{}
	for _, d := range rows {
		inReg[d] = true
		if _, ok := confProviderCtors[d]; ok {
			continue
		}
		if !confProviderSkipped(skips, d) {
			t.Errorf("provider %q is in pkg/internal/registrylint/providers.tsv but has no conformance cells.\n"+
				"  fix one of: (a) add `%q: %s.New,` to confProviderCtors in pkg/providers/conformance_ctors_test.go (and its import);\n"+
				"  (b) add the line `%s/*<TAB>reason` to pkg/providers/conformance_skip.tsv", d, d, d, d)
		}
	}
	var extra []string
	for d := range confProviderCtors {
		if !inReg[d] {
			extra = append(extra, d)
		}
	}
	sort.Strings(extra)
	if len(extra) > 0 {
		t.Errorf("confProviderCtors has providers that are not rows of providers.tsv: %v", extra)
	}
}

func confProviderSkipped(skips []*confSkipLine, dir string) bool {
	for _, s := range skips {
		if s.glob == dir+"/*" {
			return true
		}
	}
	return false
}

func TestConformance(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider through a child process")
	}
	if os.Getenv(confEnvChild) != "" {
		t.Skip("child process")
	}
	skips := confLoadSkips(t)
	rows := confRegistryDirs(t)
	sem := make(chan struct{}, 4)
	var mu sync.Mutex
	total := 0
	for _, dir := range rows {
		if _, ok := confProviderCtors[dir]; !ok {
			continue
		}
		dir := dir
		t.Run(dir, func(t *testing.T) {
			t.Parallel()
			cells, err := confCells(dir)
			if err != nil {
				t.Fatalf("construct %s: %v", dir, err)
			}
			if len(cells) == 0 {
				t.Fatalf("provider %s exposes no model kind through the provider.Provider interface (model id %q): add model ids to confModelIDs or a skip line `%s/*`", dir, "m", dir)
			}
			var res confChildResult
			if os.Getenv("CONF_INPROC") != "" {
				res = confChildResult{msgs: map[string]string{}, crashes: map[string]string{}}
				confRunProvider(t, dir, map[string]bool{}, func(id, msg string) { res.msgs[id] = msg }, func(string) {})
			} else {
				sem <- struct{}{}
				res = confRunChild(dir, nil)
				<-sem
			}
			mu.Lock()
			total += len(cells)
			mu.Unlock()
			if c, ok := res.crashes["<child>"]; ok {
				t.Errorf("%s", c)
			}
			for _, c := range cells {
				c := c
				short := strings.TrimPrefix(c.ID, dir+"/")
				t.Run(short, func(t *testing.T) {
					if reason := confSkipReason(skips, c.ID); reason != "" {
						t.Skip(reason)
					}
					if msg, ok := res.crashes[c.ID]; ok {
						t.Fatalf("%s\n  reproduce: CONF_INPROC=1 go test ./pkg/providers -run 'TestConformance/%s'", msg, c.ID)
					}
					msg, ok := res.msgs[c.ID]
					if !ok {
						t.Fatalf("no result from the child (see TestConformance/%s)", dir)
					}
					if msg != "" {
						t.Fatalf("%s\n  reproduce: CONF_INPROC=1 go test ./pkg/providers -run 'TestConformance/%s'", msg, c.ID)
					}
				})
			}
		})
	}
	t.Cleanup(func() {
		if f := flag.Lookup("test.run"); f != nil && f.Value.String() != "" {
			return // a filtered run does not reach every cell
		}
		for _, s := range skips {
			if !s.used && !strings.HasSuffix(s.glob, "/*") || !s.used && confProviderCtors[strings.TrimSuffix(s.glob, "/*")] != nil {
				t.Errorf("conformance_skip.tsv:%d: line %q matches no cell; remove it", s.line, s.glob)
			}
		}
		// A matrix that ran no cell (an empty providers.tsv, a registry that
		// failed to parse) must not pass: every constructor yields cells.
		if msg := confRanNothing(total, len(confProviderCtors)); msg != "" {
			t.Error(msg)
		}
		t.Logf("conformance cells: %d", total)
	})
}

// ---- sibling parity ----

// confSiblingShapes are the inputs every sibling of a wire family receives.
func confSiblingShapes() map[string]confCall {
	pop := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "string"}}}
	return map[string]confCall{
		"plain":        {},
		"responseJSON": {hasRF: true, rfType: "json", schema: pop},
		"tool":         {hasTool: true, tool: pop},
	}
}

// confFamilies derives the sibling families: the group= notes of providers.tsv
// (anthropic-family, gemini, openai-family) plus every provider whose Provider
// value holds an *openai.Provider (the OpenAI-compatible wrappers).
func confFamilies(t *testing.T) map[string][]string {
	t.Helper()
	fam := map[string][]string{}
	b, _ := os.ReadFile(filepath.Join("..", "internal", "registrylint", "providers.tsv"))
	for _, ln := range strings.Split(string(b), "\n") {
		f := strings.Split(ln, "\t")
		if len(f) < 4 || strings.HasPrefix(ln, "#") {
			continue
		}
		for _, n := range strings.Fields(f[3]) {
			if g, ok := strings.CutPrefix(n, "group="); ok {
				fam[g] = append(fam[g], strings.TrimPrefix(f[0], "pkg/providers/"))
			}
		}
	}
	oai := reflect.TypeOf((*openai.Provider)(nil))
	for dir := range confProviderCtors {
		p, err := confBuild(dir, "http://127.0.0.1:1", nil)
		if err != nil || dir == "openai" {
			continue
		}
		rv := reflect.Indirect(reflect.ValueOf(p))
		if rv.Kind() != reflect.Struct {
			continue
		}
		for i := 0; i < rv.NumField(); i++ {
			if rv.Type().Field(i).Type == oai {
				fam["openai-compatible"] = append(fam["openai-compatible"], dir)
				break
			}
		}
	}
	for k := range fam {
		sort.Strings(fam[k])
	}
	return fam
}

func confSiblingBody(dir string, shape confCall) (string, error) {
	cell := confCell{Kind: "language", Method: "generate"}
	out := confExecute(dir, cell, shape)
	if len(out.reqs) == 0 {
		return "", fmt.Errorf("no request (err=%v)", out.err)
	}
	var m map[string]interface{}
	if json.Unmarshal(out.reqs[0].Body, &m) != nil {
		return "", fmt.Errorf("body is not a JSON object")
	}
	for _, k := range []string{"model", "modelId", "model_id"} {
		delete(m, k)
	}
	b, _ := json.Marshal(m)
	return confBoundaryRe.ReplaceAllString(string(b), "--BOUNDARY"), nil
}

func TestSiblingParity(t *testing.T) {
	if testing.Short() {
		t.Skip("builds every provider")
	}
	fam := confFamilies(t)
	var names []string
	for k := range fam {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, name := range names {
		members := fam[name]
		t.Logf("family %s: %s", name, strings.Join(members, ", "))
		for shapeName, shape := range confSiblingShapes() {
			ref := ""
			for _, m := range members {
				if confModel(mustBuild(t, m), m, "language") == nil {
					continue
				}
				body, err := confSiblingBody(m, shape)
				if err != nil {
					continue
				}
				if ref == "" {
					ref = body
					continue
				}
				key := name + "|" + m + "|" + shapeName
				if reason, ok := confSiblingDiffs[key]; ok {
					if body == ref {
						t.Errorf("confSiblingDiffs has a stale row %q (%s): the bodies are now equal; remove it", key, reason)
					}
					continue
				}
				if body != ref {
					t.Errorf("sibling parity: family %s, provider %s differs from %s on shape %s\n got: %.400s\nwant: %.400s\n  add a documented difference to confSiblingDiffs: %q: \"<reason>\"",
						name, m, members[0], shapeName, body, ref, key)
				}
			}
		}
	}
}

func mustBuild(t *testing.T, dir string) provider.Provider {
	t.Helper()
	p, err := confBuild(dir, "http://127.0.0.1:1", nil)
	if err != nil {
		t.Fatalf("construct %s: %v", dir, err)
	}
	return p
}
