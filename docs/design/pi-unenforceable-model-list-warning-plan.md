---
title: "Implementation plan: reconcile the docs with Pi's built multi-API model-list enforcement"
date: 2026-12-25
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Task s1: apply edits E1 to E11 to model-lists-and-pickers.md and providers.md"
depends-on:
  - pi-unenforceable-model-list-warning.md
tags: [plan, docs, pi, models, providers]
summary: "Tree-grounded build hand-off for PML-D1. The enforcement and its tests landed in a171a7257; one docs-only task remains, correcting eleven passages that still call ML-D18 unbuilt or describe multi-API Pi lists as not refused."
---

# Implementation plan: reconcile the docs with Pi's built multi-API model-list enforcement

**Written against:** `1b43c260581caef6d482133f50e1b3eea02832bd`, 2026-12-25. Planning only; this document changes no code. **Design:** [`pi-unenforceable-model-list-warning.md`](pi-unenforceable-model-list-warning.md), decided by [`PML-D1`](pi-unenforceable-model-list-warning.md#PML-D1).

**Precedence:** the design wins on behavior, the tree wins on fact, and this plan is advice and the first thing to be wrong. Never twist the docs or the code to match it.

**Stop and report, without committing,** when a precondition fails, an edit's old text is missing or matches more than once, a gate fails, or the work needs a file outside the task's scope. A moved line number is not a reason to stop.

**What remains:** one docs-only task. Commit `a171a7257` landed the enforcement and its tests.

**Terms.** A *multi-API list* is a model list whose models Pi runs through more than one of its APIs, such as `github-copilot`'s. A *single-API delegate* is the one Pi stream the extension hands a listed model to when the whole list shares an API. The *degraded fallback* is what the extension does when it can refuse nothing: keep the menu and warn once.

## Map

| Path | Task | Change |
| :--- | :--- | :--- |
| [`docs/design/model-lists-and-pickers.md`](model-lists-and-pickers.md) | `s1` | [§14.6](model-lists-and-pickers.md#146-what-was-built-2026-09-30)'s first row (~`:1576`), [`MM-D21`](model-lists-and-pickers.md#MM-D21) (~`:2042`), [`ML-D15`](model-lists-and-pickers.md#ML-D15) (~`:2078`), [`ML-D18`](model-lists-and-pickers.md#ML-D18) (~`:2081`): edits E1 to E9 |
| [`docs/reference/providers.md`](../reference/providers.md) | `s1` | the `enforce_models` description (~`:2884`) and [`BI-D8`](../reference/providers.md#BI-D8) (~`:3820`): edits E10 and E11 |

These passages were checked and are already true, so they need no edit:

- [`userguide/guides/providers-and-models.md`](../../userguide/guides/providers-and-models.md), whose table says Pi refuses other models under an `only`.
- `internal/cli/config_ref.txt`, which says Pi refuses any other model while `enforce_models` is on.
- [`MM-D23`](model-lists-and-pickers.md#MM-D23), which covers `openai-codex` and its own extension.

## Traps

- **Most of the edits are inside very long table rows.** Each row is one line of up to several thousand characters. Replace the exact fragment; never rewrap a row or add a newline to one, because that ends the table.
- **Searching for "not yet built" does not find everything.** It finds five passages. E2, E4, E5, E6, E8 and E10 correct text that never uses the phrase.
- **[`model-lists-and-pickers.md`](model-lists-and-pickers.md) also says "Not yet built" (capital N) at ~`:802`.** That is about routing-declared lists, a different feature. Leave it.
- **Keep `TestPiModelListsExtensionSaysWhenAListSpanningTwoAPIsCannotBeRefused` and `TestPiUnenforceableModelListKeepsAnotherExtensionsRows` in the rows that cite them.** Their names read as stale, but they pin the degraded fallback, which stays.

## Tasks

### Task s1: Record multi-API Pi enforcement as built in both documents

- **After:** none
- **Seat:** docs
- **Waits on questions:** none
- **Scope:** `docs/design/model-lists-and-pickers.md`, `docs/reference/providers.md`
- **Verify:** `sh scripts/vantage-check.sh docs/design/model-lists-and-pickers.md docs/reference/providers.md`
- **Criteria:**
  - **c1:** `docs/design/model-lists-and-pickers.md` [§14.6](model-lists-and-pickers.md#146-what-was-built-2026-09-30), `MM-D21`, `ML-D15` and `ML-D18` say that `ML-D18` is built in `a171a7257`, and `ML-D18`'s last cell names the tests in `internal/entrypoint/pi_model_lists_enforce_test.go`.
  - **c2:** The same four passages limit the `keeping()` fallback and its once-per-load `cannot refuse` warning to a Pi with neither a single-API delegate nor `ModelRuntime.prototype.composeProvider`.
  - **c3:** `docs/reference/providers.md`'s `BI-D8` and `enforce_models` description say that Pi refuses multi-API lists through `ModelRuntime.prototype.composeProvider`, and give the same condition for the fallback warning.
  - **c4:** `rg -n 'not yet built' docs/design/model-lists-and-pickers.md docs/reference/providers.md` prints nothing.
  - **c5:** The commit changes only those two documents.

**Settled, do not re-open** ([design §3](pi-unenforceable-model-list-warning.md#3-normative-behavior-pml-d1)):

- "Keep `installEnforcement()` and keep the once-per-load `unenforced` `session_start` warning for the degraded fallback when neither a single-API delegate nor `ModelRuntime.prototype.composeProvider` is available."
- "Do not add a Pi multi-API check to `modellists.go`; leave `yolo describe` unchanged."
- "Keep existing entrypoint tests intact."

**Preconditions.**

- `git status --short docs/design/model-lists-and-pickers.md docs/reference/providers.md` prints nothing.
- `rg -c 'async function installEnforcement' packs/pi/home/.pi/agent/extensions/yolo-model-lists.js` prints `1`.
- `rg -o 'not yet built' docs/design/model-lists-and-pickers.md docs/reference/providers.md | wc -l` prints `5`. If it prints `0`, the task has already landed.

**Tests first.** No new test is needed, because no behavior changes. The third precondition is the red check, and **c4** is the same search turned green. The enforcement is already pinned by the tests named in E9.

**Change.** Apply each edit once. In every pair, the first block is the exact text to find and the second is its replacement.

**E1**, [§14.6](model-lists-and-pickers.md#146-what-was-built-2026-09-30), what the wrapper does:

```text
Today, a list spanning two pi apis, or one whose stream the extension cannot find, registers the menu alone, keeping another extension's rows ([ML-D15](#ML-D15)), and warns once; multi-API enforcement via `ModelRuntime.prototype.composeProvider` is decided in [ML-D18](#ML-D18) (not yet built).
```

```text
A list spanning two pi apis, or one whose stream the extension cannot find, registers its models alone, and the provider pi composes refuses outside it: the extension wraps `ModelRuntime.prototype.composeProvider` ([ML-D18](#ML-D18), built 2026-12-22 in `a171a7257`). Only where pi does not export that method either does such a list keep the menu alone, beside another extension's rows ([ML-D15](#ML-D15)), with one warning per load that pi cannot refuse there.
```

**E2**, the same row's "Pinned by" cell:

```text
`TestPiNarrowedListCarriesItsProfilesModelSwitch`, `TestPiGetsANarrowedListToRegister` |
```

```text
`TestPiNarrowedListCarriesItsProfilesModelSwitch`, `TestPiGetsANarrowedListToRegister`, `TestPiEnforcedMultiAPIListIsRefusedByTheComposedProvider`, `TestPiEnforcedListWithoutADelegateIsRefusedByTheComposedProvider`, `TestPiOpenMultiAPIListRefusesNothing` |
```

**E3**, [`MM-D21`](model-lists-and-pickers.md#MM-D21), the amendment's status:

```text
for the multi-API branch by [ML-D18](#ML-D18) (decided, not yet built):**
```

```text
for the multi-API branch by [ML-D18](#ML-D18) (built in `a171a7257`):**
```

**E4**, `MM-D21`, the amendment's fallback condition:

```text
only for builds where `ModelRuntime.prototype.composeProvider` is unavailable or no refusal seam exists.
```

```text
only for builds where `ModelRuntime.prototype.composeProvider` is unavailable and the list has no single-API delegate.
```

**E5**, `MM-D21`, the original rule:

```text
**A list whose models run on two pi apis, or whose stream cannot be found, is registered as the menu alone, and pi warns once that it cannot refuse there.**
```

```text
**Where `ModelRuntime.prototype.composeProvider` is unavailable, a list whose models run on two pi apis, or whose stream cannot be found, is registered as the menu alone, and pi warns once that it cannot refuse there.**
```

**E6**, `MM-D21`, the OpenRouter example:

```text
now reaches the two-api branch, the menu alone and no refusal (the same test pins it, beside kilo,
```

```text
now reaches the two-api branch, where the composed provider refuses an unlisted model since [ML-D18](#ML-D18) (the same test pins that the list names no api, beside kilo,
```

**E7**, [`ML-D15`](model-lists-and-pickers.md#ML-D15), the amendment:

```text
(decided, not yet built):** once `ModelRuntime.prototype.composeProvider` enforcement lands, multi-API enforced lists (such as `github-copilot`'s) can refuse outside the list and therefore follow this row's enforced-list rule (replacing earlier extension rows with the `replaced` warning naming `"enforce_models": false`); only lists that still cannot be enforced (when `ModelRuntime.prototype.composeProvider` is unavailable) merge
```

```text
(built in `a171a7257`):** pi refuses outside multi-API enforced lists (such as `github-copilot`'s) through `ModelRuntime.prototype.composeProvider`, so they follow this row's enforced-list rule (replacing earlier extension rows with the `replaced` warning naming `"enforce_models": false`); only lists that still cannot be enforced (when `ModelRuntime.prototype.composeProvider` is unavailable and no single-API delegate exists) merge
```

**E8**, `ML-D15`, under *Enforced lists*:

```text
([MM-D21](#MM-D21)'s two-api branch, such as `github-copilot`'s, whose models run on three pi apis) merges
```

```text
([MM-D21](#MM-D21)'s two-api or missing-stream branch, where `ModelRuntime.prototype.composeProvider` is unavailable) merges
```

**E9**, [`ML-D18`](model-lists-and-pickers.md#ML-D18), the last cell:

```text
Decided, not yet built: `packs/pi/home/.pi/agent/extensions/yolo-model-lists.js` (`composeProvider` enforcement wrapper) and multi-API call-site tests in `internal/entrypoint/` (e.g., alongside `pi_model_lists_cooperation_test.go`, keeping degraded-fallback tests for runtimes without `composeProvider`) |
```

```text
✅ 2026-12-22 (`a171a7257`): `packs/pi/home/.pi/agent/extensions/yolo-model-lists.js` (`installEnforcement`, `gatedProvider`); `internal/entrypoint/pi_model_lists_enforce_test.go` (`TestPiEnforcedMultiAPIListIsRefusedByTheComposedProvider`, `TestPiOpenMultiAPIListRefusesNothing`, `TestPiEnforcedListWithoutADelegateIsRefusedByTheComposedProvider`). The degraded fallback stays pinned by `TestPiModelListsExtensionSaysWhenAListSpanningTwoAPIsCannotBeRefused` and `TestPiUnenforceableModelListKeepsAnotherExtensionsRows` |
```

**E10**, `providers.md`, the `enforce_models` description:

```text
restore the model and uses another. It does not hold under
`pi --no-extensions`, and should the extension not find pi's own stream for the list's models,
pi shows the menu and says once that it cannot refuse there. oh-omp does not refuse yet:
```

```text
restore the model and uses another. A list whose models run on more than one pi api, such as
`github-copilot`'s, is refused too, through `ModelRuntime.prototype.composeProvider`
([ML-D18](../design/model-lists-and-pickers.md#ML-D18)). The refusal does not hold under
`pi --no-extensions`. Should the extension find neither one pi stream for the whole list nor
`composeProvider`, pi shows the menu and says once per load that it cannot refuse there. oh-omp
does not refuse yet:
```

**E11**, `providers.md`, [`BI-D8`](../reference/providers.md#BI-D8):

```text
(naming no api, so a multi-api list such as OpenRouter is menu-only without refusal today under [MM-D21](../design/model-lists-and-pickers.md#MM-D21); multi-API enforcement via `ModelRuntime.prototype.composeProvider` is decided in [ML-D18](../design/model-lists-and-pickers.md#ML-D18), not yet built)
```

```text
(naming no api; pi refuses outside a multi-api list such as OpenRouter's through `ModelRuntime.prototype.composeProvider`, [ML-D18](../design/model-lists-and-pickers.md#ML-D18), and shows the menu alone with one warning per load only where neither that method nor a single-api stream is available, [MM-D21](../design/model-lists-and-pickers.md#MM-D21))
```

**Cheap, and yours:** small wording changes inside a replacement, as long as **c1** to **c4** hold.

**Gates.** The **Verify** command and the **c4** search, then `just format`, then commit. Outside a tillr lane, also run `just done`; a lane leaves it to the landing gate.

**Fences.** Stop and report if the work seems to need a change to any of these:

- `packs/pi/home/.pi/agent/extensions/yolo-model-lists.js` and `yolo-openai-auth.js`.
- `internal/cli/check/modellists.go`, and anything behind `yolo describe`.
- `internal/entrypoint/pi_model_lists_enforce_test.go`, `pi_model_lists_extension_test.go` and `pi_model_lists_cooperation_test.go`.

**Commit message:** `docs(pi): record multi-API model-list enforcement as built`. No `TCB-Audit` trailer is needed: `.github/CODEOWNERS` lists neither document.

**Report.** Paste the count from the third precondition, the empty **c4** search, the **Verify** output, and any edit whose old text had changed.

## Ships with

- **Tests, CLI help, config and changelog:** none. Behavior does not change, and this repository writes its changelog at release time.
- **After s1 lands:** the design's `stage` and `next`, the roadmap entry and this plan are reconciled at graduation, not in Task s1.

## Don't

- Don't remove the `unenforced` warning from `yolo-model-lists.js`. The first ruling, [`OQ-PML1`](pi-unenforceable-model-list-warning.md#OQ-PML1), asked for that before enforcement landed, and [`PML-D1`](pi-unenforceable-model-list-warning.md#PML-D1) replaced it. Without the warning, a Pi that drops `composeProvider` would stop refusing silently.
- Don't add a multi-API warning to `yolo check`. It would warn about lists Pi now enforces.
- Don't delete the history in the `MM-D21` and `ML-D15` rows. They are decision records; correct only what they say is true now.
