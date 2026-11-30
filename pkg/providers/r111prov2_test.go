package providers_test

// Round 111 (prov2): a caller value that cannot be encoded as JSON (its
// MarshalJSON panics or returns an error) must give an error and no request,
// never a crash, at every place a request-building path encodes a caller
// value. The sweep runs every provider and model kind through its public
// call, with the value at each position, and can write the result table
// (R111_MARSHAL_TSV=<file>).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/googlevertex"
)

type r111prov2Panics struct{ A string }

func (r111prov2Panics) MarshalJSON() ([]byte, error) {
	r111prov2Note()
	panic("r111prov2 boom")
}

type r111prov2Fails struct{ A string }

func (r111prov2Fails) MarshalJSON() ([]byte, error) {
	r111prov2Note()
	return nil, errors.New("r111prov2 refuses")
}

var (
	r111prov2Mu    sync.Mutex
	r111prov2Sites = map[string]bool{}
)

// r111prov2Note records the first product frame (pkg/providers or
// pkg/providerutils, not a test, not the JSON encoder) that encodes the value.
func r111prov2Note() {
	pcs := make([]uintptr, 40)
	n := runtime.Callers(3, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	for {
		f, more := frames.Next()
		if i := strings.Index(f.File, "/pkg/provider"); i >= 0 && !strings.HasSuffix(f.File, "_test.go") && !strings.Contains(f.File, "/jsonstr/") {
			r111prov2Mu.Lock()
			r111prov2Sites[fmt.Sprintf("%s:%d", f.File[i+1:], f.Line)] = true
			r111prov2Mu.Unlock()
			return
		}
		if !more {
			return
		}
	}
}

// r111prov2Pos is one position a caller value can take in a call.
type r111prov2Pos struct {
	name string
	// mustErr: the value is encoded into the request whatever the model, so
	// the call must fail with no request. Tool parameters and tool call /
	// result values are not asserted here: converters of several providers
	// (and pkg/providerutils/prompt, another owner) still turn an unencodable
	// value into an empty string; the table shows them (see the round 111 CR).
	mustErr bool
	kinds   string // "" = every kind, "language" = language models only
	apply   func(dir string, v interface{}, c *r111prov2Call)
}

type r111prov2Call struct {
	po       map[string]interface{}
	rfSchema interface{}
	hasRF    bool
	tools    []types.Tool
	messages []types.Message
}

func r111prov2Positions() []r111prov2Pos {
	user := func(parts ...types.ContentPart) []types.Message {
		return []types.Message{{Role: types.RoleUser, Content: append([]types.ContentPart{types.TextContent{Text: "hi"}}, parts...)}}
	}
	return []r111prov2Pos{
		{name: "po-top", apply: func(d string, v interface{}, c *r111prov2Call) { c.po = map[string]interface{}{d: v} }},
		{name: "po-unread-member", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.po = map[string]interface{}{d: map[string]interface{}{"zzzUnread": v}}
		}},
		{name: "po-read-members", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.po = map[string]interface{}{d: map[string]interface{}{"user": v, "temperature": v, "metadata": map[string]interface{}{"a": v}, "thinking": map[string]interface{}{"x": v}, "extra_body": map[string]interface{}{"x": v}}}
		}},
		{name: "po-other-key", apply: func(d string, v interface{}, c *r111prov2Call) { c.po = map[string]interface{}{"zzz": v} }},
		{name: "response-schema", mustErr: true, kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.hasRF, c.rfSchema = true, v
		}},
		{name: "response-schema-member", mustErr: true, kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.hasRF, c.rfSchema = true, map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": v}}
		}},
		{name: "tool-parameters", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.tools = []types.Tool{{Name: "t", Description: "d", Parameters: v}}
		}},
		{name: "tool-parameters-member", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.tools = []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": v}}}}
		}},
		{name: "provider-tool-args", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.tools = []types.Tool{{Name: "t", Type: types.ToolTypeProviderDefined, ProviderID: "openai.web_search", ProviderArgs: map[string]interface{}{"a": v}}}
		}},
		{name: "msg-toolcall-arguments", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.tools = []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}
			c.messages = append(user(), types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Arguments: map[string]interface{}{"a": v}}}})
		}},
		{name: "msg-toolresult", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.tools = []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}
			c.messages = append(user(), types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}},
				types.Message{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "c1", ToolName: "t", Result: v}}})
		}},
		{name: "msg-toolresult-member", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.tools = []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}
			c.messages = append(user(), types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}},
				types.Message{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "c1", ToolName: "t", Result: map[string]interface{}{"a": v}}}})
		}},
		{name: "msg-text-part-options", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.messages = []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi", ProviderOptions: map[string]interface{}{d: map[string]interface{}{"cache_control": v, "cacheControl": v}}}}}}
		}},
		{name: "msg-options", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.messages = []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}, ProviderOptions: map[string]interface{}{d: map[string]interface{}{"cache_control": v, "cacheControl": v}}}}
		}},
		{name: "msg-image-options", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.messages = user(types.ImageContent{Image: []byte("\x89PNG\r\n\x1a\n"), MimeType: "image/png", ProviderOptions: map[string]interface{}{d: map[string]interface{}{"imageDetail": v, "detail": v}}})
		}},
		{name: "msg-file-options", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.messages = user(types.FileContent{Data: []byte("%PDF-1.4"), MediaType: "application/pdf", Filename: "a.pdf", ProviderOptions: map[string]interface{}{d: map[string]interface{}{"citations": v, "cache_control": v}}})
		}},
		{name: "msg-assistant-text-options", kinds: "language", apply: func(d string, v interface{}, c *r111prov2Call) {
			c.messages = append(user(), types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "yo", ProviderOptions: map[string]interface{}{d: map[string]interface{}{"cache_control": v}}}}})
		}},
	}
}

type r111prov2Out struct {
	pnc, hang string
	err       error
	reqs      int
	site      string
	bodies    string
}

func r111prov2Run(dir, kind, method string, c *r111prov2Call) (o r111prov2Out) {
	r111prov2Mu.Lock()
	r111prov2Sites = map[string]bool{}
	r111prov2Mu.Unlock()
	srv := newConfServer(confOK)
	defer func() {
		r111prov2Mu.Lock()
		var ss []string
		for k := range r111prov2Sites {
			ss = append(ss, k)
		}
		r111prov2Mu.Unlock()
		sort.Strings(ss)
		o.site = strings.Join(ss, ",")
		srv.Stop()
		o.reqs = len(srv.Requests())
		o.bodies = confBodies(srv.Requests())
	}()
	p, err := confBuild(dir, srv.URL, nil)
	if err != nil {
		o.err = err
		return o
	}
	m := confModel(p, dir, kind)
	if m == nil {
		o.err = errors.New("no model")
		return o
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	o.pnc, o.hang = confGuard(method, 8*time.Second, func() {
		if lm, ok := m.(provider.LanguageModel); ok {
			opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}, ProviderOptions: c.po, Tools: c.tools}
			if c.messages != nil {
				opts.Prompt = types.Prompt{Messages: c.messages}
			}
			if c.hasRF {
				opts.ResponseFormat = &provider.ResponseFormat{Type: "json", Name: "out", Schema: c.rfSchema}
			}
			if method == "generate" {
				_, o.err = lm.DoGenerate(ctx, opts)
				return
			}
			st, err := lm.DoStream(ctx, opts)
			if err != nil {
				o.err = err
				return
			}
			_ = st.Close()
			return
		}
		cell := confCell{Kind: kind, Method: method}
		_, o.err = confCallModel(ctx, m, cell, confCall{kind: kind, method: method, po: c.po})
	})
	return o
}

func TestR111prov2UnencodableCallerValues(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider")
	}
	values := []struct {
		name string
		v    interface{}
	}{{"panics", r111prov2Panics{}}, {"fails", r111prov2Fails{}}}
	positions := r111prov2Positions()
	var mu sync.Mutex
	var rows []string
	var failures []string
	for _, dir := range confRegistryDirs(t) {
		if _, ok := confProviderCtors[dir]; !ok {
			continue
		}
		cells, err := confCells(dir)
		if err != nil {
			continue
		}
		seen := map[string]bool{}
		for _, cell := range cells {
			key := cell.Kind + "/" + cell.Method
			if seen[key] {
				continue
			}
			seen[key] = true
			for _, pos := range positions {
				if pos.kinds != "" && pos.kinds != cell.Kind {
					continue
				}
				for _, val := range values {
					var c r111prov2Call
					pos.apply(dir, val.v, &c)
					o := r111prov2Run(dir, cell.Kind, cell.Method, &c)
					res := "ok"
					switch {
					case o.pnc != "":
						res = "PANIC " + confShort(o.pnc)
					case o.hang != "":
						res = "HANG"
					case o.err != nil:
						res = "error"
					}
					row := fmt.Sprintf("%s\t%s\t%s\t%s\t%s\t%s\t%d\t%s", dir, cell.Kind, cell.Method, pos.name, val.name, res, o.reqs, o.site)
					bad := ""
					switch {
					case o.pnc != "" || o.hang != "":
						bad = "crash"
						if dir == "deepgram" || dir == "assemblyai" {
							bad = "" // another owner's package: listed in the CR
						}
					case pos.mustErr && (o.err == nil || o.reqs != 0):
						bad = "want an error and zero requests"
					}
					mu.Lock()
					rows = append(rows, row)
					if bad != "" {
						failures = append(failures, bad+": "+row)
					}
					mu.Unlock()
				}
			}
		}
	}
	if path := os.Getenv("R111_MARSHAL_TSV"); path != "" {
		sort.Strings(rows)
		_ = os.WriteFile(path, []byte("provider\tkind\tmethod\tposition\tvalue\tresult\trequests\tencoding site\n"+strings.Join(rows, "\n")+"\n"), 0o644)
	}
	sort.Strings(failures)
	for _, f := range failures {
		t.Error(f)
	}
}

// ---- WebSocket entry points: option checks happen before the dial ----

type r111prov2EmptyAudio struct{}

func (r111prov2EmptyAudio) Next(ctx context.Context) ([]byte, error) { return nil, io.EOF }
func (r111prov2EmptyAudio) Cancel(error)                             {}

type r111prov2EmptyText struct{}

func (r111prov2EmptyText) Next(ctx context.Context) (*provider.SpeechStreamTextPart, error) {
	return nil, io.EOF
}
func (r111prov2EmptyText) Cancel(error) {}

// r111prov2WSEntry is one streaming entry point (a row of
// registrylint/streams.tsv that dials a WebSocket).
type r111prov2WSEntry struct {
	dir, kind, model string
	keys             []string // option keys the entry's package reads
}

// r111prov2WSEntries lists the WebSocket entry points of this tree.
func r111prov2WSEntries() []r111prov2WSEntry {
	return []r111prov2WSEntry{
		{"openai", "transcription-stream", "gpt-live-transcribe", []string{"openai"}},
		{"openai", "speech-translation-stream", "gpt-live-translate", []string{"openai"}},
		{"vercel", "transcription-stream", "gpt-live-transcribe", []string{"openai", "vercel"}},
		{"google", "transcription-stream", "gemini-live-2.5-flash", []string{"google"}},
		{"google", "speech-translation-stream", "gemini-live-2.5-flash", []string{"google"}},
		{"googlevertex", "transcription-stream", "gemini-live-2.5-flash", []string{"vertex", "googleVertex", "google"}},
		{"elevenlabs", "transcription-stream", "scribe_v2_realtime", []string{"elevenlabs"}},
		{"elevenlabs", "speech-stream", "eleven_multilingual_v2", []string{"elevenlabs"}},
		{"gateway", "speech-stream", "openai/tts-1", []string{"gateway"}},
		{"gateway", "transcription-stream", "openai/gpt-live-transcribe", []string{"gateway"}},
		{"mistral", "transcription-stream", "voxtral-mini-transcribe-realtime-2602", []string{"mistral"}},
		{"cartesia", "transcription-stream", "ink-streaming", []string{"cartesia"}},
		{"xai", "transcription-stream", "grok-stt", []string{"xai"}},
		{"azure", "transcription-stream", "mai-transcribe-2-streaming", []string{"azure", "openai"}},
		{"deepgram", "transcription-stream", "nova-3", []string{"deepgram"}},
		{"deepgram", "speech-stream", "flux", []string{"deepgram"}},
		{"assemblyai", "transcription-stream", "assemblyai-stt-3-7-realtime", []string{"assemblyai"}},
	}
}

// r111prov2Drain reads a stream until it ends (the local server is not a
// WebSocket endpoint, so a dialed stream ends with an error) and closes it:
// the dial has then happened and shows in the request count.
func r111prov2Drain(next func() error, closeFn func() error) {
	for i := 0; i < 50; i++ {
		if next() != nil {
			break
		}
	}
	_ = closeFn()
}

func r111prov2WSCall(e r111prov2WSEntry, po map[string]interface{}) (o r111prov2Out) {
	srv := newConfServer(confOK)
	defer func() {
		srv.Stop()
		o.reqs = len(srv.Requests())
	}()
	var p provider.Provider
	var err error
	if e.dir == "googlevertex" {
		// express mode (the conformance key) has no live transcription
		p, err = googlevertex.New(googlevertex.Config{AccessToken: confSecret(), Project: "conf-project", Location: "us-central1", BaseURL: srv.URL})
	} else {
		p, err = confBuild(e.dir, srv.URL, nil)
	}
	if err != nil {
		o.err = err
		return o
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	pcm := 16000
	if e.dir == "openai" && e.kind == "speech-translation-stream" {
		pcm = 24000
	}
	format := provider.AudioFormat{Type: "audio/pcm", Rate: &pcm}
	o.pnc, o.hang = confGuard(e.kind, 8*time.Second, func() {
		switch e.kind {
		case "transcription-stream":
			m, err := p.TranscriptionModel(e.model)
			if err != nil {
				o.err = err
				return
			}
			st, ok := m.(provider.TranscriptionStreamer)
			if !ok {
				o.err = errors.New("not a streamer")
				return
			}
			res, err := st.DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: r111prov2EmptyAudio{}, InputAudioFormat: format, ProviderOptions: po, AbortSignal: ctx})
			o.err = err
			if res != nil && res.Stream != nil {
				r111prov2Drain(func() error { _, err := res.Stream.Next(); return err }, res.Stream.Close)
			}
		case "speech-stream":
			m, err := p.SpeechModel(e.model)
			if err != nil {
				o.err = err
				return
			}
			st, ok := m.(provider.SpeechStreamer)
			if !ok {
				o.err = errors.New("not a streamer")
				return
			}
			res, err := st.DoStreamSpeech(ctx, &provider.SpeechStreamOptions{Text: r111prov2EmptyText{}, Voice: "v", ProviderOptions: po, AbortSignal: ctx})
			o.err = err
			if res != nil && res.Stream != nil {
				r111prov2Drain(func() error { _, err := res.Stream.Next(); return err }, res.Stream.Close)
			}
		case "speech-translation-stream":
			type stp interface {
				SpeechTranslationModel(string) (provider.SpeechTranslationModel, error)
			}
			sp, ok := p.(stp)
			if !ok {
				o.err = errors.New("no SpeechTranslationModel")
				return
			}
			m, err := sp.SpeechTranslationModel(e.model)
			if err != nil {
				o.err = err
				return
			}
			res, err := m.DoStream(ctx, &provider.SpeechTranslationStreamOptions{Audio: r111prov2EmptyAudio{}, InputAudioFormat: format, TargetLanguage: "fr", ProviderOptions: po, AbortSignal: ctx})
			o.err = err
			if res != nil && res.Stream != nil {
				r111prov2Drain(func() error { _, err := res.Stream.Next(); return err }, res.Stream.Close)
			}
		}
	})
	return o
}

// A cyclic provider option under any key a streaming entry point reads fails
// the call before the dial (zero requests); an ordinary session still dials.
func TestR111prov2WebSocketEntriesCheckOptionsBeforeDial(t *testing.T) {
	if testing.Short() {
		t.Skip("dials a local server")
	}
	var rows []string
	for _, e := range r111prov2WSEntries() {
		if e.dir == "deepgram" || e.dir == "assemblyai" {
			// another owner's package: the rows are measured and listed in the
			// CR, not asserted here.
		}
		ctl := r111prov2WSCall(e, nil)
		ctlMsg := "dialed"
		if ctl.reqs == 0 && e.dir == "googlevertex" {
			// the Vertex Live origin is unexported (tests only): the check is
			// asserted through the error, the dial cannot be counted here.
			ctlMsg = "origin not redirectable"
		} else if ctl.reqs == 0 {
			ctlMsg = "no dial: "
			if ctl.err != nil {
				ctlMsg += confShort(ctl.err.Error())
			}
			t.Errorf("%s %s (%s): the control call (no options) did not dial: the entry is not exercised: %v", e.dir, e.kind, e.model, ctl.err)
		}
		rows = append(rows, fmt.Sprintf("%s\t%s\t%s\t(none)\tcontrol\t%d\t%s", e.dir, e.kind, e.model, ctl.reqs, ctlMsg))
		for _, key := range e.keys {
			cyc := map[string]interface{}{"x": 1}
			cyc["self"] = cyc
			o := r111prov2WSCall(e, map[string]interface{}{key: cyc})
			res := "error"
			switch {
			case o.pnc != "":
				res = "PANIC"
			case o.hang != "":
				res = "HANG"
			case o.err == nil:
				res = "no error"
			}
			msg := ""
			if o.err != nil {
				msg = confShort(o.err.Error())
			}
			rows = append(rows, fmt.Sprintf("%s\t%s\t%s\t%s\t%s\t%d\t%s", e.dir, e.kind, e.model, key, res, o.reqs, msg))
			if e.dir == "deepgram" || e.dir == "assemblyai" {
				continue
			}
			if o.pnc != "" || o.hang != "" || o.err == nil || o.reqs != 0 {
				t.Errorf("%s %s (%s) key %q: cyclic option: want an error and zero connections; got %s, %d requests", e.dir, e.kind, e.model, key, res, o.reqs)
			}
		}
	}
	if path := os.Getenv("R111_WS_TSV"); path != "" {
		sort.Strings(rows)
		_ = os.WriteFile(path, []byte("provider\tkind\tmodel\tkey\tcyclic option result\trequests\terror\n"+strings.Join(rows, "\n")+"\n"), 0o644)
	}
}

// A realtime model builds a session config from provider options and returns
// it (the setup frame is encoded where the session is opened, outside these
// packages): a cyclic option must not crash or hang the builder.
func TestR111prov2RealtimeBuildersSurviveCyclicOptions(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider")
	}
	var rows []string
	for _, dir := range []string{"openai", "xai", "google", "mistral", "cartesia", "gateway", "vercel"} {
		srv := newConfServer(confOK)
		p, err := confBuild(dir, srv.URL, nil)
		if err != nil {
			srv.Stop()
			continue
		}
		rv := reflect.ValueOf(p).MethodByName("RealtimeModel")
		if !rv.IsValid() {
			srv.Stop()
			continue
		}
		for _, key := range []string{dir, "openai", "google", "xai", "tools", "generationConfig", "mistral", "gateway", "cartesia"} {
			cyc := map[string]interface{}{"x": 1}
			cyc["self"] = cyc
			out := rv.Call([]reflect.Value{reflect.ValueOf("m")})
			m, _ := out[0].Interface().(provider.Experimental_RealtimeModelV4)
			if m == nil {
				break
			}
			pnc, hang := confGuard("BuildSessionConfig", 8*time.Second, func() {
				_ = m.BuildSessionConfig(provider.RealtimeSessionConfig{ProviderOptions: map[string]interface{}{key: cyc}})
			})
			res := "ok"
			if pnc != "" {
				res = "PANIC " + confShort(pnc)
				t.Errorf("%s realtime key %q: %s", dir, key, res)
			} else if hang != "" {
				res = "HANG"
				t.Errorf("%s realtime key %q: %s", dir, key, res)
			}
			rows = append(rows, fmt.Sprintf("%s\trealtime\tBuildSessionConfig\t%s\t%s", dir, key, res))
		}
		srv.Stop()
	}
	if path := os.Getenv("R111_RT_TSV"); path != "" {
		sort.Strings(rows)
		_ = os.WriteFile(path, []byte("provider\tkind\tentry\tkey\tcyclic option result\n"+strings.Join(rows, "\n")+"\n"), 0o644)
	}
}

// r111prov2SchemaDefaults lists the cells where a provider options object that
// is present (whatever it holds) makes the call differ, as in TS: the options
// schema applies its field defaults once the object exists (openai
// transcription temperature 0, LMNT and Rev.ai defaults, ElevenLabs
// tag_audio_events / timestamps_granularity / file_format), or is a strict
// object that rejects an unknown member (azure speech and transcription).
var r111prov2SchemaDefaults = map[string]string{
	"openai/transcription/transcribe":     "schema defaults",
	"lmnt/speech/generate":                "schema defaults",
	"revai/transcription/transcribe":      "schema defaults",
	"elevenlabs/transcription/transcribe": "schema defaults",
	"azure/speech/generate":               "strict object",
	"azure/transcription/transcribe":      "strict object",
}

// An ordinary value (one of each JSON type) under a member no model reads
// leaves the request bytes and the outcome unchanged, on every model kind and
// method of every provider.
func TestR111prov2OrdinaryValuesInUnreadMembersChangeNothing(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider")
	}
	values := []struct {
		name string
		v    interface{}
	}{{"string", "x"}, {"number", 3.5}, {"bool", true}, {"null", nil}, {"array", []interface{}{1, "a"}}, {"object", map[string]interface{}{"k": "v"}}}
	for _, dir := range confRegistryDirs(t) {
		if _, ok := confProviderCtors[dir]; !ok {
			continue
		}
		cells, err := confCells(dir)
		if err != nil {
			continue
		}
		seen := map[string]bool{}
		for _, cell := range cells {
			key := cell.Kind + "/" + cell.Method
			if seen[key] {
				continue
			}
			seen[key] = true
			base := r111prov2Run(dir, cell.Kind, cell.Method, &r111prov2Call{})
			if base.pnc != "" || base.hang != "" {
				continue
			}
			// a cell whose own bytes differ between two identical calls (a
			// random boundary, id or timestamp) cannot be compared
			if again := r111prov2Run(dir, cell.Kind, cell.Method, &r111prov2Call{}); again.bodies != base.bodies {
				continue
			}
			for _, val := range values {
				c := &r111prov2Call{po: map[string]interface{}{dir: map[string]interface{}{"zzzUnreadMember": val.v}}}
				o := r111prov2Run(dir, cell.Kind, cell.Method, c)
				// providers that pass unknown members through (the TS
				// openai-compatible behaviour) show the member in the body:
				// that is the only allowed difference
				passthrough := strings.Contains(o.bodies, "zzzUnreadMember")
				if r111prov2SchemaDefaults[dir+"/"+cell.Kind+"/"+cell.Method] != "" {
					if o.pnc != "" || o.hang != "" {
						t.Errorf("%s/%s/%s: crash with an unread %s member", dir, cell.Kind, cell.Method, val.name)
					}
					continue
				}
				if o.pnc != "" || o.hang != "" || (o.bodies != base.bodies && !passthrough) || (o.err == nil) != (base.err == nil) {
					t.Errorf("%s/%s/%s: an unread %s member changed the call (panic %q, error %v vs %v, bodies equal %v)", dir, cell.Kind, cell.Method, val.name, o.pnc, o.err, base.err, o.bodies == base.bodies)
				}
			}
		}
	}
}
