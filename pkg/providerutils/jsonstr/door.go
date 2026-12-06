package jsonstr

import (
	"encoding/json"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// The checked door to encoding/json for a value (or a decode target) the
// caller supplied. Each function is encoding/json's own, byte for byte, with
// the loop check in front: on Go 1.27 a value that reaches itself through
// pointers and interfaces alone would end the process with a fatal stack
// overflow in the encoder, and a decode into such a target would too (see
// cycleguard.CheckEncode). The encode forms cost nothing up to Go 1.26, where
// the encoder reports the cycle itself; the decode forms run the check on every
// release (a ring of two pointers hangs the Go 1.26 decoder).
//
// Use these, not encoding/json, for any value a caller can have put something
// into. registrylint (r121) lists every other call of encoding/json.

// StdMarshal is json.Marshal behind the loop check.
func StdMarshal(v any) ([]byte, error) {
	if err := cycleguard.CheckEncode(v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// StdMarshalIndent is json.MarshalIndent behind the loop check.
func StdMarshalIndent(v any, prefix, indent string) ([]byte, error) {
	if err := cycleguard.CheckEncode(v); err != nil {
		return nil, err
	}
	return json.MarshalIndent(v, prefix, indent)
}

// StdEncode is enc.Encode(v) behind the loop check.
func StdEncode(enc *json.Encoder, v any) error {
	if err := cycleguard.CheckEncode(v); err != nil {
		return err
	}
	return enc.Encode(v)
}

// StdUnmarshal is json.Unmarshal behind the loop check of the target.
func StdUnmarshal(data []byte, v any) error {
	if err := cycleguard.CheckDecode(v); err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// StdDecode is dec.Decode(v) behind the loop check of the target.
func StdDecode(dec *json.Decoder, v any) error {
	if err := cycleguard.CheckDecode(v); err != nil {
		return err
	}
	return dec.Decode(v)
}
