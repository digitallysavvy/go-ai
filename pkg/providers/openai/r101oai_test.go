package openai

import (
	"io"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS openai-responses-language-model.test.ts "should parse a response.completed
// event that is larger than the default maximum event size" also asserts the
// finish reason (read only from response.completed): unified "stop".
func TestR101oaiResponsesOver64MiBEventFinishesWithStop(t *testing.T) {
	r := r100provbBigEvent(
		`data: {"type":"response.completed","response":{"id":"resp_1","created_at":1741269019,"model":"gpt-5.4","service_tier":"default","usage":{"input_tokens":10,"input_tokens_details":{"cached_tokens":0},"output_tokens":20,"output_tokens_details":{"reasoning_tokens":0}},"output":[{"type":"image_generation_call","id":"ig_1","status":"completed","result":"`,
		"\"}]}}\n\n")
	s := newResponsesStream(io.NopCloser(r), false)
	var finish *provider.StreamChunk
	for {
		c, err := s.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if c.Type == provider.ChunkTypeFinish {
			finish = c
		}
	}
	if finish == nil || finish.FinishReason != types.FinishReasonStop {
		t.Fatalf("finish = %+v, want finish reason stop", finish)
	}
}

// r101oaiTSCatalog returns the TS openai-model-catalog.ts text, or skips.
func r101oaiTSCatalog(t *testing.T) string {
	t.Helper()
	return portprovbTSCatalogSource(t)
}

// r101oaiBlock returns the text of `const <name> = {` up to its closing
// `} satisfies` line.
func r101oaiBlock(t *testing.T, source, name string) string {
	t.Helper()
	start := strings.Index(source, "const "+name+" = {")
	if start < 0 {
		t.Fatalf("%s not found in the TS catalog", name)
	}
	end := strings.Index(source[start:], "\n} satisfies")
	if end < 0 {
		t.Fatalf("end of %s not found", name)
	}
	return source[start : start+end]
}

// TS openaiTranscriptionModelEntries: every entry with declared capabilities
// has the same transcription / streaming / streamingDelay support and request
// config in the Go catalog, an `undefined` entry has no Go entry (it falls to
// the custom-model fallback), and the Go catalog has no extra entry.
func TestR101oaiTranscriptionCatalogMatchesTS(t *testing.T) {
	body := r101oaiBlock(t, r101oaiTSCatalog(t), "openaiTranscriptionModelEntries")
	entryRe := regexp.MustCompile(`(?m)^  '([^']+)': (undefined,|\{)$`)
	locs := entryRe.FindAllStringSubmatchIndex(body, -1)
	if len(locs) < 9 {
		t.Fatalf("parsed %d TS entries, want at least 9", len(locs))
	}
	boolRe := func(name string) *regexp.Regexp {
		return regexp.MustCompile(`(?m)^        ` + name + `: (true|false),$`)
	}
	sup := func(v string) transcriptionSupport {
		if v == "true" {
			return transcriptionSupportYes
		}
		return transcriptionSupportNo
	}
	var tsIDs []string
	for i, loc := range locs {
		id := body[loc[2]:loc[3]]
		if body[loc[4]:loc[5]] == "undefined," {
			if _, ok := openaiTranscriptionModelEntries[id]; ok {
				t.Errorf("%s: TS entry is undefined, Go has one", id)
			}
			continue
		}
		tsIDs = append(tsIDs, id)
		end := len(body)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		text := body[loc[1]:end]
		get := func(name string) string {
			m := boolRe(name).FindStringSubmatch(text)
			if m == nil {
				t.Fatalf("%s: column %s missing", id, name)
			}
			return m[1]
		}
		want := transcriptionModelEntry{
			rest:           sup(get("transcription")),
			streaming:      sup(get("streaming")),
			streamingDelay: sup(get("streamingDelay")),
			languageField:  "language",
		}
		if m := regexp.MustCompile(`languageField: '([a-z]+)'`).FindStringSubmatch(text); m != nil {
			want.languageField = m[1]
		}
		if m := regexp.MustCompile(`responseFormat: '([a-z_]+)'`).FindStringSubmatch(text); m != nil {
			want.responseFormat = m[1]
		}
		if m := regexp.MustCompile(`chunkingStrategy: '([a-z]+)'`).FindStringSubmatch(text); m != nil {
			want.chunkingStrategy = m[1]
		}
		if got := openaiTranscriptionModelEntries[id]; got != want {
			t.Errorf("%s: got %+v want %+v", id, got, want)
		}
	}
	var goIDs []string
	for id := range openaiTranscriptionModelEntries {
		goIDs = append(goIDs, id)
	}
	sort.Strings(goIDs)
	sort.Strings(tsIDs)
	if strings.Join(goIDs, ",") != strings.Join(tsIDs, ",") {
		t.Errorf("Go transcription IDs %v differ from TS %v", goIDs, tsIDs)
	}
	// the snapshot base IDs
	m := regexp.MustCompile(`(?s)const transcriptionSnapshotModelIds = \[(.*?)\] as const;`).FindStringSubmatch(r101oaiTSCatalog(t))
	if m == nil {
		t.Fatal("transcriptionSnapshotModelIds not found")
	}
	var snaps []string
	for _, q := range regexp.MustCompile(`'([^']+)'`).FindAllStringSubmatch(m[1], -1) {
		snaps = append(snaps, q[1])
	}
	if strings.Join(snaps, ",") != strings.Join(transcriptionSnapshotModelIDs, ",") {
		t.Errorf("snapshot base IDs: Go %v, TS %v", transcriptionSnapshotModelIDs, snaps)
	}
}

// TS openaiDiscontinuedModelIds is the same list, in the same order.
func TestR101oaiDiscontinuedModelIDsMatchTS(t *testing.T) {
	m := regexp.MustCompile(`(?s)export const openaiDiscontinuedModelIds = \[(.*?)\] as const`).FindStringSubmatch(r101oaiTSCatalog(t))
	if m == nil {
		t.Fatal("openaiDiscontinuedModelIds not found")
	}
	var want []string
	for _, q := range regexp.MustCompile(`'([^']+)'`).FindAllStringSubmatch(m[1], -1) {
		want = append(want, q[1])
	}
	want = append(want, "gpt-4.1-nano", "gpt-image-1-mini", "gpt-image-1.5")
	if len(want) < 13 || strings.Join(want, ",") != strings.Join(DiscontinuedModelIDs, ",") {
		t.Errorf("DiscontinuedModelIDs = %v, TS %v", DiscontinuedModelIDs, want)
	}
}

// TS OpenAIModelIds: every ID of the realtime and speech translation catalogs
// has a constant.
func TestR101oaiRealtimeAndTranslationModelIDConstants(t *testing.T) {
	for constant, want := range map[string]string{
		ModelGPTRealtime:          "gpt-realtime",
		ModelGPTLive1:             "gpt-live-1",
		ModelGPTRealtimeTranslate: "gpt-realtime-translate",
	} {
		if constant != want {
			t.Errorf("constant = %q, want %q", constant, want)
		}
	}
	if !knownLiveModelIDs[ModelGPTLive1] {
		t.Errorf("%s is not a known Live model", ModelGPTLive1)
	}
}
