// Package override is the one home of the rule "is this per-call option set?".
//
// A per-call value replaces the agent's own only if the caller explicitly
// provided something (TS `options.x ?? agent.x`): a nil interface and a typed
// nil pointer, map, slice or channel are unset; a typed nil func is SET (the
// call panics and the panic denies, never a silent fall back to a looser
// agent value); an empty non-nil map or slice is set (a deliberate clear).
// Secrets are the exception: an empty secret is unset (a zero-length HMAC key
// would sign with nothing), and a tool approval configuration has its own
// rule (UnsetApproval). A test in pkg/agent lints that no per-call merge of
// an interface-typed field bypasses this package.
package override

import "reflect"

// Unset reports whether v is an unset per-call value.
func Unset(v any) bool {
	if v == nil {
		return true
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Chan, reflect.Interface:
		return rv.IsNil()
	}
	return false
}

// First returns the first value that is not Unset, or nil.
func First(values ...any) any {
	for _, v := range values {
		if !Unset(v) {
			return v
		}
	}
	return nil
}

// Secret returns the first non-empty secret, or nil.
func Secret(secrets ...[]byte) []byte {
	for _, s := range secrets {
		if len(s) > 0 {
			return s
		}
	}
	return nil
}

// UnsetApproval is Unset for a tool approval configuration: only nil and a nil
// map are unset. A typed nil policy object (*OPAApproval, *ShadowApproval,
// *ToolApprovalResult) stays SET: using it denies (fail closed), it never
// silently falls back to the agent's looser configuration.
func UnsetApproval(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	return rv.Kind() == reflect.Map && rv.IsNil()
}
