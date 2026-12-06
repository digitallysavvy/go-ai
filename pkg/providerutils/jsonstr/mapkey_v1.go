//go:build !goexperiment.jsonv2

package jsonstr

import "reflect"

// mapKeysViaEncoder is true where encoding/json writes more map keys than the
// string, integer and encoding.TextMarshaler ones (Go 1.27); up to Go 1.26 the
// walk knows the keys it can write.
const mapKeysViaEncoder = false

func mapKeyFromEncoder(reflect.Value) (string, error) {
	panic("jsonstr: mapKeyFromEncoder on a release without it")
}
