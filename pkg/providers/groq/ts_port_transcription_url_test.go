package groq

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ports of the URL transcription cases of
// packages/groq/src/groq-transcription-model.test.ts. TS createTestServer
// becomes an in-memory http.Client transport that records the multipart form.

type tsGroqForm struct {
	values map[string][]string
	files  []string
}

type tsGroqTranscribeServer struct {
	calls  []tsGroqForm
	status int
	body   string
}

const tsGroqTranscriptionJSON = `{"task":"transcribe","language":"English","duration":2.5,"text":"Hello world!","segments":[{"id":0,"seek":0,"start":0,"end":2.48,"text":"Hello world!","tokens":[50365,2425,490,264],"temperature":0,"avg_logprob":-0.29010406,"compression_ratio":0.7777778,"no_speech_prob":0.032802984}],"x_groq":{"id":"req_01jrh9nn61f24rydqq1r4b3yg5"}}`

func (s *tsGroqTranscribeServer) model(t *testing.T) *TranscriptionModel {
	t.Helper()
	client := &http.Client{Transport: groqRoundTripper(func(r *http.Request) (*http.Response, error) {
		form := tsGroqForm{values: map[string][]string{}}
		if _, params, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err == nil {
			mr := multipart.NewReader(r.Body, params["boundary"])
			for {
				part, err := mr.NextPart()
				if err != nil {
					break
				}
				content, _ := io.ReadAll(part)
				if part.FileName() != "" {
					form.files = append(form.files, part.FormName())
				}
				form.values[part.FormName()] = append(form.values[part.FormName()], string(content))
			}
		}
		s.calls = append(s.calls, form)
		return &http.Response{StatusCode: s.status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(s.body)), Request: r}, nil
	})}
	return NewTranscriptionModel(New(Config{APIKey: "test-api-key", HTTPClient: client}), "whisper-large-v3-turbo")
}

// TS: packages/groq/src/groq-transcription-model.test.ts :: doGenerate > sends the audio URL without a file attachment
func TestTSPortGroqSendsAudioURLWithoutFileAttachment(t *testing.T) {
	s := &tsGroqTranscribeServer{status: 200, body: tsGroqTranscriptionJSON}
	result, err := s.model(t).DoTranscribeFromURL(context.Background(), &provider.TranscriptionURLOptions{
		AudioURL: "https://storage.example.com/large-audio.mp3",
		ProviderOptions: map[string]interface{}{"groq": map[string]interface{}{
			"responseFormat": "verbose_json", "language": "en", "prompt": "Galileo", "temperature": 0,
			"timestampGranularities": []interface{}{"word", "segment"},
		}},
	})
	if err != nil || result == nil {
		t.Fatalf("result=%v err=%v", result, err)
	}
	if len(s.calls) != 1 {
		t.Fatalf("requests = %d, want 1", len(s.calls))
	}
	form := s.calls[0]
	// TS compares the form as an object (a repeated field keeps its last
	// value, 'segment'); the Go form lists every value, whose last is segment.
	want := map[string][]string{
		"model": {"whisper-large-v3-turbo"}, "url": {"https://storage.example.com/large-audio.mp3"},
		"response_format": {"verbose_json"}, "language": {"en"}, "prompt": {"Galileo"}, "temperature": {"0"},
		"timestamp_granularities[]": {"word", "segment"},
	}
	if !reflect.DeepEqual(form.values, want) {
		t.Errorf("form = %v\nwant %v", form.values, want)
	}
	if len(form.files) != 0 {
		t.Errorf("file parts sent: %v", form.files)
	}
	if result.Text != "Hello world!" || result.Language != "English" || result.DurationInSeconds == nil || *result.DurationInSeconds != 2.5 {
		t.Errorf("result = %+v", result)
	}
}

// TS: packages/groq/src/groq-transcription-model.test.ts :: doGenerate > declines native URLs when Groq cannot follow a %s redirect
func TestTSPortGroqDeclinesNativeURLsOnRedirect(t *testing.T) {
	for _, status := range []string{"301", "302", "303", "307", "308"} {
		t.Run(status, func(t *testing.T) {
			s := &tsGroqTranscribeServer{status: 400, body: `{"error":{"message":"failed to retrieve media: received status code: ` + status + `","type":"invalid_request_error"}}`}
			result, err := s.model(t).DoTranscribeFromURL(context.Background(), &provider.TranscriptionURLOptions{AudioURL: "https://example.com/redirect"})
			if result != nil || err != nil {
				t.Errorf("result=%v err=%v, want (nil, nil)", result, err)
			}
		})
	}
}

// TS: packages/groq/src/groq-transcription-model.test.ts :: doGenerate > preserves other native URL errors (%s)
func TestTSPortGroqPreservesOtherNativeURLErrors(t *testing.T) {
	for _, c := range []struct {
		status  int
		message string
	}{
		{400, "failed to retrieve media: received status code: 404"},
		{400, "invalid audio format"},
		{401, "invalid API key"},
		{429, "rate limit exceeded"},
	} {
		t.Run(c.message, func(t *testing.T) {
			s := &tsGroqTranscribeServer{status: c.status, body: `{"error":{"message":"` + c.message + `","type":"invalid_request_error"}}`}
			_, err := s.model(t).DoTranscribeFromURL(context.Background(), &provider.TranscriptionURLOptions{AudioURL: "https://example.com/audio.mp3"})
			var perr *providererrors.ProviderError
			if !errors.As(err, &perr) || perr.Message != c.message || perr.StatusCode != c.status {
				t.Fatalf("error = %#v, want message %q status %d", err, c.message, c.status)
			}
		})
	}
}

// TS: packages/groq/src/groq-transcription-model.test.ts :: doGenerate > strips media fragments without mutating the input URL
func TestTSPortGroqStripsMediaFragmentsWithoutMutatingInput(t *testing.T) {
	// A Go string input cannot be mutated; the assertion that the input keeps
	// its #t=0 hash is that the caller's variable is unchanged.
	audio := "https://example.com/audio.mp3#t=0"
	s := &tsGroqTranscribeServer{status: 200, body: tsGroqTranscriptionJSON}
	result, err := s.model(t).DoTranscribeFromURL(context.Background(), &provider.TranscriptionURLOptions{AudioURL: audio})
	if err != nil || result == nil || result.Text != "Hello world!" {
		t.Fatalf("result=%v err=%v", result, err)
	}
	if got := s.calls[0].values["url"]; !reflect.DeepEqual(got, []string{"https://example.com/audio.mp3"}) {
		t.Errorf("url field = %v", got)
	}
	if audio != "https://example.com/audio.mp3#t=0" {
		t.Errorf("input changed to %q", audio)
	}
}

// TS: packages/groq/src/groq-transcription-model.test.ts :: doGenerate > rejects unsupported URL forms before HTTP: %s
func TestTSPortGroqRejectsUnsupportedURLFormsBeforeHTTP(t *testing.T) {
	for _, value := range []string{"ftp://example.com/audio.mp3", "https://user:secret@example.com/audio.mp3"} {
		t.Run(value, func(t *testing.T) {
			s := &tsGroqTranscribeServer{status: 200, body: tsGroqTranscriptionJSON}
			_, err := s.model(t).DoTranscribeFromURL(context.Background(), &provider.TranscriptionURLOptions{AudioURL: value})
			if err == nil || !strings.Contains(err.Error(), "Groq URL transcription requires an HTTP(S) URL without userinfo.") {
				t.Fatalf("error = %v", err)
			}
			if len(s.calls) != 0 {
				t.Errorf("requests = %d, want 0", len(s.calls))
			}
		})
	}
}
