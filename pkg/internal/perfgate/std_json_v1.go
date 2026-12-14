//go:build !goexperiment.jsonv2

package perfgate

// StdJSONv2 reports whether encoding/json runs on encoding/json/v2 in this
// build (Go 1.27, or an older release built with GOEXPERIMENT=jsonv2).
const StdJSONv2 = false
