package provider

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// Round 115 review. The credential scan reads every byte of every string it
// visits, so text is work: a ladder of 1 MiB strings was rejected only after
// 590,000 units, which is 590 GB scanned (minutes of CPU for 1 KiB strings).
func TestR115budgetrevConfigCountsText(t *testing.T) {
	s := &configSanitizer{visiting: map[configVisit]bool{}, budget: cycleguard.NewBudget(cycleguard.WorkLimit)}
	s.sanitize(reflect.ValueOf(map[string]interface{}{"model": strings.Repeat("x", 1<<20)}), "", true)
	if got := s.budget.Total(); got < (1<<20)>>configByteShift {
		t.Fatalf("a string of 1 MiB counted %d units, want at least %d", got, (1<<20)>>configByteShift)
	}
	s = &configSanitizer{visiting: map[configVisit]bool{}, budget: cycleguard.NewBudget(cycleguard.WorkLimit)}
	s.sanitize(reflect.ValueOf(map[string]interface{}{strings.Repeat("k", 1<<20): 1}), "", true)
	if got := s.budget.Total(); got < (1<<20)>>configByteShift {
		t.Fatalf("a map key of 1 MiB counted %d units, want at least %d", got, (1<<20)>>configByteShift)
	}
}

func TestR115budgetrevConfigByteLaddersDropped(t *testing.T) {
	old := maxConfigWork
	maxConfigWork = cycleguard.WorkLimit / 8
	defer func() { maxConfigWork = old }()
	for name, v := range map[string]any{
		"string":  adversarial.RevBytes(40, 4<<10),
		"map key": adversarial.RevKeyBytes(40, 4<<10),
		"typed":   adversarial.RevTypedBytes(40, 4<<10),
	} {
		got, err := SerializableConfigChecked(map[string]interface{}{"x": v})
		if !errors.Is(err, ErrConfigTooShared) || got != nil {
			t.Fatalf("%s: err %v got %v", name, err, got)
		}
	}
}

// Legitimate sharing (a 200-entry enum from 5,000 properties, a 2,000-element
// default list from 500 tool definitions, one options map on 10,000 messages,
// three levels of fan 60) is kept, as at v0.5.2.
func TestR115budgetrevConfigLegitimateSharingKept(t *testing.T) {
	for _, c := range adversarial.RevCases() {
		if !c.Accept {
			continue
		}
		if SerializableConfig(map[string]interface{}{"x": c.Build()}) == nil {
			t.Errorf("%s: dropped", c.Name)
		}
	}
}
