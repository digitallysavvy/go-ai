# AGENTS.md

Guidance for AI coding agents working in this repository. People should start
with [CONTRIBUTING.md](./CONTRIBUTING.md); the rules below apply to both.

## Using the SDK

If you are writing an application with the SDK rather than changing it, do not
use the rest of this file. Instead:

- Read <https://goaisdk.com/agents.md>: module path, the six most common calls
  and the usual mistakes.
- Find pages in <https://goaisdk.com/llms.txt> (start with "Start here") or
  <https://goaisdk.com/sitemap.md>. Any docs URL with `.md` appended returns
  that page as markdown.
- Install the agent skill in [`skills/go-ai/SKILL.md`](./skills/go-ai/SKILL.md),
  or run the docs MCP server in [`cmd/goai-docs-mcp`](./cmd/goai-docs-mcp)
  (`go install github.com/digitallysavvy/go-ai/cmd/goai-docs-mcp@latest`).
  The guide at `docs/02-getting-started/04-using-go-ai-with-coding-agents.mdx`
  has a snippet to paste into your own AGENTS.md or CLAUDE.md.
- Reference app (useChat frontend, Go backend, approval-gated tool, coding-agent
  harness): <https://github.com/digitallysavvy/go-ai-shipyard>.

## What this is

`github.com/digitallysavvy/go-ai` is the Go AI SDK: a Go port of Vercel's
TypeScript AI SDK (`ai` on npm), tracking it 1:1 for server-side features.
The current parity target is `ai@7.0.187` (cb13b44329): v0.6.0 is pinned to that TS release. Intentional differences are listed in
`docs/08-migration-guides/known-differences.mdx`; anything else that behaves
differently from TypeScript is a bug.

## Layout

| Path | What lives there |
|---|---|
| `pkg/ai` | The public API: `GenerateText`, `StreamText`, `GenerateObject`, `Embed`, tools, UI message streams |
| `pkg/provider` | Model and provider interfaces, shared types (`pkg/provider/types`) and errors |
| `pkg/providers/<name>` | One package per model provider |
| `pkg/providerutils` | Shared provider code; OpenAI-compatible providers embed `streaming.OpenAICompatStream` |
| `pkg/agent`, `pkg/workflow` | Tool-loop agents and durable workflows |
| `pkg/mcp` | Model Context Protocol client |
| `pkg/middleware`, `pkg/registry` | Model middleware and the provider registry |
| `pkg/harness`, `pkg/codemode` | Coding-agent harnesses and the sandboxed code-mode runtime |
| `examples/` | Runnable examples (some are separate Go modules) |
| `docs/` | Documentation source, published by `website/` (Docusaurus) |
| `cmd/goai-docs-mcp` | MCP server that searches and reads the docs for coding agents |
| `skills/go-ai` | Agent skill for people using the SDK |

## Commands

Run these before every commit; CI runs the same checks.

```bash
go build ./...
go vet ./...
go test -race ./...
.github/scripts/build-examples.sh            # every example compiles and vets
go run docs/scripts/validate-links.go -docs=docs/   # docs links + frontmatter
golangci-lint run ./...                      # v2.14.0 (pinned in CI), config in .golangci.yml
```

For docs-site changes, also run `npm ci && npm run build` in `website/`.

## Conventions

- **Match the TypeScript SDK.** Before changing behavior, check the TypeScript
  source for the same feature: names, defaults, error text and wire formats
  should match. Error messages intentionally copy TypeScript's exact wording,
  which is why some carry `//nolint:staticcheck` (ST1005).
- **JSON tags:** user-facing option and metadata keys are camelCase (TypeScript
  parity); provider wire-format keys built in request bodies stay snake_case
  where the provider API uses it.
- **Streams** implement `provider.TextStream` (`Next`, `Err`, `Close`), not
  `io.Reader`.
- **Tests:** guard variables shared with callback goroutines with a
  `sync.Mutex`, and wait for the callback before asserting (finish callbacks
  can fire after `Text()` returns). Integration tests must skip when their
  credentials are not set.
- **Examples** that hold several `main` programs in one directory need a
  `//go:build ignore` tag on each file.
- **Minimum Go version** is 1.26; CI tests 1.26 and 1.27.
- wazero is pinned at v1.12.0 (code mode's qjs and the fx libfx core share it).
  Bump it only deliberately, with the full `pkg/codemode`, qjs and
  `GOAI_FX_WASM_TEST=1 ./pkg/harness/fx/...` suites (see `.github/dependabot.yml`).

## Gates: what runs where

Locally, run `scripts/gate.sh quick` before you hand work back, and `GATE_AREA=<area> scripts/gate.sh handback` when you write the report. `quick` runs the area-table check, the ownership check, gofmt, build, vet for the native target, linux/386, linux/arm and windows/amd64, golangci-lint on the changed packages, the tmwc and appendonly checks, the shard and split partition checks, the registrylint and guard lints, and `go test` without `-race` on the packages changed against the base plus the packages that import them. `handback` adds the checklist block (commit, base, area, clean-tree check, each step's last line and exit code) that a report must paste, and after the block one line that starts with `GATE_JSON` with the same facts as JSON: commit, clean tree, each step's exit code, the changed packages and the files outside your area. Set `GATE_BASE=<rev>` when your base is not the default, and `GATE_TRIMPATH=1` to add `-trimpath`. The script keeps Go temp files in `.scratch/gotmp` and uses Perl's `flock` on macOS and Linux to refuse a second heavy run while the first holds the machine lock. The old "Commands" list above still describes what a person runs by hand; agents do not run `go test -race ./...` or the full suite on a laptop.

Ownership is checked by the machine. `GATE_AREA` is one of core, providers, transport, harness, platform, infra or docs (the integrator sets `integrator`, which may touch every path). The table that maps a path prefix to an area is `scripts/areas.tsv`, and the longest prefix wins. `handback` refuses to start without `GATE_AREA` and fails when a changed file is outside the area, listing each one; the only exception is a row appended at the end of a table under `pkg/internal/registrylint/*.tsv` or `pkg/internal/guard/isolated_sites.tsv`. A new directory needs a row in `scripts/areas.tsv` in the same change, because `scripts/gate.sh areas-check` (a step of `quick`) fails for a path that no row matches. `scripts/gate.sh ownership` runs only these two checks and is cheap enough to run after every edit.

No command of the script can wait for input or run without limit. Standard input is `/dev/null`, every external command runs through `scripts/heartbeat.sh`, a step ends after `GATE_STEP_TIMEOUT` (30 minutes; `GATE_TEST_STEP_TIMEOUT`, 60 minutes, for test steps), and the script ends after `GATE_TOTAL_TIMEOUT` (4 hours). A step that timed out shows exit 124. Use the same wrapper for your own long commands: `scripts/heartbeat.sh <name> -- <command>` touches a beat file every 60 seconds, kills the command (and what it started) after `HEARTBEAT_TIMEOUT` (45 minutes by default; seconds, or a number with s, m or h) and prints one result line. `scripts/heartbeat.sh --list` shows each beat file with the age of its last beat and whether the process is running or dead, so a run that died or hung can be seen from another terminal. The scripts work with the macOS `/bin/bash` 3.2.

The full suite runs in CI: every package under `-race` on Linux with Go 1.26 and 1.27, the same packages under `-race` on macOS with Go 1.26, the whole module without `-race` on macOS, the no-race job for the race-tagged packages, fuzz targets, the 32-bit and docs checks, and the base-dependent jobs (Tests move with code, Append-only tables, Regression tests fail without the fix). Go 1.26 and 1.27 are both mandatory lanes. Every `setup-go` step sets `check-latest`, so CI always runs the newest patch release of the line it asks for: Go 1.26 (the go.mod line), `${{ matrix.go }}` in the jobs that run both lines, or, only in a step whose name says it is the Go 1.27 lane (the regression-test retry on Go 1.27), Go 1.27; `TestWorkflowGoVersionAndTriggers` in `.github/scripts/cichecks` enforces this. Pull requests run for the base branches `main` and `release/**`. To run it before a pull request, push your branch to a scratch branch named `ci/<slice>` and watch it with `gh run list --branch ci/<slice>`. A push to `ci/full-<slice>` runs everything a pull request runs (full mode). A push to any other `ci/**` branch runs quick mode: no macOS job (neither the macOS race legs nor "Test without -race on macOS") and no coverage jobs; everything else runs as in full mode. Pull requests, `main` and manual runs always run full mode, and the gate job prints the mode. Its base comes from a `Ci-Base: <sha>` trailer in the head commit's message, or the `base` input of a manual run, and otherwise is the merge base with `origin/catchup-7.0.140`. Delete the scratch branch when the run is done: `git push origin :refs/heads/ci/<slice>`. A hung test fails its job with a goroutine dump after at most 20 minutes (30 for the slow race packages), and a failed job uploads its test log as an artifact. A push to a branch named `ci/nightly-**` runs the nightly workflow (and only that one), once, on that branch; use it to see the nightly jobs run before they have run from the default branch.

Coverage is measured and enforced by CI. The race jobs carry no coverage. Seven non-race jobs on Linux and the seven non-race macOS jobs run the whole module with `-covermode=set -coverpkg=./pkg/...`, so a test in one package counts for the code it runs in another. The Coverage job merges the 14 profiles with `scripts/covergate merge` and then runs `scripts/covergate check`, which fails the run in three cases. First, a package's percent is below its row in `scripts/coverage/baseline.tsv` (the ratchet: tolerance zero; raise a row only by editing the file, in the change that added the tests). Second, a statement that the change adds or edits in a non-test file under `pkg/` is not covered. A line you cannot cover by design carries the comment `//cover:ignore <reason>` with a reason of at least 15 characters; on the line itself it excludes that statement, and on a line of its own it excludes the next statement or block. An annotation on code that the tests do run is stale and fails, and every run prints all annotations with their reasons. Third, an annotation has a short reason. The check also prints the module total, the gap to 100 percent and the 20 largest uncovered functions. The 100 percent total is the target the baseline is moved toward; the baseline report is `coverage-baseline.md` in the reports directory of the cycle.

The mutation job (`Mutation test of the changed lines`) runs on `ci/**` pushes and pull requests and does not block yet (`continue-on-error`). It mutates the statements you changed under `pkg/` (negates a condition, flips a comparison, removes a call whose result is unused, returns the zero value in place of a result), runs the package's own tests against each mutant without editing any file, and lists the mutants that survive in the job summary and the `mutation-report` artifact. At most 150 mutants run, chosen by hash, so a rerun picks the same ones. A survivor means the change can be altered and no test of its package notices; add the missing assertion. Run it by hand with `go run ./.github/scripts/mutchanged -base <rev>`.

## Issues for changes outside parity work

Every change that is not a port of TypeScript SDK behavior or of its tests
needs a GitHub issue: bug fixes found outside parity work, new Go-only
features, refactors, dependency or CI changes, docs restructuring. File the
issue first (what is wrong or wanted, how to reproduce or verify it), put it
in the milestone of the release it will ship in, and reference it from the
pull request with `Closes #N`, so the issue records the resolution. Parity and
porting changes are tracked by the release status issue and the TS case map
instead and need no issue of their own. Exception: a security problem in a
released version is reported privately (see `.github/SECURITY.md`) and gets
no public issue until a fix is released.

## Mock credentials in tests

Test fixtures that look like credentials must be visibly fake, and must never
appear as one source literal that matches a provider token pattern (`xoxb-`,
`ghp_`, `hf_`, `glpat-`, `AIza`, `sk-ant-`, `sk_live_` and the like). Build them
from a prefix and a body through a test helper, for example
`r107integFakeSecret("ghp_", "FAKEefghijklmnopqrstuvwxyz0123456789")` in
`pkg/provider/r106ser_test.go` (one helper per package, comment "Generated
test fixture, not a credential. Built from parts so that no source literal
matches a token pattern."). Put FAKE or EXAMPLE in the body wherever the
assertion allows. Never paste a real key, even an expired one.

Why: GitHub push protection blocks the push of a matching literal, for this
repo and for every fork, and secret scanners flag it. If a push is blocked, fix
the commit (rewrite the literal as prefix plus body and amend or rebase it out
of history). Do not use the bypass link. The one allowed literal is AWS's
documented example key `AKIAIOSFODNN7EXAMPLE`.

`TestRepoSecretFixtures` in `pkg/providers/secret_fixtures_test.go` fails on a
single-literal match of those patterns anywhere in the tracked files.

## Tests move with code

- Every change to non-test Go code ships, in the same commit or pull request,
  with a test in that package: one that fails without the change (a fix) or
  that covers the new behavior (a feature).
- A change that alters existing behavior updates the tests that pinned the old
  behavior, and the commit message says so.
- A new recursive walker over caller values, a new provider, or a new provider
  option struct is added to the repo's registry and table tests. The ones that
  exist: the decode ledger `TestR94integProviderResponsesDecodeCaseExact`
  (`r94integDirectDecodes`) in `pkg/providers/r94_integ_test.go`, the
  deserializer registry walk in `pkg/providers/serialization_registry_test.go`
  (every provider package is blank-imported there), `TestTSWire` with its
  `wireSuites` table in `pkg/providers/ts_wire_registry_test.go`, and the
  cycle-guard tests in `pkg/internal/cycleguard`.
- A safety guard (a cycle check, a limit, a sanitizer) ships with a
  differential test on ordinary input that shows the output is unchanged, not
  only the adversarial case.
- A guard or validator must check the value the code goes on to walk: resolve
  wrappers (`schema.Schema`, `Validator`, `*schema.OrderedSchema`,
  `json.RawMessage`, pointers) first, then check, then recurse on the same
  resolved value. Its test is a table over the input kinds the function accepts
  (map, slice, pointer, typed nil, each wrapper), run through the public entry
  point.
- Never weaken an assertion or raise a deadline to make a test pass.
- When a repository harness fails (registry tables, walkers, pointer loops,
  conformance, golden bodies, config redaction, warning scan, JSON round trip),
  its message prints the row or line to add. The row formats, file paths and
  the commands are in CONTRIBUTING.md, "Repository test harnesses: what to do
  when one fails". Add the row and the covering test in the same commit.

CI enforces the first rule on pull requests (job "Tests move with code",
`.github/scripts/tmwc`): it fails when a non-test `.go` file under `pkg/`
changes in a package with no `_test.go` change in that package. `doc.go`,
generated files, and comment-only or gofmt-only changes do not count. If the
test lives in another package, or none is needed, add a
`Tests-Not-Needed(pkg/path): <reason>` line to a commit message of the pull
request, naming the package and giving the reason (several packages:
`Tests-Not-Needed(pkg/a, pkg/b): <reason>`). It exempts only the packages it
names; a bare `Tests-Not-Needed:` without a package is an error. The
`tests-not-needed` PR label exempts the whole pull request (re-run the job
after labelling) and is listed as a warning in the job summary, so prefer the
per-package line.

- A row removed from `pkg/internal/registrylint/*.tsv`, `pkg/providers/options_exceptions.tsv`,
  `testdata/fuzz` or a golden directory fails the "Append-only tables" job unless a
  commit says `Spec-Change(<file>): <reason>`. Adding rows and files is always allowed.
- A fix commit may carry `Regression-Test: <package path>.<TestName>`; the report-only job
  "Regression tests fail without the fix" reverts the commit's non-test files and requires
  that test to fail (`Regression-Test-Compile: <why>` for a test that cannot build without
  a new helper), then to pass with the fix.
