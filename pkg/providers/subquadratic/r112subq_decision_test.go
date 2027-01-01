package subquadratic

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports TS packages/subquadratic/src/subquadratic-decision-model.test.ts
// (5af5999435) with its fixtures in testdata/. Request bodies are compared
// byte for byte; the questions keep the caller's order.

const (
	r112subqDecisionState = "I was charged twice for my subscription this month and nobody has answered my emails for a week. Fix this now."
	r112subqQuestionsWire = `{"department":{"type":"choice","instructions":"Which team should handle this?","criteria":{"billing":"Payments, invoicing, refunds","technical":"Bugs, outages, integrations","sales":"Pricing, upgrades, new accounts"}},` +
		`"is_urgent":{"type":"noul","instructions":"Does this convey urgency?"},` +
		`"frustration":{"type":"score","instructions":"How frustrated is the customer?","criteria":["Calm","Frustrated","Very angry"]}}`
)

func r112subqDecisionFixtureServer(t *testing.T, fixture string) *r112subqServer {
	return r112subqNewServer(t, 200, "application/json", string(r112subqFixture(t, fixture)))
}

func r112subqIsError[T any](err error) (*T, bool) {
	var target *T
	return target, errors.As(err, any(&target))
}

// TS "sends one native request with configured headers".
func TestR112subqDecisionSendsOneNativeRequestWithConfiguredHeaders(t *testing.T) {
	s := r112subqDecisionFixtureServer(t, "decisions.json")
	m := r112subqDecisionModel(t, s, Config{Headers: map[string]string{"x-provider": "custom", "shared": "provider"}})
	opts := r112subqDecisionCall()
	opts.Headers = map[string]string{"shared": "call"}
	if _, err := m.DoDecide(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if m.SpecificationVersion() != "v4" || m.Provider() != "subquadratic.decision" || m.ModelID() != "subq-snap-1.2" ||
		!reflect.DeepEqual(m.SupportedQuestionTypes(), []string{"choice", "score", "boolean"}) {
		t.Fatalf("model %s %s %s %v", m.SpecificationVersion(), m.Provider(), m.ModelID(), m.SupportedQuestionTypes())
	}
	req := s.only(t)
	if req.method != "POST" || req.path != "/systemone" {
		t.Fatalf("request %s %s", req.method, req.path)
	}
	for k, v := range map[string]string{"authorization": "Bearer " + r112subqKey, "content-type": "application/json", "x-provider": "custom", "shared": "call"} {
		if got := req.headers.Get(k); got != v {
			t.Errorf("header %s = %q, want %q", k, got, v)
		}
	}
	if want := `{"model":"subq-snap-1.2","state":"` + r112subqDecisionState + `","questions":` + r112subqQuestionsWire + `}`; req.raw != want {
		t.Fatalf("body\n got %s\nwant %s", req.raw, want)
	}
}

// TS "maps answers and preserves confidence, legends, usage and response metadata".
func TestR112subqDecisionMapsAnswersAndPreservesMetadata(t *testing.T) {
	fixture := r112subqFixtureJSON(t, "decisions.json")
	answers := fixture["answers"].(map[string]interface{})
	probs := func(id string) map[string]float64 {
		out := map[string]float64{}
		for k, v := range answers[id].(map[string]interface{})["probabilities"].(map[string]interface{}) {
			out[k] = v.(float64)
		}
		return out
	}
	s := r112subqDecisionFixtureServer(t, "decisions.json")
	res, err := r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), r112subqDecisionCall())
	if err != nil {
		t.Fatal(err)
	}
	urgent := answers["is_urgent"].(map[string]interface{})["noul"].(float64)
	score := answers["frustration"].(map[string]interface{})["score"].(float64)
	want := map[string]provider.DecisionAnswer{
		"department":  {Type: "choice", Choice: "billing", Probabilities: probs("department")},
		"is_urgent":   {Type: "boolean", Probability: &urgent},
		"frustration": {Type: "score", Score: &score, Probabilities: probs("frustration")},
	}
	if !reflect.DeepEqual(res.Answers, want) {
		t.Fatalf("answers %+v", res.Answers)
	}
	if res.Rounding != nil || len(res.Warnings) != 0 {
		t.Fatalf("rounding %v warnings %v", res.Rounding, res.Warnings)
	}
	if res.Usage == nil || *res.Usage.InputTokens != 177 || *res.Usage.OutputTokens != 0 {
		t.Fatalf("usage %+v", res.Usage)
	}
	wantMeta := map[string]interface{}{"subquadratic": map[string]interface{}{
		"confidence": map[string]interface{}{
			"department":  answers["department"].(map[string]interface{})["confidence"],
			"frustration": answers["frustration"].(map[string]interface{})["confidence"],
		},
		"legend": map[string]interface{}{"frustration": answers["frustration"].(map[string]interface{})["legend"]},
	}}
	if !reflect.DeepEqual(res.ProviderMetadata, wantMeta) {
		t.Fatalf("metadata %#v", res.ProviderMetadata)
	}
	r := res.Response
	if r == nil || r.ModelID != "subq-snap-1.2" || r.Headers["x-trace"] != "trace-1" || !reflect.DeepEqual(r.Body, fixture) {
		t.Fatalf("response %+v", r)
	}
}

// TS "sends images as top-level plain base64 and joins the remaining state".
func TestR112subqDecisionSendsImagesAsTopLevelPlainBase64(t *testing.T) {
	s := r112subqDecisionFixtureServer(t, "decisions-image.json")
	m := r112subqDecisionModel(t, s, Config{})
	res, err := m.DoDecide(context.Background(), provider.DecisionCallOptions{
		State: []provider.DecisionStatePart{
			provider.DecisionTextPart("Classify the animal."),
			r112subqFileData("image", r112subqPNG),
			r112subqFileString("image/webp", "UklGRg=="),
			provider.DecisionJSONPart(map[string]interface{}{"source": "upload"}),
		},
		Questions:     map[string]provider.DecisionQuestion{"animal": {Type: "choice", Instructions: "Which animal is shown?", Criteria: map[string]interface{}{"cat": nil, "dog": nil, "bird": nil}}},
		CriteriaOrder: map[string][]string{"animal": {"cat", "dog", "bird"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"model":"subq-snap-1.2","state":"Classify the animal.\n{\"source\":\"upload\"}",` +
		`"images":[{"mediaType":"image/png","base64":"iVBORw0KGgo="},{"mediaType":"image/webp","base64":"UklGRg=="}],` +
		`"questions":{"animal":{"type":"choice","instructions":"Which animal is shown?","criteria":{"cat":null,"dog":null,"bird":null}}}}`
	if got := s.only(t).raw; got != want {
		t.Fatalf("body\n got %s\nwant %s", got, want)
	}
	if *res.Usage.InputTokens != 345 || *res.Usage.OutputTokens != 0 {
		t.Fatalf("usage %+v", res.Usage)
	}
}

// TS "sends %s": a single JSON object as structured state, image-only state as null.
// TS: packages/subquadratic/src/subquadratic-decision-model.test.ts :: sends %s
func TestR112subqDecisionSendsStructuredAndNullState(t *testing.T) {
	for _, c := range []struct {
		name  string
		state []provider.DecisionStatePart
		want  string
	}{
		{"a single JSON object as structured state", []provider.DecisionStatePart{provider.DecisionJSONPart(map[string]interface{}{"message": "Refund me"})},
			`{"model":"subq-snap-1.2","state":{"message":"Refund me"},"questions":{"is_urgent":{"type":"noul","instructions":"Does this convey urgency?"}}}`},
		{"image-only state as null", []provider.DecisionStatePart{r112subqFileData("image/png", r112subqPNG)},
			`{"model":"subq-snap-1.2","state":null,"images":[{"mediaType":"image/png","base64":"iVBORw0KGgo="}],"questions":{"is_urgent":{"type":"noul","instructions":"Does this convey urgency?"}}}`},
		{"no state parts as null", nil,
			`{"model":"subq-snap-1.2","state":null,"questions":{"is_urgent":{"type":"noul","instructions":"Does this convey urgency?"}}}`},
		{"a single array as structured state", []provider.DecisionStatePart{provider.DecisionJSONPart([]interface{}{"a", float64(1)})},
			`{"model":"subq-snap-1.2","state":["a",1],"questions":{"is_urgent":{"type":"noul","instructions":"Does this convey urgency?"}}}`},
		{"a single number as text", []provider.DecisionStatePart{provider.DecisionJSONPart(float64(5))},
			`{"model":"subq-snap-1.2","state":"5","questions":{"is_urgent":{"type":"noul","instructions":"Does this convey urgency?"}}}`},
		{"a single null as text", []provider.DecisionStatePart{provider.DecisionJSONPart(nil)},
			`{"model":"subq-snap-1.2","state":"null","questions":{"is_urgent":{"type":"noul","instructions":"Does this convey urgency?"}}}`},
		{"two parts joined by newline", []provider.DecisionStatePart{provider.DecisionTextPart("a"), provider.DecisionJSONPart(true)},
			`{"model":"subq-snap-1.2","state":"a\ntrue","questions":{"is_urgent":{"type":"noul","instructions":"Does this convey urgency?"}}}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			fixture := r112subqFixtureJSON(t, "decisions.json")
			s := r112subqNewServer(t, 200, "application/json", r112subqJSONString(t, map[string]interface{}{"answers": map[string]interface{}{"is_urgent": fixture["answers"].(map[string]interface{})["is_urgent"]}}))
			_, err := r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), provider.DecisionCallOptions{
				State:     c.state,
				Questions: map[string]provider.DecisionQuestion{"is_urgent": {Type: "boolean", Instructions: "Does this convey urgency?"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := s.only(t).raw; got != c.want {
				t.Fatalf("body\n got %s\nwant %s", got, c.want)
			}
		})
	}
}

// TS "rejects %s before HTTP": unsupported image types, undetectable media
// types, non-image media, URL file data (plus the Go file reference, text and
// legacy URL forms).
// TS: packages/subquadratic/src/subquadratic-decision-model.test.ts :: rejects %s before HTTP
func TestR112subqDecisionRejectsBadStateBeforeHTTP(t *testing.T) {
	for _, c := range []struct {
		name  string
		state provider.DecisionStatePart
		want  string
	}{
		{"unsupported image types", r112subqFileString("image/gif", "R0lGOD=="), "SubQ decision image media type: image/gif"},
		{"undetectable media types", r112subqFileData("image", []byte{1, 2, 3}), "SubQ decision image media type: image"},
		{"non-image media", r112subqFileString("audio/wav", "UklGRg=="), "SubQ decision file media type: audio/wav"},
		{"URL file data", provider.DecisionFilePart(types.FileContent{MediaType: "image/png", FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/a.png"}}), "SubQ decision file input: url"},
		{"legacy URL field", provider.DecisionFilePart(types.FileContent{MediaType: "image/png", URL: "https://example.com/a.png"}), "SubQ decision file input: url"},
		{"legacy URL field in FileData", provider.DecisionFilePart(types.FileContent{MediaType: "image/png", FileData: types.FileData{URL: "https://example.com/a.png"}}), "SubQ decision file input: url"},
		{"file reference", provider.DecisionFilePart(types.FileContent{MediaType: "image/png", FileData: types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"subquadratic": "file-1"}}}), "SubQ decision file input: reference"},
		{"legacy reference field", provider.DecisionFilePart(types.FileContent{MediaType: "image/png", Reference: "file-1"}), "SubQ decision file input: reference"},
		{"text file data", provider.DecisionFilePart(types.FileContent{MediaType: "image/png", FileData: types.FileData{Type: types.FileDataTypeText, Text: "x"}}), "SubQ decision file input: text"},
		{"legacy text field", provider.DecisionFilePart(types.FileContent{MediaType: "image/png", Text: "x"}), "SubQ decision file input: text"},
		{"nil file", provider.DecisionStatePart{Type: "file"}, "SubQ decision file input: undefined"},
		{"uppercase image subtype", r112subqFileString("image/PNG", "UklGRg=="), "SubQ decision image media type: image/PNG"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := r112subqNewServer(t, 500, "application/json", `{}`)
			s.respond = func(http_ http.ResponseWriter, r *http.Request) bool {
				t.Errorf("request sent: %s %s", r.Method, r.URL)
				return false
			}
			opts := r112subqDecisionCall()
			opts.State = []provider.DecisionStatePart{c.state}
			_, err := r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), opts)
			bad, ok := r112subqIsError[providererrors.UnsupportedFunctionalityError](err)
			if !ok || bad.Functionality != c.want {
				t.Fatalf("err %#v, want unsupported %q", err, c.want)
			}
			if n := s.count(); n != 0 {
				t.Fatalf("%d requests sent", n)
			}
		})
	}
}

// TS "rejects Box questions before HTTP".
func TestR112subqDecisionRejectsBoxQuestionsBeforeHTTP(t *testing.T) {
	s := r112subqDecisionFixtureServer(t, "decisions.json")
	_, err := r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), provider.DecisionCallOptions{
		State:     []provider.DecisionStatePart{provider.DecisionTextPart("x")},
		Questions: map[string]provider.DecisionQuestion{"subject": {Type: "box", Instructions: "The animal."}},
	})
	bad, ok := r112subqIsError[providererrors.UnsupportedFunctionalityError](err)
	if !ok || bad.Functionality != "SubQ decision Box questions" || s.count() != 0 {
		t.Fatalf("err %#v requests %d", err, s.count())
	}
	// A box question without instructions is still a box error, as in TS.
	_, err = r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), provider.DecisionCallOptions{
		State:     []provider.DecisionStatePart{provider.DecisionTextPart("x")},
		Questions: map[string]provider.DecisionQuestion{"subject": {Type: "box"}},
	})
	if _, ok := r112subqIsError[providererrors.UnsupportedFunctionalityError](err); !ok || s.count() != 0 {
		t.Fatalf("err %#v", err)
	}
}

// TS "request limits > rejects %s before HTTP" (7 rows).
func TestR112subqDecisionRequestLimitsRejectBeforeHTTP(t *testing.T) {
	many := map[string]provider.DecisionQuestion{}
	for i := 0; i < 129; i++ {
		many[fmt.Sprint(i)] = provider.DecisionQuestion{Type: "boolean", Instructions: "Does this convey urgency?"}
	}
	choices := map[string]interface{}{}
	for i := 0; i < 256; i++ {
		choices[fmt.Sprint(i)] = nil
	}
	levels := make([]interface{}, 11)
	for i := range levels {
		levels[i] = fmt.Sprint(i)
	}
	for _, c := range []struct {
		name      string
		questions map[string]provider.DecisionQuestion
		argument  string
		message   string
	}{
		{"no questions", map[string]provider.DecisionQuestion{}, "questions", "SubQ decisions support 1 to 128 questions per request."},
		{"more than 128 questions", many, "questions", "SubQ decisions support 1 to 128 questions per request."},
		{"missing instructions", map[string]provider.DecisionQuestion{"is_urgent": {Type: "boolean", Criteria: map[string]interface{}{"true": "Urgent"}}}, "questions.is_urgent.instructions", "SubQ decision questions require instructions."},
		{"a single Choice option", map[string]provider.DecisionQuestion{"department": {Type: "choice", Instructions: "x", Criteria: map[string]interface{}{"billing": nil}}}, "questions.department.criteria", "SubQ Choice questions support 2 to 255 options."},
		{"more than 255 Choice options", map[string]provider.DecisionQuestion{"department": {Type: "choice", Instructions: "x", Criteria: choices}}, "questions.department.criteria", "SubQ Choice questions support 2 to 255 options."},
		{"a single Score level", map[string]provider.DecisionQuestion{"frustration": {Type: "score", Instructions: "x", Criteria: []interface{}{"Calm"}}}, "questions.frustration.criteria", "SubQ Score questions support 2 to 10 levels."},
		{"more than 10 Score levels", map[string]provider.DecisionQuestion{"frustration": {Type: "score", Instructions: "x", Criteria: levels}}, "questions.frustration.criteria", "SubQ Score questions support 2 to 10 levels."},
		{"nil Choice criteria", map[string]provider.DecisionQuestion{"department": {Type: "choice", Instructions: "x"}}, "questions.department.criteria", "SubQ Choice questions support 2 to 255 options."},
		{"nil Score criteria", map[string]provider.DecisionQuestion{"frustration": {Type: "score", Instructions: "x"}}, "questions.frustration.criteria", "SubQ Score questions support 2 to 10 levels."},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := r112subqDecisionFixtureServer(t, "decisions.json")
			_, err := r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), provider.DecisionCallOptions{
				State:     r112subqDecisionCall().State,
				Questions: c.questions,
			})
			bad, ok := r112subqIsError[providererrors.InvalidArgumentError](err)
			if !ok || bad.Field != c.argument || bad.Message != c.message || s.count() != 0 {
				t.Fatalf("err %#v requests %d", err, s.count())
			}
		})
	}
	// The limits' boundaries are accepted.
	fixture := r112subqFixtureJSON(t, "decisions.json")
	two := map[string]interface{}{"a": nil, "b": nil}
	ok := map[string]provider.DecisionQuestion{
		"c255": {Type: "choice", Instructions: "x", Criteria: func() map[string]interface{} {
			m := map[string]interface{}{}
			for i := 0; i < 255; i++ {
				m[fmt.Sprint(i)] = nil
			}
			return m
		}()},
		"c2":  {Type: "choice", Instructions: "x", Criteria: two},
		"s10": {Type: "score", Instructions: "x", Criteria: levels[:10]},
		"s2":  {Type: "score", Instructions: "x", Criteria: levels[:2]},
	}
	answers := map[string]interface{}{}
	probs := map[string]interface{}{"a": 0.5}
	for id, q := range ok {
		if q.Type == "choice" {
			answers[id] = map[string]interface{}{"type": "choice", "choice": "a", "probabilities": probs}
		} else {
			answers[id] = map[string]interface{}{"type": "score", "score": 1, "probabilities": probs}
		}
	}
	_ = fixture
	s := r112subqNewServer(t, 200, "application/json", r112subqJSONString(t, map[string]interface{}{"answers": answers}))
	if _, err := r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), provider.DecisionCallOptions{State: r112subqDecisionCall().State, Questions: ok}); err != nil {
		t.Fatalf("boundary: %v", err)
	}
}

// TS "sends Boolean criteria, null Choice descriptions and null Score levels".
func TestR112subqDecisionSendsBooleanCriteriaAndNulls(t *testing.T) {
	fixture := r112subqFixtureJSON(t, "decisions.json")
	s := r112subqNewServer(t, 200, "application/json", r112subqJSONString(t, map[string]interface{}{"answers": fixture["answers"]}))
	_, err := r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), provider.DecisionCallOptions{
		State: r112subqDecisionCall().State,
		Questions: map[string]provider.DecisionQuestion{
			"department":  {Type: "choice", Instructions: "Which team?", Criteria: map[string]interface{}{"billing": nil, "technical": nil}},
			"is_urgent":   {Type: "boolean", Instructions: "Urgent?", Criteria: map[string]interface{}{"true": "Needs action today"}},
			"frustration": {Type: "score", Instructions: "How frustrated?", Criteria: []interface{}{"Calm", nil, "Very angry"}},
		},
		QuestionOrder: []string{"department", "is_urgent", "frustration"},
		CriteriaOrder: map[string][]string{"department": {"billing", "technical"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"model":"subq-snap-1.2","state":"` + r112subqDecisionState + `","questions":{` +
		`"department":{"type":"choice","instructions":"Which team?","criteria":{"billing":null,"technical":null}},` +
		`"is_urgent":{"type":"noul","instructions":"Urgent?","criteria":{"true":"Needs action today"}},` +
		`"frustration":{"type":"score","instructions":"How frustrated?","criteria":["Calm",null,"Very angry"]}}}`
	if got := s.only(t).raw; got != want {
		t.Fatalf("body\n got %s\nwant %s", got, want)
	}
}

// TS "warns about unsupported settings without adding fields to the request".
func TestR112subqDecisionWarnsAboutUnsupportedSettings(t *testing.T) {
	s := r112subqDecisionFixtureServer(t, "decisions.json")
	opts := r112subqDecisionCall()
	ten := 10
	opts.MaxOutputTokens = &ten
	opts.Reasoning = r112subqLevel(types.ReasoningLow)
	opts.ProviderOptions = map[string]interface{}{"subquadratic": map[string]interface{}{"temperature": 0}}
	res, err := r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	want := []types.Warning{
		{Type: "unsupported", Feature: "maxOutputTokens"},
		{Type: "unsupported", Feature: "reasoning"},
		{Type: "unsupported", Feature: "providerOptions.subquadratic.temperature"},
	}
	if !reflect.DeepEqual(res.Warnings, want) {
		t.Fatalf("warnings %+v", res.Warnings)
	}
	if got := s.only(t).raw; !strings.HasPrefix(got, `{"model":"subq-snap-1.2","state":"`) || strings.Contains(got, "temperature") || strings.Contains(got, "max") || strings.Contains(got, "reasoning") {
		t.Fatalf("body %s", got)
	}
}

// TS "rejects missing and unexpected answers" (3 rows).
func TestR112subqDecisionRejectsMissingAndUnexpectedAnswers(t *testing.T) {
	a := r112subqFixtureJSON(t, "decisions.json")["answers"].(map[string]interface{})
	withExtra := map[string]interface{}{"department": a["department"], "is_urgent": a["is_urgent"], "frustration": a["frustration"], "extra": a["is_urgent"]}
	for name, answers := range map[string]map[string]interface{}{
		"empty":   {},
		"extra":   withExtra,
		"missing": {"department": a["department"], "frustration": a["frustration"]},
	} {
		t.Run(name, func(t *testing.T) {
			s := r112subqNewServer(t, 200, "application/json", r112subqJSONString(t, map[string]interface{}{"answers": answers}))
			_, err := r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), r112subqDecisionCall())
			bad, ok := r112subqIsError[providererrors.InvalidResponseDataError](err)
			if !ok || bad.Message != "SubQ must return exactly one answer for every question." {
				t.Fatalf("err %#v", err)
			}
			if body, _ := bad.Data.(map[string]interface{}); body == nil || body["answers"] == nil {
				t.Fatalf("data %#v", bad.Data)
			}
		})
	}
}

// TS "rejects malformed native responses" (3 rows).
func TestR112subqDecisionRejectsMalformedNativeResponses(t *testing.T) {
	a := r112subqFixtureJSON(t, "decisions.json")["answers"].(map[string]interface{})
	with := func(id string, v interface{}) map[string]interface{} {
		out := map[string]interface{}{}
		for k, val := range a {
			out[k] = val
		}
		out[id] = v
		return out
	}
	for name, answers := range map[string]map[string]interface{}{
		"probability above one":        with("is_urgent", map[string]interface{}{"type": "noul", "noul": 1.01}),
		"choice without probabilities": with("department", map[string]interface{}{"type": "choice", "choice": "technical"}),
		"unknown answer type":          with("is_urgent", map[string]interface{}{"type": "text", "text": "yes"}),
	} {
		t.Run(name, func(t *testing.T) {
			s := r112subqNewServer(t, 200, "application/json", r112subqJSONString(t, map[string]interface{}{"answers": answers}))
			_, err := r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), r112subqDecisionCall())
			apiErr, ok := r112subqIsError[providererrors.ProviderError](err)
			if !ok || !strings.Contains(apiErr.Message, "Invalid JSON response") {
				t.Fatalf("err %#v", err)
			}
		})
	}
}

// TS "preserves SubQ error messages and types".
func TestR112subqDecisionPreservesErrorMessagesAndTypes(t *testing.T) {
	s := r112subqNewServer(t, 422, "application/json", `{"detail":{"error_type":"validation_error","message":"Unknown model 'subq-snap-x'."}}`)
	_, err := r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), r112subqDecisionCall())
	apiErr, ok := r112subqIsError[providererrors.ProviderError](err)
	if !ok || apiErr.Message != "Unknown model 'subq-snap-x'. (validation_error)" || apiErr.StatusCode != 422 {
		t.Fatalf("err %#v", err)
	}
	for _, c := range []struct {
		body, message string
		status        int
	}{
		{`{"detail":{"message":"Boom","error_type":null}}`, "Boom", 500},
		{`{"detail":{"message":"Boom"}}`, "Boom", 500},
		{`{"detail":"nope"}`, "Bad Gateway", 502},
		{`{"detail":{"error_type":"x"}}`, "Bad Gateway", 502},
		{`{"error":{"message":"openai shape"}}`, "Bad Gateway", 502},
	} {
		s := r112subqNewServer(t, c.status, "application/json", c.body)
		_, err := r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), r112subqDecisionCall())
		if apiErr, ok := r112subqIsError[providererrors.ProviderError](err); !ok || apiErr.Message != c.message {
			t.Fatalf("%s: err %#v", c.body, err)
		}
	}
}

// TS "restores the endpoint and authentication across workflow serialization".
// The Go API key is not serialized (known difference): the restored model
// reads SUBQUADRATIC_API_KEY again.
func TestR112subqDecisionRestoresAcrossSerialization(t *testing.T) {
	s := r112subqDecisionFixtureServer(t, "decisions.json")
	m := r112subqDecisionModel(t, s, Config{Headers: map[string]string{"x-provider": "custom"}})
	serialized, err := provider.SerializeDecisionModel(m)
	if err != nil {
		t.Fatal(err)
	}
	if serialized.Provider != "subquadratic.decision" || serialized.ModelID != "subq-snap-1.2" {
		t.Fatalf("serialized %+v", serialized)
	}
	if encoded := r112subqJSONString(t, serialized); strings.Contains(encoded, r112subqKey) || strings.Contains(strings.ToLower(encoded), "apikey") {
		t.Fatalf("credential serialized: %s", encoded)
	}
	t.Setenv("SUBQUADRATIC_API_KEY", "env-key")
	restored, err := provider.DeserializeDecisionModel(serialized)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restored.DoDecide(context.Background(), r112subqDecisionCall()); err != nil {
		t.Fatal(err)
	}
	req := s.only(t)
	if req.path != "/systemone" || req.headers.Get("Authorization") != "Bearer env-key" || req.headers.Get("x-provider") != "custom" {
		t.Fatalf("restored request %s %v", req.path, req.headers)
	}
}
