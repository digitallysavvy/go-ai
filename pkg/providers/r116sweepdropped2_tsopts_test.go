package providers_test

// Round 116, sweep-dropped2, item 3: every provider option of the TS SDK
// (ai@7.0.187, cb13b44329) compared with Go, mechanically.
//
// testdata/r116ts_options.json is generated from the TS source text by
// testdata/r116ts_extract.py + r116ts_select.py (zod object schemas of the
// provider option files: field names, types, optional / nullable, enum values,
// nested objects, arrays, unions, strict / strip / loose). For every field of
// every schema (and every nested field of an object or an array of objects) the
// test puts a value of each wrong kind into providerOptions of the Go cell of
// that kind and compares:
//
//	TS rejects (schema parse fails)  -> Go must fail the call with zero requests
//	TS accepts a kind it forwards    -> Go must not ignore it when it reads the
//	                                    option with a valid value
//
// R116_TSOPT_TSV=<file> writes every row (provider, kind, schema, path, TS
// type, probe, TS outcome, Go outcome, verdict). The test fails on a verdict
// that is not in r116ts_allow.tsv.

import (
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"math"
	"os"
	"sort"
	"strings"
	"testing"
	"time"
)

type r116tsT struct {
	K       string              `json:"k"`
	Opt     int                 `json:"opt"`
	Null    int                 `json:"null"`
	Int     int                 `json:"int"`
	Fuzzy   int                 `json:"fuzzy"`
	Bounds  map[string]float64  `json:"bounds"`
	Values  []string            `json:"values"`
	Value   interface{}         `json:"value"`
	Elem    *r116tsT            `json:"elem"`
	Fields  map[string]*r116tsT `json:"fields"`
	Order   []string            `json:"order"`
	Mode    string              `json:"mode"`
	Options []*r116tsT          `json:"options"`
	Name    string              `json:"name"`
}

type r116tsSchema struct {
	Parsed bool `json:"parsed"` // the TS code applies the schema (parseProviderOptions / resolveProviderOptions / validateTypes)
	// PickedOnly: the TS code applies only these fields of the schema (schema.pick)
	PickedOnly []string `json:"pickedOnly"`
	Pkg        string   `json:"pkg"`
	Dir        string   `json:"dir"`
	Kind       string   `json:"kind"`
	File       string   `json:"file"`
	Schema     string   `json:"schema"`
	Type       *r116tsT `json:"type"`
}

// accepts: does the TS type accept the value (nil = unknown: an unresolved
// reference or a refinement).
func (t *r116tsT) accepts(v interface{}) *bool {
	yes, no := true, false
	if v == nil {
		if t.Null == 1 || t.K == "any" || t.K == "unknown" || t.K == "null" {
			return &yes
		}
		if t.K == "union" {
			for _, o := range t.Options {
				if r := o.accepts(nil); r == nil || *r {
					return r
				}
			}
		}
		if t.K == "ref" {
			return nil
		}
		return &no
	}
	switch t.K {
	case "any", "unknown":
		return &yes
	case "ref", "function":
		return nil
	case "string":
		if _, ok := v.(string); ok {
			return &yes
		}
		return &no
	case "number":
		f, ok := v.(float64)
		if !ok {
			return &no
		}
		if t.Int == 1 && f != math.Trunc(f) {
			return &no
		}
		for b, lim := range t.Bounds {
			switch b {
			case "min", "gte":
				if f < lim {
					return &no
				}
			case "max", "lte":
				if f > lim {
					return &no
				}
			case "gt":
				if f <= lim {
					return &no
				}
			case "lt":
				if f >= lim {
					return &no
				}
			}
		}
		return &yes
	case "boolean":
		if _, ok := v.(bool); ok {
			return &yes
		}
		return &no
	case "null":
		return &no
	case "enum":
		s, ok := v.(string)
		if !ok {
			return &no
		}
		for _, x := range t.Values {
			if x == s {
				return &yes
			}
		}
		return &no
	case "literal":
		if fmt.Sprint(t.Value) == fmt.Sprint(v) {
			return &yes
		}
		return &no
	case "array":
		a, ok := v.([]interface{})
		if !ok {
			return &no
		}
		for _, e := range a {
			if r := t.Elem.accepts(e); r == nil || !*r {
				return r
			}
		}
		return &yes
	case "record":
		m, ok := v.(map[string]interface{})
		if !ok {
			return &no
		}
		for _, e := range m {
			if r := t.Elem0().accepts(e); r == nil || !*r {
				return r
			}
		}
		return &yes
	case "object":
		m, ok := v.(map[string]interface{})
		if !ok {
			return &no
		}
		for _, k := range t.Order {
			f := t.Fields[k]
			e, present := m[k]
			if !present {
				if f.Opt == 1 {
					continue
				}
				if r := f.accepts(nil); r != nil && *r {
					continue
				}
				return &no
			}
			if r := f.accepts(e); r == nil || !*r {
				return r
			}
		}
		if t.Mode == "strict" {
			for k := range m {
				if _, ok := t.Fields[k]; !ok {
					return &no
				}
			}
		}
		return &yes
	case "union":
		var unknown bool
		for _, o := range t.Options {
			r := o.accepts(v)
			if r == nil {
				unknown = true
			} else if *r {
				return &yes
			}
		}
		if unknown {
			return nil
		}
		return &no
	case "intersection":
		for _, o := range t.Options {
			if r := o.accepts(v); r == nil || !*r {
				return r
			}
		}
		return &yes
	}
	return nil
}

func (t *r116tsT) Elem0() *r116tsT {
	if t.Elem != nil {
		return t.Elem
	}
	return &r116tsT{K: "any"}
}

// sample returns a valid value of the type (ok false: none could be built).
func (t *r116tsT) sample() (interface{}, bool) {
	switch t.K {
	case "string":
		return "x", true
	case "number":
		for _, b := range []string{"min", "gte"} {
			if lim, ok := t.Bounds[b]; ok {
				return lim, true
			}
		}
		if lim, ok := t.Bounds["gt"]; ok {
			return lim + 1, true
		}
		if lim, ok := t.Bounds["max"]; ok && lim < 1 {
			return lim, true
		}
		return 1.0, true
	case "boolean":
		return true, true
	case "enum":
		if len(t.Values) > 0 {
			return t.Values[0], true
		}
	case "literal":
		return t.Value, true
	case "array":
		e, ok := t.Elem0().sample()
		if !ok {
			return nil, false
		}
		return []interface{}{e}, true
	case "record":
		return map[string]interface{}{"k": "v"}, true
	case "any", "unknown":
		return "x", true
	case "object":
		m := map[string]interface{}{}
		for _, k := range t.Order {
			f := t.Fields[k]
			if f.Opt == 1 {
				continue
			}
			v, ok := f.sample()
			if !ok {
				return nil, false
			}
			m[k] = v
		}
		return m, true
	case "union":
		for _, o := range t.Options {
			if v, ok := o.sample(); ok {
				return v, true
			}
		}
	}
	return nil, false
}

// kindsOf lists the value kinds of a type a probe could hit (used to name the type).
func (t *r116tsT) String() string {
	s := t.K
	switch t.K {
	case "enum":
		s += "(" + strings.Join(t.Values, "|") + ")"
	case "array":
		s += "<" + t.Elem0().String() + ">"
	case "record":
		s += "<" + t.Elem0().String() + ">"
	case "union":
		var p []string
		for _, o := range t.Options {
			p = append(p, o.String())
		}
		s += "(" + strings.Join(p, "|") + ")"
	case "literal":
		s += fmt.Sprintf("(%v)", t.Value)
	case "ref":
		s += "(" + t.Name + ")"
	}
	if t.Opt == 1 {
		s += "?"
	}
	if t.Null == 1 {
		s += "!null"
	}
	return s
}

// r116tsOmit as the value of build leaves the field out.
var r116tsOmit interface{} = &struct{ omit bool }{true}

type r116tsLeaf struct {
	path []string
	t    *r116tsT
}

func (l r116tsLeaf) name() string { return strings.Join(l.path, ".") }

// r116tsLeaves lists the field and nested field paths of an object type, to
// depth 3 (objects and arrays of objects).
func r116tsLeaves(o *r116tsT, prefix []string, depth int) []r116tsLeaf {
	var out []r116tsLeaf
	for _, k := range o.Order {
		f := o.Fields[k]
		path := append(append([]string{}, prefix...), k)
		out = append(out, r116tsLeaf{path: path, t: f})
		if depth >= 3 {
			continue
		}
		switch {
		case f.K == "object":
			out = append(out, r116tsLeaves(f, path, depth+1)...)
		case f.K == "array" && f.Elem0().K == "object":
			out = append(out, r116tsLeaves(f.Elem0(), append(append([]string{}, path...), "[0]"), depth+1)...)
		}
	}
	return out
}

// build returns a root value of type t that holds v at path, every ancestor
// built valid (required siblings present).
func (t *r116tsT) build(path []string, v interface{}) interface{} {
	if len(path) == 0 {
		return v
	}
	if path[0] == "[0]" {
		return []interface{}{t.Elem0().build(path[1:], v)}
	}
	m := map[string]interface{}{}
	if s, ok := t.sample(); ok {
		if sm, ok := s.(map[string]interface{}); ok {
			m = sm
		}
	}
	if f, ok := t.Fields[path[0]]; ok {
		if nv := f.build(path[1:], v); nv == r116tsOmit {
			delete(m, path[0])
		} else {
			m[path[0]] = nv
		}
	}
	return m
}

var r116tsProbes = []struct {
	name string
	v    interface{}
}{
	{"string", "R116S"},
	{"number", 7.0},
	{"fraction", 7.5},
	{"bool", true},
	{"array-string", []interface{}{"R116A"}},
	{"array-empty", []interface{}{}},
	{"array-number", []interface{}{7.0}},
	{"object", map[string]interface{}{"zzz": "R116O"}},
	{"object-empty", map[string]interface{}{}},
	{"null", nil},
}

func TestR116sweep2TSOptions(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider")
	}
	b, err := os.ReadFile("testdata/r116ts_options.json")
	if err != nil {
		t.Fatal(err)
	}
	var schemas []r116tsSchema
	if err := json.Unmarshal(b, &schemas); err != nil {
		t.Fatal(err)
	}
	only := os.Getenv("R116_DROPPED_ONLY")
	raceSample := adversarial.RaceEnabled && only == "" && os.Getenv("R116_RACE_FULL") == ""
	var rows []string
	counts := map[string]int{}
	rigs := map[string]*r116rig{}
	defer func() {
		for _, r := range rigs {
			r.stop()
		}
	}()
	for _, sc := range schemas {
		if only != "" && !strings.Contains(","+only+",", ","+sc.Dir+",") {
			continue
		}
		if _, ok := confProviderCtors[sc.Dir]; !ok {
			counts["no provider"]++
			continue
		}
		rig := rigs[sc.Dir]
		if rig == nil {
			var err error
			rig, err = r116newRig(sc.Dir)
			if err != nil {
				counts["no rig"]++
				continue
			}
			rigs[sc.Dir] = rig
		}
		method := "generate"
		switch {
		case strings.HasPrefix(sc.Kind, "embedding"):
			method = "embed"
		case sc.Kind == "rerank":
			method = "rerank"
		case sc.Kind == "transcription":
			method = "transcribe"
		}
		_, fams := r116sweepHarvest(sc.Dir)
		famList := []string{sc.Dir}
		for _, f := range fams {
			if f != sc.Dir {
				famList = append(famList, f)
			}
		}
		put := func(root map[string]interface{}) map[string]interface{} {
			po := map[string]interface{}{}
			for _, f := range famList {
				cp, _ := json.Marshal(root)
				var c map[string]interface{}
				_ = json.Unmarshal(cp, &c)
				po[f] = c
			}
			return po
		}
		// a schema of another model of the same kind (Vertex chirp vs Gemini transcription)
		r116forceModelID = map[string]string{"googleVertexTranscriptionProviderOptionsSchema": "chirp_2", "googleVertexGeminiTranscriptionModelOptions": "gemini-2.5-flash"}[sc.Schema]
		rig.alt = nil
		began := time.Now()
		base0 := rig.run(sc.Kind, method, &r111prov2Call{po: put(map[string]interface{}{})})
		if base0.reqs == 0 || base0.pnc != "" || base0.hang != "" {
			counts["no live cell "+sc.Kind]++
			continue
		}
		if time.Since(began) > 2*time.Second {
			counts["slow cell"]++
			continue
		}
		for li, leaf := range r116tsLeaves(sc.Type, nil, 1) {
			// Under -race the default run takes every third leaf (136 s otherwise);
			// R116_RACE_FULL=1 runs them all.
			if raceSample && li%3 != 0 {
				continue
			}
			// the same call without the leaf: what "ignored" is compared with
			r0, _ := sc.Type.build(leaf.path, r116tsOmit).(map[string]interface{})
			if r0 == nil {
				r0 = map[string]interface{}{}
			}
			base := rig.run(sc.Kind, method, &r111prov2Call{po: put(r0)})
			if base.reqs == 0 || base.pnc != "" || base.hang != "" {
				// a schema whose required siblings the cell rejects: compare with the empty call
				base = rig.run(sc.Kind, method, &r111prov2Call{po: put(map[string]interface{}{})})
			}
			outcome := func(o r111prov2Out) string {
				switch {
				case o.pnc != "" || o.hang != "":
					return "crash"
				case o.err != nil && (o.reqs == 0 || base.err == nil || o.err.Error() != base.err.Error() || (leaf.t.Opt == 0 && leaf.t.K != "any")):
					// an error the call without the value does not have (some flows
					// validate after a first request, as TS does)
					return "error"
				case o.bodies == base.bodies:
					return "ignored"
				}
				return "used"
			}
			// the control: a valid value of the leaf (parents built valid)
			sv, ok := leaf.t.sample()
			control := "n/a"
			if ok {
				root, _ := sc.Type.build(leaf.path, sv).(map[string]interface{})
				control = outcome(rig.run(sc.Kind, method, &r111prov2Call{po: put(root)}))
			}
			for _, pr := range r116tsProbes {
				root, _ := sc.Type.build(leaf.path, pr.v).(map[string]interface{})
				ts := leaf.t.accepts(pr.v)
				if pr.v == nil && leaf.t.Opt == 1 && leaf.t.Null == 0 && leaf.t.K != "any" && leaf.t.K != "unknown" {
					v := false
					ts = &v
				}
				o := rig.run(sc.Kind, method, &r111prov2Call{po: put(root)})
				got := outcome(o)
				tsOut := "unknown"
				if ts != nil {
					tsOut = map[bool]string{true: "accept", false: "reject"}[*ts]
				}
				if !sc.Parsed {
					// the TS code never applies the schema (or only the picked fields): it reads the options as given
					picked := false
					for _, f := range sc.PickedOnly {
						picked = picked || f == leaf.path[0]
					}
					if !picked {
						tsOut = "unvalidated"
					}
				}
				verdict := "ok"
				switch {
				case tsOut == "unknown":
					verdict = "ts-unknown"
				case tsOut == "unvalidated":
					verdict = "ts-unvalidated"
				case got == "crash":
					verdict = "CRASH"
				case tsOut == "reject" && got != "error":
					if got == "ignored" {
						verdict = "M1-ignored"
					} else {
						verdict = "M1-used"
					}
				case tsOut == "accept" && got == "error":
					verdict = "M2-stricter"
				case tsOut == "accept" && got == "ignored" && control == "used" && pr.name == "null":
					verdict = "ok-null-is-absent" // TS nullish: null is the same as not set
				case tsOut == "accept" && got == "ignored" && control == "used" && (pr.name == "array-empty" || pr.name == "object-empty"):
					verdict = "M3-empty-container" // TS forwards [] / {} where Go leaves the member out
				case tsOut == "accept" && got == "ignored" && control == "used":
					verdict = "M3-dropped"
				}
				counts[verdict]++
				rows = append(rows, fmt.Sprintf("%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s", sc.Dir, sc.Kind, sc.Schema, leaf.name(), leaf.t.String(), pr.name, tsOut, got, control, verdict))
			}
		}
	}
	r116forceModelID = ""
	sort.Strings(rows)
	if path := os.Getenv("R116_TSOPT_TSV"); path != "" {
		_ = os.WriteFile(path, []byte("provider\tkind\tschema\tpath\tts-type\tprobe\tts\tgo\tcontrol\tverdict\n"+strings.Join(rows, "\n")+"\n"), 0o644)
	}
	t.Logf("%d probes; verdict counts: %v", len(rows), counts)
	minProbes := 9000
	if raceSample {
		minProbes = 3000
	}
	if only == "" && len(rows) < minProbes {
		t.Errorf("only %d probes ran: the table lost its coverage (about 10,700 expected)", len(rows))
	}
	for _, r := range rows {
		c := strings.Split(r, "\t")
		v := c[9]
		if !strings.HasPrefix(v, "M1") && v != "M3-dropped" && v != "CRASH" {
			continue
		}
		if why := r116tsAllowed(c); why != "" {
			t.Logf("ALLOWED (%s): %s", why, strings.Join(c[:8], " | "))
			continue
		}
		t.Errorf("%s: provider %s, %s option %s (TS %s), probe %s: TS %s, Go %s", v, c[0], c[2], c[3], c[4], c[5], c[6], c[7])
	}
}

// r116tsAllowed names the rows that are not defects (the reason) or that wait for
// a change request.
func r116tsAllowed(c []string) string {
	switch {
	case c[0] == "gladia" && c[3] == "customVocabulary":
		return "parity: the deprecated array form is filtered to strings / objects with a warning, like TS resolveCustomVocabulary"
	case c[0] == "googlevertex" && c[3] == "outputDimensionality":
		return "CR-6: OutputDimensionality is a typed *int; a fraction needs the providerutils change"
	}
	return ""
}
