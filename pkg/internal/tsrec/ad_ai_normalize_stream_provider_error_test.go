package tsrec

import (
	"errors"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

func init() {
	pureFiles = append(pureFiles, pureFile{Pkg: "ai", TestFile: "src/prompt/normalize-stream-provider-error.test.ts", Spec: PureSpec{Adapters: map[string]PureFn{
		// TS takes the raw error value. Go takes (err, providerName, data):
		// a recorded record is data and its message the error text (what a
		// provider that passes the payload gives). Values that are not a
		// record with a string message are returned unchanged by TS (the
		// input object itself), which has no Go form.
		"normalizeStreamProviderError": func(args []interface{}) (interface{}, error) {
			rec, ok := arg(args, 0).(map[string]interface{})
			if !ok {
				return nil, untranslatable("TS returns a non-record input value itself; Go's entry point takes an error")
			}
			if _, has := rec["data"]; has {
				return nil, untranslatable("the input already is a typed provider error record (carries its own data field); Go's entry point takes the raw payload as a separate argument")
			}
			msg, ok := rec["message"].(string)
			if !ok {
				return nil, untranslatable("record without a string message: TS returns the input object itself; Go returns its error argument")
			}
			out := providererrors.NormalizeStreamProviderError(errors.New(msg), "test", jsonable(rec))
			var spe *providererrors.StreamProviderError
			if !errors.As(out, &spe) {
				return nil, untranslatable("Go returned its input error unchanged")
			}
			f := map[string]interface{}{"isRetryable": spe.IsRetryable, "data": FromGo(spe.Data)}
			if spe.StatusCode != nil {
				f["statusCode"] = float64(*spe.StatusCode)
			}
			if spe.Type != "" {
				f["type"] = spe.Type
			}
			if spe.Code != nil {
				f["code"] = FromGo(spe.Code)
			}
			return &ErrVal{Name: "AI_StreamProviderError", Message: spe.Message, Fields: f}, nil
		},
		"createProviderStreamError": func(args []interface{}) (interface{}, error) {
			return nil, untranslatable("createProviderStreamError builds the test's input record; it is not a unit of the SDK")
		},
	}}})
}
