---
title: "Which workspace MCP files reach an in-jail agent"
date: 2026-09-22
status: accepted
stage: DECIDED
next: "Implement pack-declared workspace_mcp_sources collision disclosure (WM-D1) across internal/packdecl, internal/packload, internal/cli/run, and packs/{claude,copilot,pi}/pack.toml, then fold the settled behavior into docs/reference/mcp-configuration.md"
tags: [mcp, workspace, packs, copilot, claude, config, shadow]
summary: "yolo does not try to keep a workspace's MCP config away from an in-jail agent — that config is the repo's or the user's own, and reaching the agent is the desired behavior. The /dev/null shadow over .vscode/mcp.json was removed on that basis on 2026-09-22. Precedence on name collisions (OQ-WM1) is settled as designer decision WM-D1 (2026-12-03, reversible by the owner): each agent's vendor merge order stands, and yolo discloses any collision between canonical mcp_servers and a selected pack's declared workspace_mcp_sources on the launch stream."
vantage:
  status-chip: true
---

# Which workspace MCP files reach an in-jail agent

**Status:** 2026-12-04 (audited at `d6c701973c5`).
The removal in [§3](#3-the-removal-2026-09-22) is built and owes no ruling; the position it rests on is
recorded in [`../plans/retired-decisions.md`](../plans/retired-decisions.md#a-jail-does-not-shadow-workspace-mcp-config).
The one remaining question ([OQ-WM1](#OQ-WM1)) is settled 2026-12-03 as designer decision
[WM-D1](#WM-D1) (reversible by the owner); the pack-declared collision disclosure is ready to build.

**Needs your ruling:** None. Every question is settled ([Decision Ledger](#decision-ledger)); [WM-D1](#WM-D1) is a designer decision that the owner may overturn.

> **In short.** yolo composes one canonical MCP server table from the user's config and each pack
> projects it into that agent's own file. A workspace may *also* carry MCP config — a committed
> `.vscode/mcp.json`, a project `.mcp.json`, a devcontainer, `.pi/mcp.json` — and the agents that
> read those files pick them up. **That is fine and intended.** When a workspace file and yolo's
> canonical `mcp_servers` table name the same server, each agent's vendor merge order stands
> (usually workspace wins), and yolo discloses the collision on the launch stream from
> pack-declared `workspace_mcp_sources` ([WM-D1](#WM-D1)).

**A sibling question with the same shape.** [§5](#5-what-this-does-not-propose) links
[the workspace skills layer](../reference/agent-briefings.md#the-workspace-layer), which asks whether a repo's own *skills* may reach
whichever agent the reader chose. This doc is that question for MCP config, and the answer here is
simpler only because a workspace MCP file is already the mechanism the agent reads — there is no
composition to add.

## 1. The position

**yolo does not prevent a workspace's MCP config from reaching an in-jail agent, and does not want
to.** An agent finding the workspace's own MCP config is desired behavior: the file is the repo's or
the user's, and keeping it from the agent is not a goal this project has. The canonical `mcp_servers`
table is a *source*, not a *filter*.

This is stated because the code used to say the opposite. `internal/cli/run/assemble.go` bound
`/dev/null` over `<workspace>/.vscode/mcp.json` so an agent read an empty file, under a comment that
began *"Each makes the agent read an EMPTY file where the host has a real one."* That shadow was
removed on 2026-09-22 ([§3](#3-the-removal-2026-09-22)); the decision not to re-add it is in
[`retired-decisions.md`](../plans/retired-decisions.md#a-jail-does-not-shadow-workspace-mcp-config).

The shadow was also never the boundary it looked like. Its only in-jail reader is Copilot CLI, and
Copilot loads **three** repo-root MCP files, not one; the other two were never bound over. A single
blanked file is not a boundary, which is the second reason not to reach for that framing even if
someone later decides they do want one.

## 2. What each agent reads at project scope — measured

Checked against the agent bundles installed in a jail on 2026-09-22, version named per row. This is
evidence about those versions, not a claim about every version.

| Agent | Repo-root MCP file(s) it loads | Evidence |
|---|---|---|
| Copilot CLI `1.0.20` | `.mcp.json`, `.vscode/mcp.json`, `.devcontainer/devcontainer.json` | the loader `pW` → `jPs` in the installed bundle dispatches on those three basenames and logs `Loaded workspace MCP config from .vscode/mcp.json: N server(s)`; the interactive path calls it with `includeWorkspaceSources: true`, and folder-trust is bypassed under `--yolo`, which `packs/copilot` sets |
| Claude Code `2.1.278` | project-root `.mcp.json` | the installed binary carries `Project .mcp.json is not a regular file`, `project .mcp.json approval`, and `MCP server … already exists in .mcp.json` |
| opencode, pi, codex, agy | their own files, not these | `opencode.json`; `~/.pi/agent/mcp-adapter.json`, which is pi-mcp-adapter's (since pi 0.99.0 pi's own MCP client reads `~/.pi/agent/mcp.json` and a trusted project's `.pi/mcp.json`, as the note below the table says); `~/.codex/config.toml`; `~/.gemini/…/mcp_config.json`. No project-scope reader of the three files above was found |

So the file set a jail would have to consider is **four sources across two agents**, and yolo ever
bound over exactly one of them.

⚠ **pi has a project-scope reader since 0.99.0**, which this 2026-09-22 reading predates: pi's own
MCP client reads `~/.pi/agent/mcp.json` and, only in a project pi trusts, the project's
`.pi/mcp.json` (re-read 2026-10-01 in pi 0.99.2, `dist/extensions/mcp/config.js`, `loadMcpConfig`).
In a jail the pi pack sets `defaultProjectTrust: "always"`, so a repository's `.pi/mcp.json`
reaches pi there, which is [§1](#1-the-position)'s position applied to a fifth file; yolo's own
table goes to `~/.pi/agent/mcp.json` and never to the project file ([pi's MCP
files](../reference/mcp-configuration.md#pis-mcp-files)). Shipped packs added after the 2026-09-22
survey (`omp`, `muse-code`) have not been measured for project-scope MCP readers, which is one more
reason collision disclosure in [§4](#4-precedence-and-collision-disclosure-wm-d1) is pack-declared
rather than hardcoded in core.

## 3. The removal (2026-09-22)

`internal/cli/run/assemble.go` no longer emits `-v /dev/null:/workspace/.vscode/mcp.json:ro`. The
`.overmind.sock` shadow is kept and is unrelated — that one is about a **route** (the jail has no way
to the host's overmind daemon, and `OVERMIND_SOCKET` points at `/tmp/overmind.sock` in-jail), not
about keeping workspace content from an agent.

Two mechanical costs, neither of them about isolation, made the removal a clear call:

- **A device node breaks git.** The bind makes the destination a character device (`1:3`), which git
  can neither hash nor `git add`. On a *tracked* `.vscode/mcp.json` — as in a repo that commits one —
  that is a permanently dirty, uncommittable path. This is the observed symptom that started the
  thread.
- **It fired on file existence, not on a reader.** Every jail whose workspace happened to contain the
  file paid that cost, whether or not any selected agent read it.

⚠ **Do not "fix" a re-add by binding an empty regular file.** That is fail-open in the one way that
matters: git would stage the empty blob, so an in-jail `git commit -a` would record an *emptied*
config. The device node fails closed, which is the property to keep if this bind ever comes back.

## 4. Precedence and collision disclosure (`WM-D1`)

*Designer decision (2026-12-03, reversible by the owner), settling [OQ-WM1](#OQ-WM1).*

**Precedence.** yolo imposes **no precedence rule of its own** between a workspace MCP file and the
canonical `mcp_servers` table. Each agent's vendor merge order stands (for Copilot CLI `1.0.20`,
`{...user, ...workspace}` so the workspace wins; each other agent decides by its own rule). yolo
never shadows, rewrites, or strips a workspace MCP file ([§1](#1-the-position),
[§3](#3-the-removal-2026-09-22)).

**Disclosure.** Because silently losing a configured `mcp_servers.<name>` entry to a workspace file
violates the project's standing *never silent* discipline
([report tiers](../reference/report-tiers.md#principles), P4/P5), yolo discloses every name
collision between the canonical table and a selected pack's workspace MCP files on the launch
stream.

### 4.1 Pack declaration (`workspace_mcp_sources`)

Core does not know what an agent is and never hardcodes `.mcp.json`, `.vscode/mcp.json`,
`.devcontainer/devcontainer.json`, or `.pi/mcp.json`. Instead, a pack declares the workspace MCP
files its tool reads as a pack-wide top-level field on `packdecl.Manifest` (the same shape as
`session_homes` and `advisory_min_versions`):

```toml
workspace_mcp_sources = [
  { path = ".mcp.json", keys = ["/mcpServers"] },
]
```

- **`path`** (required): workspace-relative POSIX path. Validation (`internal/packdecl`) refuses
  empty paths, leading `/`, and `..` segments.
- **`keys`** (required, non-empty): list of RFC 6901 JSON pointers (each starting with `/`) pointing
  at the JSON object(s) in that file whose top-level keys are MCP server names.

Initial declarations on shipped packs (matching [§2](#2-what-each-agent-reads-at-project-scope--measured)):

| Pack | `workspace_mcp_sources` |
| :--- | :--- |
| `packs/claude/pack.toml` | `[{ path = ".mcp.json", keys = ["/mcpServers"] }]` |
| `packs/copilot/pack.toml` | `[{ path = ".mcp.json", keys = ["/mcpServers"] }, { path = ".vscode/mcp.json", keys = ["/servers", "/mcpServers"] }, { path = ".devcontainer/devcontainer.json", keys = ["/customizations/vscode/mcp/servers"] }]` |
| `packs/pi/pack.toml` | `[{ path = ".pi/mcp.json", keys = ["/mcpServers"] }]` |

Other packs (`opencode`, `codex`, `agy`, `omp`, `muse-code`) declare none until a project-scope MCP
reader is measured for them. Adding `workspace_mcp_sources` to shipped `packs/*/pack.toml` requires
the corresponding guarded `knownReleaseBreaks` entry in `packs/releasedecode_test.go`
(`TestShippedPacksDecodeUnderTheLastRelease`) until the next release carries the field.

### 4.2 Detection, safety, and scope

- **Where it runs:** host-side during fresh launch preparation for all four jail setups
  (`podman-self`, `apple-container-self`, `seatbelt-self`, `seatbelt-yolo-account`) and for
  `yolo host -- <agent>` when run from a workspace. It does **not** run on attach (attach does not
  re-compose `mcp_servers`) and does **not** run in `yolo host apply` (no workspace).
- **Canonical set:** active server names in the host-composed `mcp_servers` table
  (`packload.ComposeMCPServers`, i.e., user `mcp_servers` merged over selected packs' `[[mcp]]`
  entries, excluding `"off"`/`null` removals). When that set is empty or no selected pack declares
  `workspace_mcp_sources`, nothing is read.
- **Safe workspace reads:** each declared `path` is opened strictly inside the workspace root
  without following symlinks (`os.Root` / `O_NOFOLLOW`, matching
  [`workspaceskills.go`](../../internal/jailcontent/workspaceskills.go) and
  [`no-symlink-guessing-principle.md`](../reference/no-symlink-guessing-principle.md)). Missing
  files, symlinks, non-regular files, and files that fail to parse are skipped silently — a broken
  or absent workspace file never refuses a launch.
- **Parser:** `internal/json5`, because `.vscode/mcp.json` and `.devcontainer/devcontainer.json`
  are JSONC files that commonly contain comments and trailing commas. Non-object values at a
  declared pointer are ignored.

### 4.3 Launch stream output

- **Deduplication ([`report-tiers.md`](../reference/report-tiers.md#principles) P1):** collisions are deduplicated across selected packs by
  `(path, server)` so selecting both `claude` and `copilot` discloses a colliding server in
  `.mcp.json` once, not twice. Output is sorted by `path`, then `server`.
- **Non-suppressible ([`report-tiers.md`](../reference/report-tiers.md#principles) P4):** emitted on the launch stream and teed to
  `<workspace>/.yolo/logs/launch.log`.
- **Format ([message-shape rules](../reference/plain-language-principle.md#message-shape) S4, S6):** one terse line naming the server, the workspace file, and
  that vendor merge order applies, followed by the copy-pasteable command on its own indented line
  with no backticks (and no `yolo:` prefix on the launch stream):

```text
mcp_servers.<name> also declared in <path>; the agent's own merge order applies (usually workspace wins).
  yolo config set mcp_servers.<name> off
```



## 5. What this does not propose

- **Not a pack-declared shadow**, and not coverage of all four [§2](#2-what-each-agent-reads-at-project-scope--measured)
  sources. That was the earlier candidate ("fix B") and it dissolves with [§1](#1-the-position)'s
  position: there is no isolation property to complete.
- **Not core learning tool names.** A future mechanism that did want to act per-agent would have to
  arrive as a pack declaration, exactly as [the workspace skills layer](../reference/agent-briefings.md#the-workspace-layer) concludes for
  skills.
- **Not touching the `.overmind.sock` shadow**, which is a route concern
  ([§3](#3-the-removal-2026-09-22)).

## 6. The other direction — writes, a different concern with a different home

Removing the bind has one side effect worth naming so it is not mistaken for this doc's subject: the
bind was `:ro`, so `<workspace>/.vscode/mcp.json` is now **writable by in-jail agents** through the
read-write workspace bind.

If the concern is the *inverse* direction — a jailed agent writing a file the **host** later reads and
executes — that is the blind cell, and its home is
[`../reference/host-execution-from-the-workspace.md`](../reference/host-execution-from-the-workspace.md#the-two-axes),
which already names `.mcp.json` in that class and whose sanctioned instrument is
`workspace_readonly` and its protected-path list, not a `/dev/null` bind. Note this is not a new
class: `.git/hooks` and root `.mcp.json` were already writable in-jail, so the shadow was one entry on
a list that was never complete.

## 7. Verification status

- **MEASURED:** the removal and the surviving `.overmind.sock` shadow, at the argv level —
  `internal/cli/run/shadowbinds_test.go` asserts exactly one `/dev/null:` bind and that no
  `.vscode/mcp.json` bind is emitted, in both directions (re-adding it and deleting the survivor each
  fail the test). It reads the assembled argv and starts no container.
- **MEASURED:** the [§2](#2-what-each-agent-reads-at-project-scope--measured) project-scope file sets,
  read out of the installed agent bundles named there.
- **UNMEASURED:** the in-jail end-to-end outcome. `integration/isolation_test.go` asserts
  `.vscode/mcp.json` reads *through*, but the container-backed suite could not be run where the
  removal landed (the image copy hit a full disk), so the mount-namespace half has not been observed
  running. The next `just test` on a machine with room settles it.
- **UNBUILT:** [WM-D1](#WM-D1) (`workspace_mcp_sources` declaration and launch-stream collision
  disclosure).

---

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="WM-D1"></a><a id="OQ-WM1"></a>**WM-D1 ([OQ-WM1](#OQ-WM1))** | *Designer decision (2026-12-03, reversible by the owner).* **Vendor merge order stands (usually workspace wins), and yolo discloses every collision on the launch stream from pack-declared `workspace_mcp_sources`.** Each pack declares its workspace-relative JSON5/JSON files and RFC 6901 JSON pointers (`workspace_mcp_sources = [{ path = "...", keys = ["/..."] }]`) on `packdecl.Manifest`; host launch preparation reads them safely without following symlinks (`os.Root` / `O_NOFOLLOW`), intersects with active `ComposeMCPServers` entries, deduplicates by `(path, server)` across selected packs, and prints one non-suppressible disclosure line plus the `yolo config set mcp_servers.<name> off` remedy. Rejected alternatives: enforcing "canonical wins" by shadowing/rewriting workspace files (violates [§1](#1-the-position) and breaks git on tracked files); hardcoding workspace filenames in core (violates pack-system separation); silent vendor precedence (violates *never silent* in `report-tiers.md`). | 2026-12-03 | [§4](#4-precedence-and-collision-disclosure-wm-d1) | — |

---

## Open Questions

None. Every filed question is settled in the [Decision Ledger](#decision-ledger) as a designer
decision that the owner may overturn.