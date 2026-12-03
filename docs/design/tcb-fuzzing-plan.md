---
title: "Plan: TCB fuzzing, Phase 1 (v0.22) and Phase 2 (v0.25)"
date: 2026-12-03
status: accepted
stage: DECIDED
planning-actions: none
next: "Task 11: isolate internal/config's TMPDIR so a mutation run of FuzzWorkspacePacks leaves nothing behind; then stamp both documents BUILT"
depends-on:
  - tcb-fuzzing.md
tags: [plan, security, testing, fuzzing, tcb, brokers, confinement, config]
summary: "Hand-off for tcb-fuzzing.md: Task 1 builds the shared scripts/run-fuzz.py runner, the just fuzz recipe and .github/workflows/fuzz-nightly.yml; Tasks 2 to 7 add the Phase 1 (v0.22) broker, confinement, shell-quoting, TOML and workspace-config fuzz targets with checked-in seed corpora (the design's P1.1 to P1.7); Tasks 8 to 10 add the Phase 2 (v0.25) wire-bridge, call-broker HTTP front and approval/framing targets; Task 11 isolates internal/config's TMPDIR so a mutation run leaves nothing behind. No task waits on a question."
---

# Plan: TCB fuzzing, Phase 1 (v0.22) and Phase 2 (v0.25)

**Design:** [`tcb-fuzzing.md`](tcb-fuzzing.md): the target inventory and invariants
([§2](tcb-fuzzing.md#2-target-inventory-and-security-invariants)), the corpora, runner and nightly
workflow ([§3](tcb-fuzzing.md#3-corpora-ci-workflow-and-crash-workflow)), the live-tree seams
([§3.4](tcb-fuzzing.md#34-live-tree-implementation-seams-2026-12-03-audit)) and the acceptance
([§5](tcb-fuzzing.md#5-observable-acceptance)). Decisions [FZ-D1](tcb-fuzzing.md#FZ-D1) to
[FZ-D3](tcb-fuzzing.md#FZ-D3) are settled; do not re-open them.

**Status:** 2026-12-03, written against `a364a8c74`; re-checked at `5c635deb9`. Tasks 1 to 10 are built: Task 1 `bc6b23d10`, Task 2 `dd94497a5`, Task 3 `3e589dbb4`, Task 4 `da3724683`, Task 5 `541da36a4`, Task 6 `86977b6c7`, Task 7 `9a96ab1c2`, Task 8 `94adecc0d`, Task 9 `34a15fb36`, Task 10 `5d51ec27a`. Task 11, added on the re-check, is not built: a 2-second mutation run of every target passed its oracles, but `FuzzWorkspacePacks` left three empty `yolo-config-tests-home-*` directories in the leak gate's TMPDIR, so the [design's §5](tcb-fuzzing.md#5-observable-acceptance) clause that `just fuzz` exits clean does not hold yet.

**Precedence.** The design wins on behavior. The tree wins on fact, for cosmetic drift only. This
file is advice and is the first thing to be wrong. **Stop and report, do not commit**, when: a new
harness finds a real classifier or confinement bypass (that is a security fix with its own failing
test, not a corpus file); a named symbol is gone; the fix needs a file outside the task's paths; or
a gate fails outside the task's scope.

**Terms.** A *fuzz target* is a Go `func FuzzXxx(f *testing.F)`. Its *seed corpus* is the `f.Add`
calls plus the files under `<pkg>/testdata/fuzz/<FuzzXxx>/`, which `go test` replays as ordinary
subtests without `-fuzz`. An *oracle* is the independent check a target asserts on every input,
beyond "did not panic".

## Where the tree differs from the design

Checked against `a364a8c74`:

- **There are more existing targets than the [design's §1.1 table](tcb-fuzzing.md#11-existing-coverage-and-why-it-is-insufficient) lists.** Besides the four packages
  it names, `internal/cgd` (`FuzzCGDParseRequest`) and `internal/macosuser`
  (`FuzzSeatbeltProfileRender`) already have fuzz targets, each with a checked-in
  `testdata/fuzz/` corpus. The design schedules them for Phase 2; they only need to be picked up by
  the runner, which Task 1's discovery does with no extra work. Do not hard-code a count of
  existing targets in a test or a doc; discover them.
- **Workflow actions are pinned to full commit SHAs**, not tags: `.github/workflows/ci.yml` spells
  `actions/checkout@<sha> # v7.0.1`, and `scripts/test-go-packages.py` enforces a SHA pin for
  `actions/upload-artifact`. The new workflow follows the same spelling for every action it uses,
  `actions/cache` included.
- **`normalizeOperations`** is a method, `(Classifier).normalizeOperations` in
  `internal/callbroker/operations.go`, reached through the classifier; Task 4 fuzzes it through
  that entry, not as a free function.
- **`judge`** exists in both `internal/gitbroker/push.go` and `internal/macosuser`; the design means
  the git broker's.

## Map

| Path | Task | Change |
| :--- | :--- | :--- |
| `scripts/run-fuzz.py`, `scripts/test-run-fuzz.py` | 1 | new: discover packages and `Fuzz*` targets, run one `^FuzzName$` per invocation under `scripts/tmp-leak-gate.py`, collect every failure |
| `Justfile` | 1 | `fuzz fuzztime="10s"` recipe; `lint-ci` runs `scripts/test-run-fuzz.py` |
| `.github/workflows/fuzz-nightly.yml` | 1 | new: nightly `schedule` + `workflow_dispatch`, weekly-rotated `$GOCACHE/fuzz` cache (FZ-D1), failure artifact upload |
| `internal/ghbroker/fuzz_test.go`, `internal/ghbroker/testdata/fuzz/FuzzAPIEndpoint/` | 2 | write oracle beside `ghReach`; `FuzzAPIEndpoint` corpus |
| `internal/gitbroker/fuzz_test.go`, `internal/brokerscope/fuzz_test.go`, `internal/{gitbroker,gitproto,brokerscope}/testdata/fuzz/` | 3 | `FuzzTransportAndSSH`, `FuzzEquivalentEndpoint`, `FuzzJudgePush`, `FuzzReadRemotes`; corpora including `FuzzReadCommands` |
| `internal/callbroker/fuzz_test.go`, `internal/callbroker/testdata/fuzz/` | 4 | `FuzzCLIAndHTTPCallPrep`; corpora for it and the two existing targets |
| `internal/paths/fuzz_test.go`, `internal/shquote/fuzz_test.go`, their `testdata/fuzz/` | 5 | `FuzzWorkspaceScopeBreach`, `FuzzGuestRealHome`, `FuzzQuoteJoin` (FZ-D3) |
| `internal/jailcontent/fuzz_test.go`, `internal/packstage/fuzz_test.go`, their `testdata/fuzz/` | 6 | `FuzzConfinedTreeLexical`, `FuzzConfinedTreeResolve`, `FuzzPackStageSymlink` (FZ-D2) |
| `internal/configdoc/fuzz_test.go`, `internal/json5/`, `internal/config/fuzz_test.go`, `internal/packdecl/fuzz_test.go`, `internal/loopholedecl/fuzz_test.go`, their `testdata/fuzz/` | 7 | `FuzzTOMLParse`, `json5.FuzzDecode` oracle + corpus, `FuzzWorkspacePacks`, `FuzzPackTOMLVerdict`, `FuzzLoopholeDecl` |
| `internal/wirebridge/`, `internal/wirebridged/` fuzz tests + corpora | 8 | `FuzzWireBridgeTranslate`, `FuzzViaRoutingAndAllowlist` |
| `internal/callbroker/httpfront_fuzz_test.go` + corpus | 9 | `FuzzHTTPFrontRequest` |
| `internal/approvalqueue/server/`, `internal/frameproto/`, `internal/svcendpoint/` fuzz tests + corpora | 10 | `FuzzApprovalHTTPHandler`, `FuzzFrameAndEndpoint` |
| `internal/config/testmain_test.go`, this plan and the design | 11 | `testtmp.Isolate` in `TestMain` so fuzz workers leave no TMPDIR entries; stamp both docs `BUILT` |

## Rules every harness task follows

- **Assert the invariant from the [design's §2 row](tcb-fuzzing.md#2-target-inventory-and-security-invariants)**, never panic-freedom alone. Prefer an
  independent oracle written in the test (as `ghReach` is) over re-calling the code under test.
- **Pure Go inside `f.Fuzz`.** No `gh`, `ssh`, `git` or `bash` processes, no network.
- **Leave nothing in TMPDIR.** A target that needs a real tree builds at most 8 entries per
  iteration and removes it explicitly at the end of the iteration (FZ-D2). Pin `HOME` or other
  process env once with `f.Setenv` outside `f.Fuzz`.
- **Read only the package's own `testdata/fuzz/`** (or `packload.EmbeddedFS()`), so
  `scripts/completion-readers.json` gains no cross-package reader.
- **Seed corpora are small and minimized**: 5 to 25 files per target, each covering a named edge
  case from the design's attack-vector column. Write them in Go's corpus format
  (`go test fuzz v1` header).
- **Each task proves its targets twice**: the seed replay under the leak gate, and a short mutation
  run through the shared runner. A bypass the mutation run finds is a stop (see Precedence).

## Tasks

### Task 1: Shared fuzz runner, just fuzz recipe and nightly workflow

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Paths:** `Justfile`
- **Creates:** `scripts/run-fuzz.py`, `scripts/test-run-fuzz.py`, `.github/workflows/fuzz-nightly.yml`
- **Verify:** `python3 scripts/test-run-fuzz.py && just fuzz fuzztime=2s`
- **Criteria:**
  - **c1:** `scripts/run-fuzz.py` discovers packages through `scripts/go_packages.py` and targets by filtering `go test -short -list '^Fuzz' <pkg>` to lines matching `^Fuzz`, runs `go test -short -timeout=30m -run='^$' -fuzz='^<Target>$' -fuzztime=<t> <pkg>` once per target under `scripts/tmp-leak-gate.py`, continues past a failing target, exits nonzero naming every failed target, and accepts repeatable `--pkg` and `--fuzztime`.
  - **c2:** `scripts/test-run-fuzz.py` proves, without running a real fuzz loop, that a package with two targets yields two separate `^Name$` invocations, that a failing target does not stop the others, and that the exit status reflects any failure; `just lint-ci` runs it.
  - **c3:** The `Justfile` has `fuzz fuzztime="10s"` calling the runner, separate from `check-ci`; `just fuzz fuzztime=2s` runs every existing `Fuzz*` target and exits 0.
  - **c4:** `.github/workflows/fuzz-nightly.yml` runs on a nightly `schedule` and on `workflow_dispatch` with a `fuzztime` input defaulting to `60s`, uses `go-version-file: go.mod`, pins every action to a full commit SHA as `ci.yml` does, restores and saves `$GOCACHE/fuzz` with a weekly-rotated key and a prior-week restore key (FZ-D1), runs `python3 scripts/run-fuzz.py --fuzztime "${FUZZTIME}"`, and on failure uploads `**/testdata/fuzz/**` with `retention-days: 14`.

### Task 2: GitHub CLI broker write oracle

- **Seat:** build
- **After:** 1
- **Waits on questions:** none
- **Paths:** `internal/ghbroker/fuzz_test.go`, `internal/ghbroker/testdata/fuzz/`
- **Creates:** `internal/ghbroker/testdata/fuzz/FuzzAPIEndpoint/`
- **Verify:** `python3 scripts/tmp-leak-gate.py go test -short -timeout=2m ./internal/ghbroker && python3 scripts/run-fuzz.py --pkg ./internal/ghbroker --fuzztime 5s`
- **Criteria:**
  - **c1:** An independent `ghWrites(argv)` oracle beside `ghReach` classifies mutating subcommands, `issue develop` without `--list`, and `gh api` calls with a non-`GET`/`HEAD` method or with `-f`/`-F`/`--field`/`--raw-field`/`--input` and no `GET`/`HEAD` method as writes.
  - **c2:** `FuzzClassify` and `FuzzAPIEndpoint` fail whenever a decision is `OutcomeStanding` under a read-only scope (`SetReadOnly`) while `ghWrites` reports a write, and keep asserting `Argv == nil` with a non-empty reason on refused and out-of-scope outcomes.
  - **c3:** `internal/ghbroker/testdata/fuzz/FuzzAPIEndpoint/` holds a minimized corpus covering flag bundling, `--` terminators, `-X`/`--method` spellings, implicit-write fields and `%2e%2e`/`\` path climbs, and `FuzzClassify`'s corpus gains the write-shaped cases.

### Task 3: Git broker, pkt-line and remotes fuzzers

- **Seat:** build
- **After:** 1
- **Waits on questions:** none
- **Creates:** `internal/gitbroker/fuzz_test.go`, `internal/brokerscope/fuzz_test.go`, `internal/gitbroker/testdata/fuzz/`, `internal/gitproto/testdata/fuzz/`, `internal/brokerscope/testdata/fuzz/`
- **Verify:** `python3 scripts/tmp-leak-gate.py go test -short -timeout=2m ./internal/gitbroker ./internal/gitproto ./internal/brokerscope && python3 scripts/run-fuzz.py --pkg ./internal/gitbroker --pkg ./internal/gitproto --pkg ./internal/brokerscope --fuzztime 5s`
- **Criteria:**
  - **c1:** `FuzzTransportAndSSH` (package `gitbroker`) asserts that `gitproto.Identity`, `transportOf` and `splitSSH` reject `%`-escapes, queries, fragments, `ext::`/`fd::` and non-SSH/HTTPS schemes, and that `sshArgv` never places a `-`-prefixed host, user or path before `--`.
  - **c2:** `FuzzEquivalentEndpoint` asserts `equivalentEndpoint` never equates endpoints that differ in host, port or user, or that differ by a `..` segment.
  - **c3:** `FuzzJudgePush` asserts the git broker's `judge` refuses every ref outside `refs/heads/` and `refs/tags/` and refuses the whole push when any one ref is refused.
  - **c4:** `FuzzReadRemotes` (package `brokerscope`) builds a bounded `.git` tree per iteration (at most 8 entries, removed at the end of the iteration) and asserts `ReadAllRemotes`/`worktreeConfig` never follow a symlink or resolve outside `commondir`.
  - **c5:** Every target in this task, and the existing `FuzzReadCommands`, has a minimized checked-in corpus under its package's `testdata/fuzz/`.

### Task 4: Pack call-broker CLI and HTTP preparation fuzzer

- **Seat:** build
- **After:** 1
- **Waits on questions:** none
- **Creates:** `internal/callbroker/fuzz_test.go`, `internal/callbroker/testdata/fuzz/`
- **Verify:** `python3 scripts/tmp-leak-gate.py go test -short -timeout=2m ./internal/callbroker && python3 scripts/run-fuzz.py --pkg ./internal/callbroker --fuzztime 5s`
- **Criteria:**
  - **c1:** `FuzzCLIAndHTTPCallPrep` asserts that blocked headers (`Host`, `Authorization`, `Cookie`, `Yolo-*`, in any case) never survive `prepareHTTPCall`, and that `validateHTTPFields` rejects NUL, CR, LF, opaque or absolute URLs and paths containing `?` or `#`.
  - **c2:** It asserts that `validateHTTPBrokerFrame` rejects duplicate keys at any nesting depth, including case-folded duplicates, and that operations accepted through `(Classifier).normalizeOperations` never name an undeclared cell or leave an approved root.
  - **c3:** `FuzzCLIAndHTTPCallPrep`, `FuzzScopedClassificationStrictJSON` and `FuzzHTTPScopedClassificationShape` each have a minimized checked-in corpus under `internal/callbroker/testdata/fuzz/`.

### Task 5: Workspace scope and shell quoting fuzzers

- **Seat:** build
- **After:** 1
- **Waits on questions:** none
- **Creates:** `internal/paths/fuzz_test.go`, `internal/paths/testdata/fuzz/`, `internal/shquote/fuzz_test.go`, `internal/shquote/testdata/fuzz/`
- **Verify:** `python3 scripts/tmp-leak-gate.py go test -short -timeout=2m ./internal/paths ./internal/shquote && python3 scripts/run-fuzz.py --pkg ./internal/paths --pkg ./internal/shquote --fuzztime 5s`
- **Criteria:**
  - **c1:** `FuzzWorkspaceScopeBreach` pins a fixture `HOME` once with `f.Setenv` outside `f.Fuzz` and asserts `WorkspaceScopeBreach` never returns nil for a lexically cleaned input equal to or containing `$HOME`, `~/.config/yolo-jail` or `~/.local/share/yolo-jail`, or inside the latter two outside the captures store.
  - **c2:** The same target asserts `WritableSourceScopeBreach` and `WorkspaceScopeBreachUnder` never grant the captures-store exemption.
  - **c3:** `FuzzGuestRealHome` asserts `GuestRealHome` ignores a `YOLO_DARWIN_REAL_HOME` that is not absolute, not a directory, or not owned by the current UID, and leaves nothing in TMPDIR.
  - **c4:** `FuzzQuoteJoin` keeps `Quote`/`Join` infallible (FZ-D3): for NUL-free inputs an independent pure-Go POSIX tokenizer in the test parses `Join(args)` back to `args` byte for byte; for NUL-containing inputs it asserts no panic and single-quote wrapping; output never leaves unquoted whitespace or shell metacharacters.
  - **c5:** Each target has a minimized checked-in corpus under its package's `testdata/fuzz/`.

### Task 6: Confined tree and pack-stage symlink fuzzers

- **Seat:** build
- **After:** 1
- **Waits on questions:** none
- **Creates:** `internal/jailcontent/fuzz_test.go`, `internal/jailcontent/testdata/fuzz/`, `internal/packstage/fuzz_test.go`, `internal/packstage/testdata/fuzz/`
- **Verify:** `python3 scripts/tmp-leak-gate.py go test -short -timeout=2m ./internal/jailcontent ./internal/packstage && python3 scripts/run-fuzz.py --pkg ./internal/jailcontent --pkg ./internal/packstage --fuzztime 5s`
- **Criteria:**
  - **c1:** `FuzzConfinedTreeLexical` fuzzes the pure steps (`underSpelling`, `excluded`) with no filesystem access and asserts no accepted spelling escapes the root or enters `.git`, `.yolo` or a per-side directory.
  - **c2:** `FuzzConfinedTreeResolve` builds at most 8 entries per iteration, removes them at the end of the iteration, and asserts `confinedTree.resolve`/`resolveEntry` never return a real path outside the root or inside `.git`, `.yolo` or a per-side directory, and report outside targets as escapes without reading them (FZ-D2).
  - **c3:** `FuzzPackStageSymlink` asserts dangling links and outside targets never pass `targetInsideRoot`, and fuzzes `Matches` lexically.
  - **c4:** Each target has a minimized checked-in corpus under its package's `testdata/fuzz/`, and the package tests leave nothing in TMPDIR.

### Task 7: TOML, JSON5, workspace packs, pack manifest and loophole manifest fuzzers

- **Seat:** build
- **After:** 1
- **Waits on questions:** none
- **Paths:** `internal/json5/fuzz_test.go`
- **Creates:** `internal/configdoc/fuzz_test.go`, `internal/configdoc/testdata/fuzz/`, `internal/json5/testdata/fuzz/`, `internal/config/fuzz_test.go`, `internal/config/testdata/fuzz/`, `internal/packdecl/fuzz_test.go`, `internal/packdecl/testdata/fuzz/`, `internal/loopholedecl/fuzz_test.go`, `internal/loopholedecl/testdata/fuzz/`
- **Verify:** `python3 scripts/tmp-leak-gate.py go test -short -timeout=5m ./internal/configdoc ./internal/tomlx ./internal/json5 ./internal/packdecl ./internal/loopholedecl ./internal/config && python3 scripts/run-fuzz.py --pkg ./internal/configdoc --pkg ./internal/json5 --pkg ./internal/packdecl --pkg ./internal/loopholedecl --pkg ./internal/config --fuzztime 5s`
- **Criteria:**
  - **c1:** `FuzzTOMLParse` (package `configdoc`) asserts `tomlx.Decode` and `tomlx.DecodeOrdered` agree on success and on decoded values, and that every span in `configdoc.Index`'s tables satisfies `0 <= Start <= End <= len(data)`.
  - **c2:** `json5.FuzzDecode` gains an oracle beyond panic-freedom (decoded output re-encodes and decodes to the same value) and a checked-in corpus.
  - **c3:** `FuzzWorkspacePacks` drives `EvaluateWorkspacePacks` in memory with explicit embedded pack names and asserts it never admits a non-bare, unshipped, vetoed or `CheckWorkspaceAdmission`-failing pack, including through transitive `needs`, and that `validateWorkspacePacksPolicy` refuses a workspace-scope `workspace_packs`.
  - **c4:** `FuzzPackTOMLVerdict` asserts `packdecl.DecodeTOML` refuses unknown kinds and hooks and that `DecodeTOMLTolerant` never accepts what `CheckWorkspaceAdmission` then admits when strict decoding refused it.
  - **c5:** `FuzzLoopholeDecl` asserts `loopholedecl.Decode` and `DecodeTolerant` always reject `publishes: "endpoint"`, `jail_env`, `host_daemon.scope = "host"` and an absolute `requires.file_exists`.
  - **c6:** Each target has a minimized checked-in corpus under its package's `testdata/fuzz/`, read with no cross-package disk read (no new `scripts/completion-readers.json` entry).
  - **c7:** With Tasks 1 to 7 landed, `just fuzz fuzztime=5s` runs every Phase 1 target and exits 0, and `just check-ci` passes with nothing left in TMPDIR.

### Task 8: Wire-bridge translation and routing fuzzers

- **Seat:** build
- **After:** 7
- **Waits on questions:** none
- **Creates:** `internal/wirebridge/fuzz_test.go`, `internal/wirebridge/testdata/fuzz/`, `internal/wirebridged/fuzz_test.go`, `internal/wirebridged/testdata/fuzz/`
- **Verify:** `python3 scripts/tmp-leak-gate.py go test -short -timeout=2m ./internal/wirebridge ./internal/wirebridged && python3 scripts/run-fuzz.py --pkg ./internal/wirebridge --pkg ./internal/wirebridged --fuzztime 5s`
- **Criteria:**
  - **c1:** `FuzzWireBridgeTranslate` asserts `TranslateRequestWith` and `TranslateResponsesRequest` drop unmapped fields and never emit `strict`, and that SSE chunk translation never panics.
  - **c2:** `FuzzViaRoutingAndAllowlist` asserts `canonicalViaTail` rejects every path whose `path.Clean` differs or that contains a decoded `?` or `#`, `requestModel` rejects case-folded duplicate `model` keys, and `viaMux` answers 404 for an unknown `/agent/` prefix.
  - **c3:** Each target has a minimized checked-in corpus under its package's `testdata/fuzz/`.

### Task 9: Call-broker HTTP front fuzzer

- **Seat:** build
- **After:** 7
- **Waits on questions:** none
- **Creates:** `internal/callbroker/httpfront_fuzz_test.go`, `internal/callbroker/testdata/fuzz/FuzzHTTPFrontRequest/`
- **Verify:** `python3 scripts/tmp-leak-gate.py go test -short -timeout=2m ./internal/callbroker && python3 scripts/run-fuzz.py --pkg ./internal/callbroker --fuzztime 5s`
- **Criteria:**
  - **c1:** `FuzzHTTPFrontRequest` drives `HTTPFront.ServeHTTP` in process and asserts a request without exactly one valid caller token in the declared header or prefix gets 401 before any upstream call is made.
  - **c2:** It asserts `tokenOutsideField` finds a caller token hidden in malformed `%XX` or `+` escapes, the `Host`, other headers, trailers or the body, and that `CONNECT`, `PRI`, absolute-form targets and trailers always fail closed.
  - **c3:** `internal/callbroker/testdata/fuzz/FuzzHTTPFrontRequest/` holds a minimized checked-in corpus.

### Task 10: Approval server, frame and endpoint fuzzers

- **Seat:** build
- **After:** 7
- **Waits on questions:** none
- **Creates:** `internal/approvalqueue/server/fuzz_test.go`, `internal/approvalqueue/server/testdata/fuzz/`, `internal/frameproto/fuzz_test.go`, `internal/frameproto/testdata/fuzz/`, `internal/svcendpoint/fuzz_test.go`, `internal/svcendpoint/testdata/fuzz/`
- **Verify:** `python3 scripts/tmp-leak-gate.py go test -short -timeout=2m ./internal/approvalqueue/server ./internal/frameproto ./internal/svcendpoint && python3 scripts/run-fuzz.py --pkg ./internal/approvalqueue/server --pkg ./internal/frameproto --pkg ./internal/svcendpoint --fuzztime 5s`
- **Criteria:**
  - **c1:** `FuzzApprovalHTTPHandler` asserts that a non-loopback `Host`, a cross-origin `Sec-Fetch-Site` or a missing `Bearer` token never reaches `/api/state` or `/api/stream`, and that an exchange code is never accepted twice.
  - **c2:** `FuzzFrameAndEndpoint` asserts `ReadRequestBytesBounded` and `ReadFrameBounded` reject an oversized length prefix before allocating it, and that `svcendpoint.Parse` and `ReadPreamble` accept only exactly three fields with a valid DER certificate and a valid token.
  - **c3:** Each target has a minimized checked-in corpus under its package's `testdata/fuzz/`, and with Tasks 8 to 10 landed `just fuzz fuzztime=5s` runs every Phase 2 target, including the existing `FuzzCGDParseRequest` and `FuzzSeatbeltProfileRender`, with no workflow edit.

### Task 11: Isolate internal/config's TMPDIR so mutation fuzzing leaves nothing behind

- **Seat:** build
- **After:** 10
- **Waits on questions:** none
- **Paths:** `internal/config/testmain_test.go`, `docs/design/tcb-fuzzing.md`, `docs/design/tcb-fuzzing-plan.md`
- **Why:** under `-fuzz`, `go test` starts fuzz worker processes from the same test binary. Each
  worker runs `TestMain`, which makes a `yolo-config-tests-home-*` directory with `os.MkdirTemp`,
  and the coordinator stops the workers when `-fuzztime` ends, so the `os.RemoveAll(home)` after
  `m.Run()` never runs in them. Measured 2026-12-03 at `5c635deb9`:
  `python3 scripts/tmp-leak-gate.py go test -short -timeout=5m -run '^FuzzWorkspacePacks$' -fuzz '^FuzzWorkspacePacks$' -fuzztime 2s ./internal/config`
  passed the target and then failed the leak gate on three such directories. Every other target
  passed the same command with no leak. Seed replay (`just test-fast`) is not affected; only a
  mutation run is, which is what `just fuzz` and `fuzz-nightly.yml` do.
- **Change:** use the existing remedy, as `internal/cli/check/testmain_test.go` does: call
  `release := testtmp.Isolate()` at the start of `TestMain` (before `testsupport.UsePhysicalTempDir()`,
  so the physical-path resolution applies to the private TMPDIR), end with `os.Exit(release(code))`,
  and pin the call with `func TestThisPackageIsolatesTMPDIR(t *testing.T) { testtmp.RequireIsolated(t) }`.
  Keep the existing `os.RemoveAll(home)`.
- **Verify:** `python3 scripts/tmp-leak-gate.py go test -short -timeout=5m -run '^FuzzWorkspacePacks$' -fuzz '^FuzzWorkspacePacks$' -fuzztime 5s ./internal/config`,
  then `python3 scripts/tmp-leak-gate.py go test -short -count=1 -timeout=10m ./internal/config`. In a tillr
  lane, a whole-package `go test` and `scripts/run-fuzz.py` (which passes `-run='^$'`) are refused by the
  lane's test shim; narrow `-run` to the target as above, and leave the full `just fuzz` run to a
  checkout outside the lane.
- **Criteria:**
  - **c1:** A mutation run of `FuzzWorkspacePacks` under `scripts/tmp-leak-gate.py` passes and leaves nothing in TMPDIR.
  - **c2:** `TestThisPackageIsolatesTMPDIR` in `internal/config` fails if `TestMain` stops calling `testtmp.Isolate`.
  - **c3:** In the same commit, `docs/design/tcb-fuzzing.md` and this plan move to `stage: BUILT`, each with a status line naming the commit and the measurement (the 2-second mutation run of every target, now leak-free) and stating that `fuzz-nightly.yml` has not yet been watched running in CI; the design's Decision Ledger `Built` column names `bc6b23d10` for FZ-D1, `86977b6c7` for FZ-D2 and `541da36a4` for FZ-D3.
