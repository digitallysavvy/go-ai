package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// workflowExprRE matches a GitHub expression; it is replaced by a neutral word
// before the shell parses the script (the runner substitutes it first).
var workflowExprRE = regexp.MustCompile(`\$\{\{[^}]*\}\}`)

type workflowRunStep struct {
	Name  string `yaml:"name"`
	Shell string `yaml:"shell"`
	Run   string `yaml:"run"`
}

type workflowRunFile struct {
	Defaults struct {
		Run struct {
			Shell string `yaml:"shell"`
		} `yaml:"run"`
	} `yaml:"defaults"`
	Jobs map[string]struct {
		Defaults struct {
			Run struct {
				Shell string `yaml:"shell"`
			} `yaml:"run"`
		} `yaml:"defaults"`
		Steps []workflowRunStep `yaml:"steps"`
	} `yaml:"jobs"`
}

// bashSyntaxError returns the output of `bash -n` for script, "" when it parses.
func bashSyntaxError(t *testing.T, script string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "run.sh")
	if err := os.WriteFile(f, []byte(workflowExprRE.ReplaceAllString(script, "GHEXPR")), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", "-n", f).CombinedOutput()
	if err != nil {
		return strings.TrimSpace(string(out)) + " (" + err.Error() + ")"
	}
	return ""
}

// Every `run:` block of every workflow that runs under bash (the default shell
// of the Linux and macOS runners) parses: a stray quote or an unclosed case
// stops every job that runs the step with a syntax error, before any test.
func TestWorkflowRunBlocksParseAsBash(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Fatalf("bash not found: %v", err)
	}
	t.Run("the check catches a stray quote", func(t *testing.T) {
		if bashSyntaxError(t, "case \"${{ matrix.group }}\" in\n  a) echo a ;;\nesac\"\n") == "" {
			t.Fatal("bash -n accepted a script that ends with a stray quote")
		}
	})
	files, err := filepath.Glob(filepath.Join("..", "..", "workflows", "*.yml"))
	if err != nil {
		t.Fatal(err)
	}
	more, _ := filepath.Glob(filepath.Join("..", "..", "workflows", "*.yaml"))
	files = append(files, more...)
	sort.Strings(files)
	if len(files) == 0 {
		t.Fatal("no workflow files found")
	}
	checked := 0
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var wf workflowRunFile
		if err := yaml.Unmarshal(b, &wf); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		jobs := make([]string, 0, len(wf.Jobs))
		for name := range wf.Jobs {
			jobs = append(jobs, name)
		}
		sort.Strings(jobs)
		for _, name := range jobs {
			job := wf.Jobs[name]
			for i, step := range job.Steps {
				if step.Run == "" {
					continue
				}
				shell := step.Shell
				if shell == "" {
					shell = job.Defaults.Run.Shell
				}
				if shell == "" {
					shell = wf.Defaults.Run.Shell
				}
				if shell != "" && shell != "bash" && !strings.HasPrefix(shell, "bash ") && shell != "sh" {
					continue // pwsh, python, ...: not a shell script
				}
				checked++
				if msg := bashSyntaxError(t, step.Run); msg != "" {
					t.Errorf("%s: job %s step %d (%q): run block does not parse: %s", filepath.Base(file), name, i, step.Name, msg)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no run block checked")
	}
	t.Logf("%d run blocks checked in %d workflow files", checked, len(files))
}
