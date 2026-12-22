---
title: "Host-command checker: implementation plan"
date: 2026-12-17
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Tasks hch1 through hch3 in dependency order"
depends-on:
  - host-command-checker.md
tags: [plan, cli, goldfish, host-run, loopholes, brokers, briefings]
summary: "Tree-grounded implementation hand-off for manifest-owned host-command hints, a zero-side-effect Goldfish checker, and compact briefing discovery."
vantage:
  status-chip: true
---

# Host-command checker: implementation plan

**Revalidated against:** `bbf590b8efb035d475830d11d4d9ef424f981e88`, 2026-12-22. Planning only; no runtime changed by this document. **Design:** [host-command-checker.md](host-command-checker.md).

The design is authoritative for behavior. The tree is authoritative for current call sites and test names; recheck both before landing. Do not reopen `HCH-D1` through `HCH-D8`, invent a mechanism that contradicts them, or weaken an existing refusal to make a test pass.

## Preconditions: stop before committing

For every task below, stop and report rather than inventing a replacement if any of these holds:

1. A named production seam or call site is gone, or its owner no longer matches this plan.
2. A required red test is already green for a reason other than the planned change, or is red for a different reason.
3. A named file is dirty with someone else's work, or the fix needs a path outside that task's fence.
4. The implementation would reopen a settled decision or requires a new trust-boundary decision.
5. A gate fails outside scope on the unchanged base; preserve the failing command and base SHA as a trunk finding instead of fixing it here.

## Map

| Path | Task | Change |
| :--- | :--- | :--- |
| `docs/plans/roadmap.md` | plan landing | Link this companion plan from the v0.24 HCH entries. |
| `internal/loopholedecl/loopholedecl.go`, `internal/loopholedecl/keys.go`, `internal/loopholedecl/hostcmdhints.go` (**new**), `internal/loopholedecl/hostcmdhints_test.go` (**new**), `internal/loopholedecl/fuzz_test.go`, `internal/loopholedecl/shippedtoml_test.go` | hch1 | Add the optional hint table to the decoded manifest, strict/tolerant key census, validation, fuzz invariants, and shipped-manifest equivalence deltas. |
| `packs/journal/loopholes/journal/loophole.toml`, `packs/host-processes/loopholes/host-processes/loophole.toml`, `packs/macos-log/loopholes/macos-log/loophole.toml`, `packs/serial/loopholes/serial/loophole.toml`, `packs/git/loopholes/git-broker/loophole.toml`, `packs/aws-auth/loopholes/aws-auth/loophole.toml` | hch1 | Declare the six explicit hint entries from HCH-D3, including Git suppression and AWS-auth advisory-only behavior. |
| `internal/paths/paths.go`, `internal/paths/paths_test.go`, `internal/cli/run/assemble.go`, `internal/cli/run/assemble_test.go`, `internal/cli/run/seal_test.go`, `internal/cli/run/unknownlaunchenv.go`, `internal/cli/run/unknownlaunchenv_test.go`, `internal/cli/run/unknownlaunchenv_census_test.go`, `internal/macosuser/runplan.go`, `internal/macosuser/serviceprobe_test.go` | hch1 | Propagate `runtime.GOOS` as `YOLO_HOST_OS` and pin both launch backends plus all launch-env censuses. |
| `internal/hostcmdcheck/types.go`, `internal/hostcmdcheck/catalog.go`, `internal/hostcmdcheck/evaluate.go`, `internal/hostcmdcheck/envelope.go`, `internal/hostcmdcheck/render.go`, `internal/hostcmdcheck/collect.go` (**new**) | hch2 | Own the pure snapshots, catalog, decision engine, projection, rendering, and strictly read-only collector. |
| `internal/hostcmdcheck/evaluate_test.go`, `internal/hostcmdcheck/catalog_test.go`, `internal/hostcmdcheck/envelope_test.go`, `internal/hostcmdcheck/render_test.go`, `internal/hostcmdcheck/collect_test.go` (**new**) | hch2 | Pin pure decisions, all standing states, Goldfish validity, streams, degradation, timeout, and zero writes. |
| `internal/cli/hostrun.go`, `internal/cli/hostrun_test.go`, `internal/cli/access.go`, `internal/cli/access_test.go`, `internal/cli/help.go`, `internal/cli/subhelp.go`, `internal/cli/docs_test.go` | hch2 | Add check dispatch, shared bare-host-run evaluation, unmatched access discovery, value-flag help handling, `yolo --help`/`yolo docs`, and read-only Goldfish conformance. |
| `internal/jailcontent/briefingcore.go`, `internal/jailcontent/briefing.go`, `internal/jailcontent/briefing_hostrun_test.go`, `internal/jailcontent/briefingbudget_test.go` | hch3 | Replace the existing host-only guidance with the live checker pointer while preserving the core byte budget and approval boundary. |

## Reuse

- Reuse `hostrun.ParseHostArgs`, `hostrun.CheckLine`, `hostrun.FormatLine`, and `hostrun.PrintsGHCredential` in `internal/hostrun/`; never implement a second paste-line parser, shell parser, or credential detector.
- Decode shipped pack TOML with `packdecl.DecodeTOML` / `packdecl.DecodeTOMLTolerant` while reading `packs.FS` in memory. Use `packdecl.DecodeTolerant` / `packdecl.Decode` only for legacy third-party `pack.json` under `YOLO_PACK_ROOT`. Decode loophole manifests from an `io/fs.FS` with `loopholedecl.LoadDirTolerantFS`; never call `packload.Embedded()` merely to discover catalog facts. Reuse `loopholegrant.ReadSnapshot` for the sanitized launch grant facts.
- Keep the Apple Container admission policy in `internal/cli`: wrap `isAppleContainerUnadmitted` and `run.HostServiceAdmittedOn` there, and inject the resulting admission predicate/facts into `hostcmdcheck.CollectSnapshot`. `internal/hostcmdcheck` must not import the heavy `internal/cli/run` pipeline, and it cannot call package-private `isAppleContainerUnadmitted` directly.
- Reuse `paths.ServiceEnvVarPrefix`, `paths.ServiceEnvSlug`, and `paths.ServiceEnvVarSuffix` for endpoint names.
- Reuse the `DecisionEnvelope` constructors/rendering in `internal/cli/decision.go` only for JSON dispatch. Plain `host-run check` output is `hostcmdcheck.RenderHuman(..., StyleCheck)` on **stdout**; bare in-jail `host-run` output is `RenderHuman(..., StyleHostRunRefusal)` on **stderr**. Keep `TestMainRoutesHostRunBeforeTheFrontDoor` intact.
- Reuse broker access seams `ghbroker.ForwardAccess`, `gitremote.ForwardAccess`, and `callbroker.ForwardAccess`. None takes a `context.Context`; bound `evaluate` with the buffered-result-channel plus deadline pattern used by `fetchBrokerSourceStatus` instead of pretending cancellation reaches the callee. Never call a broker for an unmatched command or a non-`evaluate` operation.
- Reuse `clitest.AssertZeroSideEffects` in the CLI tests and `filepath.EvalSymlinks(t.TempDir())` / the package's `evalTempDir` pattern for darwin symlink parity.

## Traps

- **Closed manifest schema.** `internal/loopholedecl/keys.go`'s `topKeys` is the strict top-level census and `unknownKeyNotes` walks nested objects. HCH's table is otherwise rejected even if the Go struct exists. Add `keyHostCommandHints = "host_command_hints"`, an explicit nested-key census, and `KnownKeys` coverage. Extend `FuzzLoopholeDecl`, its `checkDecoded`, and checked-in seeds: this is an untrusted parser (TCB operating rule 3).
- **Frozen TOML equivalence.** `TestEveryShippedLoopholeIsTOMLAndDecodesToWhatItAlwaysDid` compares shipped TOML to frozen legacy JSON with `reflect.DeepEqual`. Record deliberate, named hint deltas in `internal/loopholedecl/shippedtoml_test.go`; do not delete or weaken the equivalence test.
- **No disk materialization in discovery.** `discoverAccessSources` calls `config.UserScopeSelectedPacksWithNotes()` and `packload.Embedded()`, which writes embedded-pack state. It is not the catalog-discovery seam for HCH-D2. `hostcmdcheck.CollectSnapshot` must enumerate `packs.FS` directly and collect selected-pack facts from read-only inputs. The broker forwarders remain protocol seams only.
- **CLI flag/TTY ordering.** `hostRunHost` currently checks `tty.IsTerminalFile` before calling `hostrun.ParseHostArgs`, while `ParseHostArgs` deliberately rejects `--json` and `--format`. On the host, bare `yolo host-run --json` / `--format ...` must be recognized and refused with the HCH-D1 pointer to `yolo host-run check` **before** the TTY refusal. Peel `--json` / `--format` only before `--` (skipping values for `-C` / `--name` and stopping at `--`) before handing execution arguments to `ParseHostArgs`; do not loosen that parser for host execution. Preserve exit `2` for `check` usage errors and exit `64` for bare in-jail `host-run`.
- **Context-free broker APIs.** A 2s timeout cannot cancel the existing broker forwarders. Buffer the result channel, race the call against the deadline, and preserve static `enabled_needs_grant` advice on timeout. Do not leak a later result into subsequent output.
- **Streams are part of the contract.** `emitDecisionWithExit` renders non-JSON prose to stderr, which is correct for bare in-jail `host-run` but wrong for `host-run check`. Check mode must render to stdout itself. Only JSON uses `env.Render(stdout, true)` or the corresponding checked emitter.
- **Help and docs.** `internal/cli/subhelp.go`'s `host-run` `valueFlags` must include `--format`, so `--format --help` is treated as a bad value rather than a help request. `internal/cli/help.go` hardcodes the root command summary; update it alongside `hostRunUsage` so `yolo --help`, `yolo docs`, and `yolo docs --reference` document `check`.
- **Host OS is launch-fact plumbing.** Expect `paths.HostOSEnv+"="+runtime.GOOS` in the container golden assertion, not a literal host OS. Register it in `sealedEnvAllowlist`, `knownLaunchYOLOEnvNames`, their tests/census, and the macOS-user plan. The backward-compatible fallback belongs in the hch2 collector, not hch1.
- **TCB path.** `.github/CODEOWNERS` owns `internal/macosuser/`. The hch1 commit must carry a `TCB-Audit:` trailer naming the `YOLO_HOST_OS` propagation invariant and both backend call-site tests.
- **Pin call sites, not helpers.** Removing host-run dispatch, access's unmatched branch, container assembly's OS env, or the macOS-user plan export must break a test. A helper-only test does not satisfy HCH.

## Tasks

### Task hch1: Add manifest hints and propagate the launcher host OS

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** `internal/loopholedecl` exposes `HostCommandHint` / `[[host_command_hints]]` with `commands`, `subcommands`, `arg_globs`, `rewrite`, `example`, and `narrowed_note`; strict and tolerant decoders know the top-level and nested keys without importing runtime packages.
  - **c2:** Validation covers non-empty `commands` or `arg_globs`, the `rewrite` enum and HCH-D3 defaults, executable requirements for `replace_bin` and `keep_argv`, required/forbidden fields for `template` and `advisory`, and valid `path.Match` globs. Fuzz invariants reject any accepted decoded object that violates those rules.
  - **c3:** The six named shipped manifests carry only the HCH-D3 hints. Git's explicit remote-touching subcommands provide the precedence input hch2 pins against `client_bin = "git"`; every shipped manifest decodes and `shippedtoml_test.go` records only deliberate post-legacy deltas.
  - **c4:** `paths.HostOSEnv` is `YOLO_HOST_OS`; container assembly and macOS-user plan construction emit `runtime.GOOS`; all env registrations, the container golden argv, the macOS-user env file, and the censuses pin that exact registration. `assemble_test.go` uses `runtime.GOOS` so macOS CI does not expect `linux`.

- **Settled, do not re-open:** HCH-D3 owns pack-owned hints and explicit-command suppression; HCH-D5 owns host-OS propagation. Core gets no loophole-name switch, and hch1 implements no fallback or evaluator behavior.
- **Tests first:** add focused decode/default/rejection tests, extend fuzz seeds and `checkDecoded`, and add call-site failures for `YOLO_HOST_OS`. First run `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/loopholedecl ./internal/paths ./internal/cli/run ./internal/macosuser -run 'HostCommandHint|HostOS|HostOSEnv|UnknownYOLO|Sealed'` and confirm the new tests fail for the missing schema/fact.
- **Change:** schema and validation stay in `internal/loopholedecl`; the six hint declarations stay in pack-owned TOML. Add the environment fact at the existing container and macOS-user seams only.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/loopholedecl ./internal/packload ./internal/paths ./internal/cli/run ./internal/macosuser`.
- **Fence:** no `internal/hostcmdcheck`, CLI wiring, broker discovery, fallback inference, or launch behavior beyond the OS fact.
- **Commit:** `feat(loopholes): add host command hints and host OS`, with `TCB-Audit:` naming the launch OS fact and the tests that pin both backend call sites.
- **Report:** red/green command, exact six-manifest census, container/macOS-user propagation, and any unverified native macOS witness.

### Task hch2: Build the zero-side-effect checker and wire its CLI entries

- **After:** hch1
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** The pure engine implements `Evaluate`, `ProjectEnvelope`, and `RenderHuman`: `env` / `sudo` normalization; yolo-verb and `PrintsGHCredential` safety; automatic plus explicit hint derivation and suppression; host-OS filtering; all five standing states; deterministic multi-match order; exact HCH-D1/HCH-D4/HCH-D6 command advice; and uniform HCH-D7 bypass-token projection.
  - **c2:** `CollectSnapshot` reads env, `loopholegrant.ReadSnapshot`, shipped `packs.FS`, and selected third-party manifests read-only; infers host OS for pre-existing jails by the exact HCH-D5 fallback; accepts the CLI-injected Apple Container admission facts/predicate; probes at most one matched selected live broker with `evaluate` under a 2s bound; and turns absent/corrupt/unreachable facts into warnings, never fabricated standing.
  - **c3:** `yolo host-run check [--json|--format json] [-C DIR] [--name LABEL] -- COMMAND` writes default advice to stdout, JSON to stdout, usage errors to stderr, and uses Goldfish exit codes. Bare in-jail `host-run` calls the same engine but preserves existing stderr framing, exit 64, and ordinary-command paste line. Bare host `host-run` still executes only through its established terminal path, with HCH-D1 JSON/format refusal performed before the TTY check.
  - **c4:** The no-selected-broker branch in `runAccessCommand` consults the same catalog matcher without calling `discoverAccessSources` or `packload.Embedded()`, names a matching shipped/unselected loophole or broker, points to `yolo host-run check`, and preserves existing evaluate/ask behavior and exit 69.
  - **c5:** `--format` is registered as a `host-run` value flag in `internal/cli/subhelp.go`; `internal/cli/help.go` plus `hostRunUsage` and `yolo docs` document check; help and docs preserve existing host-terminal/GH-credential text. The read-only command is in `TestYoloGoldfishLevel2Conformance` with a zero-side-effect assertion.

- **Settled, do not re-open:** HCH-D1 owns streams and exits, HCH-D2 owns the pure/effectful split and timeout, HCH-D4 owns policy ordering, HCH-D5 owns truthful standing, HCH-D6 owns ordering, and HCH-D7 owns envelope invariants. Plain output retains the verbatim caller command even when envelope action entries use a bypass-free pointer.
- **Preconditions:** prove the collector does not call `packload.Embedded()`, the admission predicate is injected by `internal/cli`, and an unselected broker never receives a live call. Prove each existing broker function is actually used by the production branch before wrapping it.
- **Tests first:** add caller-driven failures such as `TestHostRunCheck...` and `TestAccessDiscovers...` at `internal/cli` before helper tests. In `internal/hostcmdcheck`, table-test on-host allow, unmatched ask, local `git status` versus `git push`, multi-match `aws`, active `aws-auth` advisory, Apple Container facts, every standing state, approval/GH refusal, and `--force` / `--no-verify`. Add collector host-OS fallback, no-materialization, missing-snapshot, and broker-timeout tests with injected files/env and a deadline seam. Add a failed `clitest.AssertZeroSideEffects` invocation to the CLI/docs route. Red command: `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -race -timeout 120s ./internal/hostcmdcheck ./internal/cli -run 'HostRunCheck|AccessDiscovers|HostCommand|CollectSnapshot|Goldfish'`.
- **Change:** isolate all pure decisions and rendering in `internal/hostcmdcheck`. Keep parsing, collection orchestration, output streams, and legacy exit-64/69 behavior in `internal/cli`. Peel check JSON/format flags from bare host arguments only for the HCH-D1 refusal; leave `hostrun.ParseHostArgs` strict. Use one existing broker `evaluate` path and a buffered goroutine/deadline pattern; never emulate broker protocol logic. In `ProjectEnvelope`, preserve exact commands in details and replace only forbidden-token action entries.
- **Gates:** run the targeted race test; keep `TestHostRunHelp`, `TestMainRoutesHostRunBeforeTheFrontDoor`, and bare in-jail refusal tests green. Run `just build-dev-bundle`, then from a throwaway workspace invoke the emitted launcher by absolute path for `host-run check --help` and a non-writing `host-run check -- echo hi`. A nested jail cannot prove rootless networking or host-loopback reachability; do not report that as settled by this smoke.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -race -timeout 120s ./internal/hostcmdcheck ./internal/cli`.
- **Fence:** no briefing edits, config schema, execution of the supplied argv, mailbox creation, approval filing, ceiling mutation, or pack mutation.
- **Commit:** `feat(host-run): check host commands before handoff`.
- **Report:** red/green race command, zero-side-effect witness, stream/exit checks (including host pre-TTY flag refusal), broker-timeout result, dev-bundle smoke, and nested-jail limitations.

### Task hch3: Route the briefing through the live checker

- **After:** hch2
- **Seat:** build
- **Waits on questions:** none
- **Criteria:**
  - **c1:** The existing **Host-only work** bullet names `yolo host-run check [--name <id>] -- <cmd>` first, with no new bullet and no command-to-pack matrix.
  - **c2:** `hostRunSection()` adds no more than two lines naming `yolo host-run check [--json] [--name <fresh-label>] -- <command>` as the self-teaching step before the paste-line procedure.
  - **c3:** `briefing_hostrun_test.go` pins the core and topic wording; host-run-before-approve and `TestNoBuiltinSkillRoutesAnApprovalThroughHostRun` remain green; every reference core remains at or below `coreBudget = 1800` bytes.

- **Settled, do not re-open:** HCH-D8 keeps the live binary as the source of truth, preserves one existing core bullet, and forbids a duplicated loophole table.
- **Tests first:** update exact-substring expectations in `TestTheJailBriefingFrontLoadsHostOnlyWork` and `TestRenderBuiltinSkillsKeepsHostRunProcedureInHostRequestsTopic`; confirm old production text fails. Red command: `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/jailcontent -run 'HostOnlyWork|HostRunProcedure|CoreFitsItsBudget|NoBuiltinSkillRoutesAnApproval'`.
- **Change:** edit only the established core sentence and `hostRunSection()` pointer, then update call-site tests and stronger budget diagnostics if needed. Preserve `yolo wait`, human approval, and refusal-menu wording.
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/jailcontent`.
- **Fence:** no new skill, no new core bullet, and no static loophole/broker matrix.
- **Commit:** `docs(briefings): steer host work through checker`.
- **Report:** red/green test, measured core bytes for every reference setup, and confirmation that approval text is not routed through host-run.

## Ships with

- **Whole landing:** `just check-ci` once on the combined final tree; relevant hch1/hch2/hch3 commands while iterating only. Because hch2 changes the launch-facing host-run path, the landing gate also runs the full integration suite once, plus targeted searches/tests for every changed symbol.
- **Required test rewrites:** `TestEveryShippedLoopholeIsTOMLAndDecodesToWhatItAlwaysDid` gains explicit hint deltas; `TestTheJailBriefingFrontLoadsHostOnlyWork` changes its two old substrings; `TestHostRunHelp` keeps its prior host-terminal/GH refusal sentences while adding check mode. These are intentional contract changes, not tests to delete or bypass.
- **Goldfish conformance:** `TestYoloGoldfishLevel2Conformance`'s read-only list includes a real `host-run check` invocation; the new CLI branch is also checked with `clitest.AssertZeroSideEffects`; every JSON branch passes `decision.Validate` with zero violations.
- **Documentation review:** when implementation lands, recheck `docs/reference/host-run-mailbox.md` for the read-only preflight and unchanged exit-64/credential behavior, and `docs/reference/loophole-system.md` for the additive manifest key. Edit only claims the implementation changes; do not duplicate the design's command matrix.
- **Observable acceptance:** granted executable loopholes produce an exact in-jail command; unselected/ungranted packs disclose permanent enablement beside one one-off host-run; approvals and credential printing omit host-run; `aws-auth` never allows the AWS CLI; `git status` does not match the broker while `git push` does; platform and multi-match ordering are deterministic; and every checker invocation leaves `HOME`, `TMPDIR`, and workspace unchanged.
- **Repository test norms:** wrap Go tests with `umask 022 && python3 scripts/tmp-leak-gate.py`; use `filepath.EvalSymlinks(t.TempDir())` for newly minted path fixtures; do not add `t.Parallel()` to `integration/`; and rerun `python3 scripts/completion-census.py` before landing if a new test reads files outside its own package.
- **Cheap choices vs. owner decisions:** result field names, internal file split, warning wording, and bounded in-memory table layout are implementation choices if behavior and schemas stay fixed. Stop and ask before changing trust actors, exits, streams, schema version, match precedence, fallback order, advisory executability, broker protocol, or any `HCH-D1`–`HCH-D8` decision.

## Don't

- **Don't** hardcode shipped loophole or pack names in core, or read `packload.Embedded()` from the zero-side-effect checker.
- **Don't** execute, shell-parse, file an approval for, or mutate a ceiling for the supplied command.
- **Don't** let an `advisory` hint elevate to `enabled_ready` / `allow`.
- **Don't** let local `git status` match the explicit Git broker remote-command hint.
- **Don't** replace verbatim `--force` / `--no-verify` commands in details or plain output; replace only Goldfish action entries with HCH-D7's pointers.
- **Don't** let a timeout, missing snapshot, Apple Container limitation, or unreadable third-party pack fabricate active standing.
- **Don't** grow the briefing with a static cheat-sheet or raise its 1,800-byte budget.
- **Don't** add a `CHANGELOG.md` entry; release notes are written at release time.

## Combined landing receipt

Acceptance is the design's [observable completion matrix](host-command-checker.md#4-failure-paths-degenerate-inputs-and-observability), plus the existing host-run, access, Goldfish, and briefing invariants named above. Keep implementation commits separate and ordered. At landing, record the exact commands and platform limits; a nested jail's success is not evidence for rootless-only or reachability-shaped behavior.
