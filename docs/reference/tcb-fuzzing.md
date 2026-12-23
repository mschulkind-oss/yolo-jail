---
title: "TCB fuzzing — property-based testing of untrusted inputs and security classifiers"
status: accepted
stage: CURRENT
verified: 2026-12-04
verified_commit: 478b1fb21
covers:
  - scripts/run-fuzz.py
  - scripts/test-run-fuzz.py
  - .github/workflows/fuzz-nightly.yml
  - Justfile
  - internal/approvalqueue/server/fuzz_test.go
  - internal/brokerscope/fuzz_test.go
  - internal/callbroker/fuzz_test.go
  - internal/callbroker/httpfront_fuzz_test.go
  - internal/callbroker/scopedclassification_fuzz_test.go
  - internal/cgd/fuzz_test.go
  - internal/config/fuzz_test.go
  - internal/config/testmain_test.go
  - internal/configdoc/fuzz_test.go
  - internal/frameproto/fuzz_test.go
  - internal/ghbroker/fuzz_test.go
  - internal/gitbroker/fuzz_test.go
  - internal/gitproto/fuzz_test.go
  - internal/jailcontent/fuzz_test.go
  - internal/json5/fuzz_test.go
  - internal/loopholedecl/fuzz_test.go
  - internal/macosuser/seatbelt_fuzz_test.go
  - internal/packdecl/fuzz_test.go
  - internal/packstage/fuzz_test.go
  - internal/paths/fuzz_test.go
  - internal/shquote/fuzz_test.go
  - internal/svcendpoint/fuzz_test.go
  - internal/wirebridge/fuzz_test.go
  - internal/wirebridged/fuzz_test.go
tags: [security, testing, fuzzing, tcb, brokers, confinement, config]
summary: "As-built reference for yolo-jail's Trusted Computing Base (TCB) Go testing.F fuzzing suite: security-invariant oracles across brokers, confinement, shell quoting, untrusted TOML/pack/loophole manifests, loopback HTTP/wire-bridge/approval parsers, and platform confinement; checked-in testdata/fuzz/ seed corpora replayed by just test-fast; the shared scripts/run-fuzz.py runner and just fuzz recipe; nightly CI fuzzing with weekly-rotated $GOCACHE/fuzz caching (FZ-D1); pure-lexical plus bounded real-FD confinement targets (FZ-D2); and shlex-compatible NUL handling (FZ-D3)."
---

# TCB fuzzing — property-based testing of untrusted inputs and security classifiers

**Status:** Verified 2026-12-04 against `478b1fb21`. Graduated from `docs/design/tcb-fuzzing.md`
and `docs/design/tcb-fuzzing-plan.md`.
MEASURED: every `Fuzz*` target carries a minimized checked-in `testdata/fuzz/` seed corpus replayed
deterministically by `just test-fast` / `just check-ci`, `scripts/test-run-fuzz.py` runs in
`just lint-ci`, and a 2-second mutation run of every target via `scripts/run-fuzz.py` passes
leak-free under `scripts/tmp-leak-gate.py` (including `internal/config` after `testtmp.Isolate`
landed in `478b1fb21`).
UNVERIFIED: `.github/workflows/fuzz-nightly.yml` has not yet been watched running in CI
([Unverified](#unverified)).
Decisions [FZ-D1](#FZ-D1)–[FZ-D3](#FZ-D3) are **designer decisions (2026-12-03, reversible by
the owner)**.

**Reads with:** [`boundary-broker.md`](../design/boundary-broker.md#BB-D62) (`FuzzClassify`
origin), [`workspace-packs.md`](workspace-packs.md#WP-D1) (workspace verdict rules),
[`security-audit-and-operating-principles.md`](security-audit-and-operating-principles.md#SA-D2)
(ten-part TCB and operating principles), [`git-broker.md`](git-broker.md) (SSH/HTTPS remote and
pkt-line protocol boundaries), and [`loophole-transport.md`](loophole-transport.md) (loopback-TLS
framing and endpoint files).

---

## Principles

- **Assert boundary invariants, never panic-freedom alone.** A parser that stops crashing while
  misclassifying a write as `read-only` or admitting `$HOME` fails silently. Every `Fuzz*` target
  checks explicit security properties or an independent oracle (following `ghbroker`'s `ghReach`).
- **Keep fuzz loops pure Go, fast, and leak-free.** Harnesses run in-process without shelling out
  to `gh`, `ssh`, `git`, or `bash` inside `f.Fuzz`. Targets that construct temporary trees bound
  them to at most 8 entries per iteration and remove them explicitly inside `f.Fuzz` so
  `scripts/tmp-leak-gate.py` stays clean and throughput stays high ([FZ-D2](#FZ-D2)). Packages
  whose `TestMain` creates temp directories (such as `internal/config`) isolate `TMPDIR` via
  `testtmp.Isolate` so fuzz workers killed at `-fuzztime` leave nothing behind.
- **Deterministic PR gates, scheduled mutation fuzzing.** `just test-fast`, `just check-ci`, and
  `just done` replay every checked-in `testdata/fuzz/` seed deterministically without invoking
  `-fuzz`. Local `just fuzz` and `.github/workflows/fuzz-nightly.yml` share `scripts/run-fuzz.py`,
  which discovers every `Fuzz*` target dynamically via `scripts/go_packages.py` and
  `go test -short -list '^Fuzz'` so new targets join with no hand-maintained list.
- **Keep corpora self-contained.** Fuzz tests read only within their own `<pkg>/testdata/fuzz/`
  (or embedded `packload.EmbeddedFS()`), avoiding cross-package disk reads tracked by
  `scripts/completion-readers.json`.

---

## Target inventory and security invariants

Targets are discovered dynamically across the repository; do not hard-code a target count in tests
or workflows. Each target below has a checked-in `testdata/fuzz/<FuzzTarget>/` seed corpus in its
package.

### Brokers

| Package & file | Target(s) | Invariants asserted |
| :--- | :--- | :--- |
| `internal/ghbroker/fuzz_test.go` | `FuzzClassify`, `FuzzAPIEndpoint` | Independent `ghReach` scope oracle (repo scope, `..`/`%2F` climbs, host-file flags) plus independent `ghWrites` write oracle: mutating subcommands, `issue develop` without `--list`, and implicit-write `gh api` calls (`-X POST/PATCH/DELETE`, `-f`/`-F`/`--field`/`--raw-field`/`--input` without `GET`/`HEAD`) never return `OutcomeStanding` under `SetReadOnly`; refused/out-of-scope outcomes carry `Argv == nil` and a non-empty reason. |
| `internal/gitbroker/fuzz_test.go` | `FuzzTransportAndSSH`, `FuzzEquivalentEndpoint`, `FuzzJudgePush` | `gitproto.Identity`, `transportOf`, and `splitSSH` reject `%`-escapes, queries, fragments, `ext::`/`fd::`, and non-SSH/HTTPS schemes; `sshArgv` never emits `-`-prefixed host/user/path before `--`; `equivalentEndpoint` never equates distinct hosts, ports, users, or `..` segments; `judge` refuses refs outside `refs/heads/` and `refs/tags/` and fails the entire push if any ref is refused. |
| `internal/gitproto/fuzz_test.go` | `FuzzReadCommands` | Pkt-line receive-pack OID format, ref control-byte rejection, and `WriteCommands` round-trip. |
| `internal/brokerscope/fuzz_test.go` | `FuzzReadRemotes` | Bounded per-iteration `.git` tree (`<= 8` entries, explicitly removed): `ReadAllRemotes` / `worktreeConfig` never follow symlinks or resolve outside `commondir`. |
| `internal/callbroker/scopedclassification_fuzz_test.go`, `internal/callbroker/fuzz_test.go`, `internal/callbroker/httpfront_fuzz_test.go` | `FuzzScopedClassificationStrictJSON`, `FuzzHTTPScopedClassificationShape`, `FuzzCLIAndHTTPCallPrep`, `FuzzHTTPFrontRequest` | Strict JSON decoding and duplicate/case-folded key rejection at any nesting depth; blocked headers (`Host`, `Authorization`, `Cookie`, `Yolo-*`) never survive `prepareHTTPCall`; `validateHTTPFields` rejects NUL, CR/LF, opaque/absolute URLs, and `?`/`#` in paths; `(Classifier).normalizeOperations` never admits undeclared cells or paths leaving approved roots; `HTTPFront.ServeHTTP` returns 401 before calling host when caller token is missing or duplicated; `tokenOutsideField` detects tokens across malformed `%XX`/`+` escapes, `Host`, headers, trailers, and body; `CONNECT`/`PRI`/absolute URLs/trailers fail closed. |

### Confinement and shell quoting

| Package & file | Target(s) | Invariants asserted |
| :--- | :--- | :--- |
| `internal/paths/fuzz_test.go` | `FuzzWorkspaceScopeBreach`, `FuzzGuestRealHome` | Fixture `HOME` pinned once via `f.Setenv` outside `f.Fuzz`: `WorkspaceScopeBreach` never returns `nil` for inputs equal to or containing `$HOME`, `~/.config/yolo-jail`, or `~/.local/share/yolo-jail` (or inside the latter two outside `CapturesDir`); `WritableSourceScopeBreach` and `WorkspaceScopeBreachUnder` never grant the capture-store exemption; `GuestRealHome` ignores non-absolute, non-directory, or non-UID-owned `YOLO_DARWIN_REAL_HOME` values. |
| `internal/jailcontent/fuzz_test.go` | `FuzzConfinedTreeLexical`, `FuzzConfinedTreeResolve` | Pure lexical checks (`underSpelling`, `excluded`) paired with a bounded real-FD tree (`<= 8` entries, explicit cleanup, [FZ-D2](#FZ-D2)): resolved real path never escapes root or enters `.git`, `.yolo`, or a per-side directory; outside targets return `resolvedEscapes` without reading them. |
| `internal/packstage/fuzz_test.go` | `FuzzPackStageSymlink` | Dangling links and outside targets never pass `targetInsideRoot`; `Matches` lexical checks stay sound ([FZ-D2](#FZ-D2)). |
| `internal/shquote/fuzz_test.go` | `FuzzQuoteJoin` | `Quote` and `Join` stay infallible with `shlex.quote`/`shlex.join` parity ([FZ-D3](#FZ-D3)): an independent pure-Go POSIX shell tokenizer parses `Join(args)` back to `args` byte-for-byte over NUL-free inputs; NUL-containing inputs never panic and stay single-quoted; output never leaves unquoted whitespace or shell metacharacters. NUL rejection is enforced at TCB caller boundaries. |

### Untrusted config and manifest parsers

| Package & file | Target(s) | Invariants asserted |
| :--- | :--- | :--- |
| `internal/configdoc/fuzz_test.go` | `FuzzTOMLParse` | `tomlx.Decode` and `tomlx.DecodeOrdered` agree on success/error and decoded values; every span in `configdoc.Index`'s unexported tables (`values`, `members`, `tables`, `items`, `comments`) satisfies `0 <= Start <= End <= len(data)`. |
| `internal/json5/fuzz_test.go` | `FuzzDecode` | Panic-freedom plus round-trip oracle: decoded output re-encodes and decodes to the same value. |
| `internal/config/fuzz_test.go` | `FuzzWorkspacePacks` | Drives `EvaluateWorkspacePacks` in memory with explicit embedded pack names: never emits `WorkspacePackAdmitted` for non-bare, unshipped, vetoed, or `CheckWorkspaceAdmission`-failing packs (including transitive `needs`); `validateWorkspacePacksPolicy` refuses workspace-scope `workspace_packs`. |
| `internal/packdecl/fuzz_test.go` | `FuzzPackTOMLVerdict` | `DecodeTOML` refuses unknown kinds and hooks; `DecodeTOMLTolerant` never accepts a manifest that `CheckWorkspaceAdmission` then admits when strict decoding refused it. |
| `internal/loopholedecl/fuzz_test.go` | `FuzzLoopholeDecl` | `Decode` and `DecodeTolerant` always reject `publishes: "endpoint"`, `jail_env`, `host_daemon.scope = "host"`, and absolute `requires.file_exists`. |

### Loopback HTTP, wire-bridge, approval, and transport framing

| Package & file | Target(s) | Invariants asserted |
| :--- | :--- | :--- |
| `internal/wirebridge/fuzz_test.go` | `FuzzWireBridgeTranslate` | `TranslateRequestWith` and `TranslateResponsesRequest` drop unmapped fields and never emit `strict`; SSE chunk translation never panics. |
| `internal/wirebridged/fuzz_test.go` | `FuzzViaRoutingAndAllowlist` | `canonicalViaTail` rejects every path whose `path.Clean` differs or contains decoded `?`/`#`; `requestModel` rejects case-folded duplicate `model` keys; `viaMux` returns 404 for unknown `/agent/` prefixes. |
| `internal/approvalqueue/server/fuzz_test.go` | `FuzzApprovalHTTPHandler` | Non-loopback `Host`, cross-origin `Sec-Fetch-Site`, or missing `Bearer` token never reaches `/api/state` or `/api/stream`; exchange codes are never accepted twice. |
| `internal/frameproto/fuzz_test.go`, `internal/svcendpoint/fuzz_test.go` | `FuzzFrameAndEndpoint` (both packages) | `ReadRequestBytesBounded` and `ReadFrameBounded` reject oversized length prefixes before allocation; `svcendpoint.Parse` and `ReadPreamble` require exact 3 fields, a valid DER certificate, and a valid token. |

### Platform confinement

| Package & file | Target(s) | Invariants asserted |
| :--- | :--- | :--- |
| `internal/macosuser/seatbelt_fuzz_test.go` | `FuzzSeatbeltProfileRender` | Cross-platform (no OS build tag): balanced parentheses, no unescaped quote/newline breakout from SBPL strings, presence of `(deny default)`, and zero `(allow ...)` after `closingDenies` ([SA-D2](security-audit-and-operating-principles.md#SA-D2)). |
| `internal/cgd/fuzz_test.go` | `FuzzCGDParseRequest` | Cross-platform (no OS build tag): panic-freedom and `ValidateCgroupName`/`ParseMemoryValue` bounds on accepted requests ([SA-D2](security-audit-and-operating-principles.md#SA-D2)). |

---

## Runner, local smoke, and nightly CI

### Shared runner (`scripts/run-fuzz.py`) and `just fuzz`

`scripts/run-fuzz.py` is the single entry point shared by local runs and CI:

- Enumerates active Go packages via `scripts/go_packages.py` (or `--pkg ./internal/x`, repeatable).
- Discovers targets per package by filtering `go test -short -list '^Fuzz' <pkg>` to lines
  matching `^Fuzz`.
- Runs one target per invocation — `go test -short -timeout=30m -run=^$ -fuzz=^<Target>$ -fuzztime=<t> <pkg>` — wrapped in `scripts/tmp-leak-gate.py`. Targeting one `^Name$` per
  invocation avoids Go's refusal when `-fuzz` matches multiple functions in a package; `-timeout`
  is only a hang guard.
- Continues past a failing target, exits nonzero, and names every failed target plus the
  deterministic replay command.

The runner deliberately keeps `-run=^$`, which runs no unit tests and only the fuzz loop. Inside a
tillr lane worker, the tillr `go` shim (which lives in the tillr project, not in this repository)
refuses that form for any package over its test-count ceiling, reporting it as an unnarrowed
`go test`. Observed on 2026-12-23; the behavior can change when tillr changes. To run one target by
hand in such a worker, use the accepted form
`go test -short -run '^FuzzX$' -fuzz='^FuzzX$' -fuzztime=2s ./internal/<pkg>`. Naming the target in
`-run` also runs that target's checked-in seeds as a unit test before fuzzing. This form does not
replace `-run=^$` in `scripts/run-fuzz.py`.

`Justfile` exposes `just fuzz [fuzztime]` (default `10s`; both `just fuzz 2s` and
`just fuzz fuzztime=2s` work), deliberately separate from `just check-ci` and `just test-fast`.
`just lint-ci` runs `python3 scripts/test-run-fuzz.py`, which pins multi-target splitting,
continue-on-failure collection, exit status, and unknown-package refusal using a fake `go` binary
without running a real fuzz loop.

### Nightly CI (`.github/workflows/fuzz-nightly.yml`)

Runs on a nightly `schedule` (`17 3 * * *` UTC) and `workflow_dispatch` (configurable `fuzztime`,
default `60s`) on `ubuntu-latest`, with every GitHub Action pinned to a full commit SHA and
`FORCE_JAVASCRIPT_ACTIONS_TO_NODE24: "true"`:

1. Restores and saves `$(go env GOCACHE)/fuzz` via `actions/cache` using a weekly-rotated key
   (`fuzz-<os>-go<go.mod-hash>-<YYYY-Www>`) with a prior-week `restore-keys` fallback
   ([FZ-D1](#FZ-D1)). Checked-in `testdata/fuzz/` remains the deterministic floor.
2. Runs `python3 scripts/run-fuzz.py --fuzztime "${FUZZTIME}"`.
3. On failure, uploads `**/testdata/fuzz/**` as artifact `fuzz-crashes` (`retention-days: 14`) so
   the exact crashing input can be downloaded and reproduced without the cache.

### `TMPDIR` isolation for fuzz workers

Under `-fuzz`, `go test` spawns fuzz worker subprocesses from the test binary and stops them when
`-fuzztime` expires, skipping post-`m.Run()` cleanup. Packages whose `TestMain` creates temp
directories (such as `internal/config/testmain_test.go`) therefore call `testtmp.Isolate()` at
the start of `TestMain`, finish with `os.Exit(release(code))`, and pin that call with
`TestThisPackageIsolatesTMPDIR` so `scripts/tmp-leak-gate.py` sees zero leftovers after mutation
runs.

---

## Corpora and turning a crash into a regression

Every target ships a minimized seed corpus in `internal/<pkg>/testdata/fuzz/<FuzzTarget>/`
(Go `go test fuzz v1` format). Because `go test -short ./...` replays every `f.Add` entry and
`testdata/fuzz/` file as a deterministic unit subtest, `just test-fast`, `just check-ci`, and
`just done` regress-test every checked-in seed automatically.

When a local `just fuzz` or nightly CI run finds a crash:

1. Inspect or download the crash file `internal/<pkg>/testdata/fuzz/<FuzzXxx>/<hash>`.
2. Reproduce deterministically without `-fuzz`:
   `go test -short -run='^FuzzXxx/<hash>$' ./internal/<pkg>`
3. Fix the parser or classifier bug (and tighten the harness oracle if the invariant could be
   sharper).
4. Commit the minimized crash file under `internal/<pkg>/testdata/fuzz/<FuzzXxx>/<hash>` beside
   the fix so `just test-fast` and `just check-ci` replay it permanently.

---

## Unverified

- **Nightly CI run:** `.github/workflows/fuzz-nightly.yml` has not yet been watched executing in
  GitHub Actions (scheduled or via `workflow_dispatch`), so the weekly `$GOCACHE/fuzz` cache
  restore/save step and failure artifact upload have been checked structurally only.

---

## Why it's this way

| ID | Ruling / Decision | Date | Built |
| :--- | :--- | :--- | :--- |
| <a id="FZ-D1"></a><a id="OQ-FZ1"></a>**FZ-D1 ([OQ-FZ1](#OQ-FZ1))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — persist `$GOCACHE/fuzz` across nightly runs in `.github/workflows/fuzz-nightly.yml` via `actions/cache` with weekly key rotation**, keeping checked-in `testdata/fuzz/` as the deterministic floor for `just test-fast`/`just check-ci` and uploading `**/testdata/fuzz/**` on failure so any crash is reproducible without the cache. Rejected alternative: **B** (cold start every night from `testdata/fuzz/` spends most of each 60s budget re-discovering shallow parser paths on complex grammars such as `ghbroker`, TOML, and `wirebridge`). | 2026-12-03 | `bc6b23d10` |
| <a id="FZ-D2"></a><a id="OQ-FZ2"></a>**FZ-D2 ([OQ-FZ2](#OQ-FZ2))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — pair high-rate pure lexical fuzzing (`confinedTree.underSpelling`, `confinedTree.excluded`, `packstage.Matches`, and any extracted pure path-step helpers) with a bounded real-FD/temp-tree target (`<= 8` entries per iteration, explicit cleanup inside `f.Fuzz`)** for real kernel `os.Root`/`O_NOFOLLOW` and `targetInsideRoot` behavior. Rejected alternative: **B** (fuzzing real temp trees only, with no pure lexical target, caps executions per second on lexical rules). | 2026-12-03 | `86977b6c7` |
| <a id="FZ-D3"></a><a id="OQ-FZ3"></a>**FZ-D3 ([OQ-FZ3](#OQ-FZ3))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — keep `internal/shquote.Quote` and `Join` infallible with exact CPython `shlex.quote`/`shlex.join` parity; restrict `FuzzQuoteJoin`'s POSIX round-trip oracle to NUL-free inputs (while still asserting panic-freedom and single-quote wrapping on NUL-containing inputs), and assert NUL rejection at TCB caller boundaries (env/config/argv/broker/path validators).** Rejected alternative: **B** (adding `QuoteChecked(string) (string, error)` and migrating all container `bash -c` call sites churns `internal/shquote`'s established `shlex.quote` contract without removing the need to reject NULs at TCB ingress boundaries). | 2026-12-03 | `541da36a4` |
