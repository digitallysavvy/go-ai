package providers_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// sweepTopazResponder records every request in the sweep recorder, as the
// recorder does, but answers the Topaz express request with an upload URL on
// Topaz's own origin, so the restored model goes on to upload the input video.
// The plain recorder answers {} everywhere, which fails the express response
// check before the upload: the class sweep alone never reaches that request.
type sweepTopazResponder struct {
	rec       *sweepRecorder
	uploadURL string
}

func (s sweepTopazResponder) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := s.rec.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	body := ""
	code := http.StatusOK
	switch {
	case req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/video/express"):
		body = `{"requestId":"sweep-req","uploadUrls":["` + s.uploadURL + `"]}`
	case req.Method == http.MethodPut && req.URL.String() == s.uploadURL:
		body = ``
	default:
		// The status poll and the cancel: end the call.
		code, body = http.StatusBadRequest, `{"error":"stop"}`
	}
	resp.StatusCode, resp.Status = code, http.StatusText(code)
	resp.Body = io.NopCloser(bytes.NewReader([]byte(body)))
	return resp, nil
}

// The Topaz input-video upload (fileutil.FetchWithValidatedEndpoint, a client
// of its own, listed in sweepClientAllowed) is a request the class sweep does
// not reach. This test drives it: every other vendor's credential variable set,
// Topaz's own key set, the config with no credential and with a stored one. The
// upload must be recorded (it went through the transport the sweep replaces),
// must carry no credential of another vendor, and, as TS "does not send the API
// key to the upload URL", no credential at all.
func TestWrapperSweepTopazUploadCarriesNoCredential(t *testing.T) {
	env := sweepHermetic(t)
	const key = "topaz.video"
	const uploadURL = "https://api.topazlabs.com/upload/sweep-part-1"
	responder := sweepTopazResponder{rec: env.rec, uploadURL: uploadURL}
	oldDefault, oldInternal, oldClient := http.DefaultTransport, internalhttp.DefaultHTTPClient.Transport, http.DefaultClient.Transport
	http.DefaultTransport, internalhttp.DefaultHTTPClient.Transport, http.DefaultClient.Transport = responder, responder, responder
	t.Cleanup(func() {
		http.DefaultTransport, internalhttp.DefaultHTTPClient.Transport, http.DefaultClient.Transport = oldDefault, oldInternal, oldClient
	})
	own := env.setEnv(t, key, true)
	if len(own) == 0 {
		t.Fatalf("%s owns no credential variable: the test proves nothing", key)
	}
	every := append(append([]string(nil), env.creds...), sweepStoredCredential)

	for _, v := range []struct {
		name string
		cfg  map[string]interface{}
	}{
		{"env-key", nil},
		{"stored-credential", sweepWithStoredCredential(nil)},
	} {
		t.Run(v.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			env.rec.reset()
			m, err := provider.DeserializeVideoModel(provider.SerializedModel{Provider: key, ModelID: "starlight-precise-2.6", Config: v.cfg})
			if err != nil || m == nil {
				t.Fatalf("DeserializeVideoModel(%s) = %v, %v", key, m, err)
			}
			_, _ = m.DoGenerate(ctx, &provider.VideoModelV3CallOptions{
				N:               1,
				InputReferences: []provider.VideoModelV3File{{Type: "file", Data: []byte{1, 2, 3, 4}, MediaType: "video/mp4"}},
				ProviderOptions: map[string]interface{}{"topaz": map[string]interface{}{
					"source": map[string]interface{}{"width": 1920, "height": 1080, "duration": 10, "frameRate": 30, "frameCount": 300},
				}},
			})
			var express, upload *sweepRecord
			recs := env.rec.snapshot()
			for i := range recs {
				switch {
				case strings.HasPrefix(recs[i].line, "POST ") && strings.HasSuffix(recs[i].line, "/video/express"):
					express = &recs[i]
				case recs[i].line == "PUT "+uploadURL:
					upload = &recs[i]
				}
			}
			if express == nil || len(sweepDetect(express.text, every)) == 0 {
				t.Fatalf("the express request was not recorded with a credential (control): %v", recs)
			}
			if upload == nil {
				t.Fatalf("the input-video upload was not recorded: it bypassed the transport the sweep replaces; recorded %v", recs)
			}
			for _, l := range env.foreign(key, own) {
				t.Errorf("sent another vendor's credential: %s", l)
			}
			if got := sweepDetect(upload.text, every); len(got) != 0 {
				t.Errorf("the upload to %s carries a credential %v:\n%s", uploadURL, got, upload.text)
			}
		})
	}
}
