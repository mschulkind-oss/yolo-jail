---
title: "Pi unenforceable model-list warning: quiet startup vs. enforcement disclosure"
date: 2026-12-22
status: draft
stage: DESIGN
next: "Owner ruling on OQ-PML1"
tags: [design, pi, models, providers, disclosures, diagnostics]
summary: "Evaluates removing the per-startup `unenforced` warning from Pi's `yolo-model-lists.js` extension against `MM-D21`, `ML-D15`, standing disclosure principles, and the fact that neither `yolo check` nor `yolo describe` currently reports Pi's multi-API enforcement fallback."
vantage:
  status-chip: true
design-audit:
  content-sha256: "cacb7c8392cdef64b132ef50f0d5f5f178ebd31f59e68364447c645e59dbc527"
  open-oqs:
    - OQ-PML1
---

# Pi unenforceable model-list warning: quiet startup vs. enforcement disclosure

**Status:** 2026-12-22. Draft proposal prompted by a filed request to quiet Pi's per-startup `unenforced` warning; nothing built. Verified against `ba9d26d32`.

> **In short.** Removing the once-per-load `unenforced` `session_start` warning from [`yolo-model-lists.js`](../../packs/pi/home/.pi/agent/extensions/yolo-model-lists.js) eliminates repeated interactive Pi startup noise on multi-API providers (such as `github-copilot` and `openrouter`), but reverses [`MM-D21`](model-lists-and-pickers.md#MM-D21) and [`ML-D15`](model-lists-and-pickers.md#ML-D15) and collides with standing disclosure rules because neither `yolo check` nor `yolo describe` currently reports Pi's inability to wrap those providers.

**Why it matters.** When a narrowed profile leaves `enforce_models` on (its default) for a Pi built-in provider whose listed models span multiple Pi APIs, every interactive Pi startup emits a multi-line warning toast saying Pi cannot refuse outside the list. Because the limitation is permanent for that provider until multi-API wrapping or a single-API wire route exists, repeating the toast on every session start trains users to ignore warnings.

**Cost.** Silencing the toast without moving the disclosure elsewhere turns a default-on `enforce_models` setting into a silent fallback to menu-only behavior in Pi; moving the disclosure into `yolo check` preserves honest posture reporting at the cost of adding a static Pi catalog API-span check.

**Needs your ruling:** [OQ-PML1](#OQ-PML1).

**Reads with:** [`model-lists-and-pickers.md`](model-lists-and-pickers.md) ([`MM-D21`](model-lists-and-pickers.md#MM-D21), [`ML-D15`](model-lists-and-pickers.md#ML-D15), [`MM-D23`](model-lists-and-pickers.md#MM-D23)), [`providers.md`](../reference/providers.md) ([`OQ-CN4`](../reference/providers.md#oq-cn4) and `enforce_models`), [`security-audit-and-operating-principles.md`](../reference/security-audit-and-operating-principles.md) ([§3](../reference/security-audit-and-operating-principles.md#3-concrete-development-operating-principles)), [`misguided-agent-principle.md`](../reference/misguided-agent-principle.md) ([How to apply it](../reference/misguided-agent-principle.md#how-to-apply-it)).

---

## 1. Current behavior, collisions, and the tree-fact gap

### 1.1 How `yolo-model-lists.js` warns today

In [`yolo-model-lists.js`](../../packs/pi/home/.pi/agent/extensions/yolo-model-lists.js), `registerYoloModelLists` checks each provider with `enforce: true` by calling `listApi` and `delegateFor`:

1. **Multi-API fallback (`!api`):** when [`derive.lua`](../../packs/pi/derive.lua) writes no `models.json` row (Pi built-in providers such as `openrouter` and `github-copilot`, per [`BI-D8`](../reference/providers.md#BI-D8)), `list.api` is absent and `listApi` inspects Pi's built-in catalog. If the listed models span more than one Pi API, `listApi` returns `undefined`.
2. **Missing stream delegate (`api && !delegate`):** `delegateFor` finds neither a built-in provider `streamSimple` serving `api` nor a registered API provider in `@earendil-works/pi-ai/compat`.

In both cases, the extension registers the provider via `keeping()` (narrowing Pi's catalog when no foreign extension registered first, or merging foreign extension rows ahead of yolo's missing declared rows per [`ML-D15`](model-lists-and-pickers.md#ML-D15)) and pushes the provider onto `unenforced`. On the first `session_start` event of each Pi process load, the extension notifies the user via `ctx.ui.notify(..., "warning")` (or `console.warn` without a UI).

A separate `replaced` warning fires on `session_start` only when an enforceable list actually replaced another Pi extension's rows, telling the user to set `"enforce_models": false` to keep them. [`yolo-openai-auth.js`](../../packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js) carries its own once-per-load missing-delegate warning for single-API `openai-codex` ([`MM-D23`](model-lists-and-pickers.md#MM-D23)), which the filed request does not target.

### 1.2 Collisions with settled decisions and standing principles

The request asks to remove the routine per-`session_start` `unenforced` warning from [`yolo-model-lists.js`](../../packs/pi/home/.pi/agent/extensions/yolo-model-lists.js). That directly reverses two recorded implementation decisions (neither named in the request for revision) and creates tension with standing disclosure rules:

- **[`MM-D21`](model-lists-and-pickers.md#MM-D21)** (*Implementation decision*, 2026-09-30): *"A list whose models run on two pi apis, or whose stream cannot be found, is registered as the menu alone, and pi warns once that it cannot refuse there."* Also documented in [`model-lists-and-pickers.md`](model-lists-and-pickers.md#146-what-was-built-2026-09-30) and [`providers.md`](../reference/providers.md) (`enforce_models`), and pinned by `TestPiModelListsExtensionSaysWhenAListSpanningTwoAPIsCannotBeRefused` in [`pi_model_lists_extension_test.go`](../../internal/entrypoint/pi_model_lists_extension_test.go).
- **[`ML-D15`](model-lists-and-pickers.md#ML-D15)** (*Implementation decision, reversible*, amended 2026-11-10): *"An enforced list it cannot refuse outside ([`MM-D21`](model-lists-and-pickers.md#MM-D21)'s two-api branch, such as `github-copilot`'s, whose models run on three pi apis) merges as an unenforced one does ... Its one warning is that pi cannot refuse there (2026-11-10)."* Pinned by `TestPiUnenforceableModelListKeepsAnotherExtensionsRows` in [`pi_model_lists_cooperation_test.go`](../../internal/entrypoint/pi_model_lists_cooperation_test.go).
- **No silent security posture drift and honest non-claims** ([`security-audit-and-operating-principles.md`](../reference/security-audit-and-operating-principles.md#3-concrete-development-operating-principles)): every refusal and capability disclosure stays loud; silent fallbacks to weaker enforcement are forbidden, and system limits must be stated plainly.
- **Disclosure stays** ([`misguided-agent-principle.md`](../reference/misguided-agent-principle.md#how-to-apply-it), owner-authored 2026-10-22) and **[`OQ-CN4`](../reference/providers.md#oq-cn4)** (recorded maintainer ruling): narrowing a menu and refusing off-list calls are distinct things, and Pi's shortlist must never be presented as a restriction it does not enforce.

### 1.3 Tree-fact mismatch in the request's premise

The request says to *"ensure `yolo check` / `yolo describe` remains the place to inspect enforcement posture if needed"* and cites host-side wire-bridge enforcement as context. Two tree facts contradict that premise:

1. **Neither `yolo check` nor `yolo describe` currently inspects Pi's multi-API or missing-delegate fallback.**
   - `Options.sectionPacks` in [`packs.go`](../../internal/cli/check/packs.go) runs `unnarrowedMenuReport` ([`modellists.go`](../../internal/cli/check/modellists.go)), which calls `packload.UnnarrowedMenus` ([`unnarrowedmenus.go`](../../internal/packload/unnarrowedmenus.go)). That check only inspects programs whose pack declares `exact_menu_refuses` (only [`packs/opencode/pack.toml`](../../packs/opencode/pack.toml); [`unnarrowedmenu_test.go`](../../internal/cli/check/unnarrowedmenu_test.go) explicitly excludes `pi`) and only when `enforce_models` is turned off.
   - `providerModelAllowlistReport` in [`modelallowlist.go`](../../internal/cli/check/modelallowlist.go) reports host-daemon credential allowlists (`providerallowlist.Compute`), not Pi's in-process `streamSimple` wrapper.
   - `describeMain` in [`describe.go`](../../internal/cli/describe.go) prints setup, confinement vector, network, packages, packs, host reads, capture builds, and hash (or canonical config JSON); it computes no Pi model-list enforcement verdict.
2. **Providers reaching `unenforced` today are typically direct, not wire-bridged.** When a provider routes through a wire-bridge `models.json` row, [`derive.lua`](../../packs/pi/derive.lua) writes a single `api` into `yolo-model-lists.json`, so `listApi` succeeds. The recurring startup noise hits direct built-in multi-API providers (`github-copilot`, `openrouter`) where no host-side wire-bridge is enforcing the allowlist either.

Dropping the `session_start` warning without adding a replacement check therefore leaves **zero** disclosure anywhere in yolo when `enforce_models` silently degrades to menu-only in Pi.

---

## 2. Proposed behavior per option (designer proposal, subject to owner ruling)

Across every option that changes [`yolo-model-lists.js`](../../packs/pi/home/.pi/agent/extensions/yolo-model-lists.js):

- **Keep `replaced`.** Replacing another Pi extension's registered models takes user-installed models away and has an actionable fix (`"enforce_models": false`), so `TestPiEnforcedModelListReplacesAnEarlierRegistrationAndSaysSo` stays intact.
- **Keep [`yolo-openai-auth.js`](../../packs/pi/home/.pi/agent/extensions/yolo-openai-auth.js) untouched.** `openai-codex` uses one API (`openai-codex-responses`), so its [`MM-D23`](model-lists-and-pickers.md#MM-D23) warning fires only if Pi's own exports break, not on routine startups.
- **Keep `keeping()` menu and cooperation semantics.** Unenforceable lists continue to narrow Pi's catalog when no foreign extension registered first and preserve foreign extension rows when one did ([`ML-D15`](model-lists-and-pickers.md#ML-D15)).

The four options in [OQ-PML1](#OQ-PML1) differ on where — and whether — the unenforceable-list posture is disclosed:

- **Option A (move disclosure to `yolo check`, quiet `yolo-model-lists.js`).** Remove the `unenforced` warning from `session_start` in [`yolo-model-lists.js`](../../packs/pi/home/.pi/agent/extensions/yolo-model-lists.js). Add a static `yolo check` warning in [`modellists.go`](../../internal/cli/check/modellists.go) that reads the `model_catalog` JSON files [`packs/pi/pack.toml`](../../packs/pi/pack.toml) already declares (`internal/modelcatalog`, [`MM-D19`](model-lists-and-pickers.md#MM-D19)) and warns when an enforced Pi list without a single rendered `api` spans multiple Pi catalog APIs (skipping cleanly when Pi's catalog cannot be read, per [`MM-D20`](model-lists-and-pickers.md#MM-D20)). Leave `yolo describe` focused on canonical config. Amend [`MM-D21`](model-lists-and-pickers.md#MM-D21), [`ML-D15`](model-lists-and-pickers.md#ML-D15), and [`providers.md`](../reference/providers.md), and update [`pi_model_lists_extension_test.go`](../../internal/entrypoint/pi_model_lists_extension_test.go) and [`pi_model_lists_cooperation_test.go`](../../internal/entrypoint/pi_model_lists_cooperation_test.go) to pin zero `unenforced` warnings alongside a new `yolo check` test.
- **Option B (quiet `yolo-model-lists.js` outright, no new `yolo check` report).** Remove the `unenforced` warning from [`yolo-model-lists.js`](../../packs/pi/home/.pi/agent/extensions/yolo-model-lists.js) and update the two entrypoint tests, recording an explicit owner carve-out to [`security-audit-and-operating-principles.md` §3](../reference/security-audit-and-operating-principles.md#3-concrete-development-operating-principles) that Pi's in-process JS wrapper (already bypassable via `pi --no-extensions`) is a best-effort UX guardrail rather than a confinement boundary.
- **Option C (quiet structural multi-API `!api` lists only; keep unexpected missing-stream `api && !delegate` warning).** Push to `unenforced` only when `api` resolved to one API but `delegateFor` returned `undefined`, eliminating routine multi-API toast spam on `github-copilot` and `openrouter` while still alerting if a Pi upgrade breaks stream delegation.
- **Option D (keep [`MM-D21`](model-lists-and-pickers.md#MM-D21) and [`ML-D15`](model-lists-and-pickers.md#ML-D15) unchanged).** Decline the request and keep the once-per-load `session_start` warning.

---

## 3. Open questions

1. 💬 **OQ-PML1: Should Pi drop the per-startup `unenforced` warning in `yolo-model-lists.js`, and where should that enforcement limit be disclosed?**

   Every interactive Pi startup on a multi-API enforced provider (such as `github-copilot` or `openrouter`) emits a warning toast that Pi cannot refuse unlisted models. Removing it reverses [`MM-D21`](model-lists-and-pickers.md#MM-D21) and [`ML-D15`](model-lists-and-pickers.md#ML-D15), and neither `yolo check` nor `yolo describe` reports Pi's fallback today.

   - **Option A — Move disclosure to `yolo check` and quiet Pi startup:** Stop notifying on `session_start` for `unenforced`, and add a static multi-API check in `yolo check`.
   - **Option B — Quiet Pi startup outright with no new `yolo check` warning:** Treat Pi's client-side wrapper as a best-effort UX guardrail and drop the `unenforced` warning alone.
   - **Option C — Quiet multi-API lists only, keep missing-stream warnings:** Silence structural multi-API providers on `session_start`, but still warn if a single-API stream delegate vanishes.
   - **Option D — Keep the current `session_start` warning unchanged:** Decline the request and retain strict per-load disclosure.

   <!-- vantage: question id=OQ-PML1 leaning="Option A — remove the noisy per-startup Pi toast and report unenforceable multi-API Pi lists statically in yolo check so enforcement limits stay visible without spamming every session." -->

   _Leaning:_ Option A — remove the noisy per-startup Pi toast and report unenforceable multi-API Pi lists statically in `yolo check` so enforcement limits stay visible without spamming every session.

   **Answer:**
   > _(empty — fill in when decided)_
