package googlevertex

import (
	"errors"
	"net/http"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ports of google-vertex-location-validation.test.ts. The TS file runs each
// case over three factories (google, anthropic, maas); Go has the same three
// as Provider.LanguageModel, Provider.AnthropicModel and MaaSProvider.LanguageModel.
// TS `fetch` is an HTTP client whose transport fails the test when used.
//
// Not expressible: the TS empty-string location '' (rejected there). In Go an
// empty Location means unset and falls back to GOOGLE_VERTEX_LOCATION, a
// documented difference, so the '' input is not run.

type lvFetch struct{ t *testing.T }

func (f lvFetch) RoundTrip(*http.Request) (*http.Response, error) {
	f.t.Error("fetch was called")
	return nil, errors.New("unexpected fetch")
}

type lvFactory struct {
	name   string
	create func(t *testing.T, project, location, baseURL string) error
}

func lvFactories() []lvFactory {
	return []lvFactory{
		{"google", func(t *testing.T, project, location, baseURL string) error {
			p, err := New(Config{Project: project, Location: location, BaseURL: baseURL, AccessToken: "t", HTTPClient: &http.Client{Transport: lvFetch{t}}})
			if err != nil {
				return err
			}
			_, err = p.LanguageModel("test-model")
			return err
		}},
		{"anthropic", func(t *testing.T, project, location, baseURL string) error {
			p, err := New(Config{Project: project, Location: location, BaseURL: baseURL, AccessToken: "t", HTTPClient: &http.Client{Transport: lvFetch{t}}})
			if err != nil {
				return err
			}
			_, err = p.AnthropicModel("test-model")
			return err
		}},
		{"maas", func(t *testing.T, project, location, baseURL string) error {
			p := NewMaaS(MaaSConfig{Project: project, Location: location, BaseURL: baseURL, Fetch: &http.Client{Transport: lvFetch{t}},
				GoogleAuthOptions: &GoogleAuthOptions{TokenSource: staticTokenSource("token")}})
			_, err := p.LanguageModel("test-model")
			return err
		}},
	}
}

func lvWantLocationError(t *testing.T, err error) {
	t.Helper()
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) || ia.Field != "location" {
		t.Fatalf("err = %#v, want InvalidArgumentError{Field: location}", err)
	}
}

// TS: packages/google-vertex/src/google-vertex-location-validation.test.ts :: ${name} location validation > rejects %j before fetching
func TestTSPortLocationValidationRejectsBeforeFetching(t *testing.T) {
	for _, f := range lvFactories() {
		for _, location := range []string{"evil.example.com/#", "user@internal:8080/#", "us-east-1/../..", "us east 1", "region\n"} {
			t.Run(f.name+"/"+location, func(t *testing.T) {
				t.Setenv("GOOGLE_VERTEX_LOCATION", "")
				lvWantLocationError(t, f.create(t, "test", location, ""))
			})
		}
	}
}

// TS: packages/google-vertex/src/google-vertex-location-validation.test.ts :: ${name} location validation > accepts %j
func TestTSPortLocationValidationAccepts(t *testing.T) {
	for _, f := range lvFactories() {
		for _, location := range []string{"global", "eu", "us", "us-central1", "us-east5"} {
			t.Run(f.name+"/"+location, func(t *testing.T) {
				t.Setenv("GOOGLE_VERTEX_LOCATION", "")
				if err := f.create(t, "test", location, ""); err != nil {
					t.Fatalf("err = %v, want none", err)
				}
			})
		}
	}
}

// TS: packages/google-vertex/src/google-vertex-location-validation.test.ts :: ${name} location validation > uses the environment location
func TestTSPortLocationValidationUsesEnvironmentLocation(t *testing.T) {
	for _, f := range lvFactories() {
		t.Run(f.name, func(t *testing.T) {
			t.Setenv("GOOGLE_VERTEX_LOCATION", "user@internal/#")
			lvWantLocationError(t, f.create(t, "test", "", ""))
		})
	}
}

// TS: packages/google-vertex/src/google-vertex-location-validation.test.ts :: ${name} location validation > allows a custom URL with an unused invalid location
func TestTSPortLocationValidationAllowsCustomURLWithUnusedInvalidLocation(t *testing.T) {
	for _, f := range lvFactories() {
		t.Run(f.name, func(t *testing.T) {
			if err := f.create(t, "test", "not a region", "https://proxy.example/v1"); err != nil {
				t.Fatalf("err = %v, want none", err)
			}
		})
	}
}

// TS: packages/google-vertex/src/google-vertex-location-validation.test.ts :: ${name} location validation > allows a custom URL without a location
func TestTSPortLocationValidationAllowsCustomURLWithoutLocation(t *testing.T) {
	for _, f := range lvFactories() {
		t.Run(f.name, func(t *testing.T) {
			t.Setenv("GOOGLE_VERTEX_LOCATION", "")
			if err := f.create(t, "", "", "https://proxy.example/v1"); err != nil {
				t.Fatalf("err = %v, want none", err)
			}
		})
	}
}

// TS: packages/google-vertex/src/google-vertex-location-validation.test.ts :: does not validate location in express mode
func TestTSPortLocationValidationNotInExpressMode(t *testing.T) {
	p, err := New(Config{APIKey: "test-key", Location: "not a region"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := p.LanguageModel("test-model"); err != nil {
		t.Fatalf("LanguageModel: %v", err)
	}
}

// TS: packages/google-vertex/src/google-vertex-location-validation.test.ts :: validates location for the separate transcription host of %s
func TestTSPortLocationValidationTranscriptionHost(t *testing.T) {
	for _, model := range []string{"chirp_3", "gemini-3.5-transcribe-live"} {
		t.Run(model, func(t *testing.T) {
			p, err := New(Config{Project: "test", Location: "user@internal/#", BaseURL: "https://proxy.example/v1", AccessToken: "t"})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			_, err = p.TranscriptionModel(model)
			lvWantLocationError(t, err)
		})
	}
}
