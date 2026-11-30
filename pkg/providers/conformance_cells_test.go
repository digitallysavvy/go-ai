package providers_test

// W5 conformance matrix: provider construction, axes, cell generation and the
// per-cell executor. See conformance_test.go for the runner.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// confSecret is the fake API key of every cell, built from parts so that no
// source line is token-shaped.
func confSecret() string {
	return strings.Join([]string{"conf", "fake", "credential", "Q7x9Zk2"}, "-")
}

// confModelIDs holds per-provider model ids for the kinds whose constructor
// validates the id (default "m").
var confModelIDs = map[string]map[string]string{}

// confDropFields are Config fields a provider rejects when set together with
// the key (credential alternatives), per provider directory.
var confDropFields = map[string][]string{}

// confKinds lists the model kinds a Provider can expose, in cell order.
var confKinds = []string{"language", "embedding", "image", "speech", "transcription", "rerank", "video", "decision"}

// confBuild constructs provider dir with the canned server URL, the fake
// credential and the given provider-level headers, by reflection over the
// parameter of its New function.
func confBuild(dir, base string, hdr map[string]string) (p provider.Provider, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("constructor panic: %v", r)
		}
	}()
	fn := confProviderCtors[dir]
	if fn == nil {
		return nil, fmt.Errorf("no constructor in confProviderCtors for %q", dir)
	}
	ft := reflect.TypeOf(fn)
	cfg := reflect.New(ft.In(0)).Elem()
	isPtr := false
	if cfg.Kind() == reflect.Ptr {
		isPtr = true
		cfg = reflect.New(ft.In(0).Elem()).Elem()
	}
	drop := map[string]bool{}
	for _, n := range confDropFields[dir] {
		drop[n] = true
	}
	set := func(name string, v interface{}) {
		f := cfg.FieldByName(name)
		if drop[name] || !f.IsValid() || !f.CanSet() {
			return
		}
		rv := reflect.ValueOf(v)
		if rv.Type().AssignableTo(f.Type()) {
			f.Set(rv)
		}
	}
	secret := confSecret()
	for i := 0; i < cfg.NumField(); i++ {
		n := cfg.Type().Field(i).Name
		if strings.HasSuffix(n, "BaseURL") || n == "ModelURL" {
			set(n, base)
		}
	}
	for _, n := range []string{"APIKey", "AccessKey", "SecretKey", "SecretID", "AccessToken", "SecretAccessKey", "AWSSecretAccessKey", "AccessKeyID", "AWSAccessKeyID"} {
		set(n, secret)
	}
	set("WorkspaceID", "conf-workspace")
	set("Region", "us-east-1")
	set("Project", "conf-project")
	set("Location", "us-central1")
	set("ResourceName", "conf-resource")
	for i := 0; i < cfg.NumField(); i++ {
		n := cfg.Type().Field(i).Name
		ft := cfg.Field(i).Type()
		if strings.Contains(n, "Poll") && (strings.HasSuffix(n, "Millis") || strings.HasSuffix(n, "Ms")) {
			set(n, int(1))
			if cfg.Field(i).Kind() == reflect.Int64 {
				cfg.Field(i).SetInt(1)
			}
		}
		if strings.Contains(n, "Poll") && ft == reflect.TypeOf(time.Duration(0)) {
			cfg.Field(i).SetInt(int64(time.Millisecond))
		}
	}
	if hdr != nil {
		set("Headers", hdr)
	}
	var in reflect.Value
	if isPtr {
		in = cfg.Addr()
	} else {
		in = cfg
	}
	out := reflect.ValueOf(fn).Call([]reflect.Value{in})
	if len(out) == 2 && !out[1].IsNil() {
		return nil, out[1].Interface().(error)
	}
	pv, ok := out[0].Interface().(provider.Provider)
	if !ok || pv == nil {
		return nil, errors.New("constructor result is not a provider.Provider")
	}
	return pv, nil
}

func confIsNil(v interface{}) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Ptr, reflect.Map, reflect.Slice, reflect.Interface, reflect.Func, reflect.Chan:
		return rv.IsNil()
	}
	return false
}

// confModel returns the model of one kind (nil when the provider has none).
func confModel(p provider.Provider, dir, kind string) (m interface{}) {
	defer func() {
		if r := recover(); r != nil {
			m = nil
		}
	}()
	ids := []string{"m"}
	if id := confModelIDs[dir][kind]; id != "" {
		ids = []string{id}
	}
	for _, id := range ids {
		var got interface{}
		var err error
		switch kind {
		case "language":
			got, err = p.LanguageModel(id)
		case "embedding":
			got, err = p.EmbeddingModel(id)
		case "image":
			got, err = p.ImageModel(id)
		case "speech":
			got, err = p.SpeechModel(id)
		case "transcription":
			got, err = p.TranscriptionModel(id)
		case "rerank":
			got, err = p.RerankingModel(id)
		case "video", "decision":
			// not on provider.Provider: the concrete provider's factory method
			name := map[string]string{"video": "VideoModel", "decision": "DecisionModel"}[kind]
			mt := reflect.ValueOf(p).MethodByName(name)
			if !mt.IsValid() || mt.Type().NumIn() != 1 {
				return nil
			}
			out := mt.Call([]reflect.Value{reflect.ValueOf(id)})
			if len(out) == 2 && out[1].IsNil() {
				got = out[0].Interface()
			}
		}
		if err == nil && !confIsNil(got) {
			return got
		}
	}
	return nil
}

// ---- axes ----

type confClass int

const (
	clsAny     confClass = iota // no panic, no hang, universal checks only
	clsNone                     // body equals the body without the varied element
	clsEmpty                    // body equals the body of an empty schema map
	clsCyclic                   // error and zero requests
	clsErr                      // an error is required
	clsBounded                  // like any; the outcome is recorded in the report
)

// confCall is one executable call spec.
type confCall struct {
	kind, method string
	rfType       string
	hasRF        bool
	schema       interface{}
	hasTool      bool
	tool         interface{}
	po           map[string]interface{}
	callHdr      map[string]string
	cfgHdr       map[string]string
	mode         confMode
	ctxCancelled bool
	life         string // "", "closeBeforeNext", "closeMid", "doubleClose"
}

type confVariant struct {
	axis, name string
	class      confClass
	apply      func(c *confCall, dir string)
}

// P is the self-referential pointer type `type P *P`.
type confP *confP

func confPtrLoop() interface{} {
	var p confP
	p = confP(&p)
	return p
}

type confOptStruct struct {
	Foo string `json:"foo"`
}

func confSchemaKinds() []struct {
	name  string
	class confClass
	mk    func() interface{}
	both  bool // also with ResponseFormat.Type json_schema
} {
	pop := func() map[string]interface{} {
		return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "string"}}}
	}
	type k = struct {
		name  string
		class confClass
		mk    func() interface{}
		both  bool
	}
	out := []k{
		{"none", clsNone, func() interface{} { return nil }, true},
		{"typedNilMap", clsNone, func() interface{} { return map[string]interface{}(nil) }, false},
		{"emptyMap", clsEmpty, func() interface{} { return map[string]interface{}{} }, false},
		{"zeroOrdered", clsEmpty, func() interface{} { return &schema.OrderedSchema{} }, false},
		{"populatedMap", clsAny, func() interface{} { return pop() }, false},
		{"populatedJSONValidator", clsAny, func() interface{} { return schema.NewJSONSchema(pop()) }, false},
		{"populatedSimpleJSON", clsAny, func() interface{} { return schema.NewSimpleJSONSchema(pop()) }, false},
		{"ptrChainTop", clsBounded, confPtrLoop, false},
		{"ptrChainInside", clsBounded, func() interface{} {
			return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": confPtrLoop()}}
		}, false},
	}
	tn := r109provTypedNilForms()
	var names []string
	for n := range tn {
		if n == "nilMap" {
			continue
		}
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		v := tn[n]
		out = append(out, k{n, clsNone, func() interface{} { return v }, false})
	}
	for _, f := range r108provForms {
		f := f
		switch f.name {
		case "plain", "jsonValidator", "simpleJSON", "validatorInMap", "twoKeys", "slice":
			out = append(out, k{"cyclic-" + f.name, clsCyclic, f.build, f.name == "plain"})
		case "ordered":
			// schema.OrderedSchema serializes its own raw bytes (JSONSchema() is a
			// copy), so the cycle the form builds is never reached by a request:
			// no outcome is required, only no panic / hang.
			out = append(out, k{"cyclic-" + f.name, clsBounded, f.build, false})
		}
	}
	return out
}

func confHeaderForms() []struct {
	name string
	h    map[string]string
	bad  bool
} {
	return []struct {
		name string
		h    map[string]string
		bad  bool
	}{
		{"nil", nil, false},
		{"empty", map[string]string{}, false},
		{"mixedCaseDuplicates", map[string]string{"X-Conf-A": "1", "x-conf-a": "2", "X-CONF-A": "3"}, false},
		{"crlfValue", map[string]string{"X-Conf-Crlf": "v\r\nX-Injected: 1"}, true},
		{"lfOnlyValue", map[string]string{"X-Conf-Lf": "v\nX-Injected: 1"}, true},
		{"crlfName", map[string]string{"X-Conf-Bad\r\nX-Injected2: 1": "v"}, true},
	}
}

func confOptKeys(dir string) []string { return []string{dir} }

func confVariants(kind, method string) []confVariant {
	var vs []confVariant
	if kind == "language" {
		for _, sk := range confSchemaKinds() {
			sk := sk
			types := []string{"json"}
			if sk.both {
				types = append(types, "json_schema")
			}
			for _, rt := range types {
				rt := rt
				vs = append(vs, confVariant{"A-rf-" + rt, sk.name, sk.class, func(c *confCall, _ string) {
					c.hasRF, c.rfType, c.schema = true, rt, sk.mk()
				}})
			}
			vs = append(vs, confVariant{"B-tool", sk.name, sk.class, func(c *confCall, _ string) {
				c.hasTool, c.tool = true, sk.mk()
			}})
		}
	}
	po := func(name string, cls confClass, mk func(dir string) map[string]interface{}) {
		vs = append(vs, confVariant{"C-options", name, cls, func(c *confCall, dir string) { c.po = mk(dir) }})
	}
	under := func(v interface{}) func(dir string) map[string]interface{} {
		return func(dir string) map[string]interface{} {
			m := map[string]interface{}{}
			for _, k := range confOptKeys(dir) {
				m[k] = v
			}
			return m
		}
	}
	cyc := func() map[string]interface{} {
		m := map[string]interface{}{"x": 1}
		m["self"] = m
		return m
	}
	po("absent", clsNone, func(string) map[string]interface{} { return nil })
	po("emptyMap", clsAny, func(string) map[string]interface{} { return map[string]interface{}{} })
	po("typedStruct", clsAny, under(confOptStruct{Foo: "x"}))
	po("typedStructPtr", clsAny, under(&confOptStruct{Foo: "x"}))
	po("mapForm", clsAny, under(map[string]interface{}{"foo": "x"}))
	po("unknownProviderKey", clsAny, func(string) map[string]interface{} {
		return map[string]interface{}{"zzz-unknown-provider": map[string]interface{}{"a": 1}}
	})
	po("unknownOptionKey", clsAny, under(map[string]interface{}{"zzzUnknownOption": 1}))
	po("nan", clsAny, under(map[string]interface{}{"temperature": math.NaN(), "topP": math.Inf(1)}))
	po("cyclicMap", clsBounded, under(cyc()))
	po("cyclicNested", clsBounded, under(map[string]interface{}{"metadata": cyc(), "user": cyc(), "thinking": cyc(), "extra_body": cyc()}))
	po("typedNilPtr", clsNone, under((*confOptStruct)(nil)))
	po("typedNilMapValue", clsNone, under(map[string]interface{}(nil)))
	po("typedNilInside", clsAny, under(map[string]interface{}{"temperature": (*float64)(nil), "metadata": (*confOptStruct)(nil)}))
	po("wrongTypeString", clsAny, under("not-a-map"))
	po("wrongTypeInt", clsAny, under(42))
	po("wrongTypeInside", clsAny, under(map[string]interface{}{"temperature": "hot", "maxTokens": "many", "metadata": 7, "thinking": []int{1}}))
	for _, hf := range confHeaderForms() {
		hf := hf
		vs = append(vs, confVariant{"D-callHeaders", hf.name, clsAny, func(c *confCall, _ string) { c.callHdr = hf.h }})
		vs = append(vs, confVariant{"D-configHeaders", hf.name, clsAny, func(c *confCall, _ string) { c.cfgHdr = hf.h }})
	}
	life := func(name string, cls confClass, f func(c *confCall)) {
		vs = append(vs, confVariant{"E-lifecycle", name, cls, func(c *confCall, _ string) { f(c) }})
	}
	life("ctxCancelledBeforeCall", clsErr, func(c *confCall) { c.ctxCancelled = true })
	life("serverClosesEarly", clsErr, func(c *confCall) { c.mode = confEarlyClose })
	life("malformedBody", clsAny, func(c *confCall) { c.mode = confMalformed })
	life("status400", clsErr, func(c *confCall) { c.mode = conf400 })
	life("status500", clsErr, func(c *confCall) { c.mode = conf500 })
	if method == "stream" {
		life("closeBeforeFirstNext", clsAny, func(c *confCall) { c.life = "closeBeforeNext" })
		life("closeMidStream", clsAny, func(c *confCall) { c.life = "closeMid"; c.mode = confSlowStream })
		life("doubleCloseAfterDrain", clsAny, func(c *confCall) { c.life = "doubleClose" })
	}
	return vs
}

func confMethods(kind string) []string {
	switch kind {
	case "language":
		return []string{"generate", "stream"}
	case "embedding":
		return []string{"embed", "embedMany"}
	case "rerank":
		return []string{"rerank"}
	case "transcription":
		return []string{"transcribe"}
	}
	return []string{"generate"}
}

// confCell is one cell of the matrix.
type confCell struct {
	ID      string
	Variant confVariant
	Kind    string
	Method  string
}

// confCells lists the cells of provider dir (kinds discovered from the model
// methods of the provider).
func confCells(dir string) ([]confCell, error) {
	p, err := confBuild(dir, "http://127.0.0.1:1", nil)
	if err != nil {
		return nil, err
	}
	var cells []confCell
	for _, kind := range confKinds {
		if confModel(p, dir, kind) == nil {
			continue
		}
		for _, method := range confMethods(kind) {
			for _, v := range confVariants(kind, method) {
				if kind != "language" && v.axis != "C-options" && v.axis != "D-callHeaders" && v.axis != "D-configHeaders" && v.axis != "E-lifecycle" {
					continue
				}
				if method == "embedMany" && v.axis != "E-lifecycle" && v.axis != "C-options" {
					continue
				}
				cells = append(cells, confCell{ID: dir + "/" + kind + "/" + method + "/" + v.axis + "/" + v.name, Variant: v, Kind: kind, Method: method})
			}
		}
	}
	return cells, nil
}

// ---- executor ----

type confOut struct {
	err   error
	reqs  []confReq
	extra string // JSON of the result (warnings and metadata) for the credential check
	pnc   string
	hang  string
}

func confSet(rv reflect.Value, name string, v interface{}) {
	f := rv.Elem().FieldByName(name)
	if !f.IsValid() || !f.CanSet() || v == nil {
		return
	}
	val := reflect.ValueOf(v)
	if val.Type().AssignableTo(f.Type()) {
		f.Set(val)
	}
}

// confGuard runs f with a panic recover and a watchdog.
func confGuard(what string, d time.Duration, f func()) (pnc, hang string) {
	done := make(chan string, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- fmt.Sprintf("%v\n%s", r, confTopFrames(debug.Stack()))
				return
			}
			done <- ""
		}()
		f()
	}()
	select {
	case s := <-done:
		return s, ""
	case <-time.After(d):
		return "", what + " did not return within " + d.String()
	}
}

var confFrameRe = regexp.MustCompile(`(?m)^(github\.com/digitallysavvy/go-ai/[^\n(]*)\(`)

func confTopFrames(stack []byte) string {
	var out []string
	for _, m := range confFrameRe.FindAllSubmatch(stack, 4) {
		out = append(out, string(m[1]))
	}
	return strings.Join(out, " < ")
}

func confExecute(dir string, cell confCell, c confCall) (o confOut) {
	srv := newConfServer(c.mode)
	defer func() {
		_, hang := confGuard("server stop", 5*time.Second, srv.Stop)
		if hang != "" && o.hang == "" {
			o.hang = hang
		}
		o.reqs = srv.Requests()
	}()
	p, err := confBuild(dir, srv.URL, c.cfgHdr)
	if err != nil {
		o.err = fmt.Errorf("construct: %w", err)
		return o
	}
	m := confModel(p, dir, cell.Kind)
	if m == nil {
		o.err = errors.New("no model")
		return o
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if c.ctxCancelled {
		cancel()
	}
	var result interface{}
	pnc, hang := confGuard(cell.Method, 8*time.Second, func() {
		result, o.err = confCallModel(ctx, m, cell, c)
	})
	o.pnc, o.hang = pnc, hang
	if result != nil {
		func() {
			defer func() { _ = recover() }()
			if b, err := json.Marshal(result); err == nil {
				o.extra = string(b)
			}
		}()
	}
	return o
}

func confCallModel(ctx context.Context, m interface{}, cell confCell, c confCall) (interface{}, error) {
	switch mm := m.(type) {
	case provider.LanguageModel:
		opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}, ProviderOptions: c.po, Headers: c.callHdr}
		if c.hasRF {
			opts.ResponseFormat = &provider.ResponseFormat{Type: c.rfType, Name: "out", Schema: c.schema}
		}
		if c.hasTool {
			opts.Tools = []types.Tool{{Name: "t", Description: "d", Parameters: c.tool}}
		}
		if cell.Method == "generate" {
			r, err := mm.DoGenerate(ctx, opts)
			if err != nil {
				return nil, err
			}
			return r, nil
		}
		st, err := mm.DoStream(ctx, opts)
		if err != nil {
			return nil, err
		}
		return nil, confStreamLife(st, c.life)
	case provider.EmbeddingModel:
		eo := &provider.EmbedModelOptions{ProviderOptions: c.po, Headers: c.callHdr}
		if cell.Method == "embed" {
			r, err := mm.DoEmbed(ctx, "hello", eo)
			if err != nil {
				return nil, err
			}
			return r, nil
		}
		r, err := mm.DoEmbedMany(ctx, []string{"hello", "world"}, eo)
		if err != nil {
			return nil, err
		}
		return r, nil
	case provider.ImageModel:
		o := &provider.ImageGenerateOptions{Prompt: "a cat", ProviderOptions: c.po, Headers: c.callHdr}
		r, err := mm.DoGenerate(ctx, o)
		if err != nil {
			return nil, err
		}
		return r, nil
	case provider.SpeechModel:
		o := &provider.SpeechGenerateOptions{Text: "hello", Voice: "v", ProviderOptions: c.po, Headers: c.callHdr}
		r, err := mm.DoGenerate(ctx, o)
		if err != nil {
			return nil, err
		}
		return r, nil
	case provider.TranscriptionModel:
		o := &provider.TranscriptionOptions{Audio: []byte("RIFF....WAVEfmt "), MimeType: "audio/wav", ProviderOptions: c.po, Headers: c.callHdr}
		r, err := mm.DoTranscribe(ctx, o)
		if err != nil {
			return nil, err
		}
		return r, nil
	case provider.VideoModelV3:
		o := &provider.VideoModelV3CallOptions{Prompt: "a cat", PromptSet: true, N: 1, ProviderOptions: c.po, Headers: c.callHdr}
		r, err := mm.DoGenerate(ctx, o)
		if err != nil {
			return nil, err
		}
		return r, nil
	case provider.DecisionModel:
		o := provider.DecisionCallOptions{State: map[string]interface{}{"a": 1},
			Questions:     map[string]provider.DecisionQuestion{"q": {Type: "boolean", Instructions: "is it?", Criteria: map[string]interface{}{"true": "yes", "false": "no"}}},
			QuestionOrder: []string{"q"}, ProviderOptions: c.po, Headers: c.callHdr}
		r, err := mm.DoDecide(ctx, o)
		if err != nil {
			return nil, err
		}
		return r, nil
	case provider.RerankingModel:
		o := &provider.RerankOptions{Query: "q", Documents: []string{"a", "b"}, ProviderOptions: c.po, Headers: c.callHdr}
		r, err := mm.DoRerank(ctx, o)
		if err != nil {
			return nil, err
		}
		return r, nil
	}
	return nil, fmt.Errorf("unsupported model type %T", m)
}

// confStreamLife reads or closes a stream as the lifecycle cell says and
// returns the first error seen (Close errors are ignored).
func confStreamLife(st provider.TextStream, life string) error {
	if st == nil {
		return errors.New("nil stream")
	}
	var first error
	drain := func(n int) {
		for i := 0; i < n; i++ {
			_, err := st.Next()
			if err != nil {
				if err != io.EOF && first == nil {
					first = err
				}
				return
			}
		}
	}
	timed := func(what string, f func()) {
		pnc, hang := confGuard(what, 4*time.Second, f)
		if pnc != "" {
			panic(what + " panicked: " + pnc)
		}
		if hang != "" {
			panic(hang)
		}
	}
	switch life {
	case "closeBeforeNext":
		timed("Close", func() { _ = st.Close() })
		timed("Next after Close", func() { drain(50) })
		timed("second Close", func() { _ = st.Close() })
	case "closeMid":
		// The first Next may block (the canned events are not valid for every
		// wire format): Close must release it.
		nextDone := make(chan struct{})
		go func() {
			defer close(nextDone)
			defer func() { _ = recover() }()
			if _, err := st.Next(); err != nil && first == nil {
				first = err
			}
		}()
		time.Sleep(50 * time.Millisecond)
		timed("Close mid-stream", func() { _ = st.Close() })
		select {
		case <-nextDone:
		case <-time.After(4 * time.Second):
			panic("a Next blocked before Close did not return after Close")
		}
		timed("Next after Close", func() { drain(50) })
	case "doubleClose":
		timed("drain", func() { drain(200) })
		timed("Close", func() { _ = st.Close() })
		timed("second Close", func() { _ = st.Close() })
	default:
		timed("drain", func() { drain(200) })
		timed("Close", func() { _ = st.Close() })
	}
	return first
}

var confBoundaryRe = regexp.MustCompile(`--[0-9a-f]{20,}`)
var confRandRe = regexp.MustCompile(`(?i)(call|msg|toolu|chatcmpl|req|id)[-_][0-9a-z]{16,}`)

func confBodies(reqs []confReq) string {
	var parts []string
	for _, r := range reqs {
		b := confBoundaryRe.ReplaceAllString(string(r.Body), "--BOUNDARY")
		parts = append(parts, r.Method+" "+r.URI+" "+confRandRe.ReplaceAllString(b, "$1-RAND"))
	}
	return strings.Join(parts, "\n")
}

func confShort(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}

// confRunCell executes a cell and returns "" on success or the failure text.
func confRunCell(dir string, cell confCell) string {
	var c confCall
	c.kind, c.method = cell.Kind, cell.Method
	cell.Variant.apply(&c, dir)
	out := confExecute(dir, cell, c)
	if out.pnc != "" {
		return "PANIC: " + confShort(out.pnc)
	}
	if out.hang != "" {
		return "HANG: " + out.hang
	}
	secret := confSecret()
	if out.err != nil && strings.Contains(out.err.Error(), secret) {
		return "CREDENTIAL LEAK in error: " + confShort(strings.ReplaceAll(out.err.Error(), secret, "<KEY>"))
	}
	if strings.Contains(out.extra, secret) {
		return "CREDENTIAL LEAK in result (warnings / metadata)"
	}
	for _, r := range out.reqs {
		if strings.Contains(r.URI, secret) || strings.Contains(r.Host, secret) {
			return "CREDENTIAL LEAK in URL: " + strings.ReplaceAll(r.URI, secret, "<KEY>")
		}
		for k, vs := range r.Header {
			if strings.HasPrefix(strings.ToLower(k), "x-injected") {
				return "HEADER INJECTION: server received header " + k
			}
			for _, v := range vs {
				if strings.ContainsAny(v, "\r\n") {
					return "HEADER INJECTION: CR/LF in value of header " + k
				}
			}
		}
		if strings.Contains(r.Header.Get("Content-Type"), "json") && len(r.Body) > 0 && !json.Valid(r.Body) {
			return "invalid JSON request body sent: " + confShort(string(r.Body))
		}
	}
	switch cell.Variant.class {
	case clsCyclic:
		if out.err == nil || len(out.reqs) != 0 {
			return fmt.Sprintf("cyclic value: want an error and zero requests, got err=%v requests=%d", out.err != nil, len(out.reqs))
		}
	case clsErr:
		if out.err == nil {
			return "want an error, got none"
		}
	case clsNone, clsEmpty:
		var base confCall
		base.kind, base.method = cell.Kind, cell.Method
		if cell.Variant.class == clsEmpty {
			cell.Variant.apply(&base, dir)
			if base.hasTool {
				base.tool = map[string]interface{}{}
			} else {
				base.schema = map[string]interface{}{}
			}
		}
		if cell.Variant.class == clsNone && cell.Variant.axis != "C-options" {
			base.hasRF, base.rfType = c.hasRF, c.rfType
			base.hasTool = c.hasTool
			if base.hasRF || base.hasTool {
				// a schema-less call of the same shape
				base.schema, base.tool = nil, nil
			}
		}
		bo := confExecute(dir, cell, base)
		if bo.pnc != "" || bo.hang != "" {
			return "baseline call failed: " + bo.pnc + bo.hang
		}
		got, want := confBodies(out.reqs), confBodies(bo.reqs)
		if got != want || (out.err == nil) != (bo.err == nil) {
			return fmt.Sprintf("body differs from the %s baseline (ruling 3)\n got: %.300s\nwant: %.300s", map[confClass]string{clsNone: "no-schema", clsEmpty: "empty-schema"}[cell.Variant.class], got, want)
		}
	}
	return ""
}

// confSiblingDiffs documents the known differences between providers of one
// wire family for the same input: "family|provider|shape" -> reason. A
// difference that is not listed fails TestSiblingParity; a listed one that
// disappears fails as stale.
var confSiblingDiffs = map[string]string{
	"anthropic-family|bedrock|plain":           "Bedrock speaks the Converse wire (inferenceConfig, content blocks), Anthropic the Messages wire; group=anthropic-family only marks the shared model catalogue, the true twin is bedrock/anthropic (sweeps r108prov)",
	"anthropic-family|bedrock|responseJSON":    "same: Converse wire",
	"anthropic-family|bedrock|tool":            "same: Converse wire (toolConfig)",
	"openai-compatible|tencent|responseJSON":   "tencent sets supportsStructuredOutputs=false (TS openai-compatible default): json_object, the schema is dropped with a warning; baseten sends json_schema",
	"openai-family|openresponses|plain":        "openresponses uses the Responses wire (input items); azure chat uses messages",
	"openai-family|openresponses|responseJSON": "same: Responses wire (text.format)",
	"openai-family|openresponses|tool":         "same: Responses wire (flat tool objects)",
}
