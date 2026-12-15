// Package tsmap maps the test cases of the upstream TypeScript AI SDK to the
// Go tests that port them, and checks that no upstream case is forgotten.
//
// The extractor (extract.go) reads TypeScript test files as text, with no
// Node and no TypeScript parser: a lexer that knows comments, strings,
// template literals and regex literals, and a scanner that follows describe,
// it and test calls with their modifiers (skip, todo, each, skipIf ...). One
// case is a file, the chain of describe titles and the it / test title.
//
// Data, all committed next to this file:
//
//   - ts_cases.tsv.gz: every TS test case at the pinned commit (PinnedCommit),
//     with a body hash in its header.
//   - map/*.tsv: one row per case of a TS package that has a Go counterpart
//     (Scope): status covered, covered-by-fixture, not-applicable or missing; the
//     how column says which rule filled the row; xpkg is the reason for a
//     reference outside the package's Go directories.
//   - missing_allow.tsv: the cases that are missing today (it only shrinks);
//     na_paths.tsv and na_cases.tsv: the not-applicable tables;
//     pkg/internal/registrylint/tsmap_replay_census.tsv: the replay census (a
//     run table, with hand rows), next to the ledger.
//
// TestTSMapIsComplete fails when:
//
//   - a TS case has no row, or a row has no case;
//   - a covered row names a Go test or t.Run literal that does not exist, or
//     fails the CONTENT RULE (ContentProblem): the file is built by a default
//     Linux run (no build constraint, no _windows / _darwin suffix); the test, a
//     same-file helper it calls directly, and the enclosing test of a cited
//     t.Run contain no Skip / SkipNow / Skipf call anywhere, except one guarded
//     only by runtime.GOOS / runtime.GOARCH / testing.Short() (those rows have
//     status covered-conditional, counted and printed separately); and the
//     test (and the cited t.Run body) contains a call that can fail it:
//     t.Error*, t.Fatal*, t.Fail*, or a call that passes t on, reached before
//     anything that ends the body: a top-level return, a top-level call of
//     panic or os.Exit, or an if with a constant true condition (true, !false)
//     whose body does one of those first (such a test is not a check; the
//     condition may be built from literals, true / false and package-level
//     constants of the same file, with !, &&, || and comparisons; the error
//     says "returns before any failing call at line N").
//     NOT detected: a conditional exit (if os.Getenv("X") == "" { return }), a
//     return inside a loop, switch or select, runtime.Goexit, and a body that
//     never runs because its caller does not call it. A reference
//     outside the Go directories of the row's TS package (Scope) needs a reason
//     in the xpkg column and a "// TS:" comment on that test. A cite row must
//     still find its "// TS:" comment on the test it names;
//   - a "// TS:" comment attaches to nothing (a blank line after it, a floating
//     comment, a trailing end-of-line comment, a site the rule below does not
//     allow: file:line is printed), or its target test fails the content rule
//     (file:line, the directive's test and the rule broken: the row would stay
//     missing, so the porter is told), matches no TS case (the nearest TS titles
//     of that file are printed: the directive must carry the TS title VERBATIM,
//     placeholders such as %s and $name included, not the expanded text of a
//     table row), or a second directive names the same case;
//   - a covered-by-fixture row names a recording or case file that does not
//     hold the case; a replay driver or loader that is not built by a default
//     run or cannot fail; a driver other than the test that replays the
//     recording (fal and azure have their own); a loader that is not the test
//     that replays the file; a loader that does not load the file; a tscases case
//     none of whose expectations the runner evaluates (a snapshot of an
//     expression it does not read, with path snapshots off); or a case the
//     replay does not run: in the suite's Skip list or
//     the loader's skip map, dropped by tsfixture.Run / RunFn, its model skipped
//     by SkipModel, request-only (no LanguageResults, or SkipResults), or listed
//     in tsmap_replay_census.tsv (cases a default run skips, written by
//     `tsmapgen replay-census`, which RUNS the replays; its "#count" header lines
//     record the number of run-skipped cases per suite, and the checker fails when
//     the file holds fewer, so deleting a row alone fails; the file is in
//     pkg/internal/registrylint, so `cichecks appendonly` protects its rows the
//     way it protects the ledger, and a consistent hand edit of the census
//     header, the map row, the allow row and the ledger row together is caught
//     only by that job on a pull request, if it is a required check, see LIMITS
//     below). Fixture rows of
//     lazy-schemas.test.ts and census rows of kind unobservable are not fixture
//     rows: the replay cannot see what they assert;
//   - a not-applicable row is not from the two committed tables: na_paths.tsv (TS
//     path glob, reason code, the docs anchor or Go file that documents the area
//   - the checker only verifies it exists - base names excepted, reason) or
//     na_cases.tsv (case key, reason code, one-sentence reason), or its reason
//     differs from its table row. Whether a case really is not applicable is NOT
//     checked: it is established by hand samples (measured: bridge path rule
//     20/20 and 54/54 applicable, old-report rows 18/20 and 101/106). A reason
//     that is a coverage claim is refused, in both tables, by
//     TestCommittedNaTablesAreWellFormed with the row key: CoverageClaimRe
//     (covered / tested / asserted / exercised / verified + by / in / at, "already
//     has a test", "tests cover", "ported to Go as", "checked / covered
//     elsewhere"), unless negated ("not", "never", "cannot be" just before it).
//     It catches common phrasings only: n/a reasons are checked by hand samples.
//     Such a case is missing until a directive exists;
//   - the append-only tables are violated: every settled row (covered,
//     covered-conditional, fixture, not-applicable) must be in
//     pkg/internal/registrylint/tsmap_ledger.tsv and every ledger key must still
//     be settled; every in-scope TS case must be in tsmap_known_cases.tsv and
//     every known case must still be in the snapshot. Both live under
//     pkg/internal/registrylint/, which `cichecks appendonly` protects against
//     the merge base on pull requests: removing or changing a row needs a commit
//     saying Spec-Change(<file>): <reason>. So in a default pull-request CI a
//     covered case cannot go back to missing, and a case cannot vanish from the
//     snapshot, unseen. LIMITS: protection starts with the first pull request
//     AFTER the one that introduces the tables (its base has none, so that
//     pull request can edit them freely), and holds only if the cichecks
//     appendonly job is a REQUIRED check on pull requests; it does not run on a
//     direct push or a ci/* scratch branch. The infra owner should make it
//     required and set TSMAP_BASE_REF in it;
//   - a missing or error-not-compared row is not in missing_allow.tsv, or an
//     allow row is no longer missing. With TSMAP_BASE_REF set to the merge base
//     the allow list may not hold a key the base's list lacks (extra strength).
//
// error-not-compared is a replayed case that expects an error whose wording the
// replay does not compare; it counts as missing for the gate.
//
// TestSnapshotMatchesPin ties ts_cases.tsv.gz to the hash and case count in
// snapshot_pin.go (Go source the generator never writes).
//
// WHAT THE CHECKER DOES NOT PROVE. It proves the references are real, built,
// not skipped and able to fail. It does not prove that the assertions are the
// right ones, nor that a test asserts the TS case's behaviour: a test can pass
// the content rule and still assert something else. That is what the
// hand-read samples (tsmapgen eval <sample.tsv>) and the mutation job are for.
// It also does not prove, without the TS repository, that the snapshot equals
// the TS tree at PinnedCommit: only a run with TSMAP_TS_REPO set does. The
// ledger and known-cases tables protect the pull-request run, not a direct push.
// Run-time skips are modelled from source or listed in the census; a skip the
// census did not see (a new one) is only found when the census is regenerated,
// or by TestWireCreditMatchesRun: with TSMAP_WIRE_SUMMARY set to the
// $TSWIRE_SUMMARY file of a run of the replay tests, it fails for every
// fixture row credited by a recording none of whose matching tests ran.
//
// How the replay suites are read (wire.go, wire_resolve.go): the wireSuites
// registry, and every tsfixture.RunWire(t, <recording>, <suite>) call, followed
// through identifiers with go/types: a literal path and suite, a suite
// variable assigned once and never changed, a loop over a filepath.Glob of
// recordings, a slice literal of (recording, suite) rows, keyed or positional.
// Each iteration pairs a recording with its own suite. A call the reader cannot
// follow (a helper that builds the suite, a path from the environment, a suite
// that is assigned again or has its address taken) makes WireSuites fail with
// file:line, so no call shape silently loses credit; what a followed suite
// skips (Skip, SkipLanguage, SkipStream, SkipModel, SkipResults, calls the
// replay cannot run) still decides credit entry by entry (WireInfo.NotReplayed).
//
// How a Go test is found for a case (Build, first rule that matches; a rule
// under 95% measured precision does not count as coverage):
//
//  1. cite: a "// TS: <ts test file> :: <describe chain> > <title>" comment line
//     directly above exactly one of these (the TS path may omit the packages/
//     prefix; the chain and title are exactly the chain_title column of the
//     map, with " #2" for a repeated title); anything else is the error
//     "attaches to nothing", with file:line:
//     (a) a top-level func TestXxx or FuzzXxx (kind func);
//     (b) a call <recv>.Run(<name>, <func literal or func value>), where recv is
//     the *testing.T / *testing.B parameter of the enclosing test func or of an
//     enclosing Run func literal, resolved by identifier (wg.Run, cmd.Run and a
//     one-argument Run do not qualify). A string-literal name with a func
//     literal is kind literal-run (the sub-test is cited); any other Run is kind
//     non-literal-run and attaches to the enclosing test func;
//     (c) an element of a composite literal of slice, array or map type (a table
//     row), where the table is declared INSIDE the test func (or is the literal
//     ranged over in place) and the test func ranges over it, matched by
//     identifier, with a body that calls a qualifying Run or a call that can
//     fail the test (kind table-row, attaches to the enclosing test func). Not
//     the table declaration, not an assignment such as want := row{...}, not a
//     table at package level.
//     A trailing end-of-line "// TS:" comment never attaches. A Run nested in an
//     if, a closure or a goroutine qualifies if it satisfies (b): that the
//     branch or closure is reached is NOT proven. Stacked directives above one
//     site are allowed (several TS cases, one Go site), each a different case.
//     Benchmark functions are not indexed (a default run does not run them).
//     The content rule applies to the test func (and to the t.Run body of a
//     literal-run). This is the only prose-free way to port a case; a prose
//     comment ("mirrors TS foo.test.ts") does not count (tsmapgen prose lists
//     them).
//  2. fixture: a TS-wire recording or testdata/tscases entry that the Go replay
//     really runs (see above).
//  3. oldmap:named: a Go test named by the old coverage report that contains the
//     whole title or at least 75% of its words.
//  4. title: a t.Run literal or table name equal to a TS title of 24+ characters
//     that is unique in the TS package, compared NORMALISED (NormLoose: lower
//     case, punctuation and placeholders removed, a leading "should" dropped,
//     words lightly stemmed, so "should produce x" matches "produces x"). Exact
//     comparison would lose 36 rows (more than the 20 allowed), so it is kept.
//
// WHAT A DIRECTIVE PROVES. A directive above a table row, or above a Run that
// is not a literal-name Run with a func literal, proves less than one on a test
// func or on a literal Run: the Go site is the whole test function, and the
// row (or the Run) may not be the one that asserts the behaviour. Such rows are
// marked in the map: the row's go_ref ends in "#row" (table-row) or "#run"
// (non-literal-run), the checker re-derives the marker from the directive, and
// its summary prints the cite rows split by kind (func / literal run /
// non-literal run / table row). Hand samples target the marked rows.
//
// Matching is by NAME inside the test func, with no type resolution: the
// receiver is the identifier declared with type *testing.T / *testing.B, and a
// table is the identifier ranged over. A directive is refused (with file:line)
// when that receiver name is declared again between its parameter and the Run
// (:=, var, or a parameter of another type, within block scope), and when a
// table name is declared more than once in the test func. A custom type that
// has Run and Error methods, held in a variable that is not redeclared, would
// still count.
//
// Idioms the rule refuses, and what to do instead: a table behind a pointer
// (tests := &[]tc{...}, range *tests) or in a struct field (range s.cases):
// declare the table as a local slice, or put the directive above the loop's
// t.Run (kind non-literal-run); a table built by a call (tests := mk()): the
// same; a directive above f.Fuzz(...): put it on the FuzzXxx func; a
// sub-benchmark (b.Run in a Benchmark func): not indexed, cite a test func.
//
// The similarity rule and the name-plus-file rule were removed (measured 83%
// and an unproven bias): a Go test that ports a case but is not found is a
// missing row until its owner adds the "// TS:" comment.
//
// Commands (run from the module root):
//
//	TSMAP_TS_REPO=<ai checkout> go run ./pkg/internal/tsmap/cmd/tsdiff <old> <new>
//	    TS cases added, removed, retitled or moved between two commits,
//	    grouped by Go directory: the work list of the next port.
//	TSMAP_TS_REPO=<ai checkout> go run ./pkg/internal/tsmap/cmd/tsmapgen extract|crosscheck|show
//	go run ./pkg/internal/tsmap/cmd/tsmapgen build [-old <coverage.md>] [-ledger [-reset-ledger]]
//	    -old is needed to keep the oldmap:named rows (without it they go back
//	    to missing); -ledger appends the settled and known keys.
//
// To move the pin: change PinnedCommit, run tsmapgen extract, then build; new
// cases appear as missing rows, which fail until covered or (for the
// release) added to the allow list by hand with the owner's agreement.
//
// To cover a case, add the Go test (naming the TS test file or the TS title
// in its comment or t.Run name, or a covered row with its reference), run
// tsmapgen build, and delete the case's row from missing_allow.tsv.
package tsmap
