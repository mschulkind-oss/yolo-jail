---
title: "Pack-managed host briefings, skills, and files — the one question left"
status: accepted
stage: GRADUATED
next: "Delete this stub once the OQ-BK2 (E1+E2/OQ-B) advisory DAC wording update lands; OQ-B is settled (designer decision, 2026-12-21)"
tags: [plan, packs, host, skills, briefing, files, graduated]
vantage:
  status-chip: true
---

# Pack-managed host briefings, skills, and files — the one question left

**Status:** 2026-12-21 — settled. The body of this plan graduated on 2026-12-03 into
[`../reference/pack-system.md`](../reference/pack-system.md), which is the authority for pack
`files`, `skills`, `briefing`, `program` (`install_hints` / `brew-cask`), plugin wrapping, and
[the Copilot bundle lesson](../reference/pack-system.md#n6-copilot-bundle-lesson). Phases 0–11
shipped in 2026-08 (acceptance test measured at both notches), and later rulings reshaped host
skills ([§6a-2](../reference/pack-system.md#batch-6a-2)/[§6a-7](../reference/pack-system.md#batch-6a-7)),
host briefings ([§6a](../reference/pack-system.md#batch-6a)), install prompts
([`report-tiers.md`](../reference/report-tiers.md#the-dependency-rule)), the retired `allow_exec`
gate ([`pack-system.md`](../reference/pack-system.md#the-exec-bit)), and fetched-pack disclosure
([`OQ-TP9`](../reference/trust-paths.md#OQ-TP9)). The `host_files` exec-bit posture lives in
[`../reference/composed-file-permissions.md`](../reference/composed-file-permissions.md) and the
2026-08-02 package-manager coverage matrix in
[`../design/provisioner-evidence.md`](../design/provisioner-evidence.md#2-the-coverage-matrix-which-manager-covers-what).
[OQ-B](#open-questions) is now settled as a designer decision (2026-12-21, overturnable by the
owner) together with [`OQ-BK2`](BACKLOG.md#OQ-BK2) ([`E1`](BACKLOG.md#E1) and
[`E2`](BACKLOG.md#E2)); delete this stub once the advisory DAC wording pass lands. The full
2026-08-02 plan body is in git history (`git log --follow -- docs/plans/pack-host-management-plan.md`).

**Needs your ruling:** None. *(OQ-B was settled 2026-12-21 as a designer decision together with
[`OQ-BK2`](BACKLOG.md#OQ-BK2), and remains overturnable by the owner.)*

## Open Questions

- ✅ <a id="OQ-B"></a>**OQ-B — should `files` at the host be `0o444`? SETTLED (designer decision,
  2026-12-21, overturnable by the owner), together with [`OQ-BK2`](BACKLOG.md#OQ-BK2)
  ([`E1`](BACKLOG.md#E1) and [`E2`](BACKLOG.md#E2)).** Keep `0o444`/`0o555` (`hostFileTreeMode` in
  `internal/entrypoint/hostfilestree.go`) for consistency with jail `host_files` `readonly`, and
  state upfront in user-facing docs (`internal/cli/config_ref.txt` and
  `docs/reference/composed-file-permissions.md`) that `0o444`/`0o555` is an advisory DAC posture
  rather than kernel enforcement. See
  [`BACKLOG.md` Stage E §1](BACKLOG.md#1-host_files-modes-and-0o4440o555-advisory-dac-posture-e1-e2-and-oq-b).
