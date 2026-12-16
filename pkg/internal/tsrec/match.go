package tsrec

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// Undefined is the JS undefined (a missing property, an absent value).
type Undefined struct{}

// ErrVal is an error value as the recorder writes it ($error).
type ErrVal struct {
	Name, Message string
	Fields        map[string]interface{}
}

// RegexVal is a RegExp.
type RegexVal struct{ Source, Flags string }

// Asym is an asymmetric matcher (expect.objectContaining ...).
type Asym struct {
	Kind    string
	Sample  interface{}
	Cls     string
	Inverse bool
}

// SetVal / MapVal / DateVal / URLVal / FnVal / Opaque are the other recorder forms.
type (
	SetVal  struct{ Items []interface{} }
	MapVal  struct{ Entries [][2]interface{} }
	DateVal string
	URLVal  string
	FnVal   struct {
		Name string
		Spy  bool
	}
	Opaque struct{ Kind string }
)

// Unsupported marks a check the runner cannot evaluate. It is a failure of
// the case (never a skip): the caller reports it as such.
type Unsupported struct{ Why string }

func (u *Unsupported) Error() string { return "unsupported: " + u.Why }

// Mismatch is a failed assertion.
type Mismatch struct{ Msg string }

func (m *Mismatch) Error() string { return m.Msg }

// IsUnsupported reports whether err is an Unsupported error.
func IsUnsupported(err error) bool {
	var u *Unsupported
	return errors.As(err, &u)
}

func unsupported(f string, a ...interface{}) error { return &Unsupported{cycleguard.Sprintf(f, a...)} }
func mismatch(f string, a ...interface{}) error    { return &Mismatch{cycleguard.Sprintf(f, a...)} }

// Got is what the Go side produced for the value an assertion received.
type Got struct {
	Value interface{}
	// Err is set when the unit threw (or the promise rejected).
	Err error
}

// Decode turns the recorder's JSON forms into the value model above.
func Decode(v interface{}) interface{} {
	switch x := v.(type) {
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = Decode(e)
		}
		return out
	case map[string]interface{}:
		if d, ok := decodeMarker(x); ok {
			return d
		}
		out := make(map[string]interface{}, len(x))
		for k, e := range x {
			out[k] = Decode(e)
		}
		return out
	}
	return v
}

func decodeMarker(m map[string]interface{}) (interface{}, bool) {
	has := func(k string) bool { _, ok := m[k]; return ok }
	switch {
	case len(m) == 1 && has("$undefined"):
		return Undefined{}, true
	case len(m) == 1 && has("$num"):
		s, _ := m["$num"].(string)
		switch s {
		case "NaN":
			return math.NaN(), true
		case "Infinity":
			return math.Inf(1), true
		case "-Infinity":
			return math.Inf(-1), true
		}
	case has("$bytes") && (len(m) == 1 || (len(m) == 2 && has("type"))):
		s, _ := m["$bytes"].(string)
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return &Opaque{"bad-bytes"}, true
		}
		return b, true
	case len(m) == 1 && has("$date"):
		s, _ := m["$date"].(string)
		return DateVal(s), true
	case len(m) == 1 && has("$url"):
		s, _ := m["$url"].(string)
		return URLVal(s), true
	case len(m) == 1 && has("$regexp"):
		r, _ := m["$regexp"].(map[string]interface{})
		src, _ := r["source"].(string)
		fl, _ := r["flags"].(string)
		return &RegexVal{src, fl}, true
	case len(m) == 1 && has("$error"):
		r, _ := m["$error"].(map[string]interface{})
		e := &ErrVal{Fields: map[string]interface{}{}}
		e.Name, _ = r["name"].(string)
		e.Message, _ = r["message"].(string)
		for k, f := range r {
			if k != "name" && k != "message" {
				e.Fields[k] = Decode(f)
			}
		}
		return e, true
	case has("$asym"):
		a := &Asym{}
		a.Kind, _ = m["$asym"].(string)
		a.Sample = Decode(m["sample"])
		a.Cls, _ = m["cls"].(string)
		a.Inverse, _ = m["inverse"].(bool)
		return a, true
	case len(m) == 1 && has("$set"):
		l, _ := m["$set"].([]interface{})
		return &SetVal{Items: Decode(l).([]interface{})}, true
	case len(m) == 1 && has("$map"):
		l, _ := m["$map"].([]interface{})
		mv := &MapVal{}
		for _, e := range l {
			p, _ := e.([]interface{})
			if len(p) == 2 {
				mv.Entries = append(mv.Entries, [2]interface{}{Decode(p[0]), Decode(p[1])})
			}
		}
		return mv, true
	case has("$fn"):
		n, _ := m["name"].(string)
		sp, _ := m["spy"].(bool)
		return &FnVal{n, sp}, true
	case len(m) == 1 && has("$call"):
		return &Opaque{"call"}, true
	case has("$trunc"), has("$stream"), has("$blob"), has("$circular"), has("$symbol"):
		for k := range m {
			if strings.HasPrefix(k, "$") {
				return &Opaque{k[1:]}, true
			}
		}
	}
	return nil, false
}

// FromGo converts a Go value to the model: JSON round trip for structs and
// maps, []byte kept, errors turned into ErrVal. The result is a fresh tree
// (or a decoded one), so the matchers that walk it cannot meet a loop. A map
// or slice that holds itself (or nests past cycleguard.MaxDepth) becomes
// Opaque "cyclic"; the JSON round trip goes through the checked door.
func FromGo(v interface{}) interface{} {
	return fromGo(v, cycleguard.New())
}

func fromGo(v interface{}, p *cycleguard.Path) interface{} {
	switch v.(type) {
	case []interface{}, map[string]interface{}:
		ref, err := p.Enter(v)
		if err != nil {
			return &Opaque{"cyclic"}
		}
		defer p.Leave(ref)
	}
	switch x := v.(type) {
	case nil:
		return nil
	case Undefined, []byte, string, bool, float64, URLVal, DateVal, *RegexVal:
		return x
	case *ErrVal:
		return x
	case error:
		// A Go error type may name its TS class through ErrorName().
		name := "Error"
		if n, ok := x.(interface{ ErrorName() string }); ok && n.ErrorName() != "" {
			name = n.ErrorName()
		}
		return &ErrVal{Name: name, Message: x.Error(), Fields: map[string]interface{}{}}
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = fromGo(e, p)
		}
		return out
	case map[string]interface{}:
		out := make(map[string]interface{}, len(x))
		for k, e := range x {
			out[k] = fromGo(e, p)
		}
		return out
	}
	b, err := jsonstr.StdMarshal(v)
	if err != nil {
		return &Opaque{"unmarshalable"}
	}
	var out interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		return &Opaque{"unmarshalable"}
	}
	return out
}

func isNum(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	}
	return 0, false
}

func isObj(v interface{}) bool {
	_, ok := v.(map[string]interface{})
	return ok
}

// sameValue is JS Object.is / === on primitives; objects cannot be compared by identity.
func sameValue(a, b interface{}) (bool, error) {
	if x, ok := isNum(a); ok {
		y, ok2 := isNum(b)
		if !ok2 {
			return false, nil
		}
		if math.IsNaN(x) && math.IsNaN(y) {
			return true, nil
		}
		return x == y, nil
	}
	switch a.(type) {
	case nil, string, bool, Undefined:
		return reflect.DeepEqual(a, b), nil
	case DateVal, URLVal:
		return false, unsupported("identity of %T", a)
	}
	return false, unsupported("toBe / === on a %T (object identity is not in a recording)", a)
}

type eqMode struct{ strict bool }

// equals is toEqual (strict false) / toStrictEqual (strict true) of received
// a against expected b, with asymmetric matchers on b.
func equals(a, b interface{}, m eqMode) (bool, error) {
	if as, ok := b.(*Asym); ok {
		return asymMatch(as, a, m)
	}
	if _, ok := a.(*Asym); ok {
		return false, unsupported("asymmetric matcher on the received side")
	}
	if o, ok := a.(*Opaque); ok {
		return false, unsupported("received value is %s", o.Kind)
	}
	if o, ok := b.(*Opaque); ok {
		return false, unsupported("expected value is %s", o.Kind)
	}
	if f, ok := a.(*FnVal); ok {
		return false, unsupported("function value %s", f.Name)
	}
	if f, ok := b.(*FnVal); ok {
		return false, unsupported("function value %s", f.Name)
	}
	if x, ok := isNum(a); ok {
		y, ok2 := isNum(b)
		return ok2 && (x == y || (math.IsNaN(x) && math.IsNaN(y))), nil
	}
	// A Go nil slice or map is a JSON null: where the TS side holds an empty
	// array or object, null is its Go form (not under toStrictEqual).
	if a == nil && !m.strict {
		switch y := b.(type) {
		case []interface{}:
			return len(y) == 0, nil
		case map[string]interface{}:
			return len(y) == 0, nil
		}
	}
	switch x := a.(type) {
	case nil, string, bool:
		return reflect.DeepEqual(a, b), nil
	case Undefined:
		_, ok := b.(Undefined)
		return ok, nil
	case []byte:
		y, ok := b.([]byte)
		return ok && bytes.Equal(x, y), nil
	case DateVal:
		y, ok := b.(DateVal)
		return ok && x == y, nil
	case URLVal:
		y, ok := b.(URLVal)
		return ok && x == y, nil
	case *RegexVal:
		y, ok := b.(*RegexVal)
		return ok && *x == *y, nil
	case *ErrVal:
		y, ok := b.(*ErrVal)
		return ok && x.Name == y.Name && x.Message == y.Message, nil
	case *SetVal:
		y, ok := b.(*SetVal)
		if !ok || len(x.Items) != len(y.Items) {
			return false, nil
		}
		for _, xi := range x.Items {
			found := false
			for _, yi := range y.Items {
				if eq, err := equals(xi, yi, m); err != nil {
					return false, err
				} else if eq {
					found = true
					break
				}
			}
			if !found {
				return false, nil
			}
		}
		return true, nil
	case []interface{}:
		y, ok := b.([]interface{})
		if !ok || len(x) != len(y) {
			return false, nil
		}
		for i := range x {
			if eq, err := equals(x[i], y[i], m); err != nil || !eq {
				return false, err
			}
		}
		return true, nil
	case map[string]interface{}:
		y, ok := b.(map[string]interface{})
		if !ok {
			return false, nil
		}
		keys := map[string]bool{}
		for k := range x {
			keys[k] = true
		}
		for k := range y {
			keys[k] = true
		}
		for k := range keys {
			xv, xo := x[k]
			yv, yo := y[k]
			if !xo {
				xv = Undefined{}
			}
			if !yo {
				yv = Undefined{}
			}
			if eq, err := equals(xv, yv, m); err != nil || !eq {
				return false, err
			}
		}
		return true, nil
	}
	return false, unsupported("cannot compare %T", a)
}

func asymMatch(as *Asym, got interface{}, m eqMode) (bool, error) {
	ok, err := asymMatchRaw(as, got, m)
	if err != nil {
		return false, err
	}
	if as.Inverse {
		return !ok, nil
	}
	return ok, nil
}

func asymMatchRaw(as *Asym, got interface{}, m eqMode) (bool, error) {
	switch as.Kind {
	case "Anything":
		_, undef := got.(Undefined)
		return got != nil && !undef, nil
	case "Any":
		switch as.Cls {
		case "String":
			_, ok := got.(string)
			return ok, nil
		case "Number":
			_, ok := isNum(got)
			return ok, nil
		case "Boolean":
			_, ok := got.(bool)
			return ok, nil
		case "Object":
			return isObj(got) || reflect.TypeOf(got) == reflect.TypeOf([]interface{}{}), nil
		case "Array":
			_, ok := got.([]interface{})
			return ok, nil
		case "Function":
			_, ok := got.(*FnVal)
			return ok, nil
		case "Uint8Array":
			_, ok := got.([]byte)
			return ok, nil
		}
		return false, unsupported("expect.any(%s)", as.Cls)
	case "StringContaining":
		s, ok := got.(string)
		sub, _ := as.Sample.(string)
		return ok && strings.Contains(s, sub), nil
	case "StringMatching":
		s, ok := got.(string)
		if !ok {
			return false, nil
		}
		rx, err := compileJS(as.Sample)
		if err != nil {
			return false, err
		}
		return rx.MatchString(s), nil
	case "ArrayContaining":
		arr, ok := got.([]interface{})
		want, _ := as.Sample.([]interface{})
		if !ok {
			return false, nil
		}
		for _, w := range want {
			found := false
			for _, g := range arr {
				if eq, err := equals(g, w, m); err != nil {
					return false, err
				} else if eq {
					found = true
					break
				}
			}
			if !found {
				return false, nil
			}
		}
		return true, nil
	case "ObjectContaining":
		obj, ok := got.(map[string]interface{})
		if e, isErr := got.(*ErrVal); isErr {
			obj, ok = errAsMap(e), true
		}
		want, _ := as.Sample.(map[string]interface{})
		if !ok {
			return false, nil
		}
		for k, w := range want {
			g, present := obj[k]
			if !present {
				g = Undefined{}
			}
			if eq, err := equals(g, w, m); err != nil || !eq {
				return false, err
			}
		}
		return true, nil
	}
	return false, unsupported("asymmetric matcher %s", as.Kind)
}

func errAsMap(e *ErrVal) map[string]interface{} {
	m := map[string]interface{}{"name": e.Name, "message": e.Message}
	for k, v := range e.Fields {
		m[k] = v
	}
	return m
}

func compileJS(v interface{}) (*regexp.Regexp, error) {
	var src, flags string
	switch x := v.(type) {
	case *RegexVal:
		src, flags = x.Source, x.Flags
	case string:
		src = regexp.QuoteMeta(x)
		if s, ok := v.(string); ok {
			src = regexp.QuoteMeta(s)
		}
	default:
		return nil, unsupported("pattern %T", v)
	}
	pre := ""
	for _, f := range flags {
		switch f {
		case 'i', 'm', 's':
			pre += string(f)
		case 'g', 'u', 'y', 'd':
		default:
			return nil, unsupported("regexp flag %c", f)
		}
	}
	if pre != "" {
		src = "(?" + pre + ")" + src
	}
	rx, err := regexp.Compile(src)
	if err != nil {
		return nil, unsupported("regexp %q is not RE2: %v", src, err)
	}
	return rx, nil
}

func truthy(v interface{}) bool {
	switch x := v.(type) {
	case nil, Undefined:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case float64:
		return x != 0 && !math.IsNaN(x)
	}
	return true
}

func lengthOf(v interface{}) (int, bool) {
	switch x := v.(type) {
	case string:
		return len([]rune(x)), true // JS counts UTF-16 units; runes agree below U+FFFF
	case []interface{}:
		return len(x), true
	case []byte:
		return len(x), true
	}
	return 0, false
}

// subset is toMatchObject: every property of want is in got (recursively).
func subset(got, want interface{}) (bool, error) {
	if as, ok := want.(*Asym); ok {
		return asymMatch(as, got, eqMode{})
	}
	switch w := want.(type) {
	case map[string]interface{}:
		if e, isErr := got.(*ErrVal); isErr {
			got = errAsMap(e)
		}
		g, ok := got.(map[string]interface{})
		if !ok {
			return false, nil
		}
		for k, wv := range w {
			gv, present := g[k]
			if !present {
				gv = Undefined{}
			}
			if ok, err := subset(gv, wv); err != nil || !ok {
				return false, err
			}
		}
		return true, nil
	case []interface{}:
		g, ok := got.([]interface{})
		if !ok || len(g) != len(w) {
			return false, nil
		}
		for i := range w {
			if ok, err := subset(g[i], w[i]); err != nil || !ok {
				return false, err
			}
		}
		return true, nil
	}
	return equals(got, want, eqMode{})
}

func getPath(v interface{}, path []string) (interface{}, bool) {
	for _, p := range path {
		switch x := v.(type) {
		case map[string]interface{}:
			n, ok := x[p]
			if !ok {
				return nil, false
			}
			v = n
		case []interface{}:
			var i int
			if _, err := fmt.Sscanf(p, "%d", &i); err != nil || i < 0 || i >= len(x) {
				return nil, false
			}
			v = x[i]
		default:
			return nil, false
		}
	}
	return v, true
}

func splitPath(v interface{}) ([]string, bool) {
	switch x := v.(type) {
	case string:
		x = strings.NewReplacer("[", ".", "]", "").Replace(x)
		return strings.Split(strings.TrimPrefix(x, "."), "."), true
	case []interface{}:
		var out []string
		for _, e := range x {
			switch s := e.(type) {
			case string:
				out = append(out, s)
			case float64:
				out = append(out, fmt.Sprint(int(s)))
			default:
				return nil, false
			}
		}
		return out, true
	}
	return nil, false
}

// Check evaluates one recorded assertion against what the Go side produced
// for the value the assertion received. The expected arguments are the ones
// the TS test wrote; nothing here reads the recorded TS received value except
// for snapshot matchers, whose expected text is the TS snapshot itself and is
// compared through the value TS produced from it (documented in match_test.go
// and the pilot report).
func Check(a tsfixture.RecAssertion, got Got) error {
	exp := make([]interface{}, len(a.Expected))
	for i, e := range a.Expected {
		exp[i] = Decode(e)
	}
	neg := false
	rejects, resolves := false, false
	for _, m := range a.Mods {
		switch m {
		case "not":
			neg = !neg
		case "rejects":
			rejects = true
		case "resolves":
			resolves = true
		default:
			return unsupported("modifier %s", m)
		}
	}
	if !SupportedMatchers[a.Matcher] {
		return unsupported("matcher %s", a.Matcher)
	}
	if a.Spy {
		return unsupported("spy matcher %s", a.Matcher)
	}
	isThrow := strings.HasPrefix(a.Matcher, "toThrow")
	if isThrow || rejects {
		if rejects && !isThrow {
			if got.Err == nil {
				return mismatch("%s: the promise resolved, TS expected it to reject", a.Matcher)
			}
			return checkValue(a.Matcher, neg, FromGo(got.Err), exp, a)
		}
		return checkThrow(neg, got, exp)
	}
	if got.Err != nil {
		if resolves {
			return mismatch("%s: the call rejected with %v", a.Matcher, got.Err)
		}
		return mismatch("%s: the unit returned an error: %v", a.Matcher, got.Err)
	}
	return checkValue(a.Matcher, neg, FromGo(got.Value), exp, a)
}

func checkThrow(neg bool, got Got, exp []interface{}) error {
	threw := got.Err != nil
	if !threw {
		if neg {
			return nil
		}
		return mismatch("toThrow: nothing was thrown")
	}
	msg := got.Err.Error()
	var ok bool
	switch {
	case len(exp) == 0:
		ok = true
	default:
		switch e := exp[0].(type) {
		case string:
			ok = strings.Contains(msg, e)
		case *RegexVal:
			rx, err := compileJS(e)
			if err != nil {
				return err
			}
			ok = rx.MatchString(msg)
		case *ErrVal:
			ok = msg == e.Message
		case *Asym:
			var err error
			ok, err = asymMatch(e, &ErrVal{Name: "Error", Message: msg, Fields: map[string]interface{}{}}, eqMode{})
			if err != nil {
				return err
			}
		case *FnVal:
			return unsupported("toThrow(%s): error classes are not in a recording", e.Name)
		default:
			return unsupported("toThrow argument %T", exp[0])
		}
	}
	if ok == neg {
		if neg {
			return mismatch("not.toThrow: thrown %q matches", msg)
		}
		return mismatch("toThrow: thrown %q does not match %s", msg, show(exp[0]))
	}
	return nil
}

func show(v interface{}) string {
	b, err := jsonstr.StdMarshal(v)
	if err != nil {
		return cycleguard.Sprintf("%v", v)
	}
	s := string(b)
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}

func checkValue(matcher string, neg bool, r interface{}, exp []interface{}, a tsfixture.RecAssertion) error {
	var ok bool
	var err error
	arg := func(n int) (interface{}, error) {
		if len(exp) < n+1 {
			return nil, unsupported("%s needs %d argument(s)", matcher, n+1)
		}
		return exp[n], nil
	}
	switch matcher {
	case "toBe":
		var e interface{}
		if e, err = arg(0); err == nil {
			ok, err = sameValue(r, e)
		}
	case "toEqual", "toStrictEqual":
		var e interface{}
		if e, err = arg(0); err == nil {
			ok, err = equals(r, e, eqMode{strict: matcher == "toStrictEqual"})
		}
	case "toBeUndefined":
		_, ok = r.(Undefined)
	case "toBeDefined":
		_, u := r.(Undefined)
		ok = !u
	case "toBeNull":
		ok = r == nil
	case "toBeTruthy":
		ok = truthy(r)
	case "toBeFalsy":
		ok = !truthy(r)
	case "toBeNaN":
		f, isN := isNum(r)
		ok = isN && math.IsNaN(f)
	case "toContain":
		var e interface{}
		if e, err = arg(0); err != nil {
			break
		}
		switch x := r.(type) {
		case string:
			s, isS := e.(string)
			ok = isS && strings.Contains(x, s)
		case []interface{}:
			for _, el := range x {
				var same bool
				if same, err = sameValue(el, e); err != nil {
					break
				}
				if same {
					ok = true
					break
				}
			}
		default:
			err = unsupported("toContain on %T", r)
		}
	case "toContainEqual":
		var e interface{}
		if e, err = arg(0); err != nil {
			break
		}
		x, isA := r.([]interface{})
		if !isA {
			err = unsupported("toContainEqual on %T", r)
			break
		}
		for _, el := range x {
			var eq bool
			if eq, err = equals(el, e, eqMode{}); err != nil {
				break
			}
			if eq {
				ok = true
				break
			}
		}
	case "toHaveLength":
		var e interface{}
		if e, err = arg(0); err != nil {
			break
		}
		n, has := lengthOf(r)
		w, _ := isNum(e)
		ok = has && float64(n) == w
	case "toMatchObject":
		var e interface{}
		if e, err = arg(0); err == nil {
			ok, err = subset(r, e)
		}
	case "toBeGreaterThan", "toBeGreaterThanOrEqual", "toBeLessThan", "toBeLessThanOrEqual":
		var e interface{}
		if e, err = arg(0); err != nil {
			break
		}
		x, o1 := isNum(r)
		y, o2 := isNum(e)
		if !o1 || !o2 {
			err = unsupported("%s on non-numbers", matcher)
			break
		}
		switch matcher {
		case "toBeGreaterThan":
			ok = x > y
		case "toBeGreaterThanOrEqual":
			ok = x >= y
		case "toBeLessThan":
			ok = x < y
		default:
			ok = x <= y
		}
	case "toBeCloseTo":
		var e interface{}
		if e, err = arg(0); err != nil {
			break
		}
		x, o1 := isNum(r)
		y, o2 := isNum(e)
		digits := 2.0
		if len(exp) > 1 {
			digits, _ = isNum(exp[1])
		}
		ok = o1 && o2 && math.Abs(x-y) < math.Pow(10, -digits)/2
	case "toMatch":
		var e interface{}
		if e, err = arg(0); err != nil {
			break
		}
		s, isS := r.(string)
		if !isS {
			ok = false
			break
		}
		if es, isStr := e.(string); isStr {
			ok = strings.Contains(s, es)
			break
		}
		var rx *regexp.Regexp
		if rx, err = compileJS(e); err == nil {
			ok = rx.MatchString(s)
		}
	case "toHaveProperty":
		var e interface{}
		if e, err = arg(0); err != nil {
			break
		}
		path, valid := splitPath(e)
		if !valid {
			err = unsupported("toHaveProperty path %T", e)
			break
		}
		v, present := getPath(r, path)
		ok = present
		if present && len(exp) > 1 {
			ok, err = equals(v, exp[1], eqMode{})
		}
	case "toBeTypeOf":
		var e interface{}
		if e, err = arg(0); err != nil {
			break
		}
		want, _ := e.(string)
		ok = jsTypeof(r) == want
	case "toBeInstanceOf":
		var e interface{}
		if e, err = arg(0); err != nil {
			break
		}
		f, isF := e.(*FnVal)
		if !isF {
			err = unsupported("toBeInstanceOf argument %T", e)
			break
		}
		ok, err = instanceOf(r, f.Name)
	case "toMatchInlineSnapshot", "toMatchSnapshot":
		// The snapshot text is the TS test's own expectation. TS's received
		// value passed it, so Go must produce that same value: compare with
		// the value the TS run received.
		if len(exp) > 0 {
			if _, isStr := exp[0].(string); !isStr {
				err = unsupported("%s with property matchers", matcher)
				break
			}
		}
		if matcher == "toMatchSnapshot" && (a.Snapshot == nil || a.Snapshot.Missing) {
			err = unsupported("snapshot text missing")
			break
		}
		want := Decode(a.Received)
		ok, err = equals(r, want, eqMode{})
	default:
		err = unsupported("matcher %s", matcher)
	}
	if err != nil {
		return err
	}
	if ok == neg {
		return mismatch("%s%s: received %s; expected %s%s", map[bool]string{true: "not.", false: ""}[neg], matcher, show(r), show(exp), debugTypes(r))
	}
	return nil
}

func jsTypeof(v interface{}) string {
	switch v.(type) {
	case nil:
		return "object"
	case Undefined:
		return "undefined"
	case bool:
		return "boolean"
	case string:
		return "string"
	case float64:
		return "number"
	case *FnVal:
		return "function"
	}
	return "object"
}

func instanceOf(v interface{}, class string) (bool, error) {
	switch class {
	case "Array":
		_, ok := v.([]interface{})
		return ok, nil
	case "Object":
		_, ok := v.(map[string]interface{})
		return ok, nil
	case "Uint8Array":
		_, ok := v.([]byte)
		return ok, nil
	case "Error":
		_, ok := v.(*ErrVal)
		return ok, nil
	case "String", "Number", "Boolean":
		return false, nil // primitives are not instances
	case "Date":
		_, ok := v.(DateVal)
		return ok, nil
	case "URL":
		_, ok := v.(URLVal)
		return ok, nil
	}
	return false, unsupported("toBeInstanceOf(%s)", class)
}

// SortedKeys is a helper for deterministic reports.
func SortedKeys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func debugTypes(v interface{}) string {
	if os.Getenv("TSREC_DEBUG") == "" {
		return ""
	}
	return cycleguard.Sprintf(" [%#v]", v)
}
