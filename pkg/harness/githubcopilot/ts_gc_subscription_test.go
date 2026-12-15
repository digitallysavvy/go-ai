package githubcopilot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil/subscription"
)

func gcSamePtr(a, b map[string]string) bool {
	return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
}

type gcReadCalls struct {
	mu    sync.Mutex
	calls int
}

func (c *gcReadCalls) read(context.Context, ReadSubscriptionOptions) (*Subscription, error) {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()
	return nil, nil
}

func TestTSGCResolveSubscriptionEnvironment(t *testing.T) {
	// Go idiom: TS `toBe(auth)` is object identity; here the same map (pointer) must come back.
	// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: resolveGitHubCopilotSubscriptionEnvironment > uses an explicit authentication environment without native discovery
	t.Run("uses an explicit authentication environment without native discovery", func(t *testing.T) {
		auth := map[string]string{"COPILOT_GITHUB_TOKEN": "explicit-token"}
		read := &gcReadCalls{}
		got, err := ResolveSubscriptionEnvironment(context.Background(), ResolveSubscriptionEnvironmentOptions{
			Auth: harness.AuthEnvironment(auth), Env: map[string]string{"COPILOT_GITHUB_TOKEN": "process-token"}, ReadSubscription: read.read,
		})
		if err != nil || !gcSamePtr(got, auth) || read.calls != 0 {
			t.Fatalf("got %v (same map %v), err %v, reads %d", got, gcSamePtr(got, auth), err, read.calls)
		}
	})
	// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: resolveGitHubCopilotSubscriptionEnvironment > does not inspect native credentials for explicit Gateway auth
	t.Run("does not inspect native credentials for explicit Gateway auth", func(t *testing.T) {
		env := map[string]string{"AI_GATEWAY_API_KEY": "gateway-token"}
		read := &gcReadCalls{}
		got, err := ResolveSubscriptionEnvironment(context.Background(), ResolveSubscriptionEnvironmentOptions{Auth: harness.AuthMode("ai-gateway"), Env: env, ReadSubscription: read.read})
		if err != nil || !gcSamePtr(got, env) || read.calls != 0 {
			t.Fatalf("got %v, err %v, reads %d", got, err, read.calls)
		}
	})
	// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: resolveGitHubCopilotSubscriptionEnvironment > does not inspect native credentials when auto selects Gateway auth
	t.Run("does not inspect native credentials when auto selects Gateway auth", func(t *testing.T) {
		env := map[string]string{"AI_GATEWAY_API_KEY": "gateway-token"}
		read := &gcReadCalls{}
		got, err := ResolveSubscriptionEnvironment(context.Background(), ResolveSubscriptionEnvironmentOptions{Auth: harness.AuthMode("auto"), Env: env, ReadSubscription: read.read})
		if err != nil || !gcSamePtr(got, env) || read.calls != 0 {
			t.Fatalf("got %v, err %v, reads %d", got, err, read.calls)
		}
	})
	// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: resolveGitHubCopilotSubscriptionEnvironment > prefers %s over native credentials
	t.Run("prefers each direct credential variable over native credentials", func(t *testing.T) {
		for _, name := range []string{"COPILOT_GITHUB_TOKEN", "GH_TOKEN", "GITHUB_TOKEN"} {
			env := map[string]string{name: "environment-token"}
			read := &gcReadCalls{}
			got, err := ResolveSubscriptionEnvironment(context.Background(), ResolveSubscriptionEnvironmentOptions{Auth: harness.AuthMode("direct"), Env: env, ReadSubscription: read.read})
			if err != nil || !gcSamePtr(got, env) || read.calls != 0 {
				t.Fatalf("%s: got %v, err %v, reads %d", name, got, err, read.calls)
			}
		}
	})
	// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: resolveGitHubCopilotSubscriptionEnvironment > discovers native credentials for direct auth even with Gateway credentials
	t.Run("discovers native credentials for direct auth even with Gateway credentials", func(t *testing.T) {
		got, err := ResolveSubscriptionEnvironment(context.Background(), ResolveSubscriptionEnvironmentOptions{
			Auth: harness.AuthMode("direct"), Env: map[string]string{"AI_GATEWAY_API_KEY": "gateway-token"},
			ReadSubscription: func(context.Context, ReadSubscriptionOptions) (*Subscription, error) {
				return &Subscription{Token: "subscription-token", Host: "https://enterprise.example"}, nil
			},
		})
		want := map[string]string{"AI_GATEWAY_API_KEY": "gateway-token", "COPILOT_GITHUB_TOKEN": "subscription-token", "COPILOT_GH_HOST": "enterprise.example"}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, err %v, want %v", got, err, want)
		}
	})
	// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: resolveGitHubCopilotSubscriptionEnvironment > keeps the original environment when discovery finds no token
	t.Run("keeps the original environment when discovery finds no token", func(t *testing.T) {
		env := map[string]string{"PATH": "/usr/bin"}
		got, err := ResolveSubscriptionEnvironment(context.Background(), ResolveSubscriptionEnvironmentOptions{
			Auth: harness.AuthMode("direct"), Env: env, ReadSubscription: noSubscription,
		})
		if err != nil || !gcSamePtr(got, env) {
			t.Fatalf("got %v, err %v", got, err)
		}
	})
}

// gcExec replaces the OS credential-store process runner with a recorder that
// answers with out (a fake: nothing is executed).
type gcExec struct {
	mu    sync.Mutex
	calls []gcExecCall
	out   string
}

type gcExecCall struct {
	name string
	args []string
	env  []string
}

func gcFakeExec(t *testing.T, out string) *gcExec {
	t.Helper()
	f := &gcExec{out: out}
	old := subscription.ExecFile
	subscription.ExecFile = func(_ context.Context, name string, args []string, env []string) (string, error) {
		f.mu.Lock()
		f.calls = append(f.calls, gcExecCall{name, args, env})
		f.mu.Unlock()
		return f.out, nil
	}
	t.Cleanup(func() { subscription.ExecFile = old })
	return f
}

func gcFindNone(context.Context, map[string]string, string) (string, error) { return "", nil }

func gcHome(t *testing.T, config string) string { return writeConfig(t, config) }

func TestTSGCReadSubscription(t *testing.T) {
	// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: readGitHubCopilotSubscription > reads the last logged-in account from the macOS Keychain
	t.Run("reads the last logged-in account from the macOS Keychain", func(t *testing.T) {
		dir := gcHome(t, `
        // This file is managed by Copilot CLI.
        {
          "last_logged_in_user": {
            "host": "https://enterprise.example/",
            "login": "last-user",
          },
          "logged_in_users": [
            { "host": "https://github.com", "login": "first-user" }
          ],
          "copilotTokens": {
            "https://enterprise.example:last-user": "plaintext-token"
          },
        }
      `)
		exec := gcFakeExec(t, "secure-token\n")
		sub, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{Env: map[string]string{"COPILOT_HOME": dir}, GOOS: "darwin", FindGitHubCliExecutable: gcFindNone})
		if err != nil || !reflect.DeepEqual(sub, &Subscription{Token: "secure-token", Host: "https://enterprise.example"}) {
			t.Fatalf("sub = %+v, err %v", sub, err)
		}
		// TS asserts the keychain mock call {service: copilot-cli, account}; Go
		// observes the security(1) command line the keychain reader builds.
		if len(exec.calls) != 1 || exec.calls[0].name != "/usr/bin/security" ||
			!reflect.DeepEqual(exec.calls[0].args, []string{"find-generic-password", "-s", "copilot-cli", "-a", "https://enterprise.example:last-user", "-w"}) {
			t.Fatalf("keychain calls = %+v", exec.calls)
		}
	})
	// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: readGitHubCopilotSubscription > reads the selected account from Linux Secret Service
	t.Run("reads the selected account from Linux Secret Service", func(t *testing.T) {
		dir := gcHome(t, `{"lastLoggedInUser":{"host":"https://github.com","login":"octocat"}}`)
		exec := gcFakeExec(t, "secure-token")
		sub, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{Env: map[string]string{"COPILOT_HOME": dir}, GOOS: "linux", FindGitHubCliExecutable: gcFindNone})
		if err != nil || !reflect.DeepEqual(sub, &Subscription{Token: "secure-token", Host: "https://github.com"}) {
			t.Fatalf("sub = %+v, err %v", sub, err)
		}
		if len(exec.calls) != 1 || exec.calls[0].name != "secret-tool" ||
			!reflect.DeepEqual(exec.calls[0].args, []string{"lookup", "service", "copilot-cli", "username", "https://github.com:octocat"}) {
			t.Fatalf("secret-service calls = %+v", exec.calls)
		}
	})
	// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: readGitHubCopilotSubscription > reads the selected account from Windows Credential Manager
	t.Run("reads the selected account from Windows Credential Manager", func(t *testing.T) {
		dir := gcHome(t, `{"lastLoggedInUser":{"host":"https://github.com","login":"octocat"}}`)
		exec := gcFakeExec(t, "secure-token")
		sub, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{Env: map[string]string{"COPILOT_HOME": dir}, GOOS: "win32", FindGitHubCliExecutable: gcFindNone})
		if err != nil || !reflect.DeepEqual(sub, &Subscription{Token: "secure-token", Host: "https://github.com"}) {
			t.Fatalf("sub = %+v, err %v", sub, err)
		}
		if len(exec.calls) != 1 || exec.calls[0].name != "powershell.exe" {
			t.Fatalf("credential manager calls = %+v", exec.calls)
		}
		found := false
		for _, e := range exec.calls[0].env {
			found = found || e == "AI_SDK_WINDOWS_CREDENTIAL_MANAGER_TARGET=https://github.com:octocat.copilot-cli"
		}
		if !found {
			t.Fatalf("the credential manager target https://github.com:octocat.copilot-cli is not in the environment of the call")
		}
	})
	// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: readGitHubCopilotSubscription > does not read a secure credential on unsupported platforms
	t.Run("does not read a secure credential on unsupported platforms", func(t *testing.T) {
		dir := gcHome(t, `{"lastLoggedInUser":{"host":"https://github.com","login":"octocat"}}`)
		exec := gcFakeExec(t, "secure-token")
		sub, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{Env: map[string]string{"COPILOT_HOME": dir}, GOOS: "freebsd", FindGitHubCliExecutable: gcFindNone})
		if err != nil || sub != nil || len(exec.calls) != 0 {
			t.Fatalf("sub = %+v, err %v, credential store calls %+v", sub, err, exec.calls)
		}
	})
	// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: readGitHubCopilotSubscription > uses the first logged-in account when no last account is stored
	t.Run("uses the first logged-in account when no last account is stored", func(t *testing.T) {
		dir := gcHome(t, `{"logged_in_users":[{"host":"invalid","login":""},{"host":"https://github.com","login":"first-valid-user"},{"host":"https://enterprise.example","login":"second-user"}]}`)
		var accounts []string
		_, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{
			Env: map[string]string{"COPILOT_HOME": dir}, FindGitHubCliExecutable: gcFindNone,
			ReadSecureCredential: func(_ context.Context, service, account string) (string, error) {
				accounts = append(accounts, service+"|"+account)
				return "secure-token", nil
			},
		})
		if err != nil || !reflect.DeepEqual(accounts, []string{"copilot-cli|https://github.com:first-valid-user"}) {
			t.Fatalf("secure credential reads = %v, err %v", accounts, err)
		}
	})
	// Go: "without writing native state" is not asserted by the TS test either; only the result.
	// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: readGitHubCopilotSubscription > falls back to the plaintext token without writing native state
	t.Run("falls back to the plaintext token without writing native state", func(t *testing.T) {
		dir := gcHome(t, `{"lastLoggedInUser":{"host":"https://github.com","login":"octocat"},"copilotTokens":{"https://github.com:octocat":"plaintext-token"}}`)
		sub, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{
			Env: map[string]string{"COPILOT_HOME": dir}, FindGitHubCliExecutable: gcFindNone,
			ReadSecureCredential: func(context.Context, string, string) (string, error) { return "", nil },
		})
		if err != nil || !reflect.DeepEqual(sub, &Subscription{Token: "plaintext-token", Host: "https://github.com"}) {
			t.Fatalf("sub = %+v, err %v", sub, err)
		}
	})
	// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: readGitHubCopilotSubscription > does not select another stored account when the selected account has no token
	t.Run("does not select another stored account when the selected account has no token", func(t *testing.T) {
		dir := gcHome(t, `{"lastLoggedInUser":{"host":"https://enterprise.example","login":"selected-user"},"loggedInUsers":[{"host":"https://github.com","login":"other-user"}],"copilotTokens":{"https://github.com:other-user":"other-token"}}`)
		var accounts []string
		sub, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{
			Env: map[string]string{"COPILOT_HOME": dir}, FindGitHubCliExecutable: gcFindNone,
			ReadSecureCredential: func(_ context.Context, service, account string) (string, error) {
				accounts = append(accounts, service+"|"+account)
				return "", nil
			},
		})
		if err != nil || sub != nil || !reflect.DeepEqual(accounts, []string{"copilot-cli|https://enterprise.example:selected-user"}) {
			t.Fatalf("sub = %+v, err %v, secure credential reads = %v", sub, err, accounts)
		}
	})
	// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: readGitHubCopilotSubscription > uses the selected account host for the gh fallback
	t.Run("uses the selected account host for the gh fallback", func(t *testing.T) {
		dir := gcHome(t, `{"lastLoggedInUser":{"host":"https://enterprise.example","login":"octocat"}}`)
		env := map[string]string{"COPILOT_HOME": dir, "PATH": "/usr/bin"}
		type call struct {
			executable, hostname string
			env                  map[string]string
		}
		var calls []call
		sub, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{
			Env:                  env,
			ReadSecureCredential: func(context.Context, string, string) (string, error) { return "", nil },
			FindGitHubCliExecutable: func(context.Context, map[string]string, string) (string, error) {
				return "/usr/bin/gh", nil
			},
			ReadGitHubCliToken: func(_ context.Context, executable, hostname string, e map[string]string) (string, error) {
				calls = append(calls, call{executable, hostname, e})
				return " gh-token\n", nil
			},
		})
		if err != nil || !reflect.DeepEqual(sub, &Subscription{Token: "gh-token", Host: "https://enterprise.example"}) {
			t.Fatalf("sub = %+v, err %v", sub, err)
		}
		if !reflect.DeepEqual(calls, []call{{"/usr/bin/gh", "enterprise.example", env}}) {
			t.Fatalf("gh calls = %+v", calls)
		}
	})
	// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: readGitHubCopilotSubscription > uses the configured host for gh when no native account is stored
	t.Run("uses the configured host for gh when no native account is stored", func(t *testing.T) {
		var hostnames []string
		sub, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{
			Env:                  map[string]string{"GH_HOST": "enterprise.example", "PATH": "/usr/local/bin"},
			HomeDirectory:        "/missing-home",
			ReadSecureCredential: func(context.Context, string, string) (string, error) { return "", nil },
			FindGitHubCliExecutable: func(context.Context, map[string]string, string) (string, error) {
				return "/usr/local/bin/gh", nil
			},
			ReadGitHubCliToken: func(_ context.Context, _, hostname string, _ map[string]string) (string, error) {
				hostnames = append(hostnames, hostname)
				return "gh-token", nil
			},
		})
		if err != nil || !reflect.DeepEqual(sub, &Subscription{Token: "gh-token", Host: "https://enterprise.example"}) || !reflect.DeepEqual(hostnames, []string{"enterprise.example"}) {
			t.Fatalf("sub = %+v, err %v, hostnames %v", sub, err, hostnames)
		}
	})
	// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: readGitHubCopilotSubscription > does not execute gh when it is unavailable on the host
	t.Run("does not execute gh when it is unavailable on the host", func(t *testing.T) {
		called := false
		sub, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{
			Env: map[string]string{"PATH": "/missing-bin"}, HomeDirectory: "/missing-home",
			ReadSecureCredential:    func(context.Context, string, string) (string, error) { return "", nil },
			FindGitHubCliExecutable: gcFindNone,
			ReadGitHubCliToken: func(context.Context, string, string, map[string]string) (string, error) {
				called = true
				return "", nil
			},
		})
		if err != nil || sub != nil || called {
			t.Fatalf("sub = %+v, err %v, gh called %v", sub, err, called)
		}
	})
	// Go input difference: TS `undefined` stdout has no Go string equivalent; it is the empty string here (the same row as ''). The other row is '   '.
	// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: readGitHubCopilotSubscription > returns no token when gh returns %j
	t.Run("returns no token when gh returns nothing, an empty string or blanks", func(t *testing.T) {
		for _, stdout := range []string{"", "   "} {
			sub, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{
				Env: map[string]string{"PATH": "/usr/bin"}, HomeDirectory: "/missing-home",
				ReadSecureCredential:    func(context.Context, string, string) (string, error) { return "", nil },
				FindGitHubCliExecutable: func(context.Context, map[string]string, string) (string, error) { return "/usr/bin/gh", nil },
				ReadGitHubCliToken:      func(context.Context, string, string, map[string]string) (string, error) { return stdout, nil },
			})
			if err != nil || sub != nil {
				t.Fatalf("stdout %q: sub = %+v, err %v", stdout, sub, err)
			}
		}
	})
	// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: readGitHubCopilotSubscription > ignores malformed native configuration
	t.Run("ignores malformed native configuration", func(t *testing.T) {
		dir := gcHome(t, "{ invalid")
		called := false
		sub, err := ReadSubscription(context.Background(), ReadSubscriptionOptions{
			Env: map[string]string{"COPILOT_HOME": dir}, FindGitHubCliExecutable: gcFindNone,
			ReadSecureCredential: func(context.Context, string, string) (string, error) { called = true; return "", errors.New("x") },
		})
		if err != nil || sub != nil || called {
			t.Fatalf("sub = %+v, err %v, secure read called %v", sub, err, called)
		}
	})
}

// TS: packages/harness-github-copilot/src/github-copilot-subscription.test.ts :: findHostGitHubCliExecutable > honors PATHEXT when finding a Windows executable
func TestTSGCFindExecutableHonorsPathExtOnWindows(t *testing.T) {
	dir := t.TempDir()
	executable := filepath.Join(dir, "gh.EXE")
	if err := os.WriteFile(executable, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := FindGitHubCliExecutable(context.Background(), map[string]string{"PATH": `C:\missing;` + dir, "PATHEXT": ".EXE;.CMD"}, "win32")
	if err != nil || got != executable {
		t.Fatalf("got %q, err %v, want %q", got, err, executable)
	}
}
