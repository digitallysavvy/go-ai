// Command sitediff is the stage-1 proof tool of the analyzers: it compares
// what the line-keyed scans of pkg/internal/registrylint and
// pkg/internal/guard enumerate (their tables, and the hit dumps their Dump
// tests write) with what the analyzers see, and audits every "safe" row of
// the caller-code tables against the computed reachability.
//
//	go run ./pkg/internal/analyzers/cmd/sitediff -r118 r118.tsv -r119 r119.tsv -r117cb r117cb.tsv
//
// The dumps come from (registrylint) R118_CALLERSWEEP_OUT=... go test -run
// TestR118callersweepDump, R119_TYPEDSCAN_OUT=... -run TestR119harnesstypedDump,
// R117_CBSWEEP_OUT=... -run TestR117harnessCallbackOnSDKGoroutine.
package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/analyzers"
)

func main() {
	r118 := flag.String("r118", "", "r118callersweep dump")
	r119 := flag.String("r119", "", "r119harnesstyped dump")
	r117cb := flag.String("r117cb", "", "r117harnesscb dump")
	host := flag.Bool("host", false, "host variant only")
	flag.Parse()
	cfg := analyzers.LoadConfig{}
	if *host {
		cfg.Variants = []analyzers.Variant{}
		cfg.NoCensus = true
	}
	prog, err := analyzers.Load(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	d := analyzers.NewDiff(prog, filepath.Join(prog.Root, "pkg", "internal", "analyzers", "tables"))
	reg := filepath.Join(prog.Root, "pkg", "internal", "registrylint")

	fmt.Println("## D1 differential: every site of the old scans is seen")
	// starts: the r120 area enumeration (every go / AfterFunc / one-argument
	// .Go in non-test pkg/ code, third_party and testdata excluded)
	starts := astStarts(prog.Root)
	lost := 0
	for _, s := range starts {
		if !d.HasStartAt(s) {
			lost++
			fmt.Println("  LOST start:", s)
		}
	}
	fmt.Printf("  r120goroutinearea starts (go / AfterFunc / .Go(f), AST): %d old, %d seen, %d lost\n", len(starts), len(starts)-lost, lost)

	// r117coregoroutine rows: file, function, ordinal (#async for AfterFunc / Go)
	cg := readTSV(filepath.Join(reg, "r117coregoroutine.tsv"))
	cgPos := r117cgPositions(prog.Root)
	seen, safeCG := 0, 0
	var audit []string
	for _, r := range cg {
		k := r[0] + "\t" + r[1] + "\t" + r[2]
		pos, ok := cgPos[k]
		v := ""
		if ok {
			v = d.VerdictAt(pos)
		}
		if v != "" {
			seen++
		} else {
			fmt.Println("  LOST r117coregoroutine row:", k)
		}
		if strings.HasPrefix(r[3], "safe") {
			safeCG++
			audit = append(audit, fmt.Sprintf("r117coregoroutine\t%s:%s#%s\t%s\t%s", r[0], r[1], r[2], v, d.DetailAt(pos)))
		}
	}
	fmt.Printf("  r117coregoroutine rows: %d, seen %d\n", len(cg), seen)

	// r120cleanup rows
	cl := readTSV(filepath.Join(reg, "r120cleanup.tsv"))
	clSeen := 0
	for _, r := range cl {
		if d.HasKindInFunc("cleanup", r[0], r[1]) {
			clSeen++
		} else {
			fmt.Println("  LOST r120cleanup row:", r[0], r[1], r[2])
		}
	}
	fmt.Printf("  r120cleanup rows: %d, seen %d\n", len(cl), clSeen)

	// callee rows of the typed / untyped caller-code scans
	type tab struct {
		name, file, dump string
		keyCol, lineCol  int
	}
	var calleeAudit []string
	for _, t := range []tab{
		{"r118callersweep", "r118callersweep.tsv", *r118, 0, 1},
		{"r119harnesstyped", "r119harnesstyped.tsv", *r119, 0, 1},
		{"r117harnesscb", "r117harnesscb.tsv", *r117cb, 0, 2},
	} {
		lines := map[string][]int{}
		if t.dump != "" {
			for _, r := range readTSV(t.dump) {
				if r[0] == "key" || len(r) <= t.lineCol {
					continue
				}
				n, _ := strconv.Atoi(r[t.lineCol])
				lines[r[0]] = append(lines[r[0]], n)
			}
		}
		rows := readTSV(filepath.Join(reg, t.file))
		seenN, unseen := 0, 0
		for _, r := range rows {
			key := r[0]
			file := key[:strings.Index(key, ":")]
			ls := lines[key]
			if len(ls) == 0 {
				fmt.Printf("  %s row %s: no hit in the dump (stale at base?)\n", t.name, key)
			}
			verdict, detail := d.AuditLines(file, ls)
			if verdict == "NOT-REACHED" || verdict == "" {
				unseen++
				fmt.Printf("  UNSEEN %s row %s (lines %v)\n", t.name, key, ls)
			} else {
				seenN++
			}
			if r[1] == "safe" {
				calleeAudit = append(calleeAudit, fmt.Sprintf("%s\t%s\t%s\t%s", t.name, key, verdict, detail))
			}
		}
		fmt.Printf("  %s rows: %d, seen (the analyzers reach the callee's body) %d, unseen %d\n", t.name, len(rows), seenN, unseen)
	}

	// isolated_sites.tsv: file, function (decl name), reason
	iso := readTSV(filepath.Join(prog.Root, "pkg", "internal", "guard", "isolated_sites.tsv"))
	isoSeen := 0
	for _, r := range iso {
		if r[0] == "file" {
			continue
		}
		if d.HasKindInDeclName("iso", strings.TrimPrefix(r[0], "../../../"), r[1]) {
			isoSeen++
		} else {
			fmt.Println("  LOST isolated row:", r[0], r[1])
		}
	}
	fmt.Printf("  isolated_sites rows: %d, seen %d\n", len(iso)-1, isoSeen)

	// allowTerminal entries of guard/lint_test.go
	src, _ := os.ReadFile(filepath.Join(prog.Root, "pkg", "internal", "guard", "lint_test.go"))
	at := regexp.MustCompile(`"\.\./\.\./\.\./([^":]+):([A-Za-z_]+)":`).FindAllStringSubmatch(string(src), -1)
	atSeen := 0
	for _, m := range at {
		if d.HasKindInDeclName("guard", m[1], m[2]) || d.HasKindInDeclName("defer", m[1], m[2]) {
			atSeen++
		} else {
			fmt.Println("  LOST allowTerminal entry:", m[1], m[2])
		}
	}
	fmt.Printf("  guard allowTerminal entries: %d, seen %d\n", len(at), atSeen)

	fmt.Println()
	fmt.Println("## D2 audit: computed verdict of every safe row")
	all := append(audit, calleeAudit...)
	counts := map[string]int{}
	for _, a := range all {
		f := strings.Split(a, "\t")
		counts[f[2]]++
		fmt.Println("  " + a)
	}
	fmt.Printf("  safe rows audited: %d (r117coregoroutine %d); by verdict: %v\n", len(all), safeCG, counts)
}

func readTSV(p string) [][]string {
	b, err := os.ReadFile(p)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	var out [][]string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) == "" || strings.HasPrefix(l, "#") {
			continue
		}
		out = append(out, strings.Split(l, "\t"))
	}
	return out
}

func asyncCall(c *ast.CallExpr) bool {
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	return sel.Sel.Name == "AfterFunc" || (sel.Sel.Name == "Go" && len(c.Args) == 1)
}

func walkPkg(root string, fn func(rel string, fset *token.FileSet, f *ast.File)) {
	fset := token.NewFileSet()
	_ = filepath.WalkDir(filepath.Join(root, "pkg"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == "third_party" || d.Name() == "testdata") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		fn(filepath.ToSlash(rel), fset, f)
		return nil
	})
}

// astStarts: file:line:col of every start the r120 area lint counts.
func astStarts(root string) []string {
	var out []string
	walkPkg(root, func(rel string, fset *token.FileSet, f *ast.File) {
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.GoStmt:
				p := fset.Position(x.Pos())
				out = append(out, rel+":"+strconv.Itoa(p.Line)+":"+strconv.Itoa(p.Column))
			case *ast.CallExpr:
				if asyncCall(x) {
					p := fset.Position(x.Pos())
					out = append(out, rel+":"+strconv.Itoa(p.Line)+":"+strconv.Itoa(p.Column))
				}
			}
			return true
		})
	})
	sort.Strings(out)
	return out
}

func recvName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.StarExpr:
		return recvName(x.X)
	case *ast.IndexExpr:
		return recvName(x.X)
	case *ast.IndexListExpr:
		return recvName(x.X)
	case *ast.Ident:
		return x.Name
	}
	return "?"
}

// r117cgPositions replays r117coregoroutine's numbering: key file \t fn \t n.
func r117cgPositions(root string) map[string]string {
	out := map[string]string{}
	walkPkg(root, func(rel string, fset *token.FileSet, f *ast.File) {
		for _, decl := range f.Decls {
			name := "<var>"
			if fd, ok := decl.(*ast.FuncDecl); ok {
				name = fd.Name.Name
				if fd.Recv != nil && len(fd.Recv.List) > 0 {
					name = recvName(fd.Recv.List[0].Type) + "." + name
				}
			}
			n, na := 0, 0
			ast.Inspect(decl, func(node ast.Node) bool {
				switch x := node.(type) {
				case *ast.GoStmt:
					n++
					p := fset.Position(x.Pos())
					out[rel+"\t"+name+"\t"+strconv.Itoa(n)] = rel + ":" + strconv.Itoa(p.Line) + ":" + strconv.Itoa(p.Column)
				case *ast.CallExpr:
					if asyncCall(x) {
						na++
						p := fset.Position(x.Pos())
						out[rel+"\t"+name+"#async\t"+strconv.Itoa(na)] = rel + ":" + strconv.Itoa(p.Line) + ":" + strconv.Itoa(p.Column)
					}
				}
				return true
			})
		}
	})
	return out
}
