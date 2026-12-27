---
title: "Program delivery: how executable content gets into a jail"
status: current
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - internal/entrypoint/boot.go
  - internal/entrypoint/shims.go
  - internal/entrypoint/shell.go
  - internal/entrypoint/launchercollision.go
  - internal/entrypoint/agentupdates.go
  - internal/entrypoint/updatebound.go
  - internal/entrypoint/serverrefresh.go
  - internal/entrypoint/reconcile.go
  - internal/entrypoint/catalog.go
  - internal/entrypoint/orphanremove.go
  - internal/entrypoint/capturereceipt.go
  - internal/config/agentupdates.go
  - internal/config/programs.go
  - internal/config/derived.go
  - internal/config/config.go
  - internal/cli/programs.go
  - internal/cli/packupdate.go
  - internal/cli/programnpm.go
  - internal/cli/programcapturehost.go
  - internal/notty/notty.go
  - internal/packdecl/packdecl.go
tags: [packs, uniformity, delivery, pinning, npm, mise, image, evergreen, reference]
summary: "The front of the program-delivery reference: the four delivery classes, the two dependency classes (agent vs. project, P1–P6), the three tiers of control, scope split and ecosystem lockfiles, via enum tolerance, machine-level program preparation, and which page answers which question."
---

# Program delivery: how executable content gets into a jail

**Status:** Verified 2026-12-03 against `d6e0b8df6`. Graduated from `docs/design/program-delivery.md`,
which git history keeps. **MEASURED:** core delivery, receipts (`<workspace>/.yolo/receipts.jsonl`),
offline reconcile (`yolo programs ls`), orphan catalog and removal (`yolo programs remove`,
`programs.autoprune`), evergreen agent updates with B2's PATH reorder and A7's version prune,
detached bounded update acts (`no-terminal`), MCP/LSP transitive refresh, install capture slices
1–7, [`OQ-PD23`](rulings.md#OQ-PD23)'s ordinary npm route (cold/warm launch, materialization, `--update`, timer progress,
and `agent_updates = false` in a nested launch on 2026-11-13), and [`OQ-PD19`](rulings.md#oq-pd19)–[`OQ-PD21`](rulings.md#oq-pd21) (pinned by
unit tests). **UNMEASURED:** `macos-user` capture materialize (H4, tracked in
[`install-capture.md`](../install-capture.md)) on a Mac, and [`OQ-PD23`](rulings.md#OQ-PD23)'s external real
rootless-host, native Darwin (Apple Container / Seatbelt), and controlled cold/warm timing
acceptance (tracked in
[`launch-update-preparation-plan.md`](../../design/launch-update-preparation-plan.md#ordinary-cli-and-mcp-capture)).

Executable content reaches a jail through four mechanisms — **baked**, **regenerated**,
**installed-and-kept**, and **mounted** — and serves one of two dependency classes — **agent**
(evergreen) or **project** (reproducible). Every uniformity, update, refusal, receipt, and removal
rule in yolo hangs on those two axes.

## Which page answers which question

| Page | Owns |
| :--- | :--- |
| **This page** (`README.md`) | The four delivery classes, principles P1–P6, agent vs. project dependencies, three tiers of control, scope split and `mise.lock`, `via` enum tolerance, machine-level program preparation ([`OQ-PD23`](rulings.md#OQ-PD23)), and boundaries with sibling references |
| [evergreen-and-updates.md](evergreen-and-updates.md) | Evergreen agent updates, B2 PATH order, [active mise tools](evergreen-and-updates.md#active-mise-tools), and collision check (`pnpm` mise delegation), `agent_updates` policy (`launch` / `next-launch` / `false`), update verbs, detached bounded update acts, MCP/LSP transitive refresh, install-prefix lock, `yolo pack update`, per-agent delivery table, and vendor-compatibility holds |
| [live-pack-program-upgrade.md](live-pack-program-upgrade.md) | Live in-jail pack program upgrades (`yolo pack upgrade`): trust equivalence, the host-side invariants, the `:ro` live-programs `PATH` anchor, the loopback-TLS doorway, and per-setup parity ([`LPU-D1`](live-pack-program-upgrade.md#LPU-D1)–[`LPU-D6`](live-pack-program-upgrade.md#LPU-D6)). |
| [no-fallback.md](no-fallback.md) | `PD-NF1` no silent fallback to an older version, refusal shape, `YOLO_USE_INSTALLED`, post-failure upstream probing, Ctrl-C / busy-lock / moved-declaration / patched-build / ordinary-prep rules, and the full path inventory |
| [receipts-and-removal.md](receipts-and-removal.md) | `<workspace>/.yolo/receipts.jsonl`, offline reconcile (`yolo programs ls`), orphan catalog, `yolo programs remove [--apply]`, and `programs.autoprune` (user-scope only, `$GOBIN` exclusion, macos-user confined roots, `env_sources` `YOLO_` exclusion) |
| [rulings.md](rulings.md) | Every settled ruling and implementation decision by ID ([`OQ-PD1`](rulings.md#OQ-PD1)–[`OQ-PD31`](rulings.md#OQ-PD31), [`OQ-NI1`](rulings.md#OQ-NI1), `PD-NF1`–`PD-NF8`), plus retired dispositions against `trust-paths.md` and `image-staging-vs-baking.md` |

**Reads with:** [`install-capture.md`](../install-capture.md) (capture-and-repackage for
`via: "installer"` programs), [`program-readiness.md`](../program-readiness.md) (eager cold install
at launch vs. lazy currency at invocation),
[`agent-program-runtimes.md`](../agent-program-runtimes.md) (declared Node floors for npm programs),
[`host-agent-environment.md`](../host-agent-environment.md) (the host agent floor and host launch
PATH), [`agent-cli-copies.md`](../agent-cli-copies.md) (the N and V copy axes, reflink, and A7's
V-axis prune), [`patched-forks.md`](../patched-forks.md) (`via: "source"` forks and patched builds),
[`image-staging-vs-baking.md`](../image-staging-vs-baking.md) (image cost model and mounted prefix),
[`storage-and-config.md`](../storage-and-config.md) (storage lifetimes),
[`trust-paths.md`](../trust-paths.md) (trust boundaries), and
[`provisioner-sets.md`](../provisioner-sets.md) (host-notch project dependencies).

---

## Principles (P1–P6)

- **P1. Uniformity is three properties, not one:** *determinism* (same declaration → same bytes),
  *removal* (dropping a declaration removes the bytes), and *scope agreement* (the record and the
  bytes have matching reach and lifetime).
- **P2. Cadence decides venue.** Bake what moves on yolo's own release cadence; deliver at launch
  what moves on someone else's ([`image-staging-vs-baking.md`](../image-staging-vs-baking.md#cost-model)).
- **P3. Every delivery leaves a receipt.** Asked-for name, resolver, resolved identity, landing
  path, and time (`<workspace>/.yolo/receipts.jsonl`, plus capture manifests for `via: "installer"`).
- **P4. The unit is a delegated resolution, not an npm package.** Anywhere yolo declares a name and
  a third party decides the bytes (`program via npm`, `program via installer`, LSP recipes, mise
  tools, `npx -y` MCP argvs), the same classification and lifecycle apply.
- **P5. Regenerated beats installed.** Content re-derived every launch cannot diverge; content
  installed once and kept can. Where a mechanism can be regenerated, that beats pinning it in place.
- **P6. Class decides policy; mechanism decides implementation** ([`OQ-PD11`](rulings.md#OQ-PD11)).
  Whether a dependency is evergreen or pinned is decided by who it serves (agent vs. project), never
  inferred from `via` or the tier of control.

---

## Four delivery classes

| Class | What it is | Re-derived? | Record of resolution | Uniform? |
| :--- | :--- | :--- | :--- | :--- |
| **Baked** | nixpkgs closure, shipped Go binaries (`flake.nix`'s `shippedBinaries`), `mise` itself | per image build, hermetic (`-mod=vendor`) | `flake.lock` + image load sentinel | Provably |
| **Regenerated** | pack trees (`pack-trees/` staged per launch), skills, briefings, config surfaces, shims, launchers | every launch | none needed | Given binary + pack commit |
| **Installed-and-kept** | `program via npm`, `program via installer`, `program via source`, LSP servers, mise tools, `npx -y` MCP packages | never (reconciled offline) | `<workspace>/.yolo/receipts.jsonl`, `mise.lock`, capture manifests | Governed by class (P6), receipts, reconcile, and removal |
| **Mounted** | `/workspace`, `/home/agent`, `/mise`, `/ctx/*` | n/a | n/a | Inherits its source |

The design rule is to make the installed-and-kept class behave like the first or second class:
either re-derived on launch, or a recorded resolution materialized from a content-addressed store
and reconciled offline against disk.

---

## Two dependency classes: agent vs. project

A dependency's update policy is determined by **who it serves**, never by how it is distributed
([`OQ-PD11`](rulings.md#OQ-PD11)):

| | Agent dependency | Project dependency |
| :--- | :--- | :--- |
| **Serves** | The coding agent (`claude`, `pi`, `codex`, `copilot`, `agy`, `opencode`, `omp`, and the MCP/LSP servers agents drive) | The work in `/workspace` (`mise_tools`, `packages`, nixpkgs, `flake.lock`) |
| **Wants** | Current (evergreen) | Reproducible (pinned) |
| **Pin** | None by default — one narrow exception for pack-declared vendor-compatibility holds ([`OQ-PD21`](rulings.md#oq-pd21)) | Required, at the declaration's home ([`OQ-PD1`](rulings.md#OQ-PD1)) |
| **Resolution** | At the agent's own invocation, throttled ([`OQ-PD12`](rulings.md#OQ-PD12), [`LU-D1`](../launcher-update-per-jail-start.md#LU-D1)) | Explicit act only (never upgraded silently at boot, [`OQ-PD3`](rulings.md#OQ-PD3)) |
| **Record** | Observation receipt (*what did I run*) | Lockfile (*what must I run*) |

A project's own package manager (`package.json`, `go.mod`, `Cargo.toml`, `requirements.txt`) is
outside yolo's scope: the project's own tooling and lockfile govern it.

---

## Three tiers of control and the lifecycle

Each delegated resolution implements a six-verb lifecycle — `declare → resolve → record →
materialize → reconcile → remove` — with **N native records under one reader**
([`OQ-PD5`](rulings.md#OQ-PD5)). Only a resolver parses its own lockfile or receipt; yolo does not
maintain a duplicate parallel ledger.

| Tier | Meaning | Members | Uniformity promise |
| :--- | :--- | :--- | :--- |
| **Managed** | yolo runs the install | `program via npm`, `program via installer`, `program via source`, LSP recipes | All six verbs |
| **Observed** | A third party installs into a store yolo mounts | `mise` (with `/mise` shared machine-wide; a repo's `mise.lock` governs resolution so mutable aliases are bypassed) | Record and compare; obeying uses the third party's own lockfile |
| **Unmanaged** | yolo never sees the resolution | `npx -y <pkg>` in an MCP argv; vendor CLI self-updaters (claude, agy, copilot) | None — enumerated rather than silently claimed; install capture provides an immutable reference for `via: "installer"` |

## Scope split and ecosystem lockfiles

The record follows the declaration's scope, and bytes live in content-addressed or versioned
machine stores ([`OQ-PD1`](rulings.md#OQ-PD1), [`OQ-PD2`](rulings.md#OQ-PD2),
[`OQ-PD9`](rulings.md#OQ-PD9)):

- **Project toolchains (`mise.toml`, `flake.nix`):** repo-committed native lockfiles (`mise.lock`,
  `flake.lock`) govern resolution against the shared `/mise` versioned install directories and
  `/nix/store`. A launch runs `mise install` from the lock and never `mise upgrade --yes`
  ([`OQ-PD3`](rulings.md#OQ-PD3)).
- **Agent CLIs and managed programs (`packs`):** user-scoped declarations with no reproducibility
  pin (`packs.lock.json` is for fetched pack commits, not npm/installer program pins — retired by
  [`OQ-PD19`](rulings.md#oq-pd19)). Each realization logs what it installed in
  `<workspace>/.yolo/receipts.jsonl` ([receipts-and-removal.md](receipts-and-removal.md)).

## `via` enum tolerance

`packdecl.DecodeTolerant` skips a `program` contribution whose non-empty `via` value the current
build does not recognize, recording a skip note (`unknownViaSkip` in `internal/packdecl/packdecl.go`)
instead of refusing the boot. Strict `Decode` refuses unknown `via` values, and an empty `via` stays
fatal on both paths. Known `via` values today are `npm`, `installer`, and `source`
([`patched-forks.md`](../patched-forks.md)).

## Machine-level program preparation

Ordinary CLI and yolo-installed MCP programs **prepare once per machine** under a sealed,
credential-free producer under selected pack authority, then reuse immutable admitted artifacts
across workspaces ([`OQ-PD23`](rulings.md#OQ-PD23); `internal/capture/programinputs.go`,
`internal/cli/programnpm.go`, `internal/cli/programcapturehost.go`,
`internal/entrypoint/capturereceipt.go`):

- Reuse requires matching resolved source, recipe, platform/runtime, Node ABI where applicable,
  dependency inputs, and validated provenance. No login, config, credential, or session state is
  captured.
- Admission makes bytes available; launch/apply selects and materializes them without mutating
  running sessions or attach's generation. Explicit source pins and version constraints remain
  binding.
- Warm invocation validates the actual runtime before exec or marker success without installing or
  mutating receipts. Customized or unobserved runtimes and unsupported platforms keep their declared
  bounded installer route, with unsupported preparation inspectable.
- Failed candidate checks and retries follow [`PD-NF8`](no-fallback.md#exceptions-and-adjacent-rules-pd-nf4pd-nf8).
- Capture store growth is bounded automatically under [`GC-D3`](../../design/automatic-store-gc.md#GC-D3)
  (24 GiB high / 18 GiB target logical bytes, 1,000 high / 750 target global complete keys, 30-day
  unused / 7-day superseded windows, and free-space pressure overrides) with a cooperative
  publication/reader retirement fence. Lasting historical exact-key availability after live
  obligations release requires an explicit durable pin (`yolo capture pin <key>`,
  `yolo capture unpin <key>`, `yolo capture pins`; [`GC-D4`](../../design/automatic-store-gc.md#GC-D4)).
  Under protected overage, discretionary prewarming and new cache admissions stop while existing
  viable launches continue and required builds fail safely when temporary capacity cannot be
  reserved.
- Remaining external runtime acceptance (real rootless host, native Darwin, controlled cold/warm
  timing) is tracked in
  [`launch-update-preparation-plan.md`](../../design/launch-update-preparation-plan.md#ordinary-cli-and-mcp-capture).

## What this reference does not cover

- **Security, consent, and supply-chain integrity:** [`trust-paths.md`](../trust-paths.md)
  (a receipt records *what you got*, not publisher attestation).
- **Install capture internals (delta, reflink, relocation, auto-capture, reap):**
  [`install-capture.md`](../install-capture.md).
- **Eager cold install at launch:** [`program-readiness.md`](../program-readiness.md).
- **Node floors for npm programs:** [`agent-program-runtimes.md`](../agent-program-runtimes.md).
- **Host-notch project provisioners:** [`provisioner-sets.md`](../provisioner-sets.md)
  ([`OQ-PD16`](rulings.md#OQ-PD16)).
- **Image baking cost model and `packages:` scope:**
  [`image-staging-vs-baking.md`](../image-staging-vs-baking.md).
