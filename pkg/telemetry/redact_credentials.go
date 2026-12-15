package telemetry

import (
	"context"
	"errors"
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// redactCredentials returns a telemetry-only copy of event with known
// provider credentials replaced by "[redacted]" (TS
// redact-telemetry-credentials.ts, 404ce3b14d / 9f37b45262). FilterEvent
// applies it to every event before it reaches an integration or the
// diagnostic channel; the provider request and the values returned to the
// application keep the real credentials.
//
// Only SDK metadata containers are visited, as in TS, never prompts, tool
// inputs or outputs, or user context:
//   - Tools / StepTools: each provider tool's ProviderArgs
//     (redactProviderToolArgs);
//   - Request / Response / FinalResponse: the Body (redactBody);
//   - Steps / FinalStep: the same, per step.
//
// TS also visits error / cause / errors / lastError: for the
// requestBodyValues of an APICallError (no Go error carries a request body,
// so nothing to redact there) and for a DownloadError, whose URL can carry
// credentials (redactErrorValue).
//
// Values are copied only along the changed path; event itself is never
// modified.
func redactCredentials[E any](event E) E {
	v := reflect.ValueOf(&event).Elem()
	if out, ok := redactAnyValue(v); ok {
		v.Set(out)
	}
	return event
}

// redactAnyValue redacts a struct, a pointer to a struct or an interface
// holding either. ok is false when nothing changed (v is then unchanged).
func redactAnyValue(v reflect.Value) (reflect.Value, bool) {
	switch v.Kind() {
	case reflect.Struct:
		return redactStructValue(v)
	case reflect.Pointer:
		if v.IsNil() || v.Elem().Kind() != reflect.Struct {
			return v, false
		}
		inner, ok := redactStructValue(v.Elem())
		if !ok {
			return v, false
		}
		cp := reflect.New(v.Elem().Type())
		cp.Elem().Set(inner)
		return cp, true
	case reflect.Interface:
		if v.IsNil() {
			return v, false
		}
		inner, ok := redactAnyValue(v.Elem())
		if !ok {
			return v, false
		}
		out := reflect.New(v.Type()).Elem()
		out.Set(inner)
		return out, true
	}
	return v, false
}

func redactStructValue(s reflect.Value) (reflect.Value, bool) {
	type replacement struct {
		index  int
		value  reflect.Value
		hidden bool
	}
	var changes []replacement
	t := s.Type()
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if !sf.IsExported() {
			// the promoted fields of an embedded unexported struct (or pointer
			// to one) are fields of the event: the subscriber reads them
			if sf.Anonymous && (sf.Type.Kind() == reflect.Struct || sf.Type.Kind() == reflect.Pointer) {
				if out, ok := redactAnyValue(hiddenField(addressableCopy(s), i)); ok {
					changes = append(changes, replacement{i, out, true})
				}
			}
			continue
		}
		f := s.Field(i)
		var out reflect.Value
		var ok bool
		switch sf.Name {
		case "Tools", "StepTools":
			out, ok = redactToolsValue(f)
		case "Request", "Response", "FinalResponse":
			out, ok = redactMetadataValue(f)
		case "ProviderOptions":
			out, ok = redactCallProviderOptions(f)
		case "Headers", "RequestHeaders", "ResponseHeaders":
			out, ok = redactHeaderMap(f)
		case "Steps":
			out, ok = redactStepsValue(f)
		case "FinalStep":
			out, ok = redactAnyValue(f)
		default:
			if sf.Type == errorInterface {
				out, ok = redactErrorValue(f)
			} else if sf.Anonymous && (f.Kind() == reflect.Struct || f.Kind() == reflect.Pointer) {
				// An event that embeds another (DecideEndEvent embeds
				// DecideStartEvent): its promoted fields are redacted too.
				out, ok = redactAnyValue(f)
			}
		}
		if ok {
			changes = append(changes, replacement{i, out, false})
		}
	}
	if len(changes) == 0 {
		return s, false
	}
	cp := reflect.New(t).Elem()
	cp.Set(s)
	for _, c := range changes {
		if c.hidden {
			hiddenField(cp, c.index).Set(c.value)
			continue
		}
		cp.Field(c.index).Set(c.value)
	}
	return cp, true
}

// redactCallProviderOptions redacts the Gateway BYOK values
// (providerOptions.gateway.byok) of a call's ProviderOptions field. TS does
// not visit this field (it redacts the Gateway request body); Go does,
// because the caller passes the credential here and the event carries the
// field to subscribers (stricter than TS, by the security-over-parity
// ruling). Only the gateway entry is read and only that key changes.
func redactCallProviderOptions(f reflect.Value) (reflect.Value, bool) {
	if !f.IsValid() || !f.CanInterface() || f.Kind() != reflect.Map || f.IsNil() || f.Type().Key().Kind() != reflect.String {
		return f, false
	}
	key := reflect.ValueOf("gateway").Convert(f.Type().Key())
	gateway := f.MapIndex(key)
	if !gateway.IsValid() {
		return f, false
	}
	out, ok := redactValue(map[string]any{"gateway": gateway.Interface()}, scopeOptions)
	if !ok {
		return f, false
	}
	// A value the redaction could not read comes back as the placeholder, not
	// as an options object: the entry is replaced by it (never left as it was,
	// with the credentials it holds).
	var repl reflect.Value
	if m, isMap := out.(map[string]any); isMap {
		repl = reflect.ValueOf(m["gateway"])
	} else {
		repl = reflect.ValueOf(out)
	}
	cp := reflect.MakeMapWithSize(f.Type(), f.Len())
	for it := f.MapRange(); it.Next(); {
		cp.SetMapIndex(it.Key(), it.Value())
	}
	if repl.IsValid() && repl.Type().AssignableTo(f.Type().Elem()) {
		cp.SetMapIndex(key, repl)
	} else {
		// The element type cannot hold the redacted shape: drop the entry
		// rather than keep the credential.
		cp.SetMapIndex(key, reflect.Value{})
	}
	return cp, true
}

func redactStepsValue(f reflect.Value) (reflect.Value, bool) {
	if f.Kind() != reflect.Slice || f.IsNil() {
		return f, false
	}
	var out reflect.Value
	for i := 0; i < f.Len(); i++ {
		step, ok := redactAnyValue(f.Index(i))
		if !ok {
			continue
		}
		if !out.IsValid() {
			out = reflect.MakeSlice(f.Type(), f.Len(), f.Len())
			reflect.Copy(out, f)
		}
		out.Index(i).Set(step)
	}
	if !out.IsValid() {
		return f, false
	}
	return out, true
}

// redactMetadataValue redacts the Body and the header maps of request /
// response metadata (TS redactMetadata): every struct with such members that
// the value holds, whatever the pointers, interfaces and lists around it. A
// value that cannot be walked is dropped (its zero value).
func redactMetadataValue(f reflect.Value) (reflect.Value, bool) {
	out, changed, ok := walkKinds(f, redactMetadataStruct)
	if !ok {
		return reflect.Zero(f.Type()), true
	}
	return out, changed
}

// redactMetadataStruct is the leaf of that walk: a struct with a Body or a
// header map member.
func redactMetadataStruct(f reflect.Value) (reflect.Value, bool, bool) {
	names := []string{"Headers", "ResponseHeaders", "RequestHeaders"}
	_, hasBody := f.Type().FieldByName("Body")
	hasHeaders := false
	for _, name := range names {
		_, has := f.Type().FieldByName(name)
		hasHeaders = hasHeaders || has
	}
	if !hasBody && !hasHeaders {
		return f, false, false
	}
	// The members may be promoted from an embedded struct or pointer (exported
	// or not): they are read and written on a copy, with every embedded pointer
	// on the way copied too, so the value the caller holds is never written
	// (and a nil embedded pointer holds nothing).
	cp := reflect.New(f.Type()).Elem()
	cp.Set(f)
	changed := false
	// A Body of any type is read (a typed body, a string or bytes, is as much a
	// request / response body as one held by an interface); the redacted value
	// has the field's type, or the field's zero value when it cannot hold it.
	if bf := promotedField(cp, "Body"); bf.IsValid() && (bf.Kind() != reflect.Interface || !bf.IsNil()) {
		if redacted, ok := redactBody(bf.Interface()); ok {
			bf.Set(fitValue(bf.Type(), reflect.ValueOf(redacted)))
			changed = true
		}
	}
	for _, name := range names {
		if cf := promotedField(cp, name); cf.IsValid() {
			if redacted, ok := redactHeaderMap(cf); ok {
				cf.Set(redacted)
				changed = true
			}
		}
	}
	if !changed {
		return f, false, true
	}
	return cp, true, true
}

// promotedField returns the field name of the addressable struct cp, found
// through embedded structs and pointers as encoding/json and the Go selector
// find it, as a settable value; every embedded pointer on the way is replaced
// in cp by a pointer to a copy. It is invalid when the field does not exist or
// an embedded pointer on the way is nil.
func promotedField(cp reflect.Value, name string) reflect.Value {
	sf, ok := cp.Type().FieldByName(name)
	if !ok {
		return reflect.Value{}
	}
	v := cp
	for _, i := range sf.Index {
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return reflect.Value{}
			}
			np := reflect.New(v.Type().Elem())
			np.Elem().Set(v.Elem())
			v.Set(np)
			v = np.Elem()
		}
		v = hiddenField(v, i)
	}
	return v
}

// redactToolsValue redacts the provider tools of a Tools / StepTools field
// (TS redactTools): the field is a typed list of tools, a prepared list of
// ordered definitions, or any value holding tool definitions with an `id` and
// `args`. The result has the field's type, or its zero value when the field
// cannot hold it (the tools are dropped from the telemetry copy, never left
// with their credentials).
func redactToolsValue(f reflect.Value) (reflect.Value, bool) {
	if !f.IsValid() || !f.CanInterface() {
		return f, false
	}
	var out any
	var changed bool
	if defs, ok := f.Interface().([]*jsonorder.Object); ok {
		// Prepared definitions (toolDefinitionsList takes them as given): keep
		// the type and each definition's key order.
		var cp []*jsonorder.Object
		for i, def := range defs {
			if r, ok := redactOrderedToolDefinition(def); ok {
				if cp == nil {
					cp = append([]*jsonorder.Object(nil), defs...)
				}
				cp[i] = r
			}
		}
		out, changed = cp, cp != nil
	} else {
		out, changed = redactValue(f.Interface(), scopeTools)
	}
	if !changed {
		return f, false
	}
	return fitValue(f.Type(), reflect.ValueOf(out)), true
}

// fitValue gives r the type t of the field it replaces, or t's zero value.
func fitValue(t reflect.Type, r reflect.Value) reflect.Value {
	switch {
	case !r.IsValid():
	case r.Type().AssignableTo(t):
		out := reflect.New(t).Elem()
		out.Set(r)
		return out
	case r.Type().ConvertibleTo(t) && r.Kind() == t.Kind():
		return r.Convert(t)
	}
	return reflect.Zero(t)
}

// redactOrderedToolDefinition redacts the args of a prepared provider tool
// definition ({type, name, id, args}) by its id, keeping the key order.
func redactOrderedToolDefinition(def *jsonorder.Object) (*jsonorder.Object, bool) {
	if def == nil {
		return def, false
	}
	idValue, _ := def.Get("id")
	id, _ := idValue.(string)
	argsValue, _ := def.Get("args")
	redacted, changed := redactArgs(id, argsValue, false)
	if !changed {
		return def, false
	}
	out := jsonorder.New()
	for _, k := range def.Keys() {
		v, _ := def.Get(k)
		out.Set(k, v)
	}
	out.Set("args", redacted)
	return out, true
}

// redactTool redacts a provider tool's ProviderArgs by its provider ID, and
// its ProviderOptions: Go's OpenAI tool constructors keep the typed config
// the request builder reads there (MCPConfig, CodeInterpreterConfig, the
// shell environment), with the same credentials. Members the JSON form omits
// (the Execute func, ...) are kept: only these two are assigned.
func redactTool(t types.Tool) (types.Tool, bool) {
	changed := false
	if t.ProviderArgs != nil {
		if args, ok := redactArgs(t.ProviderID, t.ProviderArgs, false); ok {
			m, _ := args.(map[string]any)
			if m == nil {
				m = map[string]any{}
			}
			t.ProviderArgs, changed = m, true
		}
	}
	if t.ProviderOptions != nil && t.ProviderID != "google.mcp_server" {
		if opts, ok := redactArgs(t.ProviderID, t.ProviderOptions, true); ok {
			t.ProviderOptions, changed = opts, true
		}
	}
	return t, changed
}

// redactProviderToolArgs removes provider credentials from a telemetry-only
// copy of a provider tool's args (TS redactOpenAIToolArgs, the redactArgs of
// the openai.mcp, openai.code_interpreter and openai.shell factories, and
// redactGoogleToolArgs). args itself is never modified (the provider request
// needs the real values); other tools pass through unchanged.
func redactProviderToolArgs(id string, args map[string]interface{}) map[string]interface{} {
	out, _ := redactProviderToolArgsChanged(id, args)
	return out
}

func redactProviderToolArgsChanged(id string, args map[string]interface{}) (map[string]interface{}, bool) {
	out, changed := redactArgs(id, args, false)
	if !changed {
		return args, false
	}
	m, _ := out.(map[string]any)
	if m == nil {
		m = map[string]any{}
	}
	return m, true
}

// redactBody redacts a raw request or response body (TS redactBody): the
// OpenAI Responses tool credentials in its `tools`, the provider tool
// definitions a gateway forwards there, and the Gateway BYOK values. A text
// body stays text of the same Go type. ok is false when nothing changed.
//
// TS applies the wire rules only to bodies the OpenAI Responses model
// annotated; Go has no annotation, so it applies them to every body with
// such a tool (an MCP tool's authorization in an xAI Responses body is
// redacted too: known difference, S2).
func redactBody(body interface{}) (interface{}, bool) { return redactValue(body, scopeBody) }

// redactErrorValue is TS redactDownloadError (15bfd6b262): an error that is
// or wraps a download error becomes a telemetry-only *DownloadError with the
// URL "[redacted]", the status kept, no cause, and the message "Failed to
// download a file." A file URL can carry credentials (a signed query
// string), and the original message and cause print it. Wrapping errors
// around the download error are dropped with it, since their text repeats
// the URL; errors.As still finds the *DownloadError. Other errors are left
// as they are.
func redactErrorValue(f reflect.Value) (result reflect.Value, replaced bool) {
	if f.IsNil() {
		return f, false
	}
	// errors.As runs the caller's Unwrap / As methods: one that panics or ends
	// its goroutine (runtime.Goexit) is an error that cannot be read, replaced
	// by the placeholder.
	if fault := guard.CallIsolated(context.Background(), "error Unwrap / As", func() { result, replaced = redactErrorValueInner(f) }, nil); fault != nil {
		out := reflect.New(f.Type()).Elem()
		out.Set(reflect.ValueOf(errors.New(filteredErrorText)))
		return out, true
	}
	return result, replaced
}

func redactErrorValueInner(f reflect.Value) (result reflect.Value, replaced bool) {
	err, ok := f.Interface().(error)
	if !ok {
		return f, false
	}
	// A typed nil error holds nothing to redact, and errors.As would call
	// its Unwrap on a nil receiver.
	if rv := reflect.ValueOf(err); rv.Kind() == reflect.Pointer && rv.IsNil() {
		return f, false
	}
	// One bounded walk (errwalk), not errors.As: the error comes from caller code
	// and its Unwrap chain may be cyclic. When the walk was cut short (the depth,
	// the node budget or a cycle) without finding a download error, a download
	// error with a URL may sit in the part that was not read: the whole error
	// is replaced by the placeholder (fail closed).
	download, foundDownload, complete := errwalk.AsChecked[*providererrors.DownloadError](err)
	if !foundDownload || download == nil {
		if !complete {
			out := reflect.New(f.Type()).Elem()
			out.Set(reflect.ValueOf(errors.New(filteredErrorText)))
			return out, true
		}
		if pe, ok := errwalk.As[*providererrors.ProviderError](err); ok {
			if cp, ok := redactProviderErrorHeaders(pe); ok {
				out := reflect.New(f.Type()).Elem()
				out.Set(reflect.ValueOf(error(cp)))
				return out, true
			}
		}
		return f, false
	}
	out := reflect.New(f.Type()).Elem()
	out.Set(reflect.ValueOf(error(redactDownloadError(download))))
	return out, true
}

func redactDownloadError(e *providererrors.DownloadError) *providererrors.DownloadError {
	return &providererrors.DownloadError{
		URL:        redactedToolValue,
		StatusCode: e.StatusCode,
		StatusText: e.StatusText,
		Message:    "Failed to download a file.",
	}
}
