# Contributing to the Go AI SDK

We deeply appreciate your interest in contributing to the Go AI SDK! Whether you're reporting bugs, suggesting enhancements, improving docs, or submitting pull requests, your contributions help improve the project for everyone.

## Reporting Bugs

If you've encountered a bug in the project, we encourage you to report it to us. Please follow these steps:

1. **Check the Issue Tracker**: Before submitting a new bug report, please check our issue tracker to see if the bug has already been reported. If it has, you can add to the existing report.
2. **Create a New Issue**: If the bug hasn't been reported, create a new issue. Provide a clear title and a detailed description of the bug. Include any relevant logs, error messages, and steps to reproduce the issue.
3. **Label Your Issue**: If possible, label your issue as a `bug` so it's easier for maintainers to identify.

## Suggesting Enhancements

We're always looking for suggestions to make our project better. If you have an idea for an enhancement, please:

1. **Check the Issue Tracker**: Similar to bug reports, please check if someone else has already suggested the enhancement. If so, feel free to add your thoughts to the existing issue.
2. **Create a New Issue**: If your enhancement hasn't been suggested yet, create a new issue. Provide a detailed description of your suggested enhancement and how it would benefit the project.

## Improving Documentation

Documentation is crucial for understanding and using our project effectively.
You can find the content of our docs under [`docs`](https://github.com/digitallysavvy/go-ai/tree/main/docs).

To fix smaller typos, you can edit the code directly in GitHub or use Github.dev (press `.` in Github).

If you want to make larger changes, please check out the Code Contributions section below. It also explains how to format and test the documentation changes.

## Code Contributions

We welcome your contributions to our code and documentation. Here's how you can contribute:

### Environment Setup

Go AI SDK development requires Go 1.26 or higher.

### Setting Up the Repository Locally

To set up the repository on your local machine, follow these steps:

1. **Fork the Repository**: Make a copy of the repository to your GitHub account.
2. **Clone the Repository**: Clone the repository to your local machine:
   ```bash
   git clone https://github.com/digitallysavvy/go-ai.git
   cd go-ai
   ```
3. **Install Go**: If you haven't already, install Go 1.26 or higher from [golang.org](https://golang.org/dl/).
4. **Install Dependencies**: Run `go mod download` to download all necessary dependencies.
5. **Verify Setup**: Run `go test ./...` to ensure everything is working correctly.

### Running the Examples

The project includes example applications in the `examples/` directory:

```bash
# Run a specific example
cd examples/text-generation
go run main.go

# Or run comprehensive example
cd examples/comprehensive
go run main.go
```

### Local Development Workflow

#### Testing

To test the entire project, run:

```bash
go test ./...
```

To test a specific package:

```bash
go test ./pkg/ai
go test ./pkg/middleware
```

To run tests with coverage:

```bash
go test ./... -cover
```

To generate a coverage report:

```bash
go test ./... -coverprofile=coverage.out
go tool cover -html=coverage.out
```

To run tests in watch mode (requires a tool like `entr` or `modd`):

```bash
# Using entr
find . -name "*.go" | entr go test ./...
```

#### Building

To build the entire project:

```bash
go build ./...
```

To build a specific package:

```bash
go build ./pkg/ai
go build ./pkg/middleware
```

To build and verify the project compiles without errors:

```bash
go build ./...
```

To build with verbose output (useful for debugging):

```bash
go build -v ./...
```

To build with race detector enabled (for testing concurrent code):

```bash
go build -race ./...
```

To build for a specific platform:

```bash
# Build for Linux
GOOS=linux GOARCH=amd64 go build ./...

# Build for Windows
GOOS=windows GOARCH=amd64 go build ./...

# Build for macOS (Apple Silicon)
GOOS=darwin GOARCH=arm64 go build ./...
```

To build examples:

```bash
# Build a specific example
cd examples/text-generation
go build -o text-gen main.go

# Build all examples
for dir in examples/*/; do
  cd "$dir"
  go build -o "$(basename "$dir")" main.go
  cd ../..
done
```

To check if code compiles without building binaries:

```bash
go build -o /dev/null ./...
```

To build with specific build tags:

```bash
go build -tags=<tag> ./...
```

**Note**: Since this is a library package (not an executable), building primarily serves to verify that the code compiles correctly. The actual "build" happens when users `go get` or `go install` the package.

#### Code Formatting

Before committing, ensure your code is properly formatted:

```bash
go fmt ./...
```

We also recommend using `gofumpt` for stricter formatting:

```bash
go install mvdan.cc/gofumpt@latest
gofumpt -l -w .
```

#### Linting

We use `golangci-lint` v2 (pinned to `v2.14.0` in CI, configured in `.golangci.yml`):

```bash
# Install golangci-lint (matching CI)
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.14.0

# Run linter
golangci-lint run ./...
```

#### Adding Dependencies

When adding new dependencies, use:

```bash
go get <package>
go mod tidy
```

Always run `go mod tidy` before committing to ensure `go.mod` and `go.sum` are clean.

### Project Structure

```
go-ai/
├── pkg/
│   ├── ai/              # Main SDK package (public API)
│   ├── provider/        # Provider interface definitions
│   ├── providers/       # Provider implementations (30+)
│   ├── agent/           # Agent implementations
│   ├── middleware/      # Middleware system
│   ├── telemetry/       # OpenTelemetry integration
│   ├── registry/        # Model registry
│   ├── schema/          # JSON Schema validation
│   └── internal/        # Internal utilities
├── examples/            # Example applications
└── go.mod               # Go module definition
```

### Running the full CI gate (maintainers)

CI runs the release gate as parallel jobs, so the wall time is about the slowest job: `-race` tests in 5 shards of every package except `pkg/providers` (`.github/scripts/shard-packages.sh`, weights in `.github/scripts/shard-weights.txt`), `pkg/providers` in 5 parallel groups (the `TestTSWire` recordings in 4 groups chosen by `.github/scripts/wire-groups.sh` through the `TSWIRE_PKG` variable, which takes a comma-separated list of TS packages, plus one group for every other test), every `go test` run with `-timeout 40m`, lint (with gofmt), build and vet, 32-bit vet (386 and arm), examples, and the docs checks (Deploy Docs workflow). The `Gate` job needs all of the CI jobs, so one status says pass or fail.

Some tests run in full only without the race detector, because the race build is 5 to 15 times slower (they skip heavy cases, or run fewer iterations, under `-race`). The **Test without -race** job (`test-norace`, in the gate, on every push and pull request) runs the packages that carry race build tags (`pkg/workflow`, `pkg/internal/cycleguard`, `pkg/telemetry`, `pkg/internal/fuzzkit`, `pkg/internal/perfgate`, `pkg/internal/tsfixture`) without `-race`, in two groups listed in `.github/scripts/norace-splits.txt`: `workflow-racedeferred` (the workflow validator matrices and large-input tests that skip heavy kinds under race) and `workflow-rest` (every other test of those packages). Run a group locally with `.github/scripts/norace.sh run <group>`; `.github/scripts/norace.sh --check` (run by the shard-proof job) proves that the groups cover every test exactly once and that the package list matches the race build tags. The job's timeout (45 minutes) is longer than the `go test -timeout` it passes (40 minutes), so a hung test ends with the Go test binary's goroutine dump instead of a cancelled job. Heavy fuzz seeds that `fuzzkit` defers under race run in the Fuzz job. The Nightly workflow also runs these packages without `-race`.

The Nightly workflow's mutation job (`.github/scripts/mutate`) applies the targeted mutants of `targets.go` one at a time and fails on a survivor, or on an entry of `.github/scripts/mutate/allow.tsv` that matches no mutant (STALE). An allow-list entry is an equivalent mutant with the reason no test can tell it from the original. Take its id from `go run ./.github/scripts/mutate list` without `MUTATE_ALL` (the nightly job runs the capped sample; `MUTATE_ALL=1` lists mutants it never runs), and run `go run ./.github/scripts/mutate run -only <file>` again whenever that file changes, because the capped sample moves with the function bodies.

Differential tests that read the TypeScript sources (the Anthropic catalog tests, the Gemini, Google Vertex and AI Gateway catalog tests) skip unless `AI_SDK_TS_DIR` names an export of the pinned TS commit:

```bash
mkdir -p /tmp/ai-ts
git -C ../ai archive cb13b44329 packages/anthropic packages/gateway packages/google packages/google-vertex | tar -x -C /tmp/ai-ts
AI_SDK_TS_DIR=/tmp/ai-ts go test ./pkg/providers/anthropic ./pkg/providers/gateway ./pkg/providers/google ./pkg/providers/googlevertex
```

The Gateway model ID generator reads the same variable (`AI_SDK_TS_DIR=/tmp/ai-ts go generate ./pkg/providers/gateway`). It rewrites `model_ids.go` and deletes the IDs TS removed, so append each removed constant to `model_ids_deprecated.go` with a `// Deprecated:` comment by hand.

To run the full gate on a branch before updating the pull request branch, push it to a scratch `ci/` branch:

```bash
git push origin <branch>:ci/<name>
gh run watch                       # pick the run, or: gh run list --branch ci/<name>
```

A newer push to the same `ci/` branch cancels the older run. Delete the scratch branch when the run is done: `git push origin --delete ci/<name>`. `ci/**` runs never deploy the docs site.

Pull requests also run a check that non-test Go code under `pkg/` does not change in a package without a `_test.go` change in the same package (see `AGENTS.md`, "Tests move with code"). To override it for one package, add a `Tests-Not-Needed(pkg/path): <reason>` line to a commit message of the pull request (several packages: `Tests-Not-Needed(pkg/a, pkg/b): <reason>`); a bare `Tests-Not-Needed:` without a package is an error. The `tests-not-needed` label exempts the whole pull request, is listed as a warning in the job summary, and needs a re-run of the job after labelling. The check's logic and its unit tests are in `.github/scripts/tmwc`.

Other pull request checks, all in `.github/workflows/ci.yml` with their logic and unit tests in `.github/scripts/cichecks` (`go test ./.github/scripts/...`, job "CI scripts"):

- **Append-only tables** (in the gate): a row removed from `pkg/internal/registrylint/*.tsv` or `pkg/providers/options_exceptions.tsv` (rows are keyed by the first column, so filling in a later column is fine), or a deleted or changed line in a `testdata/fuzz` or golden directory, fails the job. A ruled change is allowed with `Spec-Change(<file>): <reason>` in a commit message (a directory ending in `/` covers a corpus; a bare `Spec-Change:` is an error).
- **Fuzz** (in the gate): every `Fuzz*` function found by `go test -list` runs for 10 s; a target costs 10 s plus about 20 s of instrumented build, and shards hold at most 5 minutes of that (3 shards for today's 30 targets). With none, the jobs are skipped. A failing input is written to `testdata/fuzz/<Fuzz>/` and uploaded as an artifact; commit it with the fix.
- **Changed-line coverage** (report only): the Coverage job lists, per package, how many of the lines the pull request adds under `pkg/` the tests ran. It never fails.
- **Regression tests fail without the fix** (report only): a commit with `Regression-Test: <package path>.<TestName>` has its non-test files put back to the parent's version and the test run; it must fail, and pass again with the fix. A build error needs `Regression-Test-Compile: <why>`. The table is in the job summary.

The `Spec-Change(...)`, `Regression-Test:` and `Tests-Not-Needed(...)` lines must be in the trailer block (the last paragraph of the message, made only of `Key: value` lines); a line in the body is prose and is ignored.

The `Nightly` workflow (also "Run workflow" on any branch) fuzzes each target for 60 s, compares the medians of four benchmarks on the head against the base (`-count=10`, fails above 2x), and runs the whole test gate with `-count=2`. A failing job fails the run; it opens no issue.

### Testing Guidelines

- Write tests for all new functionality
- Use table-driven tests where appropriate (Go best practice)
- Tests should be in `*_test.go` files co-located with source files
- Use `t.Parallel()` for tests that can run concurrently
- Mock external dependencies using the `testutil` package
- Aim for high test coverage, especially for core functionality

### Repository test harnesses: what to do when one fails

Several tests guard the whole repository, not one function. They fail on a new
provider, option struct, walker, stream, `Config` field or request body until you
add one row or line, and each failure message prints the line to add. Run the
test named below, copy the printed lines, replace the placeholder, and write
the test the row names. Rows in `pkg/internal/registrylint/*.tsv`,
`pkg/providers/options_exceptions.tsv`, `testdata/fuzz` and golden directories
are append-only: removing one needs a `Spec-Change(<file>): <reason>` trailer
(see "Append-only tables" under "Running the full CI gate").

- **Registry tables** (`go test ./pkg/internal/registrylint -v`). One test per
  table: `TestRegistryStreams` (a type with `Close` and `Next`),
  `TestRegistryOptions` (an exported `*Options` struct under `pkg/providers`),
  `TestRegistryMarshalers` (a type with `MarshalJSON` / `UnmarshalJSON`),
  `TestRegistryClones` (a clone function), `TestRegistryProviders` (a directory
  under `pkg/providers`). Failure: `registrylint/<name>: N item(s) found in the
  code are not in pkg/internal/registrylint/<table>.tsv`, then the lines to add,
  each `key<TAB>sig<TAB>covered_by[<TAB>note]`. `covered_by` is
  `pkg/dir:TestName[,...]`, `uncovered:<plan item>` (only with a reason in the
  PR) or `skip:<reason>`. A row naming a test that does not exist fails with
  `names test "X", but no func X exists in ...`; a changed signature fails with
  `has sig "...", the code now says "..."`: update the `sig` column after
  checking the covering test still exercises the new shape. A new provider also
  needs `TestRegistryProviderCount` to agree: the website list
  `website/src/components/landing/providers.ts` and every "N providers" figure in
  the README and the pages listed in `rlProviderCountDocs`
  (`providers_count_lint_test.go`) must state the new count.
- **Walkers and pointer loops** (`TestWalkersRegistryListsEveryWalker`,
  `TestWalkersRowsAreWellFormed`, `TestPtrLoopsAreBoundedOrListed`). A new
  recursive function over caller values needs a cycle guard
  (`pkg/internal/cycleguard`), one row in `walkers.tsv`
  (`key<TAB>class<TAB>entry<TAB>covered_by[<TAB>note]`; `class` is `kind:detail`
  with `kind` one of `guarded`, `bounded`, `via`, `decoded`, `typed`, `skip`) and
  an `adversarial.Register(adversarial.Entry{Name: "<pkg>.<Func>", ...})` in the
  package's `kinds_matrix_test.go` (copy `pkg/schema/kinds_matrix_test.go`); the
  matrix runs the function over every hostile value kind in a child process.
  A pointer-dereference `for` loop needs a bound (a counter compared with a max
  constant, or a cycleguard call before the loop) or a row in `ptrloops.tsv`
  (`file<TAB>function<TAB>reason it never receives a caller type`).
- **Provider conformance** (`TestConformanceRegistry`, `TestConformance`). Every
  directory in `providers.tsv` needs constructor cells: add
  `"<dir>": <dir>.New,` to `confProviderCtors` in
  `pkg/providers/conformance_ctors_test.go` (and its import), or add
  `<dir>/*<TAB>reason` to `pkg/providers/conformance_skip.tsv`. The matrix then
  sends every model kind a set of hostile options, schemas and headers.
- **Golden request bodies** (`TestConformanceGolden`). The request (method,
  path, query, selected headers, canonical JSON body) of an ordinary call of
  each model kind is frozen in `pkg/providers/testdata/golden/<provider>.json`
  and `golden.lock`. Failure: `request changed: <provider>/<cell>` with the new
  and golden record, or `new golden cell ...`. If the change is intended, add a
  line `<provider>/<cell>@<first 12 hex of the new hash>: <reason>` to
  `pkg/providers/testdata/golden/GOLDEN_CHANGES.md` (the failure prints it), run
  `go test ./pkg/providers -run TestConformanceGolden -update`, commit the
  regenerated files, and add a migration entry when a v0.5.2 caller can see the
  new body. A wire change that matches TS needs the same line.
- **Config serialization** (`TestRedactionConfigTypesComplete`,
  `TestBuiltInConfigFieldsSurvive`). A provider package that calls
  `provider.SerializableConfig` needs `"<dir>": reflect.TypeOf(<pkg>.Config{})`
  in `redactionConfigTypes` (`pkg/providers/redaction_spec_test.go`) and one row
  per `Config` field in `pkg/providers/redaction_fields.tsv`
  (`dir<TAB>field<TAB>class<TAB>note`; `class` is `survive`, `credential` for a
  field whose name is credential-like, or `omitted` with the reason in `note`).
  The failure prints the row to add; a credential-like name classed `survive`
  fails on purpose.
- **Warning text** (`warnscan`, used by the Deepgram and AssemblyAI packages in
  `r110integ_warnscan_test.go`). Every string field of a `types.Warning` built in
  those packages must be a constant, a number, or pass through the package's
  sanitizer (`sanitizeWarningText`), so a caller value cannot forge a log line.
  Failure: `<file:line>: warning field <Field> holds <expr> (at ...), which is
  neither constant nor passed through the sanitizer`. Wrap the value in the
  sanitizer. A new provider that quotes a caller value in a warning adds the same
  test with its own sanitizer name.
- **JSON round trip and stream contract** (`TestJSONRoundTripAllTypes`,
  `TestStreamCloseContract`). A type listed in `marshalers.tsv` names the test
  that proves `Unmarshal(Marshal(x)) == x` and that unknown members survive: add
  `{Key: "pkg/<dir>.<Type>", Type: reflect.TypeFor[<Type>]()}` to the
  `jsonrt.Run` table of the package's `jsonroundtrip_test.go` or
  `roundtrip_test.go` (for example `pkg/ai/jsonroundtrip_test.go`). A stream type
  listed in `streams.tsv` is covered by the `TestStreamCloseContract` table in
  the package's `streamcontract_test.go` (one `streamcontract.Subject` per type;
  `Close` is safe to call more than once, releases a blocked `Next`, and `Next`
  after `Close` returns an error; reproduce one with
  `go test -race -run 'StreamCloseContract/<type>' ./pkg/<dir>/`).
- **Option structs equal their map form** (`TestOptionStructsEqualMaps` and
  the rows of `options.tsv`): a typed options struct, a typed nil member and a
  map must produce the same request; add the new struct to the table.
- **WebSocket conformance** (`TestConformanceWS`, `TestConformanceWSRealtime`,
  `TestConformanceWSRegistry`, `TestConformanceWSRealtimeRegistry` in
  `pkg/providers/conformance_ws_test.go`). Every streaming transcription,
  speech and speech-translation entry point and every realtime model runs
  against a canned WebSocket server over the option, close and cancel axes
  (hostile options fail before the dial; `Close` and a context cancellation
  return while a write is blocked). A new streaming entry point fails with
  `streaming entry point <name> has no cells: add {...} to confWSEntries`;
  add the printed entry, or a `<name>/*<TAB>reason` line to
  `pkg/providers/conformance_ws_skip.tsv` for a model that cannot be pointed
  at a local server. A skip line that matches no cell fails as stale. A known
  defect's reason starts `known defect:`; after the fix, run the skipped cells
  with `CONFWS_RUN_SKIPPED=1 go test ./pkg/providers -run 'TestConformanceWS'`
  and remove the line. A model whose endpoint a test cannot reach from
  `pkg/providers` gets a hook in `pkg/internal/testseam` (internal, nil in
  production, one atomic load), as Google Vertex Live does.
- **Vacuity guards.** A harness that compared nothing fails instead of
  passing: a registry lint with `found 0 <item>(s), want at least <n>: the scan
  or the table read is empty or broken, so the lint compared nothing`, a JSON
  round trip or kind matrix with `a comparison of nothing proves nothing`, the
  conformance matrix with `the matrix ran (almost) nothing`, and
  `adversarial.Run` with an error for an entry that has no kind left to run.
  These mean the scanner or the table read is broken (a renamed file, a moved
  directory, an empty golden), not that the table is complete: fix the scan.
  The CI fuzz plan (`cichecks fuzzplan matrix`) fails when it finds fewer than
  `FuzzTargetFloor` targets (`.github/scripts/cichecks/fuzzplan.go`): a new fuzz
  target raises the floor in the same commit. `tmwc` and the append-only check
  exit 2 on an empty `base..head` range (a wrong base, not a pass).

### Code Style Guidelines

- Follow standard Go formatting (`go fmt`)
- Use meaningful variable and function names
- Add comments for exported functions and types
- Keep functions focused and small
- Handle errors explicitly (don't ignore them)
- Use interfaces where appropriate for testability

### Adding a New Provider

If you're adding a new provider implementation:

1. Create a new directory under `pkg/providers/<provider-name>/`
2. Implement the `provider.Provider` interface
3. Implement the required model interfaces (`LanguageModel`, `EmbeddingModel`, etc.)
4. Add comprehensive tests
5. Update the README.md with the new provider
6. Add an example if applicable

### Submitting Pull Requests

We greatly appreciate your pull requests. Here are the steps to submit them:

1. **Create a New Branch**: Create a new branch for your changes:

   ```bash
   git checkout -b feature/your-feature-name
   ```

   Or for bug fixes:

   ```bash
   git checkout -b fix/your-bug-fix
   ```

2. **Make Your Changes**: Implement your changes following the guidelines above.

3. **Write Tests**: Ensure all new functionality has corresponding tests.

4. **Build the Project**: Ensure the code compiles:

   ```bash
   go build ./...
   ```

5. **Run Tests**: Make sure all tests pass:

   ```bash
   go test ./...
   ```

6. **Format Code**: Format your code:

   ```bash
   go fmt ./...
   ```

7. **Commit Your Changes**: Write clear, descriptive commit messages:

   ```bash
   git add .
   git commit -m "feat: add new feature description"
   ```

   We use conventional commit format:

   - `feat:` for new features
   - `fix:` for bug fixes
   - `docs:` for documentation changes
   - `test:` for test additions/changes
   - `refactor:` for code refactoring
   - `chore:` for maintenance tasks

8. **Push the Changes**: Push to your fork:

   ```bash
   git push origin feature/your-feature-name
   ```

9. **Open a Pull Request**: Create a pull request on GitHub with:

   - A clear title following the format: `feat(package): description` or `fix(package): description`
   - A detailed description of your changes
   - Reference any related issues
   - Include any breaking changes or migration notes

10. **Respond to Feedback**: Stay receptive to and address any feedback or alteration requests from the project maintainers.

### Pull Request Checklist

Before submitting your PR, ensure:

- [ ] Code compiles (`go build ./...`)
- [ ] All tests pass (`go test ./...`)
- [ ] Code is formatted (`go fmt ./...`)
- [ ] No linting errors
- [ ] Tests are added for new functionality
- [ ] Documentation is updated if needed
- [ ] Commit messages follow conventional commit format
- [ ] PR description is clear and comprehensive

Thank you for contributing to the Go AI SDK! Your efforts help us improve the project for everyone.
