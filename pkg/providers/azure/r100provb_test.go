package azure

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func r100provbTSCatalog(t *testing.T) string {
	t.Helper()
	rel := filepath.Join("packages", "azure", "src", "azure-model-catalog.ts")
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
	t.Skip("Skipping: TS checkout (ai/packages/azure/src/azure-model-catalog.ts) not found; set GOAI_TS_REPO")
	return ""
}

// Flagged item 5: the Azure capability catalog (TS azureModelCatalog). Every
// TS entry is in the Go catalog with the same request config, and the Go
// catalog has no extra entry.
func TestPortprovbAzureCatalogMatchesTS(t *testing.T) {
	source := r100provbTSCatalog(t)
	start := strings.Index(source, "export const azureModelCatalog")
	end := strings.Index(source, "export function getAzureModelEntry")
	if start < 0 || end < start {
		t.Fatal("azureModelCatalog not found")
	}
	body := source[start:end]
	want := map[string]azureModelRow{}

	imageRe := regexp.MustCompile(`'([^']+)': imageEntry\((\{[^}]*\})?\)`)
	for _, m := range imageRe.FindAllStringSubmatch(body, -1) {
		want[m[1]] = azureModelRow{
			kind:         azureKindMAIImage,
			webGrounding: strings.Contains(m[2], "webGrounding: true"),
			background:   strings.Contains(m[2], "background: true"),
		}
	}
	speechRe := regexp.MustCompile(`'([^']+)': speechEntry\('([^']+)'\)`)
	for _, m := range speechRe.FindAllStringSubmatch(body, -1) {
		want[m[1]] = azureModelRow{kind: azureKindSpeechVoice, voiceModel: m[2]}
	}
	transcribeRe := regexp.MustCompile(`'([^']+)': transcriptionEntry\('([^']+)', (true|false)\)`)
	for _, m := range transcribeRe.FindAllStringSubmatch(body, -1) {
		want[m[1]] = azureModelRow{kind: azureKindSpeechTranscription, transcribeName: m[2], supportsTimestamps: m[3] == "true"}
	}
	// the one entry written out in full: MAI streaming transcription
	streamRe := regexp.MustCompile(`'([^']+)': \{\n    capabilities: \{\n      transcription: \{\n        transcription: false,\n        streaming: true,`)
	for _, m := range streamRe.FindAllStringSubmatch(body, -1) {
		if !strings.Contains(body, "requestConfig: { transcription: { api: 'mai' } }") {
			t.Fatal("the TS streaming entry no longer uses the MAI API")
		}
		want[m[1]] = azureModelRow{kind: azureKindMAIStreamingTranscription}
	}
	// every entry key in the TS body is accounted for
	var keys []string
	for _, m := range regexp.MustCompile(`(?m)^  '([^']+)': `).FindAllStringSubmatch(body, -1) {
		keys = append(keys, m[1])
	}
	var wantIDs, goIDs []string
	for id := range want {
		wantIDs = append(wantIDs, id)
	}
	for id := range azureModelCatalog {
		goIDs = append(goIDs, id)
	}
	sort.Strings(keys)
	sort.Strings(wantIDs)
	sort.Strings(goIDs)
	if len(keys) < 14 || !reflect.DeepEqual(keys, wantIDs) {
		t.Fatalf("the parser missed TS entries: keys %v, parsed %v", keys, wantIDs)
	}
	if !reflect.DeepEqual(goIDs, wantIDs) {
		t.Errorf("Go catalog IDs %v differ from TS %v", goIDs, wantIDs)
	}
	for id, row := range want {
		if got := azureModelCatalog[id]; got != row {
			t.Errorf("%s: got %+v want %+v", id, got, row)
		}
	}
	// getAzureModelEntry lowercases the model ID (TS toLowerCase) and only
	// answers for listed IDs.
	if row, ok := getAzureModelEntry("MAI-Voice-2.1-Flash"); !ok || row.voiceModel != "MAI-Voice-2.1-Flash" {
		t.Errorf("mixed-case lookup = %+v %v", row, ok)
	}
	for _, id := range []string{"mai-voice-3", "constructor", "", "tts-1"} {
		if _, ok := getAzureModelEntry(id); ok {
			t.Errorf("%q must not be listed", id)
		}
	}
}

// The three routing helpers read the one catalog: kinds do not leak into each
// other (an image ID is not a voice, a voice is not a transcription model).
func TestR100provbAzureCatalogKindsAreExclusive(t *testing.T) {
	for id, row := range azureModelCatalog {
		isImage := isMAIImageModel(id)
		_, isVoice := getMAIVoiceModel(id)
		tm, isTranscribe := getMAITranscribeModel(id)
		isStreaming := isMAITranscribeStreaming(id)
		want := [4]bool{row.kind == azureKindMAIImage, row.kind == azureKindSpeechVoice, row.kind == azureKindSpeechTranscription, row.kind == azureKindMAIStreamingTranscription}
		if got := [4]bool{isImage, isVoice, isTranscribe, isStreaming}; got != want {
			t.Errorf("%s: routing %v, kind says %v", id, got, want)
		}
		if isTranscribe && (tm.Name != row.transcribeName || tm.SupportsTimestamps != row.supportsTimestamps) {
			t.Errorf("%s: transcribe %+v", id, tm)
		}
	}
}

// TS azure-mai-image-model.test.ts 'advertises background only for MAI-Image-2.7
// models' (and the webGrounding / autoAspectRatio cells of the same entries).
func TestR100provbAzureImageCatalogAdvertisesOptions(t *testing.T) {
	for _, id := range azureModelIDsOfKind(azureKindMAIImage) {
		row, _ := getAzureModelEntry(id)
		is27 := strings.HasPrefix(id, "mai-image-2.7")
		is26or27 := is27 || strings.HasPrefix(id, "mai-image-2.6")
		if row.background != is27 {
			t.Errorf("%s: background = %v", id, row.background)
		}
		if row.webGrounding != is26or27 {
			t.Errorf("%s: webGrounding = %v", id, row.webGrounding)
		}
	}
}
