package providers_test

// W9 (provider side): the redaction rules against the real provider config
// structs and the TS recordings.
//
//   - TestRedactionConfigTypesComplete: every provider package that calls
//     provider.SerializableConfig has its Config type in redactionConfigTypes
//     (a new serializable provider fails until it is added).
//   - TestBuiltInConfigFieldsSurvive: every exported field of every Config,
//     populated alone with a distinct fake marker, is serialized or dropped as
//     redaction_fields.tsv says (survive, credential, omitted). A field with no
//     row fails and the message gives the row to add; a credential-named field
//     is judged by an independent name oracle, so a row cannot quietly say
//     "survive" for a secret.
//   - TestRedactionRecordingsCorpus: the config of every model the TS tests
//     built (tsfixture.RecordedConfigs) through Go's SerializableConfig; each
//     difference is a row of redactionCorpusKnown (Go stricter) or a defect.

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/reflectfill"
	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/provider"

	p_alibaba "github.com/digitallysavvy/go-ai/pkg/providers/alibaba"
	p_anthropic "github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	p_assemblyai "github.com/digitallysavvy/go-ai/pkg/providers/assemblyai"
	p_azure "github.com/digitallysavvy/go-ai/pkg/providers/azure"
	p_baseten "github.com/digitallysavvy/go-ai/pkg/providers/baseten"
	p_bedrock "github.com/digitallysavvy/go-ai/pkg/providers/bedrock"
	p_bfl "github.com/digitallysavvy/go-ai/pkg/providers/bfl"
	p_cartesia "github.com/digitallysavvy/go-ai/pkg/providers/cartesia"
	p_cohere "github.com/digitallysavvy/go-ai/pkg/providers/cohere"
	p_deepgram "github.com/digitallysavvy/go-ai/pkg/providers/deepgram"
	p_deepinfra "github.com/digitallysavvy/go-ai/pkg/providers/deepinfra"
	p_deepseek "github.com/digitallysavvy/go-ai/pkg/providers/deepseek"
	p_elevenlabs "github.com/digitallysavvy/go-ai/pkg/providers/elevenlabs"
	p_fal "github.com/digitallysavvy/go-ai/pkg/providers/fal"
	p_fireworks "github.com/digitallysavvy/go-ai/pkg/providers/fireworks"
	p_fishaudio "github.com/digitallysavvy/go-ai/pkg/providers/fishaudio"
	p_gateway "github.com/digitallysavvy/go-ai/pkg/providers/gateway"
	p_gladia "github.com/digitallysavvy/go-ai/pkg/providers/gladia"
	p_gmicloud "github.com/digitallysavvy/go-ai/pkg/providers/gmicloud"
	p_google "github.com/digitallysavvy/go-ai/pkg/providers/google"
	p_googlevertex "github.com/digitallysavvy/go-ai/pkg/providers/googlevertex"
	p_googlevertex_xai "github.com/digitallysavvy/go-ai/pkg/providers/googlevertex/xai"
	p_groq "github.com/digitallysavvy/go-ai/pkg/providers/groq"
	p_heygen "github.com/digitallysavvy/go-ai/pkg/providers/heygen"
	p_huggingface "github.com/digitallysavvy/go-ai/pkg/providers/huggingface"
	p_hume "github.com/digitallysavvy/go-ai/pkg/providers/hume"
	p_liquid "github.com/digitallysavvy/go-ai/pkg/providers/liquid"
	p_luma "github.com/digitallysavvy/go-ai/pkg/providers/luma"
	p_minimax "github.com/digitallysavvy/go-ai/pkg/providers/minimax"
	p_mistral "github.com/digitallysavvy/go-ai/pkg/providers/mistral"
	p_moonshot "github.com/digitallysavvy/go-ai/pkg/providers/moonshot"
	p_openai "github.com/digitallysavvy/go-ai/pkg/providers/openai"
	p_openresponses "github.com/digitallysavvy/go-ai/pkg/providers/openresponses"
	p_parallel "github.com/digitallysavvy/go-ai/pkg/providers/parallel"
	p_perplexity "github.com/digitallysavvy/go-ai/pkg/providers/perplexity"
	p_prodia "github.com/digitallysavvy/go-ai/pkg/providers/prodia"
	p_quiverai "github.com/digitallysavvy/go-ai/pkg/providers/quiverai"
	p_replicate "github.com/digitallysavvy/go-ai/pkg/providers/replicate"
	p_revai "github.com/digitallysavvy/go-ai/pkg/providers/revai"
	p_scaledown "github.com/digitallysavvy/go-ai/pkg/providers/scaledown"
	p_subquadratic "github.com/digitallysavvy/go-ai/pkg/providers/subquadratic"
	p_together "github.com/digitallysavvy/go-ai/pkg/providers/together"
	p_topaz "github.com/digitallysavvy/go-ai/pkg/providers/topaz"
	p_typesafeai "github.com/digitallysavvy/go-ai/pkg/providers/typesafeai"
	p_voyage "github.com/digitallysavvy/go-ai/pkg/providers/voyage"
	p_xai "github.com/digitallysavvy/go-ai/pkg/providers/xai"
	p_zai "github.com/digitallysavvy/go-ai/pkg/providers/zai"
)

//go:embed redaction_fields.tsv
var redactionFieldsTSV string

// redactionConfigTypes maps a provider package directory (under pkg/providers)
// to the Config type its models pass to provider.SerializableConfig.
var redactionConfigTypes = map[string]reflect.Type{
	"alibaba":          reflect.TypeOf(p_alibaba.Config{}),
	"anthropic":        reflect.TypeOf(p_anthropic.Config{}),
	"assemblyai":       reflect.TypeOf(p_assemblyai.Config{}),
	"azure":            reflect.TypeOf(p_azure.Config{}),
	"baseten":          reflect.TypeOf(p_baseten.Config{}),
	"bedrock":          reflect.TypeOf(p_bedrock.Config{}),
	"bfl":              reflect.TypeOf(p_bfl.Config{}),
	"cartesia":         reflect.TypeOf(p_cartesia.Config{}),
	"cohere":           reflect.TypeOf(p_cohere.Config{}),
	"deepgram":         reflect.TypeOf(p_deepgram.Config{}),
	"deepinfra":        reflect.TypeOf(p_deepinfra.Config{}),
	"deepseek":         reflect.TypeOf(p_deepseek.Config{}),
	"elevenlabs":       reflect.TypeOf(p_elevenlabs.Config{}),
	"fal":              reflect.TypeOf(p_fal.Config{}),
	"fireworks":        reflect.TypeOf(p_fireworks.Config{}),
	"fishaudio":        reflect.TypeOf(p_fishaudio.Config{}),
	"gateway":          reflect.TypeOf(p_gateway.Config{}),
	"gladia":           reflect.TypeOf(p_gladia.Config{}),
	"gmicloud":         reflect.TypeOf(p_gmicloud.Config{}),
	"google":           reflect.TypeOf(p_google.Config{}),
	"googlevertex":     reflect.TypeOf(p_googlevertex.Config{}),
	"googlevertex/xai": reflect.TypeOf(p_googlevertex_xai.Config{}),
	"groq":             reflect.TypeOf(p_groq.Config{}),
	"heygen":           reflect.TypeOf(p_heygen.Config{}),
	"huggingface":      reflect.TypeOf(p_huggingface.Config{}),
	"hume":             reflect.TypeOf(p_hume.Config{}),
	"liquid":           reflect.TypeOf(p_liquid.Config{}),
	"subquadratic":     reflect.TypeOf(p_subquadratic.Config{}),
	"luma":             reflect.TypeOf(p_luma.Config{}),
	"mistral":          reflect.TypeOf(p_mistral.Config{}),
	"moonshot":         reflect.TypeOf(p_moonshot.Config{}),
	"openai":           reflect.TypeOf(p_openai.Config{}),
	"openresponses":    reflect.TypeOf(p_openresponses.Config{}),
	"minimax":          reflect.TypeOf(p_minimax.Config{}),
	"parallel":         reflect.TypeOf(p_parallel.Config{}),
	"perplexity":       reflect.TypeOf(p_perplexity.Config{}),
	"prodia":           reflect.TypeOf(p_prodia.Config{}),
	"quiverai":         reflect.TypeOf(p_quiverai.Config{}),
	"replicate":        reflect.TypeOf(p_replicate.Config{}),
	"revai":            reflect.TypeOf(p_revai.Config{}),
	"scaledown":        reflect.TypeOf(p_scaledown.Config{}),
	"together":         reflect.TypeOf(p_together.Config{}),
	"topaz":            reflect.TypeOf(p_topaz.Config{}),
	"typesafeai":       reflect.TypeOf(p_typesafeai.Config{}),
	"voyage":           reflect.TypeOf(p_voyage.Config{}),
	"xai":              reflect.TypeOf(p_xai.Config{}),
	"zai":              reflect.TypeOf(p_zai.Config{}),
}

// fieldMarker builds the distinct, neutral-looking marker of one field from
// parts, so that no source literal looks like a token.
func fieldMarker(dir, field string) string {
	return strings.Join([]string{"zqfs", strings.ReplaceAll(dir, "/", "-"), field, "m7r2"}, "-")
}

type fieldRow struct{ dir, field, class, note string }

func loadFieldRows(t testing.TB) map[string]fieldRow { return parseFieldRows(t, redactionFieldsTSV) }

// parseFieldRows reads the table; a table with no row fails (every field of
// every config would then be unjudged or judged against nothing).
func parseFieldRows(t testing.TB, src string) map[string]fieldRow {
	t.Helper()
	rows := map[string]fieldRow{}
	defer func() {
		if len(rows) == 0 {
			t.Fatalf("redaction_fields.tsv holds no row: the field table is empty or did not parse")
		}
	}()
	for _, line := range strings.Split(src, "\n") {
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "dir\t") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 4 {
			t.Fatalf("redaction_fields.tsv: row %q needs 4 columns (dir, field, class, note)", line)
		}
		switch f[2] {
		case "survive", "credential", "omitted":
		default:
			t.Fatalf("redaction_fields.tsv: %s.%s has class %q; want survive, credential or omitted", f[0], f[1], f[2])
		}
		if f[2] == "omitted" && f[3] == "" {
			t.Fatalf("redaction_fields.tsv: %s.%s is omitted without a reason in the note column", f[0], f[1])
		}
		k := f[0] + "\t" + f[1]
		if _, dup := rows[k]; dup {
			t.Fatalf("redaction_fields.tsv: duplicate row %s", k)
		}
		rows[k] = fieldRow{f[0], f[1], f[2], f[3]}
	}
	return rows
}

// credentialOracle is the test's own reading of the docs' name rule, apart
// from the code under test: a name that says secret, token, key material or an
// auth header.
var credentialOracle = regexp.MustCompile(`(?i)(api[_-]?key|token|secret|password|passwd|credential|private[_-]?key|access[_-]?key([_-]?id)?|authorization|cookie|bearer|jwt|signature)s?$|^(pwd|pass|auth|sig)$`)

// docSurvival lists what the SerializableConfig docs say a built-in config
// keeps: base URLs, model IDs, regions, user-agent / non-credential headers and
// labels. A field whose name matches may not be classed credential.
var docSurvival = regexp.MustCompile(`(?i)(url|uri|endpoint|region|location|project|model|version|name|headers|labels|metadata|useragent)$`)

// markStrings replaces every string reachable from v by marker.
func markStrings(v reflect.Value, marker string) {
	switch v.Kind() {
	case reflect.String:
		if v.CanSet() {
			v.SetString(marker)
		}
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return
		}
		e := v.Elem()
		if v.Kind() == reflect.Interface {
			c := reflect.New(e.Type()).Elem()
			c.Set(e)
			markStrings(c, marker)
			if v.CanSet() {
				v.Set(c)
			}
			return
		}
		markStrings(e, marker)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				markStrings(v.Field(i), marker)
			}
		}
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return
		}
		for i := 0; i < v.Len(); i++ {
			markStrings(v.Index(i), marker)
		}
	case reflect.Map:
		if v.IsNil() {
			return
		}
		for _, k := range v.MapKeys() {
			c := reflect.New(v.Type().Elem()).Elem()
			c.Set(v.MapIndex(k))
			markStrings(c, marker)
			v.SetMapIndex(k, c)
		}
	}
}

// fieldOutcome serializes cfg (only field f populated) and reports whether the
// field's value reached the output.
func fieldOutcome(dir string, f reflectfill.Field, cfg interface{}) (present bool, raw string) {
	out := provider.SerializableConfig(cfg)
	b, _ := json.Marshal(out)
	raw = string(b)
	marker := fieldMarker(dir, f.Path)
	if strings.Contains(raw, marker) {
		return true, raw
	}
	// a field with no string in it: judged by the key
	if f.JSONKey != "" && !containsString(f.Type) {
		_, ok := out[f.JSONKey]
		return ok, raw
	}
	return false, raw
}

func containsString(t reflect.Type) bool {
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type, int) bool
	walk = func(t reflect.Type, depth int) bool {
		if depth > 6 || seen[t] {
			return false
		}
		seen[t] = true
		switch t.Kind() {
		case reflect.String:
			return true
		case reflect.Pointer, reflect.Slice, reflect.Array:
			return walk(t.Elem(), depth+1)
		case reflect.Map:
			return walk(t.Elem(), depth+1)
		case reflect.Interface:
			return true
		case reflect.Struct:
			for i := 0; i < t.NumField(); i++ {
				if t.Field(i).IsExported() && walk(t.Field(i).Type, depth+1) {
					return true
				}
			}
		}
		return false
	}
	return walk(t, 0)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TestRedactionConfigTypesComplete: every provider package that calls
// provider.SerializableConfig (or SerializableConfigChecked) is in redactionConfigTypes, and the other way.
func TestRedactionConfigTypesComplete(t *testing.T) {
	found := map[string]bool{}
	err := filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		if strings.Contains(filepath.ToSlash(path), "testdata/") {
			return nil
		}
		fset := token.NewFileSet()
		f, perr := parser.ParseFile(fset, path, nil, 0)
		if perr != nil {
			return perr
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "SerializableConfig" || sel.Sel.Name == "SerializableConfigChecked") {
				found[filepath.ToSlash(filepath.Dir(path))] = true
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range sortedKeys(found) {
		if dir == "." {
			continue
		}
		if redactionConfigTypes[dir] == nil {
			t.Errorf("provider package %s calls provider.SerializableConfig but its Config type is not in redactionConfigTypes: add \"%s\": reflect.TypeOf(<alias>.Config{}) in pkg/providers/redaction_spec_test.go and a row per field in redaction_fields.tsv", dir, dir)
		}
	}
	for dir := range redactionConfigTypes {
		if !found[dir] {
			t.Errorf("redactionConfigTypes lists %s but no non-test file there calls provider.SerializableConfig: remove the entry", dir)
		}
	}
}

func TestBuiltInConfigFieldsSurvive(t *testing.T) {
	rows := loadFieldRows(t)
	regen := os.Getenv("RSPEC_REGEN")
	var proposed []string
	used := map[string]bool{}
	for _, dir := range sortedKeys(redactionConfigTypes) {
		typ := redactionConfigTypes[dir]
		for _, f := range reflectfill.Fields(typ) {
			key := dir + "\t" + f.Path
			used[key] = true
			// a fresh config with only this field populated, strings = marker
			p := reflect.New(typ)
			skip := false
			switch f.Type.Kind() {
			case reflect.Func, reflect.Chan, reflect.UnsafePointer, reflect.Complex64, reflect.Complex128:
				skip = true // reflectfill leaves these zero; nothing to serialize
			}
			if !skip {
				reflectfill.FillField(p.Interface(), f, reflectfill.Config{})
				markStrings(p.Elem().FieldByIndex(f.Index), fieldMarker(dir, f.Path))
			}
			present := false
			var raw string
			if !skip {
				present, raw = fieldOutcome(dir, f, p.Interface())
			}
			row, ok := rows[key]
			observed := "survive"
			note := ""
			if !present {
				observed = "omitted"
				switch {
				case skip:
					note = f.Type.Kind().String() + " field"
				case f.JSONKey == "":
					note = "json:\"-\""
				case containsString(f.Type) && (credentialOracle.MatchString(f.Path) || credentialOracle.MatchString(f.JSONKey)):
					observed = "credential"
				default:
					note = "dropped: not plain data or flagged"
				}
			}
			if regen != "" {
				proposed = append(proposed, fmt.Sprintf("%s\t%s\t%s\t%s", dir, f.Path, observed, note))
				continue
			}
			if !ok {
				t.Errorf("TestBuiltInConfigFieldsSurvive: %s.%s (%s) has no row in redaction_fields.tsv; observed %q. Add the line: %s\t%s\t%s\t%s", dir, f.Path, f.Type, observed, dir, f.Path, observed, note)
				continue
			}
			// the table against the code
			wantPresent := row.class == "survive"
			if present != wantPresent {
				t.Errorf("TestBuiltInConfigFieldsSurvive: %s.%s is documented %q but %s (marker %s, output %.200s)", dir, f.Path, row.class,
					map[bool]string{true: "it survives", false: "it is dropped"}[present], fieldMarker(dir, f.Path), raw)
			}
			// the table against the docs / name oracle
			// a bool or a number under a credential-looking name (NoAPIKey) is a
			// setting and is kept (spec P2): only string-bearing fields count.
			isCred := containsString(f.Type) && (credentialOracle.MatchString(f.Path) || credentialOracle.MatchString(f.JSONKey))
			if row.class == "survive" && isCred {
				t.Errorf("TestBuiltInConfigFieldsSurvive: %s.%s is classed survive but its name is credential-like: a secret must not be serialized (spec G1)", dir, f.Path)
			}
			if row.class == "credential" && !isCred {
				t.Errorf("TestBuiltInConfigFieldsSurvive: %s.%s is classed credential but its name is not credential-like: either the name rule over-drops (spec LOSS) or the row is wrong", dir, f.Path)
			}
			if row.class == "credential" && docSurvival.MatchString(f.Path) && !isCred {
				t.Errorf("TestBuiltInConfigFieldsSurvive: %s.%s is documented as surviving (base URL, model, region, headers, labels) but classed credential", dir, f.Path)
			}
		}
	}
	if regen != "" {
		hdr := "# Built-in provider config fields and what SerializableConfig does with each (W9 FS).\n" +
			"# Columns: dir, field, class, note. survive: the value reaches the serialized form; credential: dropped because its name is a credential; omitted: dropped because it is not plain data (note says why).\n" +
			"# A new Config field fails TestBuiltInConfigFieldsSurvive until it has a row here.\ndir\tfield\tclass\tnote\n"
		if err := os.WriteFile(regen, []byte(hdr+strings.Join(proposed, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	for key := range rows {
		if !used[key] {
			t.Errorf("redaction_fields.tsv has a row for %s that is no longer a field of its Config: remove it (Spec-Change)", strings.ReplaceAll(key, "\t", "."))
		}
	}
}

// redactionCorpusKnown lists the differences between a recorded TS config and
// Go's serialized form that are accepted: Go never serializes what TS keeps in a
// static header or credential field (Go stricter; security is not traded for
// parity).
var redactionCorpusKnown = []struct {
	path *regexp.Regexp
	rule string
	why  string
}{
	{regexp.MustCompile(`(?i)^apiKey$`), "G1.literal-field", "TS keeps a static apiKey setting; Go never serializes it"},
	{regexp.MustCompile(`(?i)^headers\.(authorization|api-key|x-api-key|x-goog-api-key)$`), "G1.header-literal", "TS keeps static credential headers; Go drops the standard credential headers"},
	{regexp.MustCompile(`(?i)^headers\.(xi-api-key|x-hume-api-key)$`), "G1.header-suffix", "provider api-key headers (-api-key suffix)"},
	{regexp.MustCompile(`(?i)^headers\.(x-key|x-gladia-key)$`), "G1.header-x-key", "X-<name>-Key headers"},
	{regexp.MustCompile(`(?i)^headers\.x-provider-secret$`), "G1.header-secret", "header name containing secret"},
}

func TestRedactionRecordingsCorpus(t *testing.T) {
	// the rule ids of the known-differences rows exist in the spec table
	spec, err := os.ReadFile("../provider/redaction_spec.tsv")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range redactionCorpusKnown {
		if !strings.Contains(string(spec), "\n"+k.rule+"\t") {
			t.Errorf("redactionCorpusKnown cites rule %s that is not in pkg/provider/redaction_spec.tsv", k.rule)
		}
	}
	cfgs := tsfixture.RecordedConfigs(t)
	if len(cfgs) < 1000 {
		t.Fatalf("only %d recorded configs: the corpus is missing", len(cfgs))
	}
	seen := map[string]bool{}
	usedKnown := map[string]int{}
	checked := 0
	for _, rc := range cfgs {
		b, _ := json.Marshal(rc.Config)
		sig := rc.Provider + "|" + string(b)
		if seen[sig] {
			continue
		}
		seen[sig] = true
		checked++
		// round trip so the value is the plain JSON the recorder wrote
		var in map[string]interface{}
		if err := json.Unmarshal(b, &in); err != nil {
			t.Fatal(err)
		}
		got := provider.SerializableConfig(in)
		var diffs []string
		diffConfig(in, got, "", &diffs)
		for _, d := range diffs {
			path, kind := d, ""
			if i := strings.LastIndex(d, "|"); i >= 0 {
				path, kind = d[:i], d[i+1:]
			}
			ok := false
			for _, k := range redactionCorpusKnown {
				if kind == "dropped" && k.path.MatchString(path) {
					usedKnown[k.rule+" "+k.path.String()]++
					ok = true
					break
				}
			}
			if !ok {
				t.Errorf("TestRedactionRecordingsCorpus: %s/%s: Go %s %q of the recorded config of %s (%s): an ordinary TS value lost or altered. Either add a redactionCorpusKnown row with the rule id (Go stricter, security) or fix the rule (spec LOSS). Recorded config: %.300s", rc.Suite, rc.Test, kind, path, rc.Provider, rc.Cls, b)
			}
		}
	}
	t.Logf("corpus: %d recorded model calls, %d distinct configs; known differences used: %v", len(cfgs), checked, usedKnown)
	for _, k := range redactionCorpusKnown {
		if usedKnown[k.rule+" "+k.path.String()] == 0 {
			t.Logf("known-difference row %s %s was not used by this corpus", k.rule, k.path)
		}
	}
}

// diffConfig appends "path|dropped" / "path|changed" for every member of want
// that is absent from or different in got. Lists compare whole.
func diffConfig(want, got map[string]interface{}, prefix string, out *[]string) {
	keys := sortedKeys(want)
	for _, k := range keys {
		w := want[k]
		g, ok := got[k]
		p := prefix + k
		if !ok {
			*out = append(*out, p+"|dropped")
			continue
		}
		wm, wok := w.(map[string]interface{})
		gm, gok := g.(map[string]interface{})
		if wok && gok {
			diffConfig(wm, gm, p+".", out)
			continue
		}
		if !reflect.DeepEqual(normJSON(w), normJSON(g)) {
			*out = append(*out, p+"|changed")
		}
	}
}

func normJSON(v interface{}) interface{} {
	b, _ := json.Marshal(v)
	var o interface{}
	_ = json.Unmarshal(b, &o)
	return o
}
