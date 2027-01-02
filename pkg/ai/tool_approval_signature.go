package ai

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// toolApprovalPayloadVersion is the domain-separation prefix of the injective
// approval payload. Mirrors TS buildPayload in tool-approval-signature.ts.
const toolApprovalPayloadVersion = "ai-sdk-tool-approval-v1"

// InvalidToolApprovalSignatureError is returned when a client-supplied tool
// approval cannot be verified against the server-issued approval request.
type InvalidToolApprovalSignatureError struct {
	ApprovalID string
	ToolCallID string
	Reason     string
}

func (e *InvalidToolApprovalSignatureError) Error() string {
	return fmt.Sprintf(`Tool approval signature verification failed for approval "%s" (tool call "%s"): %s`, e.ApprovalID, e.ToolCallID, e.Reason)
}

// ErrorName is the TS error name (AI_InvalidToolApprovalSignatureError), used
// where TS shows error.toString(), for example the WorkflowAgent approval
// resume tool result.
func (e *InvalidToolApprovalSignatureError) ErrorName() string {
	return "AI_InvalidToolApprovalSignatureError"
}

// IsInvalidToolApprovalSignatureError reports whether err is an
// InvalidToolApprovalSignatureError. This is the Go equivalent of the
// TypeScript SDK's InvalidToolApprovalSignatureError.isInstance helper.
func IsInvalidToolApprovalSignatureError(err error) bool {
	var target *InvalidToolApprovalSignatureError
	return errwalk.AsTarget(err, &target)
}

// errEmptyApprovalSecret is the refusal of an empty signing secret: an HMAC
// under a zero-length key is a signature anyone can compute, so it never signs
// and never verifies (TS: WebCrypto importKey rejects a zero-length HMAC key).
var errEmptyApprovalSecret = errors.New("tool approval secret must not be empty or whitespace only")

// SignToolApproval signs a tool approval request with HMAC-SHA256.
//
// The signed payload is the injective JSON array
// ["ai-sdk-tool-approval-v1", approvalId, toolCallId, toolName, inputDigest],
// where inputDigest is the base64url SHA-256 digest of the canonical JSON
// input. The bytes are identical to the TypeScript SDK's JSON.stringify
// output, so signatures verify across both SDKs.
func SignToolApproval(secret []byte, approvalID, toolCallID, toolName string, input interface{}) (string, error) {
	if len(bytes.TrimSpace(secret)) == 0 {
		return "", errEmptyApprovalSecret
	}
	inputDigest, err := hashCanonical(input)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write(buildToolApprovalPayload(approvalID, toolCallID, toolName, inputDigest))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// VerifyToolApprovalSignature verifies a signature produced by SignToolApproval.
//
// For backwards compatibility it also accepts signatures over the legacy
// newline-joined payload, but only when none of approvalID, toolCallID and
// toolName contain a newline (the condition that made the legacy format
// ambiguous). Mirrors TS verifyToolApprovalSignature.
func VerifyToolApprovalSignature(secret []byte, signature, approvalID, toolCallID, toolName string, input interface{}) (bool, error) {
	if len(bytes.TrimSpace(secret)) == 0 {
		return false, errEmptyApprovalSecret
	}
	got, err := decodeBase64URLLenient(signature)
	if err != nil {
		return false, err
	}
	inputDigest, err := hashCanonical(input)
	if err != nil {
		return false, err
	}
	if hmac.Equal(got, hmacSHA256(secret, buildToolApprovalPayload(approvalID, toolCallID, toolName, inputDigest))) {
		return true, nil
	}
	if !strings.Contains(approvalID, "\n") &&
		!strings.Contains(toolCallID, "\n") &&
		!strings.Contains(toolName, "\n") {
		legacy := []byte(approvalID + "\n" + toolCallID + "\n" + toolName + "\n" + inputDigest)
		return hmac.Equal(got, hmacSHA256(secret, legacy)), nil
	}
	return false, nil
}

func hmacSHA256(secret, payload []byte) []byte {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write(payload)
	return mac.Sum(nil)
}

// buildToolApprovalPayload returns the bytes of
// JSON.stringify(['ai-sdk-tool-approval-v1', approvalId, toolCallId, toolName, inputDigest]).
func buildToolApprovalPayload(approvalID, toolCallID, toolName, inputDigest string) []byte {
	var buf bytes.Buffer
	buf.WriteByte('[')
	for i, field := range []string{toolApprovalPayloadVersion, approvalID, toolCallID, toolName, inputDigest} {
		if i > 0 {
			buf.WriteByte(',')
		}
		writeJSString(&buf, field)
	}
	buf.WriteByte(']')
	return buf.Bytes()
}

// decodeBase64URLLenient mirrors TS convertBase64ToUint8Array: it accepts
// base64url or standard base64 with or without padding.
func decodeBase64URLLenient(s string) ([]byte, error) {
	s = strings.NewReplacer("+", "-", "/", "_").Replace(s)
	s = strings.TrimRight(s, "=")
	return base64.RawURLEncoding.DecodeString(s)
}

// hashCanonical returns the base64url SHA-256 digest of the canonical JSON of
// value. Mirrors TS hashCanonical in util/canonical-hash.ts.
func hashCanonical(value interface{}) (string, error) {
	canonical, err := canonicalJSON(value)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(canonical)
	return base64.RawURLEncoding.EncodeToString(digest[:]), nil
}

// newCanonicalBudget is the budget of one canonical encoding: a
// cycleguard.Budget (see its invariant). The writer calls Work for every value
// it writes and Enter / Leave for every container it enters; a value that
// re-enters containers and repeats more than maxCanonicalWork units of work
// inside them fails closed (errCanonicalJSONTooLarge); a plain value, a tree of
// any size, never does.
func newCanonicalBudget() *cycleguard.Budget {
	return cycleguard.NewBudget(maxCanonicalWork)
}

// maxCanonicalWork is the work (values written) a canonical encoding may
// repeat inside re-entered containers. Overridden in tests.
var maxCanonicalWork = cycleguard.WorkLimit

var errCanonicalJSONTooLarge = errors.New("canonical JSON of the value repeats shared containers too many times (a value that shares containers repeats them in its JSON form)")

// canonicalJSON serializes value with sorted object keys. The output is
// byte-identical to TS canonicalJSON (JSON.stringify for primitives), which
// means strings are NOT HTML-escaped and U+2028/U+2029 are NOT escaped.
func canonicalJSON(value interface{}) ([]byte, error) {
	var buf bytes.Buffer
	budget := newCanonicalBudget()
	if err := writeCanonicalJSON(&buf, value, cycleguard.New(), budget); err != nil {
		return nil, err
	}
	if budget.Exceeded() {
		// the check at the entry of a value comes before its text is counted:
		// the last string written can be the one that passes the budget
		return nil, errCanonicalJSONTooLarge
	}
	return buf.Bytes(), nil
}

// canonicalTypedTooLarge reports whether a typed value (a struct, pointer,
// typed map or slice) repeats shared containers past the budget. encoding/json
// writes such a value, not this walk, so the one pre-pass of the budget
// (Budget.CountJSON) walks it the way encoding/json does and feeds the same
// budget.
func canonicalTypedTooLarge(value interface{}, b *cycleguard.Budget) bool {
	// the writer has entered value with b already (a container is a re-entry
	// only when it is met twice)
	return b.CountJSONEntered(value)
}

// reuseCanonical answers a re-visit of a map or slice that a canonical writer
// (writeCanonicalJSON, writeFingerprintCanonical) has already written cleanly
// at this depth or deeper (ruling 43, cycleguard.Budget.Reuse): the
// remembered work is charged at once and the remembered bytes are written,
// so a ladder of shared containers costs its distinct containers, not the
// whole budget. It reports false when the writer must walk the value.
func reuseCanonical(buf *bytes.Buffer, limit *cycleguard.Budget, tok cycleguard.BudgetToken, tag cycleguard.MemoTag, path *cycleguard.Path) (bool, error) {
	out, ok := limit.Reuse(tok, tag, path.Depth())
	if !ok {
		return false, nil
	}
	if limit.Exceeded() {
		return true, errCanonicalJSONTooLarge
	}
	buf.Write(out.([]byte))
	return true, nil
}

// rememberCanonical records the bytes a canonical writer wrote for a map or
// slice from start, when the visit ended without an error (a cycle, a depth
// or budget failure is an error in these writers, so no error is a clean
// visit).
//
// Only a walk that has re-entered a container keeps entries: a plain tree
// (the common value) then costs nothing more than the walk (perf gate
// CanonicalHistory2k / CanonicalBig5MB). A ladder re-enters its bottom level
// at once, so every level above it is remembered. The entry is the written
// region of buf itself (capacity capped), not a copy: the writers own buf
// and only append to it, so the region never changes.
func rememberCanonical(buf *bytes.Buffer, limit *cycleguard.Budget, tok cycleguard.BudgetToken, tag cycleguard.MemoTag, path *cycleguard.Path, start int, err *error) {
	if *err != nil || !limit.Reentered() {
		return
	}
	end := buf.Len()
	limit.Remember(tok, tag, path.Depth(), buf.Bytes()[start:end:end])
}

// writeCanonicalJSON writes value as canonical JSON. A map or slice that
// contains itself (or is nested past cycleguard.MaxDepth) is an error, as
// encoding/json reports it, not an unbounded recursion.
func writeCanonicalJSON(buf *bytes.Buffer, value interface{}, path *cycleguard.Path, limit *cycleguard.Budget) (err error) {
	ref, err := path.Enter(value)
	if err != nil {
		return err
	}
	defer path.Leave(ref)
	limit.Work(1)
	tok := limit.Enter(value)
	defer limit.Leave(tok)
	if limit.Exceeded() {
		return errCanonicalJSONTooLarge
	}
	switch v := value.(type) {
	case nil:
		buf.WriteString("null")
		return nil
	case string:
		limit.WorkBytes(len(v))
		writeJSString(buf, v)
		return nil
	case bool:
		if v {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
		return nil
	case float64:
		writeJSNumber(buf, v)
		return nil
	case float32:
		writeJSNumber(buf, float64(v))
		return nil
	case int:
		writeJSNumber(buf, float64(v))
		return nil
	case int8:
		writeJSNumber(buf, float64(v))
		return nil
	case int16:
		writeJSNumber(buf, float64(v))
		return nil
	case int32:
		writeJSNumber(buf, float64(v))
		return nil
	case int64:
		writeJSNumber(buf, float64(v))
		return nil
	case uint:
		writeJSNumber(buf, float64(v))
		return nil
	case uint8:
		writeJSNumber(buf, float64(v))
		return nil
	case uint16:
		writeJSNumber(buf, float64(v))
		return nil
	case uint32:
		writeJSNumber(buf, float64(v))
		return nil
	case uint64:
		writeJSNumber(buf, float64(v))
		return nil
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			return err
		}
		writeJSNumber(buf, f)
		return nil
	case map[string]interface{}:
		if ok, reused := reuseCanonical(buf, limit, tok, cycleguard.MemoCanonicalJSON, path); ok {
			return reused
		}
		start := buf.Len()
		defer rememberCanonical(buf, limit, tok, cycleguard.MemoCanonicalJSON, path, start, &err)
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		// JS Array.prototype.sort compares UTF-16 code units; Go compares
		// bytes. They agree except for supplementary-plane vs U+E000..U+FFFF
		// ordering, so sort by UTF-16 to stay byte-identical.
		sort.Slice(keys, func(i, j int) bool { return lessUTF16(keys[i], keys[j]) })
		buf.WriteByte('{')
		for i, key := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			limit.WorkBytes(len(key))
			writeJSString(buf, key)
			buf.WriteByte(':')
			if err := writeCanonicalJSON(buf, v[key], path, limit); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
		return nil
	case []interface{}:
		if ok, reused := reuseCanonical(buf, limit, tok, cycleguard.MemoCanonicalJSON, path); ok {
			return reused
		}
		start := buf.Len()
		defer rememberCanonical(buf, limit, tok, cycleguard.MemoCanonicalJSON, path, start, &err)
		buf.WriteByte('[')
		for i, item := range v {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonicalJSON(buf, item, path, limit); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
		return nil
	case json.RawMessage:
		limit.WorkBytes(len(v))
		var decoded interface{}
		if err := json.Unmarshal(v, &decoded); err != nil {
			return err
		}
		// the text is counted above (one unit per 64 bytes, as everywhere); the
		// tree it decodes to is fresh and as large as the text
		return writeCanonicalJSON(buf, decoded, path, nil)
	default:
		rv := reflect.ValueOf(value)
		if (rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface || rv.Kind() == reflect.Map || rv.Kind() == reflect.Slice) && rv.IsNil() {
			buf.WriteString("null")
			return nil
		}
		// Structs, typed maps and slices: normalize through encoding/json to
		// the generic JSON value model, then canonicalize.
		if canonicalTypedTooLarge(value, limit) {
			return errCanonicalJSONTooLarge
		}
		data, err := jsonstr.StdMarshalRecovering(value)
		if err != nil {
			return err
		}
		var decoded interface{}
		if err := json.Unmarshal(data, &decoded); err != nil {
			return err
		}
		// decoded is a fresh tree whose values the pre-pass above has counted:
		// it is written without a budget, or every typed value would count twice.
		return writeCanonicalJSON(buf, decoded, path, nil)
	}
}

// writeJSNumber formats f like JavaScript Number#toString (used by
// JSON.stringify). Non-finite numbers serialize as null.
func writeJSNumber(buf *bytes.Buffer, f float64) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		buf.WriteString("null")
		return
	}
	if f == 0 {
		buf.WriteByte('0') // JSON.stringify(-0) === "0"
		return
	}
	abs := math.Abs(f)
	if abs >= 1e21 || abs < 1e-6 {
		s := strconv.FormatFloat(f, 'e', -1, 64)
		// Go: 1e+21, 1e-07; JS: 1e+21, 1e-7.
		mantissa, exp, _ := strings.Cut(s, "e")
		sign := exp[0]
		digits := strings.TrimLeft(exp[1:], "0")
		if digits == "" {
			digits = "0"
		}
		buf.WriteString(mantissa)
		buf.WriteByte('e')
		buf.WriteByte(sign)
		buf.WriteString(digits)
		return
	}
	buf.WriteString(strconv.FormatFloat(f, 'f', -1, 64))
}

const lowerHex = "0123456789abcdef"

// writeJSString writes s exactly as JavaScript JSON.stringify would: only
// '"', '\\' and control characters are escaped; HTML characters and
// U+2028/U+2029 are written verbatim. Invalid UTF-8 is replaced with U+FFFD
// (JS strings cannot contain invalid code units once encoded as UTF-8).
func writeJSString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			switch b {
			case '"':
				buf.WriteString(`\"`)
			case '\\':
				buf.WriteString(`\\`)
			case '\b':
				buf.WriteString(`\b`)
			case '\f':
				buf.WriteString(`\f`)
			case '\n':
				buf.WriteString(`\n`)
			case '\r':
				buf.WriteString(`\r`)
			case '\t':
				buf.WriteString(`\t`)
			default:
				if b < 0x20 {
					buf.WriteString(`\u00`)
					buf.WriteByte(lowerHex[b>>4])
					buf.WriteByte(lowerHex[b&0xF])
				} else {
					buf.WriteByte(b)
				}
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			buf.WriteString("�")
		} else {
			buf.WriteString(s[i : i+size])
		}
		i += size
	}
	buf.WriteByte('"')
}

// lessUTF16 compares strings by UTF-16 code units (JavaScript default sort).
func lessUTF16(a, b string) bool {
	ai, bi := 0, 0
	var aPending, bPending uint16
	for {
		var ca, cb uint16
		var aok, bok bool
		ca, aPending, ai, aok = nextUTF16Unit(a, ai, aPending)
		cb, bPending, bi, bok = nextUTF16Unit(b, bi, bPending)
		if !aok || !bok {
			return !aok && bok
		}
		if ca != cb {
			return ca < cb
		}
	}
}

func nextUTF16Unit(s string, i int, pending uint16) (unit uint16, nextPending uint16, next int, ok bool) {
	if pending != 0 {
		return pending, 0, i, true
	}
	if i >= len(s) {
		return 0, 0, i, false
	}
	r, size := utf8.DecodeRuneInString(s[i:])
	if r >= 0x10000 {
		r -= 0x10000
		return uint16(0xD800 + (r >> 10)), uint16(0xDC00 + (r & 0x3FF)), i + size, true
	}
	return uint16(r), 0, i + size, true
}
