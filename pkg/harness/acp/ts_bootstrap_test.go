package acp

import (
	"context"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridges"
)

// Go idiom: the bridge assets are embedded (bridges.ACP) instead of read from
// disk, so the expectations name the embedded assets where TS mocks readFile.
var tsBootstrapLocked = Source{
	Type:              SourceNPMLocked,
	PackageJSON:       "{\"name\":\"locked-acp-agent\"}\n",
	PnpmLockYAML:      "lockfileVersion: '9.0'\n# locked\n",
	PnpmWorkspaceYAML: "allowBuilds:\n  '@example/acp-agent': true\n",
}

func tsBootstrapAssets(t *testing.T) map[string][]byte {
	t.Helper()
	files, err := bridges.Files(bridges.ACP)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// TS: packages/harness-acp/src/v1/acp-v1-bootstrap.test.ts :: createACPBootstrap > installs a locked source as the complete bridge installation
func TestTSBootstrapInstallsLockedSourceAsCompleteBridgeInstallation(t *testing.T) {
	assets := tsBootstrapAssets(t)
	b, err := buildBootstrap("example-acp", implementation{Source: tsBootstrapLocked, Executable: "acp-agent"})
	if err != nil {
		t.Fatal(err)
	}
	if b.BootstrapDir != ".harness-bootstrap/example-acp" {
		t.Fatalf("bootstrapDir = %q", b.BootstrapDir)
	}
	got := map[string]string{}
	for _, f := range b.Files {
		got[f.Path] = f.Content
	}
	want := map[string]string{
		".harness-bootstrap/example-acp/bridge.mjs":          string(assets["bridge.mjs"]),
		".harness-bootstrap/example-acp/host-tool-mcp.mjs":   string(assets["host-tool-mcp.mjs"]),
		".harness-bootstrap/example-acp/package.json":        tsBootstrapLocked.PackageJSON,
		".harness-bootstrap/example-acp/pnpm-lock.yaml":      tsBootstrapLocked.PnpmLockYAML,
		".harness-bootstrap/example-acp/pnpm-workspace.yaml": tsBootstrapLocked.PnpmWorkspaceYAML,
	}
	if !reflect.DeepEqual(got, want) || len(b.Files) != len(want) {
		t.Fatalf("files = %v", paths(b))
	}
	if !reflect.DeepEqual(b.Commands, []harness.BootstrapCommand{{Command: "pnpm install --frozen-lockfile --prod --store-dir .pnpm-store"}}) {
		t.Fatalf("commands = %+v", b.Commands)
	}
}

func paths(b *harness.Bootstrap) []string {
	var out []string
	for _, f := range b.Files {
		out = append(out, f.Path)
	}
	sort.Strings(out)
	return out
}

// TS: packages/harness-acp/src/v1/acp-v1-bootstrap.test.ts :: createACPBootstrap > installs the bridge manifest before running an install command
func TestTSBootstrapInstallsBridgeManifestBeforeInstallCommand(t *testing.T) {
	assets := tsBootstrapAssets(t)
	const command = "curl https://cursor.com/install -fsS | bash"
	b, err := buildBootstrap("cursor-acp", implementation{Source: Source{Type: SourceInstallCommand, Command: command}, Executable: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	wantPaths := []string{
		".harness-bootstrap/cursor-acp/bridge.mjs",
		".harness-bootstrap/cursor-acp/host-tool-mcp.mjs",
		".harness-bootstrap/cursor-acp/install.sh",
		".harness-bootstrap/cursor-acp/package.json",
		".harness-bootstrap/cursor-acp/pnpm-lock.yaml",
	}
	if got := paths(b); !reflect.DeepEqual(got, wantPaths) {
		t.Fatalf("files = %v", got)
	}
	content := map[string]string{}
	for _, f := range b.Files {
		content[f.Path] = f.Content
	}
	if content[wantPaths[3]] != string(assets["package.json"]) || content[wantPaths[4]] != string(assets["pnpm-lock.yaml"]) {
		t.Fatal("the bridge manifest and lockfile were not installed")
	}
	if !strings.Contains(content[wantPaths[2]], command) {
		t.Fatalf("install.sh = %s", content[wantPaths[2]])
	}
	want := []harness.BootstrapCommand{
		{Command: "pnpm install --frozen-lockfile --prod --store-dir .pnpm-store"},
		{Command: "bash install.sh"},
	}
	if !reflect.DeepEqual(b.Commands, want) {
		t.Fatalf("commands = %+v", b.Commands)
	}
}

// TS: packages/harness-acp/src/v1/acp-v1-bootstrap.test.ts :: createACPBootstrap > caches the bootstrap
func TestTSBootstrapCachesTheBootstrap(t *testing.T) {
	var c bootstrapCache
	impl := implementation{Source: tsBootstrapLocked, Executable: "acp-agent"}
	first, err := c.getBootstrap(context.Background(), "example-acp", impl)
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.getBootstrap(context.Background(), "example-acp", impl)
	if err != nil || first != second {
		t.Fatalf("second call returned a different value: %v", err)
	}
}
