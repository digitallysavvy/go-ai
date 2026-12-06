package jsonstr

import (
	"bytes"
	"encoding/json"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsontag"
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

// MarshalCanonical is Marshal with one spelling of a string that holds invalid
// UTF-8 on every Go release: the character U+FFFD, as JSON.stringify and Go
// 1.27's encoder write it (up to Go 1.26 the encoder wrote the escape
// \ufffd). Use it for text that is hashed, signed or compared across
// processes, where a client built with another Go release must get the same
// bytes for the same value.
func MarshalCanonical(v any) ([]byte, error) {
	b, err := Marshal(v)
	if err != nil {
		return nil, err
	}
	return literalReplacement(b), nil
}

// StdMarshalCanonical is StdMarshal (HTML escaping, as json.Marshal writes) with
// the spelling of MarshalCanonical.
func StdMarshalCanonical(v any) ([]byte, error) {
	b, err := StdMarshal(v)
	if err != nil {
		return nil, err
	}
	return literalReplacement(b), nil
}

// literalReplacement writes the escape \ufffd of an encoder that has it
// (Go up to 1.26) as the character; where the encoder writes the character
// already (Go 1.27) the text is returned as it is.
func literalReplacement(b []byte) []byte {
	if jsontag.StdV2 || !bytes.Contains(b, []byte(`\ufffd`)) {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); {
		if b[i] != '\\' || i+1 >= len(b) {
			out = append(out, b[i])
			i++
			continue
		}
		if bytes.HasPrefix(b[i:], []byte(`\ufffd`)) {
			out = append(out, "\uFFFD"...)
			i += 6
			continue
		}
		out = append(out, b[i], b[i+1]) // any other escape pair, so \\ufffd stays
		i += 2
	}
	return out
}
