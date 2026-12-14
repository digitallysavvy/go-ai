//go:build !goexperiment.jsonv2

package adversarial

// stdLimitsNesting reports whether encoding/json refuses to encode a value
// nested more than 10000 levels deep (Go 1.27, where it runs on
// encoding/json/v2; up to Go 1.26 it has no such limit).
const stdLimitsNesting = false
