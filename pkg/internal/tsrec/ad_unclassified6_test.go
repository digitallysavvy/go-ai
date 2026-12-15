package tsrec

import (
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// isPlain reports whether a decoded value holds only JSON-representable
// values (a Date, RegExp, function or other JS-only value has no Go form).
func isPlain(v interface{}) bool {
	switch x := v.(type) {
	case nil, bool, string, float64, Undefined:
		return true
	case []interface{}:
		for _, e := range x {
			if !isPlain(e) {
				return false
			}
		}
		return true
	case map[string]interface{}:
		for _, e := range x {
			if !isPlain(e) {
				return false
			}
		}
		return true
	}
	return false
}

func init() {
	pureFiles = append(pureFiles,
		// mergeObjects: Go prompt.MergeProviderOptions is the port of TS
		// mergeObjects (its doc says so) over JSON maps.
		pureFile{Pkg: "ai", TestFile: "src/util/merge-objects.test.ts", Spec: PureSpec{Adapters: map[string]PureFn{
			"mergeObjects": func(args []interface{}) (interface{}, error) {
				var ms [2]map[string]interface{}
				for i := 0; i < 2; i++ {
					a := arg(args, i)
					if _, u := a.(Undefined); u {
						continue
					}
					if !isPlain(a) {
						return nil, untranslatable("argument holds a JS-only value (Date, RegExp)")
					}
					m, ok := jsonable(a).(map[string]interface{})
					if !ok {
						return nil, untranslatable("argument is not an object")
					}
					ms[i] = m
				}
				out := prompt.MergeProviderOptions(ms[0], ms[1])
				if out == nil {
					return Undefined{}, nil
				}
				return out, nil
			},
		}}},
		// convertBase64ToUint8Array: types.DecodeFileDataString is the Go
		// entry point; convertUint8ArrayToBase64 is encoding/base64 itself.
		pureFile{Pkg: "provider-utils", TestFile: "src/uint8-utils.test.ts", Spec: PureSpec{
			Adapters: map[string]PureFn{
				"convertBase64ToUint8Array": func(args []interface{}) (interface{}, error) {
					s, ok := arg(args, 0).(string)
					if !ok {
						return nil, argErr("convertBase64ToUint8Array", arg(args, 0))
					}
					return types.DecodeFileDataString(s)
				},
			},
			NoGo: map[string]string{"convertUint8ArrayToBase64": "Go has no wrapper: base64 encoding of bytes is encoding/base64 (stdlib), inline at each call site"},
		}},
		pureFile{Pkg: "ai", TestFile: "src/util/normalize-json-value.test.ts", Spec: PureSpec{NoGo: map[string]string{
			"normalizeJsonValue": "no Go function converts an arbitrary value to a JSON value with an error result; Go values are JSON by construction and checked inline (pkg/provider/serialization.go isJSONSerializable branch)",
		}}},
		pureFile{Pkg: "ai", TestFile: "src/util/is-caused-by-abort.test.ts", Spec: PureSpec{NoGo: map[string]string{
			"isCausedByAbort": "TS tests the name of a JS Error and its cause chain (AbortError, TimeoutError); Go decides by context state in pkg/ai.isAbortErr(ctx, err) (stream.go:6807, unexported), a different input",
		}}},
		pureFile{Pkg: "ai", TestFile: "src/prompt/prepare-tool-choice.test.ts", Spec: PureSpec{NeedsHook: map[string]string{
			"prepareToolChoice": "pkg/ai.preparedToolChoice (generate.go:2554) is unexported (core area)",
		}}},
		pureFile{Pkg: "provider-utils", TestFile: "src/normalize-headers.test.ts", Spec: PureSpec{NoGo: map[string]string{
			"normalizeHeaders": "no Go function lowercases a HeadersInit; harnessutil.NormalizeHeaders also rejects managed headers (different contract), providerutils.ExtractHeaders reads an http.Header",
		}}},
	)
}
