package providers_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/gateway"
	"github.com/digitallysavvy/go-ai/pkg/providers/minimax"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providers/openresponses"
	"github.com/digitallysavvy/go-ai/pkg/providers/youcom"
)

// argErrorOn reports an InvalidArgumentError whose field is field.
func argErrorOn(err error, field string) bool {
	var iae *providererrors.InvalidArgumentError
	return errors.As(err, &iae) && iae.Field == field
}

func TestEndpointFieldPreservesInvalidArgument(t *testing.T) {
	const good = "https://api.sweep.test/v1"
	for _, row := range []struct{ dir, kind, field string }{
		{"alibaba", "embedding", "EmbeddingBaseURL"},
		{"alibaba", "video", "VideoBaseURL"},
		{"assemblyai", "speech", "SpeechBaseURL"},
		{"baseten", "decision", "ModelURL"},
		{"minimax", "image", "ImageBaseURL"},
		{"minimax", "video", "VideoBaseURL"},
	} {
		t.Run(row.dir+"."+row.field, func(t *testing.T) {
			for _, u := range hostileBaseURLs {
				rec := &sweepRecorder{}
				p, err := confBuildWith(row.dir, good, nil, func(cfg reflect.Value) {
					cfg.FieldByName("HTTPClient").Set(reflect.ValueOf(&http.Client{Transport: rec}))
					cfg.FieldByName(row.field).SetString(u)
				})
				if err != nil {
					t.Fatalf("%q: building provider: %v", u, err)
				}
				m := confModel(p, row.dir, row.kind)
				if m == nil {
					t.Fatalf("%q: no %s model", u, row.kind)
				}
				if pnc, err := hostileCall(m); pnc != "" {
					t.Errorf("%q: model call panicked: %s", u, pnc)
				} else if field := lowerFirst(row.field); !argErrorOn(err, field) {
					t.Errorf("%q: err = %v, want an InvalidArgumentError on %s", u, err, field)
				}
				if n := rec.count(); n != 0 {
					t.Errorf("%q: %d request(s) were sent (to %v)", u, n, rec.snapshot())
				}
			}
		})
	}
}

// An explicitly configured base URL that is invalid is NEVER replaced by a
// default: every request path of that model (start, status / resume, generate,
// image) fails with an InvalidArgumentError naming the field, and nothing is
// sent (the status path used to download from the default video host with the
// key). The video and image fields of minimax.
func TestMinimaxInvalidEndpointFieldFailsEveryPath(t *testing.T) {
	const noHost = "baseURL must be an absolute URL that names a host (for example https://api.example.com/v1)"
	messages := map[string]string{
		"127.0.0.1:8080/v1": "Invalid URL", "https://api example.com/v1": "Invalid URL",
		"http://[fe80::1%en0]:8080/v1": "Invalid URL", "http://[::1": "Invalid URL",
		"   ":             "baseURL must be a non-empty string.",
		"localhost:11434": noHost, "//": noHost, "https://": noHost, "https:///v1": noHost,
		"https://:8080/v1": noHost, "/": noHost, "api.example.com/v1": noHost,
	}
	env := sweepHermetic(t)
	env.rec.refuseUnaddressable = true
	t.Setenv("MINIMAX_API_KEY", "")
	secret := confSecret()
	op, _ := json.Marshal(map[string]interface{}{"taskId": "t1", "task_id": "t1", "TaskID": "t1"})
	ctx := context.Background()
	for _, u := range hostileBaseURLs {
		message, ok := messages[u]
		if !ok {
			t.Fatalf("missing expected MiniMax validation message for %q", u)
		}
		for _, field := range []string{"videoBaseURL", "imageBaseURL"} {
			cfg := minimax.Config{APIKey: secret}
			if field == "videoBaseURL" {
				cfg.VideoBaseURL = u
			} else {
				cfg.ImageBaseURL = u
			}
			env.rec.reset()
			p := minimax.New(cfg)
			calls := map[string]func() error{}
			if field == "videoBaseURL" {
				vmi, _ := p.VideoModel("MiniMax-Hailuo-2.3")
				vm := vmi.(*minimax.VideoModel)
				calls["video.start"] = func() error {
					_, err := vm.DoStart(ctx, &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: provider.VideoModelV3CallOptions{Prompt: "a cat", PromptSet: true}})
					return err
				}
				calls["video.status"] = func() error {
					_, err := vm.DoStatus(ctx, &provider.VideoModelV3StatusOptions{Operation: op})
					return err
				}
				calls["video.generate"] = func() error {
					_, err := vm.DoGenerate(ctx, &provider.VideoModelV3CallOptions{Prompt: "a cat", PromptSet: true})
					return err
				}
			} else {
				im, _ := p.ImageModel("image-01")
				calls["image.generate"] = func() error {
					_, err := im.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "a cat"})
					return err
				}
			}
			for name, call := range calls {
				err := call()
				var argumentError *providererrors.InvalidArgumentError
				if !errors.As(err, &argumentError) || argumentError.Field != field || argumentError.Message != message {
					t.Errorf("%s %q: err = %v, want an InvalidArgumentError on %s with message %q", name, u, err, field, message)
				}
				if err != nil && strings.Contains(err.Error(), secret) {
					t.Errorf("%s %q: the error carries the key", name, u)
				}
			}
			if n := env.rec.count(); n != 0 {
				t.Errorf("%s %q: %d request(s) were sent (to %v)", field, u, n, env.rec.snapshot())
			}
		}
	}
}

// Every provider with more than one endpoint field: each field, set to each
// hostile value while the others are valid, must never lead to a request to a
// host other than the valid one (no default host, no first-segment host), and the
// fields reached by this harness must fail with an InvalidArgumentError naming
// the field for every hostile input.
func TestEveryEndpointFieldRefusesAHostileValueNeverADefault(t *testing.T) {
	env := sweepHermetic(t)
	env.rec.refuseUnaddressable = true
	const good = "https://api.sweep.test/v1"
	noModelCoverage := map[string]bool{
		"assemblyai.StreamingBaseURL":  false,
		"azure.MaiBaseURL":             false,
		"azure.SpeechBaseURL":          false,
		"googlevertex.BaseURL":         false,
		"googlevertex.CloudTTSBaseURL": false,
		"tencent.VodBaseURL":           false,
	}
	var covered, rows int
	for _, dir := range sortedCtorDirs() {
		fields := endpointFields(confProviderCtors[dir])
		if len(fields) < 2 {
			continue
		}
		env.setEnv(t, dir, true)
		for _, field := range fields {
			row := dir + "." + field
			_, noCoverage := noModelCoverage[row]
			wantField := lowerFirst(field)
			for _, u := range hostileBaseURLs {
				rows++
				env.rec.reset()
				typedFailure := false
				p, err := confBuildWith(dir, good, nil, func(cfg reflect.Value) {
					if f := cfg.FieldByName(field); f.IsValid() && f.CanSet() && f.Kind() == reflect.String {
						f.SetString(u)
					}
				})
				if err != nil {
					if strings.HasPrefix(err.Error(), "constructor panic") {
						t.Errorf("%s.%s %q: the constructor panicked: %v", dir, field, u, err)
					}
					typedFailure = argErrorOn(err, wantField)
					if !typedFailure {
						t.Errorf("%s %q: constructor error = %v, want an InvalidArgumentError on %s", row, u, err, wantField)
					}
				} else {
					for _, kind := range confKinds {
						m := confModel(p, dir, kind)
						if m == nil {
							continue
						}
						pnc, err := hostileCall(m)
						if pnc != "" {
							t.Errorf("%s %q %s: panic: %s", row, u, kind, pnc)
						}
						typedFailure = typedFailure || argErrorOn(err, wantField)
					}
				}
				if noCoverage {
					noModelCoverage[row] = true
					if typedFailure {
						t.Errorf("%s %q: typed validation is exercised, update the coverage list", row, u)
					}
				} else if typedFailure {
					covered++
				} else {
					t.Errorf("%s %q: no InvalidArgumentError on %s", row, u, wantField)
				}
				for _, q := range env.rec.snapshot() {
					if q.host != "api.sweep.test" {
						t.Errorf("%s.%s %q: a request went to %q (%s)", dir, field, u, q.host, q.line)
					}
				}
			}
		}
	}
	var noDefaultHostOnly []string
	for row, visited := range noModelCoverage {
		if !visited {
			t.Errorf("unknown endpoint coverage row %s", row)
		}
		noDefaultHostOnly = append(noDefaultHostOnly, row)
	}
	sort.Strings(noDefaultHostOnly)
	if covered == 0 {
		t.Error("no endpoint configuration produced a typed error")
	}
	t.Logf("typed validation observed in %d of %d endpoint configurations; only the host check ran for %s", covered, rows, strings.Join(noDefaultHostOnly, ", "))
}

func lowerFirst(s string) string { return strings.ToLower(s[:1]) + s[1:] }

func sortedCtorDirs() []string {
	var out []string
	for d := range confProviderCtors {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// endpointFields lists the string fields of a constructor's config that hold an
// endpoint (BaseURL, VideoBaseURL, ModelURL, ...).
func endpointFields(ctor interface{}) []string {
	t := reflect.TypeOf(ctor).In(0)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	var out []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Type.Kind() == reflect.String && (strings.HasSuffix(f.Name, "BaseURL") || f.Name == "ModelURL") {
			out = append(out, f.Name)
		}
	}
	return out
}

// The tools and the token function with their own endpoint fields.
func TestYouComAndGatewayEndpointFieldsRefuseAHostileValue(t *testing.T) {
	env := sweepHermetic(t)
	env.rec.refuseUnaddressable = true
	ctx := context.Background()
	for _, u := range hostileBaseURLs {
		for _, field := range []string{"searchURL", "researchURL", "contentsURL", "baseURL"} {
			cfg := youcom.YouToolsConfig{APIKey: confSecret()}
			switch field {
			case "searchURL":
				cfg.SearchURL = u
			case "researchURL":
				cfg.ResearchURL = u
			case "contentsURL":
				cfg.ContentsURL = u
			default:
				cfg.BaseURL = u
			}
			tools := map[string]types.Tool{"searchURL": youcom.YouSearch(cfg), "researchURL": youcom.YouResearch(cfg), "contentsURL": youcom.YouContents(cfg)}
			inputs := map[string]map[string]interface{}{
				"searchURL": {"query": "q"}, "researchURL": {"input": "q"}, "contentsURL": {"urls": []interface{}{"https://example.com"}},
			}
			for kind, tool := range tools {
				if field != "baseURL" && field != kind {
					continue
				}
				env.rec.reset()
				_, err := tool.Execute(ctx, inputs[kind], types.ToolExecutionOptions{})
				want := field
				if field == "baseURL" {
					want = "baseURL"
				}
				if !argErrorOn(err, want) {
					t.Errorf("you.%s %s=%q: err = %v, want an InvalidArgumentError on %s", kind, field, u, err, want)
				}
				if n := env.rec.count(); n != 0 {
					t.Errorf("you.%s %s=%q: %d request(s) were sent", kind, field, u, n)
				}
			}
		}
		env.rec.reset()
		tok := gateway.VercelOIDCTokenFunc(gateway.VercelOIDCTokenOptions{ProjectID: "p", TeamID: "t", AccessToken: func(context.Context) (string, error) { return confSecret(), nil }, APIBaseURL: u})
		if _, err := tok(ctx); !argErrorOn(err, "apiBaseURL") {
			t.Errorf("oidc apiBaseURL=%q: err = %v, want an InvalidArgumentError on apiBaseURL", u, err)
		}
		if n := env.rec.count(); n != 0 {
			t.Errorf("oidc apiBaseURL=%q: %d request(s) were sent", u, n)
		}
	}
}

// A realtime / websocket URL can only be built from an http, https, ws or wss
// base with a host; any other accepted base URL (a custom-transport scheme) gives
// an InvalidArgumentError: no URL, no headers (the OpenAI builders used to return
// "wss:///v1/realtime?..." with the key in the headers).
func TestSchemeRealtimeBuildersRefuseABaseWithoutAWebsocketScheme(t *testing.T) {
	env := sweepHermetic(t)
	env.rec.refuseUnaddressable = true
	vals := []string{"unix:///run/api.sock", "unix:/x", "unix://", "x:", "x://", "x:/", "file:///etc/passwd", "file://", "data:text/plain,x", "javascript:alert(1)", "custom://tunnel/v1", "ftp://h/v1", "mailto:a@b", "x:///", "unix:///"}
	ctx := context.Background()
	built := 0
	for _, marker := range []bool{false, true} {
		for _, v := range vals {
			p := openai.New(openai.Config{APIKey: confSecret(), BaseURL: v, NoAPIKey: marker})
			for _, api := range []string{"realtime", "live"} {
				api := api
				m, err := p.RealtimeModel("gpt-realtime", openai.OpenAIRealtimeModelOptions{API: &api})
				if err != nil {
					continue
				}
				if c, ok := m.(provider.RealtimeServerConnectionProvider); ok {
					r, err := c.GetServerConnection(ctx, provider.RealtimeServerConnectionOptions{})
					built++
					if !argErrorOn(err, "baseURL") || r.URL != "" || len(r.Headers) != 0 {
						t.Errorf("marker=%v %q %s.conn: url=%q headers=%d err=%v, want an InvalidArgumentError and nothing else", marker, v, api, r.URL, len(r.Headers), err)
					}
				}
				if c, ok := m.(provider.RealtimeClientSecretCreator); ok {
					env.rec.reset()
					r, err := c.DoCreateClientSecret(ctx, provider.ClientSecretOptions{})
					built++
					if !argErrorOn(err, "baseURL") || r.URL != "" || r.Token != "" {
						t.Errorf("marker=%v %q %s.secret: url=%q err=%v, want an InvalidArgumentError and nothing else", marker, v, api, r.URL, err)
					}
					if n := env.rec.count(); n != 0 {
						t.Errorf("marker=%v %q %s.secret: %d request(s) were sent", marker, v, api, n)
					}
				}
			}
		}
	}
	if built < 20 {
		t.Errorf("vacuous: %d builders exercised", built)
	}
}

// openresponses.New never panics: a missing base URL and an invalid extension
// list fail every request with an InvalidArgumentError naming the field, before
// anything is sent.
func TestOpenResponsesConfigurationErrorsFailEveryRequest(t *testing.T) {
	env := sweepHermetic(t)
	env.rec.refuseUnaddressable = true
	for name, c := range map[string]struct {
		cfg   openresponses.Config
		field string
		text  string
	}{
		"no base URL":    {openresponses.Config{APIKey: confSecret()}, "baseURL", "openresponses: baseURL is required"},
		"bad extensions": {openresponses.Config{APIKey: confSecret(), BaseURL: "https://api.sweep.test/v1", Extensions: []openresponses.Extension{{ID: "nodot"}}}, "extensions", "openresponses: Open Responses extension ID nodot must use <implementor>.<extension> format."},
	} {
		env.rec.reset()
		m, err := openresponses.New(c.cfg).LanguageModel("m")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		ctx := context.Background()
		opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}
		_, generateErr := m.DoGenerate(ctx, opts)
		stream, streamErr := m.DoStream(ctx, opts)
		if stream != nil {
			_ = stream.Close()
			t.Errorf("%s: DoStream returned a stream", name)
		}
		for method, err := range map[string]error{"DoGenerate": generateErr, "DoStream": streamErr} {
			var iae *providererrors.InvalidArgumentError
			if !errors.As(err, &iae) || iae.Field != c.field || iae.Message != c.text {
				t.Errorf("%s %s: err = %v, want an InvalidArgumentError on %s with message %q", name, method, err, c.field, c.text)
			}
		}
		if n := env.rec.count(); n != 0 {
			t.Errorf("%s: %d request(s) were sent", name, n)
		}
	}
}
