// Package provider's serialization helpers (this file) are the Go
// equivalent of TS's [WORKFLOW_SERIALIZE]/[WORKFLOW_DESERIALIZE] symbols on
// each LanguageModelV3/ImageModelV4/VideoModelV3/SpeechModelV4/
// TranscriptionModelV4/EmbeddingModelV4/Experimental_DecisionModelV4
// implementation: every serializable model in this SDK exposes a
// Serialize() (or SerializeStrict()) method, and every provider package
// registers a matching deserializer factory in its own init() via
// RegisterModelDeserializer / RegisterImageModelDeserializer / etc.
//
// Unlike TS, where @workflow/serde wires these symbols into
// packages/workflow's durable step/state persistence automatically (any
// model value that crosses a step boundary is transparently
// serialized/deserialized by the workflow runtime), Go's pkg/workflow and
// pkg/ai packages do not call SerializeModel/DeserializeModel (or their
// typed counterparts) on your behalf anywhere in this SDK. There is no
// equivalent "serde" layer watching for model values. An application that
// wants to persist a model across a workflow step, queue message, or any
// other durability boundary must call provider.SerializeModel(model) (or
// SerializeImageModel/SerializeVideoModel/SerializeSpeechModel/
// SerializeSpeechTranslationModel/SerializeTranscriptionModel/
// SerializeEmbeddingModel/SerializeDecisionModel, matching the model's
// kind) itself before persisting the result, and the corresponding
// DeserializeModel/Deserialize<Kind>Model function itself after loading it
// back -- both are ordinary, explicitly-called functions, not framework
// plumbing.
//
// # What SerializableConfig drops (the spec, fixed in round 105)
//
// SerializableConfig keeps what TS serializeModelOptions keeps (JSON-like
// values, nested structs, maps and slices) minus credentials. The rules fall in
// three classes, and changes to this file are judged against them, not against
// new hypothetical placements.
//
// GUARANTEED (never serialized, at every depth; a miss is a security defect):
//
//  1. A value under a credential-named struct field, JSON tag, map key, header
//     name or query parameter name (apiKey, token, password, secret,
//     credentials, Authorization, X-Api-Key, Cookie, X-<name>-Key, key / sig in
//     a header, query or params container). A struct field whose Go name and
//     JSON name both start with "auth" and differ is judged by its JSON name,
//     like a map key of that spelling (Auth `json:"authMode"` is kept). A
//     bool or a number under a credential-looking name (NoAPIKey,
//     budget_tokens, a numeric field named Password) is a setting and is
//     kept; the names the field / header rule matches first (APIKey /
//     apiKey, AccessToken, AuthToken, SessionToken (Go or camel case),
//     AWSAccessKeyID, any name containing secret, Authorization,
//     Proxy-Authorization, Cookie, Set-Cookie, X-Api-Key, Api-Key,
//     X-Goog-Api-Key, X-<name>-Key, a hyphenated -token or -api-key name)
//     drop their value whatever its type.
//  2. A string that is a known secret shape, from this closed list
//     (credentialValuePatterns, isCredentialValue): a JWT (eyJ and two
//     more dot-separated base64url segments); an AWS access key id (AKIA,
//     ASIA, AGPA, AIDA, AROA, ANPA, ANVA or APKA and 16 upper-case letters or
//     digits); sk- and 20 or more token characters (OpenAI, Anthropic
//     sk-ant-); sk_, rk_ or pk_, then live_ or test_, and 10 or more letters
//     or digits (Stripe); ghp_, gho_, ghu_, ghs_ or ghr_ and 30 or more, or
//     github_pat_ and 30 or more (GitHub); xoxa-, xoxb-, xoxp-, xoxr- or
//     xoxs- and 10 or more (Slack); AIza and 35 (Google API key); glpat- and
//     20 or more (GitLab); hf_ and 30 or more (Hugging Face); a PEM block
//     (-----BEGIN ); or an auth scheme plus its token (Bearer / Basic /
//     Negotiate / NTLM and one token: a word of six or more token characters
//     that is not a plain word, and any run of 20 or more letters; Digest with
//     response= or username=; AWS4-HMAC-SHA256 with Credential= or
//     Signature=). The auth scheme shapes are matched on the whole string; a
//     PEM block is found anywhere in longer text, and the JWT, AWS key id and
//     key-prefix shapes are found inside longer text when they follow a
//     character that is not a letter, digit, _ or -. Keys of other providers (for example gsk_, fw_, vck_,
//     r8_, xai-, pplx-) are not recognised by shape, because several collide
//     with model IDs, and are dropped by the field / header / key name rule
//     (class 1), which is where built-in configs hold them.
//  3. User info, or a credential-named query, path or fragment parameter, in
//     any URL, whole-string or embedded: a scheme URL anywhere in a string, a
//     URL nested in another or joined to one without a space, a
//     scheme-relative reference (//user:pw@host, //user@host, any length) and
//     a relative reference with a credential query (/v1?key=...). The user
//     info and the parameter are stripped in place; the string is dropped
//     when such a URL does not parse.
//
// BEST EFFORT (defense in depth, no guarantee; a miss is at most low):
//
//   - A header line or NAME=value assignment of a credential name inside a
//     longer free-text string under a neutral name: under the standard
//     credential headers (Authorization, Proxy-Authorization, X-Api-Key,
//     Api-Key, X-Goog-Api-Key, Cookie, Set-Cookie) any one- or two-word value
//     ("Authorization: Token abc", any scheme) and the whole header line (a
//     Digest line with response= after a comma); under other credential names
//     one token, a quoted value, or a scheme plus a token.
//   - The value of a {name, value} pair whose name is a credential (a bare
//     "key" only for a token-like value).
//   - A bare user:password@host without a scheme or "//" (a password of three
//     or more characters; "a:b@c" and "10:30@home" are labels).
//
// LOSS (an ordinary value dropped): a value a built-in provider config field
// holds in documented use (base URLs, model IDs, regions, User-Agent and other
// non-credential headers, labels) dropped is a medium defect, other ordinary
// data low. A best-effort rule yields to an ordinary value ("Basic plan",
// "auth: none", "Password: at least 8 characters", "X-Cache-Key: user
// profile", "temperature=0.2, auth_mode=x"). A guaranteed rule wins over a
// loss, and these losses are accepted: a whole string that is a scheme word and
// one token-like word ("Basic internationalization"); any value under a name
// that matches a credential pattern (X-Cache-Key, Refresh-Token) in a header
// map or as a field name. Scope: a flagged list element or nested-map string
// member drops only itself, a dropped struct field or top-level entry only
// itself; a container that is not plain data (a function, a cycle, too deep)
// is dropped whole.

package provider

import (
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/credname"
	"math"
	"net/url"
	"reflect"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// SerializedModel is the JSON-friendly representation of a provider model used
// across workflow boundaries.
type SerializedModel struct {
	Provider string                 `json:"provider"`
	ModelID  string                 `json:"modelId"`
	Config   map[string]interface{} `json:"config,omitempty"`
}

// SerializableModel is implemented by models that can be restored across
// workflow boundaries.
type SerializableModel interface {
	Serialize() SerializedModel
}

// SerializableModelStrict is implemented by models whose serialization can
// fail -- e.g. an Open Responses model with registered extension codecs
// cannot be serialized across workflow boundaries, since the codecs
// themselves (functions) cannot be reconstructed from JSON. This mirrors
// the TS SDK's `static [WORKFLOW_SERIALIZE]` throwing a SerializationError.
// SerializeModel prefers this interface over SerializableModel when a model
// implements both.
type SerializableModelStrict interface {
	SerializeStrict() (SerializedModel, error)
}

// ModelDeserializer reconstructs a language model from its serialized form.
type ModelDeserializer func(SerializedModel) (LanguageModel, error)

var (
	modelDeserializersMu sync.RWMutex
	modelDeserializers   = map[string]ModelDeserializer{}
)

// RegisterModelDeserializer registers a model factory for DeserializeModel.
func RegisterModelDeserializer(providerName string, fn ModelDeserializer) {
	modelDeserializersMu.Lock()
	defer modelDeserializersMu.Unlock()
	modelDeserializers[providerName] = fn
}

// RegisteredModelDeserializerKeys returns every provider name currently
// registered with RegisterModelDeserializer. Exposed so tests (and callers
// building an introspection UI) can enumerate what DeserializeModel accepts
// without reaching into package-private state; used by
// pkg/providers/serialization_registry_test.go's permanent
// registry-wide round-trip check.
func RegisteredModelDeserializerKeys() []string {
	modelDeserializersMu.RLock()
	defer modelDeserializersMu.RUnlock()
	keys := make([]string, 0, len(modelDeserializers))
	for k := range modelDeserializers {
		keys = append(keys, k)
	}
	return keys
}

// DeserializeModel reconstructs a serialized language model using a registered
// provider factory.
func DeserializeModel(serialized SerializedModel) (LanguageModel, error) {
	modelDeserializersMu.RLock()
	fn := modelDeserializers[serialized.Provider]
	modelDeserializersMu.RUnlock()
	if fn == nil {
		return nil, fmt.Errorf("provider: no model deserializer registered for %q", serialized.Provider)
	}
	return fn(serialized)
}

// SerializeModel returns a JSON-friendly serialized model representation.
func SerializeModel(model LanguageModel) (SerializedModel, error) {
	if model == nil {
		return SerializedModel{}, providererrors.NewSerializationError("provider: model is nil", nil)
	}
	if strict, ok := model.(SerializableModelStrict); ok {
		serialized, err := strict.SerializeStrict()
		if err != nil {
			return SerializedModel{}, err
		}
		if serialized.Config == nil {
			serialized.Config = map[string]interface{}{}
		}
		return serialized, nil
	}
	serializable, ok := model.(SerializableModel)
	if !ok {
		return SerializedModel{}, providererrors.NewSerializationError(
			fmt.Sprintf("provider: model %q from provider %q is not serializable", model.ModelID(), model.Provider()),
			nil,
		)
	}
	serialized := serializable.Serialize()
	if serialized.Config == nil {
		serialized.Config = map[string]interface{}{}
	}
	return serialized, nil
}

// -----------------------------------------------------------------------
// Non-language model kinds (image, video, speech, transcription,
// embedding, decision).
//
// Language models use the LanguageModel-specific SerializeModel /
// DeserializeModel / RegisterModelDeserializer above. Every other model
// kind shares the generic plumbing below, since the SerializableModel /
// SerializableModelStrict contract (a bare "Serialize() SerializedModel"
// method) has no model-kind-specific shape -- it only needs Provider()
// and ModelID() to produce a useful error. Mirrors the TypeScript SDK,
// where ImageModelV4, VideoModelV3/V4, SpeechModelV4, TranscriptionModelV4,
// EmbeddingModelV4, and Experimental_DecisionModelV4 implementations all
// carry the same [WORKFLOW_SERIALIZE]/[WORKFLOW_DESERIALIZE] contract as
// LanguageModelV3.
type typedModelDeserializer[M any] func(SerializedModel) (M, error)

type typedModelRegistry[M any] struct {
	mu  sync.RWMutex
	fns map[string]typedModelDeserializer[M]
}

func newTypedModelRegistry[M any]() *typedModelRegistry[M] {
	return &typedModelRegistry[M]{fns: map[string]typedModelDeserializer[M]{}}
}

func (r *typedModelRegistry[M]) register(providerName string, fn typedModelDeserializer[M]) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fns[providerName] = fn
}

func (r *typedModelRegistry[M]) deserialize(kind string, serialized SerializedModel) (M, error) {
	r.mu.RLock()
	fn := r.fns[serialized.Provider]
	r.mu.RUnlock()
	var zero M
	if fn == nil {
		return zero, fmt.Errorf("provider: no %s model deserializer registered for %q", kind, serialized.Provider)
	}
	return fn(serialized)
}

// keys returns every provider name currently registered on this registry.
// See RegisteredModelDeserializerKeys's doc comment for why this exists.
func (r *typedModelRegistry[M]) keys() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	keys := make([]string, 0, len(r.fns))
	for k := range r.fns {
		keys = append(keys, k)
	}
	return keys
}

// serializableModelMetadata is the minimal shape serializeTypedModel needs
// to produce a useful error when a model doesn't implement
// SerializableModel/SerializableModelStrict. Every model kind interface
// (ImageModel, VideoModelV3, SpeechModel, TranscriptionModel,
// EmbeddingModel, DecisionModel) already satisfies this structurally.
type serializableModelMetadata interface {
	Provider() string
	ModelID() string
}

// serializeTypedModel implements the shared Serialize() dispatch (prefer
// SerializableModelStrict, fall back to SerializableModel) for any model
// kind.
func serializeTypedModel(model serializableModelMetadata) (SerializedModel, error) {
	if strict, ok := model.(SerializableModelStrict); ok {
		serialized, err := strict.SerializeStrict()
		if err != nil {
			return SerializedModel{}, err
		}
		if serialized.Config == nil {
			serialized.Config = map[string]interface{}{}
		}
		return serialized, nil
	}
	if serializable, ok := model.(SerializableModel); ok {
		serialized := serializable.Serialize()
		if serialized.Config == nil {
			serialized.Config = map[string]interface{}{}
		}
		return serialized, nil
	}
	return SerializedModel{}, providererrors.NewSerializationError(
		fmt.Sprintf("provider: model %q from provider %q is not serializable", model.ModelID(), model.Provider()),
		nil,
	)
}

var imageModelDeserializers = newTypedModelRegistry[ImageModel]()

// RegisterImageModelDeserializer registers a model factory for
// DeserializeImageModel.
func RegisterImageModelDeserializer(providerName string, fn func(SerializedModel) (ImageModel, error)) {
	imageModelDeserializers.register(providerName, fn)
}

// DeserializeImageModel reconstructs a serialized image model using a
// registered provider factory.
func DeserializeImageModel(serialized SerializedModel) (ImageModel, error) {
	return imageModelDeserializers.deserialize("image", serialized)
}

// RegisteredImageModelDeserializerKeys returns every provider name
// currently registered with RegisterImageModelDeserializer. See
// RegisteredModelDeserializerKeys's doc comment.
func RegisteredImageModelDeserializerKeys() []string {
	return imageModelDeserializers.keys()
}

// SerializeImageModel returns a JSON-friendly serialized image model
// representation.
func SerializeImageModel(model ImageModel) (SerializedModel, error) {
	if model == nil {
		return SerializedModel{}, providererrors.NewSerializationError("provider: model is nil", nil)
	}
	return serializeTypedModel(model)
}

var videoModelDeserializers = newTypedModelRegistry[VideoModelV3]()

// RegisterVideoModelDeserializer registers a model factory for
// DeserializeVideoModel.
func RegisterVideoModelDeserializer(providerName string, fn func(SerializedModel) (VideoModelV3, error)) {
	videoModelDeserializers.register(providerName, fn)
}

// DeserializeVideoModel reconstructs a serialized video model using a
// registered provider factory.
func DeserializeVideoModel(serialized SerializedModel) (VideoModelV3, error) {
	return videoModelDeserializers.deserialize("video", serialized)
}

// RegisteredVideoModelDeserializerKeys returns every provider name
// currently registered with RegisterVideoModelDeserializer. See
// RegisteredModelDeserializerKeys's doc comment.
func RegisteredVideoModelDeserializerKeys() []string {
	return videoModelDeserializers.keys()
}

// SerializeVideoModel returns a JSON-friendly serialized video model
// representation.
func SerializeVideoModel(model VideoModelV3) (SerializedModel, error) {
	if model == nil {
		return SerializedModel{}, providererrors.NewSerializationError("provider: model is nil", nil)
	}
	return serializeTypedModel(model)
}

var speechModelDeserializers = newTypedModelRegistry[SpeechModel]()

// RegisterSpeechModelDeserializer registers a model factory for
// DeserializeSpeechModel.
func RegisterSpeechModelDeserializer(providerName string, fn func(SerializedModel) (SpeechModel, error)) {
	speechModelDeserializers.register(providerName, fn)
}

// DeserializeSpeechModel reconstructs a serialized speech model using a
// registered provider factory.
func DeserializeSpeechModel(serialized SerializedModel) (SpeechModel, error) {
	return speechModelDeserializers.deserialize("speech", serialized)
}

// RegisteredSpeechModelDeserializerKeys returns every provider name
// currently registered with RegisterSpeechModelDeserializer. See
// RegisteredModelDeserializerKeys's doc comment.
func RegisteredSpeechModelDeserializerKeys() []string {
	return speechModelDeserializers.keys()
}

// SerializeSpeechModel returns a JSON-friendly serialized speech model
// representation.
func SerializeSpeechModel(model SpeechModel) (SerializedModel, error) {
	if model == nil {
		return SerializedModel{}, providererrors.NewSerializationError("provider: model is nil", nil)
	}
	return serializeTypedModel(model)
}

var transcriptionModelDeserializers = newTypedModelRegistry[TranscriptionModel]()

// RegisterTranscriptionModelDeserializer registers a model factory for
// DeserializeTranscriptionModel.
func RegisterTranscriptionModelDeserializer(providerName string, fn func(SerializedModel) (TranscriptionModel, error)) {
	transcriptionModelDeserializers.register(providerName, fn)
}

// DeserializeTranscriptionModel reconstructs a serialized transcription
// model using a registered provider factory.
func DeserializeTranscriptionModel(serialized SerializedModel) (TranscriptionModel, error) {
	return transcriptionModelDeserializers.deserialize("transcription", serialized)
}

// RegisteredTranscriptionModelDeserializerKeys returns every provider name
// currently registered with RegisterTranscriptionModelDeserializer. See
// RegisteredModelDeserializerKeys's doc comment.
func RegisteredTranscriptionModelDeserializerKeys() []string {
	return transcriptionModelDeserializers.keys()
}

// SerializeTranscriptionModel returns a JSON-friendly serialized
// transcription model representation.
func SerializeTranscriptionModel(model TranscriptionModel) (SerializedModel, error) {
	if model == nil {
		return SerializedModel{}, providererrors.NewSerializationError("provider: model is nil", nil)
	}
	return serializeTypedModel(model)
}

var embeddingModelDeserializers = newTypedModelRegistry[EmbeddingModel]()

// RegisterEmbeddingModelDeserializer registers a model factory for
// DeserializeEmbeddingModel.
func RegisterEmbeddingModelDeserializer(providerName string, fn func(SerializedModel) (EmbeddingModel, error)) {
	embeddingModelDeserializers.register(providerName, fn)
}

// DeserializeEmbeddingModel reconstructs a serialized embedding model using
// a registered provider factory.
func DeserializeEmbeddingModel(serialized SerializedModel) (EmbeddingModel, error) {
	return embeddingModelDeserializers.deserialize("embedding", serialized)
}

// RegisteredEmbeddingModelDeserializerKeys returns every provider name
// currently registered with RegisterEmbeddingModelDeserializer. See
// RegisteredModelDeserializerKeys's doc comment.
func RegisteredEmbeddingModelDeserializerKeys() []string {
	return embeddingModelDeserializers.keys()
}

// SerializeEmbeddingModel returns a JSON-friendly serialized embedding
// model representation.
func SerializeEmbeddingModel(model EmbeddingModel) (SerializedModel, error) {
	if model == nil {
		return SerializedModel{}, providererrors.NewSerializationError("provider: model is nil", nil)
	}
	return serializeTypedModel(model)
}

var speechTranslationModelDeserializers = newTypedModelRegistry[SpeechTranslationModel]()

// RegisterSpeechTranslationModelDeserializer registers a model factory for
// DeserializeSpeechTranslationModel.
func RegisterSpeechTranslationModelDeserializer(providerName string, fn func(SerializedModel) (SpeechTranslationModel, error)) {
	speechTranslationModelDeserializers.register(providerName, fn)
}

// DeserializeSpeechTranslationModel reconstructs a serialized speech
// translation model using a registered provider factory.
func DeserializeSpeechTranslationModel(serialized SerializedModel) (SpeechTranslationModel, error) {
	return speechTranslationModelDeserializers.deserialize("speech translation", serialized)
}

// RegisteredSpeechTranslationModelDeserializerKeys returns every provider
// name currently registered with RegisterSpeechTranslationModelDeserializer.
// See RegisteredModelDeserializerKeys's doc comment.
func RegisteredSpeechTranslationModelDeserializerKeys() []string {
	return speechTranslationModelDeserializers.keys()
}

// SerializeSpeechTranslationModel returns a JSON-friendly serialized speech
// translation model representation. Mirrors TS
// GoogleSpeechTranslationModel/OpenAISpeechTranslationModel
// [WORKFLOW_SERIALIZE].
func SerializeSpeechTranslationModel(model SpeechTranslationModel) (SerializedModel, error) {
	if model == nil {
		return SerializedModel{}, providererrors.NewSerializationError("provider: model is nil", nil)
	}
	return serializeTypedModel(model)
}

var decisionModelDeserializers = newTypedModelRegistry[DecisionModel]()

// RegisterDecisionModelDeserializer registers a model factory for
// DeserializeDecisionModel.
func RegisterDecisionModelDeserializer(providerName string, fn func(SerializedModel) (DecisionModel, error)) {
	decisionModelDeserializers.register(providerName, fn)
}

// DeserializeDecisionModel reconstructs a serialized decision model
// using a registered provider factory.
func DeserializeDecisionModel(serialized SerializedModel) (DecisionModel, error) {
	return decisionModelDeserializers.deserialize("decision", serialized)
}

// RegisteredDecisionModelDeserializerKeys returns every provider name
// currently registered with RegisterDecisionModelDeserializer. See
// RegisteredModelDeserializerKeys's doc comment.
func RegisteredDecisionModelDeserializerKeys() []string {
	return decisionModelDeserializers.keys()
}

// SerializeDecisionModel returns a JSON-friendly serialized decision
// model representation.
func SerializeDecisionModel(model DecisionModel) (SerializedModel, error) {
	if model == nil {
		return SerializedModel{}, providererrors.NewSerializationError("provider: model is nil", nil)
	}
	return serializeTypedModel(model)
}

var extractionModelDeserializers = newTypedModelRegistry[ExtractionModel]()

// RegisterExtractionModelDeserializer registers a model factory for
// DeserializeExtractionModel.
func RegisterExtractionModelDeserializer(providerName string, fn func(SerializedModel) (ExtractionModel, error)) {
	extractionModelDeserializers.register(providerName, fn)
}

// DeserializeExtractionModel reconstructs a serialized extraction model
// using a registered provider factory.
func DeserializeExtractionModel(serialized SerializedModel) (ExtractionModel, error) {
	return extractionModelDeserializers.deserialize("extraction", serialized)
}

// RegisteredExtractionModelDeserializerKeys returns every provider name
// currently registered with RegisterExtractionModelDeserializer. See
// RegisteredModelDeserializerKeys's doc comment.
func RegisteredExtractionModelDeserializerKeys() []string {
	return extractionModelDeserializers.keys()
}

// SerializeExtractionModel returns a JSON-friendly serialized extraction
// model representation.
func SerializeExtractionModel(model ExtractionModel) (SerializedModel, error) {
	if model == nil {
		return SerializedModel{}, providererrors.NewSerializationError("provider: model is nil", nil)
	}
	return serializeTypedModel(model)
}

// SerializableConfig returns a JSON-compatible copy of config for workflow
// boundaries. It mirrors the TypeScript SDK's serializeModelOptions behavior:
// JSON-serializable values, including static headers, are preserved while
// functions and other non-serializable values are omitted. Nested structs, maps
// and slices are kept (TS keeps nested plain objects) and filtered with the
// same rules as the top level; a nested struct holding a function, and
// standard library or self-marshaling struct types, are dropped. Go drops more
// than TS: at every depth it never serializes a value under a credential-named
// field, header, query parameter or map key, a string that is a known secret
// shape (JWT, provider key prefixes, PEM, an auth scheme plus its token), or
// user info and credential parameters of any URL, whole-string or embedded.
// Header lines and assignments inside free text are dropped on a best-effort
// basis only, and an ordinary value wins there: it is not a general secret
// scanner, so a secret under a harmless name with a harmless shape travels.
// The full spec (GUARANTEED, BEST EFFORT, LOSS) is in this file's header
// comment.
func SerializableConfig(config interface{}) map[string]interface{} {
	out, _ := SerializableConfigChecked(config)
	return out
}

// ErrConfigTooShared reports a config whose maps, slices or pointers are
// shared by so many paths that its serialized form would repeat them more than
// the budget (a Go-built "ladder": every level holds the level below twice).
var ErrConfigTooShared = errors.New("provider: config repeats shared containers too many times to serialize")

// SerializableConfigChecked is SerializableConfig that also reports why a
// config was dropped when it repeats shared containers past the budget
// (ErrConfigTooShared). In that case the result is nil: the whole config is
// dropped, never a random part of it. A large plain config is never dropped
// for its size.
func SerializableConfigChecked(config interface{}) (map[string]interface{}, error) {
	s := &configSanitizer{visiting: map[configVisit]bool{}, budget: cycleguard.NewBudget(maxConfigWork)}
	sanitized, ok := s.sanitize(reflect.ValueOf(config), "", true)
	if s.budget.Exceeded() {
		// the check at the entry of a value comes before the work after it is
		// counted: the last values (a map key, a skipped nil) can be the ones
		// that pass the budget
		s.tooShared = true
	}
	if s.tooShared {
		return nil, ErrConfigTooShared
	}
	if !ok || sanitized == nil {
		return nil, nil
	}
	if s.reused {
		sanitized = unshareConfigValue(sanitized, map[uintptr]bool{})
	}
	out, ok := sanitized.(map[string]interface{})
	if !ok || len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

const (
	// maxConfigDepth bounds the nesting of a serialized config; a deeper (or
	// cyclic) value is dropped instead of overflowing the stack.
	maxConfigDepth = 64
	// maxConfigDerefs bounds a chain of pointers / interfaces (a pointer to
	// an interface holding itself never ends).
	maxConfigDerefs = 64
)

// maxConfigWork is the work (values sanitized)
// one SerializableConfig call may spend inside containers the config
// re-enters (see cycleguard.Budget); past it the config is dropped
// (ErrConfigTooShared). A plain config of any size never re-enters a
// container, so it is never dropped. It bounds the memory of a failing call.
var maxConfigWork = cycleguard.WorkLimit

// configByteShift is the size of a unit of text for the sanitizer: 16 bytes.
// The credential scan of a string costs about 50 ns a byte, a copied value
// about 800 ns, so a unit of text is smaller here than for a writer
// (cycleguard.WorkBytes: 64 bytes) to keep a rejected call near the time of a
// ladder of small values (3 s) instead of minutes.
const configByteShift = 4

// sanitizeBudget counts the value (and the container it holds) the sanitizer
// is about to enter; it reports whether the config is over budget.
func (s *configSanitizer) sanitizeBudget(value reflect.Value) (cycleguard.BudgetToken, bool) {
	if s.tooShared {
		return cycleguard.BudgetToken{}, true
	}
	s.budget.Work(1)
	// EnterValue takes an interface value for what it holds: the pointer, map or
	// slice, or the box of a struct or array value (never another interface)
	tok := s.budget.EnterValue(value)
	if s.budget.Exceeded() {
		s.tooShared = true
		s.budget.Leave(tok)
		return cycleguard.BudgetToken{}, true
	}
	return tok, false
}

// configVisit identifies a map or slice on the current path, to detect a value
// that contains itself.
type configVisit struct {
	ptr uintptr
	typ reflect.Type
	n   int
}

type configSanitizer struct {
	visiting map[configVisit]bool
	depth    int
	// budget counts the values sanitized and the containers re-entered: a
	// value that shares one container by many paths (a Go caller can build
	// one) is sanitized once per path, 2^k values.
	budget    *cycleguard.Budget
	toks      []cycleguard.BudgetToken // open tokens of derefTrackedConfigValue chains
	tooShared bool
	// reused is set when the memo answered a re-visit: the result then
	// shares containers and is unshared before it is returned.
	reused bool
	// cuts counts the values dropped because of the path (a cycle, the depth
	// bound): a visit that made one depends on its ancestors and is not
	// remembered by the budget.
	cuts int
	// behavior is set when a non-nil function or channel is met inside the
	// value being sanitized; collectStructFields reads it per field.
	behavior bool
}

// derefConfigValue unwraps pointers and interfaces. ok is false for a nil or
// an endless chain.
func derefConfigValue(v reflect.Value) (reflect.Value, bool) {
	for i := 0; ; i++ {
		if !v.IsValid() {
			return v, false
		}
		if v.Kind() != reflect.Interface && v.Kind() != reflect.Pointer {
			return v, true
		}
		if v.IsNil() || i >= maxConfigDerefs {
			return v, false
		}
		v = v.Elem()
	}
}

// derefTrackedConfigValue is derefConfigValue that also marks every pointer on
// the way as being visited, so a struct that reaches itself through a pointer
// is dropped instead of followed forever. release must always be called.
//
// It also enters, with the budget, every container and box the chain passes
// after the first one (sanitizeBudget entered that): a pointer to an interface
// that holds a map, a slice, a pointer or a struct value, or a pointer to a
// map or slice, is as much a container the value can share as the first one
// is; two such pointers to variables that hold one map, or to one box, are a
// re-entry. The chain ends over budget (ok false, s.tooShared set).
func (s *configSanitizer) derefTrackedConfigValue(v reflect.Value) (out reflect.Value, release func(), ok bool) {
	var marked []configVisit
	// the tokens live on the sanitizer's own stack (no allocation per call);
	// start is never reassigned, so the closure holds a copy of it
	start := len(s.toks)
	release = func() {
		for i := len(s.toks) - 1; i >= start; i-- {
			s.budget.Leave(s.toks[i])
		}
		s.toks = s.toks[:start]
		for _, k := range marked {
			delete(s.visiting, k)
		}
	}
	firstIsInterface := v.IsValid() && v.Kind() == reflect.Interface
	for i := 0; ; i++ {
		if !v.IsValid() {
			return v, release, false
		}
		if i >= 1 && (i != 1 || !firstIsInterface) {
			// i == 1 after an interface is what sanitizeBudget entered
			var tok cycleguard.BudgetToken
			if v.Kind() == reflect.Interface {
				tok = s.budget.EnterBox(v)
			} else {
				tok = s.budget.EnterValue(v)
			}
			if tok != (cycleguard.BudgetToken{}) { // an empty token needs no Leave
				s.toks = append(s.toks, tok)
			}
			if s.budget.Exceeded() {
				s.tooShared = true
				return v, release, false
			}
		}
		if v.Kind() != reflect.Interface && v.Kind() != reflect.Pointer {
			return v, release, true
		}
		if v.IsNil() || i >= maxConfigDerefs {
			return v, release, false
		}
		if v.Kind() == reflect.Pointer {
			key := configVisit{ptr: v.Pointer(), typ: v.Type(), n: -1}
			if s.visiting[key] {
				s.cuts++
				return v, release, false
			}
			s.visiting[key] = true
			marked = append(marked, key)
		}
		v = v.Elem()
	}
}

func (s *configSanitizer) sanitize(value reflect.Value, fieldName string, topLevel bool) (interface{}, bool) {
	tok, over := s.sanitizeBudget(value)
	if over {
		return nil, false
	}
	defer s.budget.Leave(tok)
	value, release, ok := s.derefTrackedConfigValue(value)
	defer release()
	if !ok {
		return nil, false
	}
	if isSensitiveConfigField(fieldName) || isSensitiveValueName(fieldName, value, notHeaders) {
		return nil, false
	}
	// redaction-rule: P3.nil-absent
	if (value.Kind() == reflect.Map || value.Kind() == reflect.Slice) && value.IsNil() {
		// A typed nil map or slice is absent (TS undefined), not an empty
		// container; inside a list or map isNilValue turns it into null.
		return nil, false
	}
	if !tok.Memoizable() {
		return s.sanitizeKind(value, fieldName, topLevel)
	}
	ctx, memo := configMemoContextOf(value, fieldName, topLevel)
	if !memo {
		return s.sanitizeKind(value, fieldName, topLevel)
	}
	// Ruling 43: a re-visit in the same context at no greater depth is
	// charged the work of the earlier visit and answered with its result
	// (shared: a config that is kept is unshared at the end,
	// unshareConfigValue, so a rejected one copies nothing); a clean visit
	// (no cut, the budget not exceeded) is remembered.
	if out, hit := s.budget.ReuseMatching(tok, cycleguard.MemoSerializableConfig, s.depth, func(o any) bool {
		m, ok := o.(configMemo)
		return ok && m.ctx == ctx
	}); hit {
		if s.budget.Exceeded() {
			s.tooShared = true
			return nil, false
		}
		m := out.(configMemo)
		if m.behavior {
			s.behavior = true
		}
		if !m.ok {
			return nil, false
		}
		s.reused = true
		return m.value, true
	}
	cuts, behavior := s.cuts, s.behavior
	s.behavior = false
	out, ok := s.sanitizeKind(value, fieldName, topLevel)
	met := s.behavior
	s.behavior = behavior || met
	if s.cuts == cuts && !s.tooShared {
		s.budget.Remember(tok, cycleguard.MemoSerializableConfig, s.depth, configMemo{ctx: ctx, value: out, ok: ok, behavior: met})
	}
	return out, ok
}

// configMemoContext is what the sanitized form of a container depends on
// besides the container itself: its kind, whether it is the top level, and
// the part of the name it is reached by that its rules read (the header
// class of a map or struct; the whole name of a list, whose elements keep
// it).
type configMemoContext struct {
	kind  reflect.Kind
	top   bool
	class headerKind
	name  string
}

func configMemoContextOf(value reflect.Value, fieldName string, topLevel bool) (configMemoContext, bool) {
	switch value.Kind() {
	case reflect.Map:
		if value.Type().Key().Kind() != reflect.String {
			return configMemoContext{}, false
		}
		return configMemoContext{kind: reflect.Map, top: topLevel, class: headerKindOfMap(value.Type(), fieldName)}, true
	case reflect.Slice, reflect.Array:
		if value.Type().Elem().Kind() == reflect.Uint8 {
			return configMemoContext{}, false
		}
		return configMemoContext{kind: value.Kind(), top: topLevel, name: fieldName}, true
	case reflect.Struct:
		return configMemoContext{kind: reflect.Struct, top: topLevel, class: headerKindOfName(fieldName)}, true
	}
	return configMemoContext{}, false
}

// configMemo is the budget memo entry of a sanitized container (ruling 43):
// the context it was sanitized in, its result, and whether a function or
// channel was met inside (the behavior flag the caller reads).
type configMemo struct {
	ctx      configMemoContext
	value    interface{}
	ok       bool
	behavior bool
}

// unshareConfigValue replaces every map or list that occurs a second time in
// v by a copy, so the result of SerializableConfig never shares a container
// between two places (the caller may change one). Its work is the size of the
// kept result, which the budget bounded.
func unshareConfigValue(v interface{}, seen map[uintptr]bool) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		p := reflect.ValueOf(x).Pointer()
		if seen[p] {
			return copyConfigValue(x)
		}
		seen[p] = true
		for k, e := range x {
			x[k] = unshareConfigValue(e, seen) // an existing key: allowed during range
		}
	case []interface{}:
		if len(x) == 0 {
			return x
		}
		p := reflect.ValueOf(x).Pointer()
		if seen[p] {
			return copyConfigValue(x)
		}
		seen[p] = true
		for i, e := range x {
			x[i] = unshareConfigValue(e, seen)
		}
	}
	return v
}

// copyConfigValue copies the maps and lists of a sanitized value.
func copyConfigValue(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(x))
		for k, e := range x {
			out[k] = copyConfigValue(e)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = copyConfigValue(e)
		}
		return out
	}
	return v
}

// sanitizeKind is the part of sanitize after the name checks: the value by
// its kind.
func (s *configSanitizer) sanitizeKind(value reflect.Value, fieldName string, topLevel bool) (interface{}, bool) {
	switch value.Kind() {
	// redaction-rule: P1.plain-data
	case reflect.Bool:
		return value.Bool(), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return value.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return value.Uint(), true
	case reflect.Float32, reflect.Float64:
		f := value.Float()
		// redaction-rule: L10.nan-inf
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, false
		}
		return f, true
	case reflect.String:
		s.budget.Work(value.Len() >> configByteShift) // the string is scanned for credentials on every visit
		return sanitizeConfigString(value.String(), fieldName)
	case reflect.Slice, reflect.Array:
		if value.Type().Elem().Kind() == reflect.Uint8 {
			// redaction-rule: L10.bytes
			// TS isJSONSerializable rejects a Uint8Array (not a plain
			// array); raw bytes (credential blobs, files) never travel.
			return nil, false
		}
		if !s.enter(value) {
			return nil, false
		}
		defer s.leave(value)
		items := make([]interface{}, 0, value.Len())
		for i := 0; i < value.Len(); i++ {
			elem := value.Index(i)
			if isNilValue(elem) {
				// TS isJSONSerializable accepts null / undefined elements.
				items = append(items, nil)
				continue
			}
			item, ok := s.sanitize(elem, fieldName, false) // elements keep the list's name (headers, urls)
			if !ok {
				if isStringConfigValue(elem) {
					// A flagged string (a credential, a header line) is left
					// out on its own: the other elements keep their order and
					// nothing else is lost.
					continue
				}
				return nil, false
			}
			items = append(items, item)
		}
		return items, true
	case reflect.Map:
		// redaction-rule: L10.non-string-key
		if value.Type().Key().Kind() != reflect.String {
			return nil, false
		}
		if !s.enter(value) {
			return nil, false
		}
		defer s.leave(value)
		// A map of strings (headers, query parameters, http.Header) is
		// checked with the header-name rules, and so is any map called
		// headers, query or params.
		headerLike := headerKindOfMap(value.Type(), fieldName)
		out := make(map[string]interface{}, value.Len())
		iter := value.MapRange()
		for iter.Next() {
			key := iter.Key().String()
			s.budget.Work(len(key) >> configByteShift)
			// redaction-rule: G1.map-key-name
			if isSensitiveConfigField(key) || isSensitiveValueName(key, iter.Value(), headerLike) {
				continue
			}
			// redaction-rule: G2.map-key-shape
			if !configKeyIsSafe(key) {
				continue // a map keyed by a credential (a token, a URL with user info)
			}
			// redaction-rule: G2.map-value-scheme
			if isCredentialValue(mapStringValue(iter.Value())) {
				continue
			}
			if !topLevel && isNilValue(iter.Value()) {
				out[key] = nil // a nested null is a serializable value in TS
				continue
			}
			item, ok := s.sanitize(iter.Value(), key, false)
			if !ok {
				if topLevel || isStringConfigValue(iter.Value()) {
					// A flagged string member is left out on its own; a
					// member that is not plain data (a function, a cycle)
					// still drops a nested map.
					continue
				}
				return nil, false
			}
			out[key] = item
		}
		dropCredentialPairValues(out)
		return out, true
	case reflect.Struct:
		return s.sanitizeStruct(value, fieldName, topLevel)
	default:
		switch value.Kind() {
		// redaction-rule: L10.func-chan
		case reflect.Func, reflect.Chan, reflect.UnsafePointer:
			if !value.IsNil() {
				s.behavior = true
			}
		}
		return nil, false
	}
}

// sanitizeStruct turns a struct into a map keyed by its JSON field names, with
// the same name, value and URL rules as every other value. A nested struct is
// plain data like a TS plain object; one that is not (a standard library type
// such as http.Client, time.Time or url.URL, a type that marshals itself, a type
// with no exported fields) is dropped, since its own wire form cannot be
// filtered here. A nested struct holding a function or channel is dropped as a
// whole, like a TS plain object with a function member (isJSONSerializable);
// at the top level such a field is skipped on its own. Any other field that is
// filtered out (a credential, nil) is skipped on its own.
func (s *configSanitizer) sanitizeStruct(value reflect.Value, fieldName string, topLevel bool) (interface{}, bool) {
	if !topLevel {
		// redaction-rule: L10.depth-cycle
		if isOpaqueConfigStruct(value.Type()) {
			return nil, false
		}
		if s.depth >= maxConfigDepth {
			s.cuts++
			return nil, false
		}
		s.depth++
		defer func() { s.depth-- }()
	}
	out := make(map[string]interface{}, value.NumField())
	if !s.collectStructFields(value, out, headerKindOfName(fieldName), topLevel) && !topLevel {
		return nil, false
	}
	return out, true
}

// collectStructFields adds the serializable fields of value to out. Embedded
// structs are flattened as encoding/json does, a field of the outer struct
// winning over one of the embedded struct. It reports false when the struct
// holds a function or channel.
func (s *configSanitizer) collectStructFields(value reflect.Value, out map[string]interface{}, headerLike headerKind, topLevel bool) bool {
	clean := true
	valueType := value.Type()
	var embedded []int
	for i := 0; i < value.NumField(); i++ {
		field := valueType.Field(i)
		if field.Anonymous && field.Tag.Get("json") == "" {
			ft := configElemType(field.Type)
			if ft.Kind() == reflect.Struct {
				embedded = append(embedded, i)
				continue
			}
		}
		if field.PkgPath != "" {
			continue
		}
		name := jsonFieldName(field)
		// redaction-rule: G1.field-name
		if name == "-" || isSensitiveConfigField(name) || isSensitiveConfigField(field.Name) ||
			isSensitiveValueName(name, value.Field(i), headerLike) ||
			(!authTagDecides(field.Name, name) && isSensitiveValueName(field.Name, value.Field(i), headerLike)) ||
			isCredentialFieldName(name, value.Field(i)) ||
			(!authTagDecides(field.Name, name) && isCredentialFieldName(field.Name, value.Field(i))) {
			continue
		}
		if holdsConfigBehavior(value.Field(i)) {
			clean = false
			continue
		}
		saved := s.behavior
		s.behavior = false
		item, ok := s.sanitize(value.Field(i), name, false)
		if s.behavior {
			// A list or map member holding a function: the struct is not
			// plain data (TS isJSONSerializable is false for the whole object).
			clean = false
		}
		s.behavior = saved
		if ok {
			out[name] = item
		}
	}
	for _, i := range embedded {
		field := valueType.Field(i)
		// redaction-rule: G1.embedded-name
		if isSensitiveConfigField(field.Name) || isSensitiveGenericName(compactConfigName(field.Name)) || credname.IsCredential(field.Name) {
			continue
		}
		// an embedded pointer is a container the value can share like any other
		// (derefTrackedConfigValue enters the ones after the first, and nothing
		// has entered this one): a ladder of structs that embed a pointer to the
		// struct below would otherwise be copied once per path
		etok := s.budget.EnterValue(value.Field(i))
		if s.budget.Exceeded() {
			s.tooShared = true
			s.budget.Leave(etok)
			break
		}
		fv, release, ok := s.derefTrackedConfigValue(value.Field(i))
		if ok && fv.Kind() == reflect.Struct && !isOpaqueConfigStruct(fv.Type()) && s.depth >= maxConfigDepth {
			s.cuts++
		}
		if !ok || fv.Kind() != reflect.Struct || isOpaqueConfigStruct(fv.Type()) || s.depth >= maxConfigDepth {
			release()
			s.budget.Leave(etok)
			continue
		}
		s.depth++
		inner := make(map[string]interface{}, fv.NumField())
		if !s.collectStructFields(fv, inner, headerLike, topLevel) {
			clean = false
		}
		s.depth--
		release()
		s.budget.Leave(etok)
		for k, v := range inner {
			if _, exists := out[k]; !exists {
				out[k] = v
			}
		}
	}
	dropCredentialPairValues(out)
	return clean
}

// authTagDecides reports whether the json name of a field settles the auth
// rules: both the Go name and the json name start with "auth" and differ (Go
// Auth, json "authMode"), so the json name, which is what a map key of the same
// spelling is judged by, already said whether it is a credential.
// redaction-rule: G1.auth-tag
func authTagDecides(goName, jsonName string) bool {
	return goName != jsonName && strings.HasPrefix(compactConfigName(goName), "auth") && strings.HasPrefix(compactConfigName(jsonName), "auth")
}

// holdsConfigBehavior reports whether a field holds a non-nil function or
// channel (directly or behind pointers and interfaces).
func holdsConfigBehavior(v reflect.Value) bool {
	v, ok := derefConfigValue(v)
	if !ok {
		return false
	}
	switch v.Kind() {
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return !v.IsNil()
	}
	return false
}

// isOpaqueConfigStruct reports whether a nested struct type is not plain data:
// a standard library type, a type with its own JSON / text encoding, or a type
// without a single exported field.
// redaction-rule: L10.opaque-struct
func isOpaqueConfigStruct(t reflect.Type) bool {
	if isStandardLibraryPackage(t.PkgPath()) {
		return true
	}
	pt := reflect.PointerTo(t)
	if pt.Implements(jsonMarshalerType) || pt.Implements(textMarshalerType) {
		return true
	}
	return !hasExportedConfigField(t, 0)
}

var (
	jsonMarshalerType = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
	textMarshalerType = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
	mainModulePath    = func() string {
		if info, ok := debug.ReadBuildInfo(); ok {
			return info.Main.Path
		}
		return ""
	}()
)

// isStandardLibraryPackage reports whether an import path belongs to the
// standard library (no dot in the first element), other than package main and
// the running module.
func isStandardLibraryPackage(path string) bool {
	if path == "" || path == "main" {
		return false
	}
	if mainModulePath != "" && (path == mainModulePath || strings.HasPrefix(path, mainModulePath+"/")) {
		return false
	}
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".")
}

// hasExportedConfigField reports whether a struct type has an exported field,
// directly or through an embedded struct.
func hasExportedConfigField(t reflect.Type, depth int) bool {
	if depth > 8 {
		return false
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Anonymous {
			ft := configElemType(f.Type)
			if ft.Kind() == reflect.Struct && hasExportedConfigField(ft, depth+1) {
				return true
			}
			continue
		}
		if f.PkgPath == "" {
			return true
		}
	}
	return false
}

// isHeaderLikeName reports whether a field is called headers, query or params.
func isHeaderLikeName(fieldName string) bool {
	c := compactConfigName(fieldName)
	for _, suffix := range []string{"headers", "header", "query", "querystring", "queryparams", "params", "parameters"} {
		if strings.HasSuffix(c, suffix) {
			return true
		}
	}
	return false
}

// enter marks a map or slice as being visited and reports false for one that
// is already on the path (a cycle) or too deep.
func (s *configSanitizer) enter(v reflect.Value) bool {
	if s.depth >= maxConfigDepth {
		s.cuts++
		return false
	}
	if v.Kind() == reflect.Array {
		s.depth++
		return true
	}
	if v.IsNil() {
		s.depth++
		return true
	}
	key := configVisit{ptr: v.Pointer(), typ: v.Type(), n: v.Len()}
	if s.visiting[key] {
		s.cuts++
		return false
	}
	s.visiting[key] = true
	s.depth++
	return true
}

func (s *configSanitizer) leave(v reflect.Value) {
	s.depth--
	if v.Kind() != reflect.Array && !v.IsNil() {
		delete(s.visiting, configVisit{ptr: v.Pointer(), typ: v.Type(), n: v.Len()})
	}
}

// headerKind says how much of a container's keys are header or query parameter
// names. A container called headers, query or params (declaredHeaders) treats
// any name ending in "key" as a credential; a plain map of strings (stringMap:
// labels, tags, metadata, http.Header) only a name that says so (api-key,
// subscription-key), so that ordinary entries such as "sortkey" survive.
type headerKind uint8

const (
	notHeaders headerKind = iota
	stringMap
	declaredHeaders
	// httpHeaders is a declaredHeaders container called headers or header
	// (not query or params): there the telemetry header rule applies too.
	httpHeaders
)

// isHTTPHeaderContainerName reports whether a field or map key names an HTTP
// header container (Headers, Header, ExtraHeaders, http.Header fields).
func isHTTPHeaderContainerName(fieldName string) bool {
	return compactHasSuffix(fieldName, "headers") || compactHasSuffix(fieldName, "header")
}

// compactHasSuffix reports strings.HasSuffix(compactConfigName(name), suffix)
// for a lower-case ASCII suffix without allocating: it is asked for every
// field name the sanitizer visits.
func compactHasSuffix(name, suffix string) bool {
	j := len(suffix)
	for i := len(name) - 1; i >= 0 && j > 0; i-- {
		b := name[i]
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		switch {
		case b >= 'a' && b <= 'z', b >= '0' && b <= '9':
		case b < 0x80:
			continue // compactConfigName drops ASCII punctuation
		default:
			return strings.HasSuffix(compactConfigName(name), suffix)
		}
		j--
		if b != suffix[j] {
			return false
		}
	}
	return j == 0
}

func headerKindOfName(fieldName string) headerKind {
	if isHTTPHeaderContainerName(fieldName) {
		return httpHeaders
	}
	if isHeaderLikeName(fieldName) {
		return declaredHeaders
	}
	return notHeaders
}

// configElemType follows a chain of pointer types to the type at its end. A
// chain longer than maxConfigDerefs (type P *P) stops with the pointer type, which
// is none of the kinds the callers look for.
func configElemType(t reflect.Type) reflect.Type {
	for n := 0; t.Kind() == reflect.Pointer && n < maxConfigDerefs; n++ {
		t = t.Elem()
	}
	return t
}

// headerKindOfMap classifies the keys of a map: a field called headers, query
// or params, or a map of strings (or of string lists, like http.Header).
func headerKindOfMap(t reflect.Type, fieldName string) headerKind {
	if isHTTPHeaderContainerName(fieldName) {
		return httpHeaders
	}
	if isHeaderLikeName(fieldName) {
		return declaredHeaders
	}
	elem := configElemType(t.Elem())
	switch elem.Kind() {
	case reflect.String:
		return stringMap
	case reflect.Slice, reflect.Array:
		if elem.Elem().Kind() == reflect.String {
			return stringMap
		}
	}
	return notHeaders
}

// isStringConfigValue reports whether v holds a string (behind pointers and
// interfaces).
func isStringConfigValue(v reflect.Value) bool {
	d, ok := derefConfigValue(v)
	return ok && d.Kind() == reflect.String
}

// isNilValue reports whether v is an invalid value or holds nothing: a nil
// interface or pointer, or a nil map, slice, function or channel behind them (a
// JSON null). An endless pointer chain is not nil.
func isNilValue(v reflect.Value) bool {
	if !v.IsValid() {
		return true
	}
	d, ok := derefConfigValue(v)
	if !ok {
		return !d.IsValid() || d.IsNil()
	}
	switch d.Kind() {
	case reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return d.IsNil()
	}
	return false
}

func jsonFieldName(field reflect.StructField) string {
	if tag := field.Tag.Get("json"); tag != "" {
		for i, r := range tag {
			if r == ',' {
				if i == 0 {
					return field.Name
				}
				return tag[:i]
			}
		}
		return tag
	}
	return field.Name
}

func isSensitiveConfigField(key string) bool {
	switch key {
	// redaction-rule: G1.literal-field
	case "APIKey", "apiKey", "AuthToken", "authToken", "AccessToken", "accessToken", "AWSAccessKeyID", "awsAccessKeyID",
		"AWSSecretAccessKey", "awsSecretAccessKey", "SessionToken", "sessionToken",
		"HTTPClient", "httpClient":
		return true
	}
	// sanitizeSerializableValue calls isSensitiveConfigField with both
	// struct field names (e.g. "Headers", "APIKey") and, for a
	// map[string]string field such as Config.Headers, each individual map
	// key (e.g. "Authorization", "X-Api-Key") -- see the map case in
	// sanitizeSerializableValue below. Many provider Config structs accept
	// custom auth via a Headers map, so without this check a credential
	// header would cross straight into SerializedModel.Config verbatim
	// (R1-2): isSensitiveHeaderName catches those by name/pattern
	// regardless of which field the map came from.
	return isSensitiveHeaderName(key)
}

// isSensitiveHeaderName reports whether key is a credential-bearing HTTP
// header name, matching (case-insensitively) both the literal header names
// go-ai's own providers actually send -- Anthropic's "x-api-key", Azure's
// "api-key", Google's "x-goog-api-key", and the standard
// "Authorization"/"Proxy-Authorization"/"Cookie"/"Set-Cookie" -- and the
// generic "*-api-key" / "*-token" / "*secret*" patterns a custom or
// provider-specific header might use. A redacted header is simply dropped
// from the serialized config, exactly like the APIKey/AccessToken struct
// fields above; non-sensitive headers are unaffected.
func isSensitiveHeaderName(key string) bool {
	if isLiteralCredentialHeader(key) {
		return true
	}
	normalized := strings.ToLower(strings.TrimSpace(key))
	// redaction-rule: G1.header-secret
	if strings.Contains(normalized, "secret") {
		return true
	}
	// A custom header called X-<something>-Key (x-functions-key) is a
	// credential wherever the name appears, not only inside a header map.
	// redaction-rule: G1.header-x-key
	// redaction-rule: L9.accepted-name-loss
	if (strings.HasPrefix(normalized, "x-") || strings.HasPrefix(normalized, "x_")) &&
		strings.HasSuffix(compactConfigName(normalized), "key") && !strings.Contains(normalized, "idempotency") {
		return true
	}
	// redaction-rule: G1.header-suffix
	return strings.HasSuffix(normalized, "-api-key") || strings.HasSuffix(normalized, "-token")
}

// isLiteralCredentialHeader reports whether key is one of the standard
// credential headers themselves (Authorization, Proxy-Authorization, X-Api-Key,
// Api-Key, X-Goog-Api-Key, Cookie, Set-Cookie), not a name that only matches a
// credential pattern (X-Cache-Key, X-Request-Token). In a header line inside
// free text only these make a value of any two words a credential ("Token
// abc", "Key abc"): under a pattern-matched name the second word must look
// like a token, so "X-Cache-Key: user profile" stays.
func isLiteralCredentialHeader(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	// redaction-rule: G1.header-literal
	case "authorization", "proxy-authorization", "x-api-key", "api-key",
		"x-goog-api-key", "cookie", "set-cookie":
		return true
	}
	return false
}

// compactConfigName lower-cases name and keeps its letters and digits only, so
// "x-api-key", "X_Api_Key" and "xApiKey" all read "xapikey".
func compactConfigName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// isSensitiveValueName reports whether a struct field or map key names a
// credential in any spelling (token, access_token, api_key, apikey,
// clientSecret, private_key, credentials, Ocp-Apim-Subscription-Key). It
// applies to values that can hold one (strings, lists, maps, structs); a bool
// or a number named like a key (NoAPIKey, budget_tokens) is a setting.
func isSensitiveValueName(name string, v reflect.Value, headerLike headerKind) bool {
	v, ok := derefConfigValue(v)
	if !ok {
		if v.IsValid() && (v.Kind() == reflect.Interface || v.Kind() == reflect.Pointer) && !v.IsNil() {
			// redaction-rule: G1.endless-pointer
			return true // an endless pointer chain is never kept
		}
		return false
	}
	// redaction-rule: P2.scalar-under-name
	switch v.Kind() {
	case reflect.String, reflect.Slice, reflect.Array, reflect.Map, reflect.Struct, reflect.Interface, reflect.Pointer:
	default:
		return false
	}
	c := compactConfigName(name)
	if isSensitiveGenericName(c) {
		return true
	}
	if headerLike == notHeaders {
		return false
	}
	if isSensitiveHeaderLikeName(c, headerLike >= declaredHeaders) {
		return true
	}
	// The telemetry header rule (telemetry.IsCredentialHeader, the list
	// telemetry redacts in events and spans) also applies to the entries of an
	// HTTP header container, so a header telemetry treats as a credential
	// (X-Credential-Id, X-Token-Id) is never serialized either. It is a union
	// with the rules above, not a replacement: they also drop names the
	// telemetry rule keeps (X-Cache-Key, X-Ratelimit-Token-Secret), and they
	// apply to every field name, where the telemetry rule would drop settings
	// such as MaxTokens, so it is limited to header containers.
	// redaction-rule: G1.header-telemetry
	return headerLike == httpHeaders && telemetry.IsCredentialHeader(name)
}

// isCredentialFieldName is the word rule of pkg/internal/credname for a struct
// field (sessionID, connectionString, dsn, pat, privKey, key): the name's
// words say the value is a credential. Like isSensitiveValueName it applies
// to values that can hold one; a bool or a number is a setting.
func isCredentialFieldName(name string, v reflect.Value) bool {
	v, ok := derefConfigValue(v)
	if !ok {
		return false
	}
	switch v.Kind() {
	case reflect.String, reflect.Slice, reflect.Array, reflect.Map, reflect.Struct, reflect.Interface, reflect.Pointer:
		return credname.IsCredential(name)
	}
	return false
}

// isSensitiveGenericName reports whether a compacted name is a credential
// name. Names that only mention a key (APIKeyEnvVar, APIKeyDescription,
// SharedCredentialsFile) and counts such as budget_tokens are not.
func isSensitiveGenericName(c string) bool {
	switch c {
	case "", "authmethod", "authtype", "authscheme", "author", "authors":
		return false
	// redaction-rule: G1.name-exact
	case "pwd", "pass", "auth", "jwt", "sig":
		return true
	}
	// redaction-rule: G1.name-contains
	for _, part := range []string{"secret", "password", "passwd", "passphrase", "bearer", "cookie", "privatekey", "accesskey", "authorization"} {
		if strings.Contains(c, part) {
			return true
		}
	}
	// redaction-rule: G1.name-suffix
	for _, suffix := range []string{"apikey", "apikeys", "token", "credential", "credentials", "signature", "jwt",
		"accesstokens", "authtokens", "refreshtokens", "idtokens", "sessiontokens"} {
		if strings.HasSuffix(c, suffix) {
			return true
		}
	}
	// redaction-rule: G1.name-key-qualified
	if strings.HasSuffix(c, "key") {
		for _, qualifier := range []string{"subscription", "license", "licence", "encryption", "signing", "master", "shared", "client", "account", "service", "appkey", "function", "host", "admin"} {
			if strings.Contains(c, qualifier) {
				return true
			}
		}
	}
	// redaction-rule: G1.name-auth-credential
	return strings.HasPrefix(c, "auth") && hasAuthCredentialWord(c)
}

// authNeutralWords are names that start with "auth" but hold a setting, not a
// credential (author, authMode, authUrl).
// redaction-rule: L7.neutral-auth-words
var authNeutralWords = []string{"author", "authmethod", "authtype", "authscheme", "authmode", "authurl", "authuri",
	"authendpoint", "authhost", "authdomain", "authprovider", "authenabled", "authrequired", "authflow",
	"authstrategy", "authrealm", "authserver", "authregion", "authlevel", "authversion"}

// hasAuthCredentialWord reports whether a compacted name mentions auth in a
// credential sense: it does after the neutral words are taken out
// ("authorization" always does, "author" and "authMode" do not).
func hasAuthCredentialWord(c string) bool {
	if strings.Contains(c, "authorization") {
		return true
	}
	for _, w := range authNeutralWords {
		c = strings.ReplaceAll(c, w, "")
	}
	return strings.Contains(c, "auth")
}

// keyQualifiers are the words that make a name ending in "key" a credential
// (apiKey, subscriptionKey, x-functions-key); sortKey, monKey and cacheKey are
// not.
var keyQualifiers = []string{"api", "access", "secret", "private", "subscription", "license", "licence", "signing", "master",
	"shared", "client", "account", "service", "app", "auth", "encryption", "session", "user", "function", "host", "admin", "root", "bearer"}

func isCredentialKeyName(c string) bool {
	if !strings.HasSuffix(c, "key") {
		return false
	}
	if c == "key" {
		return true
	}
	for _, q := range keyQualifiers {
		if strings.Contains(c, q) {
			return true
		}
	}
	return false
}

// isSensitiveHeaderLikeName adds the rules for headers and query parameters:
// a name ending in "key" (Ocp-Apim-Subscription-Key, x-functions-key, key), a
// signature (sig, X-Signature) or any auth header (X-Authorization, X-Auth).
//
// strict is set for a container that is itself called headers, query or params:
// there any name ending in "key" counts. Elsewhere (query strings, a map of
// strings, JSON text) the name must say what kind of key it is.
func isSensitiveHeaderLikeName(c string, strict bool) bool {
	// redaction-rule: L5.label-names-yield
	if c == "" || strings.HasSuffix(c, "idempotencykey") {
		return false
	}
	// redaction-rule: G1.header-like
	if strings.HasSuffix(c, "key") && (strict || isCredentialKeyName(c)) {
		return true
	}
	// redaction-rule: G1.header-like-sig
	return strings.HasSuffix(c, "sig") || strings.Contains(c, "signature") || hasAuthCredentialWord(c)
}

// isCredentialValue reports whether a string value is itself an Authorization
// credential, whatever its key is called: a scheme followed by exactly one
// plausible token ("Bearer eyJ...", "Basic dXNlcjpwYXNz"), or the parameter list
// of a Digest or AWS4 credential. Prose that starts with a scheme word ("Basic
// plan", "Digest weekly", "Bearer of good news") is not one.
func isCredentialValue(s string) bool {
	t := strings.TrimSpace(s)
	lower := strings.ToLower(t)
	for _, scheme := range []string{"bearer", "basic", "digest", "negotiate", "ntlm", "aws4-hmac-sha256"} {
		if !strings.HasPrefix(lower, scheme) || len(t) == len(scheme) || (t[len(scheme)] != ' ' && t[len(scheme)] != '\t') {
			continue
		}
		rest := strings.TrimSpace(t[len(scheme):])
		switch scheme {
		// redaction-rule: G2.scheme-digest
		case "digest":
			r := strings.ToLower(rest)
			return strings.Contains(r, "response=") || strings.Contains(r, "username=")
		// redaction-rule: G2.scheme-aws4
		case "aws4-hmac-sha256":
			r := strings.ToLower(rest)
			return strings.Contains(r, "credential=") || strings.Contains(r, "signature=")
		}
		// redaction-rule: G2.scheme-token
		return plausibleCredentialToken(rest)
	}
	return false
}

var (
	credentialTokenCharset = regexp.MustCompile(`^[A-Za-z0-9._~+/=%:-]+$`)
	plainWordPattern       = regexp.MustCompile(`^(?:[A-Za-z][a-z]*|[A-Z]+)$`)
)

// maxPlainWordLength is the longest run of letters that is still a word
// ("subscription", "international"); a longer one ("Bearer " followed by 32
// lower-case letters) is a token.
const maxPlainWordLength = 19

// plausibleCredentialToken reports whether s looks like a token: one word of
// at least six token characters that is not a plain word ("plan", "optional").
// redaction-rule: L8.scheme-word-loss
func plausibleCredentialToken(s string) bool {
	return len(s) >= 6 && credentialTokenCharset.MatchString(s) &&
		(len(s) > maxPlainWordLength || !plainWordPattern.MatchString(s))
}

// credentialValuePatterns match secrets that are recognizable by their shape:
// JWTs, AWS access key ids, and the token prefixes of common providers (OpenAI
// and Anthropic sk-, Stripe, GitHub, Slack, Google API keys, GitLab, Hugging
// Face).
var credentialValuePatterns = regexp.MustCompile(
	`(?:^|[^A-Za-z0-9_-])(?:` +
		// redaction-rule: G2.jwt
		`eyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]*` +
		// redaction-rule: G2.aws-key-id
		`|(?:AKIA|ASIA|AGPA|AIDA|AROA|ANPA|ANVA|APKA)[A-Z0-9]{16}` +
		// redaction-rule: G2.sk
		`|sk-[A-Za-z0-9_-]{20,}` +
		// redaction-rule: G2.stripe
		`|(?:sk|rk|pk)_(?:live|test)_[A-Za-z0-9]{10,}` +
		// redaction-rule: G2.github
		`|gh[pousr]_[A-Za-z0-9]{30,}` +
		`|github_pat_[A-Za-z0-9_]{30,}` +
		// redaction-rule: G2.slack
		`|xox[abprs]-[A-Za-z0-9-]{10,}` +
		// redaction-rule: G2.google-api-key
		`|AIza[0-9A-Za-z_-]{35}` +
		// redaction-rule: G2.gitlab
		`|glpat-[A-Za-z0-9_-]{20,}` +
		// redaction-rule: G2.huggingface
		`|hf_[A-Za-z0-9]{30,}` +
		`)`)

// looksLikeSecretValue reports whether a string is itself a credential: an
// Authorization value, a PEM block, or a token with a recognizable shape.
func looksLikeSecretValue(s string) bool {
	if isCredentialValue(s) {
		return true
	}
	// redaction-rule: G2.pem
	if strings.Contains(s, "-----BEGIN ") {
		return true
	}
	return credentialValuePatterns.MatchString(s)
}

// sanitizeConfigString drops a string that holds a credential and strips
// credentials from URLs and query strings inside the others.
func sanitizeConfigString(text, fieldName string) (interface{}, bool) {
	if configStringHasSecret(text, 0) {
		return nil, false
	}
	text = stripSchemeRelativeUserInfo(text)
	c := compactConfigName(fieldName)
	if isURLConfigName(fieldName) || strings.Contains(text, "://") {
		cleaned, ok := stripConfigURLs(text)
		if !ok {
			return nil, false
		}
		text = cleaned
	}
	// redaction-rule: G3.query-field
	if strings.HasSuffix(c, "query") || strings.HasSuffix(c, "querystring") || strings.HasSuffix(c, "queryparams") {
		// redaction-rule: L1.ordinary-string
		text, _ = stripQueryCredentials(text)
	}
	if !strings.Contains(text, "://") {
		// A relative reference with a query ("/v1/models?key=...").
		// redaction-rule: G3.relative-query
		if i := strings.IndexByte(text, '?'); i >= 0 && strings.Contains(text[i+1:], "=") {
			if q, changed := stripQueryCredentials(text[i+1:]); changed {
				text = text[:i]
				if q != "" {
					text += "?" + q
				}
			}
		}
	}
	if hasCredentialAssignment(text, isAssignmentListName(fieldName)) || isSchemeLessUserInfo(text) {
		return nil, false
	}
	return text, true
}

// schemeRelativeUserInfoPattern finds the user info of a scheme-relative
// reference ("//user:pw@host/x", "//user@host"), at the start of the string or
// after white space or an opening bracket, quote or separator; "a//b@c" inside
// a word and "https://..." (a scheme URL, handled by stripConfigURLs) do not
// match.
var schemeRelativeUserInfoPattern = regexp.MustCompile(`(^|[\s(\[{<"',;=])//[^\s/?#@]+@`)

// stripSchemeRelativeUserInfo removes the user info of every scheme-relative
// reference in text, whatever its length: user info in a URL is never
// serialized, and a reference that starts with "//" is a URL ("//u:pw@host" ->
// "//host"). A bare "a:b@c" without "//" is not one (isSchemeLessUserInfo).
func stripSchemeRelativeUserInfo(text string) string {
	// redaction-rule: G3.scheme-relative
	if !strings.Contains(text, "//") || !strings.Contains(text, "@") {
		return text
	}
	return schemeRelativeUserInfoPattern.ReplaceAllString(text, "${1}//")
}

// schemeLessUserInfoPattern matches "user:password@host" without a scheme (a
// proxy or database address) or "//user:password@host" (a scheme-relative
// URL); an address without a colon in the user part (an e-mail address) does
// not match.
var schemeLessUserInfoPattern = regexp.MustCompile(`^(?://)?[^\s:/@]+:([^\s/@]+)@[^\s@]+$`)

// isSchemeLessUserInfo reports whether text is user:password@host with a
// password of at least three characters; "10:30@home" and "a:b@c" are labels.
// redaction-rule: B4.scheme-less-userinfo
func isSchemeLessUserInfo(text string) bool {
	m := schemeLessUserInfoPattern.FindStringSubmatch(text)
	return m != nil && len(m[1]) >= 3
}

// credentialAssignmentPattern matches one "Name: value" header line or
// NAME=value environment / query assignment.
var credentialAssignmentPattern = regexp.MustCompile(`^\s*([A-Za-z0-9][A-Za-z0-9_.\-]{0,63})\s*[:=]\s*(\S.*)$`)

// neutralAssignmentValues are values that say a credential is not set; a line
// such as "auth: none" is a setting.
// redaction-rule: L6.free-text-yields
var neutralAssignmentValues = map[string]bool{"none": true, "null": true, "nil": true, "false": true, "true": true, "off": true,
	"disabled": true, "enabled": true, "optional": true, "required": true, "n/a": true, "unset": true, "empty": true, "-": true}

// isCredentialAssignmentValue reports whether the value of a credential-named
// header line or assignment holds a credential: one token, a quoted string, or
// an Authorization scheme with its token ("Bearer abc", "Token abc", "Key
// abc"). Prose ("at least 8 characters") and a neutral word ("none") do not.
// headerName is set when the name is a standard credential header
// (isLiteralCredentialHeader: Authorization, X-Api-Key, Cookie): there a value
// of one or two words is a credential whatever the scheme or the token length.
func isCredentialAssignmentValue(v string, headerName bool) bool {
	v = strings.TrimSpace(v)
	if neutralAssignmentValues[strings.ToLower(strings.Trim(v, `"'.,`))] {
		return false
	}
	if strings.HasPrefix(v, `"`) || strings.HasPrefix(v, "'") {
		return true
	}
	if !strings.ContainsAny(v, " \t") {
		return true
	}
	if isCredentialValue(v) {
		return true
	}
	words := strings.Fields(v)
	if len(words) == 2 {
		// A scheme and its token whatever the scheme is (Deepgram "Token",
		// fal "Key", "Bot", "OAuth").
		return headerName || (!strings.Contains(words[1], "://") && plausibleCredentialToken(words[1]))
	}
	return false
}

// isCredentialLabel reports whether a header, variable or parameter name
// names a credential (X-Api-Key, MY_TOKEN, password, sig). A bare "key" counts
// only when bareKey is set (a header, query, parameter or environment list, a
// name / value pair): elsewhere "key=value" is an ordinary label string.
func isCredentialLabel(name string, bareKey bool) bool {
	name = strings.TrimSpace(name)
	c := compactConfigName(name)
	switch c {
	case "key":
		return bareKey
	case "sig", "signature":
		return true
	}
	return isSensitiveConfigField(name) || isSensitiveGenericName(c)
}

// isAssignmentListName reports whether a field or map key names header lines,
// query or other parameters, or environment assignments, where a bare "key"
// is a credential name (Google's ?key=, KEY=...).
func isAssignmentListName(fieldName string) bool {
	if isHeaderLikeName(fieldName) {
		return true
	}
	c := compactConfigName(fieldName)
	return strings.HasSuffix(c, "env") || strings.Contains(c, "environment") || strings.HasSuffix(c, "envvars") ||
		strings.HasSuffix(c, "variables") || strings.HasSuffix(c, "vars")
}

// hasCredentialAssignment reports whether a string holds a header line or
// assignment of a credential ("X-Api-Key: abc", "Authorization: Bearer abc",
// "API_TOKEN=abc", "a=1; token=abc"), in a list of header lines, an
// environment list or a cookie string.
func hasCredentialAssignment(text string, bareKey bool) bool {
	if !strings.ContainsAny(text, ":=") {
		return false
	}
	// A header line named like a real credential header holds its whole line as
	// the value: Authorization: Digest realm="r", response="..." has its
	// credential parts after a comma.
	// redaction-rule: B1.header-line
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if m := credentialAssignmentPattern.FindStringSubmatch(line); m != nil && isSensitiveHeaderName(m[1]) && isCredentialAssignmentValue(m[2], isLiteralCredentialHeader(m[1])) {
			return true
		}
	}
	// redaction-rule: B2.assignment
	for _, part := range strings.FieldsFunc(text, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ';' || r == '&' || r == ','
	}) {
		if m := credentialAssignmentPattern.FindStringSubmatch(part); m != nil && isCredentialLabel(m[1], bareKey) && isCredentialAssignmentValue(m[2], isLiteralCredentialHeader(m[1])) {
			return true
		}
	}
	return false
}

// configKeyIsSafe reports whether a map key can be serialized: it is not a
// credential, a URL with credentials or a credential assignment.
func configKeyIsSafe(key string) bool {
	cleaned, ok := sanitizeConfigString(key, "")
	return ok && cleaned == key
}

// dropCredentialPairValues removes the value of a name / value pair whose name
// is a credential: {"name": "X-Api-Key", "value": "..."} (a list of header,
// environment or tag entries).
// redaction-rule: B3.pair-value
func dropCredentialPairValues(out map[string]interface{}) {
	credential, bare := false, false
	credentialName := ""
	for k, v := range out {
		switch compactConfigName(k) {
		case "name", "key", "header", "headername", "param", "paramname", "variable", "env", "envname", "field":
			str, ok := v.(string)
			if !ok {
				continue
			}
			if compactConfigName(str) == "key" {
				bare = true
			} else if isCredentialLabel(str, false) {
				credential, credentialName = true, str
			}
		}
	}
	if !credential && !bare {
		return
	}
	for k, v := range out {
		switch compactConfigName(k) {
		case "value", "val", "values", "headervalue", "paramvalue", "envvalue", "variablevalue":
			if credential && pairValueIsCredential(v, credentialName) || bare && pairValueLooksLikeToken(v, cycleguard.New()) {
				delete(out, k)
			}
		}
	}
}

// pairValueIsCredential: the value of a pair named like a credential. A string
// follows the assignment rule; any other value is dropped.
func pairValueIsCredential(v interface{}, name string) bool {
	if str, ok := v.(string); ok {
		return isCredentialAssignmentValue(str, isLiteralCredentialHeader(name))
	}
	return true
}

// pairValueLooksLikeToken: the value of a pair named just "key" is dropped when
// it is a token (one word of eight or more characters, or one with digits or
// symbols); {name: "key", value: "id"} is a setting.
func pairValueLooksLikeToken(v interface{}, p *cycleguard.Path) bool {
	switch x := v.(type) {
	case string:
		return !strings.ContainsAny(x, " \t\r\n") && x != "" && (len(x) >= 8 || !plainWordPattern.MatchString(x))
	case []interface{}:
		// A list that cannot be read in full (it contains itself) counts
		// as a token: the safe answer for a redaction rule.
		ref, err := p.Enter(x)
		if err != nil {
			return true
		}
		defer p.Leave(ref)
		for _, e := range x {
			if pairValueLooksLikeToken(e, p) {
				return true
			}
		}
	}
	return false
}

// configStringHasSecret reports whether a string is a credential by shape or
// is encoded JSON (an object or list) that holds one.
func configStringHasSecret(s string, depth int) bool {
	if looksLikeSecretValue(s) {
		return true
	}
	t := strings.TrimSpace(s)
	if len(t) < 2 || (t[0] != '{' && t[0] != '[') {
		return false
	}
	if depth >= 4 {
		return true
	}
	// redaction-rule: G2.json-text
	var decoded interface{}
	if err := json.Unmarshal([]byte(t), &decoded); err != nil {
		return false
	}
	return jsonHasSecret(decoded, depth+1, 0)
}

// jsonHasSecret walks decoded JSON: a credential-named key with a value that
// can hold one, or a credential-shaped / URL-with-credentials string.
func jsonHasSecret(v interface{}, strDepth, depth int) bool {
	if depth >= maxConfigDepth {
		return true
	}
	switch x := v.(type) {
	case map[string]interface{}:
		for k, e := range x {
			switch e.(type) {
			case bool, float64, nil:
			default:
				c := compactConfigName(k)
				// redaction-rule: B5.json-text-name
				if isSensitiveConfigField(k) || isSensitiveGenericName(c) || isSensitiveHeaderLikeName(c, false) {
					return true
				}
			}
			if jsonHasSecret(e, strDepth, depth+1) {
				return true
			}
		}
	case []interface{}:
		for _, e := range x {
			if jsonHasSecret(e, strDepth, depth+1) {
				return true
			}
		}
	case string:
		if configStringHasSecret(x, strDepth) {
			return true
		}
		if stripSchemeRelativeUserInfo(x) != x {
			return true
		}
		if strings.Contains(x, "://") {
			cleaned, ok := stripConfigURLs(x)
			return !ok || cleaned != x
		}
	}
	return false
}

// mapStringValue returns the string a map value holds, or "".
func mapStringValue(v reflect.Value) string {
	v, ok := derefConfigValue(v)
	if ok && v.Kind() == reflect.String {
		return v.String()
	}
	return ""
}

// isURLConfigName reports whether a config field holds a URL.
func isURLConfigName(name string) bool {
	c := compactConfigName(name)
	return strings.HasSuffix(c, "url") || strings.HasSuffix(c, "uri") || strings.HasSuffix(c, "endpoint")
}

// isCredentialParamName reports whether a query or fragment parameter name is a
// credential (key, token, sig, api_key, X-Amz-Signature and the like).
func isCredentialParamName(name string) bool {
	if unescaped, err := url.QueryUnescape(name); err == nil {
		name = unescaped
	}
	c := compactConfigName(name)
	return isSensitiveConfigField(name) || isSensitiveGenericName(c) || isSensitiveHeaderLikeName(c, false)
}

// stripQueryCredentials removes the credential parameters of a query string.
// Parameters are split on both "&" and ";" (net/url drops ";" pairs silently,
// so its parsed form must not be used to decide).
func stripQueryCredentials(q string) (string, bool) {
	parts := strings.FieldsFunc(q, func(r rune) bool { return r == '&' || r == ';' })
	kept := make([]string, 0, len(parts))
	changed := false
	for _, part := range parts {
		name, value, _ := strings.Cut(part, "=")
		if unescaped, err := url.QueryUnescape(value); err == nil {
			value = unescaped
		}
		// redaction-rule: G3.query-secret-value
		if isCredentialParamName(name) || looksLikeSecretValue(value) {
			changed = true
			continue
		}
		kept = append(kept, part)
	}
	if !changed {
		return q, false
	}
	return strings.Join(kept, "&"), true
}

// embeddedURLPattern finds a URL inside a longer string (prose, a User-Agent
// value): a scheme followed by "://" and the characters up to the next space.
var embeddedURLPattern = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.\-]*://\S*`)

// schemePrefixPattern finds the start of a URL: a scheme and "://".
var schemePrefixPattern = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.\-]*://`)

// stripConfigURLs applies stripURLCredentials to a string that is one URL,
// and to each URL embedded in any other string: "see https://example.com or
// mail team@example.com" keeps its text, while "docs: https://user:pass@host"
// still loses the user info (the whole string is dropped when an embedded URL
// cannot be parsed but carries user info, or a word is scheme-less
// user:password@host). A URL inside another ("https://a/r?to=https://u:p@b")
// or several URLs joined without a space ("https://a,https://u:p@b") are
// checked one by one as well.
func stripConfigURLs(text string) (string, bool) {
	// redaction-rule: G3.embedded-url
	matches := embeddedURLPattern.FindAllStringIndex(text, -1)
	if len(matches) == 0 || (len(matches) == 1 && matches[0][0] == 0 && matches[0][1] == len(text)) {
		cleaned, ok := stripURLCredentials(text)
		if !ok {
			return "", false
		}
		return stripNestedURLs(cleaned)
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		start, end := m[0], m[1]
		// Sentence punctuation after a URL is not part of it.
		for end > start && strings.ContainsRune(")]}>\"',;.!?", rune(text[end-1])) {
			end--
		}
		cleaned, ok := stripURLCredentials(text[start:end])
		if !ok {
			return "", false
		}
		b.WriteString(text[last:start])
		b.WriteString(cleaned)
		last = end
	}
	b.WriteString(text[last:])
	if strings.Contains(text, "@") {
		for _, word := range strings.Fields(text) {
			if isSchemeLessUserInfo(strings.Trim(word, "()[]{}<>\"',;.!?")) {
				return "", false
			}
		}
	}
	return stripNestedURLs(b.String())
}

// stripNestedURLs checks every URL of a string that holds more than one scheme
// and "://", each cut at the next scheme or at white space: the URL found by
// stripConfigURLs reaches to the next space, so a second URL inside it (a
// redirect parameter, a comma-joined list) was not looked at.
func stripNestedURLs(text string) (string, bool) {
	// redaction-rule: G3.nested-url
	starts := schemePrefixPattern.FindAllStringIndex(text, -1)
	if len(starts) < 2 {
		return text, true
	}
	var b strings.Builder
	last := 0
	for i, m := range starts {
		limit := len(text)
		if i+1 < len(starts) {
			limit = starts[i+1][0]
		}
		end := m[1]
		if j := strings.IndexAny(text[end:limit], " \t\r\n\f"); j >= 0 {
			end += j
		} else {
			end = limit
		}
		start := m[0]
		for end > start && strings.ContainsRune(")]}>\"',;.!?", rune(text[end-1])) {
			end--
		}
		cleaned, ok := stripURLCredentials(text[start:end])
		if !ok {
			return "", false
		}
		b.WriteString(text[last:start])
		b.WriteString(cleaned)
		last = end
	}
	b.WriteString(text[last:])
	return b.String(), true
}

// stripURLCredentials removes the user info, the credential query parameters
// and a credential fragment (an OAuth "#access_token=") of a URL; a string that
// is not a URL is returned unchanged. ok is false for a string that cannot be
// parsed but carries user info.
func stripURLCredentials(s string) (string, bool) {
	u, err := url.Parse(s)
	if err != nil {
		// redaction-rule: G3.unparseable-drop
		if strings.Contains(s, "@") {
			return "", false
		}
		return s, true
	}
	// redaction-rule: G3.userinfo
	changed := u.User != nil
	u.User = nil
	// redaction-rule: G3.path-param
	if strings.Contains(u.Path, ";") {
		// Path parameters ("/v1;token=abc").
		pathChanged := false
		segments := strings.Split(u.Path, "/")
		for i, segment := range segments {
			head, params, found := strings.Cut(segment, ";")
			if !found {
				continue
			}
			if kept, c := stripQueryCredentials(params); c {
				if kept != "" {
					head += ";" + kept
				}
				segments[i], pathChanged = head, true
			}
		}
		if pathChanged {
			u.Path, u.RawPath, changed = strings.Join(segments, "/"), "", true
		}
	}
	// redaction-rule: G3.query-param
	if u.RawQuery != "" {
		if q, c := stripQueryCredentials(u.RawQuery); c {
			u.RawQuery, changed = q, true
		}
	}
	// redaction-rule: G3.fragment-param
	if strings.Contains(u.Fragment, "=") {
		if f, c := stripQueryCredentials(u.Fragment); c {
			u.Fragment, u.RawFragment, changed = f, "", true
		}
	}
	if !changed {
		return s, true
	}
	return u.String(), true
}
