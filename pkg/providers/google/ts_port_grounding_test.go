package google

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of the groundingMetadataSchema and urlContextMetadata describe blocks
// of packages/google/src/google-language-model.test.ts. Go has no exported
// zod schema: the schema is applied while the response is decoded, so
// safeParse(x).success becomes "DoGenerate on a response carrying x as
// groundingMetadata / urlContextMetadata returns no error and the metadata"
// and success === false becomes "DoGenerate returns an error". Where TS
// asserts parse(x) toEqual x, the Go test compares providerMetadata.google
// with x. The recorded response is a one-text-part Gemini candidate.

func tsGroundingGenerate(t *testing.T, key, metadata string) (map[string]any, error) {
	t.Helper()
	c := &providerCapture{body: `{"candidates":[{"content":{"parts":[{"text":"ok"}],"role":"model"},"finishReason":"STOP","` + key + `":` + metadata + `}]}`}
	p := New(Config{APIKey: "test-api-key", HTTPClient: &http.Client{Transport: c}})
	m, _ := p.LanguageModel("gemini-pro")
	r, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}})
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(r.ProviderMetadata["google"])
	var md map[string]any
	_ = json.Unmarshal(b, &md)
	return md, nil
}

func tsEqualJSON(t *testing.T, got any, wantJSON string) {
	t.Helper()
	var want any
	if err := json.Unmarshal([]byte(wantJSON), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		g, _ := json.Marshal(got)
		t.Fatalf("got  %s\nwant %s", g, wantJSON)
	}
}

const tsFileSearchGrounding = `{"groundingChunks":[{"retrievedContext":{"title":"I, Claudius","text":"A historical novel about the Roman emperor Claudius.","fileSearchStore":"fileSearchStores/test-store","customMetadata":[{"key":"author","stringValue":"Robert Graves"},{"key":"year","numericValue":1934},{"key":"genres","stringListValue":{"values":["historical fiction","novel"]}},{"key":"page","numericValue":0},{"key":"description","stringValue":""},{"key":"tags","stringListValue":{"values":[]}}]}}]}`

// TS: packages/google/src/google-language-model.test.ts :: groundingMetadataSchema > preserves custom metadata on retrieved context chunks
func TestTSPortGroundingPreservesCustomMetadata(t *testing.T) {
	md, err := tsGroundingGenerate(t, "groundingMetadata", tsFileSearchGrounding)
	if err != nil {
		t.Fatal(err)
	}
	tsEqualJSON(t, md["groundingMetadata"], tsFileSearchGrounding)
}

// TS: packages/google/src/google-language-model.test.ts :: groundingMetadataSchema > accepts $name custom metadata
// TS `missing` is customMetadata undefined (key absent); `null` is JSON null.
func TestTSPortGroundingAcceptsNamedCustomMetadata(t *testing.T) {
	for name, cm := range map[string]string{"missing": ``, "null": `,"customMetadata":null`, "empty": `,"customMetadata":[]`} {
		t.Run(name, func(t *testing.T) {
			metadata := `{"groundingChunks":[{"retrievedContext":{` + trimComma(cm) + `}}]}`
			md, err := tsGroundingGenerate(t, "groundingMetadata", metadata)
			if err != nil {
				t.Fatal(err)
			}
			// parse(x) toEqual x: for `missing` and `null` the TS value keeps the
			// same shape; null stays null.
			tsEqualJSON(t, md["groundingMetadata"], metadata)
		})
	}
}

func trimComma(s string) string {
	if len(s) > 0 && s[0] == ',' {
		return s[1:]
	}
	return s
}

// TS: packages/google/src/google-language-model.test.ts :: groundingMetadataSchema > accepts nullish custom metadata values
func TestTSPortGroundingAcceptsNullishCustomMetadataValues(t *testing.T) {
	metadata := `{"groundingChunks":[{"retrievedContext":{"customMetadata":[{"key":"missing"},{"key":"null","stringValue":null,"numericValue":null,"stringListValue":null},{"key":"missing-list","stringListValue":{}},{"key":"null-list","stringListValue":{"values":null}}]}}]}`
	md, err := tsGroundingGenerate(t, "groundingMetadata", metadata)
	if err != nil {
		t.Fatal(err)
	}
	tsEqualJSON(t, md["groundingMetadata"], metadata)
}

// TS: packages/google/src/google-language-model.test.ts :: groundingMetadataSchema > validates complete grounding metadata with web search results
func TestTSPortGroundingWebSearchResults(t *testing.T) {
	md, err := tsGroundingGenerate(t, "groundingMetadata", `{"webSearchQueries":["What's the weather in Chicago this weekend?"],"searchEntryPoint":{"renderedContent":"Sample rendered content for search results"},"groundingChunks":[{"web":{"uri":"https://example.com/weather","title":"Chicago Weather Forecast"}}],"groundingSupports":[{"segment":{"startIndex":0,"endIndex":65,"text":"Chicago weather changes rapidly, so layers let you adjust easily."},"groundingChunkIndices":[0],"confidenceScores":[0.99]}],"retrievalMetadata":{"webDynamicRetrievalScore":0.96879}}`)
	if err != nil {
		t.Fatalf("safeParse should succeed: %v", err)
	}
	if _, present := md["groundingMetadata"]; !present {
		t.Fatalf("groundingMetadata missing: %v", md)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: groundingMetadataSchema > validates groundingChunks[].web with missing title
func TestTSPortGroundingWebMissingTitle(t *testing.T) {
	md, err := tsGroundingGenerate(t, "groundingMetadata", `{"groundingChunks":[{"web":{"uri":"https://example.com/weather"}}]}`)
	if err != nil {
		t.Fatalf("safeParse should succeed: %v", err)
	}
	if _, present := md["groundingMetadata"]; !present {
		t.Fatalf("groundingMetadata missing: %v", md)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: groundingMetadataSchema > validates complete grounding metadata with Vertex AI Search results
func TestTSPortGroundingVertexAiSearch(t *testing.T) {
	md, err := tsGroundingGenerate(t, "groundingMetadata", `{"retrievalQueries":["How to make appointment to renew driving license?"],"groundingChunks":[{"retrievedContext":{"uri":"https://vertexaisearch.cloud.google.com/grounding-api-redirect/AXiHM.....QTN92V5ePQ==","title":"dmv"}}],"groundingSupports":[{"segment":{"startIndex":25,"endIndex":147},"segment_text":"ipsum lorem ...","supportChunkIndices":[1,2],"confidenceScore":[0.9541752,0.97726375]}]}`)
	if err != nil {
		t.Fatalf("safeParse should succeed: %v", err)
	}
	if _, present := md["groundingMetadata"]; !present {
		t.Fatalf("groundingMetadata missing: %v", md)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: groundingMetadataSchema > validates groundingChunks[].retrievedContext with missing title
func TestTSPortGroundingRcMissingTitle(t *testing.T) {
	md, err := tsGroundingGenerate(t, "groundingMetadata", `{"groundingChunks":[{"retrievedContext":{"uri":"https://vertexaisearch.cloud.google.com/grounding-api-redirect/AXiHM.....QTN92V5ePQ=="}}]}`)
	if err != nil {
		t.Fatalf("safeParse should succeed: %v", err)
	}
	if _, present := md["groundingMetadata"]; !present {
		t.Fatalf("groundingMetadata missing: %v", md)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: groundingMetadataSchema > validates groundingChunks[].retrievedContext with fileSearchStore (new format)
func TestTSPortGroundingFilesearchstore(t *testing.T) {
	md, err := tsGroundingGenerate(t, "groundingMetadata", `{"groundingChunks":[{"retrievedContext":{"text":"Sample content for testing...","fileSearchStore":"fileSearchStores/test-store-xyz","title":"Test Document"}}]}`)
	if err != nil {
		t.Fatalf("safeParse should succeed: %v", err)
	}
	if _, present := md["groundingMetadata"]; !present {
		t.Fatalf("groundingMetadata missing: %v", md)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: groundingMetadataSchema > validates groundingChunks[].retrievedContext with fileSearchStore and missing uri
func TestTSPortGroundingFilesearchstoreNoUri(t *testing.T) {
	md, err := tsGroundingGenerate(t, "groundingMetadata", `{"groundingChunks":[{"retrievedContext":{"text":"Content without uri field","fileSearchStore":"fileSearchStores/store-abc"}}]}`)
	if err != nil {
		t.Fatalf("safeParse should succeed: %v", err)
	}
	if _, present := md["groundingMetadata"]; !present {
		t.Fatalf("groundingMetadata missing: %v", md)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: groundingMetadataSchema > validates groundingChunks[].image
func TestTSPortGroundingImage(t *testing.T) {
	md, err := tsGroundingGenerate(t, "groundingMetadata", `{"imageSearchQueries":["Super Bowl halftime show in space"],"groundingChunks":[{"image":{"sourceUri":"https://example.com/article","imageUri":"https://example.com/image.jpg","title":"Image Title","domain":"example.com"}}]}`)
	if err != nil {
		t.Fatalf("safeParse should succeed: %v", err)
	}
	if _, present := md["groundingMetadata"]; !present {
		t.Fatalf("groundingMetadata missing: %v", md)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: groundingMetadataSchema > validates groundingChunks[].image with missing optional fields
func TestTSPortGroundingImageOptional(t *testing.T) {
	md, err := tsGroundingGenerate(t, "groundingMetadata", `{"groundingChunks":[{"image":{"sourceUri":"https://example.com/article","imageUri":"https://example.com/image.jpg"}}]}`)
	if err != nil {
		t.Fatalf("safeParse should succeed: %v", err)
	}
	if _, present := md["groundingMetadata"]; !present {
		t.Fatalf("groundingMetadata missing: %v", md)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: groundingMetadataSchema > validates partial grounding metadata
func TestTSPortGroundingPartial(t *testing.T) {
	md, err := tsGroundingGenerate(t, "groundingMetadata", `{"webSearchQueries":["sample query"]}`)
	if err != nil {
		t.Fatalf("safeParse should succeed: %v", err)
	}
	if _, present := md["groundingMetadata"]; !present {
		t.Fatalf("groundingMetadata missing: %v", md)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: groundingMetadataSchema > validates empty grounding metadata
func TestTSPortGroundingEmpty(t *testing.T) {
	md, err := tsGroundingGenerate(t, "groundingMetadata", `{}`)
	if err != nil {
		t.Fatalf("safeParse should succeed: %v", err)
	}
	if _, present := md["groundingMetadata"]; !present {
		t.Fatalf("groundingMetadata missing: %v", md)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: groundingMetadataSchema > validates grounding metadata with maps chunks
func TestTSPortGroundingMaps(t *testing.T) {
	md, err := tsGroundingGenerate(t, "groundingMetadata", `{"groundingChunks":[{"maps":{"uri":"https://maps.google.com/maps?cid=12345","title":"Best Italian Restaurant","text":"A great Italian restaurant","placeId":"ChIJ12345"}}]}`)
	if err != nil {
		t.Fatalf("safeParse should succeed: %v", err)
	}
	if _, present := md["groundingMetadata"]; !present {
		t.Fatalf("groundingMetadata missing: %v", md)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: groundingMetadataSchema > validates groundingChunks[].maps with missing optional fields
func TestTSPortGroundingMapsOptional(t *testing.T) {
	md, err := tsGroundingGenerate(t, "groundingMetadata", `{"groundingChunks":[{"maps":{"uri":"https://maps.google.com/maps?cid=12345"}}]}`)
	if err != nil {
		t.Fatalf("safeParse should succeed: %v", err)
	}
	if _, present := md["groundingMetadata"]; !present {
		t.Fatalf("groundingMetadata missing: %v", md)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: groundingMetadataSchema > validates metadata with empty retrievalMetadata
func TestTSPortGroundingEmptyRetrievalmetadata(t *testing.T) {
	md, err := tsGroundingGenerate(t, "groundingMetadata", `{"webSearchQueries":["sample query"],"retrievalMetadata":{}}`)
	if err != nil {
		t.Fatalf("safeParse should succeed: %v", err)
	}
	if _, present := md["groundingMetadata"]; !present {
		t.Fatalf("groundingMetadata missing: %v", md)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: groundingMetadataSchema > validates groundingSupports with missing segment
func TestTSPortGroundingSupportMissingSegment(t *testing.T) {
	md, err := tsGroundingGenerate(t, "groundingMetadata", `{"groundingSupports":[{"groundingChunkIndices":[0]}]}`)
	if err != nil {
		t.Fatalf("safeParse should succeed: %v", err)
	}
	if _, present := md["groundingMetadata"]; !present {
		t.Fatalf("groundingMetadata missing: %v", md)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: groundingMetadataSchema > rejects invalid data types
func TestTSPortGroundingInvalidTypes(t *testing.T) {
	md, err := tsGroundingGenerate(t, "groundingMetadata", `{"webSearchQueries":"not an array","groundingSupports":[{"confidenceScores":"not an array"}]}`)
	if err == nil {
		t.Fatalf("safeParse should fail, got metadata %v", md)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: urlContextMetadata > validates complete url context output
func TestTSPortUrlContextValidatesCompleteUrlContextOutput(t *testing.T) {
	md, err := tsGroundingGenerate(t, "urlContextMetadata", `{"urlMetadata":[{"retrievedUrl":"https://example.com/weather","urlRetrievalStatus":"URL_RETRIEVAL_STATUS_SUCCESS"}]}`)
	if err != nil {
		t.Fatalf("safeParse should succeed: %v", err)
	}
	if _, present := md["urlContextMetadata"]; !present {
		t.Fatalf("urlContextMetadata missing: %v", md)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: urlContextMetadata > validates empty url context output
func TestTSPortUrlContextValidatesEmptyUrlContextOutput(t *testing.T) {
	md, err := tsGroundingGenerate(t, "urlContextMetadata", `{"urlMetadata":[]}`)
	if err != nil {
		t.Fatalf("safeParse should succeed: %v", err)
	}
	if _, present := md["urlContextMetadata"]; !present {
		t.Fatalf("urlContextMetadata missing: %v", md)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: urlContextMetadata > validates empty object without urlMetadata key
func TestTSPortUrlContextValidatesEmptyObjectWithoutUrlmetadataKey(t *testing.T) {
	md, err := tsGroundingGenerate(t, "urlContextMetadata", `{}`)
	if err != nil {
		t.Fatalf("safeParse should succeed: %v", err)
	}
	if _, present := md["urlContextMetadata"]; !present {
		t.Fatalf("urlContextMetadata missing: %v", md)
	}
}

// Async headers handling (google-language-model.test.ts). TS `headers` may be
// an (async) function resolved per request; Go takes Config.HeadersFuncCtx
// (the shape openai and the internal client use). The TS inline snapshot lists
// the complete header set the test server saw for a bare model config. A Go
// model is built through the provider, which always adds user-agent and
// x-goog-api-key (the TS provider adds them too, the TS test skips it), so the
// exact-set assertion is made on the request headers minus those two.

func tsHeadersGenerate(t *testing.T, fn func(ctx context.Context) (map[string]string, error), reqHeaders map[string]string) http.Header {
	t.Helper()
	c := &providerCapture{body: `{"candidates":[{"content":{"parts":[{"text":""}],"role":"model"},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":2,"totalTokenCount":3}}`}
	p := New(Config{APIKey: "test-api-key", HeadersFuncCtx: fn, HTTPClient: &http.Client{Transport: c}})
	m, _ := p.LanguageModel("gemini-pro")
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}, Headers: reqHeaders}); err != nil {
		t.Fatal(err)
	}
	return c.first(t).Header
}

// tsWantExactHeaders compares the whole set sent (lower-cased names), after
// removing the two headers the Go provider layer adds.
func tsWantExactHeaders(t *testing.T, got http.Header, want map[string]string) {
	t.Helper()
	have := map[string]string{}
	for k := range got {
		lk := strings.ToLower(k)
		if lk == "user-agent" || lk == "x-goog-api-key" {
			continue
		}
		have[lk] = got.Get(k)
	}
	if !reflect.DeepEqual(have, want) {
		t.Fatalf("headers = %v, want %v", have, want)
	}
}

// TS: packages/google/src/google-language-model.test.ts :: doGenerate > async headers handling > merges async config headers with sync request headers
func TestTSPortAsyncHeadersMerge(t *testing.T) {
	h := tsHeadersGenerate(t, func(context.Context) (map[string]string, error) {
		return map[string]string{"X-Async-Config": "async-config-value", "X-Common": "config-value"}, nil
	}, map[string]string{"X-Sync-Request": "sync-request-value", "X-Common": "request-value"})
	tsWantExactHeaders(t, h, map[string]string{"content-type": "application/json", "x-async-config": "async-config-value", "x-common": "request-value", "x-sync-request": "sync-request-value"})
}

// TS: packages/google/src/google-language-model.test.ts :: doGenerate > async headers handling > handles Promise-based headers
func TestTSPortAsyncHeadersPromise(t *testing.T) {
	h := tsHeadersGenerate(t, func(context.Context) (map[string]string, error) {
		return map[string]string{"X-Promise-Header": "promise-value"}, nil
	}, nil)
	tsWantExactHeaders(t, h, map[string]string{"content-type": "application/json", "x-promise-header": "promise-value"})
}

// TS: packages/google/src/google-language-model.test.ts :: doGenerate > async headers handling > handles async function headers from config
func TestTSPortAsyncHeadersFunction(t *testing.T) {
	h := tsHeadersGenerate(t, func(context.Context) (map[string]string, error) {
		return map[string]string{"X-Async-Header": "async-value"}, nil
	}, nil)
	tsWantExactHeaders(t, h, map[string]string{"content-type": "application/json", "x-async-header": "async-value"})
}

func (c *providerCapture) lastReq() *http.Request {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reqs[len(c.reqs)-1]
}

func TestHeadersFuncPerRequestAndError(t *testing.T) {
	c := &providerCapture{body: `{"candidates":[{"content":{"parts":[{"text":"x"}],"role":"model"},"finishReason":"STOP"}]}`}
	n := 0
	p := New(Config{APIKey: "k", HTTPClient: &http.Client{Transport: c},
		HeadersFunc: func() (map[string]string, error) { return map[string]string{"X-Plain": "p"}, nil },
		HeadersFuncCtx: func(context.Context) (map[string]string, error) {
			n++
			if n == 3 {
				return nil, errors.New("boom")
			}
			return map[string]string{"X-N": fmt.Sprint(n)}, nil
		}})
	m, _ := p.LanguageModel("gemini-pro")
	for i := 1; i <= 2; i++ {
		if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hi"}}); err != nil {
			t.Fatal(err)
		}
		if got := c.lastReq().Header.Get("X-N"); got != fmt.Sprint(i) {
			t.Fatalf("call %d: X-N = %q (resolved per request)", i, got)
		}
		if c.lastReq().Header.Get("X-Plain") != "p" {
			t.Fatal("HeadersFunc not applied")
		}
	}
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hi"}}); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("resolver error must fail the request, got %v", err)
	}
}
