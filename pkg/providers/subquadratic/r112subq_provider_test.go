package subquadratic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// Ports TS packages/subquadratic/src/subquadratic-provider.test.ts
// (5af5999435). The TS tests stub fetch; these use a RoundTripper.

type r112subqRoundTrip func(*http.Request) (*http.Response, error)

func (f r112subqRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// r112subqCapturingClient replies 200 with body and records the requests.
type r112subqCapturing struct {
	mu       sync.Mutex
	urls     []string
	headers  []http.Header
	bodies   []string
	response string
}

func (c *r112subqCapturing) client() *http.Client {
	return &http.Client{Transport: r112subqRoundTrip(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		c.urls = append(c.urls, r.URL.String())
		c.headers = append(c.headers, r.Header.Clone())
		c.bodies = append(c.bodies, string(raw))
		c.mu.Unlock()
		return &http.Response{
			StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}},
			Body: io.NopCloser(strings.NewReader(c.response)),
		}, nil
	})}
}

func r112subqRefundCall() provider.DecisionCallOptions {
	return provider.DecisionCallOptions{
		State:     []provider.DecisionStatePart{provider.DecisionTextPart("Refund me.")},
		Questions: map[string]provider.DecisionQuestion{"refund": {Type: "boolean", Instructions: "Refund request?"}},
	}
}

// TS "createSubquadratic > creates chat and decision models and rejects other model types".
func TestR112subqProviderCreatesChatAndDecisionModelsAndRejectsOtherTypes(t *testing.T) {
	p := New(Config{})
	if p.Name() != "subquadratic" {
		t.Fatalf("name %q", p.Name())
	}
	for _, build := range []func(string) (provider.LanguageModel, error){p.LanguageModel, p.ChatModel} {
		m, err := build("subq-savant-1.4")
		if err != nil {
			t.Fatal(err)
		}
		if m.Provider() != "subquadratic.chat" || m.ModelID() != "subq-savant-1.4" || m.SpecificationVersion() != "v4" {
			t.Fatalf("chat model %s %s %s", m.Provider(), m.ModelID(), m.SpecificationVersion())
		}
		if urls := m.(interface{ SupportedURLs() map[string][]string }).SupportedURLs(); len(urls) != 0 {
			t.Fatalf("supportedUrls %v", urls)
		}
	}
	latest, _ := p.ChatModel("subq-savant-latest")
	if latest.ModelID() != "subq-savant-latest" {
		t.Fatalf("latest %s", latest.ModelID())
	}
	d, err := p.DecisionModel("subq-snap-1.2")
	if err != nil || d.Provider() != "subquadratic.decision" || d.ModelID() != "subq-snap-1.2" {
		t.Fatalf("decision %v %v", d, err)
	}
	checks := map[string]func() error{
		"embeddingModel":     func() error { _, err := p.EmbeddingModel("other"); return err },
		"imageModel":         func() error { _, err := p.ImageModel("other"); return err },
		"speechModel":        func() error { _, err := p.SpeechModel("other"); return err },
		"transcriptionModel": func() error { _, err := p.TranscriptionModel("other"); return err },
		"rerankingModel":     func() error { _, err := p.RerankingModel("other"); return err },
	}
	for kind, check := range checks {
		var noSuch *providererrors.NoSuchModelError
		if err := check(); !errors.As(err, &noSuch) || noSuch.ModelID != "other" || noSuch.ModelType != kind {
			t.Errorf("%s: err %#v", kind, err)
		}
	}
	if CreateSubquadratic(Config{}).Name() != "subquadratic" {
		t.Fatal("CreateSubquadratic")
	}
}

// TS "uses explicit or environment keys and the default decision endpoint (explicit=%s)".
func TestR112subqProviderUsesExplicitOrEnvironmentKeysAndDefaultEndpoint(t *testing.T) {
	for _, explicit := range []bool{true, false} {
		t.Run(fmt.Sprintf("explicit=%v", explicit), func(t *testing.T) {
			t.Setenv("SUBQUADRATIC_API_KEY", "env-key")
			c := &r112subqCapturing{response: `{"answers":{"refund":{"type":"noul","noul":0.9}}}`}
			cfg := Config{HTTPClient: c.client()}
			want := "Bearer env-key"
			if explicit {
				cfg.APIKey, want = "explicit-key", "Bearer explicit-key"
			}
			m, err := New(cfg).DecisionModel("subq-snap-latest")
			if err != nil {
				t.Fatal(err)
			}
			res, err := m.DoDecide(context.Background(), r112subqRefundCall())
			if err != nil {
				t.Fatal(err)
			}
			if res.Usage != nil || res.Response.ModelID != "subq-snap-latest" {
				t.Fatalf("usage %v model %s", res.Usage, res.Response.ModelID)
			}
			if c.urls[0] != "https://api.subq.ai/v1/systemone" || c.headers[0].Get("Authorization") != want ||
				!strings.Contains(c.headers[0].Get("User-Agent"), "ai-sdk-subquadratic/"+version.Version) {
				t.Fatalf("url %s auth %s ua %s", c.urls[0], c.headers[0].Get("Authorization"), c.headers[0].Get("User-Agent"))
			}
			if !strings.Contains(c.bodies[0], `"model":"subq-snap-latest"`) {
				t.Fatalf("body %s", c.bodies[0])
			}
		})
	}
}

// TS "sends chat requests to the default and custom base URLs with headers".
func TestR112subqProviderSendsChatRequestsToDefaultAndCustomBaseURLs(t *testing.T) {
	c := &r112subqCapturing{response: string(r112subqFixture(t, "chat-completion.json"))}
	call := func(cfg Config) {
		cfg.APIKey, cfg.HTTPClient = "test-key", c.client()
		m, err := New(cfg).LanguageModel("subq-savant-1.4")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: r112subqPrompt("Hi")}); err != nil {
			t.Fatal(err)
		}
	}
	call(Config{})
	call(Config{BaseURL: "https://example.com/v1/", Headers: map[string]string{"x-custom": "value"}})
	if got := strings.Join(c.urls, ","); got != "https://api.subq.ai/v1/chat/completions,https://example.com/v1/chat/completions" {
		t.Fatalf("urls %s", got)
	}
	h := c.headers[1]
	if h.Get("Authorization") != "Bearer test-key" || h.Get("x-custom") != "value" || !strings.Contains(h.Get("User-Agent"), "ai-sdk-subquadratic/"+version.Version) {
		t.Fatalf("headers %v", h)
	}
}

// TS "loads credentials lazily and reports a missing key".
func TestR112subqProviderLoadsCredentialsLazilyAndReportsMissingKey(t *testing.T) {
	t.Setenv("SUBQUADRATIC_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "openai-must-not-be-used")
	s := r112subqChatServer(t, string(r112subqFixture(t, "chat-completion.json")))
	p := New(Config{BaseURL: s.URL})
	d, err := p.DecisionModel("subq-snap-1.2")
	if err != nil {
		t.Fatal(err)
	}
	_, err = d.DoDecide(context.Background(), r112subqRefundCall())
	if err == nil || !strings.Contains(err.Error(), "SUBQUADRATIC_API_KEY") || !providererrors.IsLoadAPIKeyError(err) {
		t.Fatalf("decision err %v", err)
	}
	m, err := p.LanguageModel("subq-savant-1.4")
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: r112subqPrompt("Hi")})
	if err == nil || !strings.Contains(err.Error(), "SUBQUADRATIC_API_KEY") || !providererrors.IsLoadAPIKeyError(err) {
		t.Fatalf("chat err %v", err)
	}
	if n := s.count(); n != 0 {
		t.Fatalf("%d requests without a key", n)
	}
	// The variable is read per request, after the model was built.
	t.Setenv("SUBQUADRATIC_API_KEY", "late-key")
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: r112subqPrompt("Hi")}); err != nil {
		t.Fatal(err)
	}
	if got := s.only(t).headers.Get("Authorization"); got != "Bearer late-key" {
		t.Fatalf("authorization %q", got)
	}
}

// The API key is sent as Authorization: Bearer; caller headers come after it
// and override it (both models, any spelling of the name); the OpenAI
// environment is never read.
func TestR112subqAuthorizationHeaderAndCallerOverride(t *testing.T) {
	t.Setenv("OPENAI_BASE_URL", "http://127.0.0.1:1/never")
	for _, c := range []struct {
		name    string
		headers map[string]string
		want    string
	}{
		{"key", nil, "Bearer " + r112subqKey},
		{"override", map[string]string{"Authorization": "Bearer from-caller"}, "Bearer from-caller"},
		{"override lower case", map[string]string{"authorization": "Bearer from-caller"}, "Bearer from-caller"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := r112subqChatServer(t, string(r112subqFixture(t, "chat-completion.json")))
			if _, err := r112subqGenerate(t, r112subqChatModel(t, s, Config{Headers: c.headers}), &provider.GenerateOptions{}); err != nil {
				t.Fatal(err)
			}
			if got := s.only(t).headers.Get("Authorization"); got != c.want {
				t.Fatalf("chat authorization %q", got)
			}
			ds := r112subqNewServer(t, 200, "application/json", string(r112subqFixture(t, "decisions.json")))
			if _, err := r112subqDecisionModel(t, ds, Config{Headers: c.headers}).DoDecide(context.Background(), r112subqDecisionCall()); err != nil {
				t.Fatal(err)
			}
			if got := ds.only(t).headers.Get("Authorization"); got != c.want {
				t.Fatalf("decision authorization %q", got)
			}
		})
	}
}

// APIKeyFunc is TS `apiKey` as a function: called per request, an error sends
// nothing, a result is used as is, and setting both key forms is an error.
func TestR112subqAPIKeyFunc(t *testing.T) {
	t.Setenv("SUBQUADRATIC_API_KEY", "env-key-must-not-win")
	var mu sync.Mutex
	calls := 0
	keyFunc := func(context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		return fmt.Sprintf("func-key-%d", calls), nil
	}
	s := r112subqNewServer(t, 200, "application/json", string(r112subqFixture(t, "decisions.json")))
	m := r112subqDecisionModel(t, s, Config{APIKeyFunc: keyFunc})
	for i := 1; i <= 2; i++ {
		if _, err := m.DoDecide(context.Background(), r112subqDecisionCall()); err != nil {
			t.Fatal(err)
		}
	}
	if s.requests[0].headers.Get("Authorization") != "Bearer func-key-1" || s.requests[1].headers.Get("Authorization") != "Bearer func-key-2" {
		t.Fatalf("authorization %v %v", s.requests[0].headers, s.requests[1].headers)
	}

	boom := errors.New("key service down")
	failing := func(context.Context) (string, error) { return "", boom }
	cs := r112subqChatServer(t, string(r112subqFixture(t, "chat-completion.json")))
	chat := r112subqChatModel(t, cs, Config{APIKeyFunc: failing})
	if _, err := r112subqGenerate(t, chat, &provider.GenerateOptions{}); !errors.Is(err, boom) {
		t.Fatalf("chat err %v", err)
	}
	failDecision := r112subqDecisionModel(t, cs, Config{APIKeyFunc: failing})
	if _, err := failDecision.DoDecide(context.Background(), r112subqDecisionCall()); !errors.Is(err, boom) {
		t.Fatalf("decision err %v", err)
	}
	both := r112subqDecisionModel(t, cs, Config{APIKey: r112subqKey, APIKeyFunc: keyFunc})
	if _, err := both.DoDecide(context.Background(), r112subqDecisionCall()); err == nil || strings.Contains(err.Error(), r112subqKey) {
		t.Fatalf("both err %v", err)
	}
	if n := cs.count(); n != 0 {
		t.Fatalf("%d requests sent after key errors", n)
	}
}

// Base URL handling: a trailing slash is removed, a whitespace-only value
// fails every request, an empty value is the default; OPENAI_BASE_URL is
// never read.
func TestR112subqBaseURLHandling(t *testing.T) {
	t.Setenv("OPENAI_BASE_URL", "http://127.0.0.1:1/never")
	c := &r112subqCapturing{response: string(r112subqFixture(t, "decisions.json"))}
	for base, want := range map[string]string{
		"":                           "https://api.subq.ai/v1/systemone",
		"https://example.com/v1/":    "https://example.com/v1/systemone",
		"https://example.com/v1":     "https://example.com/v1/systemone",
		"https://example.com/v1//":   "https://example.com/v1//systemone",
		"https://example.com/a/b/c/": "https://example.com/a/b/c/systemone",
	} {
		c.urls = nil
		d, _ := New(Config{APIKey: "k", BaseURL: base, HTTPClient: c.client()}).DecisionModel("m")
		if _, err := d.DoDecide(context.Background(), r112subqDecisionCall()); err != nil {
			t.Fatalf("%q: %v", base, err)
		}
		if c.urls[0] != want {
			t.Errorf("%q: url %s, want %s", base, c.urls[0], want)
		}
	}
	c.urls = nil
	for _, kind := range []string{"decision", "chat"} {
		p := New(Config{APIKey: "k", BaseURL: "  \t", HTTPClient: c.client()})
		var err error
		if kind == "decision" {
			d, _ := p.DecisionModel("m")
			_, err = d.DoDecide(context.Background(), r112subqDecisionCall())
		} else {
			m, _ := p.LanguageModel("m")
			_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: r112subqPrompt("x")})
		}
		var bad *providererrors.InvalidArgumentError
		if !errors.As(err, &bad) || bad.Field != "baseURL" {
			t.Fatalf("%s: err %v", kind, err)
		}
	}
	if len(c.urls) != 0 {
		t.Fatalf("requests sent: %v", c.urls)
	}
}

// The API key never appears in the printed form of a config, a provider or a
// model, in JSON, in serialized config, in warnings, in errors or in results.
func TestR112subqAPIKeyIsNeverExposed(t *testing.T) {
	key := r112subqFakeKey("secret-key-EXAMPLE")
	cfg := Config{APIKey: key, BaseURL: "https://example.com/v1", Headers: map[string]string{"Authorization": "Bearer " + key, "x-trace": "visible-header-value"}}
	p := New(cfg)
	lm, _ := p.LanguageModel("subq-savant-1.4")
	dm, _ := p.DecisionModel("subq-snap-1.2")
	withFunc := Config{APIKeyFunc: func(context.Context) (string, error) { return key, nil }}

	type wrapper struct{ Cfg Config }
	values := map[string]interface{}{
		"config": cfg, "config ptr": &cfg, "provider": *p, "provider ptr": p, "chat model": lm, "decision model": dm,
		"chat model value": *lm.(*LanguageModel), "decision model value": *dm.(*DecisionModel),
		"nested": wrapper{cfg}, "slice": []Config{cfg}, "map": map[string]Config{"a": cfg}, "func config": withFunc,
	}
	for name, v := range values {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%d", "%x"} {
			out := fmt.Sprintf(verb, v)
			if strings.Contains(out, key) || strings.Contains(out, "visible-header-value") {
				t.Errorf("%s %s exposes a secret: %s", name, verb, out)
			}
		}
		if out := fmt.Sprint(v); strings.Contains(out, key) {
			t.Errorf("%s Sprint exposes the key", name)
		}
	}
	if s := cfg.String(); !strings.Contains(s, "[redacted]") || !strings.Contains(s, "https://example.com/v1") || !strings.Contains(s, "Authorization") {
		t.Errorf("String() = %s", s)
	}
	if s := (Config{}).String(); !strings.Contains(s, "APIKey:unset") {
		t.Errorf("empty String() = %s", s)
	}
	// APIKey and APIKeyFunc are json:"-"; Headers are caller data.
	if encoded, err := json.Marshal(Config{APIKey: key, BaseURL: "https://example.com/v1", Headers: map[string]string{"x-trace": "v"}, APIKeyFunc: withFunc.APIKeyFunc}); err != nil || strings.Contains(string(encoded), key) || strings.Contains(strings.ToLower(string(encoded)), "apikey") {
		t.Errorf("json %s %v", encoded, err)
	}
	for _, serialized := range []provider.SerializedModel{lm.(*LanguageModel).Serialize(), dm.(*DecisionModel).Serialize()} {
		if out := r112subqJSONString(t, serialized) + fmt.Sprintf("%+v", serialized); strings.Contains(out, key) || strings.Contains(strings.ToLower(out), "authorization") {
			t.Errorf("serialized exposes a credential: %s", out)
		}
	}

	// Errors, warnings and results of real calls.
	s := r112subqNewServer(t, 401, "application/json", `{"error":{"message":"bad key","type":"invalid_request_error"}}`)
	chat := r112subqChatModel(t, s, Config{APIKey: key})
	temp := 0.2
	_, err := r112subqGenerate(t, chat, &provider.GenerateOptions{Temperature: &temp})
	if err == nil || strings.Contains(err.Error(), key) || strings.Contains(fmt.Sprintf("%+v %#v", err, err), key) {
		t.Fatalf("chat error exposes the key: %v", err)
	}
	_, err = r112subqDecisionModel(t, s, Config{APIKey: key}).DoDecide(context.Background(), r112subqDecisionCall())
	if err == nil || strings.Contains(err.Error(), key) || strings.Contains(fmt.Sprintf("%+v %#v", err, err), key) {
		t.Fatalf("decision error exposes the key: %v", err)
	}
	ok := r112subqChatServer(t, string(r112subqFixture(t, "chat-completion.json")))
	res, err := r112subqGenerate(t, r112subqChatModel(t, ok, Config{APIKey: key}), &provider.GenerateOptions{Temperature: &temp})
	if err != nil {
		t.Fatal(err)
	}
	if out := fmt.Sprintf("%+v", res); strings.Contains(out, key) || len(res.Warnings) == 0 {
		t.Fatalf("result exposes the key or has no warnings: %v", res.Warnings)
	}
	dok := r112subqNewServer(t, 200, "application/json", string(r112subqFixture(t, "decisions.json")))
	opts := r112subqDecisionCall()
	opts.ProviderOptions = map[string]interface{}{"subquadratic": map[string]interface{}{"x": 1}}
	dres, err := r112subqDecisionModel(t, dok, Config{APIKey: key}).DoDecide(context.Background(), opts)
	if err != nil || strings.Contains(fmt.Sprintf("%+v", dres), key) || len(dres.Warnings) == 0 {
		t.Fatalf("decision result: %v %v", err, dres)
	}
	if !strings.Contains(dok.only(t).headers.Get("Authorization"), key) {
		t.Fatal("the key was not sent")
	}
}

// A caller that supplies the Authorization header itself needs no API key (the
// chat and the decision model agree), and another service's key is never
// forwarded.
func TestR112subqExplicitAuthorizationHeaderNeedsNoKeyAndOpenAIKeyIsNeverForwarded(t *testing.T) {
	t.Setenv("SUBQUADRATIC_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "openai-must-not-be-used")
	cs := r112subqChatServer(t, string(r112subqFixture(t, "chat-completion.json")))
	ds := r112subqNewServer(t, 200, "application/json", string(r112subqFixture(t, "decisions.json")))
	headers := map[string]string{"Authorization": "Bearer from-header"}

	chat := New(Config{BaseURL: cs.URL, Headers: headers})
	m, _ := chat.LanguageModel("subq-savant-1.4")
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: r112subqPrompt("x")}); err != nil {
		t.Fatalf("chat: %v", err)
	}
	d, _ := New(Config{BaseURL: ds.URL, Headers: headers}).DecisionModel("subq-snap-1.2")
	if _, err := d.DoDecide(context.Background(), r112subqDecisionCall()); err != nil {
		t.Fatalf("decision: %v", err)
	}
	for _, s := range []*r112subqServer{cs, ds} {
		if got := s.only(t).headers.Get("Authorization"); got != "Bearer from-header" {
			t.Fatalf("authorization %q", got)
		}
	}

	// No key and no header: an error, nothing sent, the OpenAI key unused.
	before := cs.count() + ds.count()
	m2, _ := New(Config{BaseURL: cs.URL}).LanguageModel("subq-savant-1.4")
	_, cerr := m2.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: r112subqPrompt("x")})
	d2, _ := New(Config{BaseURL: ds.URL}).DecisionModel("subq-snap-1.2")
	_, derr := d2.DoDecide(context.Background(), r112subqDecisionCall())
	if !providererrors.IsLoadAPIKeyError(cerr) || !providererrors.IsLoadAPIKeyError(derr) || cs.count()+ds.count() != before {
		t.Fatalf("chat %v decision %v requests %d", cerr, derr, cs.count()+ds.count()-before)
	}
}
