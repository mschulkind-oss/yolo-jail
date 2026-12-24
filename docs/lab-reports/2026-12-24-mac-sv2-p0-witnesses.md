---
title: "Mac: SandVault 2 (sv2) P0 witnesses for the composable sandbox interface"
date: 2026-12-24
tags: [lab-report, macos, sandvault, sv2, confinement-provider, witnesses]
summary: "The six P0 witnesses from composable-sandbox-interface.md §3.2, run against sv2 0.13.0 on the owner's Mac. Two pass outright: sv2 shell runs an argv with nothing added, and the sandbox account is sv2-<host user>-<profile>, uid 604, home /Users/sv2-<host user>-<profile>, stable per host user and profile. Concurrent sessions share one account, its files, its signals and its Unix sockets, at about 0.63 s a launch, but launches serialize. Read-only, writable and .endpoint grants work across the account boundary, but only through a policy file plus host ACLs. sv2 cannot take a per-launch port or path: every grant is a policy file applied profile-wide with sv2 profile set."
---

# Mac: SandVault 2 (`sv2`) P0 witnesses

**Run on 2026-12-24 on the owner's Mac:** Apple M1 Max, arm64, macOS 26.5 (25F71). SandVault
1.54.0 from Homebrew, which ships `sv2 0.13.0` (`sv2 --version` also prints
`install-version helper=24,sudoers=2,sshd=1,profile=32`). The yolo-jail tree was at main
`b73a52a3c`. The upstream source read for this report is
[webcoyote/sandvault](https://github.com/webcoyote/sandvault) at tag `v1.54.0`, directory `sv2/`.

These are the six witnesses of
[§3.2 of the composable sandbox interface](../design/composable-sandbox-interface.md#32-friction-points-to-verify-in-the-sv2-prototype).
No AI agent ran inside `sv2`: every command used `sv2 shell`, which runs a login shell or one
command as the sandbox account. Nothing used `sudo`. The design doc is unchanged; the yolo-jail
agent folds these results in. The evidence files are in
[`2026-12-24-mac-sv2-p0-witnesses/`](2026-12-24-mac-sv2-p0-witnesses/), with the host user's
name replaced by `<owner>`.

Two terms used below:

- An **`sv2` profile** is a named sandbox: one macOS account, one workspace directory and one
  policy. `sv2 shell` made the `default` profile on first use.
- An **`sv2` policy** is a Seatbelt (`sandbox-exec`) profile in `sv2`'s include syntax. A
  user's policies are files in `~/.config/sandvault2/policies/NAME.sb`. `sv2 profile set
  PROFILE --policy=NAME` has the root helper render it to
  `/Library/Application Support/sandvault2/profiles/<host user>/<profile>.sb`, and every session
  of that profile started afterwards uses the rendered copy.

## Observed

| Friction point | What `sv2` does today | What the prototype must resolve | Measured (sv2 0.13.0) |
| :--- | :--- | :--- | :--- |
| **No double flag injection** | The `claude` agent wrapper injects `--dangerously-skip-permissions` and `--append-system-prompt`. | A raw command mode with no agent-wrapper flags. | **Pass.** `sv2 shell CMD ARGS...` is the raw mode. Its guest launcher runs `exec /bin/zsh -lc 'exec -- "$@"' sv2 "$@"` (`sv2/guest/launch.sh`, the `shell)` branch), so the login shell reads the sandbox account's startup files and then becomes the command. `sv2 shell /bin/sh -c 'printf "argv[%s]\n" "$0" "$@"' zero "a b" "" "--flag=x" '$HOME'` printed exactly `zero`, `a b`, the empty string, `--flag=x` and a literal `$HOME`, with nothing added; `sv2 shell /bin/sh -c 'exit 7'` returned 7. ([`w1-raw-argv.txt`](2026-12-24-mac-sv2-p0-witnesses/w1-raw-argv.txt)) |
| **Loopback broker reachability** | Policies support `(remote tcp "localhost:<port>")`. | A per-launch loopback port grant without changing the user's persistent policy. | **`sv2` cannot** grant a port per launch. A grant works only by editing a policy file and running `sv2 profile set`. With a host listener on random port 57753: under the built-in `sv2/default`, `sv2 shell /usr/bin/curl -sS -m 5 http://127.0.0.1:57753/index.txt` printed `broker-ok`, because `sv2/component/network` allows `(remote ip)`, which is every address and port. Under the throwaway policy `yolo-p0-witness` (the default without the network component), the same command failed with `curl: (7) Failed to connect ... Couldn't connect to server`. After appending `(allow network-outbound (remote tcp "localhost:57753"))`, the next session still failed and warned `policy yolo-p0-witness has changed since it was set on profile 'default' ... (stale gazpacho)`. After `sv2 profile set default --policy=yolo-p0-witness`, it printed `broker-ok`. ([`w2-default-policy.txt`](2026-12-24-mac-sv2-p0-witnesses/w2-default-policy.txt), [`w2-no-grant.txt`](2026-12-24-mac-sv2-p0-witnesses/w2-no-grant.txt), [`w2-grant.txt`](2026-12-24-mac-sv2-p0-witnesses/w2-grant.txt)) |
| **Read-only mounts & `$HOME`** | `sv2` substitutes `$HOME` and `$WORKSPACE` and runs as its own account. | yolo's staged home, read-only pack tree and `.endpoint` directory cross the account boundary without exposing host `$HOME`. | **Pass, with two gates.** Each path needs a policy rule (the policy layer) and Unix access for the account (the ACL layer). Under `sv2/default`, `/Users/Shared/...` is denied, because `basic-read` denies all of `/Users`. With `yolo-p0-witness` granting `ro/`, `rw/` and `endpoint/`, the reads still failed with `Permission denied` until the host user ran `chmod +a 'user:sv2-<owner>-default allow search' /Users/Shared/yolo` (that directory is mode `2770`, group `_yolojail`), plus a read ACE on the mode-`0600` `.endpoint` file and a write ACE on `rw/`. None of these needed `sudo`. Then `cat ro/pack.txt` printed `ro-content`, `cat endpoint/broker.endpoint` printed the file, and the write in `rw/` succeeded. Writes in `ro/` and `endpoint/` failed with `Operation not permitted` even after the account had Unix write there, so the refusal came from the policy. The host home stayed closed: `ls /Users/<owner>` gave `Operation not permitted`, and `cat /Users/<owner>/.zshrc` and `ls /Users/<owner>/code` gave `Permission denied`. `sv2` clears the environment and fixes `HOME=/Users/sv2-<owner>-default` (`session_env` in `crates/helper/src/launch.rs`), but a raw argv can set its own: `sv2 shell /usr/bin/env HOME=<rw dir> FOO=bar /bin/sh -c ...` saw that `HOME` and wrote `$HOME/.home-probe`. Files the session writes belong to `sv2-<owner>-default`, not the host user. ([`w3-default-policy.txt`](2026-12-24-mac-sv2-p0-witnesses/w3-default-policy.txt), [`w3-granted.txt`](2026-12-24-mac-sv2-p0-witnesses/w3-granted.txt), [`yolo-p0-witness.grant.sb`](2026-12-24-mac-sv2-p0-witnesses/yolo-p0-witness.grant.sb)) |
| **Ephemeral vs. persistent policy** | Named policies live in `~/.config/sandvault2/policies/`, at most `MAX_POLICY_BYTES` = 64 KiB. | Extra paths and ports by CLI flag (preferred), or a generated temporary component. | **Policy file only; no CLI flag.** The only per-run filesystem flags are `--write-scope`, `--write-dir` and `--write-repo`, and they accept only paths inside the profile's workspace: `--write-dir=/Users/Shared/yolo/throwaway-sv2-2026-12-24/rw` was refused with `is not in the workspace of profile 'default' (/Users/sandvault/<owner>/default), and a session writes only in its workspace ... (trespassing gooseberry)`. `sv2` has no flag for read paths or ports. A policy reaches a session only through `sv2 profile set`, which applies it to every session of that profile started afterwards (`sessions started from now on`), not just one launch. That took 0.19 s. The 64 KiB cap counts the policy with its includes (`crates/common/src/policy.rs`). The workspace is fixed too: started from `~/code/yolo-jail`, `sv2 shell /bin/pwd` printed `/Users/sandvault/<owner>/default`, and `--write-scope=project` from outside the workspace was refused (`stranded ferryman`). ([`w3-default-policy.txt`](2026-12-24-mac-sv2-p0-witnesses/w3-default-policy.txt), [`w2-grant.txt`](2026-12-24-mac-sv2-p0-witnesses/w2-grant.txt), [`cleanup.txt`](2026-12-24-mac-sv2-p0-witnesses/cleanup.txt)) |
| **Many execs, one sandbox** | Not covered by `agent.toml`. | Two concurrent invocations for one workspace share an account and see each other's processes and files; record the startup cost. | **Pass on sharing; launches serialize.** Two overlapping `sv2 shell` sessions both ran as `uid=604 user=sv2-<owner>-default`, with different `SV_SESSION_ID`s. B read A's PID file from the shared `$HOME`, A's file in the workspace and A's file in `$TMPDIR` (the same per-uid directory), and `kill -0 <A's pid>` succeeded. A Unix socket in `$HOME` carried `hello-from-B` from B to A (`nc -lU`, `nc -U`). `ps` is denied under `sv2/default` (`/bin/ps: Operation not permitted`). Listing processes needs the built-in `sv2/default-ps` policy; it was not tried here. Startup: ten sequential `sv2 shell /usr/bin/true` took 6.26 s in total (about 0.63 s each; single runs 0.64 to 0.72 s with a timer). Five concurrent `sv2 shell /bin/sleep 1` took 2.99 s, not about 1.6 s, so concurrent launches appear to queue, probably on the helper's registry lock. That cause is an inference and was not checked. The first run, which created the profile and account, took 2.37 s. ([`w5-concurrent.txt`](2026-12-24-mac-sv2-p0-witnesses/w5-concurrent.txt), [`w5-unix-socket.txt`](2026-12-24-mac-sv2-p0-witnesses/w5-unix-socket.txt), [`w5-startup-times.txt`](2026-12-24-mac-sv2-p0-witnesses/w5-startup-times.txt)) |
| **Which account** | `sv2` runs under its own dedicated account. | Its name and home, and whether it is stable per host user, so `chmod +a` grants can name it. | **Pass.** `sv2-<owner>-default`: `UniqueID: 604`, `PrimaryGroupID: 604`, `NFSHomeDirectory: /Users/sv2-<owner>-default`, `UserShell: /bin/zsh`, `IsHidden: 1`, a member of group `sv2-sandboxes` (gid 603). The name is `format!("sv2-{user}-{profile}")` (`account_name` in `crates/common/src/lib.rs`), so it is the same for a given host user and profile, and differs between profiles. The uid comes from a root-owned registry whose `next-id` only grows from 600 and never reuses an id (`crates/helper/src/registry.rs`), so it stays the same while the profile exists and changes if the profile is removed and added again. The workspace `/Users/sandvault/<owner>/default` belongs to the host user (mode `0700`) and carries inheritable ACEs for both the host user and the sandbox account. ([`w6-account.txt`](2026-12-24-mac-sv2-p0-witnesses/w6-account.txt), [`w6-first-run.txt`](2026-12-24-mac-sv2-p0-witnesses/w6-first-run.txt)) |

## Open

1. **Per-launch grants (rows 2 and 4) are an upstream request.** By the doc's rule, a row
   whose answer is "`sv2` cannot" becomes an upstream request and blocks S1.3 for that
   capability. `sv2` lacks per-session read paths, write paths outside the workspace, and
   loopback ports. The helper already passes per-session `SV_WRITE_0` to `SV_WRITE_15`
   parameters to `sandbox-exec -D` (`sv2/component/workspace`), so per-session parameters for
   read paths and `localhost:<port>` would follow that pattern. Until then, yolo could change
   the profile's policy at each launch, but that change reaches every session of the profile,
   and concurrent launches would race. The yolo-jail agent decides between filing the request
   and accepting that workaround.
2. **`sv2/default` reaches every host loopback port.** Its network component allows `(remote
   ip)`, so a default sandbox can already reach any broker on `127.0.0.1`. A yolo-driven
   policy would have to leave that component out to keep yolo's model, where only granted
   ports are reachable.
3. **The workspace is fixed.** A session always starts in `/Users/sandvault/<host user>/<profile>`,
   wherever `sv2` is run from, and writes only there and in its home and temp directories. A
   yolo workspace elsewhere, such as under `~/code`, is reachable only through policy rules plus
   host ACLs on every parent directory, as in row 3. Under SI-D5 that is the same ACL work
   `internal/macosuser` already does for its own account.
4. **Files the session writes belong to the sandbox account.** The host user can read them
   only through the workspace's inheritable ACEs or the file mode. The yolo-jail agent should
   check that this matches what yolo's macos-user pipeline expects.
5. **Not measured:** the `ps` part of process visibility under `sv2/default-ps`, and whether
   launches queue on the registry lock.

## Left behind

- **The `sv2` profile `default` and its account `sv2-<owner>-default`** (uid 604, home
  `/Users/sv2-<owner>-default`, workspace `/Users/sandvault/<owner>/default`). They were
  created on first use, as the owner expected, and are left in place. The profile's policy is
  back to `sv2/default` ([`cleanup.txt`](2026-12-24-mac-sv2-p0-witnesses/cleanup.txt)).
- **Removed:** the throwaway policy `yolo-p0-witness` (`sv2 policy remove`), the
  `~/.config/sandvault2/` directory it was in (it did not exist before), the `search` ACE for
  `sv2-<owner>-default` on `/Users/Shared/yolo`, the directory
  `/Users/Shared/yolo/throwaway-sv2-2026-12-24/`, and the host `http.server` listener on port
  57753.
- The raw evidence, unredacted, is on the Mac under `/Users/Shared/yolo/evidence/2026-12-24/sv2-p0/`.
