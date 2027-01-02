package ai

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type codexNativeTranscript struct {
	*r88provcURLTranscriber
	urlCtx context.Context
}

func (m *codexNativeTranscript) DoTranscribeFromURL(ctx context.Context, opts *provider.TranscriptionURLOptions) (*types.TranscriptionResult, error) {
	m.urlCtx = ctx
	return m.r88provcURLTranscriber.DoTranscribeFromURL(ctx, opts)
}

func codexNativeTranscriptModel() *codexNativeTranscript {
	ok := func(int) (*types.TranscriptionResult, error) { return codexBatchTranscriptFixture(), nil }
	return &codexNativeTranscript{r88provcURLTranscriber: &r88provcURLTranscriber{fromURL: ok, file: ok}}
}

// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > passes %s audio URLs directly to capable models with accurate telemetry
func TestTSPortCodexMedia2TranscribeNativeURL(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			tsPC15StubDNS(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			m := codexNativeTranscriptModel()
			rec := &r94streamTranscribeAllEvents{}
			url := scheme + "://example.com/large-audio.mp3"
			pm := map[string]interface{}{"groq": map[string]interface{}{"language": "en"}}
			r, err := Transcribe(ctx, TranscribeOptions{Model: m, AudioURL: url, MaxRetries: new(int), Headers: map[string]string{"custom-header": "value"},
				ProviderOptions: pm, TimestampGranularities: []string{"word", "segment"}, Telemetry: codexTranscriptTelemetry(rec)})
			if err != nil || r.Text != codexBatchTranscript || len(m.urlCalls) != 1 || len(m.fileOpts) != 0 {
				t.Fatalf("result=%#v, url calls=%d file calls=%d, error=%v", r, len(m.urlCalls), len(m.fileOpts), err)
			}
			got := m.urlCalls[0]
			if got.AudioURL != url || m.urlCtx.Done() != ctx.Done() || got.Headers["custom-header"] != "value" ||
				!reflect.DeepEqual(got.ProviderOptions, pm) || !reflect.DeepEqual(got.TimestampGranularities, []string{"word", "segment"}) {
				t.Fatalf("URL options = %#v", got)
			}
			rec.mu.Lock()
			defer rec.mu.Unlock()
			if len(rec.starts) != 1 || len(rec.ends) != 1 || rec.starts[0].AudioByteLength != nil || rec.starts[0].AudioMediaType != "" ||
				rec.ends[0].AudioByteLength != nil || rec.ends[0].AudioMediaType != "" {
				t.Fatalf("starts=%#v ends=%#v", rec.starts, rec.ends)
			}
		})
	}
}

// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > retries native URL calls without switching to file upload
func TestTSPortCodexMedia2TranscribeNativeRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tsPC15StubDNS(t)
		m := codexNativeTranscriptModel()
		m.fromURL = func(attempt int) (*types.TranscriptionResult, error) {
			if attempt == 1 {
				return nil, &providererrors.ProviderError{StatusCode: 429, Message: "Retry this request", ResponseHeaders: map[string]string{"retry-after-ms": "0"}}
			}
			return codexBatchTranscriptFixture(), nil
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		const url = "https://example.com/audio.mp3"
		r, err := Transcribe(ctx, TranscribeOptions{Model: m, AudioURL: url, MaxRetries: intPtrT(1)})
		if err != nil || r.Text != codexBatchTranscript || len(m.urlCalls) != 2 || len(m.fileOpts) != 0 || m.urlCalls[1].AudioURL != url {
			t.Fatalf("result=%#v, url calls=%d, file calls=%d, error=%v", r, len(m.urlCalls), len(m.fileOpts), err)
		}
	})
}

// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > downloads locally when native URL transcription is declined and retries only the file call
func TestTSPortCodexMedia2TranscribeNativeDecline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tsPC15StubDNS(t)
		type requestKey struct{}
		ctx, cancel := context.WithTimeout(context.WithValue(t.Context(), requestKey{}, "caller"), 5*time.Second)
		defer cancel()
		var requests []*http.Request
		transport := downloadTransport
		t.Cleanup(func() { downloadTransport = transport })
		downloadTransport = func() http.RoundTripper {
			return r88provcRoundTrip(func(req *http.Request) (*http.Response, error) {
				requests = append(requests, req)
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"Audio/MPEG; charset=binary"}},
					Body: io.NopCloser(bytes.NewReader(codexTranscriptAudio())), Request: req}, nil
			})
		}
		m := codexNativeTranscriptModel()
		m.fromURL = func(int) (*types.TranscriptionResult, error) { return nil, nil }
		m.file = func(attempt int) (*types.TranscriptionResult, error) {
			if attempt == 1 {
				return nil, &providererrors.ProviderError{StatusCode: 429, Message: "Retry file", ResponseHeaders: map[string]string{"retry-after-ms": "0"}}
			}
			return codexBatchTranscriptFixture(), nil
		}
		rec := &r94streamTranscribeAllEvents{}
		r, err := Transcribe(ctx, TranscribeOptions{Model: m, AudioURL: "https://example.com/redirect", MaxRetries: intPtrT(1),
			TimestampGranularities: []string{}, Telemetry: codexTranscriptTelemetry(rec)})
		if err != nil || r.Text != codexBatchTranscript || len(m.urlCalls) != 1 || !reflect.DeepEqual(m.urlCalls[0].TimestampGranularities, []string{}) ||
			len(requests) != 1 || requests[0].URL.String() != "https://example.com/redirect" || requests[0].Context().Value(requestKey{}) != "caller" ||
			requests[0].Context().Done() == nil || len(m.fileOpts) != 2 {
			t.Fatalf("result = %#v, native calls=%d, fetches=%d, file calls=%d, error=%v", r, len(m.urlCalls), len(requests), len(m.fileOpts), err)
		}
		last := m.fileOpts[1]
		if !bytes.Equal(last.Audio, codexTranscriptAudio()) || last.MimeType != "audio/mpeg" || !reflect.DeepEqual(last.TimestampGranularities, []string{}) {
			t.Fatalf("last file call = %#v", last)
		}
		rec.mu.Lock()
		defer rec.mu.Unlock()
		if len(rec.ends) != 1 || rec.ends[0].AudioByteLength == nil || *rec.ends[0].AudioByteLength != 4 || rec.ends[0].AudioMediaType != "audio/mpeg" {
			t.Fatalf("end events = %#v", rec.ends)
		}
	})
}

// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > emits a correlated error when native URL transcription fails
func TestTSPortCodexMedia2TranscribeNativeError(t *testing.T) {
	tsPC15StubDNS(t)
	failure := errors.New("Provider could not fetch audio")
	m := codexNativeTranscriptModel()
	m.fromURL = func(int) (*types.TranscriptionResult, error) { return nil, failure }
	rec := &r94streamTranscribeAllEvents{}
	_, err := Transcribe(t.Context(), TranscribeOptions{Model: m, AudioURL: "https://example.com/audio.mp3", MaxRetries: new(int), Telemetry: codexTranscriptTelemetry(rec)})
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if err != failure || len(rec.starts) != 1 || len(rec.errs) != 1 || len(rec.ends) != 0 || rec.starts[0].CallID == "" || rec.errs[0].CallID != rec.starts[0].CallID || rec.errs[0].Error != failure {
		t.Fatalf("error = %v; starts=%#v ends=%#v errors=%#v", err, rec.starts, rec.ends, rec.errs)
	}
}

func TestTSPortCodexMedia2TranscribeNativeBypass(t *testing.T) {
	for _, tc := range []struct {
		name     string
		download bool
	}{
		// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > preserves explicit custom downloads even for URL-capable models
		{"CustomDownload", true},
		// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > continues sending bytes to file transcription for URL-capable models
		{"InlineBytes", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tsPC15StubDNS(t)
			m := codexNativeTranscriptModel()
			var downloads []string
			opts := TranscribeOptions{Model: m, Audio: codexTranscriptAudio()}
			if tc.download {
				opts.Audio = nil
				opts.AudioURL = "https://example.com/audio.mp3"
				opts.DownloadWithMetadata = func(_ context.Context, url string) (*DownloadResult, error) {
					downloads = append(downloads, url)
					return &DownloadResult{Data: codexTranscriptAudio(), MediaType: "audio/mpeg"}, nil
				}
			}
			_, err := Transcribe(t.Context(), opts)
			if err != nil || len(m.urlCalls) != 0 || len(m.fileOpts) != 1 || !bytes.Equal(m.fileOpts[0].Audio, codexTranscriptAudio()) {
				t.Fatalf("native calls=%d file calls=%d error=%v", len(m.urlCalls), len(m.fileOpts), err)
			}
			if tc.download && (!reflect.DeepEqual(downloads, []string{"https://example.com/audio.mp3"}) || m.fileOpts[0].MimeType != "audio/mpeg") {
				t.Fatalf("downloads = %v, file call = %#v", downloads, m.fileOpts[0])
			}
		})
	}
}
