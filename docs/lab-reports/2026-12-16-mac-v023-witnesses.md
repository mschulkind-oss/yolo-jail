---
title: "Mac at cd75d09d9: the unified-home witnesses pass, but a guest's first launch skips the merge; container pack builds fail on this Mac"
date: 2026-12-16
tags: [lab-report, macos, unified-home, podman, apple-container, seatbelt, witnesses]
summary: "Ran the v0.23 Mac witnesses for FORMS-MAC-2 on the owner's Mac with yolo 0.22.0+53 (cd75d09d9) in throwaway workspaces. W-UH1, W-UH8, W-UH9 and W-UH10 pass. W-UH6 passes only on a second launch: a guest setup's first launch in a workspace cannot open its not-yet-made slice and skips the merge (YOLO-JAIL-86). The MMP pack-tree integration tests pass at 01837ae64. W-UH2 is partial, W-UH3 needs a person at an interactive claude, and OQ-MT6 needs an intercepting proxy. Found on the way: the matt-pi fork build fails with EACCES in Linux build jails on this Mac (YOLO-JAIL-84), and a default 2 GiB Podman machine OOM-kills parallel build jails with no hint in the refusal (YOLO-JAIL-85)."
---

# Mac at `cd75d09d9`: the v0.23 unified-home witnesses

**Checked 2026-12-16 on the owner's Mac** (macOS 26.5, darwin/arm64).

| Item | Version |
|---|---|
| Installed `yolo` | 0.22.0+53 (`cd75d09d9`) |
| Integration tests | checkout at `01837ae64` |
| Apple Container | container CLI 1.1.0 |
| Podman | 6.1.4, machine `podman-machine-default` (applehv, arm64, 5 CPUs, 2048 MiB, rootless) |

Every launch ran in a throwaway workspace I made for these checks (`/Users/Shared/yolo/uh-v023*`), each with no
config of its own, under the owner's user config. That config sets `setup = "seatbelt-self"`.
The owner approved `--accept-config-changes` for these workspaces only. Evidence is in
[`2026-12-16-mac-v023-witnesses/`](2026-12-16-mac-v023-witnesses/); token values, the employer's CA name, the
flapboard hub address and the hostname are redacted there.

The witness steps are in [unified-workspace-home §13.3](../design/unified-workspace-home.md#mac-checks).

## Results

| Witness | Result |
|---|---|
| W-UH1: sessions follow a switch (Apple Container → Podman) | **Pass** |
| W-UH2: how each agent keys a session by directory | **Partial** |
| W-UH3: whether an agent follows an alias | **Not run**: needs a person at an interactive `claude` |
| W-UH6: a stranded home is merged | **Pass on the second launch**; the first launch skips the merge |
| W-UH8: a container and a guest write at once; the second guest is refused | **Pass** |
| W-UH9: a moved workspace keeps its links | **Pass**, with two notes on the witness text |
| W-UH10: the yolo account joins the unified home | **Pass**, from its second launch |
| `TestMacosUserPackTreeProgram*` (MMP-D22, MMP-D23) | **Pass** at `01837ae64` |
| OQ-MT6: native TLS through an intercepting proxy | **Not run**: this Mac has an MDM CA but no intercepting endpoint |
| OQ-SU4: the default setup is seatbelt | **Masked**: the user config names `seatbelt-self` |

### W-UH1

1. Two `apple-container-self` launches: the first writes `ac` to
   `~/.claude/projects/-workspace/w-uh1.jsonl`, and the second runs `true`. Both exit 0. The second prints
   `Merged 2 files from 1 homes into this workspace's shared home.` (`w-uh1-a2.txt`, `w-uh1-b.txt`).
2. `yolo --setup podman-self -- cat /home/agent/.claude/projects/-workspace/w-uh1.jsonl` printed `ac` and exit 0
   (`w-uh1-c3.txt`, line 266).
3. `w-uh1.jsonl` exists once, under `.yolo/unified-home/.claude/projects/-workspace/` (`w-uh1-ls.txt`).

Both container slices link
`projects -> /workspace/.yolo/unified-home/.claude/projects`. That is the absolute container target
[UH-D4](../design/unified-workspace-home.md#decision-ledger) specifies.

**Deviation:** the Podman read needed `YOLO_ALLOW_MISSING_PROGRAMS=1`, and so did the Apple Container
launches. Without it the launch refuses because the matt-pi pi fork has no build on this machine
(`w-uh1-c2.txt`). See [Container pack builds](#container-pack-builds-fail-on-this-mac). This Mac's Apple
Container has no network egress, by the owner's choice (IP forwarding is off). Each Apple Container launch spent
about 447 s in `container.provision` waiting out mise's network timeouts.

### W-UH2

- `yolo --setup seatbelt-self -- pwd -P` prints the real path, `/Users/Shared/yolo/uh-v023-w10`
  (`w-uh2-pwd.txt`, line 189).
- pi keys sessions by the real path. The owner's forms workspace, read and not changed, holds
  `.yolo/unified-home/.pi/agent/sessions/--Users-matt-code-forms--`.
- Claude has never run under seatbelt here, so there are no `projects` names to report. There is no
  Copilot `workspace.yaml` and no agy `projects.json` on this Mac.

The claude and Copilot names stay open until someone runs those agents interactively under `seatbelt-self`.

### W-UH6

The workspace `/Users/Shared/yolo/uh-v023-w6` started with no `seatbelt-self` slice and two stranded sessions,
**planted by hand**. This build merges at every launch, so it cannot make a stranded home of its own.

- `.yolo/setups/podman-self/home/claude/projects/-workspace/p.jsonl`
- `.yolo/setups/apple-container-self/home/.claude/projects/-workspace/a.jsonl`

`yolo stop` printed "Nothing to stop". Then one launch (`w-uh6.txt`) printed no `Merged` line. Instead, line 50
reads:

```text
This setup's home /Users/Shared/yolo/uh-v023-w6/.yolo/setups/seatbelt-self/home could not be opened (statat seatbelt-self: no such file or directory), so it is not shared with the workspace's other setups.
```

Both files stayed where they were. The new slice wrote its own `history.jsonl` and `jail-history/` inside the
slice.

A **second** launch printed `Merged 3 files from 3 homes into this workspace's shared home.` (`w-uh6-b.txt`,
line 30). Both sessions then sat under `unified-home/.claude/projects/-workspace/`. No `.from-` name appeared,
and the slice's `projects` link reads `../../../../unified-home/.claude/projects`.

Reading the code: `run.go:924` calls `unifyHome` for the guest before the guest's slice exists. Then
`paths.OpenWorkspaceHomeRoot` at `unifyhome.go:271` fails and returns, before the guest branch that makes missing
slice directories. W-UH10's first `seatbelt-yolo-account` launch printed the same line, naming
`statat setups` (`w-uh10.txt`, line 51). Filed as **YOLO-JAIL-86-guest-first-launch-skips-merge**.

**Decision needed:** should the guest launch make its slice root before opening it, so that one launch merges
stranded sessions, as [UH-R1](../design/unified-workspace-home.md#UH-R1) expects?

### W-UH8

Run by [`w-uh8.sh`](2026-12-16-mac-v023-witnesses/w-uh8.sh) in `/Users/Shared/yolo/uh-v023`. Before the
writers started, `podman-self` and `seatbelt-self` each launched twice.

**Deviation:** the writer loops ran 30 iterations of 2 s, not 5. Each launch here takes 80–90 s, so 5 iterations
would not overlap. Each start waited for the previous writer's first line to appear, not for a set time.

| Step | Time | Observed |
|---|---|---|
| Terminal 1, `podman-self` writes `c<i>` | first line 12:41:49 | exit 0 |
| Terminal 2, `seatbelt-self` writes `g<i>` | first line 12:42:29, while terminal 1 was at `c20` | exit 0 |
| Terminal 3, `seatbelt-yolo-account -- true` | 12:42:52, while terminal 2 was still writing | refused, exit 1 |

Terminal 3's refusal (`w-uh8-t3.txt`):

```text
Refusing to launch: `seatbelt-self` is running for this workspace and shares its home with `seatbelt-yolo-account`. Stop it with `yolo stop --setup seatbelt-self`, then launch again.
```

`c.jsonl` holds exactly `c1` to `c30` in order, and `g.jsonl` holds exactly `g1` to `g30`. No copy exists
outside `unified-home`. The seatbelt slice's `projects` link is relative.

### W-UH9

After the move, the `g` session is read (`w-uh9.txt`, line 167) and the slice's link still reads
`../../../../unified-home/.claude/projects` (`w-uh9-ls.txt`). Two notes on the witness text:

- As written, `yolo … -- cat ~/.claude/…` lets the **host** shell expand `~` to the owner's home. I ran it as
  `sh -c 'cat ~/.claude/…'`.
- The moved workspace has a new identity, so its first launch asks for approval again. An unattended run needs
  `--accept-config-changes`.

### W-UH10

The first `seatbelt-yolo-account` launch in a new workspace had no `projects` link. It printed the
could-not-be-opened line from W-UH6. After that launch created the slice, the next launch printed
`Merged 1 files from 1 homes` and laid
`projects -> ../../../../unified-home/.claude/projects` (`w-uh10-b.txt`, line 29; `w-uh10-c.txt`, line 136).
It printed no private-home line. Its first-launch gap is the YOLO-JAIL-86 defect.

### Pack-tree integration tests

With an untouched Apple Container setup, `go test -run TestMacosUserPackTreeProgram ./integration` at `01837ae64`
passes. That includes `TestMacosUserPackTreeProgramBuildsOnceAndRebuildsOnChange` (41.22 s;
`mmp-buildsonce-01837ae64.txt`, `mmp-pack-tree-program-e0e0fc670.txt`). The prebuilt-URL variant skips, because
`YOLO_TEST_DARWIN_PREBUILT_URL` is unset.

## Found on the way

### Container pack builds fail on this Mac

**YOLO-JAIL-84-fork-build-eacces-container-mac.** In a `podman-self` build jail, the matt-pi pi fork
(v1.10.0 + `patch/pi`) fails:

```text
Error: EACCES, Permission denied 'dist/providers/data'
```

The failing step is `package-files.mjs copy src/providers/data dist/providers`
(`build-mschulkind-oss--matt-pi--pi-231bf31e.log`, line 155). Under Apple Container, pi-subagents failed the same
way on `/workspace/src/dist-pkg/agents` (`w-uh1-a2.txt`). The same packs build under `seatbelt-self`.

A plain `podman run` of the same image, mounting a host directory, ran `fs.cpSync` of that shape cleanly, both as
root and as `--userns=keep-id --user 501:20`. So the build jail's own mounts or user mapping are part of it.
The failed staging tree is deleted, so its modes could not be inspected.

**YOLO-JAIL-85-podman-vm-oom-unnamed.** In the same launch, pi-subagents' `tsc` was SIGKILLed. The VM's kernel
log shows a global OOM kill of a build container (`podman-vm-oom.txt`). The machine is `podman machine init`'s
default 2 GiB with no swap, and several build jails ran at once. The refusal says only "failed with exit status 1"
and names no memory fix.

### Smaller notes

- Every launch prints
  `MCP sign-in: slack: source state is unreadable; restore the agent's regular private store, then yolo config set mcp_servers.slack.oauth.client_id <id> --user`
  (`w-uh10.txt`, line 134), from the owner's user config. I did not look into it.
- The host-side `find` in my W-UH8 script hit the guardrails blocker ("find is blocked…"). That is expected on
  a host that selects `guardrails`, and the copy of the script here now uses `/usr/bin/find`.

## Open

1. YOLO-JAIL-86: make one guest launch merge. Then re-run W-UH6 and W-UH10 as single launches.
2. YOLO-JAIL-84: once container builds work on this Mac, re-run W-UH1 without `YOLO_ALLOW_MISSING_PROGRAMS`.
3. W-UH3 and the claude and Copilot half of W-UH2 need the owner at an interactive agent.
4. OQ-MT6 needs an intercepting proxy, which this Mac does not have.
