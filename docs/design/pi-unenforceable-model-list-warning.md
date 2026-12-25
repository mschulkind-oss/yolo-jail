---
title: "Pi unenforceable model-list warning: quiet startup vs. enforcement disclosure"
date: 2026-12-22
status: accepted
stage: DECIDED
next: "Reconcile stale ML-D18/BI-D8/enforce_models docs in model-lists-and-pickers.md and providers.md; no yolo-model-lists.js or yolo check code change"
tags: [design, pi, models, providers, disclosures, diagnostics]
summary: "Records PML-D1: multi-API Pi lists are already enforced via ModelRuntime.prototype.composeProvider (a171a7257, ML-D18) with quiet startups; keep the degraded-fallback toast in yolo-model-lists.js, drop the static multi-API yolo check warning, and reconcile stale docs."
vantage:
  status-chip: true
design-audit:
  open-oqs: []
---

# Pi unenforceable model-list warning: quiet startup vs. enforcement disclosure

**Status:** 2026-12-25. Decided ([`PML-D1`](#PML-D1), superseding [`OQ-PML1`](#OQ-PML1)'s stale `yolo check` and toast-removal mechanism after `a171a7257` landed [`ML-D18`](model-lists-and-pickers.md#ML-D18)); ready to reconcile docs. Verified against `efd49021c`.

> **In short.** Multi-API Pi model lists (such as `github-copilot` and `openrouter`) are already enforced via `ModelRuntime.prototype.composeProvider` (`a171a7257`, [`ML-D18`](model-lists-and-pickers.md#ML-D18)) with zero startup warnings on published Pi releases. Keep the degraded-fallback `unenforced` `session_start` toast in [`yolo-model-lists.js`](../../packs/pi/home/.pi/agent/extensions/yolo-model-lists.js) for runtimes lacking `composeProvider`, drop the static multi-API `yolo check` warning (which would falsely warn on enforced lists), and reconcile the stale `"not yet built"` documentation in [`model-lists-and-pickers.md`](model-lists-and-pickers.md) and [`providers.md`](../reference/providers.md).

**Why it matters.** A static `yolo check` warning keyed on multi-API Pi catalog spans would now emit false warnings for lists Pi actually enforces, while removing the remaining degraded-fallback `session_start` toast without a runtime replacement would hide an unexpected Pi export breakage behind a silent fallback to menu-only behavior.

**Cost.** None on supported Pi releases (0.99.1, 1.0.1, 1.11.0 all export `ModelRuntime` with `composeProvider`, so routine interactive startups are already quiet). A future or custom Pi build that drops `ModelRuntime.prototype.composeProvider` will still emit the once-per-load `session_start` toast rather than failing silently.

**Needs your ruling:** None.

**Reads with:** [`model-lists-and-pickers.md`](model-lists-and-pickers.md) ([`MM-D19`](model-lists-and-pickers.md#MM-D19), [`MM-D21`](model-lists-and-pickers.md#MM-D21), [`MM-D23`](model-lists-and-pickers.md#MM-D23), [`ML-D15`](model-lists-and-pickers.md#ML-D15), [`ML-D18`](model-lists-and-pickers.md#ML-D18)), [`providers.md`](../reference/providers.md) ([`BI-D8`](../reference/providers.md#BI-D8), [`OQ-CN4`](../reference/providers.md#oq-cn4), and `enforce_models`), [`security-audit-and-operating-principles.md`](../reference/security-audit-and-operating-principles.md) ([§3](../reference/security-audit-and-operating-principles.md#3-concrete-development-operating-principles)), [`misguided-agent-principle.md`](../reference/misguided-agent-principle.md) ([How to apply it](../reference/misguided-agent-principle.md#how-to-apply-it)).

---

## 1. Current behavior in the tree

In [`yolo-model-lists.js`](../../packs/pi/home/.pi/agent/extensions/yolo-model-lists.js) (since `a171a7257`, implementing [`ML-D18`](model-lists-and-pickers.md#ML-D18)), `registerYoloModelLists` handles each provider with `enforce: true` in three tiers:

1. **Single-API stream delegate (`api && delegate`):** `listApi` resolves one Pi API (from `list.api` or Pi's built-in catalog) and `delegateFor` finds a built-in provider `streamSimple` or a registered `@earendil-works/pi-ai/compat` API provider. The extension registers `replacing({ api, models, streamSimple })`, refusing unlisted model IDs before delegating listed ones.
2. **Composed-provider enforcement (`!delegate && enforcement`):** `installEnforcement()` imports `ModelRuntime` from `@earendil-works/pi-coding-agent` and wraps `ModelRuntime.prototype.composeProvider` once per process (guarded by `Symbol.for("yolo-jail.pi.model-lists.enforcement")`). For any enforced list without a single-API delegate — including multi-API built-in providers such as `github-copilot` and `openrouter`, and single-API lists whose delegate was not found — the extension stores `{ allowed, listed }` in the per-provider rule map and registers `replacing({ models })`. `gatedProvider` wraps `streamSimple` and `stream` on the composed provider to refuse unlisted IDs with the same refusal text. **Zero `unenforced` warnings fire** (pinned by `TestPiEnforcedMultiAPIListIsRefusedByTheComposedProvider` and `TestPiEnforcedListWithoutADelegateIsRefusedByTheComposedProvider` in [`pi_model_lists_enforce_test.go`](../../internal/entrypoint/pi_model_lists_enforce_test.go)).
3. **Degraded fallback (`!delegate && !enforcement`):** Reached **only** when Pi does not export `ModelRuntime` with `composeProvider` and no single-API delegate exists. The extension registers `keeping()` (narrowing Pi's catalog when no foreign extension registered first, or preserving foreign extension rows per [`ML-D15`](model-lists-and-pickers.md#ML-D15)), pushes the provider onto `unenforced`, and notifies once per process load on `session_start` via `ctx.ui.notify(..., "warning")` (or `console.warn` without a UI). Pinned by `TestPiModelListsExtensionSaysWhenAListSpanningTwoAPIsCannotBeRefused` ([`pi_model_lists_extension_test.go`](../../internal/entrypoint/pi_model_lists_extension_test.go)) and `TestPiUnenforceableModelListKeepsAnotherExtensionsRows` ([`pi_model_lists_cooperation_test.go`](../../internal/entrypoint/pi_model_lists_cooperation_test.go)).

Published Pi versions (0.99.1, 1.0.1, and 1.11.0) all export `ModelRuntime` with `composeProvider`, so routine interactive Pi startups on multi-API providers are already quiet.

The separate `replaced` `session_start` warning (firing when an enforced list replaces another Pi extension's rows, naming `"enforce_models": false`) and [`yolo-openai-auth.js`](../../packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js)'s once-per-load missing-delegate warning ([`MM-D23`](model-lists-and-pickers.md#MM-D23)) are unaffected.

---

## 2. Why the static `yolo check` predicate is invalid and why alternatives are pruned

When [`OQ-PML1`](#OQ-PML1) was drafted against `ba9d26d32`, multi-API lists could not be refused in Pi, so [`OQ-PML1`](#OQ-PML1) Option A paired removing the routine `unenforced` toast with adding a static `yolo check` warning whenever an enforced Pi list without a single rendered `api` spanned multiple Pi catalog APIs. After `a171a7257`, both halves of that mechanism are superseded:

- **The static catalog predicate would emit false warnings.** Multi-API lists without a single rendered `api` (`github-copilot`, `openrouter`) are now enforced by `ModelRuntime.prototype.composeProvider`. Moreover, the `model_catalog` JSON files declared in [`packs/pi/pack.toml`](../../packs/pi/pack.toml) (`internal/modelcatalog`, [`MM-D19`](model-lists-and-pickers.md#MM-D19)) contain only model definitions and cannot tell whether a Pi runtime exports `composeProvider`.
- **Probing `composeProvider` from `yolo check` is pruned by [`MM-D19`](model-lists-and-pickers.md#MM-D19).** `yolo check` is an observe-only verb: it must not execute agent binaries (which behind a lazy launcher would install one), and core must not scrape agent JS bundle internals to infer runtime exports. Because the remaining `unenforced` branch fires only on an unexpected runtime export breakage — the same class of failure as [`yolo-openai-auth.js`](../../packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js)'s [`MM-D23`](model-lists-and-pickers.md#MM-D23) warning, which stays on `session_start` — keeping the once-per-load runtime toast avoids coupling `yolo check` to Pi internals while keeping routine startups quiet.
- **Removing the `unenforced` toast with no replacement is pruned by standing disclosure rules.** Dropping the toast outright would turn a broken `composeProvider` export into a silent fallback to menu-only behavior, violating [`security-audit-and-operating-principles.md` §3](../reference/security-audit-and-operating-principles.md#3-concrete-development-operating-principles) (no silent security posture drift), [`misguided-agent-principle.md`](../reference/misguided-agent-principle.md#how-to-apply-it) (disclosure stays), [`OQ-CN4`](../reference/providers.md#oq-cn4), and [`OQ-PML1`](#OQ-PML1) itself (which rejected silent removal).

---

## 3. Normative behavior ([`PML-D1`](#PML-D1))

*Designer decision (reversible; the owner may overturn).* Both goals of [`OQ-PML1`](#OQ-PML1) — quiet routine Pi startups on multi-API providers and loud disclosure of any enforcement degradation — are satisfied by `a171a7257` plus keeping the degraded-fallback toast:

- **No code change to [`yolo-model-lists.js`](../../packs/pi/home/.pi/agent/extensions/yolo-model-lists.js).** Keep `installEnforcement()` ([`ML-D18`](model-lists-and-pickers.md#ML-D18)) and keep the once-per-load `unenforced` `session_start` warning for the degraded fallback when neither a single-API delegate nor `ModelRuntime.prototype.composeProvider` is available. Keep `replaced`, `keeping()` cooperation semantics ([`ML-D15`](model-lists-and-pickers.md#ML-D15)), and [`yolo-openai-auth.js`](../../packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js) ([`MM-D23`](model-lists-and-pickers.md#MM-D23)) unchanged.
- **No static multi-API warning in `yolo check`.** Do not add a Pi multi-API check to [`modellists.go`](../../internal/cli/check/modellists.go); leave `yolo describe` unchanged.
- **Keep existing entrypoint tests intact.** [`pi_model_lists_enforce_test.go`](../../internal/entrypoint/pi_model_lists_enforce_test.go) pins zero warnings and refusal on multi-API and missing-delegate lists when `composeProvider` exists; [`pi_model_lists_extension_test.go`](../../internal/entrypoint/pi_model_lists_extension_test.go) and [`pi_model_lists_cooperation_test.go`](../../internal/entrypoint/pi_model_lists_cooperation_test.go) pin the degraded fallback when `composeProvider` is absent.
- **Reconcile stale documentation (remaining implementation work):**
  - Update [`model-lists-and-pickers.md`](model-lists-and-pickers.md) ([§14.6](model-lists-and-pickers.md#146-what-was-built-2026-09-30), [`MM-D21`](model-lists-and-pickers.md#MM-D21), [`ML-D15`](model-lists-and-pickers.md#ML-D15), and [`ML-D18`](model-lists-and-pickers.md#ML-D18)) to record that [`ML-D18`](model-lists-and-pickers.md#ML-D18) is built (`a171a7257`, pinned by [`pi_model_lists_enforce_test.go`](../../internal/entrypoint/pi_model_lists_enforce_test.go)) rather than `"not yet built"`, and that the `keeping()` + once-per-load `cannot refuse` fallback applies only when `ModelRuntime.prototype.composeProvider` is unavailable and no single-API delegate exists.
  - Update [`providers.md`](../reference/providers.md) ([`BI-D8`](../reference/providers.md#BI-D8) and the `enforce_models` description) to remove `"not yet built"` from [`ML-D18`](model-lists-and-pickers.md#ML-D18) and state that Pi refuses multi-API lists through `ModelRuntime.prototype.composeProvider` and emits the once-per-load fallback warning only when neither a single-API stream nor `composeProvider` is available.

### What done looks like

- Interactive Pi startups on enforced multi-API providers (`github-copilot`, `openrouter`) refuse unlisted models with zero startup warnings (already true since `a171a7257`).
- A Pi runtime lacking `ModelRuntime.prototype.composeProvider` and a single-API delegate still falls back to `keeping()` and warns once on `session_start`.
- `yolo check` emits no false multi-API unenforceable-list warning for Pi.
- [`model-lists-and-pickers.md`](model-lists-and-pickers.md) and [`providers.md`](../reference/providers.md) accurately state that [`ML-D18`](model-lists-and-pickers.md#ML-D18) is built and describe the degraded-fallback condition truthfully.

---

## 4. Decision Ledger

| ID | Decision | Date | Governing section |
| :--- | :--- | :--- | :--- |
| <a id="OQ-PML1"></a>[`OQ-PML1`](#OQ-PML1) | *Owner ruling (2026-12-24, mechanism superseded by [`PML-D1`](#PML-D1)).* Option A — remove the noisy per-startup `unenforced` Pi toast from `yolo-model-lists.js` and report unenforceable multi-API Pi lists statically in `yolo check` so enforcement limits stay visible without spamming every session. Drafted against `ba9d26d32` before `a171a7257` landed [`ML-D18`](model-lists-and-pickers.md#ML-D18). | 2026-12-24 | [§2](#2-why-the-static-yolo-check-predicate-is-invalid-and-why-alternatives-are-pruned) |
| <a id="PML-D1"></a>[`PML-D1`](#PML-D1) | *Designer decision (reversible; the owner may overturn).* Keep the degraded-fallback `unenforced` `session_start` toast in `yolo-model-lists.js` (fires only when `ModelRuntime.prototype.composeProvider` is unavailable and no single-API delegate exists), drop the static multi-API `yolo check` warning (which would falsely warn on lists enforced since `a171a7257`), and limit remaining build work to updating stale `"not yet built"` [`ML-D18`](model-lists-and-pickers.md#ML-D18) references in `docs/design/model-lists-and-pickers.md` and `docs/reference/providers.md`. | 2026-12-25 | [§3](#3-normative-behavior-pml-d1) |
