package gateway

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/zodlite"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Ports of response-handler.test.ts "createJsonResponseHandler with
// experimental_binaryFields". Go has the handler in one place: the Gateway
// image model's doStreamingImageRequest (TS createJsonResponseHandler with
// experimental_binaryFields ['images[*]']). Go idiom per case:
//   - TS rawValue is the decoded skeleton (gatewayImageResponse, with
//     placeholders); TS value is the skeleton with each placeholder replaced
//     by its bytes from the returned map (rhbfValue).
//   - The TS test schema (images: array of string or Uint8Array, note:
//     optional string) is the zodlite node rhbfSchema, checked on the
//     skeleton (where every image is a string), passed as the request's
//     ValidateResponse like every Go JSON handler.
//   - A TS `new Response(body)` is a loopback response written in one piece;
//     createStreamingResponse is a response flushed in chunks of chunkSize.

var rhbfSchema = zodlite.Object(
	zodlite.F("images", zodlite.Array(zodlite.String)),
	zodlite.F("note", zodlite.Optional(zodlite.String)),
)

func rhbfPlaceholder(t *testing.T, got string, byteLength int) {
	t.Helper()
	if !regexp.MustCompile(`^\[binary data: ` + strconv.Itoa(byteLength) + ` bytes; ref \d+-\d+\]$`).MatchString(got) {
		t.Fatalf("raw value %.80q is not the placeholder of %d bytes", got, byteLength)
	}
}

func rhbfB64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

type rhbfBody struct {
	chunkSize     int // 0: written in one piece
	contentLength bool
}

func rhbfWrite(body string, how rhbfBody) func(w http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		if how.contentLength {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		}
		if how.chunkSize == 0 {
			_, _ = io.WriteString(w, body)
			return
		}
		flusher, _ := w.(http.Flusher)
		for at := 0; at < len(body); at += how.chunkSize {
			_, _ = io.WriteString(w, body[at:min(at+how.chunkSize, len(body))])
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

func rhbfRequest(validate func(int, http.Header, []byte) error) internalhttp.Request {
	return internalhttp.Request{ValidateResponse: validate, Method: http.MethodPost, Path: "/image-model", Body: map[string]interface{}{}}
}

// rhbfResult is a decoded response plus the note field of the TS test
// schema (the Gateway response struct has no note; it is read from the
// skeleton the validator was given).
type rhbfResult struct {
	gatewayImageResponse
	Note string
}

// rhbfRun is TS run(response): the handler with experimental_binaryFields
// ['images[*]'] and the test schema.
func rhbfRun(t *testing.T, body string, how rhbfBody) (rhbfResult, map[string][]byte, error) {
	t.Helper()
	model, _ := r87provaImageServer(t, rhbfWrite(body, how))
	var skeleton []byte
	validate := providerutils.NodeResponseValidator("gateway", rhbfSchema)
	resp, binaries, _, err := model.doStreamingImageRequest(context.Background(), rhbfRequest(func(status int, h http.Header, b []byte) error {
		skeleton = append([]byte(nil), b...)
		return validate(status, h, b)
	}))
	out := rhbfResult{gatewayImageResponse: resp}
	var note struct {
		Note string `json:"note"`
	}
	if err == nil && json.Unmarshal(skeleton, &note) == nil {
		out.Note = note.Note
	}
	return out, binaries, err
}

// rhbfRunDefault is the same body through the default handler (no binary
// fields): DoJSONResponse with the same schema.
func rhbfRunDefault(t *testing.T, body string) (gatewayImageResponse, http.Header, error) {
	t.Helper()
	model, _ := r87provaImageServer(t, rhbfWrite(body, rhbfBody{}))
	var resp gatewayImageResponse
	httpResp, err := model.provider.client.DoJSONResponse(context.Background(), rhbfRequest(providerutils.NodeResponseValidator("gateway", rhbfSchema)), &resp)
	if err != nil {
		return resp, nil, err
	}
	return resp, httpResp.Headers, nil
}

// rhbfValue is TS value: each image placeholder replaced by its bytes.
func rhbfValue(resp rhbfResult, binaries map[string][]byte) []interface{} {
	out := make([]interface{}, len(resp.Images))
	for i, image := range resp.Images {
		if b, ok := binaries[image]; ok {
			out[i] = b
		} else {
			out[i] = image
		}
	}
	return out
}

func rhbfAPICallError(t *testing.T, err error) *providererrors.ProviderError {
	t.Helper()
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %T %v, want the APICallError (ProviderError)", err, err)
	}
	return pe
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonResponseHandler with experimental_binaryFields > should return decoded bytes as value and a placeholder in rawValue
func TestTSPortRHBinaryFieldsDecodedValueAndPlaceholderRawValue(t *testing.T) {
	data := r87provaBytesOf(70_001, 1)
	body := `{"images":["` + rhbfB64(data) + `"],"note":"hello"}`
	resp, binaries, err := rhbfRun(t, body, rhbfBody{})
	if err != nil {
		t.Fatal(err)
	}
	if v := rhbfValue(resp, binaries); len(v) != 1 || !bytes.Equal(v[0].([]byte), data) || resp.Note != "hello" {
		t.Fatalf("value images = %d entries, note = %q", len(v), resp.Note)
	}
	rhbfPlaceholder(t, resp.Images[0], 70_001)
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonResponseHandler with experimental_binaryFields > should return the bytes that decoding the string would give
func TestTSPortRHBinaryFieldsBytesEqualDecoding(t *testing.T) {
	b64 := rhbfB64(r87provaBytesOf(70_003, 5))
	resp, binaries, err := rhbfRun(t, `{"images":["`+b64+`"]}`, rhbfBody{})
	if err != nil {
		t.Fatal(err)
	}
	want, _ := base64.StdEncoding.DecodeString(b64)
	if v := rhbfValue(resp, binaries); len(v) != 1 || !bytes.Equal(v[0].([]byte), want) {
		t.Fatal("value is not the decoded string")
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonResponseHandler with experimental_binaryFields > should decode when the body arrives as %s
func TestTSPortRHBinaryFieldsDecodeForEveryBodyShape(t *testing.T) {
	data := r87provaBytesOf(66_001, 3)
	body := `{"images":["` + rhbfB64(data) + `"],"note":"ok"}`
	for _, tc := range []struct {
		name string
		how  rhbfBody
	}{
		{"a Response built from a string", rhbfBody{}},
		{"a stream without Content-Length", rhbfBody{chunkSize: 16 * 1024}},
		{"a stream with Content-Length", rhbfBody{chunkSize: 16 * 1024, contentLength: true}},
		{"a stream of small chunks with Content-Length", rhbfBody{chunkSize: 4093, contentLength: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, binaries, err := rhbfRun(t, body, tc.how)
			if err != nil {
				t.Fatal(err)
			}
			if v := rhbfValue(resp, binaries); len(v) != 1 || !bytes.Equal(v[0].([]byte), data) || resp.Note != "ok" {
				t.Fatalf("value = %d images, note %q", len(v), resp.Note)
			}
		})
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonResponseHandler with experimental_binaryFields > should decode several images and keep the order
func TestTSPortRHBinaryFieldsSeveralImagesInOrder(t *testing.T) {
	first, second := r87provaBytesOf(66_000, 1), r87provaBytesOf(70_000, 2)
	resp, binaries, err := rhbfRun(t, `{"images":["`+rhbfB64(first)+`","`+rhbfB64(second)+`"]}`, rhbfBody{chunkSize: 9999})
	if err != nil {
		t.Fatal(err)
	}
	if v := rhbfValue(resp, binaries); !reflect.DeepEqual(v, []interface{}{first, second}) {
		t.Fatal("images not decoded in order")
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonResponseHandler with experimental_binaryFields > should keep strings below 64 KiB and non-canonical strings as strings
func TestTSPortRHBinaryFieldsKeepsSmallAndNonCanonicalStrings(t *testing.T) {
	small := rhbfB64(r87provaBytesOf(65_535, 1))
	large := r87provaBytesOf(65_536, 2)
	notCanonical := rhbfB64(r87provaBytesOf(100_000, 3)) + "\n"
	// JSON.stringify writes the newline as \n.
	body := `{"images":["` + small + `","` + rhbfB64(large) + `","` + strings.ReplaceAll(notCanonical, "\n", `\n`) + `"]}`
	resp, binaries, err := rhbfRun(t, body, rhbfBody{})
	if err != nil {
		t.Fatal(err)
	}
	if v := rhbfValue(resp, binaries); !reflect.DeepEqual(v, []interface{}{small, large, notCanonical}) {
		t.Fatal("value images differ from [small, large bytes, notCanonical]")
	}
	if resp.Images[0] != small || resp.Images[2] != notCanonical {
		t.Fatal("raw value strings changed")
	}
	rhbfPlaceholder(t, resp.Images[1], 65_536)
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonResponseHandler with experimental_binaryFields > should produce the same result as the default handler when nothing is extracted
func TestTSPortRHBinaryFieldsSameAsDefaultWhenNothingExtracted(t *testing.T) {
	body := `{"images":["AAAA","data:image/png;base64,AAAA"],"note":"héllo — 日本語"}`
	withFields, binaries, err := rhbfRun(t, body, rhbfBody{})
	if err != nil {
		t.Fatal(err)
	}
	withoutFields, _, err := rhbfRunDefault(t, body)
	if err != nil {
		t.Fatal(err)
	}
	if len(binaries) != 0 || !reflect.DeepEqual(withFields.gatewayImageResponse, withoutFields) || withFields.Note != "héllo — 日本語" {
		t.Fatalf("with fields %+v, without %+v", withFields, withoutFields)
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonResponseHandler with experimental_binaryFields > should not change the behavior with %s
//
// Go: the binary fields are not a handler option but the Gateway option
// experimental_streamingImageDecoding; "no options", "empty options" and "an
// empty list" are the option missing, an empty gateway entry and false. The
// result keeps the base64 string (TS value and rawValue).
func TestTSPortRHBinaryFieldsOffKeepsBehavior(t *testing.T) {
	b64 := rhbfB64(r87provaBytesOf(100_000, 1))
	for _, tc := range []struct {
		name string
		po   map[string]interface{}
	}{
		{"no options", nil},
		{"empty options", map[string]interface{}{"gateway": map[string]interface{}{}}},
		{"an empty list", map[string]interface{}{"gateway": map[string]interface{}{"experimental_streamingImageDecoding": false}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model, _ := r87provaImageServer(t, rhbfWrite(`{"images":["`+b64+`"]}`, rhbfBody{}))
			result, err := model.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "p", ProviderOptions: tc.po})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(result.Base64Images, []string{b64}) {
				t.Fatalf("Base64Images = %d entries, want the string unchanged", len(result.Base64Images))
			}
		})
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonResponseHandler with experimental_binaryFields > should reject an invalid path when the handler is created
func TestTSPortRHBinaryFieldsRejectsInvalidPath(t *testing.T) {
	_, err := compileBinaryFieldPaths([]string{"images[0]"})
	var iae *providererrors.InvalidArgumentError
	if !errors.As(err, &iae) {
		t.Fatalf("err = %T %v, want InvalidArgumentError", err, err)
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonResponseHandler with experimental_binaryFields > should throw an APICallError with a TypeValidationError cause when the schema does not match
func TestTSPortRHBinaryFieldsSchemaMismatch(t *testing.T) {
	body := `{"images":["` + rhbfB64(r87provaBytesOf(500_000, 1)) + `"],"note":5}`
	_, _, err := rhbfRun(t, body, rhbfBody{})
	pe := rhbfAPICallError(t, err)
	if pe.Message != "Invalid JSON response" || pe.StatusCode != 200 {
		t.Fatalf("message %q status %d", pe.Message, pe.StatusCode)
	}
	var tve *providererrors.TypeValidationError
	if !errors.As(pe.Cause, &tve) {
		t.Fatalf("cause = %T, want TypeValidationError", pe.Cause)
	}
	// Go keeps the TypeValidationError value as the JSON text of the value.
	var value map[string]interface{}
	if text, ok := tve.Value.(string); !ok || json.Unmarshal([]byte(text), &value) != nil {
		t.Fatalf("cause value = %#v, want the JSON text of the value", tve.Value)
	}
	images, _ := value["images"].([]interface{})
	if len(images) != 1 || value["note"] != float64(5) {
		t.Fatalf("cause value = %#v", tve.Value)
	}
	rhbfPlaceholder(t, images[0].(string), 500_000)
	if len(tve.Error()) >= 500 {
		t.Fatalf("cause message is %d characters, want < 500", len(tve.Error()))
	}
	if !regexp.MustCompile(`^\{"images":\["\[binary data: 500000 bytes; ref \d+-\d+\]"\],"note":5\}$`).MatchString(pe.ResponseBody) {
		t.Fatalf("responseBody = %.120q", pe.ResponseBody)
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonResponseHandler with experimental_binaryFields > should throw an APICallError with a JSONParseError cause for invalid JSON
func TestTSPortRHBinaryFieldsInvalidJSON(t *testing.T) {
	body := `{"images":["` + rhbfB64(r87provaBytesOf(300_000, 1)) + `"],`
	_, _, err := rhbfRun(t, body, rhbfBody{chunkSize: 16 * 1024})
	pe := rhbfAPICallError(t, err)
	if pe.Message != "Invalid JSON response" {
		t.Fatalf("message %q", pe.Message)
	}
	var jpe *providererrors.JSONParseError
	if !errors.As(pe.Cause, &jpe) {
		t.Fatalf("cause = %T, want JSONParseError", pe.Cause)
	}
	if jpe.Text != pe.ResponseBody {
		t.Fatal("cause text differs from responseBody")
	}
	if !regexp.MustCompile(`^\{"images":\["\[binary data: 300000 bytes; ref \d+-\d+\]"\],$`).MatchString(pe.ResponseBody) {
		t.Fatalf("responseBody = %.120q", pe.ResponseBody)
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonResponseHandler with experimental_binaryFields > should throw the same errors as the default handler for a body without binary data
func TestTSPortRHBinaryFieldsSameErrorsAsDefault(t *testing.T) {
	body := `{"images": [1,`
	_, _, withFieldsErr := rhbfRun(t, body, rhbfBody{})
	_, _, withoutFieldsErr := rhbfRunDefault(t, body)
	withFields, withoutFields := rhbfAPICallError(t, withFieldsErr), rhbfAPICallError(t, withoutFieldsErr)
	if withFields.Message != withoutFields.Message || withFields.ResponseBody != withoutFields.ResponseBody {
		t.Fatalf("with fields %q %q, without %q %q", withFields.Message, withFields.ResponseBody, withoutFields.Message, withoutFields.ResponseBody)
	}
	if !reflect.DeepEqual(withFields.Cause, withoutFields.Cause) {
		t.Fatalf("causes differ: %#v vs %#v", withFields.Cause, withoutFields.Cause)
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonResponseHandler with experimental_binaryFields > should keep rejecting forbidden prototype keys
func TestTSPortRHBinaryFieldsRejectsForbiddenPrototypeKeys(t *testing.T) {
	body := `{"images":["` + rhbfB64(r87provaBytesOf(100_000, 1)) + `"],"__proto__":{"polluted":true}}`
	_, _, err := rhbfRun(t, body, rhbfBody{})
	pe := rhbfAPICallError(t, err)
	var jpe *providererrors.JSONParseError
	if !errors.As(pe.Cause, &jpe) {
		t.Fatalf("cause = %T %v, want JSONParseError", pe.Cause, pe.Cause)
	}
}

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonResponseHandler with experimental_binaryFields > should return the bytes for a schema without a validate function
//
// Go: a request without a ValidateResponse is a schema without a validate
// function.
func TestTSPortRHBinaryFieldsNoValidator(t *testing.T) {
	data := r87provaBytesOf(100_000, 1)
	model, _ := r87provaImageServer(t, rhbfWrite(`{"images":["`+rhbfB64(data)+`"]}`, rhbfBody{}))
	resp, binaries, _, err := model.doStreamingImageRequest(context.Background(), rhbfRequest(nil))
	if err != nil {
		t.Fatal(err)
	}
	if v := rhbfValue(rhbfResult{gatewayImageResponse: resp}, binaries); len(v) != 1 || !bytes.Equal(v[0].([]byte), data) {
		t.Fatal("value is not the bytes")
	}
	rhbfPlaceholder(t, resp.Images[0], 100_000)
}

type rhbfClosingBody struct {
	io.Reader
	closed atomic.Bool
}

func (b *rhbfClosingBody) Close() error { b.closed.Store(true); return nil }

type rhbfTransport func(*http.Request) (*http.Response, error)

func (f rhbfTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TS: packages/provider-utils/src/response-handler.test.ts :: createJsonResponseHandler with experimental_binaryFields > should reject oversized responses before reading the body
func TestTSPortRHBinaryFieldsRejectsOversizedResponse(t *testing.T) {
	body := &rhbfClosingBody{Reader: strings.NewReader("{}")}
	size := fileutil.DefaultMaxDownloadSize + 1
	p, err := New(Config{APIKey: "k", BaseURL: "https://gateway.example.test", HTTPClient: &http.Client{Transport: rhbfTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{"Content-Length": {strconv.FormatInt(int64(size), 10)}}, Body: body, ContentLength: int64(size), Request: r}, nil
	})}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = NewImageModel(p, "openai/gpt-image-1").doStreamingImageRequest(context.Background(), rhbfRequest(providerutils.NodeResponseValidator("gateway", rhbfSchema)))
	if err == nil || !strings.Contains(err.Error(), "exceeded maximum size") {
		t.Fatalf("err = %v, want 'exceeded maximum size'", err)
	}
	if !body.closed.Load() {
		t.Fatal("the response body was not cancelled")
	}
}
