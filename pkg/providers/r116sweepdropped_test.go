package providers_test

// Round 116, class "dropped": a caller value that cannot be encoded is
// silently dropped (or half-sent) instead of failing the call.
//
// Generated table: for every provider package and model cell of the
// conformance matrix, every string literal the package's production code
// contains is tried as an option key at each position a caller can put a
// provider option (providerOptions, message, text part, image part, file
// part). A probe string shows whether the position reaches the request. For
// each position that does, every unencodable kind is put there:
//
//	marshaler that errors / panics, reference cycle -> error and ZERO requests
//	func, chan, typed nil func (option objects)     -> the request without it
//	NaN, +Inf                                       -> no crash (JSON.stringify: null)
//
// R116_DROPPED_TSV=<file> writes the table of positions that reach a request.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"time"

	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

var r116sweepKeyRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{1,39}$`)

// r116sweepReaderName: calls whose string arguments are option keys.
var r116sweepReaderName = regexp.MustCompile(`(?i)(option|string|bool|int|float|number|opt|get|read|has|lookup|raw|value|field|param)`)

// r116sweepAllKeys (R116_DROPPED_ALLKEYS=1) tries every identifier-like string
// literal of a package instead of the ones used as keys (about 50% more keys).
var r116sweepAllKeys = os.Getenv("R116_DROPPED_ALLKEYS") != ""

// r116sweepHarvest returns the option keys and the provider-family keys
// (literal index of an expression ending in ProviderOptions, or the first
// literal argument of an option parser) of a provider directory.
func r116sweepHarvest(dir string) (keys, families []string) {
	famSeen := map[string]bool{}
	seen := map[string]bool{}
	fset := token.NewFileSet()
	walk := func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if ix, ok := n.(*ast.IndexExpr); ok {
				if bl, ok := ix.Index.(*ast.BasicLit); ok && bl.Kind == token.STRING {
					if sel, ok := ix.X.(*ast.SelectorExpr); ok && strings.HasSuffix(sel.Sel.Name, "ProviderOptions") || func() bool {
						id, ok := ix.X.(*ast.Ident)
						return ok && strings.Contains(strings.ToLower(id.Name), "provideropt")
					}() {
						if v, err := strconv.Unquote(bl.Value); err == nil {
							famSeen[v] = true
						}
					}
				}
			}
			if call, ok := n.(*ast.CallExpr); ok && len(call.Args) > 0 {
				name := ""
				switch fn := call.Fun.(type) {
				case *ast.SelectorExpr:
					name = fn.Sel.Name
				case *ast.Ident:
					name = fn.Name
				}
				if name == "ParseProviderOptions" || name == "CheckOptionCycle" || name == "ValidateMapProviderOptions" || strings.Contains(name, "ProviderOptions") {
					for _, a := range call.Args[:1] {
						if bl, ok := a.(*ast.BasicLit); ok && bl.Kind == token.STRING {
							if v, err := strconv.Unquote(bl.Value); err == nil {
								famSeen[v] = true
							}
						}
					}
				}
			}
			if fld, ok := n.(*ast.Field); ok && fld.Tag != nil {
				if tag, err := strconv.Unquote(fld.Tag.Value); err == nil {
					if name := strings.Split(reflect.StructTag(tag).Get("json"), ",")[0]; r116sweepKeyRe.MatchString(name) {
						seen[name] = true
					}
				}
			}
			if bl, ok := n.(*ast.BasicLit); ok && bl.Kind == token.STRING && r116sweepAllKeys {
				if s, err := strconv.Unquote(bl.Value); err == nil && r116sweepKeyRe.MatchString(s) {
					seen[s] = true
				}
			}
			// Narrow harvest (default): a literal that is a map-literal key, an
			// index (`m["key"]`) or an argument of an option reader
			// (`...Option(m, "key")`, `getString(m, "key")`).
			if !r116sweepAllKeys {
				addLit := func(e ast.Expr) {
					if bl, ok := e.(*ast.BasicLit); ok && bl.Kind == token.STRING {
						if s, err := strconv.Unquote(bl.Value); err == nil && r116sweepKeyRe.MatchString(s) {
							seen[s] = true
						}
					}
				}
				switch x := n.(type) {
				case *ast.KeyValueExpr:
					addLit(x.Key)
				case *ast.IndexExpr:
					addLit(x.Index)
				case *ast.CallExpr:
					name := ""
					switch fn := x.Fun.(type) {
					case *ast.SelectorExpr:
						name = fn.Sel.Name
					case *ast.Ident:
						name = fn.Name
					}
					if r116sweepReaderName.MatchString(name) {
						for _, a := range x.Args {
							addLit(a)
						}
					}
				}
			}
			return true
		})
		return nil
	}
	// the provider's own directory and the provider packages it builds on
	// (gemini for google / googlevertex, openai for azure / vercel, ...)
	for _, d := range r116sweepLibDirs(dir) {
		_ = filepath.WalkDir(d, walk)
	}
	// the provider's own name (TS providerOptionsName): open-responses,
	// google-vertex, ... a family key the code reads through a variable
	if p, err := confBuild(dir, "http://127.0.0.1:1", nil); err == nil {
		n := p.Name()
		famSeen[n] = true
		famSeen[strings.Split(n, ".")[0]] = true
	}
	for k := range seen {
		keys = append(keys, k)
	}
	for k := range famSeen {
		families = append(families, k)
	}
	sort.Strings(keys)
	sort.Strings(families)
	return keys, families
}

// r116sweepLibDirs returns dir and every provider package below
// pkg/providers its production code imports, transitively (the shared
// library a provider builds its request with: gemini for google and
// googlevertex, openai for azure and vercel, ...).
func r116sweepLibDirs(dir string) []string {
	const prefix = "github.com/digitallysavvy/go-ai/pkg/providers/"
	seen := map[string]bool{}
	var out []string
	var visit func(d string)
	visit = func(d string) {
		if seen[d] {
			return
		}
		seen[d] = true
		out = append(out, d)
		fset := token.NewFileSet()
		_ = filepath.WalkDir(d, func(path string, de fs.DirEntry, err error) error {
			if err != nil || de.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				return nil
			}
			for _, im := range f.Imports {
				if ip, err := strconv.Unquote(im.Path.Value); err == nil && strings.HasPrefix(ip, prefix) {
					visit(strings.Split(strings.TrimPrefix(ip, prefix), "/")[0])
				}
			}
			return nil
		})
	}
	visit(dir)
	sort.Strings(out)
	return out
}

func r116sweepPO(fams []string, v interface{}, k string) map[string]interface{} {
	po := map[string]interface{}{}
	for _, f := range fams {
		po[f] = map[string]interface{}{k: v}
	}
	return po
}

type r116sweepPos struct {
	name  string
	lang  bool // language models only
	apply func(dir, key string, v interface{}, c *r111prov2Call)
}

func r116sweepPositions() []r116sweepPos {
	opts := func(dir, k string, v interface{}) map[string]interface{} {
		return r116sweepPO(strings.Split(dir, ","), v, k)
	}
	user := func(parts ...types.ContentPart) []types.Message {
		return []types.Message{{Role: types.RoleUser, Content: append([]types.ContentPart{types.TextContent{Text: "hi"}}, parts...)}}
	}
	return []r116sweepPos{
		{"po", false, func(d, k string, v interface{}, c *r111prov2Call) { c.po = opts(d, k, v) }},
		{"msg-options", true, func(d, k string, v interface{}, c *r111prov2Call) {
			c.messages = []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}, ProviderOptions: opts(d, k, v)}}
		}},
		{"text-part-options", true, func(d, k string, v interface{}, c *r111prov2Call) {
			c.messages = []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi", ProviderOptions: opts(d, k, v)}}}}
		}},
		{"image-part-options", true, func(d, k string, v interface{}, c *r111prov2Call) {
			c.messages = user(types.ImageContent{Image: []byte("\x89PNG\r\n\x1a\n"), MimeType: "image/png", ProviderOptions: opts(d, k, v)})
		}},
		{"file-part-options", true, func(d, k string, v interface{}, c *r111prov2Call) {
			c.messages = user(types.FileContent{Data: []byte("%PDF-1.4"), MediaType: "application/pdf", Filename: "a.pdf", ProviderOptions: opts(d, k, v)})
		}},
		{"toolcall-provider-metadata", true, func(d, k string, v interface{}, c *r111prov2Call) {
			c.tools = []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}
			c.messages = append(user(), types.Message{Role: types.RoleAssistant, ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}, ProviderMetadata: opts(d, k, v)}}})
		}},
		{"toolcall-tool-metadata", true, func(d, k string, v interface{}, c *r111prov2Call) {
			c.tools = []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}
			c.messages = append(user(), types.Message{Role: types.RoleAssistant, ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}, ToolMetadata: opts(d, k, v)}}})
		}},
		{"assistant-text-options", true, func(d, k string, v interface{}, c *r111prov2Call) {
			c.messages = append(user(), types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "yo", ProviderOptions: opts(d, k, v)}}})
		}},
	}
}

type r116sweepKind struct {
	name string
	v    func() interface{}
	want string // "error" | "omit" | "lenient"
}

func r116sweepKinds() []r116sweepKind {
	return []r116sweepKind{
		{"fails", func() interface{} { return r111prov2Fails{} }, "error"},
		{"panics", func() interface{} { return r111prov2Panics{} }, "error"},
		{"cycle", func() interface{} { m := map[string]interface{}{}; m["self"] = m; return m }, "error"},
		// shares one container through many paths: its JSON form is far past the
		// work budget (the test lowers the budget), so it must fail, not be dropped
		{"large", func() interface{} {
			below := map[string]interface{}{"leaf": "x"}
			for i := 0; i < 14; i++ {
				below = map[string]interface{}{"a": below, "b": below}
			}
			return below
		}, "error"},
		{"func", func() interface{} { return func() {} }, "omit"},
		{"chan", func() interface{} { return make(chan int) }, "omit"},
		{"nilfunc", func() interface{} { var f func(); return f }, "omit"},
		{"nan", func() interface{} { return math.NaN() }, "lenient"},
		{"inf", func() interface{} { return math.Inf(1) }, "lenient"},
	}
}

func TestR116sweepDroppedUnencodableOptionMembers(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider")
	}
	// Default: the recorded positions (r116dropped_positions.tsv, the rows of
	// the full table that reach a request), one key per provider, cell and position, and the kinds fails (error),
	// cycle (error) and func (omitted). R116_DROPPED_FULL=1 tries every key of every provider
	// package (map-literal keys, indexes, arguments of option readers, json tags) at every position (about 10,000 calls; run it
	// before a release and when a provider's option code changes a lot; on macOS it leaves about 15,000 sockets in TIME_WAIT, which starves other test jobs of local ports for a minute, so do not run it beside them).
	full := os.Getenv("R116_DROPPED_FULL") != ""
	t.Cleanup(cycleguard.SetWorkLimitForTest(4096))
	var recorded map[string][]string
	if !full {
		recorded = r116sweepRecorded(t)
	}
	var mu sync.Mutex
	var rows, failures []string
	cellsRun, sentPositions, infra := 0, 0, 0
	infraBy := map[string]int{}
	only := os.Getenv("R116_DROPPED_ONLY")
	for _, dir := range confRegistryDirs(t) {
		if _, ok := confProviderCtors[dir]; !ok {
			continue
		}
		if only != "" && !strings.Contains(","+only+",", ","+dir+",") {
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
		defer rig.stop()
		keys, fams := r116sweepHarvest(dir)
		famList := dir
		for _, f := range fams {
			if f != dir {
				famList += "," + f
			}
		}
		seen := map[string]bool{}
		for _, cell := range cells {
			ck := cell.Kind + "/" + cell.Method
			if seen[ck] {
				continue
			}
			seen[ck] = true
			began := time.Now()
			base := rig.run(cell.Kind, cell.Method, &r111prov2Call{po: map[string]interface{}{dir: map[string]interface{}{}}})
			if base.reqs == 0 || base.pnc != "" || base.hang != "" {
				continue // vacuous cell: the call does not get as far as a request
			}
			if time.Since(began) > 1500*time.Millisecond {
				continue // a cell that waits on the fake server (a poll loop) would take hours here
			}
			// the "same call without the member" keeps every family key, empty
			emptyFam := map[string]interface{}{}
			for _, f := range strings.Split(famList, ",") {
				emptyFam[f] = map[string]interface{}{}
			}
			baseFam := rig.run(cell.Kind, cell.Method, &r111prov2Call{po: emptyFam})
			for _, pos := range r116sweepPositions() {
				if pos.lang && !strings.HasPrefix(cell.Kind, "language") {
					continue
				}
				posKeys := keys
				if !full {
					posKeys = recorded[dir+"|"+ck+"|"+pos.name]
				}
				for ki, key := range posKeys {
					// Under -race (3x slower) the default run tries every other
					// recorded key of a position (it took 79 s); R116_RACE_FULL=1 or
					// R116_DROPPED_FULL=1 runs all of them.
					if adversarial.RaceEnabled && !full && os.Getenv("R116_RACE_FULL") == "" && ki%2 == 1 {
						continue
					}
					// the position reaches the request when a probe (a string, an
					// object or an array holding the marker) is in a request body
					sent, rejected := false, false
					class := "sent"
					for _, probe := range []interface{}{"R116PROBE", map[string]interface{}{"zzz": "R116PROBE"}, []interface{}{"R116PROBE"}} {
						var pc r111prov2Call
						pos.apply(famList, key, probe, &pc)
						po := rig.run(cell.Kind, cell.Method, &pc)
						if po.pnc != "" || po.hang != "" {
							continue
						}
						if po.reqs > 0 && strings.Contains(po.bodies, "R116PROBE") {
							sent = true
							break
						}
						if po.err != nil && po.reqs == 0 {
							rejected = true
						}
					}
					if !sent {
						// An option typed number or boolean is rejected by its schema for the
						// three probes above, so it never reached the func / chan / cycle
						// rows (round 116 verify, CR-V3). A number marker that shows in a body,
						// or a boolean whose true and false give different bodies, counts as
						// "reaches a request".
						for _, probe := range []interface{}{float64(116116), 1.1161} {
							var pc r111prov2Call
							pos.apply(famList, key, probe, &pc)
							po := rig.run(cell.Kind, cell.Method, &pc)
							if po.pnc != "" || po.hang != "" {
								continue
							}
							marker := strconv.FormatFloat(probe.(float64), 'f', -1, 64)
							if po.reqs > 0 && strings.Contains(po.bodies, marker) && !strings.Contains(baseFam.bodies, marker) {
								sent, class = true, "sent-number"
								break
							}
						}
					}
					if !sent {
						var tc, fc r111prov2Call
						pos.apply(famList, key, true, &tc)
						pos.apply(famList, key, false, &fc)
						to, fo := rig.run(cell.Kind, cell.Method, &tc), rig.run(cell.Kind, cell.Method, &fc)
						if to.pnc == "" && fo.pnc == "" && to.hang == "" && fo.hang == "" && to.reqs > 0 && fo.reqs > 0 && to.bodies != fo.bodies {
							sent, class = true, "sent-bool"
						}
					}
					if !sent {
						if rejected {
							mu.Lock()
							rows = append(rows, fmt.Sprintf("%s\t%s\t%s\t%s\tvalidated, value not visible\t", dir, ck, pos.name, key))
							mu.Unlock()
						}
						continue
					}
					sentPositions++
					mu.Lock()
					rows = append(rows, fmt.Sprintf("%s\t%s\t%s\t%s\t%s\t", dir, ck, pos.name, key, class))
					mu.Unlock()
					for _, k := range r116sweepKinds() {
						if !full && k.name != "fails" && k.name != "cycle" && k.name != "func" && k.name != "large" {
							continue // default mode: one kind of each ruling
						}
						if (cell.Method == "session" || cell.Method == "sessionIntent") && strings.HasPrefix(cell.Kind, "realtime") {
							// BuildSessionConfig returns a value that the event / secret
							// encoder writes later (those cells carry the rule)
							continue
						}
						var c r111prov2Call
						pos.apply(famList, key, k.v(), &c)
						o := rig.run(cell.Kind, cell.Method, &c)
						cellsRun++
						if o.err != nil && strings.HasPrefix(o.err.Error(), "INFRA") {
							infra++
							infraBy[dir]++
							continue
						}
						bad := ""
						switch {
						case o.pnc != "" || o.hang != "":
							bad = "crash"
						case k.want == "error" && (o.err == nil || o.reqs != 0):
							bad = fmt.Sprintf("want an error and zero requests (err=%v, requests=%d)", o.err, o.reqs)
						case k.want == "omit" && pos.name == "po" && (o.reqs == 0 || o.bodies != baseFam.bodies):
							bad = fmt.Sprintf("%s member must be omitted: err=%v\n  got:  %s\n  want: %s", k.name, o.err, o.bodies, baseFam.bodies)
						}
						if bad != "" {
							// a failure under load is not a finding until it repeats
							again := 0
							for i := 0; i < 2; i++ {
								var c2 r111prov2Call
								pos.apply(famList, key, k.v(), &c2)
								o2 := rig.run(cell.Kind, cell.Method, &c2)
								if (k.want == "error" && (o2.err == nil || o2.reqs != 0) && (o2.err == nil || !strings.HasPrefix(o2.err.Error(), "INFRA"))) ||
									(k.want == "omit" && pos.name == "po" && (o2.reqs == 0 || o2.bodies != baseFam.bodies)) {
									again++
								}
							}
							if again == 2 {
								mu.Lock()
								failures = append(failures, fmt.Sprintf("%s %s %s key=%q %s: %s", dir, ck, pos.name, key, k.name, bad))
								mu.Unlock()
							}
						}
					}
				}
			}
		}
	}
	if path := os.Getenv("R116_DROPPED_TSV"); path != "" {
		sort.Strings(rows)
		_ = os.WriteFile(path, []byte("provider\tcell\tposition\tkey\tprobe\terr\n"+strings.Join(rows, "\n")+"\n"), 0o644)
	}
	t.Logf("%d positions reach a request, %d cells, %d infra errors (not counted)", sentPositions, cellsRun, infra)
	sort.Strings(failures)
	for _, f := range failures {
		if why := r116sweepExempt(f); why != "" {
			t.Logf("EXEMPT (%s): %s", why, strings.SplitN(f, "\n", 2)[0])
			continue
		}
		t.Error("CELL FAIL " + f)
	}
}

// r116sweepExempt names the findings that are safe by ruling. Nothing is
// pending: a new drop fails the table (the CR cases that used to be listed
// here, CheckMessageOptionsEncodable and the openresponses extractor, are
// fixed).
func r116sweepExempt(f string) string {
	if strings.HasPrefix(f, "alibaba ") && strings.Contains(f, ` key="user" `) {
		return "safe: TS alibaba does not read `user` at all (alibaba-chat-language-model-options.ts at cb13b44329); Go forwards it only as a string"
	}
	return ""
}

// TestR116sweepWrongTypeOptions lists the options a provider reads with one
// JSON type and silently ignores with another (no error, request unchanged).
// TS validates provider options with zod and rejects a wrong type; each row
// is a candidate for "Go must error" (decided per option against TS).
// R116_WRONGTYPE_TSV=<file> writes the rows.
func TestR116sweepWrongTypeOptions(t *testing.T) {
	out := os.Getenv("R116_WRONGTYPE_TSV")
	if out == "" {
		t.Skip("set R116_WRONGTYPE_TSV=<file> (and R116_DROPPED_ONLY=<dirs> to narrow it)")
	}
	probes := []struct {
		name string
		v    interface{}
	}{{"number", 7.0}, {"bool", true}, {"string", "R116S"}, {"array", []interface{}{"R116A"}}, {"object", map[string]interface{}{"zzz": "R116O"}}}
	only := os.Getenv("R116_DROPPED_ONLY")
	var rows []string
	for _, dir := range confRegistryDirs(t) {
		if _, ok := confProviderCtors[dir]; !ok {
			continue
		}
		if only != "" && !strings.Contains(","+only+",", ","+dir+",") {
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
		defer rig.stop()
		keys, fams := r116sweepHarvest(dir)
		famList := []string{dir}
		for _, f := range fams {
			if f != dir {
				famList = append(famList, f)
			}
		}
		seen := map[string]bool{}
		for _, cell := range cells {
			ck := cell.Kind + "/" + cell.Method
			if seen[ck] {
				continue
			}
			seen[ck] = true
			began := time.Now()
			base := rig.run(cell.Kind, cell.Method, &r111prov2Call{po: map[string]interface{}{dir: map[string]interface{}{}}})
			if base.reqs == 0 || base.pnc != "" || base.hang != "" || time.Since(began) > 1500*time.Millisecond {
				continue
			}
			for _, key := range keys {
				read := map[string]bool{}
				ignored := []string{}
				for _, p := range probes {
					o := rig.run(cell.Kind, cell.Method, &r111prov2Call{po: r116sweepPO(famList, p.v, key)})
					if o.pnc != "" || o.hang != "" {
						continue
					}
					if (o.err != nil && o.reqs == 0) || o.bodies != base.bodies {
						read[p.name] = true
					} else {
						ignored = append(ignored, p.name)
					}
				}
				if len(read) > 0 && len(ignored) > 0 {
					var rd []string
					for k := range read {
						rd = append(rd, k)
					}
					sort.Strings(rd)
					rows = append(rows, fmt.Sprintf("%s\t%s\t%s\tread=%s\tignored=%s", dir, ck, key, strings.Join(rd, ","), strings.Join(ignored, ",")))
				}
			}
		}
	}
	sort.Strings(rows)
	_ = os.WriteFile(out, []byte(strings.Join(rows, "\n")+"\n"), 0o644)
	t.Logf("%d rows", len(rows))
}

// r116rig is one provider on one fake server for a whole sweep: a new server
// per call exhausts the ephemeral ports of the machine on a table this size.
type r116rig struct {
	dir     string
	srv     *confServer
	front   *httptest.Server // answers instead of srv for providers with a reply override
	p       provider.Provider
	url     string
	alt     map[string]provider.Provider
	restore func()
}

func r116newRig(dir string) (*r116rig, error) {
	return r116newRigReply(dir, r116replies[dir])
}

// r116newRigReply is r116newRig with the given reply function in front of the
// conformance server (nil: the union JSON).
func r116newRigReply(dir string, reply func(r *http.Request, body []byte) (int, string, string, bool)) (*r116rig, error) {
	srv := newConfServer(confOK)
	rig := &r116rig{dir: dir, srv: srv}
	url := srv.URL
	if reply != nil {
		rig.front = r116newFront(srv, reply)
		url = rig.front.URL
	}
	rig.url = url
	if hosts := r116hostsOf(dir); len(hosts) > 0 {
		rig.restore = r116redirectHosts(hosts, url)
	}
	p, err := confBuild(dir, url, nil)
	if err != nil {
		rig.stop()
		return nil, err
	}
	rig.p = p
	return rig, nil
}

func (r *r116rig) stop() {
	if r.restore != nil {
		r.restore()
	}
	if r.front != nil {
		r.front.Close()
	}
	r.srv.Stop()
}

func (r *r116rig) run(kind, method string, c *r111prov2Call) (o r111prov2Out) {
	// The machine runs other test jobs: when it has no local port to give
	// ("can't assign requested address") the call is repeated, a few times,
	// before it counts as an infrastructure error.
	for attempt := 0; attempt < 6; attempt++ {
		o = r.runOnce(kind, method, c)
		if o.err == nil || !strings.HasPrefix(o.err.Error(), "INFRA") {
			return o
		}
		time.Sleep(250 * time.Millisecond)
	}
	return o
}

var r116multipartRe = regexp.MustCompile(`ai-sdk-multipart-[0-9a-f]+`)
var r116batchNameRe = regexp.MustCompile(`ai-sdk-batch-[A-Za-z0-9]+`)
var r116timeRe = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?Z`)

// r116normBodies hides what differs between two identical calls: the multipart
// boundary of the SDK, the random batch display name and the timestamps a request body carries.
func r116normBodies(s string) string {
	s = r116batchNameRe.ReplaceAllString(s, "ai-sdk-batch-NAME")
	return r116timeRe.ReplaceAllString(r116multipartRe.ReplaceAllString(s, "ai-sdk-multipart-BOUNDARY"), "TIME")
}

func (r *r116rig) runOnce(kind, method string, c *r111prov2Call) (o r111prov2Out) {
	r.srv.mu.Lock()
	r.srv.reqs = nil
	r.srv.mu.Unlock()
	pv := r.providerFor(kind)
	var m interface{}
	if pv != nil {
		m = r116model(pv, r.dir, kind)
	}
	if m == nil {
		o.err = errors.New("no model")
		return o
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	wire := ""
	o.pnc, o.hang = confGuard(method, 8*time.Second, func() {
		if lm, ok := m.(provider.LanguageModel); ok {
			opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}, ProviderOptions: c.po, Tools: c.tools}
			if c.messages != nil {
				opts.Prompt = types.Prompt{Messages: c.messages}
			}
			if method == "generate" {
				_, o.err = lm.DoGenerate(ctx, opts)
				return
			}
			st, err := lm.DoStream(ctx, opts)
			if err != nil {
				o.err = err
				return
			}
			// Read the stream to its end: a stream closed early closes its
			// connection, and a table this size then leaves thousands of
			// sockets in TIME_WAIT.
			for i := 0; i < 200; i++ {
				if ch, nerr := st.Next(); nerr != nil || ch == nil {
					break
				}
			}
			_ = st.Close()
			return
		}
		var res interface{}
		res, o.err = r116callModel(ctx, r.dir, m, confCell{Kind: kind, Method: method}, *c)
		if w, ok := res.(*r116wireOut); ok && o.err == nil {
			wire = w.text
		}
	})
	o.reqs = len(r.srv.Requests())
	o.bodies = r116normBodies(confBodies(r.srv.Requests()))
	if wire != "" {
		// a builder of a frame (WebSocket session config, client event): the
		// frame counts as the request
		o.reqs++
		o.bodies += "\nWIRE " + wire
	}
	if o.err != nil && strings.Contains(o.err.Error(), "Cannot connect") && o.reqs == 0 {
		o.err = fmt.Errorf("INFRA: %w", o.err)
	}
	return o
}

// TestR116sweepWSOptionMembers is the WebSocket twin of the table above:
// every streaming entry point of r111prov2WSEntries, every identifier-like
// string of its package as a member of providerOptions[<family>] and of
// providerOptions[<family>].streaming. Where a string probe shows in the
// dialed request (URL or headers) the member reaches the wire, and an
// unencodable one must then fail the call with zero dials.
func TestR116sweepWSOptionMembers(t *testing.T) {
	if testing.Short() || os.Getenv("R116_DROPPED_FULL") == "" {
		t.Skip("about 110 s (every identifier of 17 streaming entry points): set R116_DROPPED_FULL=1")
	}
	var failures []string
	sent := 0
	for _, e := range r111prov2WSEntries() {
		keys, fams := r116sweepHarvest(e.dir)
		famList := append([]string{e.dir}, e.keys...)
		famList = append(famList, fams...)
		shapes := []struct {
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
		for _, sh := range shapes {
			for _, key := range keys {
				o := r111prov2WSCall(e, sh.wrap("R116PROBE", key))
				if o.reqs == 0 || o.err != nil && strings.Contains(o.err.Error(), "R116PROBE") || !strings.Contains(o.bodies, "R116PROBE") {
					continue
				}
				sent++
				for _, k := range r116sweepKinds() {
					if k.want != "error" || k.name == "large" {
						continue // "large" needs the lowered work budget of the main table
					}
					bad := r111prov2WSCall(e, sh.wrap(k.v(), key))
					if bad.pnc != "" || bad.hang != "" || bad.err == nil || bad.reqs != 0 {
						failures = append(failures, fmt.Sprintf("%s/%s %s key=%q %s: want an error and zero dials (err=%v, dials=%d, panic=%q)", e.dir, e.kind, sh.name, key, k.name, bad.err, bad.reqs, bad.pnc))
					}
				}
			}
		}
	}
	t.Logf("%d websocket option positions reach the dial", sent)
	sort.Strings(failures)
	for _, f := range failures {
		t.Error("CELL FAIL " + f)
	}
}

// r116sweepRecorded reads r116dropped_positions.tsv: provider, cell, position
// and key of every position that reached a request in the last full run, at
// most 1 key per (provider, cell, position).
func r116sweepRecorded(t *testing.T) map[string][]string {
	t.Helper()
	b, err := os.ReadFile("r116dropped_positions.tsv")
	if err != nil {
		t.Fatalf("read r116dropped_positions.tsv: %v (regenerate with R116_DROPPED_FULL=1 R116_DROPPED_TSV=<file>)", err)
	}
	out := map[string][]string{}
	seenClass := map[string]bool{}
	for _, ln := range strings.Split(string(b), "\n") {
		c := strings.Split(ln, "\t")
		if len(c) < 5 || c[0] == "provider" || (c[4] != "sent" && c[4] != "sent-number" && c[4] != "sent-bool") {
			continue
		}
		k := c[0] + "|" + c[1] + "|" + c[2]
		// one key per class of option (text / object / array, number, boolean)
		if !seenClass[k+"|"+c[4]] {
			seenClass[k+"|"+c[4]] = true
			out[k] = append(out[k], c[3])
		}
	}
	if len(out) < 100 {
		t.Fatalf("r116dropped_positions.tsv has only %d (provider, cell, position) groups", len(out))
	}
	return out
}

// TestR116sweepCoverage says which providers and cells the tables above can
// exercise at all: a cell is live when the call with empty options of its
// family completes against the shared fake server and sends a request. A
// provider with no live cell is NOT covered by the generated tables.
// R116_COVERAGE_TSV=<file> writes provider, cell, status.
func TestR116sweepCoverage(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider")
	}
	var rows []string
	liveProviders, liveCells := 0, 0
	for _, dir := range confRegistryDirs(t) {
		if _, ok := confProviderCtors[dir]; !ok {
			rows = append(rows, dir+"\t-\tno constructor in conformance_build_test.go")
			continue
		}
		cells, err := r116cells(dir)
		if err != nil || len(cells) == 0 {
			rows = append(rows, fmt.Sprintf("%s\t-\tno model cells (%v)", dir, err))
			continue
		}
		rig, rerr := r116newRig(dir)
		if rerr != nil {
			rows = append(rows, fmt.Sprintf("%s\t-\tno rig (%v)", dir, rerr))
			continue
		}
		seen := map[string]bool{}
		live := 0
		for _, cell := range cells {
			ck := cell.Kind + "/" + cell.Method
			if seen[ck] {
				continue
			}
			seen[ck] = true
			began := time.Now()
			base := rig.run(cell.Kind, cell.Method, &r111prov2Call{po: map[string]interface{}{dir: map[string]interface{}{}}})
			status := "live"
			switch {
			case time.Since(began) > 1500*time.Millisecond:
				status = "vacuous: slow (waits on the fake server)"
			case base.pnc != "" || base.hang != "":
				status = "crash or hang"
			case base.reqs == 0:
				status = "vacuous: no request"
				if base.err != nil {
					status = "vacuous: " + confShort(base.err.Error())
				}
			default:
				live++
				liveCells++
			}
			rows = append(rows, fmt.Sprintf("%s\t%s\t%s", dir, ck, status))
		}
		rig.stop()
		if live > 0 {
			liveProviders++
		}
	}
	if path := os.Getenv("R116_COVERAGE_TSV"); path != "" {
		_ = os.WriteFile(path, []byte("provider\tcell\tstatus\n"+strings.Join(rows, "\n")+"\n"), 0o644)
	}
	t.Logf("%d providers with a live cell, %d live cells", liveProviders, liveCells)
	if liveProviders < 50 || liveCells < 200 {
		t.Errorf("the generated tables lost their coverage: %d providers, %d cells", liveProviders, liveCells)
	}
	// every cell is live (a provider directory x model kind with no request is
	// a cell the table cannot see: give it its input in r116cellSpecs)
	for _, r := range rows {
		if c := strings.Split(r, "\t"); len(c) == 3 && c[2] != "live" && !strings.Contains(c[2], "no constructor") {
			t.Errorf("cell %s %s is not live: %s", c[0], c[1], c[2])
		}
	}
}

// TestR116sweepFilePartThatCannotBeDecoded: a file part whose base64 string
// cannot be decoded (or an image part whose data is not decodable) must fail
// the call with zero requests, or reach the wire as given; it must never be
// replaced by empty data or dropped. The probe is the marker text inside the
// invalid base64 string. R116_FILEPART_TSV=<file> writes every row.
func TestR116sweepFilePartThatCannotBeDecoded(t *testing.T) {
	out := os.Getenv("R116_FILEPART_TSV")
	if out == "" {
		t.Skip("set R116_FILEPART_TSV=<file>")
	}
	const marker = "R116BADB64MARK"
	bad := "!!" + marker + "!!"
	parts := map[string]types.ContentPart{
		"image-datastring": types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, DataString: bad}, MediaType: "image/png"},
		"pdf-datastring":   types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, DataString: bad}, MediaType: "application/pdf", Filename: "a.pdf"},
		// the control: the same parts with valid base64 (marker below). A
		// provider that drops these too is dropping an unsupported part, a
		// different class.
		"image-valid": types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, DataString: "UjExNkdPT0RNQVJL"}, MediaType: "image/png"},
		"pdf-valid":   types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, DataString: "UjExNkdPT0RNQVJL"}, MediaType: "application/pdf", Filename: "a.pdf"},
	}
	var rows []string
	for _, dir := range confRegistryDirs(t) {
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
		seen := map[string]bool{}
		for _, cell := range cells {
			ck := cell.Kind + "/" + cell.Method
			if !strings.HasPrefix(cell.Kind, "language") || seen[ck] {
				continue
			}
			seen[ck] = true
			for name, part := range parts {
				c := r111prov2Call{messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}, part}}}}
				o := rig.run(cell.Kind, cell.Method, &c)
				verdict := "ok"
				mk := marker
				if strings.HasSuffix(name, "-valid") {
					mk = "UjExNkdPT0RNQVJL"
				}
				switch {
				case o.pnc != "":
					verdict = "PANIC"
				case o.reqs > 0 && o.err == nil && !strings.Contains(o.bodies, mk):
					verdict = "DROPPED-OR-REPLACED"
				case o.reqs > 0 && o.err == nil:
					verdict = "sent-as-given"
				case o.reqs == 0 && o.err != nil:
					verdict = "error"
				case o.reqs > 0 && o.err != nil && !strings.Contains(o.bodies, mk):
					verdict = "request-sent-without-it-then-error"
				}
				rows = append(rows, fmt.Sprintf("%s\t%s\t%s\t%s\t%d", dir, ck, name, verdict, o.reqs))
			}
		}
		rig.stop()
	}
	sort.Strings(rows)
	_ = os.WriteFile(out, []byte(strings.Join(rows, "\n")+"\n"), 0o644)
}
