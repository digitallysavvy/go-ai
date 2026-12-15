package tsrec

import (
	"encoding/base64"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/speechstream"
)

// Go-part to TS-shape converters for the speech stream envelope. Naming and
// representation only: Go holds audio as bytes and a timestamp as time.Time;
// TS holds the base64 string and a Date.

func tsDate(t time.Time) DateVal {
	return DateVal(t.UTC().Format("2006-01-02T15:04:05.000Z"))
}

func speechPartToTS(p *provider.SpeechStreamPart) interface{} {
	m := map[string]interface{}{"type": p.Type}
	set := func(k string, v interface{}) { m[k] = v }
	switch p.Type {
	case provider.SpeechStreamPartTypeStreamStart:
		set("warnings", FromGo(p.Warnings))
		if p.Warnings == nil {
			set("warnings", []interface{}{})
		}
	case provider.SpeechStreamPartTypeAudio:
		if p.ID != "" {
			set("id", p.ID)
		}
		set("audio", base64.StdEncoding.EncodeToString(p.Audio))
		af := map[string]interface{}{"type": p.AudioFormat.Type}
		if p.AudioFormat.Rate != nil {
			af["rate"] = float64(*p.AudioFormat.Rate)
		}
		set("audioFormat", af)
		if p.ProviderMetadata != nil {
			set("providerMetadata", FromGo(p.ProviderMetadata))
		}
	case provider.SpeechStreamPartTypeResponseMetadata:
		if !p.Timestamp.IsZero() {
			set("timestamp", tsDate(p.Timestamp))
		}
		if p.ModelID != "" {
			set("modelId", p.ModelID)
		}
		if p.Headers != nil {
			set("headers", FromGo(p.Headers))
		}
		if p.Body != nil {
			set("body", FromGo(p.Body))
		}
	case provider.SpeechStreamPartTypeFinish:
		if p.Usage != nil {
			set("usage", FromGo(p.Usage))
		}
		if p.ProviderMetadata != nil {
			set("providerMetadata", FromGo(p.ProviderMetadata))
		}
	case provider.SpeechStreamPartTypeRaw:
		set("rawValue", FromGo(p.RawValue))
	case provider.SpeechStreamPartTypeError:
		set("error", FromGo(p.Err))
	}
	return m
}

// tsErrPayload is a Go error carrying the TS class name of a recorded Error.
type tsErrPayload struct{ name, msg string }

func (e tsErrPayload) Error() string     { return e.msg }
func (e tsErrPayload) ErrorName() string { return e.name }

// tsSpeechPartToGo reads a recorded TS speech part (as the test passed it).
func tsSpeechPartToGo(v interface{}) (*provider.SpeechStreamPart, error) {
	o, ok := v.(map[string]interface{})
	if !ok {
		return nil, untranslatable("part is not an object")
	}
	p := &provider.SpeechStreamPart{}
	p.Type, _ = o["type"].(string)
	for k, val := range o {
		if _, u := val.(Undefined); u {
			continue
		}
		switch k {
		case "type":
		case "id":
			p.ID, _ = val.(string)
		case "audio":
			b, ok := val.([]byte)
			if !ok {
				return nil, untranslatable("audio is not bytes")
			}
			p.Audio = b
		case "audioFormat":
			var af struct {
				Type string
				Rate *int
			}
			if err := into(val, &af); err != nil {
				return nil, untranslatable("audioFormat: %v", err)
			}
			p.AudioFormat = provider.AudioFormat{Type: af.Type, Rate: af.Rate}
		case "providerMetadata":
			mm, _ := jsonable(val).(map[string]interface{})
			p.ProviderMetadata = mm
		case "warnings":
			var ws []types.Warning
			if err := into(val, &ws); err != nil {
				return nil, untranslatable("warnings: %v", err)
			}
			p.Warnings = ws
		case "timestamp":
			d, ok := val.(DateVal)
			if !ok {
				return nil, untranslatable("timestamp is not a Date")
			}
			t, err := time.Parse(time.RFC3339Nano, string(d))
			if err != nil {
				return nil, untranslatable("timestamp: %v", err)
			}
			p.Timestamp = t
		case "modelId":
			p.ModelID, _ = val.(string)
		case "headers":
			var h map[string]string
			if err := into(val, &h); err != nil {
				return nil, untranslatable("headers: %v", err)
			}
			p.Headers = h
		case "body":
			p.Body = jsonable(val)
		case "usage":
			var u provider.SpeechStreamUsage
			if err := into(val, &u); err != nil {
				return nil, untranslatable("usage: %v", err)
			}
			p.Usage = &u
		case "rawValue":
			p.RawValue = jsonable(val)
		case "error":
			if e, ok := val.(*ErrVal); ok {
				p.Err = tsErrPayload{name: e.Name, msg: e.Message}
			} else {
				p.Err = jsonable(val)
			}
		default:
			return nil, untranslatable("part key %q", k)
		}
	}
	return p, nil
}

func speechFrameToTS(f speechstream.ClientFrame) interface{} {
	switch f.Kind {
	case speechstream.ClientFrameStart:
		return map[string]interface{}{"type": "start", "frame": FromGo(f.Start)}
	case speechstream.ClientFrameTextDelta:
		m := map[string]interface{}{"type": "text-delta", "delta": f.Delta}
		if f.Voice != "" {
			m["voice"] = f.Voice
		}
		if f.ProviderOptions != nil {
			m["providerOptions"] = FromGo(f.ProviderOptions)
		}
		return m
	case speechstream.ClientFrameInvalid:
		return map[string]interface{}{"type": "invalid", "message": f.Message}
	}
	return map[string]interface{}{"type": f.Kind}
}

func init() {
	pureFiles = append(pureFiles, pureFile{Pkg: "provider-utils", TestFile: "src/speech-stream-envelope.test.ts", Spec: PureSpec{Adapters: map[string]PureFn{
		"parseSpeechStreamClientFrame": func(args []interface{}) (interface{}, error) {
			s, ok := arg(args, 0).(string)
			if !ok {
				return nil, argErr("parseSpeechStreamClientFrame", arg(args, 0))
			}
			return speechFrameToTS(speechstream.ParseClientFrame(s)), nil
		},
		"parseSpeechStreamPart": func(args []interface{}) (interface{}, error) {
			s, ok := arg(args, 0).(string)
			if !ok {
				return nil, argErr("parseSpeechStreamPart", arg(args, 0))
			}
			p, ok := speechstream.ParsePart(s)
			if !ok {
				return Undefined{}, nil
			}
			return speechPartToTS(p), nil
		},
		"serializeSpeechStreamPart": func(args []interface{}) (interface{}, error) {
			p, err := tsSpeechPartToGo(arg(args, 0))
			if err != nil {
				return nil, err
			}
			s, ok := speechstream.SerializePart(p)
			if !ok {
				return Undefined{}, nil
			}
			return s, nil
		},
	}}})
}
