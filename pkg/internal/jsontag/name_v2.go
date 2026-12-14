//go:build goexperiment.jsonv2

package jsontag

// Name is the member name of tag under the running release's encoding/json
// (here: on encoding/json/v2): "" when the tag names nothing usable.
func Name(tag string) string { return NameV2(tag) }

// HasOption reports whether the tag lists the option want, under the running
// release's encoding/json.
func HasOption(tag, want string) bool { return HasOptionV2(tag, want) }

// StdV2 reports whether encoding/json runs on encoding/json/v2 in this build.
const StdV2 = true
