---
title: "The pack system: implementation plan for PK-D2, PK-D3, and PK-D4"
date: 2026-12-03
status: accepted
stage: DECIDED
planning-actions: none
next: "Build the three independent tasks below (pk-d2-host-list-prune, pk-d3-promote-list-capture, pk-d4-lua-sandbox-pointer-strip), then advance docs/reference/pack-system.md to CURRENT"
depends-on: [pack-system.md]
tags: [plan, packs, config-list, promote, luahook, host-apply]
summary: "Tree-grounded build handoff for the three unbuilt designer decisions in docs/reference/pack-system.md: PK-D2 (withdraw inserted config-list entries in the host drop prune behind R3's prompt), PK-D3 (lift ListRecord add/remove in yolo config promote), and PK-D4 (strip Go pointer addresses from Lua sandbox tostring/string.format)."
---

# The pack system: implementation plan for PK-D2, PK-D3, and PK-D4

**Status:** 2026-12-03. Grounded against `7e1c3a029`. `PK-D1`, `PK-D5`, and `PK-D6` in
[`pack-system.md`](pack-system.md) require no code change; `PK-D2`, `PK-D3`, and `PK-D4` are
unbuilt and independent of one another.
**Reference / decisions:** [`pack-system.md`](pack-system.md) (all six remaining open questions
settled as designer decisions [`PK-D1`](pack-system.md#PK-D1)–[`PK-D6`](pack-system.md#PK-D6),
reversible by the owner).

Precedence: [`pack-system.md`](pack-system.md) wins on behavior, the tree wins on fact
(cosmetic drift only: follow the tree and say so in the report), and this file is advice and
the first thing to be wrong. **Stop and report** if a named seam does not exist, a settled
decision contradicts the tree, a change must cross a task's paths, or a gate fails outside the
task's scope.

## Tree facts this plan rests on

Checked at `7e1c3a029`:

- **Host drop prune (`PK-D2`):**
  - `entrypoint.PruneHostOverlayKeys` (`internal/entrypoint/hostoverlayprune.go`) walks
    `hostOverlaySurfaces(candidates, e.renderTarget().Profile())` over `candidates`
    (`resolved ∪ shipped`), refuses `active == nil`, reads `prismProvenancePath`, and rewrites
    host files via `readRMWSource` → `encodeSurfaceObject` → `writeInPlaceString`.
  - `entrypoint.revertListEntries` (`internal/entrypoint/hostrevert.go`) already removes
    `agentcfg.ListInsertRecord.Inserted` entries from an `*jsonx.OrderedMap` and deletes an
    emptied top-level key whose provenance is `agentcfg.LayerConfigList`.
  - `render.Target.ListRecordPath(agent, name)` (`internal/render/target.go`) resolves the
    host `rmw` insert record (`*.list-record.json`), read by `readListRecord` in
    `internal/entrypoint/prism.go`.
  - `planOverlayKeyRetirement` (`internal/cli/applyhostoverlaykeys.go`) feeds
    `pruneDroppedPackOutput` (`internal/cli/applyhostprune.go`) and
    `confirmDroppedPackRetire` (`internal/cli/applyhostprune.go`), called from two sites in
    `internal/cli/apply.go` (the zero-packs early return and the post-render tail).
    `hostApplySurvey` (`internal/cli/hostapplysurvey.go`) tracks observe-posture retire counts
    (`noteDroppedRetire`, `noteDeclinedRetire`).
- **Config promote (`PK-D3`):**
  - `promoteListNote` (`internal/cli/configpromote.go`) currently reads
    `t.wsListCaptureFile(s.Agent, s.Name)` via `agentcfg.ListCaptureRecords` and prints a
    "not promotable yet" note; `classifyPromoteSurface` does not turn `ListRecord` entries into
    promotable items.
  - `buildPromoteWrite` / `applyPromotion` (`internal/cli/configpromotewrite.go`) writes
    `pack.json` (refusing `pack.jsonc` and fetched/embedded packs) and resets promoted keys
    from the capture overlay via `agentcfg.DeleteOverlayKeys`, using per-file pre-images
    (`promoteFileWrite`) so a failure rolls back every touched file atomically.
  - `packdecl.KindConfigList` (`internal/packdecl/kinds.go`, `internal/packdecl/contributes.go`)
    already accepts both `"add"` and `"remove"` whole-value arrays on one contribution
    (`surface`, `path`, `add`, `remove`).
  - `internal/agentcfg/listcontrib.go` owns `ListRecord`, `ParseListCapture`,
    `ListCaptureRecords`, and `marshalListCapture` (unexported today).
- **Lua sandbox (`PK-D4`):**
  - `openSandboxLibs` (`internal/agentcfg/luahook/vm.go`) opens `base`, `table`, `string`,
    and `math`, then strips `ForbiddenGlobals` and `extraStrippedGlobals` (including
    `math.random` and `math.randomseed`).
  - In vendored gopher-lua (`vendor/github.com/yuin/gopher-lua/stringlib.go`, `strFormat`),
    `string.format` forwards raw `lua.LValue` arguments directly to `fmt.Sprintf(str, args...)`.
    Reference types (`*lua.LTable`, `*lua.LFunction`, `*lua.LUserData`, `*lua.LState`,
    `lua.LChannel`) therefore leak Go pointer addresses through `LValue.String()` (`%s`, `%v`,
    `%+v`, `%#v`, `%q`) AND through `%p`.
  - `OpenString` binds the `string` table as the string metatable's `__index`, so replacing
    `string.format` in that table covers both `string.format(...)` and `("..."):format(...)`.

## Map

| Path | Change | Task |
| :--- | :--- | :--- |
| `internal/entrypoint/hostoverlayprune.go` (or sibling `hostlistprune.go`), `internal/entrypoint/hostoverlayprune_test.go` | withdraw `ListInsertRecord.Inserted` entries for dropped owning packs (observe + assert), reusing `revertListEntries` and clearing the insert record | pk-d2-host-list-prune |
| `internal/cli/applyhostoverlaykeys.go`, `internal/cli/applyhostprune.go`, `internal/cli/apply.go`, `internal/cli/hostapplysurvey.go`, `internal/cli/applyhostoverlaykeys_test.go`, `internal/cli/applyhostprune_test.go` | plan, preview, prompt (one R3 confirm), and commit dropped list-entry withdrawals alongside overlay keys | pk-d2-host-list-prune |
| `internal/agentcfg/listcontrib.go`, `internal/agentcfg/listcontrib_test.go` | helper to delete promoted `add`/`remove` entries from a `.list-capture.json` sidecar returning a pre-image (twin of `DeleteOverlayKeys`) | pk-d3-promote-list-capture |
| `internal/cli/configpromote.go`, `internal/cli/configpromotewrite.go`, `internal/cli/configpromote_test.go` | classify `ListRecord` `add`/`remove` per surface, preview exact entries, write one `config-list` contribution per `(surface, path)` into `pack.json`, and clear `.list-capture.json` under the shared rollback | pk-d3-promote-list-capture |
| `internal/agentcfg/luahook/vm.go`, `internal/agentcfg/luahook/derivesandbox_test.go` | replace `tostring` and wrap `string.format` in `openSandboxLibs` so reference values without `__tostring` render as their type name alone with no Go pointer address | pk-d4-lua-sandbox-pointer-strip |
| `docs/reference/pack-system.md`, `docs/reference/pack-system-plan.md` | mark `PK-D2`/`PK-D3`/`PK-D4` built as each lands; advance [`pack-system.md`](pack-system.md) to `CURRENT` and retire this plan once all three are built | all three (final task advances stage) |

## Reuse and traps

- **PK-D2 — only prune surfaces whose owning pack is NOT in `active`.** `ListInsertRecord`
  carries no pack name per entry. When a surface's owning pack IS still in `active`,
  `RenderHostPack` already reconciles its `config-list` entries against the live contributors
  (withdrawing any dropped contributor's entries and keeping live ones). Pruning
  `ListInsertRecord.Inserted` for an active owner would delete live entries! Track the owning
  pack name alongside each candidate surface (or check `!active[ownerPack]`) before treating
  `ListInsertRecord.Inserted` as orphaned.
- **PK-D2 — one R3 prompt, never two.** Dropped list entries ride the same
  `confirmDroppedPackRetire` prompt as dropped skills/files and dropped overlay keys, and
  both call sites in `internal/cli/apply.go` (the zero-packs branch and the main branch) must
  plan and pass them.
- **PK-D2 — clear or update the insert record on assert.** After removing entries via
  `revertListEntries`, clear `Inserted` (or remove the `.list-record.json` file when empty and
  no `Declined` entries remain, matching `hostrevert.go`) and update provenance if
  `revertListEntries` deleted a top-level key whose provenance was `agentcfg.LayerConfigList`,
  so a second `yolo host apply` has nothing left to prompt on.
- **PK-D3 — preview exact list entries.** `configpromotesensitive.go` inspects JSON object key
  names, not string list values, so the human preview must print the exact `add` and `remove`
  entries before `--accept-promotion` writes them. Keep `--plan --json` honest about its
  no-secret-values contract or document any list-entry field carefully against existing
  `configpromote_test.go` invariants.
- **PK-D3 — single-transaction rollback.** `pack.json`, `.overlay.json`, and
  `.list-capture.json` must all be in the same `promoteWrite` pre-image slice so a write
  failure leaves neither a half-promoted manifest nor a half-cleared sidecar. If a surface has
  only list captures and zero overlay key captures, `yolo config promote` must still promote
  them (not exit with "Nothing to promote").
- **PK-D3 — `--keys` filter.** When `--keys` is passed, match a list path against its first
  JSON-pointer token (e.g., `--keys packages` matches `/packages`), so `--keys` works
  consistently without rejecting a captured list path as "not captured".
- **PK-D4 — `string.format` passes raw `LValue`s to `fmt.Sprintf`.** Simply replacing global
  `tostring` does NOT fix `string.format("%s", t)` or `string.format("%p", t)` in gopher-lua.
  The `string.format` wrapper must convert every reference-typed argument (`LTTable`,
  `LTFunction`, `LTUserData`, `LTThread`, `LTChannel`) to `lua.LString` via the sandbox's
  `sandboxToString(L, lv)` before delegating to the original `string.format` (or `fmt.Sprintf`),
  which closes `%s`, `%v`, `%+v`, `%#v`, `%q`, `%p`, and `("..."):format(...)` together while
  still honoring a custom `__tostring` metamethod.

## Tasks

### Task pk-d2-host-list-prune: Withdraw inserted `config-list` entries in the host drop prune (`PK-D2`)

- **After:** none
- **Waits on questions:** none
- **Paths:** `internal/entrypoint/hostoverlayprune.go` (or new `internal/entrypoint/hostlistprune.go`), `internal/entrypoint/hostoverlayprune_test.go`, `internal/cli/applyhostoverlaykeys.go`, `internal/cli/applyhostprune.go`, `internal/cli/apply.go`, `internal/cli/hostapplysurvey.go`, `internal/cli/applyhostoverlaykeys_test.go`, `internal/cli/applyhostprune_test.go`
- **Criteria:**
  - **c1:** `entrypoint` exposes a host list-entry prune pass (either a sibling `PruneHostListEntries` or an extension of `PruneHostOverlayKeys`) that walks the same `candidates` (`resolved ∪ shipped`) surface set, refuses `active == nil`, skips surfaces whose owning pack is still in `active`, and reports every `ListInsertRecord.Inserted` entry still present in the host file grouped by surface (`agent/name`, path, pointer, entry).
  - **c2:** In observe posture (`observe: true`), it writes nothing; in assert posture (`observe: false`), it removes the orphaned entries via `revertListEntries`, preserves surrounding file content/comments via `encodeSurfaceObject` + `writeInPlaceString`, updates provenance if a `config-list`-owned top-level key was emptied and deleted, and clears the withdrawn entries from `.list-record.json` so a second run finds nothing to prune.
  - **c3:** `yolo host apply` plans the list-entry withdrawal at both `pruneDroppedPackOutput` call sites in `internal/cli/apply.go` (including the zero-packs branch), shows the planned entries in dry-run output and in `confirmDroppedPackRetire`'s single shared R3 confirmation prompt alongside dropped paths and overlay keys, and commits only after confirmation.
  - **c4:** Unit tests cover: dropped owner + contributor withdraws inserted entries and leaves user-added entries untouched; active owner is skipped (live entries untouched); observe writes nothing; declining R3's prompt writes nothing; confirming removes entries and makes the next apply a no-op; `nil` active set is refused.
  - **c5:** `python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/entrypoint ./internal/cli` passes (excluding unrelated pre-existing trunk failures if any).

### Task pk-d3-promote-list-capture: Lift `ListRecord` `add`/`remove` in `yolo config promote` (`PK-D3`)

- **After:** none
- **Waits on questions:** none
- **Paths:** `internal/agentcfg/listcontrib.go`, `internal/agentcfg/listcontrib_test.go`, `internal/cli/configpromote.go`, `internal/cli/configpromotewrite.go`, `internal/cli/configpromote_test.go`
- **Criteria:**
  - **c1:** `internal/agentcfg` provides a sidecar-update helper (twin of `DeleteOverlayKeys`) that removes promoted `add`/`remove` entries from a `.list-capture.json` payload and returns the pre-image and updated bytes (removing empty path records and removing/emptying the sidecar when nothing remains).
  - **c2:** `yolo config promote` classifies `ListRecord` `add` and `remove` entries per surface from `t.wsListCaptureFile(s.Agent, s.Name)` (refusing unowned surfaces with the same `no-pack-owner` disposition as overlay keys, and matching `--keys` against the pointer's first token), and prints the exact `add`/`remove` entries in the preview before write.
  - **c3:** Under `--accept-promotion`, `buildPromoteWrite` emits one `config-list` contribution per `(surface, path)` carrying the promoted `add` and/or `remove` arrays into the destination `pack.json` (merging with an existing `config-list` contribution for the same `(surface, path)` if present, or appending a new one) and clears those entries from `.list-capture.json` in the same pre-image rollback transaction as `pack.json` and `.overlay.json`.
  - **c4:** A surface with only list captures (and no overlay key captures) is promotable end-to-end; `promoteListNote`'s "not promotable yet" message is retired for promotable list captures.
  - **c5:** Unit tests cover: promoting `add`-only, `remove`-only, and combined `add`+`remove` `ListRecord`s; promoting alongside overlay keys; dry-run preview showing exact entries without writing; rollback leaving both `pack.json` and `.list-capture.json` intact on write error; `--keys` filtering; unowned surface refusal.
  - **c6:** `python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/agentcfg ./internal/cli` passes (excluding unrelated pre-existing trunk failures if any).

### Task pk-d4-lua-sandbox-pointer-strip: Strip Go pointer addresses from Lua sandbox `tostring` and `string.format` (`PK-D4`)

- **After:** none
- **Waits on questions:** none
- **Paths:** `internal/agentcfg/luahook/vm.go`, `internal/agentcfg/luahook/derivesandbox_test.go`
- **Criteria:**
  - **c1:** In `openSandboxLibs` (`internal/agentcfg/luahook/vm.go`), global `tostring` is replaced so a table, function, userdata, thread, or channel without a `__tostring` metamethod renders as its Lua type name alone (`"table"`, `"function"`, `"userdata"`, `"thread"`), while a value WITH a `__tostring` metamethod still invokes it and primitives (`nil`, boolean, number, string) behave identically to standard Lua.
  - **c2:** In `openSandboxLibs`, `string.format` is wrapped so every reference-typed argument (`LTTable`, `LTFunction`, `LTUserData`, `LTThread`, `LTChannel`) is converted through the sandbox `tostring` before formatting, closing Go pointer leakage across `%s`, `%v`, `%+v`, `%#v`, `%q`, `%p`, and method-syntax `("..."):format(...)`.
  - **c3:** `internal/agentcfg/luahook/derivesandbox_test.go` pins every formatting path (`tostring(t)`, `tostring(fn)`, `string.format("%s", t)`, `string.format("%v", t)`, `string.format("%p", t)`, `("%s"):format(fn)`, plus a table with a custom `__tostring` metamethod) and asserts no `0x` pointer address appears and two runs produce byte-identical output.
  - **c4:** `python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/agentcfg/luahook` passes, including `TestEveryShippedPackDeriveStillRuns`.

### Closing step (with the final task to land)

When all three tasks (`PK-D2`, `PK-D3`, `PK-D4`) have landed:

- Update [`pack-system.md`](pack-system.md) to remove the "unbuilt" tags on `PK-D2`, `PK-D3`,
  and `PK-D4`, update `verified:` / `verified_commit:`, and advance its frontmatter from
  `stage: DECIDED` to `stage: CURRENT` (with `next:` cleared or set to `none`).
- Retire `docs/reference/pack-system-plan.md` (delete it and remove its link from
  [`pack-system.md`](pack-system.md)'s `Reads with:` and `next:`).
