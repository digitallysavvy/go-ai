package minimax

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Ports of TS 34d3512ddb (declare model capabilities per model ID). The
// matrices in model_catalog.go are hand-ported; the differential test below
// compares every carried cell with the TS source file when the TS checkout is
// present (ruling 3 of TS_DELTA_a457990a_RULINGS.md).

// r100toolsbTSCatalogSource returns the text of the TS
// minimax-model-catalog.ts from $GOAI_TS_REPO or an `ai` checkout next to one
// of the parent directories; the test skips when there is none.
func r100toolsbTSCatalogSource(t *testing.T) string {
	t.Helper()
	rel := filepath.Join("packages", "minimax", "src", "minimax-model-catalog.ts")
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
	t.Skip("Skipping: TS checkout (ai/packages/minimax/src/minimax-model-catalog.ts) not found; set GOAI_TS_REPO")
	return ""
}

var r100toolsbRowStartRe = regexp.MustCompile(`(?m)^  ('[^']+'|[\w\-.]+): \{$`)

// r100toolsbMatrixRows splits the object literal that starts at header and
// ends at footer into rows keyed by model ID, in TS order; each value is the
// text of the row body.
func r100toolsbMatrixRows(t *testing.T, source, header, footer string) ([]string, map[string]string) {
	t.Helper()
	start := strings.Index(source, header)
	if start < 0 {
		t.Fatalf("%q not found in the TS catalog", header)
	}
	end := strings.Index(source[start:], footer)
	if end < 0 {
		t.Fatalf("%q not found after %q", footer, header)
	}
	body := source[start+len(header) : start+end]
	starts := r100toolsbRowStartRe.FindAllStringSubmatchIndex(body, -1)
	var ids []string
	rows := map[string]string{}
	for i, loc := range starts {
		id := strings.Trim(body[loc[2]:loc[3]], "'")
		rowEnd := len(body)
		if i+1 < len(starts) {
			rowEnd = starts[i+1][0]
		}
		ids = append(ids, id)
		rows[id] = body[loc[1]:rowEnd]
	}
	return ids, rows
}

func r100toolsbField(t *testing.T, id, text, name string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^    ` + name + `: (.*?),?$`).FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("%s: cell %s missing", id, name)
	}
	return m[1]
}

func r100toolsbBool(t *testing.T, id, text, name string) bool {
	t.Helper()
	switch v := r100toolsbField(t, id, text, name); v {
	case "true":
		return true
	case "false":
		return false
	default:
		t.Fatalf("%s: cell %s = %q, want a boolean", id, name, v)
		return false
	}
}

func TestR100toolsbCatalogMatchesTS(t *testing.T) {
	source := r100toolsbTSCatalogSource(t)

	t.Run("language", func(t *testing.T) {
		ids, rows := r100toolsbMatrixRows(t, source, "const languageModelDefinitions = {", "} satisfies Record<string, MiniMaxLanguageModelRow>;")
		if len(ids) == 0 {
			t.Fatal("no language rows parsed")
		}
		if len(ids) != len(minimaxLanguageModelMatrix) {
			t.Fatalf("TS has %d language rows, Go %d", len(ids), len(minimaxLanguageModelMatrix))
		}
		for _, id := range ids {
			text := rows[id]
			want := minimaxLanguageModelRow{
				mediaURLs:            r100toolsbBool(t, id, text, "mediaUrls"),
				samplingWithThinking: r100toolsbBool(t, id, text, "samplingWithThinking"),
				cacheControl:         minimaxCacheControlNamespace(strings.Trim(r100toolsbField(t, id, text, "cacheControl"), "'")),
				reasoning:            minimaxReasoningMode(strings.Trim(r100toolsbField(t, id, text, "reasoning"), "'")),
			}
			if v := r100toolsbField(t, id, text, "maxTemperature"); v != "undefined" {
				f, err := strconv.ParseFloat(v, 64)
				if err != nil {
					t.Fatalf("%s: maxTemperature %q: %v", id, v, err)
				}
				want.maxTemperature = &f
			}
			got, ok := minimaxLanguageModelMatrix[id]
			if !ok {
				t.Errorf("%s: row missing in Go", id)
				continue
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s: Go row %+v, TS row %+v", id, got, want)
			}
		}
	})

	t.Run("video", func(t *testing.T) {
		ids, rows := r100toolsbMatrixRows(t, source, "const videoModelDefinitions = {", "} satisfies Record<string, MiniMaxVideoModelRow>;")
		if len(ids) == 0 {
			t.Fatal("no video rows parsed")
		}
		if len(ids) != len(minimaxVideoModelMatrix) {
			t.Fatalf("TS has %d video rows, Go %d", len(ids), len(minimaxVideoModelMatrix))
		}
		for _, id := range ids {
			text := rows[id]
			minDuration, err := strconv.Atoi(r100toolsbField(t, id, text, "minDurationSeconds"))
			if err != nil {
				t.Fatal(err)
			}
			var resolutions []string
			for _, m := range regexp.MustCompile(`'([^']+)'`).FindAllStringSubmatch(r100toolsbField(t, id, text, "resolutions"), -1) {
				resolutions = append(resolutions, m[1])
			}
			want := minimaxVideoModelRow{
				resolutions:        resolutions,
				defaultResolution:  strings.Trim(r100toolsbField(t, id, text, "defaultResolution"), "'"),
				minDurationSeconds: minDuration,
				references:         r100toolsbBool(t, id, text, "references"),
			}
			if got := minimaxVideoModelMatrix[id]; !reflect.DeepEqual(got, want) {
				t.Errorf("%s: Go row %+v, TS row %+v", id, got, want)
			}
		}
	})

	// The unlisted video row is one object literal in TS.
	t.Run("unlisted video", func(t *testing.T) {
		i := strings.Index(source, "const unlistedVideoModel: MiniMaxVideoModelRow = {")
		if i < 0 {
			t.Fatal("unlistedVideoModel not found")
		}
		text := source[i:]
		text = text[:strings.Index(text, "};")]
		for _, want := range []string{"resolutions: minimaxVideoResolutions,", "defaultResolution: '2K',", "minDurationSeconds: 5,", "references: true,"} {
			if !strings.Contains(text, want) {
				t.Fatalf("TS unlisted video row changed: missing %q", want)
			}
		}
		got := minimaxUnlistedVideoModelRow()
		if !reflect.DeepEqual(got.resolutions, []string{"480P", "768P", "2K"}) || got.defaultResolution != "2K" || got.minDurationSeconds != 5 || !got.references {
			t.Fatalf("Go unlisted video row = %+v", got)
		}
	})

	// The two fallback rows of an unlisted language model ID.
	t.Run("unlisted language", func(t *testing.T) {
		i := strings.Index(source, "return m31OrLater")
		if i < 0 {
			t.Fatal("m31OrLater fallback not found")
		}
		text := source[i:]
		text = text[:strings.Index(text, "};\n}")]
		for _, want := range []string{
			"mediaUrls: true,", "maxTemperature: 2,", "samplingWithThinking: true,", "cacheControl: 'minimax',", "reasoning: 'effort',",
			"mediaUrls: false,", "maxTemperature: undefined,", "samplingWithThinking: false,", "cacheControl: 'anthropic',", "reasoning: 'budget',",
		} {
			if !strings.Contains(text, want) {
				t.Fatalf("TS unlisted language rows changed: missing %q", want)
			}
		}
	})
}

// Unlisted language model IDs: M3.1 and later behave like M3.1, anything else
// like the legacy rows (TS getUnlistedLanguageModelRow). The version
// components compare as integers.
func TestR100toolsbUnlistedLanguageModelIDs(t *testing.T) {
	m31, legacy := minimaxM31LanguageRow(), minimaxLegacyLanguageRow()
	for id, want := range map[string]minimaxLanguageModelRow{
		"minimax-m3.1":            m31,
		"minimax-m3.1-pro":        m31,
		"minimax-m3.123":          m31,
		"minimax-m3.1.2-preview":  m31,
		"MiniMax-M3.1-Flash":      m31,
		"minimax-m4":              m31,
		"minimax-m10.0":           m31,
		"minimax-m3.0":            legacy,
		"minimax-m3.0.9":          legacy,
		"minimax-m3-highspeed":    legacy,
		"minimax-m2.99":           legacy,
		"minimax-m2.7-new":        legacy,
		"minimax-x":               legacy,
		"":                        legacy,
		"prefix-minimax-m3.1":     legacy,
		"minimax-m3.1flash":       legacy,
		"toString":                legacy,
		"__proto__":               legacy,
		"minimax-m3.1-flash-copy": m31,
	} {
		if got := minimaxLanguageModelRowFor(id); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: row %+v, want %+v", id, got, want)
		}
	}
}

// The listed rows keep the behavior the version parse gave: the observable
// transport cells of every listed ID equal those of the fallback for the same
// ID (TS "no behavior change" snapshot of 32 IDs).
func TestR100toolsbListedRowsEqualVersionFallback(t *testing.T) {
	for id, row := range minimaxLanguageModelMatrix {
		if got := minimaxUnlistedLanguageModelRow(id); !reflect.DeepEqual(got, row) {
			t.Errorf("%s: listed row %+v differs from the version fallback %+v", id, row, got)
		}
	}
	for id, row := range minimaxVideoModelMatrix {
		old := minimaxVideoModelRow{
			resolutions:        map[bool][]string{true: {"768P", "2K"}, false: {"480P", "768P"}}[id == ModelH3],
			defaultResolution:  map[bool]string{true: "2K", false: "768P"}[id == ModelH3],
			minDurationSeconds: map[bool]int{true: 4, false: 5}[id == ModelH3],
			references:         id != ModelH3Max,
		}
		if !reflect.DeepEqual(row, old) {
			t.Errorf("%s: video row %+v, pre-refactor behavior %+v", id, row, old)
		}
	}
}

// A new language model carries its row into the Anthropic transport: the
// request config of an M3.1 row reaches the model, a legacy row leaves the
// base transport alone.
func TestR100toolsbLanguageModelRequestConfig(t *testing.T) {
	p := New(Config{APIKey: "k"})
	for id, wantEffort := range map[string]bool{
		"minimax-m3.1-flash": true, "minimax-m3": false, "minimax-m9": true, "other-model": false,
	} {
		m := NewLanguageModel(p, id)
		if got := m.requestConfig.reasoning == minimaxReasoningEffort; got != wantEffort {
			t.Errorf("%s: effort reasoning = %v, want %v", id, got, wantEffort)
		}
		_, hasImages := m.SupportedURLs()["image/*"]
		if hasImages != wantEffort {
			t.Errorf("%s: image URLs supported = %v, want %v", id, hasImages, wantEffort)
		}
	}
}
