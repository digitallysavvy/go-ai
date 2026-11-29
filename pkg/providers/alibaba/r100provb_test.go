package alibaba

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Ports of TS 6ac3b8e2c9 (declare model capabilities per model ID): the
// matrices are hand-ported and checked cell by cell against the TS source
// file when the TS checkout is present.

func r100provbTSSource(t *testing.T) string {
	t.Helper()
	rel := filepath.Join("packages", "alibaba", "src", "alibaba-model-catalog.ts")
	var candidates []string
	if repo := os.Getenv("GOAI_TS_REPO"); repo != "" {
		candidates = append(candidates, filepath.Join(repo, rel))
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for ; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		candidates = append(candidates, filepath.Join(dir, "ai", rel))
	}
	for _, path := range candidates {
		if raw, err := os.ReadFile(path); err == nil {
			return string(raw)
		}
	}
	t.Skip("Skipping: TS checkout (ai/packages/alibaba/src/alibaba-model-catalog.ts) not found; set GOAI_TS_REPO")
	return ""
}

var r100provbRowRe = regexp.MustCompile(`(?s)\n  '([^']+)': \{\n(.*?)\n  \},`)

func r100provbBlock(t *testing.T, source, start, end string) string {
	t.Helper()
	a := strings.Index(source, start)
	b := strings.Index(source, end)
	if a < 0 || b < a {
		t.Fatalf("%s not found", start)
	}
	return source[a:b]
}

func r100provbCell(t *testing.T, id, row, name string) string {
	t.Helper()
	c := regexp.MustCompile(`(?m)^    ` + name + `: (.*?),$`).FindStringSubmatch(row)
	if c == nil {
		t.Fatalf("%s: cell %s missing", id, name)
	}
	return c[1]
}

func r100provbSameIDs[V any](t *testing.T, kind string, got map[string]V, want []string) {
	t.Helper()
	var goIDs []string
	for id := range got {
		goIDs = append(goIDs, id)
	}
	sort.Strings(goIDs)
	sorted := append([]string(nil), want...)
	sort.Strings(sorted)
	if !reflect.DeepEqual(goIDs, sorted) {
		t.Errorf("%s: Go IDs %v differ from TS %v", kind, goIDs, sorted)
	}
}

func TestPortprovbAlibabaMatricesMatchTS(t *testing.T) {
	source := r100provbTSSource(t)

	lang := r100provbBlock(t, source, "const languageModelDefinitions = {", "} satisfies Record<string, AlibabaLanguageModelRow>;")
	var langIDs []string
	for _, m := range r100provbRowRe.FindAllStringSubmatch(lang, -1) {
		langIDs = append(langIDs, m[1])
		want := languageModelRow{
			documented:        r100provbCell(t, m[1], m[2], "documented") == "true",
			preservedThinking: r100provbCell(t, m[1], m[2], "preservedThinking") == "true",
			jsonSchema:        r100provbCell(t, m[1], m[2], "jsonSchema") == "true",
		}
		if got := languageModelMatrix[m[1]]; got != want {
			t.Errorf("language %s: got %+v want %+v", m[1], got, want)
		}
	}
	if len(langIDs) < 30 {
		t.Fatalf("parsed %d language rows", len(langIDs))
	}
	r100provbSameIDs(t, "language", languageModelMatrix, langIDs)

	emb := r100provbBlock(t, source, "const embeddingModelDefinitions = {", "} satisfies Record<string, AlibabaEmbeddingModelRow>;")
	var embIDs []string
	for _, m := range regexp.MustCompile(`'([^']+)': \{\s*dimensions: \[([^\]]*)\],?\s*\}`).FindAllStringSubmatch(emb, -1) {
		embIDs = append(embIDs, m[1])
		var dims []int
		for _, d := range regexp.MustCompile(`\d+`).FindAllString(m[2], -1) {
			n := 0
			for _, c := range d {
				n = n*10 + int(c-'0')
			}
			dims = append(dims, n)
		}
		if got := embeddingModelMatrix[m[1]]; !reflect.DeepEqual(got.dimensions, dims) {
			t.Errorf("embedding %s: got %v want %v", m[1], got.dimensions, dims)
		}
	}
	if len(embIDs) != 2 {
		t.Fatalf("parsed %d embedding rows", len(embIDs))
	}
	r100provbSameIDs(t, "embedding", embeddingModelMatrix, embIDs)

	vid := r100provbBlock(t, source, "const videoModelDefinitions = {", "} satisfies Record<string, AlibabaVideoModelRow>;")
	var vidIDs []string
	quoted := regexp.MustCompile(`'([^']*)'`)
	for _, m := range r100provbRowRe.FindAllStringSubmatch(vid, -1) {
		vidIDs = append(vidIDs, m[1])
		want := videoModelRow{
			protocol: alibabaVideoProtocol(strings.Trim(r100provbCell(t, m[1], m[2], "protocol"), "'")),
			mode:     strings.Trim(r100provbCell(t, m[1], m[2], "mode"), "'"),
		}
		if v := r100provbCell(t, m[1], m[2], "audioMode"); v != "undefined" {
			want.audioMode = strings.Trim(v, "'")
		}
		if v := r100provbCell(t, m[1], m[2], "durationRange"); v != "undefined" {
			want.durationRange = strings.Trim(v, "'")
		}
		if v := r100provbCell(t, m[1], m[2], "resolutionTiers"); v != "undefined" {
			for _, q := range quoted.FindAllStringSubmatch(v, -1) {
				want.resolutionTiers = append(want.resolutionTiers, q[1])
			}
		}
		if got := videoModelMatrix[m[1]]; !reflect.DeepEqual(got, want) {
			t.Errorf("video %s: got %+v want %+v", m[1], got, want)
		}
	}
	if len(vidIDs) != 11 {
		t.Fatalf("parsed %d video rows", len(vidIDs))
	}
	r100provbSameIDs(t, "video", videoModelMatrix, vidIDs)

	// The unlisted-ID fallbacks of the TS source.
	for _, frag := range []string{
		"const unlistedJsonSchemaModelPrefixes = [\n  'qwen3.7-plus',\n  'qwen3.7-flash',\n  'qwen3.7-max',\n  'qwen3.8-max',\n  'qwen3.8-flash',\n];",
		"const version = /^wanx?(\\d+)(?:\\.(\\d+))?(?=[.-]|$)/.exec(modelId);",
	} {
		if !strings.Contains(source, frag) {
			t.Errorf("TS fallback changed: %q", frag)
		}
	}
}

// Ruling 13: unknown model IDs resolve as before the refactor.
func TestR100provbAlibabaUnlistedModelIDs(t *testing.T) {
	for id, want := range map[string]languageModelRow{
		"qwen3.7-max-2099-01-01": {jsonSchema: true},
		"qwen3.8-flash-x":        {jsonSchema: true},
		"qwen3.7-maxx":           {},
		"qwen3.9-max":            {},
		"kimi-k2.7-code-x":       {},
		"constructor":            {},
		"":                       {},
	} {
		if got := getLanguageModelRow(id); got != want {
			t.Errorf("%s: %+v, want %+v", id, got, want)
		}
	}
	for id, want := range map[string]videoModelRow{
		"wan2.8-t2v":        {protocol: alibabaProtocolWan27, mode: "t2v"},
		"wan2.6-vace-i2v":   {protocol: alibabaProtocolLegacy, mode: "i2v"},
		"wanx2.1-t2v-turbo": {protocol: alibabaProtocolLegacy, mode: "t2v"},
		"wan2.7-i2v-x":      {protocol: alibabaProtocolWan27, mode: "i2v"},
		"wan2.7-r2v-x":      {protocol: alibabaProtocolWan27, mode: "r2v"},
		"wan1-t2v":          {protocol: alibabaProtocolLegacy, mode: "t2v"},
		"custom-r2v":        {protocol: alibabaProtocolWan3, mode: "r2v"},
		"wan3.1":            {protocol: alibabaProtocolWan3, mode: "t2v"},
	} {
		got := getVideoModelRow(id)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", id, got, want)
		}
	}
	if _, ok := getEmbeddingModelRow("text-embedding-v5"); ok {
		t.Error("an unlisted embedding ID must have no row")
	}
}
