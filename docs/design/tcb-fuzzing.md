---
title: "TCB fuzzing — property-based testing of untrusted inputs and security classifiers"
date: 2026-12-03
status: accepted
stage: DECIDED
next: "Task 11 of tcb-fuzzing-plan.md (internal/config TMPDIR isolation so FuzzWorkspacePacks mutation runs leave nothing behind), then stamp BUILT; FZ-D1–FZ-D3 stay reversible by the owner"
tags: [security, testing, fuzzing, tcb, brokers, confinement, config, v0.22]
summary: "Expands yolo-jail's six existing testing.F harnesses into systematic Trusted Computing Base (TCB) fuzzing across two phases: v0.22 covers broker boundary classifiers (ghbroker, gitbroker/gitproto/brokerscope, callbroker), confinement and shell quoting (paths, jailcontent, packstage, shquote), and untrusted TOML/pack/loophole inputs; v0.25 covers loopback HTTP, wire-bridge, and approval-queue parsers. Each harness asserts security invariants rather than panic freedom alone, replays checked-in testdata/fuzz/ corpora in every just test-fast run, and feeds a nightly CI fuzz workflow with weekly-rotated $GOCACHE/fuzz caching (FZ-D1), pure-lexical plus bounded real-FD confinement targets (FZ-D2), and shlex-compatible NUL handling (FZ-D3). Designer decisions FZ-D1–FZ-D3 (2026-12-03) are reversible by the owner; audited against the live tree with a concrete Phase 1 implementation plan (P1.1–P1.7)."
vantage:
  status-chip: true
---

# TCB fuzzing — property-based testing of untrusted inputs and security classifiers

**Status:** DECIDED, 2026-12-03 (audited at `b1718bd46`; re-checked at `5c635deb9`). Every Phase 1 and Phase 2 target in [§2](#2-target-inventory-and-security-invariants) now exists with a checked-in `testdata/fuzz/` corpus, and `scripts/run-fuzz.py`, `just fuzz` and `.github/workflows/fuzz-nightly.yml` are in the tree: Tasks 1 to 10 of [tcb-fuzzing-plan.md](tcb-fuzzing-plan.md) are built. One [§5](#5-observable-acceptance) clause is not met: a 2-second mutation run of `FuzzWorkspacePacks` leaves empty `yolo-config-tests-home-*` directories in TMPDIR, so `just fuzz` does not exit clean; the plan's Task 11 fixes it. `fuzz-nightly.yml` has no recorded run yet. Sections 1.1 and 3.4 describe the tree as audited before the build. [OQ-FZ1](#OQ-FZ1)–[OQ-FZ3](#OQ-FZ3) are settled 2026-12-03 as designer decisions [FZ-D1](#FZ-D1)–[FZ-D3](#FZ-D3) (reversible by the owner).

> **In short.** Use Go's built-in `testing.F` to hammer every parser and classifier sitting on a host trust boundary with security-invariant oracles, commit crash inputs as permanent `testdata/fuzz/` regression cases run by `just test-fast`, and run time-bounded `-fuzztime` mutation loops nightly in CI.

**Why it matters.** Jail-side agents, cloned repositories, third-party packs, and local HTTP callers feed untrusted bytes directly into host-privileged parsers. Unit tests check examples developers thought of; coverage-guided fuzzing finds parser-differential, encoding, traversal, and type-confusion bypasses continuously at almost zero maintenance cost.

**Needs your ruling:** None. Every question is settled ([Decision Ledger](#7-decision-ledger)); [FZ-D1](#FZ-D1)–[FZ-D3](#FZ-D3) are designer decisions that the owner may overturn.

**Reads with:** [boundary-broker.md](boundary-broker.md#BB-D62) (`FuzzClassify` origin), [../reference/workspace-packs.md](../reference/workspace-packs.md#WP-D1) (workspace verdict rules), [security-audit-and-operating-principles.md](security-audit-and-operating-principles.md#SA-D2) (`v0.25` TCB fuzzers unified on this workflow), [../reference/git-broker.md](../reference/git-broker.md) (SSH/HTTPS remote and pkt-line protocol boundaries), and [../reference/loophole-transport.md](../reference/loophole-transport.md) (loopback-TLS framing and endpoint files).

---

## 1. Verdict and what exists today

### 1.1 Existing coverage and why it is insufficient

Fuzzing is not starting from zero, so new work extends rather than duplicates four packages:

| What already exists | What it checks today | Gap this design closes |
| :--- | :--- | :--- |
| `internal/ghbroker/fuzz_test.go` (`FuzzClassify`, `FuzzAPIEndpoint`) + 5 files in `internal/ghbroker/testdata/fuzz/FuzzClassify/` | `ghReach` oracle checks repo scope, `..`/`%2F` climbs, and host-file flags (`BB-D62`) | Does **not** assert read-only vs. write separation (`SetReadOnly` vs. `SetReadWrite`); `FuzzAPIEndpoint` lacks a checked-in corpus |
| `internal/gitproto/fuzz_test.go` (`FuzzReadCommands`) | Pkt-line receive-pack OID format, ref control bytes, and `WriteCommands` round-trip | No `testdata/fuzz/` seeds; `gitproto.Identity`, `internal/gitbroker` URL/SSH/push policy, and `internal/brokerscope` lack harnesses |
| `internal/callbroker/scopedclassification_fuzz_test.go` (`FuzzScopedClassificationStrictJSON`, `FuzzHTTPScopedClassificationShape`) | Strict JSON decoding, duplicate-key rejection, and schema checks on pack classifier answers | No `testdata/fuzz/` seeds; CLI/HTTP ingress (`prepareHTTPCall`, `validateHTTPFields`, `validateHTTPBrokerFrame`, `HTTPFront`) is unfuzzed |
| `internal/json5/fuzz_test.go` (`FuzzDecode`) | Panic-freedom on arbitrary bytes | No `testdata/fuzz/` seeds; TOML, `yolo-jail.toml`, `pack.toml`, `loophole.toml`, and confinement paths have zero fuzz coverage |
| `Justfile` (`test-fast`, `check-ci`) and `.github/workflows/ci.yml` | Runs all `Fuzz*` seed corpora deterministically during `go test -short ./...` under `scripts/tmp-leak-gate.py` | No local smoke recipe or scheduled CI job ever invokes `-fuzz` to mutate beyond checked-in seeds |

### 1.2 Principles

- **Assert boundary invariants, never panic-freedom alone.** A parser that stops crashing while misclassifying a write as `read-only` or admitting `$HOME` fails silently. Every harness checks explicit security properties or an independent oracle (following `ghbroker`'s `ghReach`).
- **Keep fuzz loops pure Go and fast.** Harnesses run in-process without shelling out to `gh`, `ssh`, or `bash` inside `f.Fuzz` (matching `internal/callbroker/scopedclassification_fuzz_test.go`), and clean any per-iteration scratch directory immediately so `scripts/tmp-leak-gate.py` never fails.
- **Deterministic PR gates, scheduled mutation fuzzing.** `just check-ci` replays checked-in `testdata/fuzz/` seeds in milliseconds and never invokes `-fuzz`. Nightly CI discovers every `Fuzz*` target dynamically via `go test -list '^Fuzz'` so new targets join automatically.

---

## 2. Target inventory and security invariants

### 2.1 Phase 1 (`v0.22`): Brokers, confinement, and workspace inputs

| Area & package | Target functions / entrypoints | Attack vectors | Required invariant(s) asserted by `Fuzz*` |
| :--- | :--- | :--- | :--- |
| **GitHub CLI broker** (`internal/ghbroker`) | Extend `FuzzClassify`, `FuzzAPIEndpoint` (`Classify`, `parseArgv`, `apiScope`) | Flag smuggling, `--` terminators, short-flag bundling (`-cw`, `-R=`), flags before subcommand, aliases, `%2e%2e`/`\` REST traversal | Existing `ghReach` scope oracle **plus** a write oracle: mutation subcommands (`pr merge`, `issue create`, `secret set`, etc.) and implicit-write `gh api` calls (`-X POST/PATCH/DELETE`, `-f`/`-F`/`--input` without `-X GET`) never return `OutcomeStanding` / `SetReadOnly`; rejected calls carry `Argv == nil` |
| **Git broker & scope** (`internal/gitbroker`, `internal/gitproto`, `internal/brokerscope`) | New `FuzzTransportAndSSH` (`gitproto.Identity`, `transportOf`, `splitSSH`, `sshArgv`), `FuzzEquivalentEndpoint` (`equivalentEndpoint`), `FuzzReadRemotes` (`ReadAllRemotes`, `worktreeConfig`), `FuzzJudgePush` (`judge`) | Note: `git` runs in-jail via `git-remote-yolo` rather than host CLI argv parsing; untrusted inputs are remote URLs, `.git/config` worktree pointers, and pkt-line refs: `-`-prefixed hosts/users/paths, `ext::`/`fd::` helpers, `%`-escapes, IPv6 brackets, symlinks | `sshArgv` never emits un-terminated options (`-`-prefixed host/user/path before `--`); `Identity`/`transportOf`/`splitSSH` reject `%`-escapes, queries, fragments, non-SSH/HTTPS schemes, and `ext::`; `equivalentEndpoint` never equates distinct hosts, ports, users, or `..` segments; `judge` rejects refs outside `refs/heads/` and `refs/tags/` and fails the entire push if any ref is refused; `worktreeConfig` never follows symlinks or resolves outside `commondir` |
| **Pack call-broker** (`internal/callbroker`) | Keep existing JSON targets; add `FuzzCLIAndHTTPCallPrep` (`prepareHTTPCall`, `validateHTTPFields`, `validateHTTPBrokerFrame`, `normalizeOperations`) | Duplicate/case-folded JSON keys (`encoding/json` vs. `rejectDuplicateJSONFields`), blocked headers (`Host`, `Authorization`, `Cookie`, `Yolo-*`), CR/LF/NUL injection, undeclared cells/roots | Duplicate keys at any nesting fail; blocked headers never survive `prepareHTTPCall`; `validateHTTPFields` rejects NUL, CR/LF, opaque/absolute URLs, and paths containing `?`/`#`; validated operations never name undeclared cells or leave approved roots |
| **Workspace scope** (`internal/paths`) | `FuzzWorkspaceScopeBreach` (`WorkspaceScopeBreach`, `WritableSourceScopeBreach`, `GuestRealHome`) | `..`, trailing slashes, NUL bytes, symlinked `$HOME`, capture-store exemption smuggling, spoofed `YOLO_DARWIN_REAL_HOME` | `WorkspaceScopeBreach` never returns `nil` when resolved input equals/contains `$HOME`, `~/.config/yolo-jail`, or `~/.local/share/yolo-jail` (or sits inside the latter two outside `CapturesDir`); `WritableSourceScopeBreach` never grants the capture-store exemption; `GuestRealHome` ignores non-absolute, non-dir, or non-UID-owned paths |
| **Confined tree & pack stage** (`internal/jailcontent`, `internal/packstage`) | `FuzzConfinedTreeLexical` (`underSpelling`, `excluded`, pure lexical steps) + bounded `FuzzConfinedTreeResolve` (`confinedTree.resolve`, `resolveEntry`, `<= 8` entries per iteration with explicit cleanup), `FuzzPackStageSymlink` (`targetInsideRoot`, `Matches`) ([FZ-D2](#FZ-D2)) | Escaping symlinks, `Aliases` prefix ambiguity, `..` climbs after links, `> maxLinkHops` loops, `.git`/`.yolo`/per-side bypasses, NULs, `node_modules` | Resolved real path never escapes root or enters `.git`/`.yolo`/per-side; outside targets return `resolvedEscapes` without host `lstat`; dangling links and outside targets never pass `targetInsideRoot` |
| **Shell quoting** (`internal/shquote`) | `FuzzQuoteJoin` (`Quote`, `Join`) ([FZ-D3](#FZ-D3)) | Quotes, `$()`, backticks, newlines, globbing, non-ASCII runes (`\w` ASCII rule), empty strings, NUL bytes | Keep `Quote`/`Join` infallible (`shlex.quote`/`shlex.join` parity); independent pure-Go POSIX shell tokenizer parses `Join(args)` back to the exact `args` slice byte-for-byte over NUL-free inputs, and NUL-containing inputs never panic and stay single-quoted; output never leaves unquoted whitespace or shell metacharacters; NUL rejection is asserted at TCB caller boundaries |
| **TOML & JSON5** (`internal/tomlx`, `internal/configdoc`, `internal/json5`) | `FuzzTOMLParse` (`tomlx.Decode`, `DecodeOrdered`, `configdoc.Parse`), extend `json5.FuzzDecode` | Deeply nested inline tables, invalid UTF-8, duplicate keys, float/date edge cases, malformed spans | Zero panics; `tomlx.Decode` and `DecodeOrdered` agree on success/error and key values; `configdoc.Index` byte spans stay within `0..len(data)` |
| **Workspace config & verdicts** (`internal/config`, `internal/packdecl`, `internal/loopholedecl`) | `FuzzWorkspacePacks` (`EvaluateWorkspacePacks`, `validateWorkspacePacksPolicy`, `ReadWorkspacePackRefs`), `FuzzPackTOMLVerdict` (`DecodeTOML`, `DecodeTOMLTolerant`, `CheckWorkspaceAdmission`), `FuzzLoopholeDecl` (`Decode`, `DecodeTolerant`, `looksLikeTOML`) | Non-bare names (`../`, `file://`, `git+`, `~`, `:`, `\x00`), object entries, workspace `workspace_packs`, unknown kinds/hooks, `provider_keys` pointer writes, banned loophole keys | `EvaluateWorkspacePacks` never emits `WorkspacePackAdmitted` for non-bare, unshipped, vetoed, or `CheckWorkspaceAdmission`-failing packs (including transitive `needs`); `validateWorkspacePacksPolicy` refuses workspace-scope `workspace_packs`; `DecodeTOML` refuses unknown kinds/hooks; `loopholedecl.Decode` always rejects `publishes: "endpoint"`, `jail_env`, `host_daemon.scope = "host"`, and absolute `requires.file_exists` |

### 2.2 Phase 2 (`v0.25`): Loopback HTTP, wire-bridge, and approval parsers

| Area & package | Target functions / entrypoints | Attack vectors | Required invariant(s) asserted by `Fuzz*` |
| :--- | :--- | :--- | :--- |
| **Wire-bridge translation & gateway** (`internal/wirebridge`, `internal/wirebridged`) | `FuzzWireBridgeTranslate` (`TranslateRequestWith`, `TranslateResponsesRequest`, SSE `Chunk`), `FuzzViaRoutingAndAllowlist` (`viaMux.ServeHTTP`, `canonicalViaTail`, `requestModel`, `parseInvokePath`) | Path dot-segments/encoded `?`/`#` routing to wrong upstream wire, duplicate case-folded `model` keys (`"model"` + `"Model"`), `strict: true` / `thinking` / `reasoning_effort` smuggling | `canonicalViaTail` rejects every path whose `path.Clean` differs or contains decoded `?`/`#`; `requestModel` never accepts duplicate case-folded `model` keys; `TranslateRequestWith` drops unmapped fields and never emits `strict`; `viaMux` returns 404 for unknown `/agent/` prefixes |
| **Call-broker HTTP front** (`internal/callbroker`) | `FuzzHTTPFrontRequest` (`HTTPFront.ServeHTTP`, `tokenOutsideField`, `lenientUnescape`) | Token leaked in malformed `%XX`/`+` query, `Host`, trailers, headers, or body; `CONNECT`/`PRI`; absolute-form targets; oversized header budgets | `tokenOutsideField` detects caller tokens across malformed escapes; requests lacking single exact `Header`/`Prefix` token return 401 before touching `callHost`; `CONNECT`/`PRI`/absolute URLs/trailers always fail closed |
| **Approval web server & transport framing** (`internal/approvalqueue/server`, `internal/frameproto`, `internal/svcendpoint`) | `FuzzApprovalHTTPHandler` (`Server.Handler`, `Auth.ExchangeResult`), `FuzzFrameAndEndpoint` (`ReadRequestBytesBounded`, `ReadFrameBounded`, `svcendpoint.Parse`, `ReadPreamble`) | `Host` spoofing, missing/cross-origin `Origin`/`Sec-Fetch-Site`, code-reuse race, huge 4-byte length prefixes, torn/malformed endpoint lines | Non-loopback `Host`, cross-origin `Sec-Fetch-Site`, or missing `Bearer` token never reaches `/api/state` or `/api/stream`; bounded frame readers reject oversized lengths before allocation; `svcendpoint.Parse` requires exact 3 fields, valid DER cert, and valid token |

Alongside the three rows above, `v0.25` also adds cross-platform `FuzzSeatbeltProfileRender` (`internal/macosuser`) and `FuzzCGDParseRequest` (`internal/cgd`) under the same `scripts/run-fuzz.py` runner and `.github/workflows/fuzz-nightly.yml` workflow ([SA-D2](security-audit-and-operating-principles.md#SA-D2)).

---

## 3. Corpora, CI workflow, and crash workflow

### 3.1 Checked-in corpora and local smoke

- **Checked-in seeds (`internal/<pkg>/testdata/fuzz/<FuzzTarget>/`).** Every Phase 1 target ships an initial checked-in corpus covering known edge cases (5–25 minimized files per target). Because `go test -short ./...` runs every `f.Add` and `testdata/fuzz/` entry as deterministic unit subtests, `just test-fast`, `just check-ci`, and `just done` automatically regress-test every checked-in crash forever at negligible cost.
- **Keep corpora self-contained.** Fuzz tests read only within their own `<pkg>/testdata/fuzz/` (or embedded `packload.EmbeddedFS()`), avoiding cross-package disk reads tracked by `scripts/completion-census.py`.
- **Local smoke (`just fuzz`).** Add a shared helper `scripts/run-fuzz.py` and a `Justfile` recipe `fuzz fuzztime="10s"` (separate from `check-ci`) that invokes it. The helper enumerates active Go packages via bare `python3 scripts/go_packages.py` (one `./<pkg>` package path per line), discovers targets by filtering `go test -short -list '^Fuzz' <pkg>` to lines matching `^Fuzz`, and invokes `go test -short -timeout=30m -run='^$' -fuzz="^${target}$" -fuzztime="{{fuzztime}}" <pkg>` under `scripts/tmp-leak-gate.py`. Targeting one `^FuzzName$` per invocation avoids Go's refusal when `-fuzz` matches multiple functions in one package, and `-timeout` acts solely as a generous hang guard.

### 3.2 Nightly CI fuzz workflow

Add `.github/workflows/fuzz-nightly.yml` triggered on a nightly `schedule` (`cron`) plus `workflow_dispatch` (configurable `fuzztime` input, default `60s`) on `ubuntu-latest`, matching repository workflow conventions (`FORCE_JAVASCRIPT_ACTIONS_TO_NODE24: "true"`, `actions/checkout@v7`, `actions/setup-go@v7` with `go-version-file: go.mod`, `actions/upload-artifact@v7`):

1. Restore/save `$GOCACHE/fuzz` via `actions/cache` with weekly key rotation (e.g., `fuzz-${{ runner.os }}-go<version>-<YYYY-Www>` with restore-key fallback to the prior week) so coverage compounds across nights while bounding corpus staleness ([FZ-D1](#FZ-D1)). Checked-in `testdata/fuzz/` remains the deterministic floor.
2. Run `python3 scripts/run-fuzz.py --fuzztime "${FUZZTIME}"` so nightly CI and local `just fuzz` share the exact same dynamic package/target discovery (`scripts/go_packages.py` + `go test -short -list '^Fuzz'`), `scripts/tmp-leak-gate.py` wrapping, and continue-on-failure collection across all targets (never a hand-maintained target list, matching `ci.yml`'s test-discovery rule).
3. On any failure, upload `**/testdata/fuzz/**` via `actions/upload-artifact@v7` (`retention-days: 14`) so maintainers can download and reproduce the exact crashing input directly without needing the cache.

### 3.3 Turning a fuzz crash into a permanent regression

1. Download or inspect the crash file `internal/<pkg>/testdata/fuzz/<FuzzXxx>/<hash>`.
2. Reproduce deterministically with `go test -short -run='^FuzzXxx/<hash>$' ./internal/<pkg>` (no `-fuzz` needed).
3. Fix the parser/classifier bug and tighten the harness oracle if the invariant could be sharper.
4. Keep the minimized crash file in `internal/<pkg>/testdata/fuzz/<FuzzXxx>/<hash>` beside the fix so `just test-fast` and `just check-ci` replay it permanently.

### 3.4 Live-tree implementation seams (2026-12-03 audit)

Auditing the live Go tree (`b1718bd46`) confirms every Phase 1 and Phase 2 symbol in [§2](#2-target-inventory-and-security-invariants) exists and identifies five concrete implementation seams:

1. **Package placement for unexported targets:**
   - `gitproto.Identity` is exported, while `transportOf`, `splitSSH`, `sshArgv`, `equivalentEndpoint`, and `judge` are unexported in `internal/gitbroker`; placing `FuzzTransportAndSSH`, `FuzzEquivalentEndpoint`, and `FuzzJudgePush` in `internal/gitbroker/fuzz_test.go` (`package gitbroker`) covers all of them without exporting internals. `ReadAllRemotes` and unexported `worktreeConfig` live together in `internal/brokerscope/fuzz_test.go` (`package brokerscope`).
   - `configdoc.Index`'s five span tables (`values`, `members`, `tables`, `items`, `comments`) are unexported in `internal/configdoc`, which already imports `internal/tomlx`. Placing `FuzzTOMLParse` in `internal/configdoc/fuzz_test.go` (`package configdoc`) tests `tomlx.Decode`, `tomlx.DecodeOrdered`, and `configdoc.Parse` together while asserting `0 <= s.Start <= s.End <= len(data)` on every span table directly.
2. **GitHub broker write oracle integration (`internal/ghbroker/fuzz_test.go`):**
   - `checkScopeDecision` already asserts `d.Argv == nil` and non-empty `d.Reason` on `OutcomeRefused`/`OutcomeOutOfScope` and runs `ghReach(d.Argv)` on `OutcomeStanding`/`OutcomeWindowed`. Extending `reach` (or adding an independent `ghWrites(d.Argv) bool` helper alongside `ghReach`) asserts that `OutcomeStanding` / `SetReadOnly` never admits mutating subcommands, `issue develop` without `--list`, or `api` calls carrying non-`GET`/`HEAD` methods or implicit-write flags (`--field`/`--raw-field`/`--input` without `--method=GET|HEAD`).
3. **Process-env and filesystem isolation under `scripts/tmp-leak-gate.py`:**
   - `internal/paths.WorkspaceScopeBreach` checks `scopeHomeOverride` (`GuardScopeUnder`) before `$HOME`; when `scopeHomeOverride` is nil it calls `scopeBreach(workspace, true)` (applying the `CapturesDir` exemption and resolving `GlobalStorage()` / `UserConfigPath()`), whereas `WorkspaceScopeBreachUnder(workspace, home)` calls `scopeBreachAgainst(workspace, false, ...)` with no capture-store exemption and lexical yolo subdirs, and `WritableSourceScopeBreach` calls `scopeBreach(source, false)`. `FuzzWorkspaceScopeBreach` should therefore pin a fixture `HOME` once via `f.Setenv` outside `f.Fuzz` (keeping `f.Fuzz` `t.Setenv`-free and fast; `paths.home()` reads only `HOME`, not `XDG_*`) so it exercises both the capture-exempt `WorkspaceScopeBreach` path and the non-exempt `WritableSourceScopeBreach`/`WorkspaceScopeBreachUnder` paths, while a separate `FuzzGuestRealHome` exercises `GuestRealHome()` against `YOLO_DARWIN_REAL_HOME` with explicit cleanup.
   - `internal/config.EvaluateWorkspacePacks` accepts `edit ...*editValidationContext` (`internal/config/editvalidation.go`) plus explicit `embeddedFS fs.FS, embeddedNames []string`, enabling in-memory workspace-config fuzzing with zero per-iteration temp directories.
   - Real-FD targets (`FuzzConfinedTreeResolve` in `internal/jailcontent`, `FuzzPackStageSymlink` in `internal/packstage`, `FuzzReadRemotes` in `internal/brokerscope`) create bounded temp trees (`<= 8` entries) and must call `os.RemoveAll` explicitly at the end of each `f.Fuzz` iteration (rather than relying solely on `t.TempDir()`, which accumulates across iterations) so `scripts/tmp-leak-gate.py` stays clean and throughput stays high ([FZ-D2](#FZ-D2)).
4. **Shared local/CI runner (`scripts/run-fuzz.py`):**
   - Putting package/target discovery, per-target `scripts/tmp-leak-gate.py` execution, and failure aggregation in `scripts/run-fuzz.py` lets `just fuzz` and `.github/workflows/fuzz-nightly.yml` execute one code path (matching `ci.yml`'s single-gate discipline) and supports `--pkg <pattern>` for focused local iteration.
5. **Cross-package read census (`scripts/completion-census.py`):**
   - Reading only `<pkg>/testdata/fuzz/` (and `packload.EmbeddedFS()` where embedded packs are needed) keeps every new fuzz test self-contained and avoids adding cross-package disk reader entries to `scripts/completion-readers.json`.

### 3.5 Phase 1 (`v0.22`) implementation plan and verification

Phase 1 executes in seven independently testable steps:

| Step | Scope | Key files | Verification |
| :--- | :--- | :--- | :--- |
| **P1.1** | Shared fuzz runner, `Justfile` recipe, and nightly CI workflow | `scripts/run-fuzz.py`, `scripts/test-run-fuzz.py`, `Justfile` (`fuzz`, `lint-ci`), `.github/workflows/fuzz-nightly.yml` | `just fuzz fuzztime=2s` discovers all 6 existing `Fuzz*` targets via `scripts/go_packages.py`, runs each under `scripts/tmp-leak-gate.py`, and exits 0; `python3 scripts/test-run-fuzz.py` (wired into `lint-ci`) confirms multi-target packages run one `^FuzzName$` per invocation. |
| **P1.2** | GitHub CLI broker write oracle + `FuzzAPIEndpoint` seed corpus | `internal/ghbroker/fuzz_test.go`, `internal/ghbroker/testdata/fuzz/FuzzAPIEndpoint/` | `python3 scripts/tmp-leak-gate.py go test -short -timeout=2m ./internal/ghbroker` and `python3 scripts/run-fuzz.py --pkg ./internal/ghbroker --fuzztime 5s` pass with zero write-as-read escapes. |
| **P1.3** | Git broker, pkt-line, and remotes fuzzers + corpora | `internal/gitbroker/fuzz_test.go` (`FuzzTransportAndSSH`, `FuzzEquivalentEndpoint`, `FuzzJudgePush`), `internal/brokerscope/fuzz_test.go` (`FuzzReadRemotes`), `internal/{gitbroker,gitproto,brokerscope}/testdata/fuzz/` | `python3 scripts/tmp-leak-gate.py go test -short -timeout=2m ./internal/gitbroker ./internal/gitproto ./internal/brokerscope` and `python3 scripts/run-fuzz.py --pkg ./internal/gitbroker --pkg ./internal/gitproto --pkg ./internal/brokerscope --fuzztime 5s` pass. |
| **P1.4** | Pack call-broker CLI/HTTP prep fuzzer + corpora | `internal/callbroker/fuzz_test.go` (`FuzzCLIAndHTTPCallPrep`), `internal/callbroker/testdata/fuzz/` (all 3 targets) | `python3 scripts/tmp-leak-gate.py go test -short -timeout=2m ./internal/callbroker` and `python3 scripts/run-fuzz.py --pkg ./internal/callbroker --fuzztime 5s` pass. |
| **P1.5** | Confinement & shell quoting fuzzers + corpora ([FZ-D2](#FZ-D2), [FZ-D3](#FZ-D3)) | `internal/paths/fuzz_test.go`, `internal/jailcontent/fuzz_test.go`, `internal/packstage/fuzz_test.go`, `internal/shquote/fuzz_test.go`, plus `testdata/fuzz/` per target | `python3 scripts/tmp-leak-gate.py go test -short -timeout=2m ./internal/paths ./internal/jailcontent ./internal/packstage ./internal/shquote` and `python3 scripts/run-fuzz.py --pkg ... --fuzztime 5s` pass with zero `$TMPDIR` leaks. |
| **P1.6** | TOML, configdoc, and JSON5 fuzzers + corpora | `internal/configdoc/fuzz_test.go` (`FuzzTOMLParse`), `internal/configdoc/testdata/fuzz/FuzzTOMLParse/`, `internal/json5/testdata/fuzz/FuzzDecode/` | `python3 scripts/tmp-leak-gate.py go test -short -timeout=2m ./internal/configdoc ./internal/tomlx ./internal/json5` and `python3 scripts/run-fuzz.py --pkg ./internal/configdoc --pkg ./internal/json5 --fuzztime 5s` pass. |
| **P1.7** | Workspace packs, pack TOML, and loophole manifest fuzzers + corpora + full Phase 1 gate | `internal/config/fuzz_test.go` (`FuzzWorkspacePacks`), `internal/packdecl/fuzz_test.go` (`FuzzPackTOMLVerdict`), `internal/loopholedecl/fuzz_test.go` (`FuzzLoopholeDecl`), plus `testdata/fuzz/` per target | `just fuzz fuzztime=5s` and `just check-ci` pass cleanly with zero `$TMPDIR` leaks and no new `scripts/completion-readers.json` cross-package reads. |

---

## 4. Risks and non-goals

| Risk | Mitigation |
| :--- | :--- |
| **Fuzz tests pass on crashes because `testing.F` only checks panic-freedom** | Every target in [§2](#2-target-inventory-and-security-invariants) names a concrete security property or differential oracle; review new `Fuzz*` targets against that table |
| **Temporary trees in filesystem targets (`confinedTree`, `WorkspaceScopeBreach`) trip `scripts/tmp-leak-gate.py` or stall throughput** | Clean per-iteration directories explicitly inside `f.Fuzz` and pair a high-rate pure lexical target with a bounded (`<= 8` entries) real-FD target ([FZ-D2](#FZ-D2)) |
| **Corpus bloat slows `just test-fast`** | Keep checked-in `testdata/fuzz/` strictly to minimized seeds and crash regressions (`just fuzz` writes new discoveries only on failure unless `-fuzz` saves cache in `$GOCACHE/fuzz`) |

**Non-goals:** Running `-fuzz` in `just check-ci` on every push; fuzzing real container boots, Nix image builds, or live external tools (`gh`, `ssh`, `claude`) inside `testing.F` loops; building custom external fuzzers (OSS-Fuzz / AFL) when Go's native `testing.F` integrates directly with `go test`.

---

## 5. Observable acceptance

Phase 1 (`v0.22`) is complete when:

- Every Phase 1 target in [§2.1](#21-phase-1-v022-brokers-confinement-and-workspace-inputs) exists, asserts its named security invariant(s) rather than panic-freedom alone, and ships a minimized checked-in seed corpus under `internal/<pkg>/testdata/fuzz/<FuzzTarget>/`.
- `just check-ci` (including `just test-fast` under `scripts/tmp-leak-gate.py`) replays all checked-in `testdata/fuzz/` corpora deterministically with zero `$TMPDIR` leaks and no cross-package reads outside `<pkg>/testdata/fuzz/` or `packload.EmbeddedFS()`.
- `just fuzz fuzztime=5s` discovers every `Fuzz*` target dynamically via `scripts/go_packages.py` and `go test -short -list '^Fuzz'`, runs each under `scripts/tmp-leak-gate.py`, and exits clean.
- `.github/workflows/fuzz-nightly.yml` is checked in with weekly-rotated `$GOCACHE/fuzz` caching ([FZ-D1](#FZ-D1)), dynamic target discovery, per-target execution, and `**/testdata/fuzz/**` failure artifact upload.

Phase 2 (`v0.25`) is complete when every target in [§2.2](#22-phase-2-v025-loopback-http-wire-bridge-and-approval-parsers) meets the same invariant, checked-in corpus, and leak-free smoke criteria and is automatically picked up by `just fuzz` and `fuzz-nightly.yml` with zero workflow edits.

---

## 6. Open Questions

None. Every filed question is settled in the [Decision Ledger](#7-decision-ledger) ([OQ-FZ1](#OQ-FZ1) / [FZ-D1](#FZ-D1), [OQ-FZ2](#OQ-FZ2) / [FZ-D2](#FZ-D2), and [OQ-FZ3](#OQ-FZ3) / [FZ-D3](#FZ-D3) are designer decisions from 2026-12-03 that the owner may overturn).

---

## 7. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="FZ-D1"></a><a id="OQ-FZ1"></a>**FZ-D1 ([OQ-FZ1](#OQ-FZ1))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — persist `$GOCACHE/fuzz` across nightly runs in `.github/workflows/fuzz-nightly.yml` via `actions/cache` with weekly key rotation**, keeping checked-in `testdata/fuzz/` as the deterministic floor for `just test-fast`/`just check-ci` and uploading `**/testdata/fuzz/**` on failure so any crash is reproducible without the cache. Rejected alternative: **B** (cold start every night from `testdata/fuzz/` spends most of each 60s budget re-discovering shallow parser paths on complex grammars such as `ghbroker`, TOML, and `wirebridge`). | 2026-12-03 | [§3.2](#32-nightly-ci-fuzz-workflow), [§3.5](#35-phase-1-v022-implementation-plan-and-verification) | — |
| <a id="FZ-D2"></a><a id="OQ-FZ2"></a>**FZ-D2 ([OQ-FZ2](#OQ-FZ2))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — pair high-rate pure lexical fuzzing (`confinedTree.underSpelling`, `confinedTree.excluded`, `packstage.Matches`, and any extracted pure path-step helpers) with a bounded real-FD/temp-tree target (`<= 8` entries per iteration, explicit cleanup inside `f.Fuzz`)** for real kernel `os.Root`/`O_NOFOLLOW` and `targetInsideRoot` behavior. (`underSpelling`, `excluded`, and `packstage.Matches` are already pure in the audited tree.) Rejected alternative: **B** (fuzzing real temp trees only, with no pure lexical target, caps executions per second on lexical rules). | 2026-12-03 | [§2.1](#21-phase-1-v022-brokers-confinement-and-workspace-inputs), [§3.4](#34-live-tree-implementation-seams-2026-12-03-audit), [§3.5](#35-phase-1-v022-implementation-plan-and-verification), [§4](#4-risks-and-non-goals) | — |
| <a id="FZ-D3"></a><a id="OQ-FZ3"></a>**FZ-D3 ([OQ-FZ3](#OQ-FZ3))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — keep `internal/shquote.Quote` and `Join` infallible with exact CPython `shlex.quote`/`shlex.join` parity; restrict `FuzzQuoteJoin`'s POSIX round-trip oracle to NUL-free inputs (while still asserting panic-freedom and single-quote wrapping on NUL-containing inputs), and assert NUL rejection at TCB caller boundaries (env/config/argv/broker/path validators).** Rejected alternative: **B** (adding `QuoteChecked(string) (string, error)` and migrating all container `bash -c` call sites churns `internal/shquote`'s established `shlex.quote` contract without removing the need to reject NULs at TCB ingress boundaries). | 2026-12-03 | [§2.1](#21-phase-1-v022-brokers-confinement-and-workspace-inputs), [§3.5](#35-phase-1-v022-implementation-plan-and-verification) | — |