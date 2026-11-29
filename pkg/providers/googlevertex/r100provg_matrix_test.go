package googlevertex

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TS b21f9e18f0 declares every Vertex capability per model ID in
// google-vertex-model-matrix.ts and keeps the ID checks only as the fallback of
// unlisted IDs ("no behavior change"). Go has no catalog type: its request
// settings are the ID predicates. This differential test reads every row of the
// TS matrix (skipped when the TS checkout is absent) and checks that each Go
// predicate agrees with the row, then checks unlisted IDs against the TS
// fallback.

func r100provgMatrixSource(t *testing.T) string {
	t.Helper()
	var roots []string
	if dir := os.Getenv("AI_SDK_TS_DIR"); dir != "" {
		roots = append(roots, dir)
	}
	if wd, err := os.Getwd(); err == nil {
		for dir := wd; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			roots = append(roots, filepath.Join(dir, "ai"))
		}
	}
	for _, root := range roots {
		path := filepath.Join(root, "packages", "google-vertex", "src", "google-vertex-model-matrix.ts")
		if raw, err := os.ReadFile(path); err == nil {
			return string(raw)
		}
	}
	t.Skip("TS checkout (google-vertex-model-matrix.ts) not found; set AI_SDK_TS_DIR")
	return ""
}

// r100provgRows returns, for one `export const <name> = {` ... `} satisfies`
// matrix, every row id with its text.
func r100provgRows(t *testing.T, src, name string) map[string]string {
	t.Helper()
	start := strings.Index(src, "export const "+name+" = {")
	if start < 0 {
		t.Fatalf("matrix %s not found", name)
	}
	rest := src[start:]
	end := strings.Index(rest, "} satisfies")
	if end < 0 {
		t.Fatalf("matrix %s has no end", name)
	}
	body := rest[:end]
	rowRe := regexp.MustCompile(`(?m)^  (?:'([^']+)'|([A-Za-z0-9_]+)): \{`)
	locs := rowRe.FindAllStringSubmatchIndex(body, -1)
	rows := map[string]string{}
	for i, loc := range locs {
		var id string
		if loc[2] >= 0 {
			id = body[loc[2]:loc[3]]
		} else {
			id = body[loc[4]:loc[5]]
		}
		stop := len(body)
		if i+1 < len(locs) {
			stop = locs[i+1][0]
		}
		rows[id] = body[loc[0]:stop]
	}
	if len(rows) == 0 {
		t.Fatalf("matrix %s has no rows", name)
	}
	return rows
}

func r100provgCell(row, cell string) string {
	m := regexp.MustCompile(`\b` + cell + `: '?([A-Za-z0-9_.-]+)'?`).FindStringSubmatch(row)
	if m == nil {
		return ""
	}
	return m[1]
}

func r100provgProvider(t *testing.T) *Provider {
	t.Helper()
	p, err := New(Config{Project: "p", Location: "us-central1", AccessToken: "token"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestR100provgImageRowsAgreeWithGoPredicate(t *testing.T) {
	src := r100provgMatrixSource(t)
	for id, row := range r100provgRows(t, src, "imageModelDefinitions") {
		if got, want := isGeminiModel(id), r100provgCell(row, "api") == "gemini"; got != want {
			t.Errorf("image %s: Go gemini = %v, TS row api gemini = %v", id, got, want)
		}
	}
}

func TestR100provgEmbeddingRowsAgreeWithGoPredicate(t *testing.T) {
	src := r100provgMatrixSource(t)
	p := r100provgProvider(t)
	for id, row := range r100provgRows(t, src, "embeddingModelDefinitions") {
		wantMax, err := strconv.Atoi(r100provgCell(row, "maxEmbeddingsPerCall"))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if got, want := usesEmbedContentEndpoint(id), r100provgCell(row, "endpoint") == "embedContent"; got != want {
			t.Errorf("embedding %s: Go embedContent = %v, TS row = %v", id, got, want)
		}
		if got := NewEmbeddingModel(p, id).MaxEmbeddingsPerCall(); got != wantMax {
			t.Errorf("embedding %s: Go max per call = %d, TS row = %d", id, got, wantMax)
		}
	}
}

func TestR100provgSpeechRowsAgreeWithGoRouting(t *testing.T) {
	src := r100provgMatrixSource(t)
	p := r100provgProvider(t)
	for id, row := range r100provgRows(t, src, "speechModelDefinitions") {
		m, err := p.SpeechModel(id)
		if err != nil {
			t.Fatalf("speech %s: %v", id, err)
		}
		_, cloud := m.(*CloudTTSSpeechModel)
		if want := r100provgCell(row, "api") == "cloud-tts"; cloud != want {
			t.Errorf("speech %s: Go cloud-tts = %v, TS row = %v", id, cloud, want)
		}
	}
}

func TestR100provgTranscriptionRowsAgreeWithGoRouting(t *testing.T) {
	src := r100provgMatrixSource(t)
	p := r100provgProvider(t)
	for id, row := range r100provgRows(t, src, "transcriptionModelDefinitions") {
		m, err := p.TranscriptionModel(id)
		if err != nil {
			t.Fatalf("transcription %s: %v", id, err)
		}
		_, gemini := m.(*GeminiTranscriptionModel)
		if want := r100provgCell(row, "api") == "gemini"; gemini != want {
			t.Errorf("transcription %s: Go gemini = %v, TS row = %v", id, gemini, want)
		}
		if got, want := isLiveGeminiTranscriptionModelID(id), r100provgCell(row, "mode") == "live"; got != want {
			t.Errorf("transcription %s: Go live = %v, TS row = %v", id, got, want)
		}
	}
}

func TestR100provgMaasAndLanguageRowsAgreeWithGo(t *testing.T) {
	src := r100provgMatrixSource(t)
	for id, row := range r100provgRows(t, src, "maasModelDefinitions") {
		body := []byte(`{"model":"` + id + `"}`)
		got := string(applyMaasMaxTokensDefault(body))
		want := `{"model":"` + id + `"}`
		if v := r100provgCell(row, "maxOutputTokens"); v != "undefined" {
			want = `{"max_tokens":` + v + `,"model":"` + id + `"}`
		}
		if got != want {
			t.Errorf("maas %s: Go body = %s, want %s", id, got, want)
		}
		if isEndpointModelID(id) {
			t.Errorf("maas %s: Go treats it as an endpoint", id)
		}
	}
	for id := range r100provgRows(t, src, "languageModelDefinitions") {
		if isEndpointModelID(id) {
			t.Errorf("language %s: Go treats a listed model as an endpoint", id)
		}
	}
}

// Unlisted IDs follow the TS fallback (getUnlisted* in the matrix file): the
// only place that derives anything from the model ID.
func TestR100provgUnlistedIDsFollowTSFallback(t *testing.T) {
	p := r100provgProvider(t)
	for _, id := range []string{
		"endpoints/123", "my-endpoints/1", "gemini-9-pro", "gemini", "gemini-", "chirp", "chirp_9", "chirp3-hd", "xchirp",
		"gemini-embedding-2-foo", "gemini-embedding-3", "tuned/gemini-live", "gemini-x-live", "gemini-3.5-transcribe-live-2",
		"Gemini-3-pro", "constructor", "toString", "meta/llama-4-other-maas", "",
	} {
		if id == "" {
			continue
		}
		if got, want := isEndpointModelID(id), strings.HasPrefix(id, "endpoints/"); got != want {
			t.Errorf("language %q: Go endpoint = %v, TS fallback = %v", id, got, want)
		}
		if got, want := isGeminiModel(id), strings.HasPrefix(id, "gemini-"); got != want {
			t.Errorf("image %q: Go gemini = %v, TS fallback = %v", id, got, want)
		}
		if usesEmbedContentEndpoint(id) {
			t.Errorf("embedding %q: Go embedContent, TS fallback predict", id)
		}
		if got := NewEmbeddingModel(p, id).MaxEmbeddingsPerCall(); got != 250 {
			t.Errorf("embedding %q: Go max per call = %d, TS fallback 250", id, got)
		}
		sm, err := p.SpeechModel(id)
		if err != nil {
			t.Fatalf("speech %q: %v", id, err)
		}
		_, cloud := sm.(*CloudTTSSpeechModel)
		if want := strings.HasPrefix(id, "chirp"); cloud != want {
			t.Errorf("speech %q: Go cloud-tts = %v, TS fallback = %v", id, cloud, want)
		}
		tm, err := p.TranscriptionModel(id)
		if err != nil {
			t.Fatalf("transcription %q: %v", id, err)
		}
		_, gemini := tm.(*GeminiTranscriptionModel)
		if want := strings.HasPrefix(id, "gemini"); gemini != want {
			t.Errorf("transcription %q: Go gemini = %v, TS fallback = %v", id, gemini, want)
		}
		if got, want := isLiveGeminiTranscriptionModelID(id), strings.Contains(id, "-live"); got != want {
			t.Errorf("transcription %q: Go live = %v, TS fallback = %v", id, got, want)
		}
		if out := string(applyMaasMaxTokensDefault([]byte(`{"model":"` + id + `"}`))); out != `{"model":"`+id+`"}` {
			t.Errorf("maas %q: Go injected max_tokens for an unlisted ID: %s", id, out)
		}
	}
}
