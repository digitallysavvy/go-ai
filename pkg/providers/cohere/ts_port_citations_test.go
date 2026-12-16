package cohere

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Ports of packages/cohere/src/cohere-citations.test.ts. The TS schema parse
// output (toStrictEqual) has no Go function of its own: ValidateCohereCitations
// checks a value against the schema, and cohereParsedSources builds the sources
// part of the parse output that reaches the provider metadata; the schema cases
// below assert that the value is accepted and that parsed sources equal the
// input.

func tsCohereJSON(t *testing.T, s string) interface{} {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("bad JSON %q: %v", s, err)
	}
	return v
}

func tsCohereGenerateID() string { return "generated-id" }

// TS: packages/cohere/src/cohere-citations.test.ts :: cohereCitationSchema > should accept a citation without optional fields
func TestTSPortCohereCitationSchemaAcceptsCitationWithoutOptionalFields(t *testing.T) {
	if err := providerutils.ValidateCohereCitations(tsCohereJSON(t, `{}`)); err != nil {
		t.Fatalf("ValidateCohereCitations({}) = %v", err)
	}
	// parse output {} : a citation with no sources maps to no source and adds nothing
	if got := mapCohereCitationToSourceID(json.RawMessage(`{}`), tsCohereGenerateID); got != nil {
		t.Errorf("mapped source = %+v", got)
	}
}

// TS: packages/cohere/src/cohere-citations.test.ts :: cohereCitationSchema > should accept a source without a document
func TestTSPortCohereCitationSchemaAcceptsSourceWithoutDocument(t *testing.T) {
	const input = `{"sources":[{"type":"tool","id":"getWeather:0","tool_output":{"sunny":true}}]}`
	if err := providerutils.ValidateCohereCitations(tsCohereJSON(t, input)); err != nil {
		t.Fatalf("ValidateCohereCitations = %v", err)
	}
	parsed, ok := jsonorder.Parse([]byte(input))
	if !ok {
		t.Fatal("input does not parse")
	}
	obj := parsed.(*jsonorder.Object)
	rawSources, _ := obj.Get("sources")
	out := cohereParsedSources(rawSources.([]interface{}))
	want := tsCohereJSON(t, `[{"type":"tool","id":"getWeather:0","tool_output":{"sunny":true}}]`)
	var got interface{}
	b, _ := json.Marshal(out)
	_ = json.Unmarshal(b, &got)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parsed sources = %s, want %v", b, want)
	}
}

// TS: packages/cohere/src/cohere-citations.test.ts :: mapCohereCitationToSource > should map a document citation to a document source
func TestTSPortCohereMapsDocumentCitationToDocumentSource(t *testing.T) {
	source := mapCohereCitationToSourceID(json.RawMessage(`{"start":1,"end":5,"text":"sunny","type":"TEXT_CONTENT","sources":[{"type":"document","id":"doc:0","document":{"id":"doc:0","text":"It is sunny.","title":"weather.txt"}}]}`), tsCohereGenerateID)
	if source == nil {
		t.Fatal("no source")
	}
	if source.SourceType != "document" || source.ID != "generated-id" || source.MediaType != "text/plain" || source.Title != "weather.txt" {
		t.Errorf("source = %+v", source)
	}
	want := tsCohereJSON(t, `{"cohere":{"start":1,"end":5,"text":"sunny","sources":[{"type":"document","id":"doc:0","document":{"id":"doc:0","text":"It is sunny.","title":"weather.txt"}}],"citationType":"TEXT_CONTENT"}}`)
	if got := tsCohereJSON(t, string(source.ProviderMetadata)); !reflect.DeepEqual(got, want) {
		t.Errorf("providerMetadata = %s", source.ProviderMetadata)
	}
}

// TS: packages/cohere/src/cohere-citations.test.ts :: mapCohereCitationToSource > should use the first source with a document
func TestTSPortCohereUsesFirstSourceWithDocument(t *testing.T) {
	source := mapCohereCitationToSourceID(json.RawMessage(`{"sources":[{"type":"tool","id":"getWeather:0","tool_output":{}},{"type":"document","document":{"title":"second.txt"}},{"type":"document","document":{"title":"third.txt"}}]}`), tsCohereGenerateID)
	if source == nil || source.Title != "second.txt" {
		t.Fatalf("source = %+v, want title second.txt", source)
	}
}

// TS: packages/cohere/src/cohere-citations.test.ts :: mapCohereCitationToSource > should fall back to "Document" for an empty title (%s)
func TestTSPortCohereFallsBackToDocumentTitle(t *testing.T) {
	// TS values: undefined (key absent), '' and null.
	for name, doc := range map[string]string{"undefined": `{}`, "empty string": `{"title":""}`, "null": `{"title":null}`} {
		t.Run(name, func(t *testing.T) {
			source := mapCohereCitationToSourceID(json.RawMessage(`{"sources":[{"type":"document","document":`+doc+`}]}`), tsCohereGenerateID)
			if source == nil || source.Title != "Document" {
				t.Fatalf("source = %+v, want title Document", source)
			}
		})
	}
}

// TS: packages/cohere/src/cohere-citations.test.ts :: mapCohereCitationToSource > should omit absent citation fields from the provider metadata
func TestTSPortCohereOmitsAbsentCitationFieldsFromProviderMetadata(t *testing.T) {
	source := mapCohereCitationToSourceID(json.RawMessage(`{"sources":[{"document":{"text":"It is sunny."}}]}`), tsCohereGenerateID)
	if source == nil {
		t.Fatal("no source")
	}
	want := tsCohereJSON(t, `{"cohere":{"sources":[{"document":{"text":"It is sunny."}}]}}`)
	if got := tsCohereJSON(t, string(source.ProviderMetadata)); !reflect.DeepEqual(got, want) {
		t.Errorf("providerMetadata = %s", source.ProviderMetadata)
	}
}

// TS: packages/cohere/src/cohere-citations.test.ts :: mapCohereCitationToSource > should not emit a source for tool-only citations
func TestTSPortCohereNoSourceForToolOnlyCitations(t *testing.T) {
	if got := mapCohereCitationToSourceID(json.RawMessage(`{"start":1,"end":5,"text":"sunny","sources":[{"type":"tool","id":"getWeather:0","tool_output":{"sunny":true}}],"type":"TEXT_CONTENT"}`), tsCohereGenerateID); got != nil {
		t.Errorf("source = %+v, want none", got)
	}
}

// TS: packages/cohere/src/cohere-citations.test.ts :: mapCohereCitationToSource > should not emit a source for citations without sources
func TestTSPortCohereNoSourceForCitationsWithoutSources(t *testing.T) {
	for name, in := range map[string]string{"empty citation": `{}`, "sources null": `{"sources":null}`} {
		t.Run(name, func(t *testing.T) {
			if got := mapCohereCitationToSourceID(json.RawMessage(in), tsCohereGenerateID); got != nil {
				t.Errorf("source = %+v, want none", got)
			}
		})
	}
}
