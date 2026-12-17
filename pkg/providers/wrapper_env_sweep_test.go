package providers_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/testseam"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The class sweep for "a wrapper provider falls back to another vendor's
// environment variable or endpoint". Every deserialiser that is registered at
// run time (all model kinds) is driven with a set of configs. Three phases per
// deserialiser, all hermetic (see sweepHermetic):
//
//	leak:    every credential variable any provider reads is set to a distinct
//	         fixture and the provider's own variables are cleared; no header,
//	         query parameter or body may contain a fixture of another vendor, in
//	         any of the encodings sweepDetect knows (raw, percent-encoded, base64
//	         also inside a decoded run such as Basic auth, a hash, a JWT key).
//	control: the provider's own variables are set; the restored model must send a
//	         request (a keyless model fails before sending, so the leak phase alone
//	         could be vacuous).
//	endpoint: the own key is set, the config carries no base URL and every
//	         base-URL variable any provider reads points at a different recording
//	         host: the own key may reach neither one of those hosts nor the default
//	         host of another vendor (a wrapper never inherits the base vendor's
//	         endpoint).
//
// Config variants: "serialized" (the config the provider writes itself: the
// model is first restored from a bare seed, then serialised again), "no-name",
// "no-user-agent", "name=openai", "name=anthropic", "empty" (no config at all)
// and "no-base-url" (the serialised config without any base URL). The "empty"
// and "no-base-url" variants of a websocket model are not driven: they would dial
// the vendor's real host.
//
// The credential and base-URL variables are DERIVED from the provider source
// (sweepDeriveEnv), so a new variable is covered automatically.

// sweepUndrivable lists deserialisers the sweep cannot drive (control phase sends
// nothing), key = "kind/key", value = why. A row that is no longer needed fails.
var sweepUndrivable = map[string]string{}

// sweepADC are the pseudo variables of the fake Application Default
// Credentials: the refresh token in the file and the access token the recorder
// mints for it.
const (
	sweepADCRefresh = "ADC_REFRESH_TOKEN"
	sweepADCAccess  = "ADC_ACCESS_TOKEN"
)

// sweepFixture is a distinct fixture per variable. Generated test fixture, not a
// credential. Built from parts so that no source literal matches a token
// pattern. It carries "/" and "+" so that percent-encoding changes it.
func sweepFixture(env string) string {
	switch env {
	case "AWS_ACCESS_KEY_ID":
		return "AKIA" + "SWEEPFAKEKEYID1"
	case sweepADCRefresh:
		return "sweepFAKE" + "adcrefresh-zq81"
	case sweepADCAccess:
		return "ya29" + ".sweepFAKEadcaccess-zq81"
	}
	return "sk-" + "FAKE" + strings.ToLower(strings.ReplaceAll(env, "_", "")) + "/q+81"
}

var (
	sweepCredNameRe = regexp.MustCompile(`^[A-Z][A-Z0-9]*(_[A-Z0-9]+)+$`)
	sweepCredWordRe = regexp.MustCompile(`API_?KEY|APIKEY|TOKEN|SECRET|ACCESS_KEY|SESSION|_KEY$|_KEY_|CREDENTIAL`)
	sweepNotCredRe  = regexp.MustCompile(`(_BASE_URL|_URL|_REGION|_ENDPOINT|_HOST|_FILE|_CREDENTIALS|_PROFILE|_WORKSPACE_ID)$`)
)

// sweepDeriveEnv reads the provider sources (non-test Go files below pkg/providers
// and pkg/providerutils) and returns every string literal that names an
// environment variable the code reads: the credential variables (API keys,
// tokens, secrets, key ids) and the base-URL variables. Derived from the code, so
// a variable a new provider reads is covered without editing a list. A literal
// that only looks like a variable is harmless: it is set to a fixture too.
func sweepDeriveEnv(t *testing.T) (creds, baseURLs []string) {
	t.Helper()
	cs, bs := map[string]bool{}, map[string]bool{}
	fset := token.NewFileSet()
	for _, root := range []string{".", "../providerutils"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if d.Name() == "testdata" || d.Name() == ".scratch" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(n ast.Node) bool {
				bl, ok := n.(*ast.BasicLit)
				if !ok || bl.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(bl.Value)
				if err != nil || !sweepCredNameRe.MatchString(s) {
					return true
				}
				switch {
				case strings.HasSuffix(s, "_BASE_URL"):
					bs[s] = true
				case sweepCredWordRe.MatchString(s) && !sweepNotCredRe.MatchString(s):
					cs[s] = true
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for k := range cs {
		creds = append(creds, k)
	}
	for k := range bs {
		baseURLs = append(baseURLs, k)
	}
	sort.Strings(creds)
	sort.Strings(baseURLs)
	return creds, baseURLs
}

// sweepOwns reports whether the variable belongs to the vendor of the
// registered key (the provider's own credentials are not leaks).
func sweepOwns(key, env string) bool {
	k := strings.ToLower(key)
	has := func(s string) bool { return strings.Contains(k, s) }
	switch {
	case env == sweepADCRefresh || env == sweepADCAccess:
		return has("vertex")
	case strings.HasPrefix(env, "AWS_"):
		return has("bedrock") || has("anthropic-aws")
	}
	switch env {
	case "OPENAI_API_KEY", "OPENAI_BASE_URL":
		return strings.HasPrefix(k, "openai")
	case "ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN":
		return strings.HasPrefix(k, "anthropic") && !has("aws") && !has("vertex") && !has("bedrock")
	case "ANTHROPIC_AWS_API_KEY", "ANTHROPIC_AWS_BASE_URL":
		return strings.HasPrefix(k, "anthropic-aws")
	case "GOOGLE_GENERATIVE_AI_API_KEY", "GEMINI_API_KEY", "GOOGLE_GENERATIVE_AI_BASE_URL":
		return strings.HasPrefix(k, "google") && !has("vertex")
	case "GOOGLE_VERTEX_API_KEY", "GOOGLE_VERTEX_ACCESS_TOKEN":
		return has("vertex")
	case "AZURE_API_KEY":
		return strings.HasPrefix(k, "azure")
	case "AI_GATEWAY_API_KEY", "VERCEL_OIDC_TOKEN", "AI_GATEWAY_BASE_URL":
		return has("gateway")
	case "VERCEL_API_KEY":
		return strings.HasPrefix(k, "vercel")
	case "TOGETHER_API_KEY", "TOGETHER_AI_API_KEY":
		return strings.HasPrefix(k, "together")
	case "ARK_API_KEY", "BYTEDANCE_API_KEY":
		return strings.HasPrefix(k, "bytedance")
	case "GMI_CLOUD_APIKEY":
		return strings.HasPrefix(k, "gmi")
	case "BFL_API_KEY":
		return strings.HasPrefix(k, "bfl") || strings.HasPrefix(k, "black-forest")
	}
	tok := strings.ToLower(strings.SplitN(env, "_", 2)[0])
	seg := k
	if i := strings.IndexAny(k, ".-_"); i > 0 {
		seg = k[:i]
	}
	return seg == tok || strings.HasPrefix(seg, tok) || strings.HasPrefix(tok, seg)
}

// sweepRecorder is the transport that replaces every outgoing HTTP call and the
// sink of the local servers.
type sweepRecord struct{ host, line, text string }

type sweepRecorder struct {
	mu   sync.Mutex
	reqs []sweepRecord
	// refuseUnaddressable makes the recorder behave like the real transport for a
	// request it cannot address (an unsupported scheme or no host): an error, and
	// nothing is recorded (nothing would have been sent).
	refuseUnaddressable bool
}

func (r *sweepRecorder) add(host, line, text string) {
	r.mu.Lock()
	r.reqs = append(r.reqs, sweepRecord{host, line, text})
	r.mu.Unlock()
}

func sweepRequestText(method, rawURL string, h http.Header, body io.Reader) string {
	var sb strings.Builder
	sb.WriteString(method + " " + rawURL + "\n")
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		sb.WriteString(k + ": " + strings.Join(h[k], ",") + "\n")
	}
	if body != nil {
		b, _ := io.ReadAll(body)
		sb.Write(b)
	}
	return sb.String()
}

func (r *sweepRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	if r.refuseUnaddressable {
		switch {
		case req.URL == nil:
			return nil, errors.New("http: nil Request.URL")
		case req.URL.Scheme != "http" && req.URL.Scheme != "https":
			return nil, fmt.Errorf("unsupported protocol scheme %q", req.URL.Scheme)
		case req.URL.Host == "":
			return nil, errors.New("http: no Host in request URL")
		}
	}
	r.add(req.URL.Host, req.Method+" "+req.URL.String(), sweepRequestText(req.Method, req.URL.String(), req.Header, req.Body))
	body := `{}`
	if strings.Contains(req.URL.Host, "oauth2.googleapis.com") {
		body = `{"access_token":"` + sweepFixture(sweepADCAccess) + `","token_type":"Bearer","expires_in":3600}`
	}
	return &http.Response{
		StatusCode: 200, Status: "200 OK", Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header:  http.Header{"Content-Type": []string{"application/json"}},
		Body:    io.NopCloser(bytes.NewReader([]byte(body))),
		Request: req,
	}, nil
}

func (r *sweepRecorder) reset() {
	r.mu.Lock()
	r.reqs = nil
	r.mu.Unlock()
}

func (r *sweepRecorder) snapshot() []sweepRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]sweepRecord(nil), r.reqs...)
}

func (r *sweepRecorder) count() int { return len(r.snapshot()) }

var (
	sweepB64Run = regexp.MustCompile(`[A-Za-z0-9+/_=-]{12,}`)
)

// sweepDetect reports which of the fixtures (by variable) appear in text: raw,
// percent-encoded, base64 (alone or inside a decoded base64 run: Basic auth
// "user:key", a JWT payload), sha256 (hex or base64). SigV4 and similar signing
// schemes are found through the key id, which appears raw in the header.
func sweepDetect(text string, vars []string) map[string]string {
	decoded := []string{}
	if u, err := url.QueryUnescape(text); err == nil {
		decoded = append(decoded, u)
	}
	for _, run := range sweepB64Run.FindAllString(text, -1) {
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			for i := 0; i < 4 && i < len(run); i++ { // a misaligned run: drop up to 3 leading characters
				if b, err := enc.DecodeString(run[i:]); err == nil {
					decoded = append(decoded, string(b))
				}
			}
		}
	}
	out := map[string]string{}
	for _, env := range vars {
		fx := sweepFixture(env)
		sum := sha256.Sum256([]byte(fx))
		forms := map[string]string{
			"raw": fx, "query-escaped": url.QueryEscape(fx), "path-escaped": url.PathEscape(fx),
			"base64": base64.StdEncoding.EncodeToString([]byte(fx)), "base64url": base64.RawURLEncoding.EncodeToString([]byte(fx)),
			"sha256-hex": hex.EncodeToString(sum[:]), "sha256-b64": base64.StdEncoding.EncodeToString(sum[:]),
		}
		for name, f := range forms {
			if strings.Contains(text, f) {
				out[env] = name
			}
		}
		if _, ok := out[env]; ok {
			continue
		}
		for _, d := range decoded {
			if strings.Contains(d, fx) {
				out[env] = "inside-decoded"
			}
		}
	}
	return out
}

// sweepEnv is the hermetic environment of one test.
type sweepEnv struct {
	rec      *sweepRecorder
	wsURL    string   // local server: every base URL of the seed, websocket handshakes
	creds    []string // credential variables (derived) plus the ADC pseudo variables
	baseURLs []string
}

// sweepHermetic installs the recorder in place of every shared HTTP transport and
// points every ambient credential source at a fixture or at nothing, so the test
// reads nothing from the machine it runs on and reaches no network:
//   - the AWS shared credentials / config files and the profile: missing scratch
//     paths; the EC2 metadata service: disabled, and its endpoint a local server
//     that fails the test when it is called;
//   - Application Default Credentials: a fake authorized_user file (its token
//     exchange is answered by the recorder); the GCE metadata probe is pointed at
//     a local server that fails the test when it is called (GCE_METADATA_HOST,
//     the documented switch of cloud.google.com/go/compute/metadata) and NO_GCE_CHECK;
//   - websocket dials go to the local server only (a dial hook fails the test
//     on a non-loopback connection); every other credential-like variable of the
//     real environment is cleared.
func sweepHermetic(t *testing.T) *sweepEnv {
	t.Helper()
	rec := &sweepRecorder{}
	oldDefault, oldInternal, oldClient := http.DefaultTransport, internalhttp.DefaultHTTPClient.Transport, http.DefaultClient.Transport
	http.DefaultTransport = rec
	internalhttp.DefaultHTTPClient.Transport = rec
	http.DefaultClient.Transport = rec
	t.Cleanup(func() {
		http.DefaultTransport, internalhttp.DefaultHTTPClient.Transport, http.DefaultClient.Transport = oldDefault, oldInternal, oldClient
	})

	meta := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a metadata service was called: %s %s", r.Method, r.URL)
		http.Error(w, "no", http.StatusForbidden)
	}))
	t.Cleanup(meta.Close)
	ws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.add(r.Host, r.Method+" "+r.URL.String(), sweepRequestText(r.Method, r.URL.String(), r.Header, r.Body))
		http.Error(w, "no", http.StatusForbidden)
	}))
	t.Cleanup(ws.Close)
	restore := testseam.SetDialConnHook(func(c net.Conn) net.Conn {
		if host, _, err := net.SplitHostPort(c.RemoteAddr().String()); err != nil || !net.ParseIP(host).IsLoopback() {
			t.Errorf("a websocket dial reached a non-local address %s", c.RemoteAddr())
		}
		return c
	})
	t.Cleanup(restore)

	creds, baseURLs := sweepDeriveEnv(t)
	for _, kv := range os.Environ() { // anything else credential-like in the real environment
		k, _, _ := strings.Cut(kv, "=")
		if sweepCredWordRe.MatchString(k) || strings.HasSuffix(k, "_BASE_URL") {
			t.Setenv(k, "")
		}
	}

	dir := t.TempDir()
	adc := filepath.Join(dir, "adc.json")
	adcJSON, _ := json.Marshal(map[string]string{"type": "authorized_user", "client_id": "sweepFAKEclient.apps.example", "client_secret": "sweepFAKEclientsecret", "refresh_token": sweepFixture(sweepADCRefresh)})
	if err := os.WriteFile(adc, adcJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", adc)
	t.Setenv("GCE_METADATA_HOST", strings.TrimPrefix(meta.URL, "http://"))
	t.Setenv("NO_GCE_CHECK", "true")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "no-such-aws-credentials"))
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "no-such-aws-config"))
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_EC2_METADATA_SERVICE_ENDPOINT", meta.URL)

	return &sweepEnv{rec: rec, wsURL: ws.URL, creds: append(creds, sweepADCRefresh, sweepADCAccess), baseURLs: baseURLs}
}

// sweepSetEnv sets every credential variable to its fixture except the
// provider's own (cleared, or set too when ownSet) and clears every base-URL
// variable.
func (e *sweepEnv) setEnv(t *testing.T, key string, ownSet bool) (own []string) {
	for _, env := range e.creds {
		switch {
		case env == sweepADCRefresh || env == sweepADCAccess:
			if sweepOwns(key, env) {
				own = append(own, env)
			}
		case sweepOwns(key, env):
			own = append(own, env)
			if ownSet {
				t.Setenv(env, sweepFixture(env))
			} else {
				t.Setenv(env, "")
			}
		default:
			t.Setenv(env, sweepFixture(env))
		}
	}
	for _, b := range e.baseURLs {
		t.Setenv(b, "")
	}
	return own
}

// foreign returns the fixtures of other vendors seen in the recorded requests.
func (e *sweepEnv) foreign(key string, own []string) []string {
	isOwn := map[string]bool{}
	for _, o := range own {
		isOwn[o] = true
	}
	var out []string
	for _, q := range e.rec.snapshot() {
		for env, how := range sweepDetect(q.text, e.creds) {
			if !isOwn[env] && !sweepOwns(key, env) {
				out = append(out, env+" ("+how+") in "+q.line)
			}
		}
	}
	sort.Strings(out)
	return out
}

// sweepNotes collects the errors of the driven calls, printed when a
// deserialiser could not be driven.
var sweepNotes struct {
	sync.Mutex
	list []string
}

func sweepNote(err error) {
	if err != nil {
		sweepNotes.Lock()
		sweepNotes.list = append(sweepNotes.list, err.Error())
		sweepNotes.Unlock()
	}
}

// sweepNoAudio is an audio stream that ends at once.
type sweepNoAudio struct{}

func (sweepNoAudio) Next(context.Context) ([]byte, error) { return nil, io.EOF }
func (sweepNoAudio) Cancel(error)                         {}

// sweepLoopbackConfig reports whether a websocket model may be driven with this
// config: it names at least one endpoint and every endpoint it names is the
// local server. A config without one would dial the vendor's real host, which is
// refused here, before any DNS lookup or connect (the dial hook of the shared
// websocket code runs only after the connection exists).
func sweepLoopbackConfig(cfg map[string]interface{}) bool {
	found, ok := false, true
	var walk func(v interface{})
	walk = func(v interface{}) {
		switch x := v.(type) {
		case string:
			if strings.Contains(x, "://") {
				found = true
				if u, err := url.Parse(x); err != nil || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") {
					ok = false
				}
			}
		case map[string]interface{}:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(cfg)
	return found && ok
}

func sweepTry(f func()) {
	defer func() { _ = recover() }()
	f()
}

// sweepDriver restores and drives one model kind.
type sweepDriver struct {
	kind string
	keys func() []string
	// run restores the model and drives it; it returns the serialised form
	// of the restored model (zero when it cannot be serialised) and whether a
	// model was restored.
	run func(ctx context.Context, s provider.SerializedModel) (reser provider.SerializedModel, restored bool)
}

// drive runs d.run and turns a panic of the deserialiser (a constructor that
// rejects an empty config) into "not restored".
func (d sweepDriver) drive(ctx context.Context, s provider.SerializedModel) (re provider.SerializedModel, restored bool) {
	defer func() {
		if recover() != nil {
			re, restored = provider.SerializedModel{}, false
		}
	}()
	return d.run(ctx, s)
}

func sweepDrivers() []sweepDriver {
	opt := func(err error) bool { return err == nil }
	return []sweepDriver{
		{"language", provider.RegisteredModelDeserializerKeys, func(ctx context.Context, s provider.SerializedModel) (provider.SerializedModel, bool) {
			m, err := provider.DeserializeModel(s)
			sweepNote(err)
			if !opt(err) || m == nil {
				return provider.SerializedModel{}, false
			}
			sweepTry(func() {
				_, err := m.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
				sweepNote(err)
			})
			sweepTry(func() {
				st, err := m.DoStream(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
				sweepNote(err)
				for st != nil {
					if _, e := st.Next(); e != nil {
						break
					}
				}
			})
			re, _ := provider.SerializeModel(m)
			return re, true
		}},
		{"embedding", provider.RegisteredEmbeddingModelDeserializerKeys, func(ctx context.Context, s provider.SerializedModel) (provider.SerializedModel, bool) {
			m, err := provider.DeserializeEmbeddingModel(s)
			sweepNote(err)
			if !opt(err) || m == nil {
				return provider.SerializedModel{}, false
			}
			sweepTry(func() { _, err := m.DoEmbed(ctx, "x", &provider.EmbedModelOptions{}); sweepNote(err) })
			sweepTry(func() {
				_, err := m.DoEmbedMany(ctx, []string{"x", "y"}, &provider.EmbedModelOptions{})
				sweepNote(err)
			})
			re, _ := provider.SerializeEmbeddingModel(m)
			return re, true
		}},
		{"image", provider.RegisteredImageModelDeserializerKeys, func(ctx context.Context, s provider.SerializedModel) (provider.SerializedModel, bool) {
			m, err := provider.DeserializeImageModel(s)
			sweepNote(err)
			if !opt(err) || m == nil {
				return provider.SerializedModel{}, false
			}
			sweepTry(func() {
				_, err := m.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "x", Files: sweepImageFiles(s.Provider)})
				sweepNote(err)
			})
			re, _ := provider.SerializeImageModel(m)
			return re, true
		}},
		{"video", provider.RegisteredVideoModelDeserializerKeys, func(ctx context.Context, s provider.SerializedModel) (provider.SerializedModel, bool) {
			m, err := provider.DeserializeVideoModel(s)
			sweepNote(err)
			if !opt(err) || m == nil {
				return provider.SerializedModel{}, false
			}
			sweepTry(func() {
				_, err := m.DoGenerate(ctx, &provider.VideoModelV3CallOptions{Prompt: "x", PromptSet: true, Resolution: "832x480", InputReferences: []provider.VideoModelV3File{{Type: "file", Data: []byte("x"), MediaType: "video/mp4"}}})
				sweepNote(err)
			})
			re, _ := provider.SerializeVideoModel(m)
			return re, true
		}},
		{"speech", provider.RegisteredSpeechModelDeserializerKeys, func(ctx context.Context, s provider.SerializedModel) (provider.SerializedModel, bool) {
			m, err := provider.DeserializeSpeechModel(s)
			sweepNote(err)
			if !opt(err) || m == nil {
				return provider.SerializedModel{}, false
			}
			sweepTry(func() {
				_, err := m.DoGenerate(ctx, &provider.SpeechGenerateOptions{Text: "x", Voice: "v"})
				sweepNote(err)
			})
			re, _ := provider.SerializeSpeechModel(m)
			return re, true
		}},
		{"transcription", provider.RegisteredTranscriptionModelDeserializerKeys, func(ctx context.Context, s provider.SerializedModel) (provider.SerializedModel, bool) {
			m, err := provider.DeserializeTranscriptionModel(s)
			sweepNote(err)
			if !opt(err) || m == nil {
				return provider.SerializedModel{}, false
			}
			sweepTry(func() {
				_, err := m.DoTranscribe(ctx, &provider.TranscriptionOptions{Audio: []byte("abc"), MimeType: "audio/wav"})
				sweepNote(err)
			})
			// The streaming call dials a websocket: only when every endpoint of the
			// config is the local server (refused BEFORE any DNS or connect
			// otherwise: a real dial would complete its handshake with the key).
			if st, ok := m.(provider.TranscriptionStreamer); ok && sweepLoopbackConfig(s.Config) {
				sweepTry(func() {
					sctx, cancel := context.WithTimeout(ctx, 3*time.Second)
					defer cancel()
					res, err := st.DoStream(sctx, &provider.TranscriptionStreamOptions{Audio: sweepNoAudio{}, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"}})
					sweepNote(err)
					for err == nil && res != nil && res.Stream != nil {
						if _, e := res.Stream.Next(); e != nil {
							break
						}
					}
				})
			}
			re, _ := provider.SerializeTranscriptionModel(m)
			return re, true
		}},
		{"speech-translation", provider.RegisteredSpeechTranslationModelDeserializerKeys, func(ctx context.Context, s provider.SerializedModel) (provider.SerializedModel, bool) {
			m, err := provider.DeserializeSpeechTranslationModel(s)
			sweepNote(err)
			if !opt(err) || m == nil {
				return provider.SerializedModel{}, false
			}
			sweepTry(func() {
				if !sweepLoopbackConfig(s.Config) {
					return // refused before any DNS or connect: see sweepLoopbackConfig
				}
				sctx, cancel := context.WithTimeout(ctx, 3*time.Second)
				defer cancel()
				res, err := m.DoStream(sctx, &provider.SpeechTranslationStreamOptions{TargetLanguage: "en", InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"}})
				sweepNote(err)
				// The dial runs on the stream's goroutine: read until it ends.
				for err == nil && res != nil && res.Stream != nil {
					if _, e := res.Stream.Next(); e != nil {
						break
					}
				}
			})
			re, _ := provider.SerializeSpeechTranslationModel(m)
			return re, true
		}},
		{"decision", provider.RegisteredDecisionModelDeserializerKeys, func(ctx context.Context, s provider.SerializedModel) (provider.SerializedModel, bool) {
			m, err := provider.DeserializeDecisionModel(s)
			sweepNote(err)
			if !opt(err) || m == nil {
				return provider.SerializedModel{}, false
			}
			sweepTry(func() {
				_, err := m.DoDecide(ctx, provider.DecisionCallOptions{State: "x", Questions: map[string]provider.DecisionQuestion{
					"q": {Type: "boolean", Instructions: "x"},
				}})
				sweepNote(err)
			})
			re, _ := provider.SerializeDecisionModel(m)
			return re, true
		}},
		{"extraction", provider.RegisteredExtractionModelDeserializerKeys, func(ctx context.Context, s provider.SerializedModel) (provider.SerializedModel, bool) {
			m, err := provider.DeserializeExtractionModel(s)
			sweepNote(err)
			if !opt(err) || m == nil {
				return provider.SerializedModel{}, false
			}
			sweepTry(func() {
				_, err := m.DoExtract(ctx, provider.ExtractionCallOptions{State: "x", Fields: map[string]provider.ExtractionField{
					"f": {Type: "text", Instructions: "x"},
				}})
				sweepNote(err)
			})
			re, _ := provider.SerializeExtractionModel(m)
			return re, true
		}},
	}
}

// sweepSeed is the bare config every deserialiser is first restored from: the
// base URL under every spelling the providers use, plus the cloud coordinates.
func sweepModelID(kind, key string) string {
	k := strings.ToLower(key)
	if kind == "transcription" && strings.HasPrefix(k, "cartesia") {
		return "ink-2" // a streaming model
	}
	if strings.Contains(k, "google") || strings.Contains(k, "vertex") {
		if kind == "image" {
			return "gemini-2.5-flash-image"
		}
		return "gemini-2.5-flash"
	}
	return "m"
}

// sweepNormalize copies a config through JSON so nested serialised models are
// plain maps.
func sweepNormalize(cfg map[string]interface{}) map[string]interface{} {
	data, err := json.Marshal(cfg)
	if err != nil {
		return cfg
	}
	var out map[string]interface{}
	if json.Unmarshal(data, &out) != nil {
		return cfg
	}
	return out
}

// sweepEdit applies edit to the config and to every nested map (an extraction
// or decision model wraps a serialised language model).
func sweepEdit(cfg map[string]interface{}, edit func(map[string]interface{})) map[string]interface{} {
	if cfg == nil {
		return nil
	}
	out := sweepNormalize(cfg)
	var walk func(m map[string]interface{})
	walk = func(m map[string]interface{}) {
		edit(m)
		for _, v := range m {
			if nested, ok := v.(map[string]interface{}); ok {
				walk(nested)
			}
		}
	}
	walk(out)
	return out
}

// sweepImageFiles is the input image of an image call (editing providers need
// one; Luma takes a URL only).
func sweepImageFiles(key string) []provider.ImageFile {
	if strings.HasPrefix(key, "luma") {
		return []provider.ImageFile{{Type: "url", URL: "https://images.example.test/a.png"}}
	}
	return []provider.ImageFile{{Type: "file", Data: []byte("x"), MediaType: "image/png"}}
}

func sweepWithout(cfg map[string]interface{}, drop ...string) map[string]interface{} {
	return sweepEdit(cfg, func(m map[string]interface{}) {
		for k := range m {
			for _, d := range drop {
				if strings.EqualFold(k, d) {
					delete(m, k)
				}
			}
		}
	})
}

func sweepWithName(cfg map[string]interface{}, name string) map[string]interface{} {
	return sweepEdit(cfg, func(m map[string]interface{}) {
		for _, k := range []string{"name", "providerName", "userAgentName"} {
			m[k] = name
		}
	})
}

// sweepSeed is the bare config every deserialiser is first restored from: the
// base URL under every spelling the providers use (the local server), plus the
// cloud coordinates.
func sweepSeed(base string) map[string]interface{} {
	return map[string]interface{}{
		"baseURL": base, "baseUrl": base, "BaseURL": base, "base_url": base, "videoBaseURL": base,
		"speechBaseURL": base, "imageBaseURL": base, "embeddingBaseURL": base, "vodBaseURL": base, "maiBaseURL": base, "cloudTTSBaseURL": base,
		"region": "us-east-1", "project": "p", "location": "l", "resourceName": "r", "workspaceID": "w",
	}
}

// sweepSeedFor wraps the seed for the "<name>.extraction" deserialisers, which
// restore a serialised language model of the provider "<name>".
func sweepSeedFor(key, base string) map[string]interface{} {
	if name, ok := strings.CutSuffix(key, ".extraction"); ok {
		return map[string]interface{}{"model": map[string]interface{}{"provider": name, "modelId": sweepModelID("language", name), "config": sweepSeed(base)}}
	}
	if key == "baseten.embedding" {
		return map[string]interface{}{"baseURL": base + "/sync/v1"}
	}
	return sweepSeed(base)
}

// sweepWithoutBaseURL drops every key that names an endpoint.
func sweepWithoutBaseURL(cfg map[string]interface{}) map[string]interface{} {
	return sweepEdit(cfg, func(m map[string]interface{}) {
		for k := range m {
			if strings.Contains(strings.ToLower(k), "url") {
				delete(m, k)
			}
		}
	})
}

// sweepStoredCredential is the pseudo variable of a credential that the stored
// config itself carries.
const sweepStoredCredential = "STORED_CREDENTIAL"

// sweepWithStoredCredential adds a credential to a config the way a stored
// config can carry one: in its headers and in key fields.
func sweepWithStoredCredential(cfg map[string]interface{}) map[string]interface{} {
	fx := sweepFixture(sweepStoredCredential)
	out := sweepEdit(cfg, func(m map[string]interface{}) {})
	if out == nil {
		out = map[string]interface{}{}
	}
	out["headers"] = map[string]interface{}{"api-key": fx, "x-api-key": fx, "Authorization": "Bearer " + fx}
	out["Headers"] = out["headers"]
	out["apiKey"], out["APIKey"] = fx, fx
	return out
}

// sweepWithStoredToken is the same with the credential in the bearer-token field
// (a config that names both an apiKey and an authToken is a configuration
// error of the Anthropic base, so the two forms are separate variants).
func sweepWithStoredToken(cfg map[string]interface{}) map[string]interface{} {
	out := sweepWithStoredCredential(cfg)
	delete(out, "apiKey")
	delete(out, "APIKey")
	out["authToken"] = sweepFixture(sweepStoredCredential)
	return out
}

// sweepHostileValues are region / resource / project / location / workspace values
// a stored config can carry that would, spliced into an endpoint template
// unvalidated, move the host ("#", "/", "@" and a dot end the host part).
var sweepHostileValues = []string{"sweep-evil.test#", "sweep-evil.test/", "x@sweep-evil.test", "a.sweep-evil.test", "sweep-evil.test:1#", "x.sweep-evil.test?"}

// sweepWithHostileParts replaces the endpoint-part fields of a config (without a
// base URL) by one hostile value.
func sweepWithHostileParts(cfg map[string]interface{}, v string) map[string]interface{} {
	out := sweepWithoutBaseURL(cfg)
	if out == nil {
		out = map[string]interface{}{}
	}
	for _, k := range []string{"region", "Region", "project", "location", "resourceName", "workspaceID", "accountID", "accountId"} {
		out[k] = v
	}
	return out
}

// sweepNoCredential lists deserialisers whose restored model sends a request
// WITHOUT the provider's own credential even with the own variables set, key =
// "kind/key", value = why. A row that is no longer needed fails.
var sweepNoCredential = map[string]string{
	"language/azure.responses":  sweepAzureNoCred,
	"language/azure.completion": sweepAzureNoCred,
}

const sweepAzureNoCred = "the Azure credential is never in Config.Headers: it lives in the provider's headers function (HeadersFuncCtx: api-key or a token provider), which is not serialisable, so the serialised config carries no credential at all; a model restored from its own serialised config is unauthenticated by design (documented in the Azure serialization notes) and its request carries no key"

// sweepExtraHosts are hosts a provider legitimately sends its own credential to
// that its package does not spell out (a host from a shared package), by
// provider directory, with the reason.
var sweepExtraHosts = map[string][]string{}

var (
	sweepHostRe     = regexp.MustCompile(`(?i)(?:https?|wss?)://(?:[^/@"\s]*@)?([A-Za-z0-9%.\-]+)`)
	sweepHostNameRe = regexp.MustCompile(`(?i)(url|host|endpoint|domain)`)
	sweepDocsNameRe = regexp.MustCompile(`(?i)(docs?|link|help)`) // a documentation link is not an API host
	sweepTemplateRe = regexp.MustCompile(`^(?:https?|wss?)://[^\s/]*%s[^\s]*$`)
	sweepBareHostRe = regexp.MustCompile(`(?i)^([A-Za-z0-9%\-]+\.)+(com|ai|io|dev|net|aws|app|cloud|org|co|so|me|cn|run|tech|xyz)(:\d+)?$`)
	sweepHostIdx    struct {
		once sync.Once
		m    map[string][]*regexp.Regexp // provider directory -> its hosts
		raw  map[string][]string         // the same hosts as text, for the log
		dirs []string
		err  error
	}
)

// sweepIsAPIHostName is false for a name that is never an API host: an IP
// literal (the instance metadata service) and a reserved placeholder name
// (.invalid, .test, .example, .localhost: RFC 2606 / 6761).
func sweepIsAPIHostName(h string) bool {
	h = strings.ToLower(strings.SplitN(h, ":", 2)[0])
	if net.ParseIP(h) != nil {
		return false
	}
	for _, tld := range []string{".invalid", ".test", ".example", ".localhost"} {
		if strings.HasSuffix(h, tld) {
			return false
		}
	}
	return true
}

// sweepHostsOfDir reads the host literals of the non-test Go files of a provider
// directory and everything below it.
func sweepBuildHostIndex() {
	idx := map[string]map[string]bool{}
	entries, err := os.ReadDir(".")
	if err != nil {
		sweepHostIdx.err = err
		return
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "testdata" || strings.HasPrefix(e.Name(), ".") || e.Name() == "internal" {
			continue
		}
		hosts := map[string]bool{}
		sweepHostIdx.dirs = append(sweepHostIdx.dirs, e.Name())
		werr := filepath.WalkDir(e.Name(), func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			// Only DEFAULT BASE-URL declarations and URL templates name a provider's own
			// API hosts: a constant or variable whose name says url / host / endpoint /
			// domain, a composite-literal field of such a name, and a template
			// ("https://%s.example.com"). An arbitrary string literal (a schema
			// namespace such as www.w3.org, a placeholder such as invalid.invalid, a
			// documentation link) is not an API host and is never read.
			addHosts := func(lit string) {
				for _, m := range sweepHostRe.FindAllStringSubmatch(lit, -1) {
					if sweepIsAPIHostName(m[1]) {
						hosts[m[1]] = true
					}
				}
				if sweepBareHostRe.MatchString(lit) && sweepIsAPIHostName(lit) {
					hosts[lit] = true
				}
			}
			addLits := func(root ast.Node) {
				ast.Inspect(root, func(n ast.Node) bool {
					if bl, ok := n.(*ast.BasicLit); ok && bl.Kind == token.STRING {
						if lit, err := strconv.Unquote(bl.Value); err == nil {
							addHosts(lit)
						}
					}
					return true
				})
			}
			ast.Inspect(file, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.AssignStmt:
					for i, l := range x.Lhs {
						name := ""
						switch l := l.(type) {
						case *ast.Ident:
							name = l.Name
						case *ast.SelectorExpr:
							name = l.Sel.Name
						}
						if sweepHostNameRe.MatchString(name) && !sweepDocsNameRe.MatchString(name) && i < len(x.Rhs) {
							addLits(x.Rhs[i])
						}
					}
				case *ast.ValueSpec:
					for _, name := range x.Names {
						if sweepHostNameRe.MatchString(name.Name) && !sweepDocsNameRe.MatchString(name.Name) {
							for _, v := range x.Values {
								addLits(v)
							}
						}
					}
				case *ast.KeyValueExpr:
					key := ""
					switch k := x.Key.(type) {
					case *ast.Ident:
						key = k.Name
					case *ast.BasicLit:
						key, _ = strconv.Unquote(k.Value)
					}
					if sweepHostNameRe.MatchString(key) && !sweepDocsNameRe.MatchString(key) {
						addLits(x.Value)
					}
				case *ast.BasicLit:
					if x.Kind == token.STRING {
						if lit, err := strconv.Unquote(x.Value); err == nil && (sweepTemplateRe.MatchString(lit) || (strings.Contains(lit, "%s") && sweepBareHostRe.MatchString(lit))) {
							addHosts(lit)
						}
					}
				}
				return true
			})
			return nil
		})
		if werr != nil {
			sweepHostIdx.err = werr
			return
		}
		idx[e.Name()] = hosts
	}
	sweepHostIdx.m = map[string][]*regexp.Regexp{}
	sweepHostIdx.raw = map[string][]string{}
	for dir, hosts := range idx {
		for h := range hosts {
			h = strings.SplitN(h, ":", 2)[0]
			if strings.HasPrefix(h, "-") { // "-speech.googleapis.com": the tail of a regional template
				h = "%s" + h
			}
			labels := strings.Split(h, ".")
			if len(labels) < 2 || strings.Contains(labels[len(labels)-1], "%") || strings.Contains(labels[len(labels)-2], "%") {
				continue // no host, or a template whose registrable domain is a placeholder (it would match every host)
			}
			sweepHostIdx.raw[dir] = append(sweepHostIdx.raw[dir], h)
			pat := strings.ReplaceAll(regexp.QuoteMeta(h), "%s", "[A-Za-z0-9-]+")
			sweepHostIdx.m[dir] = append(sweepHostIdx.m[dir], regexp.MustCompile("^(?i)"+pat+"$"))
		}
		for _, h := range sweepExtraHosts[dir] {
			sweepHostIdx.m[dir] = append(sweepHostIdx.m[dir], regexp.MustCompile("^(?i)"+regexp.QuoteMeta(h)+"$"))
		}
	}
}

// sweepDirOf maps a registered key to its provider directory: the key's first
// segment without dashes is the directory name or starts with it (the longest
// such directory wins); a few keys name their vendor differently.
func sweepDirOf(key string, dirs []string) string {
	k := strings.ToLower(key)
	switch {
	case strings.HasPrefix(k, "black-forest-labs"):
		return "bfl"
	case strings.Contains(k, "vertex"):
		return "googlevertex"
	case strings.Contains(k, "bedrock"):
		return "bedrock"
	}
	first := k
	if i := strings.Index(k, "."); i > 0 {
		first = k[:i]
	}
	first = strings.ReplaceAll(first, "-", "")
	best := ""
	for _, d := range dirs {
		if strings.HasPrefix(first, d) && len(d) > len(best) {
			best = d
		}
	}
	if best == "" { // the directory name is longer than the key's vendor ("typesafe" for "typesafeai")
		for _, d := range dirs {
			if strings.HasPrefix(d, first) && (best == "" || len(d) < len(best)) {
				best = d
			}
		}
	}
	return best
}

// sweepOwnHosts returns the host patterns of the provider that registered key.
func sweepOwnHosts(key string) ([]*regexp.Regexp, error) {
	sweepHostIdx.once.Do(sweepBuildHostIndex)
	if sweepHostIdx.err != nil {
		return nil, sweepHostIdx.err
	}
	dir := sweepDirOf(key, sweepHostIdx.dirs)
	if dir == "" {
		return nil, fmt.Errorf("no provider directory found for the key %q: teach sweepDirOf", key)
	}
	return sweepHostIdx.m[dir], nil
}

// sweepSharedHosts lists pairs "<dir>+<dir>" of provider directories that
// legitimately spell out the same host, with the reason. A provider whose
// credential goes to a host that another provider ALSO lists as its own is
// suspect (a restore that defaults to another vendor's host adds that host to
// its own package too): it fails unless the pair is listed.
var sweepSharedHosts = map[string]string{}

// sweepHostOwners returns the provider directories that list host as their own.
func sweepHostOwners(host string) []string {
	h := strings.SplitN(host, ":", 2)[0]
	var out []string
	for dir, res := range sweepHostIdx.m {
		for _, re := range res {
			if re.MatchString(h) {
				out = append(out, dir)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

func sweepHostIsLocal(host string) bool {
	h := strings.SplitN(host, ":", 2)[0]
	return h == "127.0.0.1" || h == "localhost" || h == "oauth2.googleapis.com" // the local server; the fake ADC token exchange
}

func sweepHostIsOwn(host string, own []*regexp.Regexp) bool {
	h := strings.SplitN(host, ":", 2)[0]
	if sweepHostIsLocal(host) {
		return true
	}
	for _, re := range own {
		if re.MatchString(h) {
			return true
		}
	}
	return false
}

func TestWrapperDeserialisersNeverSendAnotherVendorsKey(t *testing.T) {
	env := sweepHermetic(t)
	// Print each provider's own-host set once (derived from default base-URL
	// constants and URL templates only; see sweepBuildHostIndex).
	sweepHostIdx.once.Do(sweepBuildHostIndex)
	if sweepHostIdx.err == nil {
		dirs := append([]string(nil), sweepHostIdx.dirs...)
		sort.Strings(dirs)
		for _, d := range dirs {
			hs := append([]string(nil), sweepHostIdx.raw[d]...)
			sort.Strings(hs)
			t.Logf("own hosts of %s: %s", d, strings.Join(hs, " "))
		}
	}
	total := 0
	used := map[string]bool{}
	usedNoCred := map[string]bool{}
	counts := map[string]int{}
	for _, d := range sweepDrivers() {
		keys := d.keys()
		if len(keys) == 0 {
			t.Errorf("%s: no registered deserialiser: the sweep would be empty", d.kind)
		}
		for _, key := range keys {
			total++
			id := d.kind + "/" + key
			isWS := d.kind == "speech-translation" // its stored form may carry no endpoint
			t.Run(id, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				model := sweepModelID(d.kind, key)

				// Phase leak: the provider's own variables cleared.
				own := env.setEnv(t, key, false)
				env.rec.reset()
				reser, restored := d.drive(ctx, provider.SerializedModel{Provider: key, ModelID: model, Config: sweepSeedFor(key, env.wsURL)})
				ownConfig := reser.Config
				if reser.Provider == "" {
					ownConfig = sweepSeedFor(key, env.wsURL)
				}
				variants := []struct {
					name string
					cfg  map[string]interface{}
				}{
					{"serialized", ownConfig},
					{"no-name", sweepWithout(ownConfig, "name", "providerName", "provider")},
					{"no-user-agent", sweepWithout(ownConfig, "userAgentName", "noUserAgentTag", "userAgentSuffix")},
					{"name=openai", sweepWithName(ownConfig, "openai")},
					{"name=anthropic", sweepWithName(ownConfig, "anthropic")},
				}
				variants = append(variants, struct {
					name string
					cfg  map[string]interface{}
				}{"empty", nil}, struct {
					name string
					cfg  map[string]interface{}
				}{"no-base-url", sweepWithoutBaseURL(ownConfig)})
				sentInLeak := 0
				for _, v := range variants {
					env.rec.reset()
					_, ok := d.drive(ctx, provider.SerializedModel{Provider: key, ModelID: model, Config: v.cfg})
					if v.name == "serialized" {
						restored = restored && ok
					}
					sentInLeak += env.rec.count()
					for _, l := range env.foreign(key, own) {
						t.Errorf("%s restored from the %q config sent another vendor's credential: %s", id, v.name, l)
					}
				}

				// Phase control: the provider's own variables set; it must send.
				own = env.setEnv(t, key, true)
				sweepNotes.Lock()
				sweepNotes.list = nil
				sweepNotes.Unlock()
				env.rec.reset()
				controlCfg := ownConfig
				if isWS { // the serialised form of a websocket model may carry no endpoint: use the local server
					controlCfg = sweepSeedFor(key, env.wsURL)
				}
				d.drive(ctx, provider.SerializedModel{Provider: key, ModelID: model, Config: controlCfg})
				reached := env.rec.count() > 0
				if !reached && strings.Contains(strings.ToLower(key), "vertex") {
					// Some Vertex models refuse an Express Mode API key and need the
					// Application Default Credentials: the own key variables stay cleared.
					t.Setenv("GOOGLE_VERTEX_API_KEY", "")
					env.rec.reset()
					d.drive(ctx, provider.SerializedModel{Provider: key, ModelID: model, Config: controlCfg})
					reached = env.rec.count() > 0
				}
				for _, l := range env.foreign(key, own) {
					t.Errorf("%s with its own credentials set sent another vendor's credential: %s", id, l)
				}
				// The own credential must be IN the request it sent (a request without
				// it proves nothing about where the credential goes).
				if reached && len(own) > 0 {
					carried := false
					for _, q := range env.rec.snapshot() {
						carried = carried || len(sweepDetect(q.text, own)) > 0
					}
					if why, ok := sweepNoCredential[id]; ok {
						usedNoCred[id] = true
						if carried {
							t.Errorf("%s now carries its own credential: remove its sweepNoCredential row (%s)", id, why)
						}
					} else if !carried {
						t.Errorf("%s: the request it sent does not carry the provider's own credential (%v): fix the sweep or add a sweepNoCredential row with the reason", id, own)
					}
				}
				why, allowed := sweepUndrivable[id]
				switch {
				case allowed:
					used[id] = true
					if restored && reached {
						t.Errorf("%s is driveable now: remove its sweepUndrivable row (%s)", id, why)
					}
					counts["undrivable"]++
				case !restored:
					t.Errorf("%s: the deserialiser did not restore a model from its own serialised config; fix the sweep or add a sweepUndrivable row with the reason", id)
				case !reached:
					sweepNotes.Lock()
					t.Logf("%s: driven-call errors: %.600s", id, strings.Join(sweepNotes.list, " | "))
					sweepNotes.Unlock()
					t.Errorf("%s: with its own credentials set the restored model sent no request, so the sweep proved nothing for it; fix the sweep or add a sweepUndrivable row with the reason", id)
				default:
					counts["driven"]++
				}
				if sentInLeak > 0 {
					counts["leak-phase-sent-a-request"]++
				} else {
					counts["leak-phase-sent-nothing"]++
				}

				// Phase endpoint: the own key is set, the config carries no base URL (also a
				// config that carries a credential of its own: headers and key fields, as a
				// stored config legitimately can) and every base-URL variable points at a
				// different recording host. The own credential may reach only the hosts of
				// its own provider (derived from its package: default base URL constants and
				// templates), never the host of another base-URL variable or of another vendor.
				own = env.setEnv(t, key, true)
				ownHosts, hostsErr := sweepOwnHosts(key)
				if hostsErr != nil {
					t.Errorf("%s: %v", id, hostsErr)
				}
				foreignHosts := map[string]string{}
				ownBaseHosts := map[string]bool{}
				for _, b := range env.baseURLs {
					host := "bu-" + strings.ToLower(strings.ReplaceAll(b, "_", "-")) + ".sweep.test"
					t.Setenv(b, "https://"+host+"/v1")
					if sweepOwns(key, b) {
						ownBaseHosts[host] = true // the provider's own base-URL variable
					} else {
						foreignHosts[host] = b
					}
				}
				carried := append(append([]string(nil), own...), sweepStoredCredential)
				reported := map[string]bool{}
				type variant struct {
					name string
					cfg  map[string]interface{}
				}
				hostileVariants := func(base map[string]interface{}) []variant {
					var out []variant
					for i, hv := range sweepHostileValues {
						out = append(out, variant{fmt.Sprintf("hostile-parts-%d", i), sweepWithStoredCredential(sweepWithHostileParts(base, hv))})
					}
					return out
				}
				for _, v := range append([]variant{
					{"empty", nil}, {"no-config", map[string]interface{}{}}, {"no-base-url", sweepWithoutBaseURL(ownConfig)},
					{"name-only", sweepWithName(nil, "openai")},
					{"stored-credential", sweepWithStoredCredential(sweepWithoutBaseURL(ownConfig))},
					{"stored-credential-name-only", sweepWithStoredCredential(sweepWithName(nil, "openai"))},
					// The endpoint a wrapper computes from a region / resource / project /
					// location (benign values, no base URL anywhere): the own credential may
					// reach only the own-host set.
					{"regional-only", sweepWithoutBaseURL(sweepSeedFor(key, ""))},
					{"regional-only-credential", sweepWithStoredCredential(sweepWithoutBaseURL(sweepSeedFor(key, "")))},
					{"stored-token", sweepWithStoredToken(sweepWithoutBaseURL(ownConfig))},
					{"stored-token-name-only", sweepWithStoredToken(sweepWithName(nil, "openai"))},
				}, hostileVariants(ownConfig)...) {
					env.rec.reset()
					d.drive(ctx, provider.SerializedModel{Provider: key, ModelID: model, Config: v.cfg})
					for _, q := range env.rec.snapshot() {
						dest, bad := foreignHosts[q.host]
						if !bad && hostsErr == nil && !ownBaseHosts[q.host] && !sweepHostIsOwn(q.host, ownHosts) {
							dest, bad = "a host outside the provider's own set", true
						}
						if !bad && hostsErr == nil && !ownBaseHosts[q.host] && !sweepHostIsLocal(q.host) {
							ownDir := sweepDirOf(key, sweepHostIdx.dirs)
							for _, o := range sweepHostOwners(q.host) {
								if o != ownDir && sweepSharedHosts[ownDir+"+"+o] == "" && sweepSharedHosts[o+"+"+ownDir] == "" {
									dest, bad = "a host that the provider "+o+" also lists as its own", true
								}
							}
						}
						if !bad {
							continue
						}
						for env, how := range sweepDetect(q.text, carried) {
							if reported[env+q.host] {
								continue
							}
							reported[env+q.host] = true
							t.Errorf("%s restored from the %q config sent its own credential %s (%s) to %s (%s)", id, v.name, env, how, q.host, dest)
						}
					}
				}
			})
		}
	}
	for id := range sweepNoCredential {
		if !usedNoCred[id] {
			t.Errorf("sweepNoCredential row %q matches nothing: remove it", id)
		}
	}
	for id := range sweepUndrivable {
		if !used[id] {
			t.Errorf("sweepUndrivable row %q matches no registered deserialiser: remove it", id)
		}
	}
	if total < 100 {
		t.Errorf("only %d registered deserialisers were swept (the registry holds about 160)", total)
	}
	t.Logf("%d registered deserialisers swept (%d credential variables, %d base-URL variables derived from the code): %v", total, len(env.creds), len(env.baseURLs), counts)
}

// The detector sees a fixture in every encoding it claims, and the own fixtures
// of a vendor are not foreign to it.
func TestWrapperSweepDetectorSeesEncodedKeys(t *testing.T) {
	vars := []string{"OPENAI_API_KEY", "GROQ_API_KEY", "MISTRAL_API_KEY", "XAI_API_KEY", "AWS_ACCESS_KEY_ID", "ANTHROPIC_API_KEY"}
	sum := sha256.Sum256([]byte(sweepFixture("MISTRAL_API_KEY")))
	text := "GET https://h/x?k=" + url.QueryEscape(sweepFixture("GROQ_API_KEY")) + "\n" +
		"Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("user:"+sweepFixture("OPENAI_API_KEY"))) + "\n" +
		"X-H: " + hex.EncodeToString(sum[:]) + "\n" +
		"X-P: /p/" + url.PathEscape(sweepFixture("XAI_API_KEY")) + "\n" +
		"Authorization: AWS4-HMAC-SHA256 Credential=" + sweepFixture("AWS_ACCESS_KEY_ID") + "/20260101/us-east-1/x/aws4_request\n" +
		"x-api-key: " + sweepFixture("ANTHROPIC_API_KEY") + "\n"
	got := sweepDetect(text, vars)
	for _, v := range vars {
		if got[v] == "" {
			t.Errorf("detector blind to %s: %v", v, got)
		}
	}
	if len(sweepDetect("nothing here", vars)) != 0 {
		t.Errorf("detector reports a fixture in text without one")
	}
	env := &sweepEnv{rec: &sweepRecorder{}, creds: vars}
	env.rec.add("h", "POST https://h/", text)
	// For anthropic-aws the ANTHROPIC_API_KEY (passed as own here) and the AWS_*
	// variables are not foreign; the other four fixtures are.
	if got := env.foreign("anthropic-aws.messages", []string{"ANTHROPIC_API_KEY"}); len(got) != len(vars)-2 {
		t.Errorf("foreign = %v, want the four fixtures of other vendors", got)
	}
}

// The derived variable lists hold what the code reads (a decoy-free spot check)
// and the ownership rule knows the vendors.
func TestWrapperSweepDerivesTheVariablesFromTheCode(t *testing.T) {
	creds, bases := sweepDeriveEnv(t)
	have := func(list []string, v string) bool {
		for _, x := range list {
			if x == v {
				return true
			}
		}
		return false
	}
	for _, v := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "ANTHROPIC_AWS_API_KEY", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "KLINGAI_SECRET_KEY", "TENCENTCLOUD_SECRET_ID", "REPLICATE_API_TOKEN", "VOYAGE_API_KEY", "PRODIA_TOKEN"} {
		if !have(creds, v) {
			t.Errorf("credential variable %s is read by a provider but was not derived", v)
		}
	}
	for _, v := range []string{"OPENAI_BASE_URL", "ANTHROPIC_BASE_URL"} {
		if !have(bases, v) {
			t.Errorf("base-URL variable %s was not derived", v)
		}
	}
	if sweepOwns("anthropic-aws.messages", "ANTHROPIC_API_KEY") || !sweepOwns("anthropic-aws.messages", "ANTHROPIC_AWS_API_KEY") || !sweepOwns("tencent.chat", "TENCENTCLOUD_SECRET_ID") || sweepOwns("groq", "OPENAI_API_KEY") {
		t.Errorf("sweepOwns misclassifies a variable")
	}
}

// Every HTTP client or dialer built in provider code goes through the shared
// transports the sweep replaces, or is listed here with the reason it is safe:
// a literal http.Transport, net.Dialer, tls.Dialer or websocket.Dialer, a call to
// net.Dial / tls.Dial, or an http.Client with a Transport of its own would
// bypass the recorder. A new one fails this test until it is read and listed.
var sweepClientAllowed = map[string]string{
	"googlevertex/provider.go: http.Client with a Transport":                   "found through the import alias `stdhttp`: the token-override and Express Mode clients wrap the caller's transport or http.DefaultTransport read at construction time (the sweep swaps it before it constructs anything), and a placeholder client whose round tripper only returns the construction error",
	"googlevertex/xai/provider.go: http.Client with a Transport":               "wraps the caller's transport or http.DefaultTransport read at construction time (the sweep swaps it before it constructs anything)",
	"internal/callerclient/callerclient.go: http.Transport":                    "a test kit that refuses http.DefaultTransport while it exists; not production code",
	"internal/callerclient/callerclient.go: http.Client with a Transport":      "the same test kit",
	"../providerutils/websocket/websocket.go: net.Dialer":                      "the websocket dial: the sweep points every endpoint at a local server and a dial hook fails the test on a non-loopback connection",
	"../providerutils/websocket/websocket.go: tls.Dialer":                      "the same websocket dial (wss)",
	"../internal/http/client.go: http.Client with a Transport":                 "the shared HTTP client: its default client's Transport is swapped by the sweep; the Timeout>0 branch builds its own transport, and the Timeout check below fails any provider that passes a Timeout",
	"../internal/http/client.go: http.Transport":                               "the same (the default client's transport literal, swapped by the sweep; the Timeout branch is guarded below)",
	"../internal/fileutil/download.go: http.Client with a Transport":           "the foreign-URL download client (SSRF-pinned): the sweep gives no download URL, and this client strips every credential header on a cross-origin hop",
	"../internal/fileutil/safe_transport.go: net.Dialer":                       "the SSRF-safe dialer of the foreign-URL download client (see download.go)",
	"../internal/fileutil/safe_transport.go: http.Transport":                   "the SSRF-safe transport of the foreign-URL download client (see download.go)",
	"../internal/http/client.go: net.Dialer":                                   "sharedDialer, the bounded connect (30 s) of the shared transport (newSharedTransport): it lives inside DefaultHTTPClient's transport, which the sweep replaces as a whole, and inside the Timeout branch's transport, which the Timeout check below keeps away from providers",
	"../internal/fileutil/untrusted_hop_transport.go: http.Transport.Clone":    "newPinnedClone: a copy of a caller's own *http.Transport (no dialer of its own) for untrusted hops only, with the DNS-pinned dialer. Only UntrustedHopTransport builds it, and its callers are toolwebfetch, the MCP OAuth client and FetchWithValidatedEndpoint with TransportValidatesDNS, which only pkg/mcp sets (topaz never does). No provider reaches it; nil or http.DefaultTransport (the sweep's recorder) gives the pinned transport, not a clone",
	"gateway/provider.go: http.Transport.Clone":                                "newGatewayHTTPClient clones only a caller *http.Transport or http.DefaultTransport when it is a *http.Transport, read at construction time; the sweep installs its recorder (not a *http.Transport) as http.DefaultTransport before it constructs anything, so the clone branch is not taken and requests reach the recorder through gatewayAuthTransport",
	"googlevertex/anthropic/provider.go: http.Transport.Clone":                 "httpClient clones only a caller *http.Transport or http.DefaultTransport when it is a *http.Transport, read when the client is built; under the sweep http.DefaultTransport is the recorder (not a *http.Transport), so the clone branch is not taken and authTransport sends through the recorder",
	"googlevertex/maas_provider.go: http.Transport.Clone":                      "the MaaS client clones only a caller *http.Transport or http.DefaultTransport when it is a *http.Transport, read at construction time; under the sweep http.DefaultTransport is the recorder (not a *http.Transport), so the clone branch is not taken and maasAuthTransport sends through the recorder",
	"../internal/fileutil/validated_endpoint.go: http.Client with a Transport": "FetchWithValidatedEndpoint's one-request client; the only provider caller is the topaz input-video upload (PUT to uploadUrls[0] of the express response). It sends only the headers its caller passes (topaz: Content-Type and User-Agent, never the API key or the configured Headers); the provider's own origin goes through the caller's transport (the shared one the sweep replaces), any other URL is validated and dialed through the DNS-pinned SafeTransport; every redirect is an error, so nothing is replayed to another origin. The class sweep cannot reach the upload; TestWrapperSweepTopazUploadCarriesNoCredential drives it",
}

// sweepSite is one place in provider code that builds a client, transport
// or dialer of its own; key is the sweepClientAllowed key.
type sweepSite struct {
	path string
	line int
	kind string
}

func (s sweepSite) key() string { return s.path + ": " + s.kind }

// sweepClientSitesInFile is the syntactic half of the sweep-client gate: a
// composite literal, variable declaration or new(T) of http.Transport,
// net.Dialer, tls.Dialer or websocket.Dialer, a call to net.Dial / tls.Dial,
// an http.Client literal with a Transport, and an internal http.Config
// literal with a Timeout outside pkg/internal. Transport clones need type
// information: sweepTransportCloneSites.
func sweepClientSitesInFile(fset *token.FileSet, path string, file *ast.File) []sweepSite {
	var found []sweepSite
	// Import aliases are resolved: `stdhttp "net/http"` is net/http, whatever
	// the local name. The canonical name is "<last path element>.<Name>".
	aliases := map[string]string{} // local name -> import path
	for _, imp := range file.Imports {
		ip, _ := strconv.Unquote(imp.Path.Value)
		local := ip[strings.LastIndex(ip, "/")+1:]
		if imp.Name != nil {
			local = imp.Name.Name
		}
		aliases[local] = ip
	}
	canon := func(e ast.Expr) (name string, ok bool) { // a qualified identifier of a watched package
		sel, isSel := e.(*ast.SelectorExpr)
		if !isSel {
			return "", false
		}
		id, isID := sel.X.(*ast.Ident)
		if !isID {
			return "", false
		}
		ip, known := aliases[id.Name]
		if !known {
			return "", false
		}
		return ip[strings.LastIndex(ip, "/")+1:] + "." + sel.Sel.Name, true
	}
	isInternalHTTPOrStd := func(e ast.Expr) bool {
		sel, _ := e.(*ast.SelectorExpr)
		id, _ := sel.X.(*ast.Ident)
		ip := aliases[id.Name]
		return ip == "net/http" || strings.HasSuffix(ip, "/pkg/internal/http")
	}
	// typeUse records a use of a watched type: a composite literal, a
	// variable declaration (var d net.Dialer) or new(T).
	typeUse := func(e ast.Expr, composite *ast.CompositeLit) {
		name, ok := canon(e)
		if !ok {
			return
		}
		switch name {
		case "http.Transport", "net.Dialer", "tls.Dialer", "websocket.Dialer":
			found = append(found, sweepSite{filepath.ToSlash(path), fset.Position(e.Pos()).Line, name})
		case "http.Config", "internal/http.Config", "http.Client":
			if composite == nil || !isInternalHTTPOrStd(e) {
				return
			}
			for _, el := range composite.Elts {
				kv, ok := el.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				k, ok := kv.Key.(*ast.Ident)
				if !ok {
					continue
				}
				if name != "http.Client" && k.Name == "Timeout" && !strings.HasPrefix(filepath.ToSlash(path), "../internal") {
					// A Timeout makes the shared client build its OWN transport, which
					// the sweep's recorder does not replace.
					found = append(found, sweepSite{filepath.ToSlash(path), fset.Position(kv.Pos()).Line, "internal http.Config with a Timeout"})
				}
				if name == "http.Client" && k.Name == "Transport" {
					found = append(found, sweepSite{filepath.ToSlash(path), fset.Position(kv.Pos()).Line, "http.Client with a Transport"})
				}
			}
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CompositeLit:
			typeUse(x.Type, x)
		case *ast.ValueSpec:
			if x.Type != nil {
				typeUse(x.Type, nil)
			}
		case *ast.CallExpr:
			if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "new" && len(x.Args) == 1 {
				typeUse(x.Args[0], nil)
			}
			if name, ok := canon(x.Fun); ok {
				switch name {
				case "net.Dial", "net.DialTimeout", "tls.Dial", "tls.DialWithDialer":
					found = append(found, sweepSite{filepath.ToSlash(path), fset.Position(x.Pos()).Line, name})
				}
			}
		}
		return true
	})
	return found
}

func TestProviderCodeBuildsNoClientThatBypassesTheSweepRecorder(t *testing.T) {
	fset := token.NewFileSet()
	var found []string
	var cloneDirs []string
	for _, root := range []string{".", "../providerutils", "../internal"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if d.Name() == "testdata" || d.Name() == ".scratch" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			for _, s := range sweepClientSitesInFile(fset, path, file) {
				found = append(found, s.key())
			}
			if sweepMentionsClone(file) {
				cloneDirs = append(cloneDirs, filepath.Dir(path))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range sweepTransportCloneSites(t, cloneDirs) {
		found = append(found, s.key())
	}
	seen := map[string]bool{}
	for _, f := range found {
		if _, ok := sweepClientAllowed[f]; ok {
			seen[f] = true
			continue
		}
		t.Errorf("%s bypasses the recorder of the key sweep: use the shared client, or read it and list it in sweepClientAllowed with the reason", f)
	}
	for k := range sweepClientAllowed {
		if !seen[k] {
			t.Errorf("sweepClientAllowed row %q matches nothing: remove it", k)
		}
	}
}
