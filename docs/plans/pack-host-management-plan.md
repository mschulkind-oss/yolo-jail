---
title: "Pack-managed host briefings, skills, and files — the one question left"
status: in-review
stage: GRADUATED
next: "Rule OQ-B together with BACKLOG.md's E1 and E2, one asymmetry seen three times; delete this stub once the three are ruled"
tags: [plan, packs, host, skills, briefing, files, graduated]
vantage:
  status-chip: true
---

# Pack-managed host briefings, skills, and files — the one question left

**Status:** 2026-12-03 — the settled body of this plan graduated into
[`../reference/pack-system.md`](../reference/pack-system.md), which is the authority for pack
`files`, `skills`, `briefing`, `program` (`install_hints` / `brew-cask`), plugin wrapping, and
[the Copilot bundle lesson](../reference/pack-system.md#n6-copilot-bundle-lesson). Phases 0–11
shipped in 2026-08 (acceptance test measured at both notches), and later rulings reshaped host
skills ([§6a-2](../reference/pack-system.md#batch-6a-2)/[§6a-7](../reference/pack-system.md#batch-6a-7)),
host briefings ([§6a](../reference/pack-system.md#batch-6a)), install prompts
([`report-tiers.md`](../reference/report-tiers.md#the-dependency-rule)), the retired `allow_exec`
gate ([`pack-system.md`](../reference/pack-system.md#the-exec-bit)), and fetched-pack disclosure
([`OQ-TP9`](../design/trust-paths.md#decision-ledger)). The `host_files` exec-bit posture lives in
[`../reference/composed-file-permissions.md`](../reference/composed-file-permissions.md) and the
2026-08-02 package-manager coverage matrix in
[`../design/provisioner-evidence.md`](../design/provisioner-evidence.md#2-the-coverage-matrix-which-manager-covers-what).
This file stays as a stub holding the one open question, [OQ-B](#open-questions), which is one
decision with [`E1`](BACKLOG.md#E1) and [`E2`](BACKLOG.md#E2). The full 2026-08-02 plan body is in
git history (`git log --follow -- docs/plans/pack-host-management-plan.md`).

**Needs your ruling:** [OQ-B](#open-questions), with [`E1`](BACKLOG.md#E1) and
[`E2`](BACKLOG.md#E2).

## Open Questions

- 💬 <a id="OQ-B"></a>**OQ-B — should `files` at the host be `0o444`?** Host `files` delivery
  currently writes `0o444` (`0o555` when executable) to mirror the jail's `:ro` posture, but a
  `:ro` mount is *enforced* while `0o444` is merely *asymmetric*
  ([`composed-file-permissions.md`](../reference/composed-file-permissions.md)). A user who wants
  to hand-edit a pack-delivered file will `chmod` it and lose that edit on the next apply.
  `0o644` + the overwrite warning may be the friendlier default.

  _Leaning:_ **`0o444` for consistency** — but this one is taste, not correctness, and it is the
  same asymmetry as backlog items [`E1`](BACKLOG.md#E1)/[`E2`](BACKLOG.md#E2), so **decide all
  three together or none of them.**

  **Answer:**
  > _(empty — fill in when decided)_
