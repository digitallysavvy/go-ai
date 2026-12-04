package registrylint

// Fail-open lint (round 116, class "a decision that guards something answers
// allow / skip the check / no rule for an input it does not recognise").
//
// The property: an unrecognised or unreadable input to a guard must deny or
// return an error, never allow. Values that plainly mean "no rule configured"
// (nil, absent key) keep meaning that.
//
// This lint scans the production Go files under pkg/ with go/ast. A "guard"
// is a top-level function or method (closures count as their enclosing
// declaration) whose name matches failopenGuardName, or that sits in a file
// whose path matches failopenGuardPath. In a guard it reports, per
// (file, function, kind):
//
//	typeswitch   a type switch with no `default:`, or whose `default:` has no
//	             deny (a return of false / a non-nil error / a panic / a
//	             continue / break out of the guard)
//	assert       `if v, ok := x.(T); ok { ... }` with no else branch
//	prefix       strings.HasPrefix / HasSuffix / Contains used in a guard
//	exactcase    a string compared with == / != / switch-case to a literal
//	             in a function that never normalises case or space
//	errfall      `if err != nil { ... }` whose body cannot leave the function
//	             or loop, after a call to a guard-named function, and a bare
//	             call statement / blank assignment of a validator-named call
//
// and, in every function of pkg/ (guard or not):
//
//	lookup       `if v, ok := m[k]; ok {...}` in a guard with no else and no
//	             denying fall-through (an absent key must mean "no rule")
//	gatecall     (every function) the result of a call is the condition of an
//	             `if` whose body, or whose fall-through after an early
//	             return, reaches a sink: tool execution, a process, a dial or
//	             request, a file write or removal, an environment read. This
//	             finds guards the name vocabulary missed.
//	hmackey      (every function) an hmac.New call: an empty key is a key
//	             anyone knows, so the caller must refuse it first
//	ipparse      (every function) a net.ParseIP / net.ParseCIDR / netip.Parse*
//	             call: its nil / error result must deny, never skip
//
// The scan is syntactic: golang.org/x/tools (go/packages) is not a dependency,
// and go/types over the whole module needs compiled export data for every
// package (internal/warnscan does that for one package at a time), so the
// result-use kind approximates "bool result gates a sink" by shape.
//
// Every hit must be a row of failopen.tsv (file, function, kind, reason it
// is safe). A row that matches no hit is stale and fails too. The defects the
// sweep found were fixed, so they do not appear in the table.
//
// failopen.tsv columns (tab separated, "#" starts a comment line):
//
//	file <TAB> function <TAB> kind <TAB> reason

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const failopenTable = "failopen.tsv"

var failopenGuardSeg = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`allow allowed allowlist allowlisted deny denied denylist approve approved approval approvals permit permitted permission permissions
		protect protected safe safely unsafe strict enabled disabled verify verified verification authorize authorise authorized authorised
		auth authenticate authenticated block blocked blocklist forbid forbidden trust trusted untrusted sandbox sandboxed private ssrf signature hmac redirect issuer audience
		policy readonly writable guard reject accept supported restrict restricted loopback localhost insecure secure expired
		csrf nonce pkce grant consent confirm elicit elicitation whitelist blacklist needs ask mutating destructive dangerous filter filtering active inactive origin same cross sanitize sanitise redact`) {
		failopenGuardSeg[w] = true
	}
}

var failopenCamel = regexp.MustCompile(`[A-Z]+[a-z0-9]*|[a-z0-9]+`)

func failopenGuardNameOK(name string) bool {
	for _, seg := range failopenCamel.FindAllString(name, -1) {
		if failopenGuardSeg[strings.ToLower(seg)] {
			return true
		}
	}
	return false
}

var failopenGuardPath = regexp.MustCompile(`(^|/)[^/]*(ssrf|download|validate_download|validate_url|approval|permission|sandbox|auth|signature|guard|policy|protect|allow|redirect|origin)[^/]*\.go$`)
var failopenNormalise = regexp.MustCompile(`ToLower|ToUpper|EqualFold|TrimSpace|ToTitle|Fold`)

type failopenHit struct {
	file, fn, kind string
	line           int
	detail         string
}

func failopenFuncName(fd *ast.FuncDecl) string { return ptrloopsFuncName(fd) }

func failopenTerminates(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt, *ast.BranchStmt:
			found = true
		case *ast.CallExpr:
			if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "panic" {
				found = true
			}
			if se, ok := x.Fun.(*ast.SelectorExpr); ok {
				if p, ok := se.X.(*ast.Ident); ok && (p.Name == "os" && se.Sel.Name == "Exit" || p.Name == "log" && strings.HasPrefix(se.Sel.Name, "Fatal")) {
					found = true
				}
			}
		}
		return !found
	})
	return found
}

// failopenNegative lists the name segments of a guard whose `true` answer
// restricts (isDenied, isBlocked, needsApproval, isProtected): its permissive
// answer is false, the opposite of an allow-style guard.
var failopenNegative = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`deny denied denylist block blocked blocklist forbid forbidden unsafe protect protected needs approval approve
		private loopback localhost dangerous mutating destructive untrusted insecure expired reject rejected restrict restricted readonly blacklist`) {
		failopenNegative[w] = true
	}
}

func failopenNegativeName(name string) bool {
	for _, seg := range failopenCamel.FindAllString(name, -1) {
		if failopenNegative[strings.ToLower(seg)] {
			return true
		}
	}
	return false
}

// failopenRestrictiveResult reports whether a return result is the
// restrictive answer: `false` for an allow-style guard, `true` for a
// restrict-style one, or a non-nil error value.
func failopenRestrictiveResult(r ast.Expr, neg bool) bool {
	switch x := r.(type) {
	case *ast.Ident:
		if x.Name == "false" {
			return !neg
		}
		if x.Name == "true" {
			return neg
		}
		return x.Name != "nil" && strings.HasPrefix(strings.ToLower(x.Name), "err")
	case *ast.CallExpr:
		n := strings.ToLower(failopenCallName(x))
		return strings.Contains(n, "err") || strings.Contains(n, "new") || strings.Contains(n, "den") || strings.Contains(n, "reject")
	case *ast.SelectorExpr:
		return strings.HasPrefix(strings.ToLower(x.Sel.Name), "err") || strings.Contains(strings.ToLower(x.Sel.Name), "den")
	case *ast.UnaryExpr, *ast.CompositeLit:
		return false
	}
	return false
}

// failopenDenies reports whether a statement list denies: it contains a
// restrictive return or a panic.
func failopenDenies(body []ast.Stmt, neg bool) bool {
	b := &ast.BlockStmt{List: body}
	deny := false
	ast.Inspect(b, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "panic" {
				deny = true
			}
		case *ast.ReturnStmt:
			for _, r := range x.Results {
				if failopenRestrictiveResult(r, neg) {
					deny = true
				}
			}
		}
		return !deny
	})
	return deny
}

// failopenTailDenies reports whether the statements after index i of list
// end in a restrictive return (the fall-through of a switch or an if).
func failopenTailDenies(list []ast.Stmt, i int, neg bool) bool {
	for _, st := range list[i+1:] {
		if rs, ok := st.(*ast.ReturnStmt); ok {
			for _, r := range rs.Results {
				if failopenRestrictiveResult(r, neg) {
					return true
				}
			}
			return false
		}
		if es, ok := st.(*ast.ExprStmt); ok {
			if c, ok := es.X.(*ast.CallExpr); ok {
				if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "panic" {
					return true
				}
			}
		}
	}
	return false
}

func failopenIsOKCond(e ast.Expr, ok string) bool {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name == ok
	case *ast.BinaryExpr:
		if x.Op == token.LAND {
			return failopenIsOKCond(x.X, ok) || failopenIsOKCond(x.Y, ok)
		}
	case *ast.ParenExpr:
		return failopenIsOKCond(x.X, ok)
	}
	return false
}

func failopenCallName(c *ast.CallExpr) string {
	switch f := c.Fun.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		return f.Sel.Name
	}
	return ""
}

var failopenValidator = regexp.MustCompile(`(?i)^(validate|verify|check|authori[sz]e|approve|ensure|assert|enforce|require|guard)`)

// failopenSecurityWords are the string values that name a security decision
// or mode. A literal outside this set (a type discriminator such as "text")
// is not a security enum.
var failopenSecurityWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`deny denied allow allowed ask approve approved approval reject rejected block blocked bypass readonly read-only plan
		acceptedits auto default strict safe unsafe none on off true false yes no enabled disabled never always untrusted on-request on-failure
		danger-full-access workspace-write full-access dont-ask dontask bypasspermissions bypass-permissions yolo manual automatic required optional
		public private protected loopback https http http2 ftp file data javascript blob`) {
		failopenSecurityWords[w] = true
	}
}

func failopenStrLit(e ast.Expr) bool {
	bl, ok := e.(*ast.BasicLit)
	if !ok || bl.Kind != token.STRING {
		return false
	}
	v := strings.Trim(bl.Value, "\"`")
	return failopenSecurityWords[strings.ToLower(v)]
}

var failopenStdPkgs = map[string]bool{"strings": true, "bytes": true, "errors": true, "fmt": true, "os": true, "filepath": true, "path": true, "reflect": true,
	"json": true, "strconv": true, "regexp": true, "sort": true, "time": true, "url": true, "http": true, "context": true, "utf8": true, "unicode": true,
	"slices": true, "maps": true, "math": true, "sync": true, "atomic": true, "net": true, "io": true, "bufio": true, "hex": true, "base64": true, "types": true,
	"providerutils": true, "jsonstr": true, "cycleguard": true, "ast": true, "token": true, "testing": true, "runtime": true, "exec": true, "log": true}

var failopenBuiltin = map[string]bool{"len": true, "cap": true, "make": true, "new": true, "append": true, "copy": true, "delete": true, "panic": true, "recover": true,
	"string": true, "int": true, "int64": true, "float64": true, "bool": true, "byte": true, "rune": true, "min": true, "max": true, "close": true}

// failopenSinks are the calls a guard exists to gate: tool execution, a
// process, a network dial or request, a file write or removal, a credential
// read.
var failopenSinks = map[string]bool{"Execute": true, "ExecuteTool": true, "Run": true, "Exec": true, "Command": true, "CommandContext": true, "Dial": true,
	"DialContext": true, "Do": true, "WriteFile": true, "Remove": true, "RemoveAll": true, "Rename": true, "ReadFile": true, "Getenv": true, "LookupEnv": true,
	"OpenFile": true, "NewRequest": true, "NewRequestWithContext": true}

func failopenGateCallees(cond ast.Expr) []string {
	var out []string
	ast.Inspect(cond, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			switch f := x.Fun.(type) {
			case *ast.Ident:
				if !failopenBuiltin[f.Name] {
					out = append(out, f.Name)
				}
			case *ast.SelectorExpr:
				if id, ok := f.X.(*ast.Ident); ok && failopenStdPkgs[id.Name] {
					return true
				}
				out = append(out, f.Sel.Name)
			}
		}
		return true
	})
	return out
}

func failopenHasSink(nodes ...ast.Node) bool {
	found := false
	for _, n := range nodes {
		if n == nil {
			continue
		}
		ast.Inspect(n, func(x ast.Node) bool {
			if c, ok := x.(*ast.CallExpr); ok && failopenSinks[failopenCallName(c)] {
				found = true
			}
			return !found
		})
	}
	return found
}

// failopenNormInfo is the flow of normalised values in one function body
// (round 119: ordered; round 118 kept one scope range per name). Every
// declaration (:=, var, a parameter, a range variable, a closure parameter) and
// every assignment is an event with the position where it takes effect and
// whether its value is normalised. A name is normalised at a comparison when
// the latest declaration in scope before it holds a normalised value and no
// raw assignment followed it; a normalised assignment counts only in a block
// that contains the comparison. The same name raw in another block, in a
// closure that redeclares it, or after a raw reassignment is not mistaken for
// the normalised one. A normaliser held in a variable (a method value
// `f := strings.ToLower`) is called by that name.
type failopenNormEvent struct {
	name   string
	pos    token.Pos
	scope  [2]token.Pos
	norm   bool
	define bool
}

type failopenNormInfo struct {
	events []failopenNormEvent
	funcs  map[string]bool // names bound to a normaliser function value
}

func (n failopenNormInfo) hasNormaliseCall(e ast.Node) bool {
	found := false
	ast.Inspect(e, func(x ast.Node) bool {
		if c, ok := x.(*ast.CallExpr); ok {
			if failopenNormalise.MatchString(failopenCallName(c)) {
				found = true
			}
			if id, ok := c.Fun.(*ast.Ident); ok && n.funcs[id.Name] {
				found = true
			}
		}
		return !found
	})
	return found
}

// operandNormalised reports whether every part of the operand is normalised: a
// normalising call, a call whose arguments all are, a concatenation or slice of
// normalised parts, a string literal, or a name whose value is normalised where
// the operand stands.
func (n failopenNormInfo) operandNormalised(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return n.operandNormalised(x.X)
	case *ast.BasicLit:
		return x.Kind == token.STRING
	case *ast.CallExpr:
		if failopenNormalise.MatchString(failopenCallName(x)) {
			return true
		}
		if id, ok := x.Fun.(*ast.Ident); ok && n.funcs[id.Name] {
			return true
		}
		if len(x.Args) == 0 {
			return false
		}
		for _, a := range x.Args {
			if !n.operandNormalised(a) {
				return false
			}
		}
		return true
	case *ast.BinaryExpr:
		return x.Op == token.ADD && n.operandNormalised(x.X) && n.operandNormalised(x.Y)
	case *ast.SliceExpr:
		return n.operandNormalised(x.X)
	case *ast.IndexExpr:
		return n.operandNormalised(x.X)
	}
	name := types.ExprString(e)
	var decl *failopenNormEvent
	for i := range n.events {
		ev := &n.events[i]
		if ev.name == name && ev.define && ev.pos < e.Pos() && e.Pos() >= ev.scope[0] && e.End() <= ev.scope[1] {
			if decl == nil || ev.pos >= decl.pos {
				decl = ev
			}
		}
	}
	state, from := false, token.Pos(0)
	if decl != nil {
		state, from = decl.norm, decl.pos
	}
	for i := range n.events {
		ev := &n.events[i]
		if ev.name != name || ev.define || ev.pos <= from || ev.pos >= e.Pos() {
			continue
		}
		if !ev.norm {
			state = false
		} else if e.Pos() >= ev.scope[0] && e.End() <= ev.scope[1] {
			state = true
		}
	}
	return state
}

func failopenNormalisedNames(body *ast.BlockStmt, params ...*ast.FieldList) failopenNormInfo {
	info := failopenNormInfo{funcs: map[string]bool{}}
	isNormFn := func(e ast.Expr) bool {
		switch x := e.(type) {
		case *ast.SelectorExpr:
			return failopenNormalise.MatchString(x.Sel.Name)
		case *ast.Ident:
			return failopenNormalise.MatchString(x.Name) || info.funcs[x.Name]
		}
		return false
	}
	addParams := func(fl *ast.FieldList, scope ast.Node) {
		if fl == nil {
			return
		}
		for _, f := range fl.List {
			for _, nm := range f.Names {
				info.events = append(info.events, failopenNormEvent{name: nm.Name, pos: scope.Pos(), scope: [2]token.Pos{scope.Pos(), scope.End()}, define: true})
			}
		}
	}
	for _, fl := range params {
		addParams(fl, body)
	}
	var stack []ast.Node
	ast.Inspect(body, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		// the scope of a declaration: the innermost enclosing block, or the whole
		// statement when it is the init of an if / for / switch or a range clause
		scopeOf := func() ast.Node {
			for i := len(stack) - 1; i >= 0; i-- {
				switch st := stack[i].(type) {
				case *ast.IfStmt:
					if st.Init == n {
						return st
					}
				case *ast.ForStmt:
					if st.Init == n {
						return st
					}
				case *ast.SwitchStmt:
					if st.Init == n {
						return st
					}
				case *ast.TypeSwitchStmt:
					if st.Init == n || st.Assign == n {
						return st
					}
				case *ast.BlockStmt:
					return st
				case *ast.CaseClause:
					return st
				case *ast.CommClause:
					return st
				}
			}
			return body
		}
		emit := func(name string, at token.Pos, scope ast.Node, norm, define bool) {
			info.events = append(info.events, failopenNormEvent{name: name, pos: at, scope: [2]token.Pos{scope.Pos(), scope.End()}, norm: norm, define: define})
		}
		switch x := n.(type) {
		case *ast.FuncLit:
			addParams(x.Type.Params, x.Body)
			addParams(x.Type.Results, x.Body)
		case *ast.AssignStmt:
			define := x.Tok == token.DEFINE
			// a value takes effect at the end of its statement: its own right
			// hand side still sees the name as it was
			if len(x.Lhs) == len(x.Rhs) {
				for i, l := range x.Lhs {
					if isNormFn(x.Rhs[i]) {
						info.funcs[types.ExprString(l)] = true
					}
					emit(types.ExprString(l), x.End(), scopeOf(), info.operandNormalised(x.Rhs[i]), define)
				}
			} else if len(x.Rhs) == 1 {
				norm := info.operandNormalised(x.Rhs[0])
				for _, l := range x.Lhs {
					emit(types.ExprString(l), x.End(), scopeOf(), norm, define)
				}
			}
		case *ast.ValueSpec:
			if len(x.Names) == len(x.Values) {
				for i, nm := range x.Names {
					if isNormFn(x.Values[i]) {
						info.funcs[nm.Name] = true
					}
					emit(nm.Name, x.End(), scopeOf(), info.operandNormalised(x.Values[i]), true)
				}
			} else {
				for _, nm := range x.Names {
					emit(nm.Name, x.End(), scopeOf(), false, true)
				}
			}
		case *ast.RangeStmt:
			norm := info.operandNormalised(x.X)
			if x.Key != nil {
				emit(types.ExprString(x.Key), x.X.End(), x, norm, x.Tok == token.DEFINE)
			}
			if x.Value != nil {
				emit(types.ExprString(x.Value), x.X.End(), x, norm, x.Tok == token.DEFINE)
			}
		}
		stack = append(stack, n)
		return true
	})
	return info
}

func failopenFile(fset *token.FileSet, f *ast.File, rel string) []failopenHit {
	var out []failopenHit
	pathGuard := failopenGuardPath.MatchString(rel)
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		fn := failopenFuncName(fd)
		guard := pathGuard || failopenGuardNameOK(fd.Name.Name)
		add := func(pos token.Pos, kind, detail string) {
			out = append(out, failopenHit{file: rel, fn: fn, kind: kind, line: fset.Position(pos).Line, detail: detail})
		}
		// Round 118: exactcase judges the comparison, not the function. A
		// compared operand is normalised when it contains a normalising call
		// or is a name / selector assigned (anywhere in the function) from one.
		normInfo := failopenNormalisedNames(fd.Body, fd.Type.Params, fd.Type.Results)
		operandNormalised := normInfo.operandNormalised
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok {
				if se, ok := c.Fun.(*ast.SelectorExpr); ok {
					if p, ok := se.X.(*ast.Ident); ok && p.Name == "hmac" && se.Sel.Name == "New" {
						add(c.Pos(), "hmackey", "hmac.New: an empty key must be refused before signing or verifying")
					}
					if p, ok := se.X.(*ast.Ident); ok && (p.Name == "net" && (se.Sel.Name == "ParseIP" || se.Sel.Name == "ParseCIDR") || p.Name == "netip" && strings.HasPrefix(se.Sel.Name, "Parse")) {
						add(c.Pos(), "ipparse", p.Name+"."+se.Sel.Name)
					}
				}
			}
			if !guard {
				return true
			}
			if x, ok := n.(*ast.TypeAssertExpr); ok {
				if id, ok := x.Type.(*ast.Ident); ok && id.Name == "bool" {
					add(x.Pos(), "boolany", "")
				}
			}
			switch x := n.(type) {
			case *ast.CallExpr:
				if se, ok := x.Fun.(*ast.SelectorExpr); ok {
					if p, ok := se.X.(*ast.Ident); ok && p.Name == "strings" {
						switch se.Sel.Name {
						case "HasPrefix", "HasSuffix", "Contains", "ContainsAny":
							add(x.Pos(), "prefix", "strings."+se.Sel.Name)
						}
					}
				}
			case *ast.BinaryExpr:
				// a literal, or a normalising call of literals only (round 119:
				// x == strings.ToLower("DENY") still compares x raw)
				isLit := func(e ast.Expr) bool {
					if failopenStrLit(e) {
						return true
					}
					c, ok := e.(*ast.CallExpr)
					if !ok || !failopenNormalise.MatchString(failopenCallName(c)) || len(c.Args) == 0 {
						return false
					}
					for _, a := range c.Args {
						if !failopenStrLit(a) {
							return false
						}
					}
					return true
				}
				// both operands non-literal (round 119): the same normalisation
				// judgement for each; one normalised and the other raw compares
				// a case-folded value with an exact one
				constLike := func(e ast.Expr) bool {
					switch v := e.(type) {
					case *ast.BasicLit:
						return true
					case *ast.Ident:
						return v.Name == "nil" || v.Name == "true" || v.Name == "false"
					}
					return false
				}
				// evidence: the normalised side calls a normaliser or is a name
				// assigned from one (len(x) of a trimmed value is no evidence of
				// a string comparison)
				evidence := func(e ast.Expr) bool {
					if !operandNormalised(e) {
						return false
					}
					if normInfo.hasNormaliseCall(e) {
						return true
					}
					switch e.(type) {
					case *ast.Ident, *ast.SelectorExpr:
						return true
					}
					return false
				}
				if (x.Op == token.EQL || x.Op == token.NEQ) && !isLit(x.X) && !isLit(x.Y) && !constLike(x.X) && !constLike(x.Y) &&
					(evidence(x.X) && !operandNormalised(x.Y) || evidence(x.Y) && !operandNormalised(x.X)) {
					add(x.Pos(), "exactcase", "")
				}
				if (x.Op == token.EQL || x.Op == token.NEQ) && (isLit(x.X) != isLit(x.Y)) {
					operand := x.X
					if isLit(x.X) {
						operand = x.Y
					}
					if !operandNormalised(operand) {
						add(x.Pos(), "exactcase", "")
					}
				}
			case *ast.SwitchStmt:
				if x.Tag != nil && !operandNormalised(x.Tag) {
					for _, s := range x.Body.List {
						for _, e := range s.(*ast.CaseClause).List {
							if failopenStrLit(e) {
								add(x.Pos(), "exactcase", "switch")
								return true
							}
						}
					}
				}
			case *ast.ExprStmt:
				if c, ok := x.X.(*ast.CallExpr); ok && failopenValidator.MatchString(failopenCallName(c)) {
					add(x.Pos(), "errfall", "result dropped: "+failopenCallName(c))
				}
			case *ast.AssignStmt:
				if len(x.Rhs) == 1 {
					if c, ok := x.Rhs[0].(*ast.CallExpr); ok && failopenValidator.MatchString(failopenCallName(c)) {
						blank := true
						for _, l := range x.Lhs {
							if id, ok := l.(*ast.Ident); !ok || id.Name != "_" {
								blank = false
							}
						}
						if blank {
							add(x.Pos(), "errfall", "blank assign: "+failopenCallName(c))
						}
					}
				}
			}
			return true
		})
		// gatecall: the result of a call is the condition that gates a sink.
		{
			seenGate := map[string]bool{}
			gate := func(list []ast.Stmt) {
				for i, st := range list {
					ifs, ok := st.(*ast.IfStmt)
					if !ok {
						continue
					}
					callees := failopenGateCallees(ifs.Cond)
					if len(callees) == 0 {
						continue
					}
					sink := failopenHasSink(ifs.Body, ifs.Else)
					if !sink && failopenTerminates(ifs.Body) && ifs.Else == nil {
						for _, rest := range list[i+1:] {
							sink = sink || failopenHasSink(rest)
						}
					}
					if !sink {
						continue
					}
					for _, c := range callees {
						if !seenGate[c] {
							seenGate[c] = true
							add(ifs.Pos(), "gatecall", c)
						}
					}
				}
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.BlockStmt:
					gate(x.List)
				case *ast.CaseClause:
					gate(x.Body)
				}
				return true
			})
		}
		if guard {
			neg := failopenNegativeName(fd.Name.Name)
			check := func(list []ast.Stmt) {
				for i, st := range list {
					switch x := st.(type) {
					case *ast.TypeSwitchStmt:
						var def *ast.CaseClause
						for _, s := range x.Body.List {
							if cc := s.(*ast.CaseClause); cc.List == nil {
								def = cc
							}
						}
						switch {
						case def == nil && !failopenTailDenies(list, i, neg):
							add(x.Pos(), "typeswitch", "no default")
						case def != nil && !failopenDenies(def.Body, neg):
							add(x.Pos(), "typeswitch", "default permissive")
						}
					case *ast.SwitchStmt:
						if x.Tag == nil {
							continue
						}
						lit := false
						var def *ast.CaseClause
						for _, s := range x.Body.List {
							cc := s.(*ast.CaseClause)
							if cc.List == nil {
								def = cc
							}
							for _, e := range cc.List {
								if bl, ok := e.(*ast.BasicLit); ok && bl.Kind == token.STRING {
									lit = true
								}
							}
						}
						if !lit {
							continue
						}
						switch {
						case def == nil && !failopenTailDenies(list, i, neg):
							add(x.Pos(), "valueswitch", "no default")
						case def != nil && !failopenDenies(def.Body, neg):
							add(x.Pos(), "valueswitch", "default permissive")
						}
					case *ast.IfStmt:
						if as, ok := x.Init.(*ast.AssignStmt); ok && len(as.Lhs) == 2 && len(as.Rhs) == 1 {
							if _, ok := as.Rhs[0].(*ast.IndexExpr); ok {
								if id, ok := as.Lhs[1].(*ast.Ident); ok && failopenIsOKCond(x.Cond, id.Name) && x.Else == nil && !failopenTailDenies(list, i, neg) {
									add(x.Pos(), "lookup", "")
								}
							}
							if _, ok := as.Rhs[0].(*ast.TypeAssertExpr); ok {
								if id, ok := as.Lhs[1].(*ast.Ident); ok && failopenIsOKCond(x.Cond, id.Name) && x.Else == nil && !failopenTailDenies(list, i, neg) {
									add(x.Pos(), "assert", "")
								}
							}
						}
					}
				}
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.BlockStmt:
					check(x.List)
				case *ast.CaseClause:
					check(x.Body)
				case *ast.CommClause:
					check(x.Body)
				}
				return true
			})
		}
		if guard {
			// error path of a guard that cannot leave the function
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				ifs, ok := n.(*ast.IfStmt)
				if !ok {
					return true
				}
				be, ok := ifs.Cond.(*ast.BinaryExpr)
				if !ok || be.Op != token.NEQ {
					return true
				}
				if id, ok := be.Y.(*ast.Ident); !ok || id.Name != "nil" {
					return true
				}
				x, ok := be.X.(*ast.Ident)
				if !ok || !strings.HasPrefix(x.Name, "err") {
					return true
				}
				if !failopenTerminates(ifs.Body) {
					add(ifs.Pos(), "errfall", "error branch does not leave")
				}
				return true
			})
		}
	}
	return out
}

func failopenScan(root string) ([]failopenHit, error) {
	var out []failopenHit
	fset := token.NewFileSet()
	base := filepath.Join(root, "pkg")
	err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "node_modules" || strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		out = append(out, failopenFile(fset, f, filepath.ToSlash(rel))...)
		return nil
	})
	return out, err
}

func TestFailopenDump(t *testing.T) {
	out := os.Getenv("FAILOPEN_DUMP")
	if out == "" {
		t.Skip()
	}
	hits, err := failopenScan(fmtvaluesRoot())
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].file != hits[j].file {
			return hits[i].file < hits[j].file
		}
		return hits[i].line < hits[j].line
	})
	var sb strings.Builder
	for _, h := range hits {
		fmt.Fprintf(&sb, "%s:%d\t%s\t%s\t%s\n", h.file, h.line, h.fn, h.kind, h.detail)
	}
	_ = os.WriteFile(out, []byte(sb.String()), 0o644)
}

type failopenRow struct {
	file, fn, kind, reason string
	line                   int
}

func failopenReadTable(t *testing.T) []failopenRow {
	t.Helper()
	b, err := os.ReadFile(failopenTable)
	if err != nil {
		t.Fatalf("read %s: %v", failopenTable, err)
	}
	var rows []failopenRow
	for i, ln := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(ln) == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		c := strings.Split(ln, "\t")
		if len(c) != 4 || strings.TrimSpace(c[3]) == "" {
			t.Fatalf("%s:%d: want 4 tab separated columns (file, function, kind, reason: not empty), got %q", failopenTable, i+1, ln)
		}
		rows = append(rows, failopenRow{file: c[0], fn: c[1], kind: c[2], reason: c[3], line: i + 1})
	}
	return rows
}

func failopenCheck(t rlT, hits []failopenHit, rows []failopenRow) {
	t.Helper()
	listed := map[string]bool{}
	for _, r := range rows {
		k := r.file + "\t" + r.fn + "\t" + r.kind
		if listed[k] {
			t.Errorf("%s:%d: duplicate row for %s %s %s", failopenTable, r.line, r.file, r.fn, r.kind)
		}
		listed[k] = true
	}
	used := map[string]bool{}
	seen := map[string]bool{}
	for _, h := range hits {
		k := h.file + "\t" + h.fn + "\t" + h.kind
		used[k] = true
		if !listed[k] && !seen[k] {
			seen[k] = true
			t.Errorf("%s:%d: fail-open candidate in %s (%s %s): a guard must deny an input it does not recognise. Make the unrecognised case deny / return an error with a test, or list (file, function, kind) in %s with the reason it is safe",
				h.file, h.line, h.fn, h.kind, h.detail, failopenTable)
		}
	}
	for _, r := range rows {
		if !used[r.file+"\t"+r.fn+"\t"+r.kind] {
			t.Errorf("%s:%d: stale row %s %s %s: no such hit any more (delete it)", failopenTable, r.line, r.file, r.fn, r.kind)
		}
	}
}

func TestFailopenGuardsDenyOrAreListed(t *testing.T) {
	hits, err := failopenScan(fmtvaluesRoot())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	rlRequireAtLeast(t, "failopen", "fail-open candidate", len(hits), 50)
	rows := failopenReadTable(t)
	rlRequireAtLeast(t, "failopen table "+failopenTable, "row", len(rows), 50)
	failopenCheck(t, hits, rows)
}

// TestFailopenScannerSeesEveryShape proves each kind fires on a synthetic
// guard and stays quiet on its fixed form, so an edit of the detector cannot
// silently stop it from seeing a class member.
func TestFailopenScannerSeesEveryShape(t *testing.T) {
	const bad = `package p

import ("crypto/hmac"; "crypto/sha256"; "net"; "strings")

func isAllowed(v interface{}) bool {
	switch x := v.(type) {
	case string:
		return x == "ok"
	}
	return true
}
func isAllowedDefault(v interface{}) bool {
	switch v.(type) {
	case string:
		return true
	default:
		return true
	}
}
func allowMode(mode string) bool {
	switch mode {
	case "strict":
		return false
	}
	return true
}
func allowAssert(v interface{}) bool {
	if s, ok := v.(string); ok {
		return s == "x"
	}
	return true
}
func allowPrefix(h string) bool { return strings.HasPrefix(h, "https://good") }
func allowCase(m string) bool   { return m == "Deny" }
// round 118: the function normalises ANOTHER operand; the raw comparison of the scheme must still be seen
func allowMixed(u, host string) bool {
	if strings.EqualFold(host, "x") {
		return true
	}
	return u == "https"
}
func allowFlag(v interface{}) bool { b, _ := v.(bool); return b }
func allowIP(h string) bool { ip := net.ParseIP(h); return ip == nil }
func verifySig(err error) {
	if err != nil {
		println("ignored")
	}
}
func checkIt() { validateThing() }
func sign(k []byte) { _ = hmac.New(sha256.New, k) }
func allowLookup(m map[string]bool, k string) bool {
	if v, ok := m[k]; ok {
		return v
	}
	return true
}
func runIt(x string) {
	if mystery(x) {
		runner.Run(x)
	}
}
`
	const fixed = `package p

import ("errors"; "strings")

func isAllowed(v interface{}) bool {
	switch x := v.(type) {
	case string:
		return x == "ok"
	}
	return false
}
func isAllowedDefault(v interface{}) bool {
	switch v.(type) {
	case string:
		return true
	default:
		return false
	}
}
func allowMixedFixed(u, host string) bool {
	s := strings.TrimSpace(u)
	if strings.EqualFold(host, "x") {
		return true
	}
	return strings.ToLower(s) == "https" || s == "http"
}
func allowMode(mode string) error {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "strict":
		return nil
	}
	return errors.New("unknown mode")
}
func isDenied(v interface{}) bool {
	switch v.(type) {
	case string:
		return false
	}
	return true
}
`
	count := func(src, rel string) map[string]int {
		f, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]int{}
		for _, h := range failopenFile(token.NewFileSet(), f, "pkg/x/"+rel) {
			out[h.kind]++
		}
		return out
	}
	got := count(bad, "bad.go")
	for _, kind := range []string{"typeswitch", "valueswitch", "assert", "prefix", "exactcase", "boolany", "ipparse", "errfall", "hmackey", "lookup", "gatecall"} {
		if got[kind] == 0 {
			t.Errorf("detector does not see kind %q on the synthetic bad guard (saw %v)", kind, got)
		}
	}
	if got["exactcase"] < 2 {
		t.Errorf("exactcase: want the plain case and the raw comparison next to a normalised other operand, saw %d", got["exactcase"])
	}
	if got["typeswitch"] < 2 {
		t.Errorf("typeswitch: want the no-default and the permissive-default form, saw %d", got["typeswitch"])
	}
	if hits := count(fixed, "fixed.go"); len(hits) != 0 {
		t.Errorf("detector reports the fixed forms: %v", hits)
	}
}
