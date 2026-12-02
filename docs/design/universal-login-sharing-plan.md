---
title: "Universal login sharing — implementation plan (seed)"
date: 2026-10-13
status: draft
stage: SKETCH
next: "Complete this implementation plan against the current tree (design accepted 2026-12-02; OQ-ULS1..OQ-ULS3 settled as designer decisions ULS-D1..ULS-D3)"
depends-on:
  - universal-login-sharing.md#OQ-ULS1
  - universal-login-sharing.md#OQ-ULS2
  - universal-login-sharing.md#OQ-ULS3
tags: [credentials, auth, host, jails, shared-credentials, sketch]
summary: "Seed of the implementation plan for universal login sharing: code paths surfaced during design for managed host views (ULS-D1), the user-scope opt-in switch (ULS-D2), and pi's session-home integration. Not a hand-off; a planner completes this against the tree."
---

# Universal login sharing — implementation plan (seed)

**Status:** 2026-12-02. Seeded during design; not a hand-off, and still a seed until a planner
completes it against the tree. All three open questions are now settled as designer decisions
([ULS-D1](universal-login-sharing.md#ULS-D1)–[ULS-D3](universal-login-sharing.md#ULS-D3),
reversible by the owner). **Do not build from this while it is a seed.** The design wins on
behavior: [`universal-login-sharing.md`](universal-login-sharing.md).

## What is already built (so the plan does not re-derive it)

| Piece | Where | Note |
| :--- | :--- | :--- |
| The file-share rule and its ordering | [`internal/entrypoint/sharedlink.go`](../../internal/entrypoint/sharedlink.go) (`linkThroughShared`, `sharedFileNode`) | "shared side always wins" only after a copy reports success; read the warning before editing |
| The hook dispatch | [`internal/entrypoint/packhooks.go`](../../internal/entrypoint/packhooks.go) (`linkSharedCredential`, `linkSharedDirectory`, `linkIntoSharedDir`) | runs in the entrypoint only |
| The bind source for machine-scope dirs | [`internal/cli/run/shareddirsources.go`](../../internal/cli/run/shareddirsources.go) (`ensureSharedDirSources`, `paths.GlobalHome()`) | host-side, before any container starts |
| The host-only managed agent store path | [`internal/paths/paths.go`](../../internal/paths/paths.go) (`HostAgentStoreDir`) | `~/.local/share/yolo-jail/host-agents/<pack>`, `0700`, never mounted by any jail |
| The one brokered host view | [`internal/cli/hostclaudeview.go`](../../internal/cli/hostclaudeview.go) (`hostClaudeView`) | Claude's live broker view ([CL-D27](claude-login-without-interception.md#CL-D27)), starting a launch-owned private broker ([HD-D23](host-daemon-ownership.md#HD-D23)) |
| Host per-launch session homes | [`internal/cli/hostsessionhome.go`](../../internal/cli/hostsessionhome.go) (`prepareHostSessionHomes`) | already redirects `PI_CODING_AGENT_DIR` for `pi` (`packs/pi/pack.toml`); today links `auth.json` to `~/.pi/agent/auth.json` |
| The closed hook set | [`internal/packdecl/packdecl.go`](../../internal/packdecl/packdecl.go) (`KnownHooks`: `shared_credentials`, `shared_directory`, `unshare_directory`, `per_jail_history`, `boot_check`) | unchanged under [ULS-D3](universal-login-sharing.md#ULS-D3) (no sixth hook needed) |
| Prune exclusion of machine credential stores | [`internal/prune/shadowed.go`](../../internal/prune/shadowed.go) (`PruneShadowedHome`, `ShadowedHomePaths`) | only sweeps `.cache`, `.npm`, `.npm-global`, `.local`, `go`; never sweeps `.<agent>-shared-credentials` |

## Checks for the planner to run against the tree

- **Config schema and scope enforcement for `host_shared_credentials` ([ULS-D2](universal-login-sharing.md#ULS-D2)).**
  Check `internal/config/schema.go`, `internal/config/validate.go`, `internal/cli/config_ref.txt`,
  and the user-only key refusal list so workspace/project config refuses `host_shared_credentials`
  naming `yolo config set host_shared_credentials true --user`.
- **Pack manifest schema for `host_view` ([ULS-D1](universal-login-sharing.md#ULS-D1)).**
  Check `internal/packdecl/packdecl.go` and `internal/packdecl/workspaceverdict.go` for adding an
  optional `host_view` table on `[[hook]]` (`hook = "shared_credentials"`) supporting
  `mode = "session_home"` and `mode = "env"` (`env = "<VAR>"`), refusing duplicate targets and
  workspace-pack declarations.
- **Session-home link override for `pi` (`mode = "session_home"`).**
  Check `internal/cli/hostsessionhome.go` and `internal/sessionhome/` to see how `shared` entries
  (specifically `auth.json`) are linked into the scratch session home and how to override one entry
  to point at `paths.HostAgentStoreDir("pi")/auth.json` while keeping every other shared entry
  linked to `~/.pi/agent`.
- **Resident parent path in `yolo host -- <agent>`.**
  Check `internal/cli/host.go` for the condition that keeps `yolo host --` resident instead of
  calling `syscall.Exec`, so non-brokered host-view launches always run the exit-boundary harvest.
- **Interaction with `hostClaudeView` and `YOLO_CLAUDE_CREDENTIAL_VIEW`.**
  Check `internal/cli/hostclaudeview.go` and `internal/claudeview/claudeview.go` so
  `host_shared_credentials = true` also enables Claude's host view alongside
  `YOLO_CLAUDE_CREDENTIAL_VIEW=1` until [CL-D7](claude-login-without-interception.md#CL-D7) deletes
  the temporary env dial.
- **Redirection knobs for `agy` and `muse-code` (future follow-up, not blocking `pi`).**
  [`mcp-auth-stores.md`](../research/mcp-auth-stores.md) notes that Muse reads
  `$XDG_CONFIG_HOME/muse/auth.json`, which moves all of `~/.config` (not a narrow credential-only
  knob); verify before ever adding `host_view` to `packs/muse-code/pack.toml` or
  `packs/agy/pack.toml`.

## Sequencing (below the design's altitude)

1. Add user-scope boolean `host_shared_credentials` (default `false`) to config schema, validation,
   `yolo config set`, and `yolo check` ([ULS-D2](universal-login-sharing.md#ULS-D2)).
2. Add optional `host_view` declaration to `packdecl` (`shared_credentials` hook) and declare
   `mode = "session_home"` on [`packs/pi/pack.toml`](../../packs/pi/pack.toml)
   ([ULS-D1](universal-login-sharing.md#ULS-D1)).
3. Implement the host-only `flock` (`5s` timeout), boundary validation (`O_NOFOLLOW`, regular file,
   `1 MiB` cap), atomic seed/harvest (`0600` in `0700` `paths.HostAgentStoreDir`), resident-parent
   wiring, and non-fatal degradation in `yolo host --` ([ULS-D1](universal-login-sharing.md#ULS-D1)).
4. Wire `host_shared_credentials = true` into `hostClaudeView` alongside
   `YOLO_CLAUDE_CREDENTIAL_VIEW=1`, and add disclosures for skipped `shared_credentials` packs
   without `host_view` (`agy`, `muse-code`).
5. Add unit tests covering config scope refusal, seed/harvest happy paths, concurrent mtime
   conflict resolution, symlink/oversize rejection, non-fatal fallback, and `yolo prune`
   preservation.
