package tool

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/schema"
)

func r107rtCyclicSchemaMap() map[string]interface{} {
	m := map[string]interface{}{"type": "object"}
	m["properties"] = map[string]interface{}{"a": m}
	return m
}

func r107rtProbes() map[string]func() interface{} {
	return map[string]func() interface{}{
		"validator": func() interface{} { return schema.NewJSONSchema(r107rtCyclicSchemaMap()) },
		"nested validator": func() interface{} {
			return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": schema.NewJSONSchema(r107rtCyclicSchemaMap())}}
		},
	}
}

func TestR107rtProbeChild(t *testing.T) {
	name := os.Getenv("R107RT_PROBE")
	if name == "" {
		t.Skip("child only")
	}
	in := r107rtProbes()[name]()
	if SanitizeAnthropicSchema(in) == nil {
		t.Fatal("nil")
	}
}

// A schema reached through a Validator whose map contains itself is handed
// back, not recursed into (a fatal stack overflow cannot be recovered, so
// each probe runs in its own process).
func TestR107rtSanitizeCyclicValidatorSchema(t *testing.T) {
	for name := range r107rtProbes() {
		cmd := exec.Command(os.Args[0], "-test.run=^TestR107rtProbeChild$")
		cmd.Env = append(os.Environ(), "R107RT_PROBE="+name)
		done := make(chan struct{})
		var out []byte
		var err error
		go func() { out, err = cmd.CombinedOutput(); close(done) }()
		select {
		case <-done:
		case <-time.After(60 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatalf("%s: did not finish", name)
		}
		if err != nil && strings.Contains(string(out), "stack") {
			t.Fatalf("%s: stack overflow", name)
		}
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
	}
}
