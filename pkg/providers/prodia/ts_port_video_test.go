package prodia

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/prodia/src/prodia-video-model.test.ts :: ProdiaVideoModel > doGenerate - img2vid > downloads a public image URL and sends it as multipart form-data
func TestTSPortVideoDownloadsImageURLAsMultipart(t *testing.T) {
	prev := videoImageDownloadOptions
	videoImageDownloadOptions = func() fileutil.DownloadOptions {
		return fileutil.DownloadOptions{MaxSize: maxPromptImageBytes} // no SSRF guard: the server is loopback
	}
	defer func() { videoImageDownloadOptions = prev }()

	var mu sync.Mutex
	var imageGets int
	img := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		imageGets++
		mu.Unlock()
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte{0x89, 0x50, 0x4E, 0x47})
	}))
	defer img.Close()

	var method, contentType, inputType string
	var inputData []byte
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, contentType = r.Method, r.Header.Get("Content-Type")
		if mr, err := r.MultipartReader(); err == nil {
			for {
				p, err := mr.NextPart()
				if err != nil {
					break
				}
				if p.FormName() == "input" {
					inputType = p.Header.Get("Content-Type")
					buf := make([]byte, 16)
					n, _ := p.Read(buf)
					inputData = buf[:n]
				}
			}
		}
		w.Header().Set("Content-Type", "multipart/form-data; boundary=b")
		_, _ = w.Write([]byte(r33Job + "--b\r\nContent-Disposition: form-data; name=\"output\"\r\nContent-Type: video/mp4\r\n\r\nVIDEO\r\n--b--\r\n"))
	}))
	defer api.Close()

	m, err := New(Config{APIKey: "k", BaseURL: api.URL}).VideoModel("inference.wan2-2.lightning.img2vid.v0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.DoGenerate(context.Background(), &provider.VideoModelV3CallOptions{
		Prompt: "p", Image: &provider.VideoModelV3File{Type: "url", URL: img.URL + "/input.png"},
	}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if imageGets != 1 {
		t.Fatalf("image downloads = %d, want 1", imageGets)
	}
	if method != http.MethodPost || !strings.Contains(contentType, "multipart/form-data") || inputType != "image/png" || string(inputData) != "\x89PNG" {
		t.Fatalf("method = %q, content-type = %q, input = %q %q", method, contentType, inputType, inputData)
	}
}
