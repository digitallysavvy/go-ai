package acp

import "testing"

func TestR114revguardCreateACPCopiesRemainingContainers(t *testing.T) {
	args := []string{"--a"}
	env := map[string]string{"K": "v"}
	im := &InstructionMapping{Type: InstructionMappingSessionMeta, Path: []string{"p"}}
	om := &OutputSchemaMapping{Path: []string{"o"}}
	fwd := []string{"F"}
	h, err := CreateACP(testSettings(func(s *Settings) {
		s.Args, s.Env, s.InstructionMapping, s.OutputSchemaMapping, s.ForwardEnv = args, env, im, om, fwd
	}))
	if err != nil {
		t.Fatal(err)
	}
	args[0], env["K"], im.Path[0], im.Type, om.Path[0], fwd[0] = "--x", "x", "q", InstructionMappingFilesystem, "z", "G"
	got := h.(*acpHarness).settings
	if got.Args[0] != "--a" || got.Env["K"] != "v" || got.InstructionMapping.Path[0] != "p" ||
		got.InstructionMapping.Type != InstructionMappingSessionMeta || got.OutputSchemaMapping.Path[0] != "o" || got.ForwardEnv[0] != "F" {
		t.Errorf("settings changed after create: %+v", got)
	}
}
