---
title: "Live config apply — the one open question"
date: 2026-10-18
status: deprecated
stage: GRADUATED
next: "Rule OQ-LA7 (which config an attach delivers session inputs from) and retire this stub"
tags: [design, config, approval, attach, live-apply]
summary: "A stub. The settled live-config-apply behavior, per-key matrix, Podman mount injection, live GitHub scope, session inputs, resources, port forwards, and rulings (OQ-LA1–OQ-LA6, LA-D1–LA-D28) graduated to docs/reference/live-config-apply.md on 2026-12-03. This file remains only to hold the one open question (OQ-LA7) so the reference carries no live question."
---

# Live config apply — the one open question

**Status:** 2026-12-03 — the settled body of this design graduated to
[`../reference/live-config-apply.md`](../reference/live-config-apply.md) — read that for
`yolo config apply`, the attach-time gate, the per-key/per-backend outcome table, Podman `/ctx`
mount injection, live GitHub broker scope, next-session inputs (`LA-S4a`), Apple Container
briefing re-copy on attach (`LA-S4b`), live resources (`LA-S4c`), live host-port forwards
(`LA-S4d`), owed measurements (`LA-M1`, `LA-M6`), and the
[`OQ-LA1`](../reference/live-config-apply.md#OQ-LA1)–[`OQ-LA6`](../reference/live-config-apply.md#OQ-LA6) / `LA-D1`–`LA-D28` decision ledger. The companion implementation plan
(`docs/design/live-config-apply-plan.md`) was deleted once all planned slices landed.

This file exists only to hold the one question that is still open, so that the graduated reference
does not carry a live `💬`. Nothing else belongs here.

**Needs your ruling:** [OQ-LA7](#OQ-LA7) (which config an attach delivers session inputs from).

---

## Open question

### <a id="OQ-LA7-question"></a>💬 <a id="OQ-LA7"></a>[OQ-LA7](#OQ-LA7): an attach that does not approve a change still delivers it to the session's inputs

Motivation: an attach composes the per-entry channel from the config as it is now. That is true of
`env_sources` and providers today, and since [LA-D18](../reference/live-config-apply.md#LA-D18) of
the MCP and LSP tables, the blocked tools and the mise tools too. A non-interactive attach asks
nothing, and an interactive one answered N ([LA-D14](../reference/live-config-apply.md#LA-D14))
records nothing, yet its session renders, and installs, from the unapproved values. Impact: the
approval record and `yolo config drift` still say the change is pending while the session already
has it. For example, a workspace edit adding an MCP server is started in the next `yolo` session in
that jail before anyone answers `y`.

- **A.** Keep delivering from the current config, as the channel already does for `env_sources`
  and providers. The record stays the approval of record, and the session's inputs follow the file.
- **B.** Deliver the session inputs from the approved, effective config (`.yolo/config-boot.json`)
  whenever the change is not approved, and from the current config once it is.

Leaning: **A**. It is the rule the channel already follows, and B would split one channel into two
sources of truth. The build follows A; B would change which config `composeSessionInputs` is handed
on an attach.
