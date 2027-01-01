package providers_test

// W5 / W6: provider construction shared by the conformance matrix and the golden
// request bodies. Self-contained (reflection over each provider's New function),
// so the one-time old-tree comparison of W6 can copy it into a git archive export.

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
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
	return confBuildWith(dir, base, hdr, nil)
}

// confBaseVersion is the version segment a caller of these providers writes
// into a custom BaseURL. Since ruling 19 (commit 536a33c8f) a custom BaseURL is
// used as given, as in TS, and request paths no longer carry the segment, so
// the harness gives the fixture server's origin the same segment a TS caller
// would and the recorded request paths stay byte-identical.
var confBaseVersion = map[string]string{
	"cohere": "/v2", "mistral": "/v1", "groq": "/v1", "together": "/v1", "fireworks": "/v1",
}

// confBuildWith is confBuild with a hook that edits the filled config (a
// reflect.Value of the config struct) before the constructor runs.
func confBuildWith(dir, base string, hdr map[string]string, mutate func(cfg reflect.Value)) (p provider.Provider, err error) {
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
	if cfg.Kind() == reflect.Pointer {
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
			set(n, base+confBaseVersion[dir])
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
		// Poll intervals only: a 1 ms poll timeout ended the call before
		// its first poll on a loaded machine (bfl cells recorded the GET or
		// not depending on timing), so timeouts keep their defaults.
		if strings.Contains(n, "Poll") && !strings.Contains(n, "Timeout") && (strings.HasSuffix(n, "Millis") || strings.HasSuffix(n, "Ms")) {
			set(n, int(1))
			if cfg.Field(i).Kind() == reflect.Int64 {
				cfg.Field(i).SetInt(1)
			}
		}
		if strings.Contains(n, "Poll") && !strings.Contains(n, "Timeout") && ft == reflect.TypeOf(time.Duration(0)) {
			cfg.Field(i).SetInt(int64(time.Millisecond))
		}
	}
	if hdr != nil {
		set("Headers", hdr)
	}
	if mutate != nil {
		mutate(cfg)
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
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface, reflect.Func, reflect.Chan:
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
