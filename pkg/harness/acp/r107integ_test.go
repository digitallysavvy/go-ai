package acp

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

func r107integDoStart(t *testing.T, mut func(*Settings)) (err error) {
	t.Helper()
	h, cerr := CreateACP(testSettings(mut))
	if cerr != nil {
		t.Fatalf("CreateACP: %v", cerr)
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "s", SessionWorkDir: "/w"})
	if sess != nil {
		_ = sess.DoDestroy(context.Background())
	}
	return err
}

// Round 107 docs CR 1: the values Authentication and the permission-mode
// targets hold behind their MarshalJSON were not checked (cycleguard treats
// a json.Marshaler as a leaf), so DoStart panicked in stableStringifySorted.
func TestR107integDoStartRejectsCyclicMarshalerSettings(t *testing.T) {
	cyc := func() map[string]any {
		m := map[string]any{"a": 1}
		m["self"] = m
		return m
	}
	deep := func() map[string]any {
		root := map[string]any{}
		cur := root
		for i := 0; i < 10050; i++ {
			next := map[string]any{}
			cur["n"] = next
			cur = next
		}
		return root
	}
	target := func(v any) *PermissionModeTarget {
		return &PermissionModeTarget{Type: PermissionTargetSessionConfigOption, ConfigID: "mode", Value: v}
	}
	for _, c := range []struct {
		name, setting string
		mut           func(*Settings)
	}{
		{"meta", "authentication.meta", func(s *Settings) { s.Authentication = &Authentication{MethodID: "m", Meta: cyc()} }},
		{"clientCapabilities", "authentication.clientCapabilities", func(s *Settings) {
			s.Authentication = &Authentication{MethodID: "m", ClientCapabilities: cyc()}
		}},
		{"allowReads", "permissionModeMapping", func(s *Settings) {
			s.PermissionModeMapping = &PermissionModeMapping{AllowReads: target(cyc())}
		}},
		{"allowEdits", "permissionModeMapping", func(s *Settings) {
			s.PermissionModeMapping = &PermissionModeMapping{AllowEdits: target([]any{cyc()})}
		}},
		{"allowAll", "permissionModeMapping", func(s *Settings) {
			s.PermissionModeMapping = &PermissionModeMapping{AllowAll: target(cyc())}
		}},
	} {
		err := r107integDoStart(t, c.mut)
		if err == nil || strings.HasPrefix(err.Error(), "panic:") ||
			!strings.Contains(err.Error(), "reference cycle") || !strings.Contains(err.Error(), "ACP "+c.setting) {
			t.Errorf("%s: DoStart error = %v, want ACP %s: ... reference cycle", c.name, err, c.setting)
		}
	}
	// The depth cap is named as such, not as a cycle and not as a panic.
	err := r107integDoStart(t, func(s *Settings) { s.Authentication = &Authentication{MethodID: "m", Meta: deep()} })
	if err == nil || !strings.Contains(err.Error(), "ACP authentication.meta") || !strings.Contains(err.Error(), "nested more than") {
		t.Errorf("deep meta: DoStart error = %v, want the depth-cap error", err)
	}
	// Shared, acyclic values are not a cycle: DoStart gets past the check
	// (it may fail later without a sandbox, but never with a cycle error).
	shared := map[string]any{"k": 1}
	err = r107integDoStart(t, func(s *Settings) {
		s.Authentication = &Authentication{MethodID: "m", Meta: map[string]any{"a": shared, "b": shared}, ClientCapabilities: map[string]any{"c": shared}}
		s.PermissionModeMapping = &PermissionModeMapping{AllowReads: target(true), AllowEdits: target("edit"), AllowAll: target(map[string]any{"x": shared, "y": shared})}
	})
	if err != nil && (strings.Contains(err.Error(), "reference cycle") || strings.HasPrefix(err.Error(), "panic:")) {
		t.Fatalf("shared acyclic settings: DoStart error = %v", err)
	}
	if err := rejectCyclicSettings(Settings{Authentication: &Authentication{MethodID: "m", Meta: map[string]any{"a": shared, "b": shared}}}); err != nil {
		t.Fatalf("shared acyclic meta rejected: %v", err)
	}
}
