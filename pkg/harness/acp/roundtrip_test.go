package acp

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/harness/acp", []jsonrt.Case{
		{Key: "pkg/harness/acp.ColdSessionState", Type: reflect.TypeFor[ColdSessionState](), Fix: fixACP, Discriminators: acpDisc, Normalised: nilToolsNorm},
		{Key: "pkg/harness/acp.ContentBlock", Type: reflect.TypeFor[ContentBlock](), Normalised: map[string]string{"Data": "written only for the shape the discriminator selects; the other shapes do not carry it", "MimeType": "written only for the shape the discriminator selects; the other shapes do not carry it", "Text": "written only for the shape the discriminator selects; the other shapes do not carry it"}, Discriminators: map[string][]string{"Type": {"image", "text"}}},
		{Key: "pkg/harness/acp.StartMessage", Type: reflect.TypeFor[StartMessage](), Fix: fixACP, Normalised: map[string]string{"TurnStartConfig": "the nested config reads a nil Tools / BuiltinTools back as [] (nilToolsNormalised)"}, Alternatives: map[string]string{"Prompt": "two Go fields share the name: the embedded StartBase.Prompt string is shadowed by the ACP []ContentBlock Prompt, so only the block array is written"}, Discriminators: acpDisc},
		{Key: "pkg/harness/acp.TurnStartConfig", Type: reflect.TypeFor[TurnStartConfig](), Fix: fixACP, Normalised: nilToolsNorm, Discriminators: acpDisc},
		{Key: "pkg/harness/acp.providerAuthenticationCompatibility", Type: reflect.TypeFor[providerAuthenticationCompatibility](), OneWay: "marshal-only (sig M): authentication-profile digest payload (TS ACPProviderAuthenticationCompatibility), default decoder does not read env / credentialSource", Discriminators: map[string][]string{"Type": {"ai-gateway"}}},
		{Key: "pkg/harness/acp.Authentication", Type: reflect.TypeFor[Authentication]()},
		{Key: "pkg/harness/acp.InstructionMapping", Type: reflect.TypeFor[InstructionMapping](), Fix: fixACP, Discriminators: acpDisc, Normalised: map[string]string{"Path": "a nil Path is written as [] (the TS field is an array)"}},
		{Key: "pkg/harness/acp.OutputSchemaMapping", Type: reflect.TypeFor[OutputSchemaMapping](), Normalised: map[string]string{"Path": "a nil Path is written as [] (the TS field is an array)"}},
		{Key: "pkg/harness/acp.PermissionModeMapping", Type: reflect.TypeFor[PermissionModeMapping](), Fix: fixACP, Discriminators: acpDisc},
		{Key: "pkg/harness/acp.PermissionModeTarget", Type: reflect.TypeFor[PermissionModeTarget](), Fix: fixACP, Discriminators: acpDisc},
		{Key: "pkg/harness/acp.bridgeConfiguration", Type: reflect.TypeFor[bridgeConfiguration](), Normalised: map[string]string{"Agent": "a nil Args is written as [] (the TS field is an array)"}},
	})
}

const nilToolsNormalised = "a nil slice is written as [] (the TS field is an array); the decoder reads [] and a missing member alike"

var nilToolsNorm = map[string]string{"Tools": nilToolsNormalised, "BuiltinTools": nilToolsNormalised}

// acpDisc lists every value of a "type" member in this package's wire types
// (content blocks, permission targets, instruction mappings): each marker run
// sets all of them to one value, so every union variant is marked in some run.
var acpDisc = map[string][]string{"Type": {"text", "image", "session-mode", "session-config-option", "session-meta", "filesystem", "launch-env-json"}}

// fixACP repairs the filler's invalid unions and flags: content blocks carry the
// fields of their own type, permission targets and instruction mappings are
// valid, no mode is marked unset, the tools key is not omitted.
func fixACP(v any) {
	switch x := v.(type) {
	case *InstructionMapping:
		x.Type, x.FilePath, x.Variable = InstructionMappingSessionMeta, "", ""
	case *PermissionModeMapping:
		fixPMM(x)
	case *PermissionModeTarget:
		fixTarget(x, x.ModeID != "")
	case *ColdSessionState:
		fixPMM(x.PermissionModeMapping)
	case *TurnStartConfig:
		fixBlocks(x.Prompt)
		fixPMM(x.PermissionModeMapping)
	case *StartMessage:
		x.OmitTools = false
		fixBlocks(x.Prompt)
		fixPMM(x.PermissionModeMapping)
		fixPMM(x.TurnStartConfig.PermissionModeMapping)
		fixBlocks(x.TurnStartConfig.Prompt)
		if m := x.InstructionMapping; m != nil {
			m.Type, m.FilePath, m.Variable = InstructionMappingSessionMeta, "", ""
		}
	}
}

func fixBlocks(bs []ContentBlock) {
	for i := range bs {
		if i%2 == 0 {
			bs[i] = ContentBlock{Type: "image", Data: bs[i].Data, MimeType: bs[i].MimeType}
		} else {
			bs[i] = ContentBlock{Type: "text", Text: bs[i].Text}
		}
	}
}

func fixPMM(m *PermissionModeMapping) {
	if m == nil {
		return
	}
	m.UnsetAllowReads, m.UnsetAllowEdits, m.UnsetAllowAll = false, false, false
	for i, p := range []**PermissionModeTarget{&m.AllowReads, &m.AllowEdits, &m.AllowAll} {
		if *p == nil {
			*p = &PermissionModeTarget{}
		}
		fixTarget(*p, i == 0)
	}
}

// fixTarget makes a permission target carry only the members of its Type.
func fixTarget(t *PermissionModeTarget, mode bool) {
	if mode {
		*t = PermissionModeTarget{Type: PermissionTargetSessionMode, ModeID: "m"}
	} else {
		*t = PermissionModeTarget{Type: PermissionTargetSessionConfigOption, ConfigID: "c", Value: "v"}
	}
}
