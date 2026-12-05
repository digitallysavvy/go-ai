package providers_test

// Round 116, sweep-dropped2: the cell harness of the generated table.
//
// Part 1 left cells that never got as far as a request (a model id the
// provider rejects, an input the harness did not build, a host the provider
// fixes in code). This file gives each such cell what it needs, keyed by
// "provider/kind", so that every provider directory x model kind it
// implements has a live cell, and a lint (TestR116sweep2EveryModelHasALiveCell)
// fails a provider whose model constructor has no cell.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/google"
	"github.com/digitallysavvy/go-ai/pkg/providers/googlevertex"
	"github.com/digitallysavvy/go-ai/pkg/providers/mistral"

	httpint "github.com/digitallysavvy/go-ai/pkg/internal/http"
)

// r116cellSpec is what a cell needs beyond the defaults of the conformance
// matrix.
type r116cellSpec struct {
	model   string                 // model id (the default "m" is rejected by some providers)
	extraPO map[string]interface{} // merged into providerOptions[<provider dir>]
	image   func(o *provider.ImageGenerateOptions)
	video   func(o *provider.VideoModelV3CallOptions)
	skip    map[string]string                               // methods with no cell: reason
	build   func(baseURL string) (provider.Provider, error) // a provider built another way for this kind (a credential mode the conformance key cannot reach)
	hosts   []string                                        // hosts the provider fixes in code: redirected to the fake server for the rig's life
}

// r116cellSpecs: key "<provider dir>/<kind>".
var r116cellSpecs = map[string]r116cellSpec{
	"fal/speech":             {model: "fal-ai/minimax/speech-02-hd", hosts: []string{"fal.run"}},
	"fal/transcription":      {model: "wizper", hosts: []string{"queue.fal.run"}},
	"fal/video":              {model: "luma-dream-machine", hosts: []string{"queue.fal.run"}},
	"cartesia/transcription": {model: "ink-whisper"},
	"tencent/video":          {model: "kling-video-v3"},
	"baseten/embedding": {build: func(base string) (provider.Provider, error) {
		// embeddings need a deployment URL (/sync or /sync/v1)
		return confBuild("baseten", base+"/sync/v1", nil)
	}},
	"googlevertex/transcription": {model: "gemini-2.5-flash", build: func(base string) (provider.Provider, error) {
		// express mode (the conformance key) has no transcription model
		return googlevertex.New(googlevertex.Config{AccessToken: confSecret(), Project: "conf-project", Location: "us-central1", BaseURL: base, HTTPClient: &http.Client{Transport: r116allTo(base)}})
	}},
	"gateway/realtime:ExperimentalLive": {skip: map[string]string{
		"event": "the Live model rejects session-update (the only event with caller maps); its secret and session cells are live", "eventIntent": "same"}},
	"cartesia/realtime": {skip: map[string]string{
		"session": "Ink has no session frame (BuildSessionConfig returns nil)", "sessionIntent": "same", "event": "session-update is ignored and the one frame built from caller data is binary audio; the secret cell (HTTP) is live",
		"eventIntent": "same"}},
	"google/image":       {model: "gemini-2.5-flash-image"},
	"googlevertex/image": {model: "gemini-2.5-flash-image"},
	"klingai/video":      {model: "kling-v2.6-t2v"},
	"bytedance/video":    {extraPO: map[string]interface{}{"pollIntervalMs": 1, "pollTimeoutMs": 3000}},
	"topaz/image": {image: func(o *provider.ImageGenerateOptions) {
		o.Files = []provider.ImageFile{{Type: "file", Data: []byte("\x89PNG\r\n\x1a\n"), MediaType: "image/png"}}
	}},
	"topaz/video": {video: func(o *provider.VideoModelV3CallOptions) {
		o.Resolution = "1280x720"
		o.InputReferences = []provider.VideoModelV3File{{Type: "file", Data: []byte("\x00\x00\x00\x18ftypmp42"), MediaType: "video/mp4"}}
	}},
}

// r116replies: per provider, an answer for requests the union JSON of the
// conformance server does not suit (nil: the union JSON).
var r116replies = map[string]func(r *http.Request, body []byte) (status int, ctype, resp string, ok bool){
	// two-step transcription flows: the options travel with the second
	// request, which the union JSON of the conformance server never reaches
	"assemblyai": func(r *http.Request, _ []byte) (int, string, string, bool) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/upload"):
			return 200, "application/json", `{"upload_url":"https://example.invalid/a.wav"}`, true
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/transcript"):
			return 200, "application/json", `{"id":"t1","status":"queued"}`, true
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/transcript/"):
			return 200, "application/json", `{"id":"t1","status":"completed","text":"hi","words":[],"utterances":[]}`, true
		}
		return 0, "", "", false
	},
	"gladia": func(r *http.Request, _ []byte) (int, string, string, bool) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/upload"):
			return 200, "application/json", `{"audio_url":"https://example.invalid/a.wav"}`, true
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/pre-recorded"):
			return 200, "application/json", `{"id":"j1","result_url":"http://` + r.Host + `/v2/pre-recorded/j1"}`, true
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/pre-recorded/"):
			return 200, "application/json", `{"status":"done","result":{"transcription":{"full_transcript":"hi","utterances":[],"languages":["en"]}}}`, true
		}
		return 0, "", "", false
	},
}

func r116hostsOf(dir string) []string {
	var out []string
	seen := map[string]bool{}
	for k, sp := range r116cellSpecs {
		if strings.HasPrefix(k, dir+"/") {
			for _, h := range sp.hosts {
				if !seen[h] {
					seen[h] = true
					out = append(out, h)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// r116rewriter sends the requests for the hosts of r116hostMap to the fake
// server of the rig that asked for them.
type r116rewriter struct {
	inner http.RoundTripper
}

var (
	r116hostMu    sync.Mutex
	r116hostMap   = map[string]*url.URL{}
	r116hostCount int
	r116hostOld   http.RoundTripper
)

func (t *r116rewriter) RoundTrip(req *http.Request) (*http.Response, error) {
	r116hostMu.Lock()
	target := r116hostMap[req.URL.Hostname()]
	r116hostMu.Unlock()
	if target != nil {
		r2 := req.Clone(req.Context())
		r2.URL.Scheme, r2.URL.Host, r2.Host = target.Scheme, target.Host, target.Host
		return t.inner.RoundTrip(r2)
	}
	return t.inner.RoundTrip(req)
}

// r116redirectHosts sends requests for the named hosts to target until the
// returned function has been called. It swaps the transport of the SDK's shared
// default HTTP client (once, however many rigs ask), so it must not run beside
// a test that makes requests of its own: the tables of these files run one
// after another.
func r116redirectHosts(hosts []string, target string) (restore func()) {
	u, _ := url.Parse(target)
	r116hostMu.Lock()
	defer r116hostMu.Unlock()
	if r116hostCount == 0 {
		r116hostOld = httpint.DefaultHTTPClient.Transport
		httpint.DefaultHTTPClient.Transport = &r116rewriter{inner: r116hostOld}
	}
	r116hostCount++
	for _, h := range hosts {
		r116hostMap[h] = u
	}
	return func() {
		r116hostMu.Lock()
		defer r116hostMu.Unlock()
		for _, h := range hosts {
			if r116hostMap[h] == u {
				delete(r116hostMap, h)
			}
		}
		r116hostCount--
		if r116hostCount == 0 {
			httpint.DefaultHTTPClient.Transport = r116hostOld
		}
	}
}

// r116allTo is a transport that sends every request to target (a provider
// whose hosts are fixed in code and that takes its own HTTP client).
type r116allToT struct{ target *url.URL }

func (t r116allToT) RoundTrip(req *http.Request) (*http.Response, error) {
	r2 := req.Clone(req.Context())
	r2.URL.Scheme, r2.URL.Host, r2.Host = t.target.Scheme, t.target.Host, t.target.Host
	return http.DefaultTransport.RoundTrip(r2)
}

func r116allTo(target string) http.RoundTripper {
	u, _ := url.Parse(target)
	return r116allToT{u}
}

// r116newFront is a server in front of the conformance server: a request the
// reply function answers is recorded on srv and answered here; any other goes
// to srv's own handler.
func r116newFront(srv *confServer, reply func(r *http.Request, body []byte) (int, string, string, bool)) *httptestServer {
	return newR116Front(srv, reply)
}

// r116providerFor is the provider of a cell: the rig's, or the one the cell
// spec builds (cached on the rig).
func (r *r116rig) providerFor(kind string) provider.Provider {
	sp, ok := r116cellSpecs[r.dir+"/"+kind]
	if !ok || sp.build == nil {
		return r.p
	}
	if r.alt == nil {
		r.alt = map[string]provider.Provider{}
	}
	if p, ok := r.alt[kind]; ok {
		return p
	}
	p, err := sp.build(r.url)
	if err != nil {
		p = nil
	}
	r.alt[kind] = p
	return p
}

// r116forceModelID, when set, is the model id every r116model call uses (a
// schema that belongs to another model of the same kind: Vertex chirp vs Gemini
// transcription). The tables run one after another, never in parallel.
var r116forceModelID string

// r116model is confModel with the model id of the cell spec. A kind of the
// form "language:CompletionModel" names a constructor of the provider that is
// not one of the standard kinds (openai CompletionModel, ResponsesModel,
// EvaluationModel, ...).
func r116model(p provider.Provider, dir, kind string) (m interface{}) {
	id := "m"
	if sp, ok := r116cellSpecs[dir+"/"+kind]; ok && sp.model != "" {
		id = sp.model
	}
	if r116forceModelID != "" {
		id = r116forceModelID
	}
	switch kind {
	case "files", "skills", "batch", "realtime", "mistralsessions":
		return r116accessor(p, dir, kind, id)
	}
	if i := strings.Index(kind, ":"); i >= 0 {
		defer func() {
			if r := recover(); r != nil {
				m = nil
			}
		}()
		mt := reflect.ValueOf(p).MethodByName(kind[i+1:])
		if !mt.IsValid() || mt.Type().NumIn() != 1 || mt.Type().NumOut() < 1 {
			return nil
		}
		out := mt.Call([]reflect.Value{reflect.ValueOf(id)})
		if len(out) == 2 && !out[1].IsNil() {
			return nil
		}
		if confIsNil(out[0].Interface()) {
			return nil
		}
		return out[0].Interface()
	}
	if id != "m" {
		if confModelIDs[dir] == nil {
			confModelIDs[dir] = map[string]string{}
		}
		prev, had := confModelIDs[dir][kind]
		confModelIDs[dir][kind] = id
		defer func() {
			if had {
				confModelIDs[dir][kind] = prev
			} else {
				delete(confModelIDs[dir], kind)
			}
		}()
	}
	return confModel(p, dir, kind)
}

// r116accessor returns the non-model request builder of a provider: its file
// upload API, skill upload API, batch API or realtime model (nil when the
// provider has none).
func r116accessor(p provider.Provider, dir, kind, id string) (m interface{}) {
	defer func() {
		if r := recover(); r != nil {
			m = nil
		}
	}()
	rv := reflect.ValueOf(p)
	name := map[string]string{"files": "Files", "skills": "Skills", "batch": "ExperimentalBatch", "realtime": "ExperimentalRealtimeModel", "mistralsessions": "ExperimentalRealtime"}[kind]
	mt := rv.MethodByName(name)
	if !mt.IsValid() {
		return nil
	}
	var out []reflect.Value
	if kind == "realtime" {
		out = mt.Call([]reflect.Value{reflect.ValueOf(id)})
	} else if mt.Type().NumIn() == 0 {
		out = mt.Call(nil)
	} else {
		return nil
	}
	if len(out) == 0 {
		return nil
	}
	if len(out) == 2 && !out[1].IsNil() {
		return nil
	}
	if confIsNil(out[0].Interface()) {
		return nil
	}
	return out[0].Interface()
}

// r116stdConstructors are the constructors the conformance kinds call.
var r116stdConstructors = map[string]bool{"LanguageModel": true, "EmbeddingModel": true, "ImageModel": true, "SpeechModel": true, "TranscriptionModel": true, "RerankingModel": true, "VideoModel": true, "DecisionModel": true}

// r116isModelConstructor: a method (id string, options...) returning a model
// (a value whose type has a ModelID method), alone or with an error, whatever
// it is called (LanguageModel, CompletionModel, Interactions, ...).
func r116isModelConstructor(mt reflect.Type) bool {
	if mt.NumIn() < 2 || mt.In(1).Kind() != reflect.String || mt.NumOut() < 1 || mt.NumOut() > 2 {
		return false
	}
	if mt.NumOut() == 2 && !mt.Out(1).Implements(reflect.TypeOf((*error)(nil)).Elem()) {
		return false
	}
	_, ok := mt.Out(0).MethodByName("ModelID")
	return ok
}

// r116extraConstructors returns the other constructors of a provider that
// return a model whose concrete type none of the standard constructors
// returns: name -> concrete type. Aliases (TextEmbeddingModel, ChatModel of a
// provider whose LanguageModel is the same type) are not listed.
func r116extraConstructors(p provider.Provider, dir string) map[string]string {
	std := map[string]bool{}
	for _, k := range append(append([]string{}, confKinds...), "files", "skills", "batch", "realtime", "mistralsessions") {
		if m := r116model(p, dir, k); m != nil {
			std[fmt.Sprintf("%T", m)] = true
		}
	}
	rv := reflect.ValueOf(p)
	ty := rv.Type()
	extra := map[string]string{}
	seen := map[string]string{}
	for i := 0; i < ty.NumMethod(); i++ {
		n := ty.Method(i).Name
		mt := ty.Method(i).Type
		if r116stdConstructors[n] || !r116isModelConstructor(mt) {
			continue
		}
		m := r116model(p, dir, ":"+n)
		if m == nil {
			continue
		}
		t := fmt.Sprintf("%T", m)
		if std[t] {
			continue
		}
		if prev, dup := seen[t]; dup && prev < n {
			continue // two constructors, one type: the first (sorted) name stands for both
		}
		seen[t] = n
	}
	for t, n := range seen {
		extra[n] = t
	}
	return extra
}

// r116cells lists the (kind, method) cells of a provider: the conformance
// cells, the start entry of video models that have one (DoStart is what core
// drives, DoGenerate is the synchronous twin) and one cell set for every
// other model constructor whose type no standard constructor returns.
func r116cells(dir string) ([]confCell, error) {
	cells, err := confCells(dir)
	if err != nil {
		return nil, err
	}
	// kinds a provider built another way constructs (a credential mode the
	// conformance key cannot reach)
	for key, sp := range r116cellSpecs {
		if sp.build == nil || !strings.HasPrefix(key, dir+"/") {
			continue
		}
		kind := strings.TrimPrefix(key, dir+"/")
		if alt, err := sp.build("http://127.0.0.1:1"); err == nil && r116model(alt, dir, kind) != nil {
			have := false
			for _, c := range cells {
				have = have || c.Kind == kind
			}
			if !have {
				for _, m := range confMethods(kind) {
					cells = append(cells, confCell{Kind: kind, Method: m})
				}
			}
		}
	}
	p, err := confBuild(dir, "http://127.0.0.1:1", nil)
	if err != nil {
		return nil, err
	}
	if m := r116model(p, dir, "video"); m != nil {
		if _, ok := m.(provider.VideoModelStarter); ok {
			cells = append(cells, confCell{Kind: "video", Method: "start"})
		}
	}
	if m := r116model(p, dir, "decision"); m != nil {
		if _, ok := m.(interface {
			DoEvaluate(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error)
		}); ok {
			cells = append(cells, confCell{Kind: "decision", Method: "evaluate"})
		}
	}
	if m := r116model(p, dir, "transcription"); m != nil {
		if _, ok := m.(provider.TranscriptionURLModel); ok {
			cells = append(cells, confCell{Kind: "transcription", Method: "url"})
		}
	}
	if m := r116model(p, dir, "embedding"); m != nil {
		if _, ok := m.(interface {
			DoEmbedParts(context.Context, string, []google.EmbeddingPart) (*types.EmbeddingResult, error)
		}); ok {
			cells = append(cells, confCell{Kind: "embedding", Method: "parts"})
		}
	}
	for _, k := range []struct {
		kind    string
		methods []string
	}{
		{"files", []string{"upload", "metadata", "delete"}}, {"skills", []string{"upload"}}, {"mistralsessions", []string{"create", "close"}}, {"batch", []string{"start", "cancel", "status", "results", "list"}},
		{"realtime", []string{"secret", "session", "event", "sessionIntent", "eventIntent"}},
	} {
		if m := r116model(p, dir, k.kind); m != nil {
			for _, me := range k.methods {
				if me == "secret" {
					if _, ok := m.(provider.RealtimeClientSecretCreator); !ok {
						continue
					}
				}
				if k.kind == "files" {
					ok := true
					switch me {
					case "metadata":
						_, ok = m.(interface {
							GetFileMetadata(context.Context, provider.FileMetadataOptions) (*provider.FileMetadataResult, error)
						})
					case "delete":
						_, ok = m.(interface {
							DeleteFile(context.Context, provider.DeleteFileOptions) (*provider.DeleteFileResult, error)
						})
					}
					if !ok {
						continue
					}
				}
				if k.kind == "batch" {
					ok := true
					switch me {
					case "cancel":
						_, ok = m.(provider.BatchV4Canceller)
					case "list":
						_, ok = m.(provider.BatchV4Lister)
					}
					if !ok {
						continue
					}
				}
				if strings.HasSuffix(me, "Intent") {
					if _, ok := m.(provider.RealtimeIntentCodec); !ok {
						continue
					}
				}
				if _, skipped := r116cellSpecs[dir+"/"+k.kind].skip[me]; skipped {
					continue
				}
				cells = append(cells, confCell{Kind: k.kind, Method: me})
			}
		}
	}
	extras := r116extraConstructors(p, dir)
	var names []string
	for n := range extras {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		m := r116model(p, dir, ":"+n)
		switch m.(type) {
		case provider.LanguageModel:
			cells = append(cells, confCell{Kind: "language:" + n, Method: "generate"}, confCell{Kind: "language:" + n, Method: "stream"})
		case provider.EmbeddingModel:
			cells = append(cells, confCell{Kind: "embedding:" + n, Method: "embed"}, confCell{Kind: "embedding:" + n, Method: "embedMany"})
		case provider.DecisionModel:
			cells = append(cells, confCell{Kind: "decision:" + n, Method: "generate"})
		case provider.ExtractionModel:
			cells = append(cells, confCell{Kind: "extraction:" + n, Method: "generate"})
		case provider.Experimental_RealtimeModelV4:
			for _, me := range []string{"secret", "session", "event", "sessionIntent", "eventIntent"} {
				if me == "secret" {
					if _, ok := m.(provider.RealtimeClientSecretCreator); !ok {
						continue
					}
				}
				if strings.HasSuffix(me, "Intent") {
					if _, ok := m.(provider.RealtimeIntentCodec); !ok {
						continue
					}
				}
				if _, skipped := r116cellSpecs[dir+"/realtime:"+n].skip[me]; skipped {
					continue
				}
				cells = append(cells, confCell{Kind: "realtime:" + n, Method: me})
			}
		default:
			// streaming constructors (SpeechTranslation): the WebSocket table
		}
	}
	return cells, nil
}

// r116mergePO adds the extra options of the cell to providerOptions[dir].
func r116mergePO(dir, kind string, po map[string]interface{}) map[string]interface{} {
	sp, ok := r116cellSpecs[dir+"/"+kind]
	if !ok || len(sp.extraPO) == 0 {
		return po
	}
	out := map[string]interface{}{}
	for k, v := range po {
		out[k] = v
	}
	fam, _ := out[dir].(map[string]interface{})
	nf := map[string]interface{}{}
	for k, v := range sp.extraPO {
		nf[k] = v
	}
	for k, v := range fam {
		nf[k] = v
	}
	if _, isMap := out[dir]; !isMap && out[dir] != nil {
		return out // the wrong-typed family value stays as the table put it
	}
	out[dir] = nf
	return out
}

func r116firstFieldType(m provider.ExtractionModel) string {
	if t := m.SupportedFieldTypes(); len(t) > 0 {
		return t[0]
	}
	return provider.ExtractionFieldText
}

// r116fileRef names a file under every family a Files API reads.
func r116fileRef(dir string) types.ProviderReference {
	return types.ProviderReference{dir: "file-1", "openai": "file-1", "anthropic": "file-1", "google": "files/file-1", "xai": "file-1", "deepseek": "file-1"}
}

func r116strp(s string) *string { return &s }

// r116wireBox carries the wire form of an entry that builds a frame instead of
// sending a request (the rig reads it after the call).
type r116wireOut struct{ text string }

func (w *r116wireOut) String() string { return "WIRE " + w.text }

// r116wire is the result of a pure builder: the JSON a caller would put on the
// wire. A value that does not marshal is an error (the WebSocket write fails).
func r116wire(v interface{}, err error) (res interface{}, rerr error) {
	defer func() {
		if r := recover(); r != nil {
			res, rerr = nil, fmt.Errorf("encoder panic: %v", r)
		}
	}()
	if err != nil {
		return nil, err
	}
	var b []byte
	switch x := v.(type) {
	case json.RawMessage:
		b = x
	default:
		var merr error
		b, merr = json.Marshal(v)
		if merr != nil {
			return nil, merr
		}
	}
	return &r116wireOut{text: string(b)}, nil
}

// r116callModel is confCallModel for the kinds that need an input the
// conformance matrix does not build, and for the start entry of video models.
func r116callModel(ctx context.Context, dir string, m interface{}, cell confCell, c r111prov2Call) (interface{}, error) {
	po := r116mergePO(dir, cell.Kind, c.po)
	sp := r116cellSpecs[dir+"/"+cell.Kind]
	switch mm := m.(type) {
	case provider.ImageModel:
		o := &provider.ImageGenerateOptions{Prompt: "a cat", ProviderOptions: po}
		if sp.image != nil {
			sp.image(o)
		}
		return mm.DoGenerate(ctx, o)
	case provider.TranscriptionModel:
		if cell.Method == "url" {
			return mm.(provider.TranscriptionURLModel).DoTranscribeFromURL(ctx, &provider.TranscriptionURLOptions{AudioURL: "https://example.com/a.wav", ProviderOptions: po})
		}
	case provider.EmbeddingModel:
		if cell.Method == "parts" {
			return mm.(interface {
				DoEmbedParts(context.Context, string, []google.EmbeddingPart) (*types.EmbeddingResult, error)
			}).DoEmbedParts(ctx, "hello", []google.EmbeddingPart{google.TextEmbeddingPart{Text: "x"}})
		}
	case provider.DecisionModel:
		if cell.Method == "evaluate" {
			o := provider.DecisionCallOptions{State: map[string]interface{}{"a": 1},
				Questions:     map[string]provider.DecisionQuestion{"q": {Type: "boolean", Instructions: "is it?", Criteria: map[string]interface{}{"true": "yes", "false": "no"}}},
				QuestionOrder: []string{"q"}, ProviderOptions: po}
			return mm.(interface {
				DoEvaluate(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error)
			}).DoEvaluate(ctx, o)
		}
	case *mistral.RealtimeSessions:
		if cell.Method == "close" {
			return nil, mm.CloseSession(ctx, "s1")
		}
		cfg := provider.RealtimeSessionConfig{Instructions: r116strp("be brief"), ProviderOptions: po}
		return mm.CreateSession(ctx, mistral.RealtimeCreateSessionOptions{Model: "voxtral-mini-latest", SessionConfig: &cfg})
	case provider.FilesAPI:
		switch cell.Method {
		case "metadata":
			return mm.(interface {
				GetFileMetadata(context.Context, provider.FileMetadataOptions) (*provider.FileMetadataResult, error)
			}).GetFileMetadata(ctx, provider.FileMetadataOptions{File: r116fileRef(dir), ProviderOptions: po})
		case "delete":
			return mm.(interface {
				DeleteFile(context.Context, provider.DeleteFileOptions) (*provider.DeleteFileResult, error)
			}).DeleteFile(ctx, provider.DeleteFileOptions{File: r116fileRef(dir), ProviderOptions: po})
		}
		return mm.UploadFile(ctx, types.UploadFileOptions{Data: types.FileData{Type: types.FileDataTypeData, Data: []byte("\x89PNG\r\n\x1a\n")}, MediaType: "image/png", Filename: "a.png", ProviderOptions: po})
	case provider.SkillsAPI:
		return mm.UploadSkill(ctx, types.UploadSkillOptions{Files: []types.UploadSkillFile{{Path: "skill/SKILL.md", Data: types.FileData{Type: types.FileDataTypeData, Data: []byte("---\nname: s\n---\n")}}}, DisplayTitle: "t", ProviderOptions: po})
	case provider.BatchV4:
		g := provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}, ProviderOptions: po, Tools: c.tools}
		if c.messages != nil {
			g.Prompt = types.Prompt{Messages: c.messages}
		}
		id := "m"
		if sp.model != "" {
			id = sp.model
		}
		switch cell.Method {
		case "cancel":
			return mm.(provider.BatchV4Canceller).DoCancelBatch(ctx, provider.BatchV4OperationOptions{BatchID: "b1", ProviderOptions: po})
		case "status":
			return mm.DoGetBatchStatus(ctx, provider.BatchV4OperationOptions{BatchID: "b1", ProviderOptions: po})
		case "results":
			st, err := mm.DoGetBatchResults(ctx, provider.BatchV4OperationOptions{BatchID: "b1", ProviderOptions: po})
			if err != nil {
				return nil, err
			}
			for i := 0; i < 50; i++ {
				if it, nerr := st.Next(); nerr != nil || it == nil {
					break
				}
			}
			return nil, st.Err()
		case "list":
			return mm.(provider.BatchV4Lister).DoListBatches(ctx, provider.BatchV4ListOptions{ProviderOptions: po})
		}
		return mm.DoStartBatch(ctx, provider.BatchV4StartOptions{ProviderOptions: po, Requests: []provider.BatchV4Request{{Type: provider.BatchRequestTypeText, Text: &provider.TextBatchV4Request{ID: "r1", ModelID: id, Options: g}}}})
	case provider.Experimental_RealtimeModelV4:
		cfg := provider.RealtimeSessionConfig{Instructions: r116strp("be brief"), ProviderOptions: po}
		ev := provider.RealtimeClientEvent{Type: "session-update", Config: cfg, ProviderOptions: po}
		intent := provider.RealtimeSessionIntentConversation
		switch cell.Method {
		case "secret":
			return mm.(provider.RealtimeClientSecretCreator).DoCreateClientSecret(ctx, provider.ClientSecretOptions{SessionConfig: &cfg})
		case "session":
			return r116wire(mm.BuildSessionConfig(cfg), nil)
		case "event":
			raw, err := mm.SerializeClientEvent(ev)
			return r116wire(raw, err)
		case "sessionIntent":
			v, err := mm.(provider.RealtimeIntentCodec).BuildSessionConfigForIntent(cfg, intent)
			return r116wire(v, err)
		case "eventIntent":
			raw, err := mm.(provider.RealtimeIntentCodec).SerializeClientEventForIntent(ev, intent)
			return r116wire(raw, err)
		}
	case provider.ExtractionModel:
		return mm.DoExtract(ctx, provider.ExtractionCallOptions{State: map[string]interface{}{"a": 1},
			Fields:     map[string]provider.ExtractionField{"f": {Type: r116firstFieldType(mm), Instructions: "the value"}},
			FieldOrder: []string{"f"}, ProviderOptions: po})
	case provider.VideoModelV3:
		o := &provider.VideoModelV3CallOptions{Prompt: "a cat", PromptSet: true, N: 1, ProviderOptions: po}
		if sp.video != nil {
			sp.video(o)
		}
		if cell.Method == "start" {
			if st, ok := m.(provider.VideoModelStarter); ok {
				return st.DoStart(ctx, &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: *o})
			}
		}
		return mm.DoGenerate(ctx, o)
	}
	return confCallModel(ctx, m, cell, confCall{kind: cell.Kind, method: cell.Method, po: po})
}

var _ = fmt.Sprint
var _ = reflect.TypeOf
var _ types.Warning

// httptestServer is the type of the front server.
type httptestServer = httptest.Server

func newR116Front(srv *confServer, reply func(r *http.Request, body []byte) (int, string, string, bool)) *httptest.Server {
	inner := srv.Config.Handler
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if status, ctype, resp, ok := reply(r, b); ok {
			srv.mu.Lock()
			srv.reqs = append(srv.reqs, confReq{Method: r.Method, URI: r.RequestURI, Host: r.Host, Header: r.Header.Clone(), Body: b})
			srv.mu.Unlock()
			w.Header().Set("Content-Type", ctype)
			w.WriteHeader(status)
			_, _ = io.WriteString(w, resp)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(b))
		inner.ServeHTTP(w, r)
	}))
}
