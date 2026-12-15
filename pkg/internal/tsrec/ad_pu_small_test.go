package tsrec

import (
	"encoding/base64"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/tool"
)

func init() {
	nf := "not located by a name and synonym search under pkg/providerutils, pkg/provider, pkg/internal; proposal na (unverified)"
	addFile("provider-utils", "src/as-array.test.ts", PureSpec{NoGo: map[string]string{"asArray": "Go callers use slices directly; proposal na"}})
	addFile("provider-utils", "src/filter-nullable.test.ts", PureSpec{NoGo: map[string]string{"filterNullable": "no Go function drops nil entries from a list; proposal na"}})
	addFile("provider-utils", "src/is-record.test.ts", PureSpec{NoGo: map[string]string{"isRecord": "JS object test; Go uses type switches on map[string]interface{}; proposal na"}})
	addFile("provider-utils", "src/is-browser-runtime.test.ts", PureSpec{NoGo: map[string]string{"isBrowserRuntime": "JS runtime probe; no Go counterpart; proposal na"}})
	addFile("provider-utils", "src/cancel-response-body.test.ts", PureSpec{NoGo: map[string]string{"cancelResponseBody": "TS cancels a fetch Response body; Go closes http.Response.Body at the call sites; proposal na (unverified)"}})
	addFile("provider-utils", "src/is-abort-error.test.ts", PureSpec{Adapters: deferred("Go counterpart not adapted: abort is decided from context state (pkg/ai/stream.go:6807 isAbortErr, unexported), TS tests the error name", "isAbortError")})
	addFile("provider-utils", "src/handle-fetch-error.test.ts", PureSpec{Adapters: deferred("TS wraps fetch TypeErrors in APICallError; the Go counterpart is not adapted (net/http errors are wrapped at call sites)", "handleFetchError")})
	addFile("provider-utils", "src/create-null-language-model-usage.test.ts", PureSpec{Adapters: deferred("TS LanguageModelUsage layout (nested inputTokenDetails) vs flat Go types.Usage", "createNullLanguageModelUsage")})
	addFile("provider-utils", "src/convert-inline-file-data-to-uint8-array.test.ts", PureSpec{Adapters: deferred("Go FileData is tagged base64 text (types.DecodeFileDataString); bytes input and bytes result are not separable here", "convertInlineFileDataToUint8Array")})
	addFile("provider-utils", "src/cross-realm-file-data.node.test.ts", PureSpec{
		NoGo:     map[string]string{"isProviderReference": "the Go type system is the guard (types.ProviderReference); proposal na"},
		Adapters: deferred("cross-realm typed arrays (node vm)", "convertInlineFileDataToUint8Array"),
	})
	addFile("provider-utils", "src/read-response-with-size-limit.test.ts", PureSpec{Adapters: deferred("Response bodies are streams (internal/fileutil.ReadResponseWithSizeLimit takes an *http.Response); stream design job", "readResponseWithSizeLimit")})
	addFile("provider-utils", "src/response-handler.test.ts", PureSpec{Adapters: deferred("response handlers read streams and spies; stream design job", "createJsonLinesResponseHandler", "parseJSON", "safeParseJSON", "readResponseWithSizeLimit", "parseJsonEventStream", "createBinaryResponseHandler", "createBinaryStreamResponseHandler", "convertBase64ToUint8Array", "createJsonResponseHandler", "createJsonErrorResponseHandler", "createEventSourceResponseHandler", "createStatusCodeErrorResponseHandler", "createTextResponseHandler", "createBinaryStreamResponseHandler")})
	addFile("provider-utils", "src/serialize-model-options.test.ts", PureSpec{Adapters: deferred("no Go counterpart located by name; spies and class instances", "serializeModelOptions")})
	addFile("provider-utils", "src/stringify-with-bigint-and-cycles.test.ts", PureSpec{NoGo: map[string]string{"stringifyWithBigIntAndCycles": "no exported Go function; closest providerutils/js_string.go:23 jsString (unexported) and cycleguard; proposal na"}})
	addFile("provider-utils", "src/to-json-schema/zod3-to-json-schema/parse-def.test.ts", PureSpec{NoGo: map[string]string{"parseDef": "zod3-to-json-schema converter; Go has no zod"}})
	addFile("provider-utils", "src/to-json-schema/zod3-to-json-schema/parsers/pipe.test.ts", PureSpec{NoGo: map[string]string{"parseDef": "zod3-to-json-schema converter; Go has no zod"}})
	_ = nf

	addFile("provider-utils", "src/types/executable-tool.test.ts", PureSpec{Adapters: deferred("tool objects with execute callbacks; Go: providerutils/tool.IsExecutableTool takes a *types.Tool whose Execute is a Go func", "isExecutableTool", "executeTool")})

	addFile("provider-utils", "src/streaming-tool-call-argument-state.test.ts", PureSpec{Adapters: map[string]PureFn{
		"startsWithStructuredValue": func(args []interface{}) (interface{}, error) {
			s, ok := arg(args, 0).(string)
			if !ok {
				return nil, untranslatable("the Go entry takes a string; a null or undefined argument has no Go form")
			}
			return streaming.StartsWithStructuredValue(s), nil
		},
	}})

	addFile("provider-utils", "src/resolve-provider-reference.test.ts", PureSpec{Adapters: map[string]PureFn{
		"resolveProviderReference": func(args []interface{}) (interface{}, error) {
			o, ok := arg(args, 0).(map[string]interface{})
			if !ok {
				return nil, argErr("resolveProviderReference", arg(args, 0))
			}
			ref := types.ProviderReference{}
			rm, _ := o["reference"].(map[string]interface{})
			for k, v := range rm {
				s, ok := v.(string)
				if !ok {
					return nil, untranslatable("reference value is not a string")
				}
				ref[k] = s
			}
			p, _ := o["provider"].(string)
			id, err := providerutils.ResolveProviderReference(ref, p)
			if err != nil {
				return nil, tsNamedErr(err)
			}
			return id, nil
		},
	}})

	addFile("provider-utils", "src/convert-image-model-file-to-data-uri.test.ts", PureSpec{Adapters: map[string]PureFn{
		"convertImageModelFileToDataUri": func(args []interface{}) (interface{}, error) {
			o, ok := arg(args, 0).(map[string]interface{})
			if !ok {
				return nil, argErr("convertImageModelFileToDataUri", arg(args, 0))
			}
			if err := onlyKeys(o, "type", "url", "mediaType", "data"); err != nil {
				return nil, err
			}
			f := provider.ImageFile{}
			f.Type, _ = o["type"].(string)
			f.URL, _ = o["url"].(string)
			f.MediaType, _ = o["mediaType"].(string)
			switch d := o["data"].(type) {
			case []byte:
				f.Data = d
			case string:
				// TS holds base64 text; Go holds the bytes. Only text that
				// decodes and re-encodes to itself is the same payload.
				b, err := base64.StdEncoding.DecodeString(d)
				if err != nil || base64.StdEncoding.EncodeToString(b) != d {
					return nil, untranslatable("base64 text that is not canonical base64 has no byte form")
				}
				f.Data = b
			}
			return providerutils.ImageFileToDataURI(f), nil
		},
	}})
	_ = tool.IsExecutableTool
}
