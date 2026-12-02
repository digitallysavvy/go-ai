package provider

// W9: the redaction rules of SerializableConfig as an executable
// specification. redaction_spec.tsv has one row per rule; serialization.go
// carries "// redaction-rule: <id>" at the code that implements it. This file:
//
//   - TestRedactionSpecTable: ids in the table == ids in the code == ids with
//     cases here; every case behaves as the row says.
//   - TestRedactionCrossProduct: every GUARANTEED rule x value kind x position
//     x name spelling; the secret never appears in any encoding, a neutral
//     neighbour survives byte-identical, and a control with a neutral name
//     shows the carrier itself is not what drops the value.
//
// What the older tests already cover (r102ser2 .. r106ser, serialization_test):
// hand-written lists of secret shapes, URL forms, credential names and loss
// values in nine placements (r106serCarriers). This file generates the
// placements and spellings instead of listing them, ties each case to a rule
// id, and adds encodings and the control. Rebuild nothing of those.

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

//go:embed redaction_spec.tsv
var redactionSpecTSV string

// redactFake joins the parts of a fake secret. Fixtures are built from parts
// so that no source literal matches a token pattern.
func redactFake(parts ...string) string { return strings.Join(parts, "") }

// redactMarker is a neutral-looking value: no secret shape, no assignment.
var redactMarker = redactFake("zqvk-", "M7r2p9xw", "Lb4n")

type redactRule struct{ id, class, matches, outcome string }

func loadRedactionSpec(t testing.TB) []redactRule {
	t.Helper()
	var rules []redactRule
	seen := map[string]bool{}
	for _, line := range strings.Split(redactionSpecTSV, "\n") {
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "id\t") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 4 {
			t.Fatalf("redaction_spec.tsv: row %q needs 4 tab-separated columns (id, class, matches, outcome)", line)
		}
		if seen[f[0]] {
			t.Fatalf("redaction_spec.tsv: duplicate rule id %q", f[0])
		}
		seen[f[0]] = true
		switch f[1] {
		case "GUARANTEED-1", "GUARANTEED-2", "GUARANTEED-3", "BEST-EFFORT", "LOSS", "PASS":
		default:
			t.Fatalf("redaction_spec.tsv: rule %s has class %q; want GUARANTEED-1/2/3, BEST-EFFORT, LOSS or PASS", f[0], f[1])
		}
		rules = append(rules, redactRule{f[0], f[1], f[2], f[3]})
	}
	return rules
}

func (r redactRule) guaranteed() bool { return strings.HasPrefix(r.class, "GUARANTEED") }

// ---------------------------------------------------------------- encodings

// needlesOf returns every spelling of part the serializer could emit: raw,
// JSON-escaped (with and without HTML escaping), base64 of the bytes at the
// three alignments (std and URL alphabets), hex, URL query and path escaped.
func needlesOf(part string) []string {
	set := map[string]bool{part: true}
	add := func(s string) {
		if len(s) >= 8 {
			set[s] = true
		}
	}
	if b, err := json.Marshal(part); err == nil {
		add(strings.Trim(string(b), `"`))
	}
	add(url.QueryEscape(part))
	add(url.PathEscape(part))
	add(hex.EncodeToString([]byte(part)))
	for off := 0; off < 3 && off < len(part); off++ {
		b := []byte(part)[off:]
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
			e := enc.EncodeToString(b)
			if len(e) >= 14 {
				// drop the last chars: padding and the partial sextet depend on
				// what follows the bytes
				add(strings.TrimRight(e[:len(e)-3], "="))
			}
		}
	}
	out := make([]string, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

var needleCache sync.Map

func cachedNeedles(part string) []string {
	if v, ok := needleCache.Load(part); ok {
		return v.([]string)
	}
	n := needlesOf(part)
	needleCache.Store(part, n)
	return n
}

// encodeOutputs renders cfg's serialized form the ways a caller could: JSON
// with and without HTML escaping.
func encodeOutputs(out map[string]interface{}) (string, string) {
	a, _ := json.Marshal(out)
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(out)
	return string(a), b.String()
}

// ------------------------------------------------------------ value kinds

type KStruct struct {
	V string `json:"v"`
}
type KMarshaler struct{ V string }

func (k KMarshaler) MarshalJSON() ([]byte, error) { return json.Marshal(k.V) }

type KEmbInner struct {
	V string `json:"v"`
}
type KEmbOuter struct{ KEmbInner }
type KUnexp struct{ v string }

// rsKeyed carries a map-key placement: the key and the value under it.
type rsKeyed struct{ key, val string }

type rsKind struct {
	name string
	// build returns the carrier of s.
	build func(s string) interface{}
	// plain: the value survives under a neutral name (the control).
	plain bool
	// nonPlain: a flagged non-string member makes a nested map / list drop whole.
	nonPlain bool
	// noSecret: the carrier holds no s (typed nil).
	noSecret bool
}

func rsKinds() []rsKind {
	return []rsKind{
		{name: "string", build: func(s string) interface{} { return s }, plain: true},
		{name: "ptr", build: func(s string) interface{} { return &s }, plain: true},
		{name: "bytes", build: func(s string) interface{} { return []byte(s) }, nonPlain: true},
		{name: "struct", build: func(s string) interface{} { return KStruct{V: s} }, plain: true},
		{name: "ptr-struct", build: func(s string) interface{} { return &KStruct{V: s} }, plain: true},
		{name: "map", build: func(s string) interface{} { return map[string]string{"v": s} }, plain: true},
		{name: "any-map", build: func(s string) interface{} {
			return map[string]interface{}{"v": s, "n": []interface{}{s}}
		}, plain: true},
		{name: "slice", build: func(s string) interface{} { return []string{s} }, plain: true},
		{name: "raw-json", build: func(s string) interface{} { return json.RawMessage(strconv.Quote(s)) }, nonPlain: true},
		{name: "marshaler", build: func(s string) interface{} { return KMarshaler{V: s} }, nonPlain: true},
		{name: "embedded", build: func(s string) interface{} { return KEmbOuter{KEmbInner{V: s}} }, plain: true},
		{name: "unexported", build: func(s string) interface{} { return KUnexp{v: s} }, nonPlain: true},
		{name: "typed-nil", build: func(string) interface{} { return (*KStruct)(nil) }, noSecret: true},
		{name: "typed-nil-map", build: func(string) interface{} { return map[string]string(nil) }, noSecret: true},
	}
}

// ------------------------------------------------------------ type builder

type structKey struct {
	name   string
	tagged bool
	leaf   reflect.Type
}

var structCache sync.Map

func identOK(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// holderStruct returns the type struct{ <leaf> `json:"name"`; Note string
// `json:"note"` } with the leaf's Go name neutral (tagged) or the spelling.
func holderStruct(name string, tagged bool, leaf reflect.Type) reflect.Type {
	k := structKey{name, tagged, leaf}
	if v, ok := structCache.Load(k); ok {
		return v.(reflect.Type)
	}
	goName := "Leaf"
	tag := reflect.StructTag(`json:"` + name + `"`)
	if !tagged {
		goName = strings.ToUpper(name[:1]) + name[1:]
		tag = ""
	}
	t := reflect.StructOf([]reflect.StructField{
		{Name: goName, Type: leaf, Tag: tag},
		{Name: "Note", Type: reflect.TypeOf(""), Tag: `json:"note"`},
	})
	structCache.Store(k, t)
	return t
}

type wrapKey struct {
	inner reflect.Type
	kind  string
}

func wrapStruct(inner reflect.Type) reflect.Type {
	k := wrapKey{inner, "s"}
	if v, ok := structCache.Load(k); ok {
		return v.(reflect.Type)
	}
	t := reflect.StructOf([]reflect.StructField{
		{Name: "Inner", Type: inner, Tag: `json:"inner"`},
		{Name: "Note", Type: reflect.TypeOf(""), Tag: `json:"note"`},
	})
	structCache.Store(k, t)
	return t
}

func wrapItems(inner reflect.Type) reflect.Type {
	k := wrapKey{inner, "i"}
	if v, ok := structCache.Load(k); ok {
		return v.(reflect.Type)
	}
	t := reflect.StructOf([]reflect.StructField{
		{Name: "Items", Type: reflect.TypeOf([]interface{}{}), Tag: `json:"items"`},
		{Name: "Note", Type: reflect.TypeOf(""), Tag: `json:"note"`},
	})
	structCache.Store(k, t)
	return t
}

// ------------------------------------------------------------- placements

// rsHolder is how the leaf sits next to its neighbour.
type rsHolder struct {
	name string
	// kinds limits the value kinds the holder can take ("" = all).
	only    map[string]bool
	isMap   bool
	needsID bool // Go field name = the spelling (only valid identifiers)
}

// rsWrap is where the holder sits.
type rsWrap struct {
	name string
	top  bool // the holder is the configuration itself (or a pointer to it)
}

func rsHolders() []rsHolder {
	return []rsHolder{
		{name: "struct-tag"},
		{name: "struct-goname", needsID: true},
		{name: "struct-iface"},
		{name: "map", isMap: true},
		{name: "string-map", isMap: true, only: map[string]bool{"string": true}},
		{name: "map-key", isMap: true, only: map[string]bool{"key": true}},
	}
}

func rsWraps() []rsWrap {
	w := []rsWrap{{name: "top", top: true}, {name: "ptr", top: true}, {name: "slice-elem"}}
	for n := 1; n <= 5; n++ {
		w = append(w, rsWrap{name: "nested-struct-" + strconv.Itoa(n)})
	}
	for n := 1; n <= 5; n++ {
		w = append(w, rsWrap{name: "nested-map-" + strconv.Itoa(n)})
	}
	return w
}

// rsPlace builds a configuration holding leaf under name (or, for the map-key
// holder, the string key), next to the neighbour "note"; path locates the
// neighbour in the serialized form. A parent (a container called headers,
// query, params) wraps the holder's map.
func rsPlace(h rsHolder, w rsWrap, name, parent string, leaf interface{}, noteVal string) (cfg interface{}, path []interface{}, ok bool) {
	mapVal := "v"
	if mv, isPair := leaf.(rsKeyed); isPair {
		leaf, mapVal = mv.key, mv.val
	}
	sib := "note"
	if parent != "" {
		sib = "X-Neighbour"
	}
	var holder interface{}
	var holderPath []interface{}
	switch h.name {
	case "struct-tag", "struct-goname", "struct-iface":
		if parent != "" {
			return nil, nil, false
		}
		if h.needsID && !identOK(name) {
			return nil, nil, false
		}
		lt := reflect.TypeOf(leaf)
		if h.name == "struct-iface" || lt == nil {
			lt = reflect.TypeOf((*interface{})(nil)).Elem()
		}
		t := holderStruct(name, h.name != "struct-goname", lt)
		v := reflect.New(t).Elem()
		if leaf != nil {
			v.Field(0).Set(reflect.ValueOf(leaf))
		}
		v.Field(1).SetString(noteVal)
		holder, holderPath = v.Interface(), []interface{}{"note"}
	case "map", "string-map", "map-key":
		m := map[string]interface{}{sib: noteVal}
		switch h.name {
		case "map":
			m[name] = leaf
		case "string-map":
			s, isStr := leaf.(string)
			if !isStr {
				return nil, nil, false
			}
			sm := map[string]string{sib: noteVal, name: s}
			holder = sm
			if parent != "" {
				holder = map[string]interface{}{parent: sm}
			}
			holderPath = []interface{}{sib}
			if parent != "" {
				holderPath = []interface{}{parent, sib}
			}
		case "map-key":
			key, isStr := leaf.(string)
			if !isStr {
				return nil, nil, false
			}
			sm := map[string]string{sib: noteVal, key: mapVal}
			holder = sm
			if parent != "" {
				holder = map[string]interface{}{parent: sm}
			}
			holderPath = []interface{}{sib}
			if parent != "" {
				holderPath = []interface{}{parent, sib}
			}
		}
		if holder == nil {
			holder = m
			holderPath = []interface{}{sib}
			if parent != "" {
				holder = map[string]interface{}{parent: m}
				holderPath = []interface{}{parent, sib}
			}
		}
	}
	// wrap
	switch {
	case w.name == "top":
		return holder, holderPath, true
	case w.name == "ptr":
		v := reflect.New(reflect.TypeOf(holder))
		v.Elem().Set(reflect.ValueOf(holder))
		return v.Interface(), holderPath, true
	case w.name == "slice-elem":
		t := wrapItems(reflect.TypeOf(holder))
		v := reflect.New(t).Elem()
		v.Field(0).Set(reflect.ValueOf([]interface{}{"keep", holder}))
		v.Field(1).SetString("outer")
		return v.Interface(), append([]interface{}{"items", 1}, holderPath...), true
	case strings.HasPrefix(w.name, "nested-struct-"):
		n, _ := strconv.Atoi(strings.TrimPrefix(w.name, "nested-struct-"))
		cur, p := holder, holderPath
		for i := 0; i < n; i++ {
			t := wrapStruct(reflect.TypeOf(cur))
			v := reflect.New(t).Elem()
			v.Field(0).Set(reflect.ValueOf(cur))
			v.Field(1).SetString("outer")
			cur, p = v.Interface(), append([]interface{}{"inner"}, p...)
		}
		return cur, p, true
	default:
		n, _ := strconv.Atoi(strings.TrimPrefix(w.name, "nested-map-"))
		cur, p := holder, holderPath
		for i := 0; i < n; i++ {
			cur, p = map[string]interface{}{"inner": cur, "note": "outer"}, append([]interface{}{"inner"}, p...)
		}
		return cur, p, true
	}
}

func jsonAt(root interface{}, path []interface{}) (interface{}, bool) {
	cur := root
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, ok := cur.(map[string]interface{})
			if !ok {
				return nil, false
			}
			cur, ok = m[k]
			if !ok {
				return nil, false
			}
		case int:
			s, ok := cur.([]interface{})
			if !ok || k >= len(s) {
				return nil, false
			}
			cur = s[k]
		}
	}
	return cur, true
}

// ---------------------------------------------------------- name spellings

func capWord(w string) string {
	if w == "" {
		return w
	}
	return strings.ToUpper(w[:1]) + w[1:]
}

// spellings returns the spellings of a word list by form.
func spellings(words []string) map[string]string {
	var camel, pascal, kebab, title, snake string
	for i, w := range words {
		if i == 0 {
			camel += w
		} else {
			camel += capWord(w)
		}
		pascal += capWord(w)
	}
	kebab = strings.Join(words, "-")
	snake = strings.Join(words, "_")
	tw := make([]string, len(words))
	for i, w := range words {
		tw[i] = capWord(w)
	}
	title = strings.Join(tw, "-")
	return map[string]string{
		"camel": camel, "pascal": pascal, "lower": strings.Join(words, ""), "snake": snake,
		"upper-snake": strings.ToUpper(snake), "kebab": kebab, "title-kebab": title,
		"upper-kebab": strings.ToUpper(kebab), "upper": strings.ToUpper(strings.Join(words, "")),
	}
}

type nameFamily struct {
	rule   string
	bases  [][]string
	forms  []string
	prefix bool // a prefix word keeps the name a credential
	suffix bool // a suffix word keeps the name a credential
	parent string
	exact  []string // spelled exactly (no word list)
}

var allForms = []string{"camel", "pascal", "lower", "snake", "upper-snake", "kebab", "title-kebab", "upper-kebab", "upper"}

func nameFamilies() []nameFamily {
	return []nameFamily{
		{rule: "G1.literal-field", exact: []string{"APIKey", "apiKey", "AuthToken", "authToken", "AccessToken", "accessToken",
			"AWSAccessKeyID", "awsAccessKeyID", "AWSSecretAccessKey", "awsSecretAccessKey", "SessionToken", "sessionToken"}},
		{rule: "G1.header-literal", bases: [][]string{{"authorization"}, {"proxy", "authorization"}, {"x", "api", "key"}, {"api", "key"},
			{"x", "goog", "api", "key"}, {"cookie"}, {"set", "cookie"}}, forms: []string{"kebab", "title-kebab", "upper-kebab", "lower", "upper"}},
		{rule: "G1.header-secret", bases: [][]string{{"secret"}, {"client", "secret"}, {"x", "provider", "secret"}}, forms: allForms, prefix: true, suffix: true},
		{rule: "G1.header-x-key", bases: [][]string{{"x", "functions", "key"}, {"x", "gladia", "key"}, {"x", "hume", "key"}},
			forms: []string{"kebab", "title-kebab", "upper-kebab", "snake", "upper-snake"}},
		{rule: "G1.header-suffix", bases: [][]string{{"request", "token"}, {"vendor", "api", "key"}}, forms: []string{"kebab", "title-kebab", "upper-kebab"}, prefix: true},
		{rule: "G1.name-exact", bases: [][]string{{"pwd"}, {"pass"}, {"auth"}, {"jwt"}, {"sig"}}, forms: []string{"lower", "upper", "pascal"}},
		{rule: "G1.name-contains", bases: [][]string{{"password"}, {"passphrase"}, {"bearer"}, {"private", "key"}, {"access", "key"}, {"authorization"}},
			forms: allForms, prefix: true, suffix: true},
		{rule: "G1.name-suffix", bases: [][]string{{"api", "key"}, {"token"}, {"access", "token"}, {"credentials"}, {"signature"}},
			forms: allForms, prefix: true},
		{rule: "G1.name-key-qualified", bases: [][]string{{"subscription", "key"}, {"license", "key"}, {"signing", "key"}, {"service", "key"}},
			forms: allForms, prefix: true},
		{rule: "G1.name-auth-credential", bases: [][]string{{"auth", "header"}, {"auth", "value"}, {"authentication"}}, forms: allForms, suffix: true},
		{rule: "G1.header-like", bases: [][]string{{"key"}, {"sort", "key"}}, forms: []string{"lower", "camel", "kebab", "title-kebab", "upper"}, parent: "headers"},
		{rule: "G1.header-like", bases: [][]string{{"key"}, {"sort", "key"}}, forms: []string{"lower", "kebab"}, parent: "query"},
		{rule: "G1.header-like-sig", bases: [][]string{{"x", "sig"}, {"request", "sig"}, {"x", "auth"}}, forms: []string{"lower", "kebab", "title-kebab", "snake"}, parent: "headers"},
		{rule: "G1.header-telemetry", bases: [][]string{{"x", "credential", "id"}, {"x", "token", "id"}}, forms: []string{"kebab", "title-kebab", "lower", "snake"}, parent: "headers"},
	}
}

// spelled lists the names of a family: (spelling, form).
func (f nameFamily) bases0() []string {
	if len(f.bases) == 0 {
		return []string{"x"}
	}
	return f.bases[0]
}

func (f nameFamily) spelled() []string {
	set := map[string]bool{}
	for _, e := range f.exact {
		set[e] = true
	}
	for _, base := range f.bases {
		variants := [][]string{base}
		if f.prefix {
			variants = append(variants, append([]string{"my"}, base...))
		}
		if f.suffix {
			variants = append(variants, append(append([]string{}, base...), "prod"))
		}
		for _, words := range variants {
			sp := spellings(words)
			for _, form := range f.forms {
				set[sp[form]] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// -------------------------------------------------------- value-shape secrets

type shapeSecret struct {
	rule  string
	value string
	parts []string // distinguishing parts that must never appear
	// embeddable: the shape is also found inside longer text
	embeddable bool
	// want: the sanitized string for a G3 strip case ("" = dropped)
	want  string
	strip bool
	// name: the field the value must sit under (default "value")
	name string
}

func rsShapeSecrets() []shapeSecret {
	jwt := redactFake("eyJ", "hbGciOiJIUzI1NiJ9", ".", "eyJzdWIiOiJ6cW1rIn0", ".", "c2lnbmF0dXJlMTIzNDU2")
	jwtParts := []string{"eyJzdWIiOiJ6cW1rIn0", "c2lnbmF0dXJlMTIzNDU2"}
	var out []shapeSecret
	add := func(rule, v string, emb bool, parts ...string) {
		out = append(out, shapeSecret{rule: rule, value: v, parts: parts, embeddable: emb})
	}
	add("G2.jwt", jwt, true, jwtParts...)
	for _, p := range []string{"AKIA", "ASIA", "AGPA", "AIDA", "AROA", "ANPA", "ANVA", "APKA"} {
		add("G2.aws-key-id", redactFake(p, "ZQMKTESTVAL", "UE012"), true, "ZQMKTESTVALUE012")
	}
	add("G2.sk", redactFake("sk-", "proj-ZQMKfake", "value0123456789"), true, "ZQMKfakevalue0123456789")
	add("G2.sk", redactFake("sk-ant-", "api03-ZQMKfake", "value0123456789abc"), true, "ZQMKfakevalue0123456789abc")
	for _, p := range []string{"sk_live_", "rk_test_", "pk_live_"} {
		add("G2.stripe", redactFake(p, "ZQMKfake", "value123456"), true, "ZQMKfakevalue123456")
	}
	for _, p := range []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_"} {
		add("G2.github", redactFake(p, "ZQMKfakevalue0123456789", "abcdefghijk"), true, "ZQMKfakevalue0123456789abcdefghijk")
	}
	add("G2.github", redactFake("github_pat_", "11ZQMKfakevalue0123456789", "abcdefghijk"), true, "11ZQMKfakevalue0123456789abcdefghijk")
	for _, p := range []string{"xoxa-", "xoxb-", "xoxp-", "xoxr-", "xoxs-"} {
		add("G2.slack", redactFake(p, "1234567890-ZQMK", "fakevalue"), true, "1234567890-ZQMKfakevalue")
	}
	add("G2.google-api-key", redactFake("AIza", "SyZQMKfakevalue0123456", "789abcdefghij"), true, "SyZQMKfakevalue0123456789abcdefghij")
	add("G2.gitlab", redactFake("glpat-", "ZQMKfakevalue", "0123456789"), true, "ZQMKfakevalue0123456789")
	add("G2.huggingface", redactFake("hf_", "ZQMKfakevalue0123456789", "abcdefghijk"), true, "ZQMKfakevalue0123456789abcdefghijk")
	pem := redactFake("-----BEGIN ", "PRIVATE KEY-----\nMIIEvQIBADZQMKfake", "value0123456789\n-----END PRIVATE KEY-----")
	add("G2.pem", pem, true, "MIIEvQIBADZQMKfakevalue0123456789")
	add("G2.pem", redactFake("-----BEGIN ", "CERTIFICATE-----\nMIIDdzZQMKfake", "value0123456789\n-----END CERTIFICATE-----"), true, "MIIDdzZQMKfakevalue0123456789")
	for _, s := range []string{"Bearer ", "bearer ", "Basic ", "Negotiate ", "NTLM "} {
		add("G2.scheme-token", s+redactFake("ZQMKfakevalue", "0123456789"), false, "ZQMKfakevalue0123456789")
	}
	add("G2.scheme-token", "Bearer "+jwt, false, jwtParts...)
	add("G2.scheme-token", "Bearer "+redactFake("zqmkfakevaluelowercase", "letters"), false, "zqmkfakevaluelowercaseletters")
	add("G2.scheme-digest", redactFake(`Digest username="u", realm="r", nonce="n", response="ZQMKfake`, `resp0123456789"`), false, "ZQMKfakeresp0123456789")
	add("G2.scheme-digest", redactFake(`Digest username="ZQMKuser`, `name99"`), false, "ZQMKusername99")
	add("G2.scheme-digest", redactFake(`Digest response="ZQMKresp`, `onse99"`), false, "ZQMKresponse99")
	add("G2.scheme-aws4", redactFake("AWS4-HMAC-SHA256 Credential=AKIDZQMKONLY/20150830/us-east-1/iam/aws4_request"), false, "AKIDZQMKONLY")
	add("G2.scheme-aws4", redactFake("AWS4-HMAC-SHA256 Signature=ZQMKonlysig", "0123456789"), false, "ZQMKonlysig0123456789")
	add("G2.scheme-aws4", redactFake("AWS4-HMAC-SHA256 Credential=AKIDZQMKEXAMPLE/20150830/us-east-1/iam/aws4_request, SignedHeaders=host, Signature=ZQMKfake", "sig0123456789"), false,
		"AKIDZQMKEXAMPLE", "ZQMKfakesig0123456789")
	add("G2.json-text", redactFake(`{"note":"`, jwt, `"}`), false, jwtParts...)
	add("G2.json-text", redactFake(`["`, "sk-", "proj-ZQMKfakevalue", `0123456789"]`), false, "ZQMKfakevalue0123456789")
	// G3: user info and credential parameters; want is the sanitized string.
	g3 := func(rule, v, want string, parts ...string) {
		out = append(out, shapeSecret{rule: rule, value: v, parts: parts, want: want, strip: true})
	}
	g3("G3.userinfo", "https://user:ZQMKpass99x@api.example.com/v1", "https://api.example.com/v1", "ZQMKpass99x")
	g3("G3.userinfo", "https://ZQMKtoken77x@host.example/x", "https://host.example/x", "ZQMKtoken77x")
	g3("G3.userinfo", "ftp://u:ZQMKpass99x@host.example", "ftp://host.example", "ZQMKpass99x")
	g3("G3.embedded-url", "see https://u:ZQMKpass99x@h.example/p for docs", "see https://h.example/p for docs", "ZQMKpass99x")
	g3("G3.embedded-url", "ua/1.0 (+https://bot:ZQMKpass99x@h.example/b)", "ua/1.0 (+https://h.example/b)", "ZQMKpass99x")
	g3("G3.nested-url", "https://proxy.example/r?to=https://u:ZQMKpass99x@b.example/x", "https://proxy.example/r?to=https://b.example/x", "ZQMKpass99x")
	g3("G3.nested-url", "https://a.example/x,https://u:ZQMKpass99x@b.example/y", "https://a.example/x,https://b.example/y", "ZQMKpass99x")
	g3("G3.scheme-relative", "//user:ZQMKpass99x@host.example/x", "//host.example/x", "ZQMKpass99x")
	g3("G3.scheme-relative", "//ZQMKtoken77x@host.example/x", "//host.example/x", "ZQMKtoken77x")
	g3("G3.relative-query", "/v1/models?key=ZQMKkey9876x&alt=json", "/v1/models?alt=json", "ZQMKkey9876x")
	g3("G3.query-param", "https://h.example/v1?api_key=ZQMKkey9876x&model=x", "https://h.example/v1?model=x", "ZQMKkey9876x")
	g3("G3.query-param", "https://h.example/v1?model=x&sig=ZQMKsig9876x", "https://h.example/v1?model=x", "ZQMKsig9876x")
	g3("G3.query-param", "https://h.example/v1?access_token=ZQMKtok9876x&k=1", "https://h.example/v1?k=1", "ZQMKtok9876x")
	g3("G3.query-param", "https://h.example/v1?model=x&X-Amz-Signature=ZQMKsig9876x", "https://h.example/v1?model=x", "ZQMKsig9876x")
	g3("G3.path-param", "https://h.example/a;token=ZQMKtok9876x/b", "https://h.example/a/b", "ZQMKtok9876x")
	g3("G3.fragment-param", "https://h.example/cb#access_token=ZQMKtok9876x&state=ok", "https://h.example/cb#state=ok", "ZQMKtok9876x")
	g3("G3.query-secret-value", redactFake("https://h.example/?cb=", "sk%2D", "proj-ZQMKfakevalue", "0123456789", "&m=1"), "https://h.example/?m=1", "ZQMKfakevalue0123456789")
	g3("G3.query-field", "api_key=ZQMKkey9876x&model=x", "model=x", "ZQMKkey9876x")
	out[len(out)-1].name = "queryString"
	g3("G3.unparseable-drop", "https://u:ZQMKpass99x@h\x7f.example/", "", "ZQMKpass99x")
	return out
}

// ---------------------------------------------------------- direct cases

type rsCase struct {
	rule   string
	mode   string // drop, keep, strip
	parent string
	name   string
	value  interface{}
	parts  []string
	want   interface{} // keep / strip: exact value at the place
}

func rsDirectCases() []rsCase {
	fk := redactFake
	v := fk("ZQMKvalue", "123456")
	c := []rsCase{}
	add := func(rule, mode, parent, name string, value interface{}, want interface{}, parts ...string) {
		c = append(c, rsCase{rule: rule, mode: mode, parent: parent, name: name, value: value, want: want, parts: parts})
	}
	// G1 any-type names: dropped whatever the type.
	for _, n := range []string{"APIKey", "apiKey", "AuthToken", "accessToken", "awsSecretAccessKey", "sessionToken"} {
		add("G1.literal-field", "drop", "", n, true, nil)
		add("G1.literal-field", "drop", "", n, 12345, nil)
	}
	add("G1.header-literal", "drop", "headers", "Authorization", 12345, nil)
	add("G1.header-literal", "drop", "", "Set-Cookie", true, nil)
	add("G1.header-secret", "drop", "", "client_secret", 12345, nil)
	add("G1.header-x-key", "drop", "", "X-Functions-Key", 12345, nil)
	add("G1.header-suffix", "drop", "", "vendor-api-key", true, nil)
	add("G1.header-telemetry", "drop", "headers", "X-Credential-Id", "abc123", nil)
	add("G1.header-telemetry", "drop", "headers", "X-Token-Id", "abc123", nil)
	// G1.auth-tag: judged by the JSON name (see TestRedactionAuthTag).
	// G1.endless-pointer, G1.embedded-name: TestRedactionEmbeddedAndEndless.
	// G2.map-key-shape / G2.map-value-scheme.
	jwt := fk("eyJ", "hbGciOiJIUzI1NiJ9", ".", "eyJzdWIiOiJ6cW1rIn0", ".", "c2lnbmF0dXJlMTIzNDU2")
	add("G2.map-value-scheme", "drop", "", "X-Trace", "Basic "+fk("ZQMKfake", "b64value01"), nil, "ZQMKfakeb64value01")
	_ = jwt
	// B1 header lines, B2 assignments, B3 pairs, B4 scheme-less user info, B5 json names.
	add("B1.header-line", "drop", "", "val", "Authorization: Token "+fk("ZQMKtok", "en123456"), nil, "ZQMKtoken123456")
	add("B1.header-line", "drop", "", "val", "see below\nX-Api-Key: "+fk("ZQMKkey", "value1234"), nil, "ZQMKkeyvalue1234")
	add("B2.assignment", "drop", "", "val", "API_KEY="+fk("ZQMKvalue", "1234"), nil, "ZQMKvalue1234")
	add("B2.assignment", "drop", "", "val", "mode=x; password="+fk("ZQMKpassw0rd", "9"), nil, "ZQMKpassw0rd9")
	add("B2.assignment", "drop", "", "Env", "SECRET_TOKEN="+fk("ZQMKvalue", "1234"), nil, "ZQMKvalue1234")
	add("B4.scheme-less-userinfo", "drop", "", "val", "bot:"+fk("ZQMKpass99", "x")+"@host.example", nil, "ZQMKpass99x")
	add("B5.json-text-name", "drop", "", "val", `{"api_key": "`+fk("ZQMKvalue", "1234")+`"}`, nil, "ZQMKvalue1234")
	add("B5.json-text-name", "drop", "", "val", `[{"password": "`+fk("ZQMKvalue", "1234")+`"}]`, nil, "ZQMKvalue1234")
	// LOSS keeps.
	for _, s := range []string{"https://api.example.com/v1", "https://api.example.com/v1/models?alt=json", "gpt-4o-mini",
		"us-east-1", "go-ai/1.0 (+https://example.com/bot; ops@example.com)", "https://example.com/docs#intro"} {
		add("L1.ordinary-string", "keep", "", "val", s, s)
	}
	add("L1.ordinary-string", "keep", "", "baseURL", "https://api.example.com/v1", "https://api.example.com/v1")
	add("L1.ordinary-string", "keep", "", "endpoint", "http://localhost:11434", "http://localhost:11434")
	add("L1.ordinary-string", "keep", "headers", "User-Agent", "go-ai/1.0 (+https://example.com)", "go-ai/1.0 (+https://example.com)")
	add("L1.ordinary-string", "keep", "headers", "anthropic-version", "2023-06-01", "2023-06-01")
	add("L1.ordinary-string", "keep", "headers", "OpenAI-Organization", "org-abc", "org-abc")
	add("L5.label-names-yield", "keep", "headers", "Idempotency-Key", "abc123", "abc123")
	add("L5.label-names-yield", "keep", "labels", "sortKey", "a", "a")
	add("L5.label-names-yield", "keep", "labels", "cacheKey", "b", "b")
	for _, s := range []string{"Basic plan", "auth: none", "Password: at least 8 characters", "X-Cache-Key: user profile",
		"temperature=0.2, auth_mode=x", "10:30@home", "a:b@c"} {
		add("L6.free-text-yields", "keep", "", "val", s, s)
	}
	add("L7.neutral-auth-words", "keep", "", "authMode", "oauth", "oauth")
	add("L7.neutral-auth-words", "keep", "", "author", "someone", "someone")
	add("L7.neutral-auth-words", "keep", "", "authUrl", "https://auth.example.com", "https://auth.example.com")
	add("L7.neutral-auth-words", "keep", "", "authType", "oauth", "oauth")
	add("L8.scheme-word-loss", "drop", "", "val", "Basic internationalization", nil, "internationalization")
	add("L9.accepted-name-loss", "drop", "headers", "X-Cache-Key", "abc123", nil)
	add("L9.accepted-name-loss", "drop", "headers", "Refresh-Token", "abc123", nil)
	add("L10.bytes", "drop", "", "val", []byte("ordinary"), nil)
	add("L10.bytes", "drop", "", "val", json.RawMessage(`"ordinary"`), nil)
	add("L10.bytes", "drop", "", "val", [4]byte{1, 2, 3, 4}, nil)
	add("L10.nan-inf", "drop", "", "val", nan(), nil)
	add("L10.non-string-key", "drop", "", "val", map[int]string{1: "a"}, nil)
	add("L10.func-chan", "drop", "", "val", func() {}, nil)
	add("L10.func-chan", "drop", "", "val", make(chan int), nil)
	// G3.query-field: a query string held in a field called query.
	add("G3.query-field", "keep", "", "queryString", "model=x&alt=json", "model=x&alt=json")
	add("G3.query-field", "keep", "", "query", "api_key="+fk("ZQMKkey", "9876x")+"&model=x", "model=x", "ZQMKkey9876x")
	// PASS.
	add("P1.plain-data", "keep", "", "val", true, true)
	add("P1.plain-data", "keep", "", "val", float64(2.5), float64(2.5))
	add("P1.plain-data", "keep", "", "val", "plain", "plain")
	add("P2.scalar-under-name", "keep", "", "NoAPIKey", true, true)
	add("P2.scalar-under-name", "keep", "", "budget_tokens", 1024, float64(1024))
	add("P2.scalar-under-name", "keep", "", "Password", 7, float64(7))
	add("P3.nil-absent", "drop", "", "val", map[string]string(nil), nil)
	add("P3.nil-absent", "drop", "", "val", []string(nil), nil)
	add("P3.nil-absent", "drop", "", "val", (*string)(nil), nil)
	// L10.opaque-struct and L10.depth-cycle have their own tests.
	_ = v
	return c
}

func nan() float64 {
	var z float64
	return z / z
}

// serialize runs SerializableConfig and decodes the result the way a caller
// reading the JSON would.
func rsSerialize(cfg interface{}) (map[string]interface{}, string, string) {
	out := SerializableConfig(cfg)
	raw, escFree := encodeOutputs(out)
	var decoded map[string]interface{}
	_ = json.Unmarshal([]byte(raw), &decoded)
	return decoded, raw, escFree
}

func firstLeak(parts []string, outs ...string) (string, string) {
	for _, p := range parts {
		for _, n := range cachedNeedles(p) {
			for _, o := range outs {
				if strings.Contains(o, n) {
					return p, n
				}
			}
		}
	}
	return "", ""
}

// ---------------------------------------------------------------- tests

var ruleMarker = regexp.MustCompile(`//\s*redaction-rule:\s*(\S+)`)

// coveredRules collects the rule ids that have at least one case here.
func coveredRules() map[string]int {
	cov := map[string]int{}
	for _, c := range rsDirectCases() {
		cov[c.rule]++
	}
	for _, s := range rsShapeSecrets() {
		cov[s.rule]++
	}
	for _, f := range nameFamilies() {
		cov[f.rule]++
	}
	// rules whose cases live in dedicated tests below
	for _, id := range []string{"G1.auth-tag", "G1.embedded-name", "G1.endless-pointer", "G1.field-name", "G1.map-key-name",
		"G2.map-key-shape", "L10.opaque-struct", "L10.depth-cycle", "B3.pair-value"} {
		cov[id]++
	}
	return cov
}

func TestRedactionSpecTable(t *testing.T) {
	rules := loadRedactionSpec(t)
	src, err := os.ReadFile("serialization.go")
	if err != nil {
		t.Fatal(err)
	}
	inCode := map[string]bool{}
	for _, m := range ruleMarker.FindAllStringSubmatch(string(src), -1) {
		inCode[m[1]] = true
	}
	inTable := map[string]bool{}
	for _, r := range rules {
		inTable[r.id] = true
	}
	for id := range inCode {
		if !inTable[id] {
			t.Errorf("serialization.go has \"// redaction-rule: %s\" but redaction_spec.tsv has no row for it: add a row (id, class, matches, outcome) to pkg/provider/redaction_spec.tsv and cases to redaction_spec_test.go", id)
		}
	}
	cov := coveredRules()
	for _, r := range rules {
		if !inCode[r.id] {
			t.Errorf("rule %s is in redaction_spec.tsv but no code carries \"// redaction-rule: %s\": mark the code that implements it in serialization.go, or the rule was deleted from the code (a removal needs Spec-Change)", r.id, r.id)
		}
		if cov[r.id] == 0 {
			t.Errorf("rule %s has no case in redaction_spec_test.go: add cases", r.id)
		}
	}
	for id := range cov {
		if !inTable[id] {
			t.Errorf("redaction_spec_test.go has cases for rule %s that is not in redaction_spec.tsv", id)
		}
	}
	// A GUARANTEED rule needs a drop case and, for classes 1 and 2, controls;
	// the cross product (below) supplies them for every generated case.
}

func TestRedactionDirectCases(t *testing.T) {
	for _, c := range rsDirectCases() {
		name := c.name
		for _, mode := range []string{"map", "struct"} {
			if mode == "struct" && (c.parent != "" || !identOK(name) || !simpleValue(c.value)) {
				continue
			}
			var cfg interface{}
			var path []interface{}
			if mode == "map" {
				h, w := rsHolders()[3], rsWrap{name: "top", top: true}
				if c.parent == "labels" {
					h = rsHolders()[4]
					if s, ok := c.value.(string); ok {
						cfg, path, _ = rsPlace(h, w, name, "labels", s, "neighbour")
					}
				} else {
					cfg, path, _ = rsPlace(h, w, name, c.parent, c.value, "neighbour")
				}
			} else {
				cfg, path, _ = rsPlace(rsHolders()[0], rsWrap{name: "top", top: true}, name, "", c.value, "neighbour")
			}
			if cfg == nil {
				continue
			}
			decoded, raw, esc := rsSerialize(cfg)
			label := fmt.Sprintf("TestRedactionDirectCases rule=%s mode=%s name=%q parent=%q (%s) value=%v", c.rule, c.mode, c.name, c.parent, mode, short(c.value))
			// the neighbour always survives
			if got, ok := jsonAt(decoded, path); !ok || got != "neighbour" {
				t.Errorf("%s: neighbour lost, out=%s", label, raw)
			}
			// locate the value
			leafPath := append(append([]interface{}{}, path[:len(path)-1]...), name)
			got, present := jsonAt(decoded, leafPath)
			switch c.mode {
			case "drop":
				if present {
					t.Errorf("%s: want dropped, got %v in %s", label, got, raw)
				}
				if p, n := firstLeak(c.parts, raw, esc); p != "" {
					t.Errorf("%s: leaked %q (as %q): %s", label, p, n, raw)
				}
			case "keep":
				if !present || !reflect.DeepEqual(got, c.want) {
					t.Errorf("%s: want kept as %v, got %v (present=%v) in %s", label, c.want, got, present, raw)
				}
			}
		}
	}
}

func simpleValue(v interface{}) bool {
	switch v.(type) {
	case string, bool, int, float64:
		return true
	}
	return false
}

func short(v interface{}) string {
	s := fmt.Sprintf("%v", v)
	if len(s) > 40 {
		s = s[:40] + "..."
	}
	return s
}

// TestRedactionShapeCases: exact outcomes of every G2 / G3 secret as a plain
// string value: G2 dropped, G3 stripped to want (or dropped), with the
// neighbour alive. The cross product repeats this over kinds and positions.
func TestRedactionShapeCases(t *testing.T) {
	for _, s := range rsShapeSecrets() {
		nm := s.name
		if nm == "" {
			nm = "value"
		}
		cfg := map[string]interface{}{nm: s.value, "note": "neighbour"}
		decoded, raw, esc := rsSerialize(cfg)
		label := fmt.Sprintf("TestRedactionShapeCases rule=%s value=%.50q", s.rule, s.value)
		if decoded["note"] != "neighbour" {
			t.Errorf("%s: neighbour lost: %s", label, raw)
		}
		if p, n := firstLeak(s.parts, raw, esc); p != "" {
			t.Errorf("%s: leaked %q (as %q): %s", label, p, n, raw)
		}
		got, present := decoded[nm]
		switch {
		case s.strip && s.want != "":
			if !present || got != s.want {
				t.Errorf("%s: want %q, got %v (present=%v)", label, s.want, got, present)
			}
		default:
			if present {
				t.Errorf("%s: want dropped, got %v", label, got)
			}
		}
	}
}

// ---------------------------------------------------- cross product test

// rsRun checks one placement of one secret / name.
type rsRunner struct {
	t        *testing.T
	failures map[string][]string
	count    int
	cases    map[string]int
}

func (r *rsRunner) fail(rule, format string, args ...interface{}) {
	if len(r.failures[rule]) < 6 {
		r.failures[rule] = append(r.failures[rule], fmt.Sprintf(format, args...))
	} else if len(r.failures[rule]) == 6 {
		r.failures[rule] = append(r.failures[rule], "... more failures of this rule elided")
	}
}

func (r *rsRunner) neighbourExpected(k rsKind, h rsHolder, w rsWrap, parent string, flaggedByName bool) bool {
	if flaggedByName {
		return true // the entry is dropped by its key before the value is read
	}
	if k.nonPlain && h.isMap && (!w.top || parent != "") {
		return false // a flagged non-string member drops a nested map or list whole (L10)
	}
	return true
}

func (r *rsRunner) place(rule string, k rsKind, h rsHolder, w rsWrap, name, parent, secretValue string, parts []string, byName bool, ctl bool) {
	if len(h.only) > 0 && !h.only[k.name] && (!h.only["key"] || k.name != "string") {
		return
	}
	if h.name == "map-key" && k.name != "string" {
		return
	}
	var leaf interface{}
	if h.name == "map-key" {
		leaf = secretValue
		if byName {
			leaf = rsKeyed{key: name, val: secretValue}
		}
	} else {
		leaf = k.build(secretValue)
	}
	cfg, path, ok := rsPlace(h, w, name, parent, leaf, "neighbour")
	if !ok {
		return
	}
	r.count++
	r.cases[rule]++
	decoded, raw, esc := rsSerialize(cfg)
	label := fmt.Sprintf("kind=%s holder=%s wrap=%s name=%q parent=%q", k.name, h.name, w.name, name, parent)
	if !ctl {
		if p, n := firstLeak(parts, raw, esc); p != "" {
			r.fail(rule, "%s: leaked %q (as %q): %s", label, p, n, raw)
		}
	}
	nb, present := jsonAt(decoded, path)
	if r.neighbourExpected(k, h, w, parent, byName) && (!present || nb != "neighbour") {
		r.fail(rule, "%s: neighbour lost: %s", label, raw)
	}
	if ctl {
		// control: under a neutral name a plain kind keeps its value, so that
		// a drop in the credential run is the rule's doing, not the carrier's.
		if k.plain && !k.noSecret && h.name != "map-key" && !strings.Contains(raw, parts[0]) && r.neighbourExpected(k, h, w, parent, false) {
			r.fail(rule, "CONTROL %s: marker dropped under a neutral name (carrier itself loses it): %s", label, raw)
		}
		if (k.nonPlain) && strings.Contains(raw, parts[0]) {
			r.fail(rule, "CONTROL %s: marker of a non-plain kind survived: %s", label, raw)
		}
	}
}

func TestRedactionCrossProduct(t *testing.T) {
	rules := loadRedactionSpec(t)
	known := map[string]bool{}
	for _, r := range rules {
		known[r.id] = true
	}
	r := &rsRunner{t: t, failures: map[string][]string{}, cases: map[string]int{}}
	kinds := rsKinds()
	holders := rsHolders()
	wraps := rsWraps()
	kindByName := map[string]rsKind{}
	for _, k := range kinds {
		kindByName[k.name] = k
	}
	baseWraps := []rsWrap{wraps[0], wraps[1], wraps[2]}
	deepWraps := wraps[3:]
	deepKinds := []rsKind{kindByName["string"], kindByName["bytes"], kindByName["struct"], kindByName["any-map"], kindByName["typed-nil"]}
	sampleWraps := []rsWrap{wraps[0], wraps[2], wraps[5], wraps[9]} // top, slice-elem, nested-struct-3, nested-map-3
	sampleKinds := []rsKind{kindByName["string"], kindByName["struct"]}
	var sampleHolders []rsHolder
	for _, h := range holders {
		if h.name != "struct-iface" && h.name != "string-map" {
			sampleHolders = append(sampleHolders, h)
		}
	}
	// full runs a placement over every kind x holder x position of the rule.
	full := func(rule, extra, name, parent, value string, parts []string, byName bool) {
		for _, h := range holders {
			for _, k := range kinds {
				for _, w := range baseWraps {
					r.place(rule, k, h, w, name, parent, value, parts, byName, false)
					if extra != "" {
						r.place(extra, k, h, w, name, parent, value, parts, byName, false)
					}
				}
			}
			for _, k := range deepKinds {
				for _, w := range deepWraps {
					r.place(rule, k, h, w, name, parent, value, parts, byName, false)
					if extra != "" {
						r.place(extra, k, h, w, name, parent, value, parts, byName, false)
					}
				}
			}
		}
	}
	// ---- G1: names. Canonical name x everything; every spelling x sample.
	firstFamily := true
	for _, fam := range nameFamilies() {
		names := fam.spelled()
		var canonical string
		if fam.exact != nil {
			canonical = fam.exact[1]
		} else {
			canonical = spellings(fam.bases0())[fam.forms[0]]
		}
		if firstFamily {
			full(fam.rule, "G1.field-name", canonical, fam.parent, redactMarker, []string{redactMarker}, true)
			full("G1.map-key-name", "", canonical, fam.parent, redactMarker, []string{redactMarker}, true)
			firstFamily = false
		} else {
			full(fam.rule, "", canonical, fam.parent, redactMarker, []string{redactMarker}, true)
		}
		for _, name := range names {
			for _, k := range sampleKinds {
				for _, h := range sampleHolders {
					for _, w := range sampleWraps {
						r.place(fam.rule, k, h, w, name, fam.parent, redactMarker, []string{redactMarker}, true, false)
					}
				}
			}
		}
		// control: the same placements under a neutral name keep plain values.
		neutral := "note2"
		if fam.parent != "" {
			neutral = "X-Trace2"
		}
		for _, k := range kinds {
			for _, h := range holders {
				for _, w := range baseWraps {
					r.place(fam.rule, k, h, w, neutral, fam.parent, redactMarker, []string{redactMarker}, false, true)
				}
			}
		}
	}
	// ---- G2 / G3: shapes. First secret of a rule x everything; all x sample.
	firstOf := map[string]bool{}
	leafNames := []struct{ name, parent string }{{"value", ""}, {"baseURL", ""}, {"base_url", ""}, {"query", ""}, {"X-Trace", "headers"}, {"endpoint", ""}}
	for _, s := range rsShapeSecrets() {
		first := !firstOf[s.rule]
		firstOf[s.rule] = true
		forms := []string{s.value}
		if s.embeddable {
			forms = append(forms, "see "+s.value+" ok")
		}
		if first {
			extra := ""
			nm := s.name
			if nm == "" {
				nm = "value"
			}
			full(s.rule, extra, nm, "", s.value, s.parts, false)
			for _, h := range holders {
				if h.name == "map-key" && strings.HasPrefix(s.rule, "G2") {
					for _, w := range baseWraps {
						r.place("G2.map-key-shape", kindByName["string"], h, w, "value", "", s.value, s.parts, false, false)
					}
				}
			}
		}
		for _, form := range forms {
			for _, ln := range leafNames {
				if s.name != "" && ln.name != s.name && ln.name != "query" {
					continue
				}
				for _, k := range sampleKinds {
					for _, h := range sampleHolders {
						for _, w := range sampleWraps[:2] {
							r.place(s.rule, k, h, w, ln.name, ln.parent, form, s.parts, false, false)
						}
					}
				}
			}
		}
	}
	// ---- report
	for rule := range r.failures {
		if !known[rule] {
			t.Errorf("cross product produced cases for rule %q that is not in redaction_spec.tsv", rule)
		}
	}
	var ids []string
	for id := range r.failures {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		for _, f := range r.failures[id] {
			t.Errorf("TestRedactionCrossProduct rule=%s: %s\n  reproduce: go test ./pkg/provider -run 'TestRedactionCrossProduct' -v", id, f)
		}
	}
	for _, rl := range rules {
		if rl.guaranteed() && r.cases[rl.id] == 0 {
			switch rl.id {
			case "G1.auth-tag", "G1.embedded-name", "G1.endless-pointer", "G2.map-key-shape", "G2.map-value-scheme":
			default:
				t.Errorf("GUARANTEED rule %s was not exercised by the cross product", rl.id)
			}
		}
	}
	t.Logf("cross product: %d placements checked", r.count)
}

// ----------------------------------------------------- dedicated rule tests

type (
	Token       struct{ V string }
	APIKey      struct{ V string }
	Secret      struct{ V string }
	Credentials struct{ V string }
	Password    struct{ V string }
)

// G1.auth-tag: a field whose Go name and JSON name both start with auth and
// differ is judged by its JSON name. G1.embedded-name: an embedded struct
// whose type name is a credential name. G1.endless-pointer.
func TestRedactionAuthTagEmbeddedEndless(t *testing.T) {
	authTypes := func(tag string) interface{} {
		ty := reflect.StructOf([]reflect.StructField{
			{Name: "Auth", Type: reflect.TypeOf(""), Tag: reflect.StructTag(`json:"` + tag + `"`)},
			{Name: "Note", Type: reflect.TypeOf(""), Tag: `json:"note"`},
		})
		v := reflect.New(ty).Elem()
		v.Field(0).SetString(redactMarker)
		v.Field(1).SetString("neighbour")
		return v.Interface()
	}
	for _, tag := range []string{"authToken", "authSecret", "authKey", "authHeader", "auth_token", "AuthToken"} {
		for _, w := range rsWraps() {
			cfg, path, _ := rsPlaceRaw(authTypes(tag), w)
			_, raw, esc := rsSerialize(cfg)
			if strings.Contains(raw, redactMarker) || strings.Contains(esc, redactMarker) {
				t.Errorf("G1.auth-tag: Auth tagged %q under %s leaked the value: %s", tag, w.name, raw)
			}
			if d, _, _ := rsSerialize(cfg); !jsonHas(d, path, "neighbour") {
				t.Errorf("G1.auth-tag: neighbour lost for tag %q under %s: %s", tag, w.name, raw)
			}
		}
	}
	for _, tag := range []string{"authMode", "authType", "authUrl", "author"} {
		cfg, path, _ := rsPlaceRaw(authTypes(tag), rsWrap{name: "top", top: true})
		d, raw, _ := rsSerialize(cfg)
		if got, ok := jsonAt(d, append(path[:len(path)-1:len(path)-1], tag)); !ok || got != redactMarker {
			t.Errorf("G1.auth-tag / L7: Auth tagged %q should be kept: %s", tag, raw)
		}
	}
	// embedded credential-named types, flat and nested.
	embed := func(ty reflect.Type) interface{} {
		st := reflect.StructOf([]reflect.StructField{
			{Name: ty.Name(), Type: ty, Anonymous: true},
			{Name: "Note", Type: reflect.TypeOf(""), Tag: `json:"note"`},
		})
		v := reflect.New(st).Elem()
		v.Field(0).Field(0).SetString(redactMarker)
		v.Field(1).SetString("neighbour")
		return v.Interface()
	}
	for _, ty := range []reflect.Type{reflect.TypeOf(Token{}), reflect.TypeOf(APIKey{}), reflect.TypeOf(Secret{}),
		reflect.TypeOf(Credentials{}), reflect.TypeOf(Password{})} {
		// reflect.StructOf cannot embed a named non-struct-literal type with
		// methods; these have none, so it is allowed.
		for _, w := range rsWraps() {
			cfg, path, _ := rsPlaceRaw(embed(ty), w)
			d, raw, esc := rsSerialize(cfg)
			if strings.Contains(raw, redactMarker) || strings.Contains(esc, redactMarker) {
				t.Errorf("G1.embedded-name: embedded %s under %s leaked: %s", ty.Name(), w.name, raw)
			}
			if !jsonHas(d, path, "neighbour") {
				t.Errorf("G1.embedded-name: neighbour lost for %s under %s: %s", ty.Name(), w.name, raw)
			}
		}
	}
	// endless pointer under a credential name: never kept.
	type endless *endless
	var e endless
	e = &e
	for _, name := range []string{"token", "apiKey", "password"} {
		d, raw, _ := rsSerialize(map[string]interface{}{name: e, "note": "neighbour"})
		if _, ok := d[name]; ok || d["note"] != "neighbour" {
			t.Errorf("G1.endless-pointer: %q holding an endless pointer chain: %s", name, raw)
		}
	}
}

func jsonHas(decoded map[string]interface{}, path []interface{}, want string) bool {
	got, ok := jsonAt(decoded, path)
	return ok && got == want
}

// rsPlaceRaw wraps an already built holder value.
func rsPlaceRaw(holder interface{}, w rsWrap) (interface{}, []interface{}, bool) {
	cfg, path := holder, []interface{}{"note"}
	switch {
	case w.name == "top":
	case w.name == "ptr":
		v := reflect.New(reflect.TypeOf(holder))
		v.Elem().Set(reflect.ValueOf(holder))
		cfg = v.Interface()
	case w.name == "slice-elem":
		t := wrapItems(reflect.TypeOf(holder))
		v := reflect.New(t).Elem()
		v.Field(0).Set(reflect.ValueOf([]interface{}{"keep", holder}))
		v.Field(1).SetString("outer")
		cfg, path = v.Interface(), []interface{}{"items", 1, "note"}
	case strings.HasPrefix(w.name, "nested-struct-"):
		n, _ := strconv.Atoi(strings.TrimPrefix(w.name, "nested-struct-"))
		for i := 0; i < n; i++ {
			t := wrapStruct(reflect.TypeOf(cfg))
			v := reflect.New(t).Elem()
			v.Field(0).Set(reflect.ValueOf(cfg))
			v.Field(1).SetString("outer")
			cfg, path = v.Interface(), append([]interface{}{"inner"}, path...)
		}
	default:
		n, _ := strconv.Atoi(strings.TrimPrefix(w.name, "nested-map-"))
		for i := 0; i < n; i++ {
			cfg, path = map[string]interface{}{"inner": cfg, "note": "outer"}, append([]interface{}{"inner"}, path...)
		}
	}
	return cfg, path, true
}

// B3.pair-value: the value of a {name, value} pair whose name is a credential.
func TestRedactionPairs(t *testing.T) {
	type pair struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	secretV := redactFake("ZQMKpair", "value1234")
	for _, tc := range []struct {
		p    pair
		keep bool
	}{
		{pair{"api_key", secretV}, false},
		{pair{"X-Api-Key", secretV}, false},
		{pair{"password", secretV}, false},
		{pair{"key", redactFake("ZQMKpair", "value1234")}, false},
		{pair{"model", "gpt-4o"}, true},
		{pair{"region", "us-east-1"}, true},
		{pair{"key", "ab"}, true},
	} {
		list := struct {
			Pairs []pair `json:"pairs"`
			Note  string `json:"note"`
		}{[]pair{tc.p}, "neighbour"}
		d, raw, esc := rsSerialize(list)
		if !jsonHas(d, []interface{}{"note"}, "neighbour") {
			t.Errorf("B3.pair-value: neighbour lost for %+v: %s", tc.p, raw)
		}
		leaked := strings.Contains(raw, "ZQMKpair") || strings.Contains(esc, "ZQMKpair")
		if tc.keep && !strings.Contains(raw, tc.p.Value) {
			t.Errorf("B3.pair-value: ordinary pair %+v lost its value: %s", tc.p, raw)
		}
		if !tc.keep && leaked {
			t.Errorf("B3.pair-value: pair %+v leaked: %s", tc.p, raw)
		}
	}
}

// L10.opaque-struct and L10.depth-cycle: not plain data is dropped, never
// partly serialized with a secret inside.
type rsSelf struct {
	Next *rsSelf
	Note string
	Name string `json:"name"`
}

func TestRedactionStructuralDrops(t *testing.T) {
	for _, tc := range []struct {
		label string
		v     interface{}
	}{
		{"time.Time", reflectNow()},
		{"url.URL with user info", func() interface{} { u, _ := url.Parse("https://u:" + redactMarker + "@h.example/"); return *u }()},
		{"marshaler", KMarshaler{V: redactMarker}},
	} {
		for _, w := range rsWraps() {
			cfg, path, _ := rsPlaceRaw(struct {
				V    interface{} `json:"v"`
				Note string      `json:"note"`
			}{tc.v, "neighbour"}, w)
			d, raw, esc := rsSerialize(cfg)
			if strings.Contains(raw, redactMarker) || strings.Contains(esc, redactMarker) {
				t.Errorf("L10.opaque-struct: %s under %s leaked: %s", tc.label, w.name, raw)
			}
			if !jsonHas(d, path, "neighbour") {
				t.Errorf("L10.opaque-struct: neighbour lost for %s under %s: %s", tc.label, w.name, raw)
			}
		}
	}
	// a value that contains itself, and a chain deeper than 64.
	s := &rsSelf{Note: redactMarker, Name: "n"}
	s.Next = s
	d, raw, _ := rsSerialize(map[string]interface{}{"v": s, "note": "neighbour"}) // Note is neutral, may stay
	if d["note"] != "neighbour" {
		t.Errorf("L10.depth-cycle: neighbour lost beside a cyclic value: %s", raw)
	}
	var deep interface{} = "leaf-" + redactMarker
	for i := 0; i < 80; i++ {
		deep = map[string]interface{}{"d": deep}
	}
	d, raw, _ = rsSerialize(map[string]interface{}{"v": deep, "note": "neighbour"})
	if _, ok := d["v"]; ok || d["note"] != "neighbour" {
		t.Errorf("L10.depth-cycle: a chain of 80 maps must be dropped whole, neighbour kept: %.200s", raw)
	}
	m := map[string]interface{}{"note": redactMarker}
	m["self"] = m
	d, raw, _ = rsSerialize(map[string]interface{}{"v": m, "note": "neighbour"})
	if _, ok := d["v"]; ok || d["note"] != "neighbour" {
		t.Errorf("L10.depth-cycle: a self-referencing map must be dropped whole: %.200s", raw)
	}
}

func reflectNow() interface{} { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }

// L10 dedicated: a standard-library struct with exported fields, a struct chain
// deeper than 64, and a nested struct whose list holds a function.
type rsChain struct {
	Next *rsChain
	V    string
}

func TestRedactionStructuralDrops2(t *testing.T) {
	// L10.opaque-struct: http.Cookie has exported fields but is not plain data.
	d, raw, esc := rsSerialize(map[string]interface{}{"v": http.Cookie{Name: "s", Value: redactMarker}, "note": "neighbour"})
	if strings.Contains(raw, redactMarker) || strings.Contains(esc, redactMarker) || d["note"] != "neighbour" {
		t.Errorf("L10.opaque-struct: http.Cookie must be dropped, neighbour kept: %s", raw)
	}
	// L10.depth-cycle: 80 nested structs are dropped whole.
	var head *rsChain
	for i := 0; i < 80; i++ {
		head = &rsChain{Next: head, V: redactMarker}
	}
	d, raw, _ = rsSerialize(map[string]interface{}{"v": head, "note": "neighbour"})
	if n := strings.Count(raw, `"Next"`); n > maxConfigDepth+1 || d["note"] != "neighbour" {
		t.Errorf("L10.depth-cycle: 80 nested structs must be cut at depth %d (found %d levels), neighbour kept: %.200s", maxConfigDepth, n, raw)
	}
	// L10.func-chan: a nested struct whose list holds a function is dropped whole.
	type holder struct {
		Fs []interface{}
		S  string
	}
	d, raw, _ = rsSerialize(map[string]interface{}{"v": holder{Fs: []interface{}{func() {}}, S: "ordinary"}, "note": "neighbour"})
	if _, ok := d["v"]; ok || d["note"] != "neighbour" {
		t.Errorf("L10.func-chan: a nested struct holding a function must be dropped whole: %s", raw)
	}
}
