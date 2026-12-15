package harnessutil

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// memSandbox mirrors the in-memory makeSandbox() helpers of the TS
// write-skills / write-instructions tests.
type memSandbox struct {
	mu          sync.Mutex
	files       map[string]string
	directories map[string]bool
	runs        []string
	writes      []providerutils.SandboxWriteTextFileOptions
}

var quoted = regexp.MustCompile(`'([^']*)'`)

func newMemSandbox() *memSandbox {
	return &memSandbox{files: map[string]string{}, directories: map[string]bool{}}
}

func quotedValues(cmd string) []string {
	var out []string
	for _, m := range quoted.FindAllStringSubmatch(cmd, -1) {
		out = append(out, m[1])
	}
	return out
}

var skillDirRE = regexp.MustCompile(`^(.+/skills/[^/]+)/`)

func (m *memSandbox) Description() string { return "mem" }
func (m *memSandbox) Run(_ context.Context, o providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runs = append(m.runs, o.Command)
	switch {
	case strings.HasPrefix(o.Command, "test ! -e "):
		target := quotedValues(o.Command)[0]
		exists := m.directories[target]
		for p := range m.files {
			if strings.HasPrefix(p, target+"/") {
				exists = true
			}
		}
		if exists {
			return providerutils.SandboxRunResult{ExitCode: 1}, nil
		}
	case strings.HasPrefix(o.Command, "mv -f "):
		v := quotedValues(o.Command)
		m.files[v[1]] = m.files[v[0]]
		delete(m.files, v[0])
	case strings.HasPrefix(o.Command, "rm -rf -- "), strings.HasPrefix(o.Command, "rm -f -- "):
		for _, target := range quotedValues(o.Command) {
			delete(m.directories, target)
			for p := range m.files {
				if p == target || strings.HasPrefix(p, target+"/") {
					delete(m.files, p)
				}
			}
		}
	}
	return providerutils.SandboxRunResult{}, nil
}
func (m *memSandbox) Spawn(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxProcess, error) {
	return nil, errors.New("unsupported")
}
func (m *memSandbox) ReadFile(context.Context, string) (io.ReadCloser, error) {
	return nil, errors.New("unsupported")
}
func (m *memSandbox) ReadBinaryFile(context.Context, string) ([]byte, error) {
	return nil, errors.New("unsupported")
}
func (m *memSandbox) ReadTextFile(_ context.Context, o providerutils.SandboxReadTextFileOptions) (*string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.files[o.Path]; ok {
		return &c, nil
	}
	return nil, nil
}
func (m *memSandbox) WriteFile(context.Context, string, io.Reader) error {
	return errors.New("unsupported")
}
func (m *memSandbox) WriteBinaryFile(context.Context, string, []byte) error {
	return errors.New("unsupported")
}
func (m *memSandbox) WriteTextFile(_ context.Context, o providerutils.SandboxWriteTextFileOptions) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.writes = append(m.writes, o)
	m.files[o.Path] = o.Content
	if sm := skillDirRE.FindStringSubmatch(o.Path); sm != nil {
		m.directories[sm[1]] = true
	}
	return nil
}

var demoSkill = harness.Skill{
	Name:        "demo",
	Description: "Demo skill.",
	Content:     "Use reference.md.",
	Files:       []harness.SkillFile{{Path: "reference.md", Content: "# Reference"}},
}

const manifestPath = "/home/user/.agents/skills/.ai-sdk-harness-skills.json"

func writeSkills(t *testing.T, sb *memSandbox, skills []harness.Skill, mutate ...func(*WriteSkillsOptions)) (*WriteSkillsResult, error) {
	t.Helper()
	opts := WriteSkillsOptions{Sandbox: sb, HomePath: "/home/user", SkillsDir: ".agents/skills", Skills: skills}
	for _, m := range mutate {
		m(&opts)
	}
	return WriteSkills(context.Background(), opts)
}

func TestWriteSkills(t *testing.T) {
	t.Run("writes skills and a completed ownership manifest", func(t *testing.T) {
		sb := newMemSandbox()
		res, err := writeSkills(t, sb, []harness.Skill{demoSkill})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(*res, WriteSkillsResult{Changed: true, Written: []string{"demo"}, Removed: []string{}, Unchanged: []string{}}) {
			t.Fatalf("%+v", res)
		}
		if sb.files["/home/user/.agents/skills/demo/SKILL.md"] != "---\nname: demo\ndescription: Demo skill.\n---\n\nUse reference.md." {
			t.Fatal(sb.files["/home/user/.agents/skills/demo/SKILL.md"])
		}
		if sb.files["/home/user/.agents/skills/demo/reference.md"] != "# Reference" {
			t.Fatal("reference.md")
		}
		// Hash from the TS inline snapshot.
		want := "{\n  \"version\": 1,\n  \"state\": \"complete\",\n  \"skills\": [\n    {\n      \"name\": \"demo\",\n      \"hash\": \"c14ffcc71e9d9c39fb21765d4ac61acd2fc428e973a224e6f20d76f23aa3954b\"\n    }\n  ]\n}\n"
		if sb.files[manifestPath] != want {
			t.Fatalf("manifest = %q", sb.files[manifestPath])
		}
	})

	t.Run("does not write or delete anything when all skill hashes match", func(t *testing.T) {
		sb := newMemSandbox()
		_, _ = writeSkills(t, sb, []harness.Skill{demoSkill})
		writes, runs := len(sb.writes), len(sb.runs)
		res, err := writeSkills(t, sb, []harness.Skill{demoSkill})
		if err != nil || !reflect.DeepEqual(*res, WriteSkillsResult{Changed: false, Written: []string{}, Removed: []string{}, Unchanged: []string{"demo"}}) {
			t.Fatalf("%+v %v", res, err)
		}
		if len(sb.writes) != writes || len(sb.runs) != runs {
			t.Fatal("no I/O expected")
		}
	})

	t.Run("replaces changed skills and removes only manifest-owned skills", func(t *testing.T) {
		sb := newMemSandbox()
		sb.directories["/home/user/.agents/skills/external"] = true
		sb.files["/home/user/.agents/skills/external/SKILL.md"] = "external"
		_, _ = writeSkills(t, sb, []harness.Skill{demoSkill, {Name: "old", Description: "Old.", Content: "Old."}})
		changed := demoSkill
		changed.Content = "Changed."
		res, err := writeSkills(t, sb, []harness.Skill{changed})
		if err != nil || !reflect.DeepEqual(*res, WriteSkillsResult{Changed: true, Written: []string{"demo"}, Removed: []string{"old"}, Unchanged: []string{}}) {
			t.Fatalf("%+v %v", res, err)
		}
		if !strings.Contains(sb.files["/home/user/.agents/skills/demo/SKILL.md"], "Changed.") {
			t.Fatal("demo not rewritten")
		}
		if _, ok := sb.files["/home/user/.agents/skills/old/SKILL.md"]; ok {
			t.Fatal("old not removed")
		}
		if sb.files["/home/user/.agents/skills/external/SKILL.md"] != "external" {
			t.Fatal("external skill must be preserved")
		}
	})

	t.Run("sorts result and manifest entries by skill name", func(t *testing.T) {
		sb := newMemSandbox()
		res, _ := writeSkills(t, sb, []harness.Skill{{Name: "zeta", Description: "Z.", Content: "Z."}, {Name: "alpha", Description: "A.", Content: "A."}})
		if !reflect.DeepEqual(res.Written, []string{"alpha", "zeta"}) {
			t.Fatal(res.Written)
		}
		var m skillsManifest
		_ = json.Unmarshal([]byte(sb.files[manifestPath]), &m)
		if m.Skills[0].Name != "alpha" || m.Skills[1].Name != "zeta" {
			t.Fatal(m.Skills)
		}
	})

	t.Run("rejects collisions with skill directories not owned by the manifest", func(t *testing.T) {
		sb := newMemSandbox()
		sb.directories["/home/user/.agents/skills/demo"] = true
		if _, err := writeSkills(t, sb, []harness.Skill{demoSkill}); err == nil || !strings.Contains(err.Error(), "already exists and is not owned") {
			t.Fatal(err)
		}
		if _, ok := sb.files[manifestPath]; ok {
			t.Fatal("manifest must not be written")
		}
	})

	t.Run("recovers a pending update by clearing every recorded directory", func(t *testing.T) {
		sb := newMemSandbox()
		sb.files[manifestPath] = `{"version":1,"state":"pending","skills":[{"name":"demo","hash":"` + strings.Repeat("a", 64) + `"},{"name":"old","hash":"` + strings.Repeat("b", 64) + `"}]}`
		sb.files["/home/user/.agents/skills/demo/partial.txt"] = "partial"
		sb.files["/home/user/.agents/skills/old/SKILL.md"] = "old"
		res, err := writeSkills(t, sb, []harness.Skill{demoSkill})
		if err != nil || !reflect.DeepEqual(*res, WriteSkillsResult{Changed: true, Written: []string{"demo"}, Removed: []string{"old"}, Unchanged: []string{}}) {
			t.Fatalf("%+v %v", res, err)
		}
		for path, want := range map[string]bool{
			"/home/user/.agents/skills/demo/partial.txt": false,
			"/home/user/.agents/skills/old/SKILL.md":     false,
			"/home/user/.agents/skills/demo/SKILL.md":    true,
		} {
			if _, ok := sb.files[path]; ok != want {
				t.Errorf("%s present=%v", path, ok)
			}
		}
	})

	t.Run("validates all skill paths before writing", func(t *testing.T) {
		sb := newMemSandbox()
		bad := demoSkill
		bad.Files = []harness.SkillFile{{Path: "../reference.md", Content: "# Reference"}}
		if _, err := writeSkills(t, sb, []harness.Skill{bad}); err == nil || !strings.Contains(err.Error(), "Invalid skill file path") {
			t.Fatal(err)
		}
		if len(sb.runs) != 0 || len(sb.writes) != 0 {
			t.Fatal("nothing may be written")
		}
	})

	t.Run("supports stricter skill-name patterns", func(t *testing.T) {
		_, err := writeSkills(t, newMemSandbox(), []harness.Skill{{Name: "Demo", Description: "Demo.", Content: "Demo."}}, func(o *WriteSkillsOptions) {
			o.SkillNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?$`)
			o.InvalidSkillNameMessage = func(name string) string {
				return "Invalid deepagents skill name '" + name + "': must be lowercase alphanumeric with hyphens, 1-64 chars."
			}
		})
		if err == nil || !strings.Contains(err.Error(), "Invalid deepagents skill name 'Demo'") {
			t.Fatal(err)
		}
	})

	t.Run("can strip leading slashes from attached file paths", func(t *testing.T) {
		sb := newMemSandbox()
		_, err := writeSkills(t, sb, []harness.Skill{{Name: "demo", Description: "Demo.", Content: "Demo.", Files: []harness.SkillFile{{Path: "/reference.md", Content: "# Reference"}}}}, func(o *WriteSkillsOptions) {
			o.FilePathMode = SkillFilePathStripLeadingSlashes
		})
		if err != nil || sb.files["/home/user/.agents/skills/demo/reference.md"] != "# Reference" {
			t.Fatal(err)
		}
	})

	t.Run("rejects non-absolute or empty homePath", func(t *testing.T) {
		_, err := writeSkills(t, newMemSandbox(), []harness.Skill{demoSkill}, func(o *WriteSkillsOptions) { o.HomePath = "relative/home" })
		if err == nil || err.Error() != `Invalid homePath "relative/home": expected an absolute POSIX path.` {
			t.Fatal(err)
		}
		_, err = writeSkills(t, newMemSandbox(), []harness.Skill{demoSkill}, func(o *WriteSkillsOptions) { o.HomePath = "   " })
		if err == nil || err.Error() != "Invalid homePath: expected a non-empty string." {
			t.Fatal(err)
		}
	})

	for _, dir := range []string{"/skills", `C:\skills`, `skills\sub`, "../skills", "foo/../../bar", "", "   ", ".", "./"} {
		_, err := writeSkills(t, newMemSandbox(), []harness.Skill{demoSkill}, func(o *WriteSkillsOptions) { o.SkillsDir = dir })
		if err == nil || !strings.Contains(err.Error(), "expected a relative POSIX path without traversal") {
			t.Errorf("skillsDir %q: %v", dir, err)
		}
	}
}

// skill hashes generated by ../testdata/gen_identity_fixtures.mjs running the
// TS algorithm (includes non-ASCII names and localeCompare ordering).
func TestSkillHashParityWithTS(t *testing.T) {
	data, err := os.ReadFile("../testdata/identity_fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Skills []struct {
			Skill harness.Skill `json:"skill"`
			Hash  string        `json:"hash"`
		} `json:"skills"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	permissive := regexp.MustCompile(`^.+$`)
	for _, tc := range f.Skills {
		p, err := projectSkill(tc.Skill, permissive, func(string) string { return "bad" }, SkillFilePathRelative, func(string, string) string { return "bad" }, false)
		if err != nil || p.hash != tc.Hash {
			t.Errorf("skill %s hash = %s, want TS %s (%v)", tc.Skill.Name, p.hash, tc.Hash, err)
		}
	}
}

func writeInstr(t *testing.T, sb *memSandbox, file, instructions string) *WriteInstructionsResult {
	t.Helper()
	res, err := WriteInstructions(context.Background(), WriteInstructionsOptions{Sandbox: sb, HomePath: "/home/user", InstructionsFile: file, Instructions: instructions})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func instrMetaJSON(t *testing.T, sb *memSandbox, path string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(sb.files[path]), &m); err != nil {
		t.Fatalf("metadata %q: %v", path, err)
	}
	return m
}

func TestWriteInstructions(t *testing.T) {
	const agents = "/home/user/AGENTS.md"
	const meta = "/home/user/.AGENTS.md.ai-sdk-harness-instructions.json"
	const metaCLAUDE = "/home/user/.CLAUDE.md.ai-sdk-harness-instructions.json"
	// Go has no undefined: an empty Instructions string is the TS `undefined`/'' clear request.
	has := func(sb *memSandbox, path string) bool { _, ok := sb.files[path]; return ok }

	// TS: packages/harness/src/utils/write-instructions.test.ts :: writeInstructions > writes instructions to a non-existent file and creates companion metadata
	t.Run("writes instructions to a non-existent file and creates companion metadata", func(t *testing.T) {
		sb := newMemSandbox()
		res := writeInstr(t, sb, "AGENTS.md", "Always run tests.")
		if *res != (WriteInstructionsResult{Changed: true, FilePath: agents}) {
			t.Fatalf("result = %+v", res)
		}
		if sb.files[agents] != "Always run tests.\n" {
			t.Fatalf("file = %q", sb.files[agents])
		}
		want := map[string]any{"version": float64(1), "originalContent": nil, "instructions": "Always run tests.", "appliedContent": "Always run tests.\n"}
		if got := instrMetaJSON(t, sb, meta); !reflect.DeepEqual(got, want) {
			t.Fatalf("metadata = %#v, want %#v", got, want)
		}
	})

	// TS: packages/harness/src/utils/write-instructions.test.ts :: writeInstructions > appends instructions to an existing file without overriding pre-existing content
	t.Run("appends instructions to an existing file without overriding pre-existing content", func(t *testing.T) {
		sb := newMemSandbox()
		sb.files[agents] = "# Project Guidelines\n\nBe thorough."
		res := writeInstr(t, sb, "AGENTS.md", "Always run tests.")
		if *res != (WriteInstructionsResult{Changed: true, FilePath: agents}) {
			t.Fatalf("result = %+v", res)
		}
		if sb.files[agents] != "# Project Guidelines\n\nBe thorough.\n\nAlways run tests.\n" {
			t.Fatalf("file = %q", sb.files[agents])
		}
		want := map[string]any{"version": float64(1), "originalContent": "# Project Guidelines\n\nBe thorough.", "instructions": "Always run tests.", "appliedContent": "# Project Guidelines\n\nBe thorough.\n\nAlways run tests.\n"}
		if got := instrMetaJSON(t, sb, meta); !reflect.DeepEqual(got, want) {
			t.Fatalf("metadata = %#v, want %#v", got, want)
		}
	})

	// TS: packages/harness/src/utils/write-instructions.test.ts :: writeInstructions > subsequent call with different instructions replaces previous instructions
	t.Run("subsequent call with different instructions replaces previous instructions", func(t *testing.T) {
		sb := newMemSandbox()
		sb.files[agents] = "# Project Guidelines\n\nBe thorough."
		writeInstr(t, sb, "AGENTS.md", "First instructions.")
		res := writeInstr(t, sb, "AGENTS.md", "Updated instructions.")
		if *res != (WriteInstructionsResult{Changed: true, FilePath: agents}) {
			t.Fatalf("result = %+v", res)
		}
		if sb.files[agents] != "# Project Guidelines\n\nBe thorough.\n\nUpdated instructions.\n" {
			t.Fatalf("file = %q", sb.files[agents])
		}
		want := map[string]any{"version": float64(1), "originalContent": "# Project Guidelines\n\nBe thorough.", "instructions": "Updated instructions.", "appliedContent": "# Project Guidelines\n\nBe thorough.\n\nUpdated instructions.\n"}
		if got := instrMetaJSON(t, sb, meta); !reflect.DeepEqual(got, want) {
			t.Fatalf("metadata = %#v, want %#v", got, want)
		}
	})

	// TS: packages/harness/src/utils/write-instructions.test.ts :: writeInstructions > idempotent call with same instructions returns changed: false with zero writes
	t.Run("idempotent call with same instructions returns changed: false with zero writes", func(t *testing.T) {
		sb := newMemSandbox()
		writeInstr(t, sb, "AGENTS.md", "Always run tests.")
		writes, runs := len(sb.writes), len(sb.runs)
		res := writeInstr(t, sb, "AGENTS.md", "Always run tests.")
		if *res != (WriteInstructionsResult{Changed: false, FilePath: agents}) {
			t.Fatalf("result = %+v", res)
		}
		if len(sb.writes) != writes || len(sb.runs) != runs {
			t.Fatalf("writes %d->%d runs %d->%d", writes, len(sb.writes), runs, len(sb.runs))
		}
	})

	// TS: packages/harness/src/utils/write-instructions.test.ts :: writeInstructions > clearing instructions restores pre-existing content and deletes companion metadata
	t.Run("clearing instructions restores pre-existing content and deletes companion metadata", func(t *testing.T) {
		sb := newMemSandbox()
		sb.files[agents] = "# Project Guidelines\n\nBe thorough.\n"
		writeInstr(t, sb, "AGENTS.md", "Always run tests.")
		res := writeInstr(t, sb, "AGENTS.md", "")
		if *res != (WriteInstructionsResult{Changed: true, FilePath: agents}) {
			t.Fatalf("result = %+v", res)
		}
		if sb.files[agents] != "# Project Guidelines\n\nBe thorough.\n" {
			t.Fatalf("file = %q", sb.files[agents])
		}
		if has(sb, meta) {
			t.Fatal("metadata must be removed")
		}
	})

	// TS: packages/harness/src/utils/write-instructions.test.ts :: writeInstructions > clearing instructions on a harness-created file removes the file and metadata
	t.Run("clearing instructions on a harness-created file removes the file and metadata", func(t *testing.T) {
		sb := newMemSandbox()
		writeInstr(t, sb, "AGENTS.md", "Temporary instructions.")
		if !has(sb, agents) {
			t.Fatal("file should exist before clearing")
		}
		res := writeInstr(t, sb, "AGENTS.md", "")
		if *res != (WriteInstructionsResult{Changed: true, FilePath: agents}) {
			t.Fatalf("result = %+v", res)
		}
		if has(sb, agents) || has(sb, meta) {
			t.Fatalf("file or metadata remains: %v %v", has(sb, agents), has(sb, meta))
		}
	})

	// TS: packages/harness/src/utils/write-instructions.test.ts :: writeInstructions > clearing instructions when no metadata exists is a no-op
	t.Run("clearing instructions when no metadata exists is a no-op", func(t *testing.T) {
		sb := newMemSandbox()
		sb.files[agents] = "# Unmanaged"
		res := writeInstr(t, sb, "AGENTS.md", "")
		if *res != (WriteInstructionsResult{Changed: false, FilePath: agents}) {
			t.Fatalf("result = %+v", res)
		}
		if sb.files[agents] != "# Unmanaged" {
			t.Fatalf("file = %q", sb.files[agents])
		}
	})

	// TS: packages/harness/src/utils/write-instructions.test.ts :: writeInstructions > preserves external edits made while instructions were active
	t.Run("preserves external edits made while instructions were active", func(t *testing.T) {
		sb := newMemSandbox()
		sb.files[agents] = "# Base\n"
		writeInstr(t, sb, "AGENTS.md", "First instructions.")
		sb.files[agents] = "# Base\n\n# User Section\n\nFirst instructions.\n"
		writeInstr(t, sb, "AGENTS.md", "Second instructions.")
		if sb.files[agents] != "# Base\n\n# User Section\n\nSecond instructions.\n" {
			t.Fatal(sb.files[agents])
		}
		writeInstr(t, sb, "AGENTS.md", "")
		if sb.files[agents] != "# Base\n\n# User Section\n" {
			t.Fatal(sb.files[agents])
		}
	})

	// TS: packages/harness/src/utils/write-instructions.test.ts :: writeInstructions > manages multiple target files in the same directory independently
	t.Run("manages multiple target files in the same directory independently", func(t *testing.T) {
		sb := newMemSandbox()
		writeInstr(t, sb, "AGENTS.md", "Codex instructions.")
		writeInstr(t, sb, "CLAUDE.md", "Claude instructions.")
		if sb.files[agents] != "Codex instructions.\n" || sb.files["/home/user/CLAUDE.md"] != "Claude instructions.\n" {
			t.Fatalf("files = %q %q", sb.files[agents], sb.files["/home/user/CLAUDE.md"])
		}
		if !has(sb, meta) || !has(sb, metaCLAUDE) {
			t.Fatal("both metadata files must exist")
		}
		writeInstr(t, sb, "CLAUDE.md", "")
		if has(sb, "/home/user/CLAUDE.md") || has(sb, metaCLAUDE) {
			t.Fatal("CLAUDE.md and its metadata must be removed")
		}
		if sb.files[agents] != "Codex instructions.\n" || !has(sb, meta) {
			t.Fatal("AGENTS.md and its metadata must remain")
		}
	})

	// TS: packages/harness/src/utils/write-instructions.test.ts :: writeInstructions > manages nested target paths cleanly
	t.Run("manages nested target paths cleanly", func(t *testing.T) {
		sb := newMemSandbox()
		res := writeInstr(t, sb, ".claude/CLAUDE.md", "Nested instructions.")
		if *res != (WriteInstructionsResult{Changed: true, FilePath: "/home/user/.claude/CLAUDE.md"}) {
			t.Fatalf("result = %+v", res)
		}
		if sb.files["/home/user/.claude/CLAUDE.md"] != "Nested instructions.\n" {
			t.Fatalf("file = %q", sb.files["/home/user/.claude/CLAUDE.md"])
		}
		if !has(sb, "/home/user/.claude/.CLAUDE.md.ai-sdk-harness-instructions.json") {
			t.Fatal("nested metadata missing")
		}
	})

	// TS: packages/harness/src/utils/write-instructions.test.ts :: writeInstructions > rejects invalid homePath
	t.Run("rejects invalid homePath", func(t *testing.T) {
		for home, want := range map[string]string{
			"relative/home": `Invalid homePath "relative/home": expected an absolute POSIX path.`,
			"   ":           "Invalid homePath: expected a non-empty string.",
		} {
			_, err := WriteInstructions(context.Background(), WriteInstructionsOptions{Sandbox: newMemSandbox(), HomePath: home, InstructionsFile: "AGENTS.md", Instructions: "Test"})
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("homePath %q: err = %v, want containing %q", home, err, want)
			}
		}
	})

	// TS: packages/harness/src/utils/write-instructions.test.ts :: writeInstructions > rejects invalid instructionsFile $instructionsFile ($reason)
	t.Run("rejects invalid instructionsFile", func(t *testing.T) {
		for _, file := range []string{"/AGENTS.md", `C:\AGENTS.md`, `sub\AGENTS.md`, "../AGENTS.md", "foo/../../bar.md", "", "   ", ".", "./", "sub/", "sub/.", "sub/.."} {
			_, err := WriteInstructions(context.Background(), WriteInstructionsOptions{Sandbox: newMemSandbox(), HomePath: "/home/user", InstructionsFile: file, Instructions: "Test"})
			if err == nil || !strings.Contains(err.Error(), "expected a relative POSIX path without traversal") {
				t.Errorf("%q: %v", file, err)
			}
		}
	})
}

func TestGetAIGatewayAuthFromEnv(t *testing.T) {
	// Go idiom: an unset apiKey (TS undefined) is the empty string.
	cases := []struct {
		name string
		env  map[string]string
		want AIGatewayAuth
	}{
		// TS: packages/harness/src/utils/ai-gateway-auth.test.ts :: getAiGatewayAuthFromEnv > prefers AI_GATEWAY_API_KEY over VERCEL_OIDC_TOKEN
		{"prefers AI_GATEWAY_API_KEY over VERCEL_OIDC_TOKEN", map[string]string{"AI_GATEWAY_API_KEY": "gateway-key", "VERCEL_OIDC_TOKEN": "oidc-token"}, AIGatewayAuth{"gateway-key", "https://ai-gateway.vercel.sh"}},
		// TS: packages/harness/src/utils/ai-gateway-auth.test.ts :: getAiGatewayAuthFromEnv > reads AI_GATEWAY_BASE_URL from env
		{"reads AI_GATEWAY_BASE_URL from env", map[string]string{"AI_GATEWAY_API_KEY": "gateway-key", "AI_GATEWAY_BASE_URL": "https://gateway.example.com"}, AIGatewayAuth{"gateway-key", "https://gateway.example.com"}},
		// TS: packages/harness/src/utils/ai-gateway-auth.test.ts :: getAiGatewayAuthFromEnv > falls back to VERCEL_OIDC_TOKEN
		{"falls back to VERCEL_OIDC_TOKEN", map[string]string{"VERCEL_OIDC_TOKEN": "oidc-token"}, AIGatewayAuth{"oidc-token", "https://ai-gateway.vercel.sh"}},
		// TS: packages/harness/src/utils/ai-gateway-auth.test.ts :: getAiGatewayAuthFromEnv > returns undefined apiKey when no gateway auth env is configured
		{"returns undefined apiKey when no gateway auth env is configured", map[string]string{}, AIGatewayAuth{"", "https://ai-gateway.vercel.sh"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := GetAIGatewayAuthFromEnv(tc.env); got != tc.want {
				t.Errorf("%v => %+v", tc.env, got)
			}
		})
	}
}

// TS: packages/harness/src/utils/native-subscription/should-resolve-native.test.ts :: shouldResolveNativeSubscription > returns $expected for auth $auth, env $env, and hasDirectCredential $hasDirectCredential
func TestShouldResolveNativeSubscription(t *testing.T) {
	cases := []struct {
		auth   string
		env    map[string]string
		direct bool
		want   bool
	}{
		{"", nil, false, true},
		{"auto", nil, false, true},
		{"auto", map[string]string{"AI_GATEWAY_API_KEY": "k"}, false, false},
		{"", map[string]string{"VERCEL_OIDC_TOKEN": "t"}, false, false},
		{"direct", map[string]string{"AI_GATEWAY_API_KEY": "k"}, false, true},
		{"ai-gateway", nil, false, false},
		{"direct", nil, true, false},
	}
	for _, tc := range cases {
		if got := ShouldResolveNativeSubscription(tc.auth, tc.env, tc.direct); got != tc.want {
			t.Errorf("%+v => %v", tc, got)
		}
	}
}

func TestAuthenticationEnvironment(t *testing.T) {
	isolated := harness.AuthEnvironment(map[string]string{"AI_GATEWAY_API_KEY": "k"})
	if !IsAuthenticationEnvironment(isolated) || IsAuthenticationEnvironment(harness.AuthMode("auto")) || IsAuthenticationEnvironment(harness.Authentication{}) {
		t.Fatal("IsAuthenticationEnvironment")
	}
	proc := map[string]string{"X": "1"}
	if AuthenticationEnvironment(isolated, proc)["AI_GATEWAY_API_KEY"] != "k" || AuthenticationEnvironment(harness.AuthMode("auto"), proc)["X"] != "1" {
		t.Fatal("isolated env must replace the process env")
	}
}

func TestHeadersAndClientApp(t *testing.T) {
	if ClientApp("claude-code", "1.2.3") != "ai-sdk-harness-claude-code/1.2.3" {
		t.Fatal(ClientApp("claude-code", "1.2.3"))
	}
	h, err := NormalizeHeaders(map[string]string{"X-Trace": "1"})
	if err != nil || h["x-trace"] != "1" {
		t.Fatal(h, err)
	}
	if _, err := NormalizeHeaders(map[string]string{"User-Agent": "x"}); err == nil || err.Error() != "HarnessAgent: `headers` must not include the managed header `user-agent`." {
		t.Fatal(err)
	}
	if h, _ := NormalizeHeaders(nil); h != nil {
		t.Fatal("empty headers normalize to nil")
	}
}

func TestShellQuoteAndOS(t *testing.T) {
	rows := []struct{ name, in, want string }{
		// TS: packages/harness/src/utils/shell-quote.test.ts :: shellQuote > wraps values in single quotes
		{"wraps values in single quotes", "hello", `'hello'`},
		// TS: packages/harness/src/utils/shell-quote.test.ts :: shellQuote > escapes embedded single quotes
		{"escapes embedded single quotes", "it's", `'it'\''s'`},
		// TS: packages/harness/src/utils/shell-quote.test.ts :: shellQuote > handles empty strings
		{"handles empty strings", "", `''`},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			if got := ShellQuote(r.in); got != r.want {
				t.Errorf("ShellQuote(%q) = %s", r.in, got)
			}
		})
	}
	t.Run("os predicates (Go-only)", func(t *testing.T) {
		if !IsMacOS("darwin") || !IsLinux("linux") || !IsWindows("win32") || !IsWindows("windows") || IsMacOS("linux") {
			t.Fatal("os predicates")
		}
	})
}

func TestCredentialForwarding(t *testing.T) {
	ctx := context.Background()

	// TS: packages/harness/src/utils/credential-forwarding.test.ts :: applyCredentialForwarding > preserves the environment when no callback is provided
	t.Run("applyCredentialForwarding preserves the environment when no callback is provided", func(t *testing.T) {
		env := map[string]string{"API_KEY": "real-secret", "BASE_URL": "https://api.example.com"}
		out, err := ApplyCredentialForwarding(ctx, CredentialForwardingOptions{Environment: env, CredentialEnvironmentVariables: []string{"API_KEY"}})
		if err != nil || !reflect.DeepEqual(out, env) {
			t.Fatal(out, err)
		}
		if !reflect.DeepEqual(env, map[string]string{"API_KEY": "real-secret", "BASE_URL": "https://api.example.com"}) {
			t.Fatalf("input environment was changed: %v", env)
		}
	})

	// TS: packages/harness/src/utils/credential-forwarding.test.ts :: applyCredentialForwarding > forwards each present credential separately
	t.Run("applyCredentialForwarding forwards each present credential separately", func(t *testing.T) {
		var calls []harness.CredentialForwardingOptions
		forward := func(_ context.Context, o harness.CredentialForwardingOptions) (string, error) {
			calls = append(calls, o)
			return "ephemeral-" + o.EnvironmentVariableName, nil
		}
		out, err := ApplyCredentialForwarding(ctx, CredentialForwardingOptions{
			Environment:                    map[string]string{"API_KEY": "real-secret", "SECOND_API_KEY": "SECOND_API_KEY", "BASE_URL": "https://api.example.com"},
			CredentialEnvironmentVariables: []string{"API_KEY", "SECOND_API_KEY", "API_KEY", "MISSING_API_KEY"},
			CredentialForwarding:           forward,
		})
		if err != nil || !reflect.DeepEqual(out, map[string]string{"API_KEY": "ephemeral-API_KEY", "SECOND_API_KEY": "ephemeral-SECOND_API_KEY", "BASE_URL": "https://api.example.com"}) {
			t.Fatal(out, err)
		}
		if len(calls) != 2 ||
			calls[0] != (harness.CredentialForwardingOptions{Credential: "real-secret", EnvironmentVariableName: "API_KEY"}) ||
			calls[1] != (harness.CredentialForwardingOptions{Credential: "SECOND_API_KEY", EnvironmentVariableName: "SECOND_API_KEY"}) {
			t.Fatal(calls)
		}
	})

	// TS: packages/harness/src/utils/credential-forwarding.test.ts :: applyCredentialForwarding > propagates callback errors without using the original credential
	t.Run("applyCredentialForwarding propagates callback errors without using the original credential", func(t *testing.T) {
		out, err := ApplyCredentialForwarding(ctx, CredentialForwardingOptions{
			Environment: map[string]string{"API_KEY": "real-secret"}, CredentialEnvironmentVariables: []string{"API_KEY"},
			CredentialForwarding: func(context.Context, harness.CredentialForwardingOptions) (string, error) {
				return "", errors.New("credential forwarding failed")
			},
		})
		if err == nil || err.Error() != "credential forwarding failed" {
			t.Fatal(err)
		}
		for _, v := range out {
			if v == "real-secret" {
				t.Fatalf("original credential returned with the error: %v", out)
			}
		}
	})

	// TS: packages/harness/src/utils/credential-forwarding.test.ts :: resolveSandboxCredentialEnvironment > forwards generated placeholders and returns the exact results
	t.Run("resolveSandboxCredentialEnvironment forwards generated placeholders and returns the exact results", func(t *testing.T) {
		var calls []harness.CredentialForwardingOptions
		sandboxEnv, err := ResolveSandboxCredentialEnvironment(ctx, CredentialForwardingOptions{
			Environment:                    map[string]string{"API_KEY": "real-secret", "SECOND_API_KEY": "second-real-secret", "BASE_URL": "https://api.example.com"},
			CredentialEnvironmentVariables: []string{"API_KEY", "SECOND_API_KEY"},
			CredentialForwarding: func(_ context.Context, o harness.CredentialForwardingOptions) (string, error) {
				calls = append(calls, o)
				return "wrapped-" + o.Credential, nil
			},
		})
		if err != nil || len(calls) != 2 {
			t.Fatal(err, calls)
		}
		for _, c := range calls {
			if !IsSandboxCredentialPlaceholder(c.Credential) {
				t.Fatal(c.Credential)
			}
		}
		if !strings.HasPrefix(sandboxEnv["API_KEY"], "wrapped-aisdkhc_") || !strings.HasPrefix(sandboxEnv["SECOND_API_KEY"], "wrapped-aisdkhc_") {
			t.Fatal(sandboxEnv)
		}
	})

	// TS: packages/harness/src/utils/credential-forwarding.test.ts :: resolveSandboxCredentialEnvironment > does not add absent credential variables
	t.Run("resolveSandboxCredentialEnvironment does not add absent credential variables", func(t *testing.T) {
		empty, err := ResolveSandboxCredentialEnvironment(ctx, CredentialForwardingOptions{Environment: map[string]string{"BASE_URL": "https://api.example.com"}, CredentialEnvironmentVariables: []string{"API_KEY"}})
		if err != nil || len(empty) != 0 {
			t.Fatal(empty, err)
		}
	})
}

// TS "resolveSandboxCredentialEnvironment" describe block (credential-forwarding.test.ts).
func TestResolveSandboxCredentialEnvironment(t *testing.T) {
	ctx := context.Background()

	t.Run("reuses only current credentials and creates placeholders for new names", func(t *testing.T) {
		previous := map[string]string{"API_KEY": "saved-placeholder", "REMOVED_API_KEY": "removed-placeholder"}
		var calls []harness.CredentialForwardingOptions
		result, err := ResolveSandboxCredentialEnvironment(ctx, CredentialForwardingOptions{
			Environment: map[string]string{
				"API_KEY": "rotated-secret", "NEW_API_KEY": "new-secret", "BASE_URL": "https://api.example.com",
			},
			CredentialEnvironmentVariables:       []string{"API_KEY", "NEW_API_KEY", "NEW_API_KEY", "REMOVED_API_KEY"},
			PreviousSandboxCredentialEnvironment: previous,
			CredentialForwarding: func(_ context.Context, o harness.CredentialForwardingOptions) (string, error) {
				calls = append(calls, o)
				return "wrapped-" + o.Credential, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if result["API_KEY"] != "saved-placeholder" {
			t.Errorf("API_KEY = %q, want reused saved-placeholder", result["API_KEY"])
		}
		if !strings.HasPrefix(result["NEW_API_KEY"], "wrapped-aisdkhc_") {
			t.Errorf("NEW_API_KEY = %q, want fresh wrapped placeholder", result["NEW_API_KEY"])
		}
		if _, ok := result["REMOVED_API_KEY"]; ok {
			t.Errorf("REMOVED_API_KEY should be absent (not in Environment): %v", result)
		}
		if len(calls) != 1 || calls[0].EnvironmentVariableName != "NEW_API_KEY" {
			t.Fatalf("CredentialForwarding calls = %+v, want exactly one for NEW_API_KEY", calls)
		}
		if !reflect.DeepEqual(previous, map[string]string{"API_KEY": "saved-placeholder", "REMOVED_API_KEY": "removed-placeholder"}) {
			t.Errorf("previous map mutated: %v", previous)
		}
	})

	t.Run("keeps saved credentials with custom formats without forwarding them again", func(t *testing.T) {
		called := false
		result, err := ResolveSandboxCredentialEnvironment(ctx, CredentialForwardingOptions{
			Environment:                          map[string]string{"GITHUB_TOKEN": "rotated-secret"},
			CredentialEnvironmentVariables:       []string{"GITHUB_TOKEN"},
			PreviousSandboxCredentialEnvironment: map[string]string{"GITHUB_TOKEN": "gho_saved-placeholder"},
			CredentialForwarding: func(context.Context, harness.CredentialForwardingOptions) (string, error) {
				called = true
				return "another-placeholder", nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if result["GITHUB_TOKEN"] != "gho_saved-placeholder" {
			t.Errorf("GITHUB_TOKEN = %q, want reused gho_saved-placeholder", result["GITHUB_TOKEN"])
		}
		if called {
			t.Error("CredentialForwarding should not have been called")
		}
	})

	t.Run("generates placeholders when older lifecycle state has no saved map", func(t *testing.T) {
		result, err := ResolveSandboxCredentialEnvironment(ctx, CredentialForwardingOptions{
			Environment:                    map[string]string{"API_KEY": "host-secret"},
			CredentialEnvironmentVariables: []string{"API_KEY"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if !IsSandboxCredentialPlaceholder(result["API_KEY"]) {
			t.Errorf("API_KEY = %q, want a generated placeholder", result["API_KEY"])
		}
		if strings.Contains(result["API_KEY"], "host-secret") {
			t.Errorf("result leaks the real secret: %v", result)
		}
	})

	t.Run("propagates forwarding failures before returning a partial environment", func(t *testing.T) {
		_, err := ResolveSandboxCredentialEnvironment(ctx, CredentialForwardingOptions{
			Environment:                    map[string]string{"API_KEY": "host-secret"},
			CredentialEnvironmentVariables: []string{"API_KEY"},
			CredentialForwarding: func(context.Context, harness.CredentialForwardingOptions) (string, error) {
				return "", errors.New("forwarding failed")
			},
		})
		if err == nil || err.Error() != "forwarding failed" {
			t.Fatalf("err = %v, want forwarding failed", err)
		}
	})
}

func TestCredentialBrokering(t *testing.T) {
	// captureWarn runs fn with Warn replaced (TS: vi.spyOn(console, 'warn')) and
	// returns the warnings it received and fn's result.
	captureWarn := func(fn func() bool) (bool, []string) {
		var warnings []string
		orig := Warn
		Warn = func(m string) { warnings = append(warnings, m) }
		defer func() { Warn = orig }()
		return fn(), warnings
	}
	names := []string{"API_KEY", "SECOND_API_KEY"}
	env := map[string]string{"API_KEY": "real-secret", "SECOND_API_KEY": "second-real-secret"}

	// TS: packages/harness/src/utils/sandbox-credential-brokering.test.ts :: warnCredentialBrokeringUnavailable > does not warn when credential forwarding replaces all credentials
	t.Run("warnCredentialBrokeringUnavailable does not warn when credential forwarding replaces all credentials", func(t *testing.T) {
		got, warnings := captureWarn(func() bool {
			return WarnCredentialBrokeringUnavailable(WarnCredentialBrokeringUnavailableOptions{Environment: env, ForwardedEnvironment: map[string]string{"API_KEY": "caller-managed-credential", "SECOND_API_KEY": "second-caller-managed-credential"}, CredentialEnvironmentVariables: names})
		})
		if got || len(warnings) != 0 {
			t.Fatalf("returned %v, warnings %v; want no warning", got, warnings)
		}
	})
	// TS: packages/harness/src/utils/sandbox-credential-brokering.test.ts :: warnCredentialBrokeringUnavailable > warns when credential forwarding preserves a credential
	t.Run("warnCredentialBrokeringUnavailable warns when credential forwarding preserves a credential", func(t *testing.T) {
		got, warnings := captureWarn(func() bool {
			return WarnCredentialBrokeringUnavailable(WarnCredentialBrokeringUnavailableOptions{Environment: env, ForwardedEnvironment: map[string]string{"API_KEY": "caller-managed-credential", "SECOND_API_KEY": "second-real-secret"}, CredentialEnvironmentVariables: names})
		})
		if !got || !reflect.DeepEqual(warnings, []string{CredentialBrokeringUnavailableWarning}) {
			t.Fatalf("returned %v, warnings %v; want exactly one brokering warning", got, warnings)
		}
	})
	// TS: packages/harness/src/utils/sandbox-credential-brokering.test.ts :: warnCredentialBrokeringUnavailable > warns when a forwarded credential contains an original credential
	t.Run("warnCredentialBrokeringUnavailable warns when a forwarded credential contains an original credential", func(t *testing.T) {
		got, warnings := captureWarn(func() bool {
			return WarnCredentialBrokeringUnavailable(WarnCredentialBrokeringUnavailableOptions{Environment: map[string]string{"API_KEY": "real-secret"}, ForwardedEnvironment: map[string]string{"API_KEY": "wrapped-real-secret"}, CredentialEnvironmentVariables: []string{"API_KEY"}})
		})
		if !got || !reflect.DeepEqual(warnings, []string{CredentialBrokeringUnavailableWarning}) {
			t.Fatalf("returned %v, warnings %v; want exactly one brokering warning", got, warnings)
		}
	})
	// TS: packages/harness/src/utils/sandbox-credential-brokering.test.ts :: warnCredentialBrokeringUnavailable > does not warn when no original credentials are present
	t.Run("warnCredentialBrokeringUnavailable does not warn when no original credentials are present", func(t *testing.T) {
		got, warnings := captureWarn(func() bool {
			return WarnCredentialBrokeringUnavailable(WarnCredentialBrokeringUnavailableOptions{Environment: map[string]string{}, ForwardedEnvironment: map[string]string{}, CredentialEnvironmentVariables: []string{"API_KEY"}})
		})
		if got || len(warnings) != 0 {
			t.Fatalf("returned %v, warnings %v; want no warning", got, warnings)
		}
	})

	// TS: packages/harness/src/utils/sandbox-credential-brokering.test.ts :: maskSandboxCredentials > replaces credential values with same-name placeholders
	t.Run("maskSandboxCredentials replaces credential values with same-name placeholders", func(t *testing.T) {
		env2 := map[string]string{"API_KEY": "real-secret", "SECOND_API_KEY": "second-secret", "BASE_URL": "https://api.example.com/v1"}
		masked := MaskSandboxCredentials(env2, names)
		if !reflect.DeepEqual(masked, map[string]string{"API_KEY": "API_KEY", "SECOND_API_KEY": "SECOND_API_KEY", "BASE_URL": "https://api.example.com/v1"}) {
			t.Fatal(masked)
		}
		if !reflect.DeepEqual(env2, map[string]string{"API_KEY": "real-secret", "SECOND_API_KEY": "second-secret", "BASE_URL": "https://api.example.com/v1"}) {
			t.Fatalf("input environment was changed: %v", env2)
		}
	})
	// TS: packages/harness/src/utils/sandbox-credential-brokering.test.ts :: maskSandboxCredentials > does not add an absent credential variable
	t.Run("maskSandboxCredentials does not add an absent credential variable", func(t *testing.T) {
		if m := MaskSandboxCredentials(map[string]string{"OTHER": "value"}, []string{"API_KEY"}); !reflect.DeepEqual(m, map[string]string{"OTHER": "value"}) {
			t.Fatal(m)
		}
	})

	// TS: packages/harness/src/utils/sandbox-credential-brokering.test.ts :: sandbox credential placeholders > generates recognizable random values
	t.Run("sandbox credential placeholders generates recognizable random values", func(t *testing.T) {
		re := regexp.MustCompile(`^aisdkhc_[A-Za-z0-9_-]{43}$`)
		first, second := GenerateSandboxCredentialPlaceholder(), GenerateSandboxCredentialPlaceholder()
		if !re.MatchString(first) || !re.MatchString(second) || second == first || !IsSandboxCredentialPlaceholder(first) {
			t.Fatal(first, second)
		}
	})
	// TS: packages/harness/src/utils/sandbox-credential-brokering.test.ts :: sandbox credential placeholders > rejects values outside the complete placeholder format
	t.Run("sandbox credential placeholders rejects values outside the complete placeholder format", func(t *testing.T) {
		for _, v := range []string{"real-secret", "aisdkhc_", "prefix-" + GenerateSandboxCredentialPlaceholder()} {
			if IsSandboxCredentialPlaceholder(v) {
				t.Fatal(v)
			}
		}
	})
}

func TestCreateCredentialRequestTransformation(t *testing.T) {
	mk := func(t *testing.T, u string, match, transform map[string]string) string {
		rt, err := CreateCredentialRequestTransformation(CreateCredentialRequestTransformationOptions{MatchURL: u, MatchHeaders: match, TransformHeaders: transform})
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(rt)
		return string(b)
	}
	auth := map[string]string{"Authorization": "Bearer sandbox-secret"}
	real := map[string]string{"Authorization": "Bearer real-secret"}
	want := `{"match":{"host":"api.example.com","path":{"startsWith":"/v1"},"headers":[{"key":{"exact":"Authorization"},"value":{"exact":"Bearer sandbox-secret"}}]},"transform":{"headers":{"Authorization":"Bearer real-secret"}}}`
	rows := []struct {
		name             string
		url              string
		match, transform map[string]string
		want             string
	}{
		// TS: packages/harness/src/utils/sandbox-credential-brokering.test.ts :: createCredentialRequestTransformation > maps an HTTPS base URL to a request transformation
		{"maps an HTTPS base URL to a request transformation", "https://api.example.com/v1", auth, real, want},
		// TS: packages/harness/src/utils/sandbox-credential-brokering.test.ts :: createCredentialRequestTransformation > omits a root path matcher
		{"omits a root path matcher", "https://api.example.com/", map[string]string{"x-api-key": "sandbox-secret"}, map[string]string{"x-api-key": "real-secret"},
			`{"match":{"host":"api.example.com","headers":[{"key":{"exact":"x-api-key"},"value":{"exact":"sandbox-secret"}}]},"transform":{"headers":{"x-api-key":"real-secret"}}}`},
		// TS: packages/harness/src/utils/sandbox-credential-brokering.test.ts :: createCredentialRequestTransformation > preserves the protocol-independent host and path match
		{"preserves the protocol-independent host and path match", "http://api.example.com/v1", auth, real, want},
		// TS: packages/harness/src/utils/sandbox-credential-brokering.test.ts :: createCredentialRequestTransformation > does not include the base URL port in the domain matcher
		{"does not include the base URL port in the domain matcher", "https://api.example.com:8443/v1", auth, real, want},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			if got := mk(t, r.url, r.match, r.transform); got != r.want {
				t.Fatalf("%s => %s", r.url, got)
			}
		})
	}
	t.Run("invalid URL errors (Go-only)", func(t *testing.T) {
		if _, err := CreateCredentialRequestTransformation(CreateCredentialRequestTransformationOptions{MatchURL: "not a url"}); err == nil {
			t.Fatal("invalid URL must error")
		}
	})
}

func TestOAuth(t *testing.T) {
	var gotBody, gotType, gotClient, gotMethod string
	respond := func(t *testing.T, status int, body string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			gotBody, gotType, gotClient, gotMethod = string(b), r.Header.Get("content-type"), r.Header.Get("x-client"), r.Method
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	ctx := context.Background()

	// TS: packages/harness/src/utils/oauth-access-token.test.ts :: isAccessTokenExpiringSoon > uses an inclusive five minute refresh window
	t.Run("isAccessTokenExpiringSoon uses an inclusive five minute refresh window", func(t *testing.T) {
		if !IsAccessTokenExpiringSoon(400_000, 100_000, 0) {
			t.Fatal("expiresAt 400000, now 100000: want true")
		}
		if IsAccessTokenExpiringSoon(400_001, 100_000, 0) {
			t.Fatal("expiresAt 400001, now 100000: want false")
		}
	})
	// TS: packages/harness/src/utils/oauth-access-token.test.ts :: isAccessTokenExpiringSoon > supports a custom refresh window
	t.Run("isAccessTokenExpiringSoon supports a custom refresh window", func(t *testing.T) {
		if !IsAccessTokenExpiringSoon(102_000, 100_000, 2_000) {
			t.Fatal("custom 2000 ms window: want true")
		}
	})
	// TS: packages/harness/src/utils/oauth-access-token.test.ts :: refreshOAuthAccessToken > sends a form refresh grant and preserves an omitted refresh token
	t.Run("refreshOAuthAccessToken sends a form refresh grant and preserves an omitted refresh token", func(t *testing.T) {
		srv := respond(t, 200, `{"access_token":"access","expires_in":60}`)
		res, err := RefreshOAuthAccessToken(ctx, RefreshOAuthAccessTokenOptions{TokenURL: srv.URL, ClientID: "client", RefreshToken: "refresh", Now: func() time.Time { return time.UnixMilli(1_000) }})
		if err != nil || *res != (RefreshOAuthAccessTokenResult{AccessToken: "access", ExpiresAt: 61_000}) {
			t.Fatal(res, err)
		}
		if gotMethod != http.MethodPost || gotBody != "grant_type=refresh_token&client_id=client&refresh_token=refresh" || gotType != "application/x-www-form-urlencoded" {
			t.Fatal(gotMethod, gotBody, gotType)
		}
	})
	// TS: packages/harness/src/utils/oauth-access-token.test.ts :: refreshOAuthAccessToken > sends JSON and returns a rotated refresh token
	t.Run("refreshOAuthAccessToken sends JSON and returns a rotated refresh token", func(t *testing.T) {
		srv := respond(t, 200, `{"access_token":"access","refresh_token":"rotated","expires_in":60}`)
		res, err := RefreshOAuthAccessToken(ctx, RefreshOAuthAccessTokenOptions{TokenURL: srv.URL, ClientID: "client", RefreshToken: "refresh", RequestFormat: "json", Headers: map[string]string{"x-client": "test"}})
		if err != nil || res.AccessToken != "access" || res.RefreshToken != "rotated" || gotType != "application/json" || gotClient != "test" ||
			gotBody != `{"grant_type":"refresh_token","client_id":"client","refresh_token":"refresh"}` {
			t.Fatal(res, err, gotBody)
		}
	})
	// TS: packages/harness/src/utils/oauth-access-token.test.ts :: refreshOAuthAccessToken > derives expiry from a JWT exp claim
	t.Run("refreshOAuthAccessToken derives expiry from a JWT exp claim", func(t *testing.T) {
		payload := base64.RawURLEncoding.EncodeToString([]byte(`{"exp":1234}`))
		token := "header." + payload + ".signature"
		srv := respond(t, 200, `{"access_token":"`+token+`"}`)
		res, err := RefreshOAuthAccessToken(ctx, RefreshOAuthAccessTokenOptions{TokenURL: srv.URL, ClientID: "client", RefreshToken: "refresh"})
		if err != nil || res.AccessToken != token || res.ExpiresAt != 1_234_000 {
			t.Fatal(res, err)
		}
	})
	// TS: packages/harness/src/utils/oauth-access-token.test.ts :: refreshOAuthAccessToken > rejects unsuccessful and malformed responses without exposing tokens
	t.Run("refreshOAuthAccessToken rejects unsuccessful and malformed responses without exposing tokens", func(t *testing.T) {
		srv := respond(t, 401, "sensitive response")
		_, err := RefreshOAuthAccessToken(ctx, RefreshOAuthAccessTokenOptions{TokenURL: srv.URL, ClientID: "client", RefreshToken: "sensitive-refresh-token"})
		if err == nil || !strings.Contains(err.Error(), "OAuth access token refresh failed with status 401.") || strings.Contains(err.Error(), "sensitive") {
			t.Fatal(err)
		}
		srv = respond(t, 200, `{"access_token":"not-a-jwt"}`)
		_, err = RefreshOAuthAccessToken(ctx, RefreshOAuthAccessTokenOptions{TokenURL: srv.URL, ClientID: "client", RefreshToken: "refresh"})
		if err == nil || !strings.Contains(err.Error(), "OAuth access token refresh response does not include a usable expiry.") {
			t.Fatal(err)
		}
	})
	t.Run("an empty refresh_token in the response is invalid (Go-only)", func(t *testing.T) {
		srv := respond(t, 200, `{"access_token":"a","expires_in":1,"refresh_token":""}`)
		_, err := RefreshOAuthAccessToken(ctx, RefreshOAuthAccessTokenOptions{TokenURL: srv.URL, ClientID: "c", RefreshToken: "r"})
		if err == nil || !strings.Contains(err.Error(), "invalid refresh_token") {
			t.Fatal(err)
		}
	})
}

func TestR25NormalizeHeadersDeterministicForbidden(t *testing.T) {
	for i := 0; i < 50; i++ {
		_, err := NormalizeHeaders(map[string]string{"X-Client-App": "a", "Authorization": "b", "User-Agent": "c", "x-api-key": "d"})
		if err == nil || !strings.Contains(err.Error(), "`authorization`") {
			t.Fatalf("err = %v", err)
		}
	}
}

func TestReadBoundedResponseCapsAt1MiB(t *testing.T) {
	got, err := ReadBoundedResponse(strings.NewReader(strings.Repeat("a", 3<<20)))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1<<20 {
		t.Fatalf("read %d bytes, want %d", len(got), 1<<20)
	}
}

// TS: packages/harness/src/utils/sandbox-credential-brokering.test.ts :: createCredentialRequestTransformation > matches explicit sandbox headers exactly
func TestCreateCredentialRequestTransformationMatchesExplicitSandboxHeadersExactly(t *testing.T) {
	rt, err := CreateCredentialRequestTransformation(CreateCredentialRequestTransformationOptions{
		MatchURL:         "https://api.example.com/v1",
		MatchHeaders:     map[string]string{"Authorization": "Bearer aisdkhc_placeholder"},
		TransformHeaders: map[string]string{"Authorization": "Bearer real-secret"},
	})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(rt)
	want := `{"match":{"host":"api.example.com","path":{"startsWith":"/v1"},"headers":[{"key":{"exact":"Authorization"},"value":{"exact":"Bearer aisdkhc_placeholder"}}]},"transform":{"headers":{"Authorization":"Bearer real-secret"}}}`
	if string(b) != want {
		t.Fatalf("got %s\nwant %s", b, want)
	}
}
