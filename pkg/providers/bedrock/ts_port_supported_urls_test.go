package bedrock

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/cohere"
)

// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.test.ts :: supportedUrls > should support S3 URLs for image and video parts
func TestTSPortSupportedURLsS3(t *testing.T) {
	m := tsStreamModelWith(t, tsClaudeHaiku, &tsStreamFake{}, nil)
	got := m.SupportedURLs()
	// TS declares exactly image/* and video/*, each with the single pattern /^s3:\/\//.
	if len(got) != 2 {
		t.Fatalf("SupportedURLs() = %v, want exactly image/* and video/*", got)
	}
	for _, mt := range []string{"image/*", "video/*"} {
		if len(got[mt]) != 1 {
			t.Fatalf("SupportedURLs()[%q] = %v, want one pattern", mt, got[mt])
		}
		re := regexp.MustCompile(got[mt][0])
		if !re.MatchString("s3://bucket/key") {
			t.Errorf("%q does not match s3://bucket/key", got[mt][0])
		}
		for _, no := range []string{"https://bucket/key", "http://x/s3://", "S3://bucket/key", " s3://bucket/key"} {
			if re.MatchString(no) {
				t.Errorf("%q matches %q", got[mt][0], no)
			}
		}
	}
}

type tsDownloadRecorder struct {
	mu   sync.Mutex
	reqs []ai.DownloadRequest
	data []byte
}

func (r *tsDownloadRecorder) fn(_ context.Context, reqs []ai.DownloadRequest) ([]*ai.DownloadResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reqs = append(r.reqs, reqs...)
	out := make([]*ai.DownloadResult, len(reqs))
	if r.data != nil {
		for i, q := range reqs {
			if !q.IsURLSupportedByModel {
				out[i] = &ai.DownloadResult{Data: r.data}
			}
		}
	}
	return out, nil
}

func tsFirstBlock(t *testing.T, body []byte) map[string]interface{} {
	t.Helper()
	var v struct {
		Messages []struct {
			Content []map[string]interface{} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &v); err != nil || len(v.Messages) == 0 || len(v.Messages[0].Content) == 0 {
		t.Fatalf("request body %s: %v", body, err)
	}
	return v.Messages[0].Content[0]
}

func tsGenerateFile(t *testing.T, f *tsStreamFake, rec *tsDownloadRecorder, mediaType, url string) error {
	t.Helper()
	m := tsStreamModelWith(t, tsClaudeHaiku, f, nil)
	_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model:                m,
		ExperimentalDownload: rec.fn,
		Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
			types.FileContent{MediaType: mediaType, URL: url},
		}}},
	})
	return err
}

func tsConverseFake() *tsStreamFake {
	return &tsStreamFake{header: http.Header{"Content-Type": {"application/json"}}, body: []byte(tsConverseJSON)}
}

// Consequence of the declaration, through the core call path: an s3:// image or
// video part reaches Converse as an s3Location, is never handed to the download
// step as downloadable, and the SDK never fetches it.
func TestS3FileThroughGenerateTextIsPassedAsS3Location(t *testing.T) {
	for _, tc := range []struct{ name, mediaType, url, key, format string }{
		{"image", "image/png", "s3://bucket/a.png", "image", "png"},
		{"video", "video/mp4", "s3://bucket/clip.mp4", "video", "mp4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tsConverseFake()
			rec := &tsDownloadRecorder{}
			if err := tsGenerateFile(t, f, rec, tc.mediaType, tc.url); err != nil {
				t.Fatalf("GenerateText: %v", err)
			}
			if f.req == nil {
				t.Fatal("no request was sent")
			}
			for _, q := range rec.reqs {
				if q.URL == tc.url && !q.IsURLSupportedByModel {
					t.Errorf("download planned for %s as unsupported", tc.url)
				}
			}
			blk, _ := tsFirstBlock(t, f.reqBody)[tc.key].(map[string]interface{})
			if blk == nil {
				t.Fatalf("no %s block in %s", tc.key, f.reqBody)
			}
			if blk["format"] != tc.format {
				t.Errorf("format = %v, want %s", blk["format"], tc.format)
			}
			want := map[string]interface{}{"s3Location": map[string]interface{}{"uri": tc.url}}
			g, _ := json.Marshal(blk["source"])
			w, _ := json.Marshal(want)
			if string(g) != string(w) {
				t.Errorf("source = %s, want %s (TS sends s3Location.uri only, no bucketOwner)", g, w)
			}
		})
	}
}

// With no custom download function the default downloader is used: it must not
// be reached for an s3:// image or video (no network, no scheme error).
func TestS3ImageWithDefaultDownloadIsNotFetched(t *testing.T) {
	for _, tc := range []struct{ mediaType, url string }{{"image/jpeg", "s3://b/k.jpg"}, {"video/webm", "s3://b/k.webm"}} {
		f := tsConverseFake()
		m := tsStreamModelWith(t, tsClaudeHaiku, f, nil)
		_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
			Model: m,
			Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
				types.FileContent{MediaType: tc.mediaType, URL: tc.url},
			}}},
		})
		if err != nil {
			t.Fatalf("%s: %v", tc.url, err)
		}
	}
}

// The allow-list stays closed for every other case: s3:// for a media type TS does
// not list is still rejected by the scheme check before any request.
func TestS3UnsupportedMediaTypeStillRejected(t *testing.T) {
	for _, mt := range []string{"application/pdf", "text/plain", "audio/mpeg", "application/octet-stream"} {
		t.Run(mt, func(t *testing.T) {
			f := tsConverseFake()
			m := tsStreamModelWith(t, tsClaudeHaiku, f, nil)
			_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
				Model: m,
				Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
					types.FileContent{MediaType: mt, URL: "s3://bucket/doc"},
				}}},
			})
			if !tsS3SchemeRejected(err) {
				t.Fatalf("err = %v, want the s3 scheme rejection", err)
			}
			if f.req != nil {
				t.Fatal("a request was sent")
			}
		})
	}
}

// An s3:// URL is accepted only for this provider: another provider that does not
// declare it still rejects it.
func TestS3ImageToAnotherProviderStillRejected(t *testing.T) {
	var sent bool
	m, err := cohere.New(cohere.Config{
		APIKey:     "k",
		HTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { sent = true; return nil, http.ErrNotSupported })},
	}).LanguageModel("command-r")
	if err != nil {
		t.Fatal(err)
	}
	_, err = ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model: m,
		Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
			types.FileContent{MediaType: "image/png", URL: "s3://bucket/a.png"},
		}}},
	})
	if !tsS3SchemeRejected(err) {
		t.Fatalf("err = %v, want the s3 scheme rejection", err)
	}
	if sent {
		t.Fatal("a request was sent")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// http(s) behaviour is unchanged: not declared supported, so the core downloads
// the file and Bedrock receives inline bytes.
func TestHTTPImageStillDownloadedForBedrock(t *testing.T) {
	for _, url := range []string{"https://example.com/a.png", "http://example.com/a.png"} {
		f := tsConverseFake()
		rec := &tsDownloadRecorder{data: []byte("\x89PNG\r\n\x1a\nxx")}
		if err := tsGenerateFile(t, f, rec, "image/png", url); err != nil {
			t.Fatalf("%s: %v", url, err)
		}
		if len(rec.reqs) != 1 || rec.reqs[0].IsURLSupportedByModel {
			t.Fatalf("%s: download requests = %+v, want one unsupported request", url, rec.reqs)
		}
		img, _ := tsFirstBlock(t, f.reqBody)["image"].(map[string]interface{})
		src, _ := img["source"].(map[string]interface{})
		if _, ok := src["bytes"]; !ok || src["s3Location"] != nil {
			t.Errorf("%s: source = %v, want inline bytes", url, src)
		}
	}
}

// tsS3SchemeRejected reports the first-hop scheme rejection of the download
// check: a DownloadError with the TS validateDownloadUrl text and the
// SSRFError as its cause (pkg/ai firstHopDownloadError).
func tsS3SchemeRejected(err error) bool {
	var de *providererrors.DownloadError
	var se *providererrors.SSRFError
	return errors.As(err, &de) && errors.As(err, &se) &&
		strings.Contains(err.Error(), "URL scheme must be http, https, or data, got s3:")
}
