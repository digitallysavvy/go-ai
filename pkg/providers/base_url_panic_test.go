package providers_test

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	bedrockanthropic "github.com/digitallysavvy/go-ai/pkg/providers/bedrock/anthropic"
	vertexanthropic "github.com/digitallysavvy/go-ai/pkg/providers/googlevertex/anthropic"
)

// A base URL is user input (a Config field, an environment variable, a stored
// config): no constructor and no deserialiser may panic on it. Every hostile
// value below is one that url.Parse rejects or that names no host, so no request
// can be addressed by it: the constructor returns an error or every request
// fails, and nothing is sent.
var hostileBaseURLs = []string{
	"127.0.0.1:8080/v1",            // host:port read as a scheme: url.Parse fails
	"https://api example.com/v1",   // a space in the host
	"http://[fe80::1%en0]:8080/v1", // a zone without %25
	"localhost:11434",              // an opaque URL
	"   ",                          // whitespace only
	"//",                           // no scheme, no host
	"https://",                     // no host
	"https:///v1",                  // no host, a path
	"https://:8080/v1",             // a port without a host
	"/",                            // only a slash
	"api.example.com/v1",           // relative
	"http://[::1",                  // an unterminated literal
}

// hostileValidators are the providers whose base-URL check is complete (every
// client the provider builds): the failure must be an InvalidArgumentError on
// baseURL, and nothing is sent.
var hostileValidators = map[string]bool{
	"openai": true, "anthropic": true, "anthropicaws": true, "minimax": true, "deepseek": true,
	"bedrock": true, "bedrock/anthropic": true, "googlevertex/anthropic": true,
}

// hostileUnvalidated lists the providers that still send a request (or let one
// succeed) for some hostile base URL, with the reason. They never panic (the
// class of this test); the request side is the shared request in the report:
// pkg/internal/http.NewClient does not refuse a BaseURL without a host, and these
// providers build clients from it (or from a derived URL) without their own
// check. A row that no longer applies fails: remove it.
const hostileSharedReason = "the shared client (pkg/internal/http.NewClient) accepts a BaseURL without a host and the provider adds no check of its own: shared request to the transport owner"

var hostileUnvalidated = map[string]string{
	"alibaba":       hostileSharedReason,
	"assemblyai":    hostileSharedReason,
	"azure":         hostileSharedReason,
	"baseten":       hostileSharedReason,
	"bfl":           hostileSharedReason,
	"bytedance":     hostileSharedReason,
	"cartesia":      hostileSharedReason,
	"cohere":        hostileSharedReason,
	"deepgram":      hostileSharedReason,
	"deepinfra":     hostileSharedReason,
	"elevenlabs":    hostileSharedReason,
	"fal":           hostileSharedReason,
	"fireworks":     hostileSharedReason,
	"fishaudio":     hostileSharedReason,
	"gateway":       hostileSharedReason,
	"gladia":        hostileSharedReason,
	"gmicloud":      hostileSharedReason,
	"google":        hostileSharedReason,
	"googlevertex":  hostileSharedReason,
	"groq":          hostileSharedReason,
	"heygen":        hostileSharedReason,
	"huggingface":   hostileSharedReason,
	"hume":          hostileSharedReason,
	"liquid":        hostileSharedReason,
	"lmnt":          hostileSharedReason,
	"luma":          hostileSharedReason,
	"mistral":       hostileSharedReason,
	"moonshot":      hostileSharedReason,
	"ollama":        hostileSharedReason,
	"openresponses": hostileSharedReason,
	"parallel":      hostileSharedReason,
	"perplexity":    hostileSharedReason,
	"prodia":        hostileSharedReason,
	"quiverai":      hostileSharedReason,
	"replicate":     hostileSharedReason,
	"revai":         hostileSharedReason,
	"scaledown":     hostileSharedReason,
	"stability":     hostileSharedReason,
	"subquadratic":  hostileSharedReason,
	"tencent":       hostileSharedReason,
	"together":      hostileSharedReason,
	"typesafeai":    hostileSharedReason,
	"voyage":        hostileSharedReason,
	"xai":           hostileSharedReason,
	"zai":           hostileSharedReason,
}

func hostileCall(m interface{}) (panicked string, err error) {
	var method string
	switch m.(type) {
	case provider.EmbeddingModel:
		method = "embed"
	default:
		method = "generate"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pnc, hang := confGuard("hostile call", 8*time.Second, func() {
		_, err = confCallModel(ctx, m, confCell{Method: method}, confCall{})
	})
	if hang != "" {
		return "", errors.New(hang)
	}
	return pnc, err
}

func isBaseURLArgError(err error) bool {
	var iae *providererrors.InvalidArgumentError
	return errors.As(err, &iae) && iae.Field == "baseURL"
}

// hostileTarget is one constructor: build returns the provider for a base URL
// (a recovered panic is reported by the caller through the error text).
type hostileTarget struct {
	name  string
	build func(u string) (provider.Provider, error)
}

func hostileTargets() []hostileTarget {
	var out []hostileTarget
	for dir := range confProviderCtors {
		dir := dir
		out = append(out, hostileTarget{dir, func(u string) (provider.Provider, error) { return confBuild(dir, u, nil) }})
	}
	// Constructors of sub-packages that are not in the directory table.
	out = append(out,
		hostileTarget{"bedrock/anthropic", func(u string) (p provider.Provider, err error) {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("constructor panic: %v", r)
				}
			}()
			return bedrockanthropic.New(bedrockanthropic.Config{BaseURL: u, Region: "us-east-1", BearerToken: confSecret()}), nil
		}},
		hostileTarget{"googlevertex/anthropic", func(u string) (p provider.Provider, err error) {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("constructor panic: %v", r)
				}
			}()
			return vertexanthropic.New(vertexanthropic.Options{BaseURL: u, Project: "p", Location: "l", AuthToken: func(context.Context) (string, error) { return confSecret(), nil }}), nil
		}},
	)
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

// Every provider constructor (the directory table plus the sub-package
// constructors), built with each hostile base URL.
func TestNoProviderConstructorPanicsOnAHostileBaseURL(t *testing.T) {
	env := sweepHermetic(t)
	env.rec.refuseUnaddressable = true
	built, called := 0, 0
	problems := map[string][]string{}
	for _, tg := range hostileTargets() {
		env.setEnv(t, tg.name, true)
		for _, u := range hostileBaseURLs {
			env.rec.reset()
			p, err := tg.build(u)
			if err != nil {
				if strings.HasPrefix(err.Error(), "constructor panic") {
					t.Errorf("%s: the constructor panicked on the base URL %q: %v", tg.name, u, err)
				}
				if hostileValidators[tg.name] && !isBaseURLArgError(err) {
					problems[tg.name] = append(problems[tg.name], fmt.Sprintf("base URL %q: constructor error %.120v is not an InvalidArgumentError on baseURL", u, err))
				}
				continue
			}
			built++
			for _, kind := range confKinds {
				m := confModel(p, tg.name, kind)
				if m == nil {
					continue
				}
				called++
				pnc, err := hostileCall(m)
				if pnc != "" {
					t.Errorf("%s/%s: a request with the base URL %q panicked: %s", tg.name, kind, u, pnc)
				}
				if err == nil {
					problems[tg.name] = append(problems[tg.name], fmt.Sprintf("%s: a request with the base URL %q succeeded", kind, u))
				} else if hostileValidators[tg.name] && !isBaseURLArgError(err) {
					problems[tg.name] = append(problems[tg.name], fmt.Sprintf("%s: base URL %q: error %.120v is not an InvalidArgumentError on baseURL", kind, u, err))
				}
			}
			if n := env.rec.count(); n != 0 {
				problems[tg.name] = append(problems[tg.name], fmt.Sprintf("base URL %q: %d request(s) were sent", u, n))
			}
		}
	}
	checkHostileProblems(t, problems)
	if built < 100 || called < 100 {
		t.Errorf("vacuous: %d providers built and %d model calls", built, called)
	}
	t.Logf("%d constructors x %d hostile base URLs: %d built, %d model calls; %d providers still unvalidated (hostileUnvalidated)", len(hostileTargets()), len(hostileBaseURLs), built, called, len(hostileUnvalidated))
}

// checkHostileProblems fails a validator with any problem, and a provider that is
// neither a validator nor listed in hostileUnvalidated; a listed row without a
// problem is stale.
func checkHostileProblems(t *testing.T, problems map[string][]string) {
	t.Helper()
	names := map[string]bool{}
	for _, tg := range hostileTargets() {
		names[tg.name] = true
	}
	for name := range hostileValidators {
		if !names[name] {
			t.Errorf("hostileValidators row %q matches no constructor", name)
		}
	}
	for name, why := range hostileUnvalidated {
		if !names[name] {
			t.Errorf("hostileUnvalidated row %q matches no constructor", name)
		} else if len(problems[name]) == 0 {
			t.Errorf("%s no longer sends a request for a hostile base URL: remove its hostileUnvalidated row (%s)", name, why)
		}
	}
	for name, ps := range problems {
		if _, listed := hostileUnvalidated[name]; listed && !hostileValidators[name] {
			continue
		}
		for _, p := range ps {
			t.Errorf("%s: %s", name, p)
		}
	}
}

// The same over every registered deserialiser (all model kinds): a stored config
// whose every endpoint field is hostile.
func TestNoDeserialiserPanicsOnAHostileBaseURL(t *testing.T) {
	env := sweepHermetic(t)
	env.rec.refuseUnaddressable = true
	type kindFns struct {
		keys    func() []string
		restore func(provider.SerializedModel) (interface{}, error)
	}
	kinds := map[string]kindFns{
		"language":  {provider.RegisteredModelDeserializerKeys, func(s provider.SerializedModel) (interface{}, error) { return provider.DeserializeModel(s) }},
		"embedding": {provider.RegisteredEmbeddingModelDeserializerKeys, func(s provider.SerializedModel) (interface{}, error) { return provider.DeserializeEmbeddingModel(s) }},
		"image":     {provider.RegisteredImageModelDeserializerKeys, func(s provider.SerializedModel) (interface{}, error) { return provider.DeserializeImageModel(s) }},
		"video":     {provider.RegisteredVideoModelDeserializerKeys, func(s provider.SerializedModel) (interface{}, error) { return provider.DeserializeVideoModel(s) }},
		"speech":    {provider.RegisteredSpeechModelDeserializerKeys, func(s provider.SerializedModel) (interface{}, error) { return provider.DeserializeSpeechModel(s) }},
		"transcription": {provider.RegisteredTranscriptionModelDeserializerKeys, func(s provider.SerializedModel) (interface{}, error) {
			return provider.DeserializeTranscriptionModel(s)
		}},
		"decision": {provider.RegisteredDecisionModelDeserializerKeys, func(s provider.SerializedModel) (interface{}, error) { return provider.DeserializeDecisionModel(s) }},
		"speech-translation": {provider.RegisteredSpeechTranslationModelDeserializerKeys, func(s provider.SerializedModel) (interface{}, error) {
			return provider.DeserializeSpeechTranslationModel(s)
		}},
		"extraction": {provider.RegisteredExtractionModelDeserializerKeys, func(s provider.SerializedModel) (interface{}, error) { return provider.DeserializeExtractionModel(s) }},
	}
	names := make([]string, 0, len(kinds))
	for k := range kinds {
		names = append(names, k)
	}
	sort.Strings(names)
	sweepHostIdx.once.Do(sweepBuildHostIndex)
	problems := map[string][]string{}
	restored, called, rows := 0, 0, 0
	for _, kind := range names {
		fns := kinds[kind]
		for _, key := range fns.keys() {
			env.setEnv(t, key, true)
			dir := sweepDirOf(key, sweepHostIdx.dirs)
			for _, u := range hostileBaseURLs {
				rows++
				env.rec.reset()
				var m interface{}
				var err error
				pnc, hang := confGuard("deserialise", 8*time.Second, func() {
					m, err = fns.restore(provider.SerializedModel{Provider: key, ModelID: sweepModelID(kind, key), Config: sweepSeedFor(key, u)})
				})
				if pnc != "" || hang != "" {
					t.Errorf("%s/%s: restoring from the base URL %q: panic or hang: %s%s", kind, key, u, pnc, hang)
					continue
				}
				if err == nil && !confIsNil(m) {
					restored++
					switch m.(type) {
					case provider.LanguageModel, provider.EmbeddingModel, provider.ImageModel, provider.SpeechModel,
						provider.TranscriptionModel, provider.VideoModelV3, provider.DecisionModel:
						called++
						cpnc, callErr := hostileCall(m)
						if cpnc != "" {
							t.Errorf("%s/%s: a request with the base URL %q panicked: %s", kind, key, u, cpnc)
						}
						if callErr == nil {
							problems[dir] = append(problems[dir], fmt.Sprintf("%s/%s: a request with the base URL %q succeeded", kind, key, u))
						}
					}
				}
				if n := env.rec.count(); n != 0 {
					problems[dir] = append(problems[dir], fmt.Sprintf("%s/%s: base URL %q: %d request(s) were sent", kind, key, u, n))
				}
			}
		}
	}
	// The directory of a key is the provider that owns it (sweepDirOf); a stale
	// hostileUnvalidated row is reported by the constructor test, so only the
	// providers that are clean are held to it here.
	for dir, ps := range problems {
		if _, listed := hostileUnvalidated[dir]; listed && !hostileValidators[dir] {
			continue
		}
		for _, p := range ps {
			t.Errorf("%s: %s", dir, p)
		}
	}
	if rows < 1000 || restored == 0 || called == 0 {
		t.Errorf("vacuous: %d rows, %d restored, %d called", rows, restored, called)
	}
	t.Logf("%d deserialiser rows over %d hostile base URLs: %d restored, %d model calls", rows, len(hostileBaseURLs), restored, called)
}
