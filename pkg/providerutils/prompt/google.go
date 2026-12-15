package prompt

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/internal/zodlite"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"regexp"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// GoogleSkipThoughtSignatureValidator is the sentinel value Google documents
// for replaying functionCall parts whose original thoughtSignature is not
// available to the client. See https://ai.google.dev/gemini-api/docs/thought-signatures.
const GoogleSkipThoughtSignatureValidator = "skip_thought_signature_validator"

// GoogleMessagesOptions configures ConvertToGoogleMessages. Mirrors the TS
// convertToGoogleMessages options object.
type GoogleMessagesOptions struct {
	// System is an optional system prompt that precedes any system messages.
	System string

	// IsGemmaModel folds system instructions into the first user message.
	IsGemmaModel bool

	// IsGemini3Model enables the thought-signature sentinel for unsigned
	// replayed function calls.
	IsGemini3Model bool

	// ProviderOptionsNames are the keys looked up under part provider options
	// (e.g. thought signatures). Defaults to ["google"]. Vertex uses
	// ["googleVertex", "vertex"].
	ProviderOptionsNames []string

	// SupportsFunctionResponseParts selects the Gemini 3+ multimodal
	// functionResponse.parts format for tool results.
	SupportsFunctionResponseParts bool

	// IncludeFunctionCallIDs controls whether functionCall/functionResponse
	// parts carry an `id`. Vertex rejects them (TS includeFunctionCallIds).
	IncludeFunctionCallIDs bool

	// SupportedFunctionResponseURLs are regex URL patterns (as pattern
	// source strings, keyed by media type or "*" for all) that a tool-result
	// file URL may be forwarded directly as functionResponse.parts[].fileData
	// instead of being JSON-stringified as text, when
	// SupportsFunctionResponseParts is set (Gemini 3+). Nil disables this
	// path entirely (TS default {}, which matches nothing). Currently used by
	// Vertex to forward gs:// (Google Cloud Storage) tool-result file URLs.
	SupportedFunctionResponseURLs map[string][]string
}

// GooglePrompt is the converted Gemini prompt.
type GooglePrompt struct {
	// SystemInstruction is nil when there is no system content (or for Gemma).
	SystemInstruction map[string]interface{}
	Contents          []map[string]interface{}
	Warnings          []types.Warning
}

// ToGoogleMessages converts unified messages to Google (Gemini) contents.
//
// Deprecated: use ConvertToGoogleMessages, which also returns the system
// instruction, warnings, and conversion errors.
func ToGoogleMessages(messages []types.Message, supportsFunctionResponseParts bool) []map[string]interface{} {
	out, _ := ConvertToGoogleMessages(messages, GoogleMessagesOptions{
		SupportsFunctionResponseParts: supportsFunctionResponseParts,
		IncludeFunctionCallIDs:        true,
	})
	return out.Contents
}

type googleConverter struct {
	opts         GoogleMessagesOptions
	names        []string
	isVertexLike bool

	missingSignatureToolNames []string

	// functionResponseURLPatterns is opts.SupportedFunctionResponseURLs
	// compiled once, keyed by lowercased media type ("*"/"*/*" normalized to
	// the empty-prefix wildcard).
	functionResponseURLPatterns map[string][]*regexp.Regexp
}

// ConvertToGoogleMessages ports TS convertToGoogleMessages
// (packages/google/src/convert-to-google-messages.ts).
func ConvertToGoogleMessages(messages []types.Message, opts GoogleMessagesOptions) (GooglePrompt, error) {
	if err := providerutils.CheckToolPartsEncodable(messages); err != nil {
		return GooglePrompt{}, err
	}
	names := opts.ProviderOptionsNames
	if len(names) == 0 {
		names = []string{"google"}
	}
	c := &googleConverter{
		opts:                        opts,
		names:                       names,
		isVertexLike:                !containsString(names, "google"),
		functionResponseURLPatterns: providerutils.CompileSupportedURLPatterns(opts.SupportedFunctionResponseURLs),
	}
	messages = MergeConsecutiveToolMessages(messages)

	var systemParts []map[string]interface{}
	var systemTexts []string
	contents := make([]map[string]interface{}, 0, len(messages))
	systemMessagesAllowed := true

	if opts.System != "" {
		systemParts = append(systemParts, map[string]interface{}{"text": opts.System})
		systemTexts = append(systemTexts, opts.System)
	}

	for _, msg := range messages {
		switch msg.Role {
		case types.RoleSystem:
			if !systemMessagesAllowed {
				return GooglePrompt{}, googleUnsupported("system messages are only supported at the beginning of the conversation")
			}
			text := googleSystemText(msg)
			systemParts = append(systemParts, map[string]interface{}{"text": text})
			systemTexts = append(systemTexts, text)

		case types.RoleAssistant:
			systemMessagesAllowed = false
			parts, err := c.convertAssistant(msg)
			if err != nil {
				return GooglePrompt{}, err
			}
			contents = append(contents, map[string]interface{}{"role": "model", "parts": parts})

		case types.RoleTool:
			systemMessagesAllowed = false
			parts := make([]map[string]interface{}, 0, len(msg.Content))
			for _, part := range msg.Content {
				p, ok := asToolResult(part)
				if !ok {
					continue
				}
				opts := c.readProviderOpts(p.ProviderOptions, p.ProviderMetadata)
				serverToolCallID := stringOpt(opts, "serverToolCallId")
				serverToolType := stringOpt(opts, "serverToolType")
				if serverToolCallID != "" && serverToolType != "" && len(contents) > 0 {
					last := contents[len(contents)-1]
					if last["role"] == "model" {
						lastParts, _ := last["parts"].([]map[string]interface{})
						sig, hasSig := optStringPresent(opts, "thoughtSignature")
						last["parts"] = append(lastParts, googleServerToolResponse(p, serverToolType, serverToolCallID, sig, hasSig))
						continue
					}
				}
				if err := c.appendFunctionResponse(&parts, p); err != nil {
					return GooglePrompt{}, err
				}
			}
			contents = append(contents, map[string]interface{}{"role": "user", "parts": parts})

		default:
			systemMessagesAllowed = false
			parts, err := c.convertUser(msg)
			if err != nil {
				return GooglePrompt{}, err
			}
			contents = append(contents, map[string]interface{}{"role": "user", "parts": parts})
		}
	}

	if opts.IsGemmaModel && len(systemTexts) > 0 && len(contents) > 0 && contents[0]["role"] == "user" {
		parts, _ := contents[0]["parts"].([]map[string]interface{})
		prefixed := append([]map[string]interface{}{{"text": strings.Join(systemTexts, "\n\n") + "\n\n"}}, parts...)
		contents[0]["parts"] = prefixed
	}

	result := GooglePrompt{Contents: contents}
	if len(systemParts) > 0 && !opts.IsGemmaModel {
		result.SystemInstruction = map[string]interface{}{"parts": systemParts}
	}

	if len(c.missingSignatureToolNames) > 0 {
		seen := map[string]bool{}
		var unique []string
		for _, name := range c.missingSignatureToolNames {
			if !seen[name] {
				seen[name] = true
				unique = append(unique, "`"+name+"`")
			}
		}
		message := fmt.Sprintf("Replayed %d `functionCall` part(s) for a Gemini 3 model without a `thoughtSignature` (tools: %s). "+
			"Injected the documented `skip_thought_signature_validator` sentinel to keep the request from failing with HTTP 400. "+
			"The likely cause is application code that drops `providerOptions.google.thoughtSignature` when persisting or serializing assistant tool-call messages. "+
			"See https://ai.google.dev/gemini-api/docs/thought-signatures.", len(c.missingSignatureToolNames), strings.Join(unique, ", "))
		result.Warnings = append(result.Warnings, types.Warning{Type: "other", Message: message, Details: message})
	}

	return result, nil
}

func googleSystemText(msg types.Message) string {
	var texts []string
	for _, part := range msg.Content {
		if t, ok := part.(types.TextContent); ok {
			texts = append(texts, t.Text)
		}
	}
	return strings.Join(texts, "")
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// readProviderOpts returns the per-part Google options/metadata. ProviderOptions
// take precedence over ProviderMetadata (the output-direction mirror).
func (c *googleConverter) readProviderOpts(providerOptions map[string]interface{}, providerMetadata interface{}) map[string]interface{} {
	// Typed-option ruling: Go-typed part options are read in their JSON form.
	sources := []map[string]interface{}{providerutils.NormalizeOptionsJSON(providerOptions), googleMetadataMap(providerMetadata)}
	for _, src := range sources {
		if src == nil {
			continue
		}
		for _, name := range c.names {
			if v, ok := src[name].(map[string]interface{}); ok && v != nil {
				return v
			}
		}
	}
	for _, src := range sources {
		if src == nil {
			continue
		}
		// Cross-namespace fallback (gateway interop).
		if c.isVertexLike {
			if v, ok := src["google"].(map[string]interface{}); ok {
				return v
			}
			continue
		}
		if v, ok := src["googleVertex"].(map[string]interface{}); ok {
			return v
		}
		if v, ok := src["vertex"].(map[string]interface{}); ok {
			return v
		}
	}
	return nil
}

func googleMetadataMap(v interface{}) map[string]interface{} {
	switch m := v.(type) {
	case nil:
		return nil
	case map[string]interface{}:
		return m
	case json.RawMessage:
		if len(m) == 0 {
			return nil
		}
		// The metadata object as TS holds it: a number beyond the double
		// range is Infinity (ruling 4), not a reason to drop the metadata.
		var out map[string]interface{}
		if jsonexact.UnmarshalPlain(m, &out) != nil {
			return nil
		}
		return out
	}
	return nil
}

func stringOpt(opts map[string]interface{}, key string) string {
	if opts == nil {
		return ""
	}
	v, ok := opts[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return cycleguard.Sprint(v)
}

// optStringPresent is TS `opts?.[key] != null ? String(opts[key]) :
// undefined`: a present empty string counts.
func optStringPresent(opts map[string]interface{}, key string) (string, bool) {
	if opts == nil {
		return "", false
	}
	v, ok := opts[key]
	if !ok || v == nil {
		return "", false
	}
	if s, ok := v.(string); ok {
		return s, true
	}
	return cycleguard.Sprint(v), true
}

func asToolResult(part types.ContentPart) (types.ToolResultContent, bool) {
	switch p := part.(type) {
	case types.ToolResultContent:
		return p, true
	case *types.ToolResultContent:
		if p != nil {
			return *p, true
		}
	}
	return types.ToolResultContent{}, false
}

// ── user ─────────────────────────────────────────────────────────────────────

func (c *googleConverter) convertUser(msg types.Message) ([]map[string]interface{}, error) {
	parts := make([]map[string]interface{}, 0, len(msg.Content))
	for _, part := range msg.Content {
		switch p := part.(type) {
		case types.TextContent:
			parts = append(parts, map[string]interface{}{"text": p.Text})
		case types.ImageContent:
			if p.URL != "" {
				mimeType := p.MimeType
				// TS isFullMediaType: "", "image", "image/" and "image/*" are
				// not full media types.
				if !fileutil.IsFullMediaType(mimeType) {
					mimeType = "image/jpeg"
				}
				parts = append(parts, map[string]interface{}{
					"fileData": map[string]interface{}{"mimeType": mimeType, "fileUri": p.URL},
				})
			} else {
				parts = append(parts, map[string]interface{}{
					"inlineData": map[string]interface{}{"mimeType": p.MimeType, "data": base64.StdEncoding.EncodeToString(p.Image)},
				})
			}
		case types.FileContent:
			fp, err := c.fileContentPart(p, false)
			if err != nil {
				return nil, err
			}
			parts = append(parts, fp)
		case types.CustomContent:
			if googleOpts, ok := providerutils.NormalizeOptionsJSON(p.ProviderOptions)["google"].(map[string]interface{}); ok {
				block := map[string]interface{}{}
				for k, v := range googleOpts {
					block[k] = v
				}
				parts = append(parts, block)
			}
		}
	}
	return parts, nil
}

type googleFile struct {
	mediaType string
	url       string
	// originalURL is FileData.OriginalURL: the caller's URL string when its
	// WHATWG serialization (url) differs (TS data.originalUrl).
	originalURL string
	reference   string
	// referenceMap is the provider reference map (TS data.reference); the
	// legacy single-id reference stays in reference. isReference is set for
	// every part whose data is a provider reference, also when the map is nil
	// or empty: resolving it then fails instead of sending an empty file.
	referenceMap types.ProviderReference
	isReference  bool
	text         string
	hasText      bool
	// data is the inline bytes (empty for a base64 string payload).
	data []byte
	// raw is a base64 string payload (FileData.DataString), sent unchanged
	// (TS convertToBase64 returns a string as is); media type detection
	// decodes only its sniffed prefix (TS detectMediaType decodePrefix).
	raw string
}

// fileURI is TS `url.protocol === 'gs:' && originalUrl != null ?
// originalUrl : url.toString()`: a Cloud Storage object name is sent as the
// caller wrote it. f.url is the serialized URL, so its scheme is lowercase.
func (f googleFile) fileURI() string {
	if f.originalURL != "" && strings.HasPrefix(f.url, "gs:") {
		return f.originalURL
	}
	return f.url
}

// hasData reports whether the file carries inline data.
func (f googleFile) hasData() bool { return len(f.data) > 0 || f.raw != "" }

// base64Data is TS convertToBase64(part.data.data): a string payload as is,
// bytes encoded.
func (f googleFile) base64Data() string {
	if f.raw != "" {
		return f.raw
	}
	return base64.StdEncoding.EncodeToString(f.data)
}

func (c *googleConverter) resolveFile(file types.FileContent) googleFile {
	f := googleFile{mediaType: firstNonEmpty(file.MediaType, file.MimeType, file.FileData.MediaType)}
	f.url = firstNonEmpty(file.URL, file.FileData.URL)
	f.originalURL = file.FileData.OriginalURL
	f.reference = file.Reference
	if f.reference == "" && (len(file.FileData.Reference) > 0 || file.FileData.Type == types.FileDataTypeReference) {
		f.referenceMap = file.FileData.Reference
		f.isReference = true
	}
	if file.Text != "" || file.FileData.Type == types.FileDataTypeText {
		f.text = firstNonEmpty(file.Text, file.FileData.Text)
		f.hasText = true
	}
	f.data = file.Data
	if len(f.data) == 0 {
		f.data = file.FileData.Data
		if len(f.data) == 0 && file.FileData.DataString != "" {
			f.raw = file.FileData.DataString
		}
	}
	return f
}

// googleVideoFPS is z.number().gt(0).max(24) (TS googleVideoMetadataSchema
// fps).
func googleVideoFPS(v interface{}, present bool, path []interface{}) *zodlite.Issue {
	if bad := zodlite.Max(zodlite.Number, 24)(v, present, path); bad != nil {
		return bad
	}
	if f, ok := v.(float64); ok && f <= 0 {
		return &zodlite.Issue{Path: path, Code: "too_small", Origin: "number", Minimum: 0, Exclusive: true, Continue: true, Message: "Too small: expected number to be >0"}
	}
	return nil
}

// googlePositiveInt is z.number().int().min(1).
var googlePositiveInt = zodlite.Min(zodlite.Int, 1)

// googleFilePartOptionsSchema mirrors TS googleFilePartOptionsSchema
// (google-file-part-options.ts, afb4e69924): the per-file options of a user
// file part and of a tool-result file.
var googleFilePartOptionsSchema = zodlite.Object(
	zodlite.F("mediaResolution", zodlite.Optional(zodlite.Object(
		zodlite.F("level", zodlite.Enum("MEDIA_RESOLUTION_LOW", "MEDIA_RESOLUTION_MEDIUM", "MEDIA_RESOLUTION_HIGH")),
	))),
	zodlite.F("documentMetadata", zodlite.Optional(zodlite.Object(
		zodlite.F("startPage", zodlite.Optional(googlePositiveInt)),
		zodlite.F("endPage", zodlite.Optional(googlePositiveInt)),
		zodlite.F("contentLayers", zodlite.Optional(zodlite.Array(zodlite.Enum("PAGE_IMAGE", "PAGE_TEXT")))),
	))),
	zodlite.F("spreadsheetMetadata", zodlite.Optional(zodlite.Object(
		zodlite.F("sheetIndex", zodlite.Optional(googlePositiveInt)),
		zodlite.F("visibleCells", zodlite.Optional(zodlite.String)),
		zodlite.F("contentLayers", zodlite.Optional(zodlite.Array(zodlite.Enum("DATA", "FORMULAS", "VISUAL")))),
	))),
	zodlite.F("audioMetadata", zodlite.Optional(zodlite.Object(
		zodlite.F("startOffset", zodlite.Optional(zodlite.String)),
		zodlite.F("endOffset", zodlite.Optional(zodlite.String)),
	))),
	zodlite.F("videoMetadata", zodlite.Optional(zodlite.Object(
		zodlite.F("startOffset", zodlite.Optional(zodlite.String)),
		zodlite.F("endOffset", zodlite.Optional(zodlite.String)),
		zodlite.F("fps", zodlite.Optional(googleVideoFPS)),
		zodlite.F("contentLayers", zodlite.Optional(zodlite.Array(zodlite.Enum("FRAMES", "AUDIO", "TRANSCRIPT")))),
	))),
)

// googleOptionPick lists the keys zod keeps, in schema order, for one object.
type googleOptionPick struct {
	key      string
	children []googleOptionPick
}

var googleFilePartOptionsPick = []googleOptionPick{
	{"mediaResolution", []googleOptionPick{{"level", nil}}},
	{"documentMetadata", []googleOptionPick{{"startPage", nil}, {"endPage", nil}, {"contentLayers", nil}}},
	{"spreadsheetMetadata", []googleOptionPick{{"sheetIndex", nil}, {"visibleCells", nil}, {"contentLayers", nil}}},
	{"audioMetadata", []googleOptionPick{{"startOffset", nil}, {"endOffset", nil}}},
	{"videoMetadata", []googleOptionPick{{"startOffset", nil}, {"endOffset", nil}, {"fps", nil}, {"contentLayers", nil}}},
}

// pickGoogleOptions is zod's object output: only the declared keys, in
// declaration order.
func pickGoogleOptions(value map[string]interface{}, picks []googleOptionPick) *jsonorder.Object {
	out := jsonorder.New()
	for _, pick := range picks {
		v, ok := value[pick.key]
		if !ok {
			continue
		}
		if nested, isMap := v.(map[string]interface{}); isMap && pick.children != nil {
			out.Set(pick.key, pickGoogleOptions(nested, pick.children))
			continue
		}
		out.Set(pick.key, v)
	}
	return out
}

// googleFilePartOptions parses a file part's per-file Google options (TS
// getGoogleFilePartOptions): entries with a null value are dropped, then the
// rest is validated; the result holds only the declared keys, in schema
// order, ready to be spread next to fileData / inlineData. An invalid value
// is an error (TS throws the ZodError; Go returns a validation error with its
// issues). Absent options give nil.
func (c *googleConverter) googleFilePartOptions(providerOptions map[string]interface{}) (*jsonorder.Object, error) {
	raw := c.readProviderOpts(providerOptions, nil)
	filtered := make(map[string]interface{}, len(raw))
	for key, value := range raw {
		if value != nil {
			filtered[key] = value
		}
	}
	data := jsonStringify(filtered)
	// TS schema.parse of the caller's object: no secureJsonParse, so a
	// __proto__ / constructor.prototype key is an ordinary (stripped) key.
	if message := zodlite.ValidationMessagePlain(googleFilePartOptionsSchema, data); message != "" {
		return nil, providererrors.NewValidationErrorWithContext(zodlite.CompactJSON(data), zodlite.IssueText(message), nil, &providererrors.ValidationContext{})
	}
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(data), &parsed); err != nil {
		return nil, err
	}
	out := pickGoogleOptions(parsed, googleFilePartOptionsPick)
	if len(out.Keys()) == 0 {
		return nil, nil
	}
	return out, nil
}

// spreadGoogleFilePartOptions adds the options to a file / inline data part
// (TS `...metadata`).
func spreadGoogleFilePartOptions(part map[string]interface{}, options *jsonorder.Object) {
	if options == nil {
		return
	}
	for _, key := range options.Keys() {
		value, _ := options.Get(key)
		part[key] = value
	}
}

// fileContentPart converts a file part. assistant=true applies the TS
// assistant-side rules (URLs rejected, thought flag honored).
func (c *googleConverter) fileContentPart(file types.FileContent, assistant bool) (map[string]interface{}, error) {
	if !assistant {
		options, err := c.googleFilePartOptions(file.ProviderOptions)
		if err != nil {
			return nil, err
		}
		part, err := c.fileContentPartData(file, assistant)
		if err == nil {
			// TS spreads the file options next to fileData / inlineData in
			// all four user file branches.
			spreadGoogleFilePartOptions(part, options)
		}
		return part, err
	}
	return c.fileContentPartData(file, assistant)
}

func (c *googleConverter) fileContentPartData(file types.FileContent, assistant bool) (map[string]interface{}, error) {
	f := c.resolveFile(file)
	switch {
	case f.url != "":
		if assistant {
			return nil, googleUnsupported("File data URLs in assistant messages are not supported")
		}
		// TS resolveFullMediaType: a top-level-only media type ("image",
		// "image/*") on a URL part fails, since it is not inline bytes.
		mimeType, err := googleResolveFullMediaType(f.mediaType, nil, false)
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{
			"fileData": map[string]interface{}{"mimeType": mimeType, "fileUri": f.fileURI()},
		}, nil
	case f.reference != "" || f.isReference:
		if c.isVertexLike {
			return nil, googleUnsupported("file parts with provider references")
		}
		mimeType := f.mediaType
		if !assistant {
			// TS user parts: resolveFullMediaType, which throws for a
			// top-level-only type that is not inline bytes.
			var err error
			if mimeType, err = googleResolveFullMediaType(f.mediaType, nil, false); err != nil {
				return nil, err
			}
		}
		fileURI := f.reference
		if f.isReference {
			id, err := providerutils.ResolveProviderReference(f.referenceMap, "google")
			if err != nil {
				return nil, err
			}
			fileURI = id
		}
		return map[string]interface{}{
			"fileData": map[string]interface{}{"mimeType": mimeType, "fileUri": fileURI},
		}, nil
	case f.hasText:
		mimeType := "text/plain"
		if isFullMediaType(f.mediaType) {
			mimeType = f.mediaType
		}
		return map[string]interface{}{
			"inlineData": map[string]interface{}{"mimeType": mimeType, "data": base64.StdEncoding.EncodeToString([]byte(f.text))},
		}, nil
	default:
		mimeType := f.mediaType
		if !assistant {
			var err error
			if mimeType, err = f.resolveInlineMediaType(); err != nil {
				return nil, err
			}
		}
		return map[string]interface{}{
			"inlineData": map[string]interface{}{"mimeType": mimeType, "data": f.base64Data()},
		}, nil
	}
}

// resolveInlineMediaType is googleResolveFullMediaType for the file's inline
// payload: bytes, or a base64 string of which TS detectMediaType decodes only
// the sniffed prefix (decodePrefix), so a bad tail is still detected and a
// bad prefix is the decode error (atob throws).
func (f googleFile) resolveInlineMediaType() (string, error) {
	if f.raw == "" || isFullMediaType(f.mediaType) || f.mediaType == "" {
		return googleResolveFullMediaType(f.mediaType, f.data, true)
	}
	top, _, _ := strings.Cut(f.mediaType, "/")
	detected, ok, err := fileutil.DetectMediaTypeSignatureBase64(f.raw, top)
	if err != nil {
		return "", err
	}
	if ok {
		return detected, nil
	}
	return "", googleUnsupported(fmt.Sprintf("file of media type \"%s\" must specify subtype since it could not be auto-detected", f.mediaType))
}

// googleResolveFullMediaType ports TS resolveFullMediaType for a user file
// part: a full media type is kept; a top-level type ("image", "image/*") is
// completed by sniffing inline bytes, and fails otherwise.
func googleResolveFullMediaType(mediaType string, data []byte, inline bool) (string, error) {
	if isFullMediaType(mediaType) || mediaType == "" {
		return mediaType, nil
	}
	if inline {
		top, _, _ := strings.Cut(mediaType, "/")
		if detected, ok := fileutil.DetectMediaTypeSignature(data, top); ok {
			return detected, nil
		}
		return "", googleUnsupported(fmt.Sprintf("file of media type \"%s\" must specify subtype since it could not be auto-detected", mediaType))
	}
	return "", googleUnsupported(fmt.Sprintf("file of media type \"%s\" must specify subtype since it is not passed as inline bytes", mediaType))
}

// googleUnsupported is the UnsupportedFunctionalityError TS throws.
func googleUnsupported(functionality string) error {
	return &providererrors.UnsupportedFunctionalityError{
		Functionality: functionality,
		Message:       fmt.Sprintf("'%s' functionality not supported.", functionality),
	}
}

// ── assistant ────────────────────────────────────────────────────────────────

type googleToolCall struct {
	id               string
	toolName         string
	input            interface{}
	inputRaw         string // wire text of the input; gives the key order
	providerExecuted bool
	opts             map[string]interface{}
	thoughtSignature string
}

func (c *googleConverter) assistantParts(msg types.Message) []interface{} {
	seen := map[string]bool{}
	out := make([]interface{}, 0, len(msg.Content)+len(msg.ToolCalls))
	for _, part := range msg.Content {
		switch p := part.(type) {
		case types.ToolCallContent:
			seen[p.ToolCallID] = true
		case *types.ToolCallContent:
			if p != nil {
				seen[p.ToolCallID] = true
			}
		}
		out = append(out, part)
	}
	for _, tc := range msg.ToolCalls {
		if tc.ID != "" && seen[tc.ID] {
			continue
		}
		out = append(out, tc)
	}
	return out
}

func (c *googleConverter) toolCallFrom(part interface{}) (googleToolCall, bool) {
	switch p := part.(type) {
	case *types.ToolCallContent:
		if p == nil {
			return googleToolCall{}, false
		}
		return c.toolCallFrom(*p)
	case types.ToolCallContent:
		var input interface{}
		if p.Arguments != nil {
			input = p.Arguments
		} else if p.Input != "" {
			// TS secureJsonParse: a forbidden prototype key is a parse
			// failure, so the input stays the raw string.
			if v, ok := SecureJSONParse(p.Input); ok {
				input = v
			} else {
				input = p.Input
			}
		}
		return googleToolCall{
			id: p.ToolCallID, toolName: p.ToolName, input: input, inputRaw: p.Input, providerExecuted: p.ProviderExecuted,
			opts: c.readProviderOpts(p.ProviderOptions, p.ProviderMetadata), thoughtSignature: p.ThoughtSignature,
		}, true
	case types.ToolCall:
		var input interface{}
		if p.Arguments != nil {
			input = p.Arguments
		} else if p.RawArguments != "" {
			// TS secureJsonParse: a forbidden prototype key is a parse
			// failure, so the input stays the raw string.
			if v, ok := SecureJSONParse(p.RawArguments); ok {
				input = v
			} else {
				input = p.RawArguments
			}
		}
		return googleToolCall{
			id: p.ID, toolName: p.ToolName, input: input, inputRaw: p.RawArguments, providerExecuted: p.ProviderExecuted,
			opts: c.readProviderOpts(nil, p.ProviderMetadata), thoughtSignature: p.ThoughtSignature,
		}, true
	}
	return googleToolCall{}, false
}

func (c *googleConverter) convertAssistant(msg types.Message) ([]map[string]interface{}, error) {
	parts := make([]map[string]interface{}, 0)
	modelResponseHasSignedFunctionCall := false

	for _, raw := range c.assistantParts(msg) {
		switch p := raw.(type) {
		case types.TextContent:
			// TS fd7e8a75d7: an empty text part is kept when it carries a
			// thoughtSignature (a standalone signature keeps its position).
			sig, ok := optStringPresent(c.readProviderOpts(p.ProviderOptions, p.ProviderMetadata), "thoughtSignature")
			if p.Text == "" && !ok {
				continue
			}
			part := map[string]interface{}{"text": p.Text}
			if ok {
				part["thoughtSignature"] = sig
			}
			parts = append(parts, part)

		case types.ReasoningContent:
			sig, ok := optStringPresent(c.readProviderOpts(p.ProviderOptions, p.ProviderMetadata), "thoughtSignature")
			if !ok && p.Signature != "" {
				sig, ok = p.Signature, true
			}
			if p.Text == "" && !ok {
				continue
			}
			part := map[string]interface{}{"text": p.Text, "thought": true}
			if ok {
				part["thoughtSignature"] = sig
			}
			parts = append(parts, part)

		case types.ReasoningFileContent:
			if p.FileData.URL != "" {
				return nil, googleUnsupported("File data URLs in assistant messages are not supported")
			}
			data := p.Data
			if len(data) == 0 {
				data = p.FileData.Data
			}
			// TS convertToBase64(part.data.data) returns a base64 string
			// as is (convert-to-google-messages.ts:430-438).
			encoded := base64.StdEncoding.EncodeToString(data)
			if len(data) == 0 && p.FileData.DataString != "" {
				encoded = p.FileData.DataString
			}
			part := map[string]interface{}{
				"inlineData": map[string]interface{}{"mimeType": firstNonEmpty(p.MediaType, p.FileData.MediaType), "data": encoded},
				"thought":    true,
			}
			if sig, ok := optStringPresent(c.readProviderOpts(p.ProviderOptions, p.ProviderMetadata), "thoughtSignature"); ok {
				part["thoughtSignature"] = sig
			}
			parts = append(parts, part)

		case types.ImageContent:
			parts = append(parts, map[string]interface{}{
				"inlineData": map[string]interface{}{"mimeType": p.MimeType, "data": base64.StdEncoding.EncodeToString(p.Image)},
			})

		case types.FileContent:
			part, err := c.fileContentPart(p, true)
			if err != nil {
				return nil, err
			}
			opts := c.readProviderOpts(p.ProviderOptions, nil)
			if thought, _ := opts["thought"].(bool); thought {
				part["thought"] = true
			}
			if sig, ok := optStringPresent(opts, "thoughtSignature"); ok {
				part["thoughtSignature"] = sig
			}
			parts = append(parts, part)

		case types.CustomContent:
			if googleOpts, ok := providerutils.NormalizeOptionsJSON(p.ProviderOptions)["google"].(map[string]interface{}); ok {
				block := map[string]interface{}{}
				for k, v := range googleOpts {
					block[k] = v
				}
				parts = append(parts, block)
			}

		case types.ToolResultContent, *types.ToolResultContent:
			tr, _ := asToolResult(raw.(types.ContentPart))
			part, err := c.assistantToolResult(tr)
			if err != nil {
				return nil, err
			}
			if part != nil {
				parts = append(parts, part)
			}

		default:
			tc, ok := c.toolCallFrom(raw)
			if !ok {
				continue
			}
			part, err := c.assistantToolCall(tc, &modelResponseHasSignedFunctionCall)
			if err != nil {
				return nil, err
			}
			parts = append(parts, part)
		}
	}
	return parts, nil
}

func (c *googleConverter) assistantToolCall(tc googleToolCall, hasSigned *bool) (map[string]interface{}, error) {
	if tc.providerExecuted && tc.toolName == "code_execution" {
		// TS codeExecutionInputSchema.parse(typeof input === 'string' ?
		// secureJsonParse(input) : input): language and code are required
		// strings; other keys are stripped.
		input := tc.input
		if s, ok := input.(string); ok {
			v, ok := SecureJSONParse(s)
			if !ok {
				return nil, &providererrors.JSONParseError{Text: s, Cause: fmt.Errorf("invalid JSON in code execution input")}
			}
			input = v
		}
		value, err := googleParseCodeExecution(googleCodeExecutionInputSchema, input)
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{
			"executableCode": map[string]interface{}{"language": value["language"], "code": value["code"]},
		}, nil
	}

	// TS `!= null` checks: a present empty string counts (no sentinel for
	// an empty thoughtSignature; an empty server tool id is still one).
	thoughtSignature, hasSig := optStringPresent(tc.opts, "thoughtSignature")
	if !hasSig && tc.thoughtSignature != "" {
		thoughtSignature, hasSig = tc.thoughtSignature, true
	}
	serverToolCallID, hasServerID := optStringPresent(tc.opts, "serverToolCallId")
	serverToolType, hasServerType := optStringPresent(tc.opts, "serverToolType")
	isServerToolCall := hasServerID && hasServerType
	// Gemini 3 returns a single signature for a parallel function-call response
	// on the first standard function call; later ones legitimately have none.
	skipMitigation := !isServerToolCall && !hasSig && *hasSigned
	effective, hasEffective := thoughtSignature, hasSig
	if !hasSig && c.opts.IsGemini3Model && !skipMitigation {
		c.missingSignatureToolNames = append(c.missingSignatureToolNames, tc.toolName)
		effective, hasEffective = GoogleSkipThoughtSignatureValidator, true
	}
	if !isServerToolCall && hasSig {
		*hasSigned = true
	}

	var part map[string]interface{}
	if isServerToolCall {
		// TS: a string input is secureJsonParse'd, which throws for text
		// that is not JSON.
		args, argsRaw := tc.input, tc.inputRaw
		if s, ok := args.(string); ok {
			v, ok := SecureJSONParse(s)
			if !ok {
				return nil, &providererrors.JSONParseError{Text: s, Cause: fmt.Errorf("invalid JSON in server tool call input")}
			}
			args, argsRaw = v, s
		}
		part = map[string]interface{}{
			"toolCall": map[string]interface{}{"toolType": serverToolType, "args": orderedInput(args, argsRaw), "id": serverToolCallID},
		}
	} else {
		// TS 4ae6986cd8 parseToolCallInput: a string input that is valid
		// JSON is sent as the value it holds.
		args, argsRaw := tc.input, tc.inputRaw
		// A JSON null input (or a string input holding "null") parses to
		// null, which TS sends as `args: null`; only a call with no input at
		// all gets {}.
		parsedNull := args == nil && strings.TrimSpace(argsRaw) != ""
		if s, ok := args.(string); ok {
			if v, ok := SecureJSONParse(s); ok {
				args, argsRaw = v, s
				parsedNull = v == nil
			}
		}
		var fcArgs interface{}
		if !parsedNull {
			if args == nil {
				args = map[string]interface{}{}
			}
			fcArgs = orderedInput(args, argsRaw)
		}
		fc := map[string]interface{}{"name": tc.toolName, "args": fcArgs}
		if c.opts.IncludeFunctionCallIDs && tc.id != "" {
			fc["id"] = tc.id
		}
		part = map[string]interface{}{"functionCall": fc}
	}
	if hasEffective {
		part["thoughtSignature"] = effective
	}
	return part, nil
}

// TS tool/code-execution.ts codeExecutionInputSchema / codeExecutionOutputSchema.
var (
	googleCodeExecutionInputSchema  = zodlite.Object(zodlite.F("language", zodlite.String), zodlite.F("code", zodlite.String))
	googleCodeExecutionOutputSchema = zodlite.Object(zodlite.F("outcome", zodlite.String), zodlite.F("output", zodlite.String))
)

// googleParseCodeExecution is schema.parse(value): an invalid value is the
// validation error (TS throws the ZodError).
func googleParseCodeExecution(schema zodlite.Node, value interface{}) (map[string]interface{}, error) {
	data := jsonStringify(value)
	// TS schema.parse of the prompt value (no secureJsonParse).
	if message := zodlite.ValidationMessagePlain(schema, data); message != "" {
		return nil, providererrors.NewValidationErrorWithContext(zodlite.CompactJSON(data), zodlite.IssueText(message), nil, &providererrors.ValidationContext{})
	}
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(data), &parsed); err != nil {
		return nil, err
	}
	return parsed, nil
}

func (c *googleConverter) assistantToolResult(p types.ToolResultContent) (map[string]interface{}, error) {
	out := resolveGoogleToolOutput(p)
	if p.ToolName == "code_execution" && out.kind == "json" {
		value, err := googleParseCodeExecution(googleCodeExecutionOutputSchema, out.value)
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{
			"codeExecutionResult": map[string]interface{}{"outcome": value["outcome"], "output": value["output"]},
		}, nil
	}
	opts := c.readProviderOpts(p.ProviderOptions, p.ProviderMetadata)
	serverToolCallID := stringOpt(opts, "serverToolCallId")
	serverToolType := stringOpt(opts, "serverToolType")
	if serverToolCallID != "" && serverToolType != "" {
		sig, hasSig := optStringPresent(opts, "thoughtSignature")
		return googleServerToolResponse(p, serverToolType, serverToolCallID, sig, hasSig), nil
	}
	return nil, nil
}

func googleServerToolResponse(p types.ToolResultContent, toolType, id, thoughtSignature string, hasThoughtSignature bool) map[string]interface{} {
	out := resolveGoogleToolOutput(p)
	var response interface{} = map[string]interface{}{}
	if out.kind == "json" {
		response = out.value
	}
	part := map[string]interface{}{
		"toolResponse": map[string]interface{}{"toolType": toolType, "response": response, "id": id},
	}
	if hasThoughtSignature {
		part["thoughtSignature"] = thoughtSignature
	}
	return part
}

// ── tool results ─────────────────────────────────────────────────────────────

type googleToolOutput struct {
	kind    string // text, json, error-text, error-json, content, execution-denied
	value   interface{}
	content []types.ToolResultContentBlock
	reason  string
	// hasReason is TS output.reason != null (an empty reason included).
	hasReason bool
}

func resolveGoogleToolOutput(p types.ToolResultContent) googleToolOutput {
	if p.Output == nil {
		if p.Error != "" {
			return googleToolOutput{kind: "error-text", value: p.Error}
		}
		switch v := p.Result.(type) {
		case string:
			return googleToolOutput{kind: "text", value: v}
		case types.ToolResultOutput:
			return resolveGoogleToolOutput(types.ToolResultContent{Output: &v})
		case *types.ToolResultOutput:
			if v != nil {
				return resolveGoogleToolOutput(types.ToolResultContent{Output: v})
			}
		}
		return googleToolOutput{kind: "json", value: p.Result}
	}
	o := p.Output
	out := googleToolOutput{value: o.Value, content: o.Content, reason: o.Reason, hasReason: o.HasReason()}
	switch o.Type {
	case types.ToolResultOutputError:
		if _, ok := o.Value.(string); ok {
			out.kind = "error-text"
		} else {
			out.kind = "error-json"
		}
	case "":
		out.kind = "json"
	default:
		out.kind = string(o.Type)
	}
	return out
}

func (c *googleConverter) appendFunctionResponse(parts *[]map[string]interface{}, p types.ToolResultContent) error {
	out := resolveGoogleToolOutput(p)
	if out.kind == "content" {
		if c.opts.SupportsFunctionResponseParts {
			return c.appendToolResultParts(parts, p.ToolName, p.ToolCallID, out.content)
		}
		return c.appendLegacyToolResultParts(parts, p.ToolName, p.ToolCallID, out.content)
	}
	var content interface{}
	isError := out.kind == "error-text" || out.kind == "error-json" || out.kind == "execution-denied"
	if out.kind == "execution-denied" {
		content = "Tool call execution denied."
		if out.hasReason {
			content = out.reason
		}
	} else {
		content = serializeFunctionResponseContent(out.value)
	}
	// Errors are sent under response.error and successful results under
	// response.content so the model can tell a failed tool from a result
	// (TS #22209).
	*parts = append(*parts, map[string]interface{}{"functionResponse": c.functionResponseWithKey(p.ToolName, p.ToolCallID, content, isError)})
	return nil
}

// containsJSONSchemaReference reports whether value (a decoded JSON value:
// map[string]interface{}, []interface{}, or a scalar) contains a "$ref" key
// anywhere, recursively. Ports TS convert-to-google-messages.ts
// containsJSONSchemaReference.
func containsJSONSchemaReference(value interface{}) bool {
	return containsJSONSchemaReferenceWith(value, cycleguard.New())
}

// containsJSONSchemaReferenceWith walks with the containers on the current
// path. A value that contains itself cannot be searched to its end, so it
// answers true: the caller then stringifies it, and that reports the cycle.
func containsJSONSchemaReferenceWith(value interface{}, p *cycleguard.Path) bool {
	// done remembers the containers searched without finding a "$ref" (the
	// answer does not depend on the path), so a value that shares a container
	// by many paths is searched once per container.
	done := p.Done()
	switch v := value.(type) {
	case []interface{}:
		tok, skip := done.Visit(value, p)
		if skip {
			return false
		}
		ref, err := p.Enter(v)
		if err != nil {
			return true
		}
		defer p.Leave(ref)
		for _, item := range v {
			if containsJSONSchemaReferenceWith(item, p) {
				return true
			}
		}
		done.Finish(tok, p)
		return false
	case map[string]interface{}:
		tok, skip := done.Visit(value, p)
		if skip {
			return false
		}
		ref, err := p.Enter(v)
		if err != nil {
			return true
		}
		defer p.Leave(ref)
		for key, nested := range v {
			if key == "$ref" || containsJSONSchemaReferenceWith(nested, p) {
				return true
			}
		}
		done.Finish(tok, p)
		return false
	default:
		return false
	}
}

// serializeFunctionResponseContent ports TS convert-to-google-messages.ts
// serializeFunctionResponseContent: Google reserves {$ref: displayName} in
// structured function responses for multimodal parts, which conflicts with
// JSON Schema $ref, so a value containing "$ref" anywhere is JSON-stringified
// to preserve it as-is without triggering Google's reference handling.
func serializeFunctionResponseContent(value interface{}) interface{} {
	if !containsJSONSchemaReference(value) {
		return value
	}
	encoded, err := jsonstr.Marshal(value)
	if err != nil {
		return value
	}
	return string(encoded)
}

func (c *googleConverter) functionResponse(toolName, toolCallID string, content interface{}) map[string]interface{} {
	return c.functionResponseWithKey(toolName, toolCallID, content, false)
}

// functionResponseWithKey builds a functionResponse part whose payload is
// response.error when isError, else response.content.
func (c *googleConverter) functionResponseWithKey(toolName, toolCallID string, content interface{}, isError bool) map[string]interface{} {
	key := "content"
	if isError {
		key = "error"
	}
	fr := map[string]interface{}{
		"name":     toolName,
		"response": map[string]interface{}{"name": toolName, key: content},
	}
	if c.opts.IncludeFunctionCallIDs && toolCallID != "" {
		fr["id"] = toolCallID
	}
	return fr
}

// googleFilesURLPattern is TS googleFilesUrlPattern (google-supported-file-url.ts):
// a Gemini Files API URL.
var googleFilesURLPattern = regexp.MustCompile(`^https://generativelanguage\.googleapis\.com/v1beta/files/.*$`)

var googleDataURLRegex = regexp.MustCompile(`(?s)^data:([^;,]+);base64,(.+)$`)

// isFunctionResponseURLSupported reports whether url may be forwarded
// directly as functionResponse.parts[].fileData for mediaType, per TS
// isUrlSupported (provider-utils/src/is-url-supported.ts): a pattern under
// the exact media type, its `type/*` prefix, or the wildcard "*"/"*/*" must
// match the URL (scheme and host lowercased, path and query case-sensitive). The matching algorithm itself is shared with
// pkg/ai's SupportedURLCheckerFromPatterns via providerutils.MatchesSupportedURL
// (pkg/ai cannot import this package without an import cycle, so the shared
// logic lives in pkg/providerutils, which both already import).
func (c *googleConverter) isFunctionResponseURLSupported(mediaType, url string) bool {
	return providerutils.MatchesSupportedURL(c.functionResponseURLPatterns, mediaType, url)
}

// appendToolResultParts implements the Gemini 3+ multimodal functionResponse
// format: text goes into response.content, inline files into parts[].
func (c *googleConverter) appendToolResultParts(parts *[]map[string]interface{}, toolName, toolCallID string, blocks []types.ToolResultContentBlock) error {
	var textParts []string
	var responseParts []map[string]interface{}

	for _, block := range blocks {
		block = legacyImageBlockAsFile(block)
		switch b := block.(type) {
		case types.TextContentBlock:
			textParts = append(textParts, b.Text)
		case types.FileContentBlock:
			// TS getGoogleFilePartOptions: the per-file options of a
			// tool-result file go next to its inlineData / fileData (an
			// invalid value fails the conversion, also for a part that ends
			// up as text).
			options, err := c.googleFilePartOptions(b.ProviderOptions)
			if err != nil {
				return err
			}
			f := c.resolveFile(fileBlockToContent(b))
			switch {
			case f.url != "":
				if m := googleDataURLRegex.FindStringSubmatch(f.url); m != nil {
					part := map[string]interface{}{
						"inlineData": map[string]interface{}{"mimeType": m[1], "data": m[2]},
					}
					spreadGoogleFilePartOptions(part, options)
					responseParts = append(responseParts, part)
				} else if supported := f.fileURI(); isFullMediaType(f.mediaType) &&
					((!c.isVertexLike && googleFilesURLPattern.MatchString(supported)) || c.isFunctionResponseURLSupported(f.mediaType, supported)) {
					// Forward a supported non-data URL (a Gemini Files API
					// URL on the Gemini API, gs:// on Vertex, Gemini 3+)
					// directly instead of inlining it as text.
					// Ports TS convert-to-google-messages.ts appendToolResultParts
					// (ai@7.0.118 commit bc49f786f0, afb4e69924).
					part := map[string]interface{}{
						"fileData": map[string]interface{}{"mimeType": f.mediaType, "fileUri": supported},
					}
					spreadGoogleFilePartOptions(part, options)
					responseParts = append(responseParts, part)
				} else {
					textParts = append(textParts, googleJSONText(b))
				}
			case (f.reference != "" || f.isReference) && !c.isVertexLike:
				// TS: a provider reference becomes fileData with the Google
				// file URI (not on Vertex, where it stays text).
				mediaType, err := googleResolveFullMediaType(f.mediaType, nil, false)
				if err != nil {
					return err
				}
				fileURI := f.reference
				if f.isReference {
					id, err := providerutils.ResolveProviderReference(f.referenceMap, "google")
					if err != nil {
						return err
					}
					fileURI = id
				}
				part := map[string]interface{}{
					"fileData": map[string]interface{}{"mimeType": mediaType, "fileUri": fileURI},
				}
				spreadGoogleFilePartOptions(part, options)
				responseParts = append(responseParts, part)
			case f.hasData() || googleInlineData(b):
				// TS resolveFullMediaType: complete a top-level media type by
				// sniffing the bytes; it throws when that fails.
				mediaType, err := f.resolveInlineMediaType()
				if err != nil {
					return err
				}
				part := map[string]interface{}{
					"inlineData": map[string]interface{}{"mimeType": mediaType, "data": f.base64Data()},
				}
				spreadGoogleFilePartOptions(part, options)
				responseParts = append(responseParts, part)
			default:
				textParts = append(textParts, googleJSONText(b))
			}
		default:
			textParts = append(textParts, googleJSONText(block))
		}
	}

	responseContent := "Tool executed successfully."
	if len(textParts) > 0 {
		responseContent = strings.Join(textParts, "\n")
	}
	fr := c.functionResponse(toolName, toolCallID, responseContent)
	if len(responseParts) > 0 {
		fr["parts"] = responseParts
	}
	*parts = append(*parts, map[string]interface{}{"functionResponse": fr})
	return nil
}

// appendLegacyToolResultParts implements the pre-Gemini-3 fallback: text
// becomes a functionResponse; inline files become top-level inlineData parts
// followed by a descriptive text part.
func (c *googleConverter) appendLegacyToolResultParts(parts *[]map[string]interface{}, toolName, toolCallID string, blocks []types.ToolResultContentBlock) error {
	appendInline := func(mediaType, data string) {
		kind := "file"
		if strings.HasPrefix(mediaType, "image/") || mediaType == "image" {
			kind = "image"
		}
		*parts = append(*parts,
			map[string]interface{}{
				"inlineData": map[string]interface{}{"mimeType": mediaType, "data": data},
			},
			map[string]interface{}{"text": "Tool executed successfully and returned this " + kind + " as a response"},
		)
	}
	for _, block := range blocks {
		block = legacyImageBlockAsFile(block)
		switch b := block.(type) {
		case types.TextContentBlock:
			*parts = append(*parts, map[string]interface{}{"functionResponse": c.functionResponse(toolName, toolCallID, b.Text)})
		case types.FileContentBlock:
			f := c.resolveFile(fileBlockToContent(b))
			if f.url == "" && f.reference == "" && !f.hasText && (f.hasData() || googleInlineData(b)) {
				mediaType, err := f.resolveInlineMediaType()
				if err != nil {
					return err
				}
				appendInline(mediaType, f.base64Data())
			} else {
				*parts = append(*parts, map[string]interface{}{"text": googleJSONText(b)})
			}
		default:
			*parts = append(*parts, map[string]interface{}{"text": googleJSONText(block)})
		}
	}
	return nil
}

// googleInlineData reports a file block declared as inline data (TS
// `data.type === 'data'`): it is sent as inlineData even when the payload is
// empty, as the legacy image block with no bytes always was.
func googleInlineData(b types.FileContentBlock) bool {
	return b.FileData.Type == types.FileDataTypeData
}

// legacyImageBlockAsFile maps the legacy image block to TS's file item with
// inline data, so it takes the file path: a bare "image" or "image/*" media
// type is completed by sniffing the bytes (resolveFullMediaType) and fails
// when that is not possible.
func legacyImageBlockAsFile(block types.ToolResultContentBlock) types.ToolResultContentBlock {
	img, ok := block.(types.ImageContentBlock)
	if !ok {
		return block
	}
	return types.FileContentBlock{
		FileData:        types.FileData{Type: types.FileDataTypeData, Data: img.Data},
		MediaType:       img.MediaType,
		ProviderOptions: img.ProviderOptions,
	}
}

func fileBlockToContent(b types.FileContentBlock) types.FileContent {
	return types.FileContent{
		FileData: b.FileData, Data: b.Data, MediaType: b.MediaType, Filename: b.Filename,
		URL: b.URL, Reference: b.Reference, Text: b.Text, ProviderOptions: b.ProviderOptions,
	}
}

func googleJSONText(v interface{}) string {
	data, err := jsonstr.Marshal(v)
	if err != nil {
		return cycleguard.Sprint(v)
	}
	return string(data)
}
