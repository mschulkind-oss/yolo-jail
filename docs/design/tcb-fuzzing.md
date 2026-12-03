---
title: "TCB fuzzing — property-based testing of untrusted inputs and security classifiers"
date: 2026-12-03
status: draft
stage: DESIGN
next: "Rule OQ-FZ1..OQ-FZ3, then land v0.22 Phase 1 fuzz harnesses, checked-in corpora, and nightly CI workflow"
tags: [security, testing, fuzzing, tcb, brokers, confinement, config, v0.22]
summary: "Expands yolo-jail's six existing testing.F harnesses into systematic Trusted Computing Base (TCB) fuzzing across two phases: v0.22 covers broker boundary classifiers (ghbroker, gitbroker/gitproto/brokerscope, callbroker), confinement and shell quoting (paths, jailcontent, packstage, shquote), and untrusted TOML/pack/loophole inputs; v0.25 covers loopback HTTP, wire-bridge, and approval-queue parsers. Each harness asserts security invariants rather than panic freedom alone, replays checked-in testdata/fuzz/ corpora in every just test-fast run, and feeds a nightly CI fuzz workflow."
vantage:
  status-chip: true
---

# TCB fuzzing — property-based testing of untrusted inputs and security classifiers

**Status:** 2026-12-03. Draft design for `v0.22` (Phase 1, high priority) and `v0.25` (Phase 2). Six `testing.F` functions and one `testdata/fuzz/` corpus exist today; no CI fuzz workflow runs yet.

> **In short.** Use Go's built-in `testing.F` to hammer every parser and classifier sitting on a host trust boundary with security-invariant oracles, commit crash inputs as permanent `testdata/fuzz/` regression cases run by `just test-fast`, and run time-bounded `-fuzztime` mutation loops nightly in CI.

**Why it matters.** Jail-side agents, cloned repositories, third-party packs, and local HTTP callers feed untrusted bytes directly into host-privileged parsers. Unit tests check examples developers thought of; coverage-guided fuzzing finds parser-differential, encoding, traversal, and type-confusion bypasses continuously at almost zero maintenance cost.

**Needs your ruling:** [OQ-FZ1](#OQ-FZ1), [OQ-FZ2](#OQ-FZ2), [OQ-FZ3](#OQ-FZ3).

**Reads with:** [boundary-broker.md](boundary-broker.md#BB-D62) (`FuzzClassify` origin), [workspace-packs.md](workspace-packs.md#WP-D1) (workspace verdict rules), [../reference/git-broker.md](../reference/git-broker.md) (SSH/HTTPS remote and pkt-line protocol boundaries), and [../reference/loophole-transport.md](../reference/loophole-transport.md) (loopback-TLS framing and endpoint files).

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
| **Confined tree & pack stage** (`internal/jailcontent`, `internal/packstage`) | `FuzzConfinedTreeResolve` (`confinedTree.resolve`, `resolveEntry`), `FuzzPackStageSymlink` (`targetInsideRoot`, `Matches`) | Escaping symlinks, `Aliases` prefix ambiguity, `..` climbs after links, `> maxLinkHops` loops, `.git`/`.yolo`/per-side bypasses, NULs, `node_modules` | Resolved real path never escapes root or enters `.git`/`.yolo`/per-side; outside targets return `resolvedEscapes` without host `lstat`; dangling links and outside targets never pass `targetInsideRoot` |
| **Shell quoting** (`internal/shquote`) | `FuzzQuoteJoin` (`Quote`, `Join`) | Quotes, `$()`, backticks, newlines, globbing, non-ASCII runes (`\w` ASCII rule), empty strings, NUL handling (see [OQ-FZ3](#OQ-FZ3)) | Independent pure-Go POSIX shell tokenizer parses `Join(args)` back to the exact `args` slice byte-for-byte over valid inputs; output never leaves unquoted whitespace or shell metacharacters |
| **TOML & JSON5** (`internal/tomlx`, `internal/configdoc`, `internal/json5`) | `FuzzTOMLParse` (`tomlx.Decode`, `DecodeOrdered`, `configdoc.Parse`), extend `json5.FuzzDecode` | Deeply nested inline tables, invalid UTF-8, duplicate keys, float/date edge cases, malformed spans | Zero panics; `tomlx.Decode` and `DecodeOrdered` agree on success/error and key values; `configdoc.Index` byte spans stay within `0..len(data)` |
| **Workspace config & verdicts** (`internal/config`, `internal/packdecl`, `internal/loopholedecl`) | `FuzzWorkspacePacks` (`EvaluateWorkspacePacks`, `validateWorkspacePacksPolicy`, `ReadWorkspacePackRefs`), `FuzzPackTOMLVerdict` (`DecodeTOML`, `DecodeTOMLTolerant`, `CheckWorkspaceAdmission`), `FuzzLoopholeDecl` (`Decode`, `DecodeTolerant`, `looksLikeTOML`) | Non-bare names (`../`, `file://`, `git+`, `~`, `:`, `\x00`), object entries, workspace `workspace_packs`, unknown kinds/hooks, `provider_keys` pointer writes, banned loophole keys | `EvaluateWorkspacePacks` never emits `WorkspacePackAdmitted` for non-bare, unshipped, vetoed, or `CheckWorkspaceAdmission`-failing packs (including transitive `needs`); `validateWorkspacePacksPolicy` refuses workspace-scope `workspace_packs`; `DecodeTOML` refuses unknown kinds/hooks; `loopholedecl.Decode` always rejects `publishes: "endpoint"`, `jail_env`, `host_daemon.scope = "host"`, and absolute `requires.file_exists` |

### 2.2 Phase 2 (`v0.25`): Loopback HTTP, wire-bridge, and approval parsers

| Area & package | Target functions / entrypoints | Attack vectors | Required invariant(s) asserted by `Fuzz*` |
| :--- | :--- | :--- | :--- |
| **Wire-bridge translation & gateway** (`internal/wirebridge`, `internal/wirebridged`) | `FuzzWireBridgeTranslate` (`TranslateRequestWith`, `TranslateResponsesRequest`, SSE `Chunk`), `FuzzViaRoutingAndAllowlist` (`viaMux.ServeHTTP`, `canonicalViaTail`, `requestModel`, `parseInvokePath`) | Path dot-segments/encoded `?`/`#` routing to wrong upstream wire, duplicate case-folded `model` keys (`"model"` + `"Model"`), `strict: true` / `thinking` / `reasoning_effort` smuggling | `canonicalViaTail` rejects every path whose `path.Clean` differs or contains decoded `?`/`#`; `requestModel` never accepts duplicate case-folded `model` keys; `TranslateRequestWith` drops unmapped fields and never emits `strict`; `viaMux` returns 404 for unknown `/agent/` prefixes |
| **Call-broker HTTP front** (`internal/callbroker`) | `FuzzHTTPFrontRequest` (`HTTPFront.ServeHTTP`, `tokenOutsideField`, `lenientUnescape`) | Token leaked in malformed `%XX`/`+` query, `Host`, trailers, headers, or body; `CONNECT`/`PRI`; absolute-form targets; oversized header budgets | `tokenOutsideField` detects caller tokens across malformed escapes; requests lacking single exact `Header`/`Prefix` token return 401 before touching `callHost`; `CONNECT`/`PRI`/absolute URLs/trailers always fail closed |
| **Approval web server & transport framing** (`internal/approvalqueue/server`, `internal/frameproto`, `internal/svcendpoint`) | `FuzzApprovalHTTPHandler` (`Server.Handler`, `Auth.ExchangeResult`), `FuzzFrameAndEndpoint` (`ReadRequestBytesBounded`, `ReadFrameBounded`, `EndpointFile` `Parse`, `ReadPreamble`) | `Host` spoofing, missing/cross-origin `Origin`/`Sec-Fetch-Site`, code-reuse race, huge 4-byte length prefixes, torn/malformed endpoint lines | Non-loopback `Host`, cross-origin `Sec-Fetch-Site`, or missing `Bearer` token never reaches `/api/state` or `/api/stream`; bounded frame readers reject oversized lengths before allocation; `EndpointFile` `Parse` requires exact 3 fields, valid DER cert, and valid token |

---

## 3. Corpora, CI workflow, and crash workflow

### 3.1 Checked-in corpora and local smoke

- **Checked-in seeds (`internal/<pkg>/testdata/fuzz/<FuzzTarget>/`).** Every Phase 1 target ships an initial checked-in corpus covering known edge cases (5–25 minimized files per target). Because `go test -short ./...` runs every `f.Add` and `testdata/fuzz/` entry as deterministic unit subtests, `just test-fast`, `just check-ci`, and `just done` automatically regress-test every checked-in crash forever at negligible cost.
- **Keep corpora self-contained.** Fuzz tests read only within their own `<pkg>/testdata/fuzz/` (or embedded `packload.EmbeddedFS()`), avoiding cross-package disk reads tracked by `scripts/completion-census.py`.
- **Local smoke (`just fuzz`).** Add a `Justfile` recipe `fuzz fuzztime="10s"` (separate from `check-ci`) that loops over active Go packages (`scripts/go_packages.py`), discovers targets with `go test -list '^Fuzz'`, and invokes `go test -short -run='^$' -fuzz="^${target}$" -fuzztime="{{fuzztime}}"` under `scripts/tmp-leak-gate.py`. Targeting one `^FuzzName$` per invocation avoids Go's refusal when `-fuzz` matches multiple functions in one package.

### 3.2 Nightly CI fuzz workflow

Add `.github/workflows/fuzz-nightly.yml` triggered on a nightly `schedule` (`cron`) plus `workflow_dispatch` (configurable `fuzztime` input, default `60s`) on `ubuntu-latest`:

1. Enumerate packages via `python3 scripts/go_packages.py` and targets via `go test -short -list '^Fuzz'` (never a hand-maintained target list, matching `ci.yml`'s test-discovery rule).
2. Run each target sequentially with `python3 scripts/tmp-leak-gate.py go test -short -run='^$' -fuzz="^${target}$" -fuzztime="${FUZZTIME}" <pkg>` (continuing across packages/targets or failing after collecting all crashes so one failure does not hide others).
3. On any failure, upload `**/testdata/fuzz/**` as a workflow artifact (`retention-days: 14`) so maintainers can download the exact crashing input directly.

### 3.3 Turning a fuzz crash into a permanent regression

1. Download or inspect the crash file `internal/<pkg>/testdata/fuzz/<FuzzXxx>/<hash>`.
2. Reproduce deterministically with `go test -short -run='^FuzzXxx/<hash>$' ./internal/<pkg>` (no `-fuzz` needed).
3. Fix the parser/classifier bug and tighten the harness oracle if the invariant could be sharper.
4. Keep the minimized crash file in `internal/<pkg>/testdata/fuzz/<FuzzXxx>/<hash>` beside the fix so `just test-fast` and `just check-ci` replay it permanently.

---

## 4. Risks and non-goals

| Risk | Mitigation |
| :--- | :--- |
| **Fuzz tests pass on crashes because `testing.F` only checks panic-freedom** | Every target in [§2](#2-target-inventory-and-security-invariants) names a concrete security property or differential oracle; review new `Fuzz*` targets against that table |
| **Temporary trees in filesystem targets (`confinedTree`, `WorkspaceScopeBreach`) trip `scripts/tmp-leak-gate.py` or stall throughput** | Clean per-iteration directories explicitly inside `f.Fuzz` and favor pure lexical helpers for hot loops ([OQ-FZ2](#OQ-FZ2)) |
| **Corpus bloat slows `just test-fast`** | Keep checked-in `testdata/fuzz/` strictly to minimized seeds and crash regressions (`just fuzz` writes new discoveries only on failure unless `-fuzz` saves cache in `$GOCACHE/fuzz`) |

**Non-goals:** Running `-fuzz` in `just check-ci` on every push; fuzzing real container boots, Nix image builds, or live external tools (`gh`, `ssh`, `claude`) inside `testing.F` loops; building custom external fuzzers (OSS-Fuzz / AFL) when Go's native `testing.F` integrates directly with `go test`.

---

## 5. Open Questions

1. 💬 **OQ-FZ1: Should `.github/workflows/fuzz-nightly.yml` cache `$GOCACHE/fuzz` across nightly runs, or start fresh from checked-in `testdata/fuzz/` every night?**

   Go saves interesting generated inputs in `$GOCACHE/fuzz/<pkg>/<FuzzTarget>`. Caching that directory across nights accumulates deep grammar coverage over weeks within a 60s budget, whereas starting cold makes every nightly run strictly reproducible from git alone.

   - **A — Persist `$GOCACHE/fuzz` via `actions/cache` with weekly key rotation.** Preserves deep coverage across nights while bounding corpus staleness via weekly rotation; checked-in `testdata/fuzz/` remains the deterministic floor.
   - **B — Cold start every night from checked-in `testdata/fuzz/` only.** Simplest workflow and 100% reproducible per commit, but spends most of each 60s budget re-discovering shallow parser paths.

   <!-- vantage: question id=OQ-FZ1 leaning="A — weekly-rotated fuzz cache gives compounding coverage on complex grammars (ghbroker, TOML, wirebridge) without changing deterministic PR tests." -->

   _Leaning:_ A — weekly-rotated fuzz cache gives compounding coverage on complex grammars (`ghbroker`, TOML, `wirebridge`) without changing deterministic PR tests.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 **OQ-FZ2: For filesystem confinement (`confinedTree` in `internal/jailcontent/workspaceskills.go` and `packstage`), should Phase 1 refactor pure lexical resolution out for fast in-memory fuzzing beside a small real-FD target, or fuzz small on-disk symlink trees directly?**

   `confinedTree` combines lexical walk/alias logic (`resolve`, `underSpelling`, `excluded`) with real kernel `os.Root` + `O_NOFOLLOW` descriptor walks (`openDir`, `copyEntry`). Creating full temp trees on disk every iteration slows `-fuzz` throughput and risks disk churn, while mocking syscalls skips real kernel behavior.

   - **A — Split pure lexical step logic (`underSpelling`, `excluded`, path normalization) for high-rate pure-Go fuzzing, plus a bounded real-tree `FuzzConfinedTree` (`<= 8` entries, explicit cleanup per iteration) for `os.Root`/`O_NOFOLLOW` behavior.** Best coverage-per-second without losing real kernel symlink validation.
   - **B — Fuzz small real temp trees directly with no production refactor.** Zero churn to `workspaceskills.go`, at lower executions per second.

   <!-- vantage: question id=OQ-FZ2 leaning="A — splitting pure lexical checks keeps the fast loop at full speed while preserving a real-FD fuzz target for os.Root and O_NOFOLLOW." -->

   _Leaning:_ A — splitting pure lexical checks keeps the fast loop at full speed while preserving a real-FD fuzz target for `os.Root` and `O_NOFOLLOW`.

   **Answer:**
   > _(empty — fill in when decided)_

3. 💬 **OQ-FZ3: What invariant should `FuzzQuoteJoin` assert on NUL bytes (`\x00`) in `internal/shquote`?**

   `internal/shquote.Quote` mirrors CPython `shlex.quote` (`string -> string` with no error return), wrapping `\x00` in single quotes. However, Linux/macOS `execve` truncates `argv` strings at the first NUL byte, so a shell-quoted NUL cannot round-trip through `bash -c`.

   - **A — Keep `shquote.Quote` infallible (exact `shlex.quote` parity), restrict `FuzzQuoteJoin`'s POSIX round-trip oracle to NUL-free inputs, and assert NUL rejection at TCB caller boundaries (env/config/argv builders).** Matches `shquote.go`'s existing `shlex.quote` contract with zero API churn.
   - **B — Add `QuoteChecked(string) (string, error)` rejecting `\x00` and move container `bash -c` callers to it.** Fails closed at the quoting utility itself, at the cost of migrating call sites.

   <!-- vantage: question id=OQ-FZ3 leaning="A — preserves shlex.quote compatibility in internal/shquote while keeping NUL rejection at TCB input boundaries." -->

   _Leaning:_ A — preserves `shlex.quote` compatibility in `internal/shquote` while keeping NUL rejection at TCB input boundaries.

   **Answer:**
   > _(empty — fill in when decided)_