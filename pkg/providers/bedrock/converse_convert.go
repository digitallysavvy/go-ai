package bedrock

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf16"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock/internal/modelcatalog"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func base64Encode(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

// isMistralModel reports whether modelID identifies a Mistral model on
// Bedrock. Mistral models require 9-character alphanumeric tool call IDs (the
// toolCallIdFormat cell of the model's matrix row, TS isMistralModel).
func isMistralModel(modelID string) bool {
	return modelcatalog.LanguageModel(modelID).ToolCallIDFormat == modelcatalog.ToolCallIDMistral
}

// validMistralToolCallIDPattern matches TS /^[a-zA-Z0-9]{9}$/.
var validMistralToolCallIDPattern = regexp.MustCompile(`^[a-zA-Z0-9]{9}$`)

const base62Characters = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
const normalizedToolCallIDLength = 9

// normalizeToolCallID rewrites toolCallID into Mistral's required 9-char
// alphanumeric form when isMistral is true, otherwise returns it unchanged.
// Passthrough IDs already matching ^[a-zA-Z0-9]{9}$ are preserved; anything
// else is deterministically hashed via FNV-1a (64-bit) and base62-encoded,
// mirroring TS normalize-tool-call-id.ts convertToBase62Hash exactly (same
// hash constants, same base62 alphabet/order, same digit-extraction loop).
func normalizeToolCallID(toolCallID string, isMistral bool) string {
	if !isMistral {
		return toolCallID
	}
	if validMistralToolCallIDPattern.MatchString(toolCallID) {
		return toolCallID
	}
	return convertToBase62Hash(toolCallID)
}

// convertToBase62Hash ports TS normalize-tool-call-id.ts#convertToBase62Hash.
// FNV-1a 64-bit is computed over UTF-16 code units (mirroring
// value.charCodeAt(i)) and is deterministic across runtimes; Go's uint64
// arithmetic wraps modulo 2^64 exactly like TS's `& fnv64BitMask` after each
// multiplication, so no explicit masking is needed.
func convertToBase62Hash(value string) string {
	const fnvOffsetBasis64 uint64 = 14695981039346656037
	const fnvPrime64 uint64 = 1099511628211

	hash := fnvOffsetBasis64
	for _, codeUnit := range utf16.Encode([]rune(value)) {
		hash ^= uint64(codeUnit)
		hash *= fnvPrime64
	}

	base62Length := uint64(len(base62Characters))
	normalizedToolCallIDSpace := uint64(1)
	for i := 0; i < normalizedToolCallIDLength; i++ {
		normalizedToolCallIDSpace *= base62Length
	}

	base62Value := hash % normalizedToolCallIDSpace
	result := make([]byte, normalizedToolCallIDLength)
	for i := normalizedToolCallIDLength - 1; i >= 0; i-- {
		result[i] = base62Characters[base62Value%base62Length]
		base62Value /= base62Length
	}
	return string(result)
}

// sanitizeToolName ports TS convert-to-amazon-bedrock-chat-messages.ts#sanitizeToolName.
func sanitizeToolName(toolName string) string {
	sanitized := invalidToolNameCharsPattern.ReplaceAllString(toolName, "")
	if sanitized == "" {
		return "_"
	}
	return sanitized
}

var invalidToolNameCharsPattern = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// whitespacePattern is the JS /\s+/g class (RE2 \s lacks \v, NBSP and the
// Unicode spaces, which JS collapses to a single space before they are stripped).
var whitespacePattern = regexp.MustCompile(providerutils.JSRegexpSpace + `+`)
var invalidDocumentNameCharsPattern = regexp.MustCompile(`[^a-zA-Z0-9 ()\[\]-]`)

// sanitizeDocumentName ports TS
// convert-to-amazon-bedrock-chat-messages.ts#sanitizeDocumentName: strip the
// extension, collapse whitespace, remove invalid characters, trim, cut to 200
// characters, and trim again.
func sanitizeDocumentName(filename string) string {
	name := stripBedrockFileExtension(filename)
	name = whitespacePattern.ReplaceAllString(name, " ")
	name = invalidDocumentNameCharsPattern.ReplaceAllString(name, "")
	name = providerutils.JSTrim(name)
	if len(name) > 200 {
		name = name[:200]
	}
	return providerutils.JSTrim(name)
}

func stripBedrockFileExtension(filename string) string {
	if dot := strings.Index(filename, "."); dot >= 0 {
		return filename[:dot]
	}
	return filename
}

// toBedrockToolInput wraps a non-object tool-call input as
// {"rawInvalidInput": value}, matching TS
// convert-to-amazon-bedrock-chat-messages.ts#toBedrockToolInput (Bedrock
// requires tool input to be an object).
func toBedrockToolInput(input string, arguments map[string]interface{}) map[string]interface{} {
	if arguments != nil {
		return arguments
	}
	if input == "" {
		return map[string]interface{}{}
	}
	var decoded interface{}
	if err := json.Unmarshal([]byte(input), &decoded); err == nil {
		if m, ok := decoded.(map[string]interface{}); ok {
			return m
		}
		// TS 4ae6986cd8: a string input whose text is a JSON object is sent
		// as that object.
		if _, v, ok := prompt.JSONStringToolInput(input); ok {
			if m, ok := v.(map[string]interface{}); ok {
				return m
			}
		}
		return map[string]interface{}{"rawInvalidInput": decoded}
	}
	return map[string]interface{}{"rawInvalidInput": input}
}

// ─── Media type / format mapping ──────────────────────────────────────────

func bedrockImageFormat(mediaType string) (string, error) {
	switch mediaType {
	case "image/jpeg":
		return "jpeg", nil
	case "image/png":
		return "png", nil
	case "image/gif":
		return "gif", nil
	case "image/webp":
		return "webp", nil
	default:
		return "", bedrockUnsupported("image mime type: "+mediaType, "Unsupported image mime type: "+mediaType+", expected one of: image/jpeg, image/png, image/gif, image/webp")
	}
}

func bedrockDocumentFormat(mediaType string) (string, error) {
	switch mediaType {
	case "application/pdf":
		return "pdf", nil
	case "text/csv":
		return "csv", nil
	case "application/msword":
		return "doc", nil
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return "docx", nil
	case "application/vnd.ms-excel":
		return "xls", nil
	case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return "xlsx", nil
	case "text/html":
		return "html", nil
	case "text/plain":
		return "txt", nil
	case "text/markdown":
		return "md", nil
	default:
		return "", bedrockUnsupported("file mime type: "+mediaType, "Unsupported file mime type: "+mediaType+", expected one of: application/pdf, text/csv, application/msword, application/vnd.openxmlformats-officedocument.wordprocessingml.document, application/vnd.ms-excel, application/vnd.openxmlformats-officedocument.spreadsheetml.sheet, text/html, text/plain, text/markdown")
	}
}

// bedrockVideoFormat maps a video MIME type to a Bedrock video format,
// mirroring TS BEDROCK_VIDEO_MIME_TYPES.
func bedrockVideoFormat(mediaType string) (string, error) {
	switch mediaType {
	case "video/x-matroska":
		return "mkv", nil
	case "video/quicktime":
		return "mov", nil
	case "video/mp4":
		return "mp4", nil
	case "video/webm":
		return "webm", nil
	case "video/x-flv":
		return "flv", nil
	case "video/mpeg":
		return "mpeg", nil
	case "video/mpg":
		return "mpg", nil
	case "video/wmv", "video/x-ms-wmv":
		return "wmv", nil
	case "video/3gpp":
		return "three_gp", nil
	default:
		return "", bedrockUnsupported("video mime type: "+mediaType, "Unsupported video mime type: "+mediaType+", expected one of: video/x-matroska, video/quicktime, video/mp4, video/webm, video/x-flv, video/mpeg, video/mpg, video/wmv, video/x-ms-wmv, video/3gpp")
	}
}

func isFullMediaType(mediaType string) bool {
	slash := strings.Index(mediaType, "/")
	return slash >= 0 && slash < len(mediaType)-1 && mediaType[slash+1:] != "*"
}

func topLevelMediaType(mediaType string) string {
	if slash := strings.Index(mediaType, "/"); slash >= 0 {
		return mediaType[:slash]
	}
	return mediaType
}

func fileContentMediaType(file types.FileContent) string {
	if file.MediaType != "" {
		return file.MediaType
	}
	if file.MimeType != "" {
		return file.MimeType
	}
	return file.FileData.MediaType
}

type bedrockFilePayload struct {
	bytes       string
	raw         []byte
	hasRawBytes bool
	hasData     bool
	// s3URI is set when the file references an s3:// URL rather than inline
	// bytes.
	s3URI string
	// b64 is a base64 string payload (FileData.DataString): sent as is in
	// bytes, and only its sniffed prefix is decoded for media type
	// detection (TS detectMediaType decodePrefix).
	b64 string
}

func fileContentPayload(file types.FileContent) bedrockFilePayload {
	if strings.HasPrefix(file.URL, "s3://") {
		return bedrockFilePayload{s3URI: file.URL}
	}
	if file.FileData.Type == types.FileDataTypeURL && strings.HasPrefix(file.FileData.URL, "s3://") {
		return bedrockFilePayload{s3URI: file.FileData.URL}
	}
	if file.Data != nil {
		return bedrockFilePayload{bytes: base64Encode(file.Data), raw: file.Data, hasRawBytes: true, hasData: true}
	}
	switch file.FileData.Type {
	case types.FileDataTypeData:
		if file.FileData.DataString != "" {
			payload := bedrockFilePayload{bytes: file.FileData.DataString, b64: file.FileData.DataString, hasData: true}
			return payload
		}
		if file.FileData.Data != nil {
			return bedrockFilePayload{bytes: base64Encode(file.FileData.Data), raw: file.FileData.Data, hasRawBytes: true, hasData: true}
		}
		return bedrockFilePayload{hasRawBytes: true, hasData: true}
	case types.FileDataTypeText:
		raw := []byte(file.FileData.Text)
		return bedrockFilePayload{bytes: base64Encode(raw), raw: raw, hasRawBytes: true, hasData: true}
	}
	if file.FileData.Data != nil {
		return bedrockFilePayload{bytes: base64Encode(file.FileData.Data), raw: file.FileData.Data, hasRawBytes: true, hasData: true}
	}
	if file.Text != "" {
		raw := []byte(file.Text)
		return bedrockFilePayload{bytes: base64Encode(raw), raw: raw, hasRawBytes: true, hasData: true}
	}
	return bedrockFilePayload{}
}

func toolResultFileContentPayload(block types.FileContentBlock) (string, bedrockFilePayload, error) {
	if block.Reference != "" || block.FileData.Type == types.FileDataTypeReference {
		return "", bedrockFilePayload{}, bedrockUnsupported(`tool result file data of type "reference"`, "")
	}
	if block.FileData.Type == types.FileDataTypeText {
		// TS: only data and s3 url file parts are tool result content.
		return "", bedrockFilePayload{}, bedrockUnsupported(`tool result file data of type "text"`, "")
	}
	mediaType := block.MediaType
	if mediaType == "" {
		mediaType = block.FileData.MediaType
	}

	url := block.URL
	if url == "" && block.FileData.Type == types.FileDataTypeURL {
		url = block.FileData.URL
	}
	if url != "" {
		if !strings.HasPrefix(url, "s3://") {
			return "", bedrockFilePayload{}, bedrockUnsupported(`tool result file data of type "url"`, "")
		}
		if err := requireFullURLMediaType(mediaType); err != nil {
			return "", bedrockFilePayload{}, err
		}
		return mediaType, bedrockFilePayload{s3URI: url}, nil
	}

	if block.Data != nil {
		return mediaType, bedrockFilePayload{bytes: base64Encode(block.Data), raw: block.Data, hasRawBytes: true, hasData: true}, nil
	}
	if block.FileData.Type == types.FileDataTypeData {
		if block.FileData.DataString != "" {
			payload := bedrockFilePayload{bytes: block.FileData.DataString, b64: block.FileData.DataString, hasData: true}
			return mediaType, payload, nil
		}
		if block.FileData.Data != nil {
			return mediaType, bedrockFilePayload{bytes: base64Encode(block.FileData.Data), raw: block.FileData.Data, hasRawBytes: true, hasData: true}, nil
		}
		return mediaType, bedrockFilePayload{hasRawBytes: true, hasData: true}, nil
	}
	if block.FileData.Data != nil {
		return mediaType, bedrockFilePayload{bytes: base64Encode(block.FileData.Data), raw: block.FileData.Data, hasRawBytes: true, hasData: true}, nil
	}
	return mediaType, bedrockFilePayload{}, fmt.Errorf("unsupported tool result file data for media type: %s", mediaType)
}

func resolveBedrockDataMediaType(mediaType string, payload bedrockFilePayload) (string, error) {
	if isFullMediaType(mediaType) {
		return mediaType, nil
	}
	// TS resolveFullMediaType: sniff the subtype from inline bytes with the
	// signature table of the top-level type.
	switch {
	case payload.b64 != "":
		// A prefix that is not base64 throws in TS (atob).
		detected, ok, err := fileutil.DetectMediaTypeSignatureBase64(payload.b64, topLevelMediaType(mediaType))
		if err != nil {
			return "", err
		}
		if ok {
			return detected, nil
		}
	case payload.hasRawBytes:
		if detected, ok := fileutil.DetectMediaTypeSignature(payload.raw, topLevelMediaType(mediaType)); ok {
			return detected, nil
		}
	}
	return "", bedrockUnsupported(fmt.Sprintf("file of media type \"%s\" must specify subtype since it could not be auto-detected", mediaType), "")
}

// requireFullURLMediaType is TS resolveFullMediaType for a url part: a bare or
// wildcard media type cannot be sniffed without inline bytes.
func requireFullURLMediaType(mediaType string) error {
	if isFullMediaType(mediaType) {
		return nil
	}
	return bedrockUnsupported(fmt.Sprintf("file of media type \"%s\" must specify subtype since it is not passed as inline bytes", mediaType), "")
}

// mediaSourceBlock builds an image/video `source` block: either inline bytes
// or an s3Location, matching TS getAmazonBedrockMediaSource.
func mediaSourceBlock(payload bedrockFilePayload) map[string]interface{} {
	if payload.s3URI != "" {
		return map[string]interface{}{"s3Location": map[string]interface{}{"uri": payload.s3URI}}
	}
	return map[string]interface{}{"bytes": payload.bytes}
}

// ─── Cache points ──────────────────────────────────────────────────────────

func bedrockProviderOptionMap(providerOptions map[string]interface{}, providerName string) map[string]interface{} {
	// Go-typed literals (map[string]string, map[string]bool, ...) are read
	// through their JSON form.
	value, _ := normalizedNamespace(providerOptions, providerName)
	raw, ok := value.(map[string]interface{})
	if !ok {
		return nil
	}
	return raw
}

func bedrockCachePoint(providerOptions map[string]interface{}) (map[string]interface{}, bool) {
	for _, providerName := range []string{"amazonBedrock", "bedrock"} {
		raw := bedrockProviderOptionMap(providerOptions, providerName)
		if raw == nil {
			continue
		}
		cachePoint, ok := raw["cachePoint"]
		if !ok || cachePoint == nil {
			continue
		}
		// TS `if (!cachePointConfig)`: a JS-falsy value (false, 0, "") is no
		// cache point, and it does not fall back to the legacy namespace.
		switch v := cachePoint.(type) {
		case bool:
			if !v {
				return nil, false
			}
		case float64:
			if v == 0 {
				return nil, false
			}
		case string:
			if v == "" {
				return nil, false
			}
		}
		if cfg, ok := cachePoint.(map[string]interface{}); ok {
			return cloneMap(cfg), true
		}
		return map[string]interface{}{"type": "default"}, true
	}
	return nil, false
}

func appendCachePointBlock(blocks []map[string]interface{}, providerOptions map[string]interface{}) []map[string]interface{} {
	cachePoint, ok := bedrockCachePoint(providerOptions)
	if !ok {
		return blocks
	}
	return append(blocks, map[string]interface{}{"cachePoint": cachePoint})
}

// contentPartProviderOptions extracts the ProviderOptions map from a content
// part via type switch, since types.ContentPart only guarantees ContentType().
func contentPartProviderOptions(part types.ContentPart) map[string]interface{} {
	switch p := part.(type) {
	case types.TextContent:
		return p.ProviderOptions
	case types.ImageContent:
		return p.ProviderOptions
	case types.FileContent:
		return p.ProviderOptions
	case types.ReasoningContent:
		return p.ProviderOptions
	case types.ToolCallContent:
		return p.ProviderOptions
	case types.ToolResultContent:
		return p.ProviderOptions
	// TS pushes the cache point of every assistant part, custom and
	// reasoning-file parts included.
	case types.CustomContent:
		return p.ProviderOptions
	case types.ReasoningFileContent:
		return p.ProviderOptions
	case types.GeneratedFileContent:
		return p.ProviderOptions
	default:
		return nil
	}
}

func cloneMap(in map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// addAnthropicBeta merges beta into the existing additionalModelRequestFields
// "anthropic_beta" value (nil, []interface{}, or []string — the latter two
// are the shapes a caller-supplied providerOptions.amazonBedrock.anthropicBeta
// or a prior append can produce), returning a new []interface{} with beta
// appended if it is not already present. Mirrors TS's `betas: Set<string>`
// dedup semantics (amazon-bedrock-chat-language-model.ts:381-390).
func addAnthropicBeta(existing interface{}, beta string) []interface{} {
	var betas []interface{}
	switch v := existing.(type) {
	case []interface{}:
		betas = append(betas, v...)
	case []string:
		for _, s := range v {
			betas = append(betas, s)
		}
	}
	for _, b := range betas {
		if s, ok := b.(string); ok && s == beta {
			return betas
		}
	}
	return append(betas, beta)
}

// ─── Reasoning metadata ─────────────────────────────────────────────────────

// withoutForeignEmptyText is TS convert-to-amazon-bedrock-chat-messages.ts
// 458-467 (fd7e8a75d7): foreign empty text is metadata only (for example a
// Google standalone thought signature), so an empty text part whose provider
// options are set and carry neither an amazonBedrock nor a bedrock entry is
// removed before the last part and the reasoning blocks are determined.
func withoutForeignEmptyText(parts []types.ContentPart) []types.ContentPart {
	out := parts[:0:0]
	for _, part := range parts {
		var text *types.TextContent
		switch p := part.(type) {
		case types.TextContent:
			text = &p
		case *types.TextContent:
			text = p
		}
		if text != nil && text.Text == "" && text.ProviderOptions != nil {
			// A typed nil namespace is absent like a null one.
			_, hasAmazon := normalizedNamespace(text.ProviderOptions, "amazonBedrock")
			_, hasLegacy := normalizedNamespace(text.ProviderOptions, "bedrock")
			if !hasAmazon && !hasLegacy {
				continue
			}
		}
		out = append(out, part)
	}
	return out
}

// bedrockReasoningMetadata reads the reasoning part's metadata with TS
// parseProviderOptions(amazonBedrockReasoningMetadataSchema) on amazonBedrock,
// then bedrock: a non-object namespace, or a signature / redactedData /
// redactedContent that is not a string (an explicit null included: the keys
// are z.string().optional(), not nullish), is an InvalidArgumentError.
func bedrockReasoningMetadata(part types.ReasoningContent) (signature string, hasSignature bool, redactedData string, hasRedactedData bool, redactedContent string, hasRedactedContent bool, err error) {
	signature = part.Signature
	hasSignature = part.Signature != ""
	redactedData = part.RedactedData
	hasRedactedData = part.RedactedData != ""
	raw, providerName, err := bedrockPartOptions(part.ProviderOptions)
	if raw == nil || err != nil {
		return
	}
	for _, key := range []string{"signature", "redactedData", "redactedContent"} {
		if v, ok := raw[key]; ok {
			if _, isString := v.(string); !isString {
				err = invalidProviderOptions(providerName, cycleguard.Errorf("%s: expected string, received %T", key, v))
				return
			}
		}
	}
	if value, ok := raw["signature"].(string); ok {
		signature = value
		hasSignature = true
	}
	if value, ok := raw["redactedData"].(string); ok {
		redactedData = value
		hasRedactedData = true
	}
	if value, ok := raw["redactedContent"].(string); ok {
		redactedContent = value
		hasRedactedContent = true
	}
	return
}

// ─── Guard content / citations provider options ────────────────────────────

// bedrockPartOptions mirrors the TS `parseProviderOptions(amazonBedrock) ??
// parseProviderOptions(bedrock)` lookup for part-level provider options: the
// first present (non-null) entry is returned and a non-object entry is an
// InvalidArgumentError.
func bedrockPartOptions(providerOptions map[string]interface{}) (map[string]interface{}, string, error) {
	for _, providerName := range []string{"amazonBedrock", "bedrock"} {
		raw, present := normalizedNamespace(providerOptions, providerName)
		if !present {
			continue
		}
		m, ok := raw.(map[string]interface{})
		if !ok {
			return nil, providerName, invalidProviderOptions(providerName, cycleguard.Errorf("expected object, received %T", raw))
		}
		return m, providerName, nil
	}
	return nil, "", nil
}

func bedrockGuardContentFlag(raw map[string]interface{}, providerName string) (bool, error) {
	v, ok := raw["guardContent"]
	if !ok {
		return false, nil
	}
	b, isBool := v.(bool)
	if !isBool {
		return false, invalidProviderOptions(providerName, cycleguard.Errorf("guardContent: expected boolean, received %T", v))
	}
	return b, nil
}

func bedrockTextGuardContentOptions(providerOptions map[string]interface{}) (guard bool, qualifiers []string, err error) {
	raw, providerName, err := bedrockPartOptions(providerOptions)
	if raw == nil || err != nil {
		return false, nil, err
	}
	if guard, err = bedrockGuardContentFlag(raw, providerName); err != nil {
		return false, nil, err
	}
	if v, ok := raw["guardContentQualifiers"]; ok {
		qs, isArray := v.([]interface{})
		if !isArray {
			if strs, isStrings := v.([]string); isStrings {
				for _, q := range strs {
					qs = append(qs, q)
				}
				isArray = true
			}
		}
		if !isArray {
			return false, nil, invalidProviderOptions(providerName, cycleguard.Errorf("guardContentQualifiers: expected array, received %T", v))
		}
		// A present list, even empty, is sent (TS qualifiers: guardContentQualifiers).
		qualifiers = []string{}
		for _, q := range qs {
			s, _ := q.(string)
			if s != "grounding_source" && s != "query" && s != "guard_content" {
				return false, nil, invalidProviderOptions(providerName, fmt.Errorf("guardContentQualifiers: invalid option %s, expected one of grounding_source, query, guard_content", cycleguard.Sprint(q)))
			}
			qualifiers = append(qualifiers, s)
		}
	}
	return guard, qualifiers, nil
}

func bedrockImageGuardContentOptions(providerOptions map[string]interface{}) (bool, error) {
	raw, providerName, err := bedrockPartOptions(providerOptions)
	if raw == nil || err != nil {
		return false, err
	}
	return bedrockGuardContentFlag(raw, providerName)
}

func bedrockCitationsEnabled(providerOptions map[string]interface{}) (bool, error) {
	raw, providerName, err := bedrockPartOptions(providerOptions)
	if raw == nil || err != nil {
		return false, err
	}
	v, ok := raw["citations"]
	if !ok {
		return false, nil
	}
	citations, isMap := v.(map[string]interface{})
	if !isMap {
		return false, invalidProviderOptions(providerName, cycleguard.Errorf("citations: expected object, received %T", v))
	}
	enabled, isBool := citations["enabled"].(bool)
	if !isBool {
		return false, invalidProviderOptions(providerName, cycleguard.Errorf("citations.enabled: expected boolean, received %T", citations["enabled"]))
	}
	return enabled, nil
}

// ─── Message grouping ──────────────────────────────────────────────────────

type bedrockBlockType int

const (
	bedrockBlockSystem bedrockBlockType = iota
	bedrockBlockUser
	bedrockBlockAssistant
)

type bedrockMessageBlock struct {
	Type     bedrockBlockType
	Messages []types.Message
}

// groupIntoBedrockBlocks ports TS
// convert-to-amazon-bedrock-chat-messages.ts#groupIntoBlocks: consecutive
// messages of the same "shape" (user+tool count as one shape) are grouped so
// they can be merged into a single Bedrock message.
func groupIntoBedrockBlocks(messages []types.Message) []bedrockMessageBlock {
	var blocks []bedrockMessageBlock
	var current *bedrockMessageBlock

	push := func(blockType bedrockBlockType) *bedrockMessageBlock {
		blocks = append(blocks, bedrockMessageBlock{Type: blockType})
		return &blocks[len(blocks)-1]
	}

	for _, msg := range messages {
		var wantType bedrockBlockType
		switch msg.Role {
		case types.RoleSystem:
			wantType = bedrockBlockSystem
		case types.RoleAssistant:
			wantType = bedrockBlockAssistant
		case types.RoleUser, types.RoleTool:
			wantType = bedrockBlockUser
		default:
			wantType = bedrockBlockUser
		}
		if current == nil || current.Type != wantType {
			current = push(wantType)
		}
		current.Messages = append(current.Messages, msg)
	}

	return blocks
}

// convertToBedrockChatMessages ports TS
// convert-to-amazon-bedrock-chat-messages.ts#convertToAmazonBedrockChatMessages.
func convertToBedrockChatMessages(messages []types.Message, isMistral bool) (system []map[string]interface{}, out []map[string]interface{}, err error) {
	if err := providerutils.CheckToolPartsEncodable(messages); err != nil {
		return nil, nil, err
	}
	blocks := groupIntoBedrockBlocks(messages)

	documentCounter := 0
	generateDocumentName := func() string {
		documentCounter++
		return fmt.Sprintf("document-%d", documentCounter)
	}
	// Bedrock rejects requests that contain duplicate document names, so a
	// repeated name gets a " (2)", " (3)", ... suffix, the base cut to fit
	// 200 characters (TS b6de62e95a). Sanitized names are ASCII.
	usedDocumentNames := map[string]bool{}
	getDocumentName := func(filename string) string {
		baseName := ""
		if filename != "" {
			baseName = sanitizeDocumentName(filename)
		}
		if baseName == "" {
			baseName = generateDocumentName()
		}
		name := baseName
		for suffix := 2; usedDocumentNames[name]; suffix++ {
			suffixText := fmt.Sprintf(" (%d)", suffix)
			base := baseName
			if limit := 200 - len(suffixText); len(base) > limit {
				base = base[:limit]
			}
			name = providerutils.JSTrim(base) + suffixText
		}
		usedDocumentNames[name] = true
		return name
	}

	for blockIdx, block := range blocks {
		isLastBlock := blockIdx == len(blocks)-1

		switch block.Type {
		case bedrockBlockSystem:
			if len(out) > 0 {
				return nil, nil, bedrockUnsupported("Multiple system messages that are separated by user/assistant messages", "")
			}
			for _, msg := range block.Messages {
				for _, part := range msg.Content {
					if text, ok := part.(types.TextContent); ok {
						system = append(system, map[string]interface{}{"text": text.Text})
						system = appendCachePointBlock(system, text.ProviderOptions)
					}
				}
				system = appendCachePointBlock(system, msg.ProviderOptions)
			}

		case bedrockBlockUser:
			content := []map[string]interface{}{}
			for _, msg := range block.Messages {
				switch msg.Role {
				case types.RoleUser:
					for _, part := range msg.Content {
						switch p := part.(type) {
						case types.TextContent:
							guard, qualifiers, err := bedrockTextGuardContentOptions(p.ProviderOptions)
							if err != nil {
								return nil, nil, err
							}
							if guard {
								textBlock := map[string]interface{}{"text": p.Text}
								if qualifiers != nil {
									textBlock["qualifiers"] = qualifiers
								}
								content = append(content, map[string]interface{}{"guardContent": map[string]interface{}{"text": textBlock}})
							} else {
								content = append(content, map[string]interface{}{"text": p.Text})
							}
						case types.ImageContent:
							block, err := bedrockUserImageBlock(p)
							if err != nil {
								return nil, nil, err
							}
							content = append(content, block)
						case types.FileContent:
							block, ok, err := bedrockUserFileBlock(p, getDocumentName)
							if err != nil {
								return nil, nil, err
							}
							if ok {
								content = append(content, block)
							}
						}
						content = appendCachePointBlock(content, contentPartProviderOptions(part))
					}
				case types.RoleTool:
					for _, part := range msg.Content {
						toolResult, ok := part.(types.ToolResultContent)
						if !ok {
							continue
						}
						resultContent, err := bedrockToolResultContent(toolResult, getDocumentName)
						if err != nil {
							return nil, nil, err
						}
						content = append(content, map[string]interface{}{
							"toolResult": map[string]interface{}{
								"toolUseId": normalizeToolCallID(toolResult.ToolCallID, isMistral),
								"content":   resultContent,
							},
						})
						content = appendCachePointBlock(content, toolResult.ProviderOptions)
					}
				}
				content = appendCachePointBlock(content, msg.ProviderOptions)
			}
			out = appendToBedrockUserMessage(out, content)

		case bedrockBlockAssistant:
			var assistantContent []map[string]interface{}
			var toolResultContent []map[string]interface{}

			flushAssistant := func() {
				hasNonCache := false
				for _, b := range assistantContent {
					if _, isCache := b["cachePoint"]; !isCache {
						hasNonCache = true
						break
					}
				}
				if hasNonCache {
					out = append(out, map[string]interface{}{"role": "assistant", "content": assistantContent})
				}
				assistantContent = nil
			}
			flushToolResult := func() {
				if len(toolResultContent) > 0 {
					out = appendToBedrockUserMessage(out, toolResultContent)
					toolResultContent = nil
				}
			}

			for msgIdx, msg := range block.Messages {
				isLastMessage := msgIdx == len(block.Messages)-1
				msg.Content = withoutForeignEmptyText(withLegacyToolCalls(msg))
				hasReasoning := false
				for _, part := range msg.Content {
					if _, ok := part.(types.ReasoningContent); ok {
						hasReasoning = true
						break
					}
				}

				var lastPartWasToolResult bool
				for partIdx, part := range msg.Content {
					isLastContentPart := partIdx == len(msg.Content)-1
					_, isToolResult := part.(types.ToolResultContent)
					if !isToolResult {
						flushToolResult()
					}
					lastPartWasToolResult = isToolResult

					switch p := part.(type) {
					case types.TextContent:
						if providerutils.JSTrim(p.Text) == "" && !hasReasoning {
							break
						}
						text := p.Text
						if isLastBlock && isLastMessage && isLastContentPart {
							text = providerutils.JSTrim(text)
						}
						assistantContent = append(assistantContent, map[string]interface{}{"text": text})
					case types.ReasoningContent:
						signature, hasSignature, redactedData, hasRedactedData, redactedContent, hasRedactedContent, err := bedrockReasoningMetadata(p)
						if err != nil {
							return nil, nil, err
						}
						switch {
						case hasSignature:
							assistantContent = append(assistantContent, map[string]interface{}{
								"reasoningContent": map[string]interface{}{
									"reasoningText": map[string]interface{}{"text": p.Text, "signature": signature},
								},
							})
						case hasRedactedContent:
							assistantContent = append(assistantContent, map[string]interface{}{
								"reasoningContent": map[string]interface{}{"redactedContent": redactedContent},
							})
						case hasRedactedData:
							assistantContent = append(assistantContent, map[string]interface{}{
								"reasoningContent": map[string]interface{}{"redactedReasoning": map[string]interface{}{"data": redactedData}},
							})
						}
						// Unsigned reasoning is intentionally not replayed.
					case types.ToolCallContent:
						assistantContent = append(assistantContent, map[string]interface{}{
							"toolUse": map[string]interface{}{
								"toolUseId": normalizeToolCallID(p.ToolCallID, isMistral),
								"name":      sanitizeToolName(p.ToolName),
								"input":     orderedToolInput(toBedrockToolInput(p.Input, p.Arguments), bedrockToolInputOrderHint(p.Input)),
							},
						})
					case types.ToolResultContent:
						flushAssistant()
						resultContent, err := bedrockToolResultContent(p, getDocumentName)
						if err != nil {
							return nil, nil, err
						}
						toolResultContent = append(toolResultContent, map[string]interface{}{
							"toolResult": map[string]interface{}{
								"toolUseId": normalizeToolCallID(p.ToolCallID, isMistral),
								"content":   resultContent,
							},
						})
					}

					if isToolResult {
						toolResultContent = appendCachePointBlock(toolResultContent, contentPartProviderOptions(part))
					} else {
						assistantContent = appendCachePointBlock(assistantContent, contentPartProviderOptions(part))
					}
				}

				if lastPartWasToolResult {
					toolResultContent = appendCachePointBlock(toolResultContent, msg.ProviderOptions)
				} else {
					assistantContent = appendCachePointBlock(assistantContent, msg.ProviderOptions)
				}
			}

			flushToolResult()
			flushAssistant()
		}
	}

	return system, out, nil
}

// appendToBedrockUserMessage merges content into the previous message when it
// is a user message that already holds a toolResult block (so a trailing
// assistant tool result and the following user content share a single
// Bedrock message and role alternation is preserved), otherwise appends a new
// user message. Ports TS appendToUserMessage.
func appendToBedrockUserMessage(messages []map[string]interface{}, content []map[string]interface{}) []map[string]interface{} {
	if len(content) == 0 {
		return messages
	}
	if len(messages) > 0 {
		last := messages[len(messages)-1]
		if last["role"] == "user" {
			if existing, ok := last["content"].([]map[string]interface{}); ok {
				hasToolResult := false
				for _, block := range existing {
					if _, ok := block["toolResult"]; ok {
						hasToolResult = true
						break
					}
				}
				if hasToolResult {
					last["content"] = append(existing, content...)
					return messages
				}
			}
		}
	}
	return append(messages, map[string]interface{}{"role": "user", "content": content})
}

func bedrockUserImageBlock(p types.ImageContent) (map[string]interface{}, error) {
	if p.Image == nil {
		if strings.HasPrefix(p.URL, "s3://") {
			format, err := bedrockImageFormat(p.MimeType)
			if err != nil {
				return nil, err
			}
			imageBlock := map[string]interface{}{
				"image": map[string]interface{}{
					"format": format,
					"source": map[string]interface{}{"s3Location": map[string]interface{}{"uri": p.URL}},
				},
			}
			return imageBlock, nil
		}
		if p.URL != "" {
			return nil, bedrockUnsupported("File URL data", "")
		}
		return nil, fmt.Errorf("image content requires inline data")
	}
	format, err := bedrockImageFormat(p.MimeType)
	if err != nil {
		return nil, err
	}
	imageBlock := map[string]interface{}{
		"format": format,
		"source": map[string]interface{}{"bytes": base64Encode(p.Image)},
	}
	guard, err := bedrockImageGuardContentOptions(p.ProviderOptions)
	if err != nil {
		return nil, err
	}
	if guard {
		return map[string]interface{}{"guardContent": map[string]interface{}{"image": imageBlock}}, nil
	}
	return map[string]interface{}{"image": imageBlock}, nil
}

func bedrockUserFileBlock(file types.FileContent, getDocumentName func(string) string) (map[string]interface{}, bool, error) {
	if file.Reference != "" || file.FileData.Type == types.FileDataTypeReference {
		return nil, false, bedrockUnsupported("file parts with provider references", "")
	}

	mediaType := fileContentMediaType(file)
	payload := fileContentPayload(file)

	if payload.s3URI != "" {
		if err := requireFullURLMediaType(mediaType); err != nil {
			return nil, false, err
		}
		switch topLevelMediaType(mediaType) {
		case "image":
			format, err := bedrockImageFormat(mediaType)
			if err != nil {
				return nil, false, err
			}
			return map[string]interface{}{"image": map[string]interface{}{"format": format, "source": mediaSourceBlock(payload)}}, true, nil
		case "video":
			format, err := bedrockVideoFormat(mediaType)
			if err != nil {
				return nil, false, err
			}
			return map[string]interface{}{"video": map[string]interface{}{"format": format, "source": mediaSourceBlock(payload)}}, true, nil
		default:
			return nil, false, bedrockUnsupported("File URL data", "")
		}
	}
	if file.URL != "" || file.FileData.Type == types.FileDataTypeURL {
		return nil, false, bedrockUnsupported("File URL data", "")
	}

	isTextFile := file.Text != "" || file.FileData.Type == types.FileDataTypeText
	if isTextFile {
		if !isFullMediaType(mediaType) {
			mediaType = "text/plain"
		}
	} else if payload.hasData {
		resolved, err := resolveBedrockDataMediaType(mediaType, payload)
		if err != nil {
			return nil, false, err
		}
		mediaType = resolved
	}
	if !payload.hasData {
		return nil, false, nil
	}

	// TS: a text file part is always a document (its media type picks the
	// document format), never an image or video block.
	topLevel := topLevelMediaType(mediaType)
	if isTextFile {
		topLevel = ""
	}
	switch topLevel {
	case "image":
		format, err := bedrockImageFormat(mediaType)
		if err != nil {
			return nil, false, err
		}
		imageBlock := map[string]interface{}{"image": map[string]interface{}{"format": format, "source": mediaSourceBlock(payload)}}
		// TS: providerOptions.bedrock.guardContent wraps an inline image part.
		guard, err := bedrockImageGuardContentOptions(file.ProviderOptions)
		if err != nil {
			return nil, false, err
		}
		if guard {
			return map[string]interface{}{"guardContent": imageBlock}, true, nil
		}
		return imageBlock, true, nil
	case "video":
		format, err := bedrockVideoFormat(mediaType)
		if err != nil {
			return nil, false, err
		}
		return map[string]interface{}{"video": map[string]interface{}{"format": format, "source": mediaSourceBlock(payload)}}, true, nil
	}

	format, err := bedrockDocumentFormat(mediaType)
	if err != nil {
		return nil, false, err
	}
	document := map[string]interface{}{
		"format": format,
		"name":   getDocumentName(file.Filename),
		"source": map[string]interface{}{"bytes": payload.bytes},
	}
	citationsEnabled, err := bedrockCitationsEnabled(file.ProviderOptions)
	if err != nil {
		return nil, false, err
	}
	if citationsEnabled {
		document["citations"] = map[string]interface{}{"enabled": true}
	}
	return map[string]interface{}{"document": document}, true, nil
}

// bedrockToolResultContent ports TS convert-to-amazon-bedrock-chat-messages.ts#convertToolResultOutput.
func bedrockToolResultContent(part types.ToolResultContent, getDocumentName func(string) string) ([]map[string]interface{}, error) {
	if part.Output == nil {
		if part.Error != "" {
			return []map[string]interface{}{{"text": part.Error}}, nil
		}
		// Legacy Result field, resolved like the Anthropic/Google converters:
		// a string is text, an embedded output is unwrapped, anything else is
		// JSON.stringify(value) (never Go's %v rendering).
		switch v := part.Result.(type) {
		case string:
			return []map[string]interface{}{{"text": v}}, nil
		case types.ToolResultOutput:
			part.Output = &v
			return bedrockToolResultContent(part, getDocumentName)
		case *types.ToolResultOutput:
			if v != nil {
				part.Output = v
				return bedrockToolResultContent(part, getDocumentName)
			}
		}
		if part.Result != nil {
			return []map[string]interface{}{{"text": jsonStringify(part.Result)}}, nil
		}
		return []map[string]interface{}{{"text": ""}}, nil
	}
	switch part.Output.Type {
	case types.ToolResultOutputContent:
		out := make([]map[string]interface{}, 0, len(part.Output.Content))
		for _, block := range part.Output.Content {
			switch b := block.(type) {
			case types.TextContentBlock:
				out = append(out, map[string]interface{}{"text": b.Text})
			case types.ImageContentBlock:
				format, err := bedrockImageFormat(b.MediaType)
				if err != nil {
					return nil, err
				}
				out = append(out, map[string]interface{}{
					"image": map[string]interface{}{"format": format, "source": map[string]interface{}{"bytes": base64Encode(b.Data)}},
				})
			case types.FileContentBlock:
				mediaType, payload, err := toolResultFileContentPayload(b)
				if err != nil {
					return nil, err
				}
				if payload.s3URI == "" {
					mediaType, err = resolveBedrockDataMediaType(mediaType, payload)
					if err != nil {
						return nil, err
					}
				}
				switch topLevelMediaType(mediaType) {
				case "image":
					format, err := bedrockImageFormat(mediaType)
					if err != nil {
						return nil, err
					}
					out = append(out, map[string]interface{}{"image": map[string]interface{}{"format": format, "source": mediaSourceBlock(payload)}})
				case "video":
					format, err := bedrockVideoFormat(mediaType)
					if err != nil {
						return nil, err
					}
					out = append(out, map[string]interface{}{"video": map[string]interface{}{"format": format, "source": mediaSourceBlock(payload)}})
				default:
					if payload.s3URI != "" {
						return nil, bedrockUnsupported(`tool result file data of type "url"`, "")
					}
					format, err := bedrockDocumentFormat(mediaType)
					if err != nil {
						return nil, err
					}
					document := map[string]interface{}{
						"format": format,
						"name":   getDocumentName(b.Filename),
						"source": map[string]interface{}{"bytes": payload.bytes},
					}
					citationsEnabled, err := bedrockCitationsEnabled(b.ProviderOptions)
					if err != nil {
						return nil, err
					}
					if citationsEnabled {
						document["citations"] = map[string]interface{}{"enabled": true}
					}
					out = append(out, map[string]interface{}{"document": document})
				}
			default:
				return nil, bedrockUnsupported("unsupported tool content part type: "+block.ToolResultContentType(), "")
			}
		}
		return out, nil
	case types.ToolResultOutputText, types.ToolResultOutputError, types.ToolResultOutputErrorText:
		// Ports TS convertToolResultOutput's 'text'/'error-text' case
		// (convert-to-amazon-bedrock-chat-messages.ts:682-684): raw value
		// passthrough, no JSON encoding. ToolResultOutputError has no TS
		// equivalent; it is a Go-only generic error shape, treated the same as
		// error-text (a message string) rather than JSON-encoded.
		if str, ok := part.Output.Value.(string); ok {
			return []map[string]interface{}{{"text": str}}, nil
		}
		// A non-string value (only reachable through the Go-only generic
		// error shape) is JSON.stringify(value), never Go's %v map rendering.
		return []map[string]interface{}{{"text": jsonStringify(part.Output.Value)}}, nil
	case types.ToolResultOutputExecutionDenied:
		reason := part.Output.ReasonOr("Tool call execution denied.")
		return []map[string]interface{}{{"text": reason}}, nil
	case types.ToolResultOutputJSON, types.ToolResultOutputErrorJSON:
		fallthrough
	default:
		// Ports TS's 'json'/'error-json'/default case (ts:687-690):
		// JSON.stringify(output.value).
		return []map[string]interface{}{{"text": jsonStringify(part.Output.Value)}}, nil
	}
}

// bedrockUnsupported is the UnsupportedFunctionalityError TS throws from the
// message converter. message defaults to the SDK's standard text.
func bedrockUnsupported(functionality, message string) error {
	if message == "" {
		message = fmt.Sprintf("'%s' functionality not supported.", functionality)
	}
	return &providererrors.UnsupportedFunctionalityError{Functionality: functionality, Message: message}
}

// orderedToolInput returns v so that it marshals with the key order of raw, the
// wire text of the tool input (TS keeps the parsed input, so a replayed tool
// call keeps the key order the model produced). Go maps have no order.
// bedrockToolInputOrderHint is the text whose key order a tool input keeps:
// the input itself, or the JSON a string input holds (TS 4ae6986cd8).
func bedrockToolInputOrderHint(input string) string {
	if text, _, ok := prompt.JSONStringToolInput(input); ok {
		return text
	}
	return input
}

func orderedToolInput(v map[string]interface{}, raw string) interface{} {
	if raw == "" {
		return v
	}
	hint, ok := jsonorder.Parse([]byte(raw))
	if !ok {
		return v
	}
	return jsonorder.Hinted{V: v, Hint: hint}
}

// withLegacyToolCalls returns the content of an assistant message with the
// legacy Message.ToolCalls entries that are not already ToolCallContent parts
// appended, as the Anthropic and Google converters do.
func withLegacyToolCalls(msg types.Message) []types.ContentPart {
	if msg.Role != types.RoleAssistant || len(msg.ToolCalls) == 0 {
		return msg.Content
	}
	seen := map[string]bool{}
	for _, part := range msg.Content {
		switch p := part.(type) {
		case types.ToolCallContent:
			seen[p.ToolCallID] = true
		case *types.ToolCallContent:
			if p != nil {
				seen[p.ToolCallID] = true
			}
		}
	}
	out := make([]types.ContentPart, 0, len(msg.Content)+len(msg.ToolCalls))
	out = append(out, msg.Content...)
	for _, tc := range msg.ToolCalls {
		if tc.ID != "" && seen[tc.ID] {
			continue
		}
		out = append(out, types.ToolCallContent{
			ToolCallID: tc.ID, ToolName: tc.ToolName, Input: tc.RawArguments, Arguments: tc.Arguments,
			ProviderExecuted: tc.ProviderExecuted,
		})
	}
	return out
}
