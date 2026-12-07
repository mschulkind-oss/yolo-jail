---
title: "What only a Mac can verify"
status: accepted
stage: CURRENT
next: "Read item 4's twin on its first scheduled macos-user.yml run after it lands (§0.6: a first red is as likely the test's as the product's). Then the open threads at the end of this file"
---

# What only a Mac can verify

**Status:** what only a Mac can verify; nine of the ten items now have an automated twin on the
scheduled `macos-user.yml` job. Items 1's and 2's have both passed there; item 4's, written
2026-11-12, has not run yet.


**Audience:** whoever has a Mac and five minutes — and, since 2026-09-12, a nightly CI
job that stands in for them on nine of the ten items below.

> [!IMPORTANT]
> **This file was called *What only a Mac with a password can verify*, and the title had
> to go.** Nine items run unattended on a Mac with **no** password — a host with
> passwordless `sudo`, which is what a GitHub-hosted macOS runner is. The password was
> never a property of the backend; it was a property of the maintainer's laptop. What is
> irreducible is the **Mac**, and for three items a **human at a keyboard**.

**This file is the SPEC, and it stays the spec.** An automated twin makes an item cheap
to re-check on a schedule; it does not retire the item, and it never observes everything
a human's run does. Where a twin exists, the item names it. Where only half an item is
automated, the other half stays written out in full rather than being quietly marked
done. [§0](#0-what-is-automated-what-is-not-and-what-a-red-job-means) is the whole map.

**What is covered by unprivileged tests, so you do not re-check it by hand:** the
generated home (shims, launcher dir, login rc files, mise config), a blocker actually
executing and refusing with its message and suggestion, the composed home overlay landing
at its destinations and replacing a removed pack's subtree, a missing overlay degrading to
a warning, the staging commands really running, the a+rX mode, the replace-not-merge
shape, and the J2 fresh-inode rule (re-stage, then exec) — all in
`internal/entrypoint/darwinbootstrap_darwin_test.go` and
`internal/macosuser/staging_darwin_test.go`, which run on any Mac with no privilege at all.

What remains needs either root, a kernel, or a human at a password prompt.

> [!NOTE]
> **ALL TEN ITEMS NOW HAVE A HARDWARE MEASUREMENT** — one session on the maintainer's Apple
> Silicon Mac (macOS 26.5, arm64) on **2026-09-12**, host `yolo` taken to HEAD with `just
> install` first (it was **136 commits** behind, and on this backend the host binary *is* the
> implementation, so every item would otherwise have measured September 3rd's code).
>
> **Items 3, 5, 6, 7 and 9 PASS**, item 10a's twin PASSES, and items 1, 2 and 4 pass again on
> the new code. Per-item results are under each heading. **Three defects were found, all three
> fixed the same day**, and each is recorded at the item that found it:
>
> | # | Defect | Found by |
> | :--- | :--- | :--- |
> | 1 | `macos-setup` did not reprovision a DELETED account home, and reported "✓ ready" over a machine that could not launch — so **item 5's own prescribed remedy bricked the Mac** | following item 5 by hand |
> | 2 | the launch mangled every forwarded command (`sudo --login`): newlines dropped, `$vars` expanded away, silently and with exit 0 | item 6's probe printing **nine blank lines** |
> | 3 | a stale layout link from a DELETED workspace bricked every later launch whose packs did not declare that path | the twins' first run |
>
> **THE TWIN SUITE IS GREEN ON HARDWARE**, re-run after the three fixes: `executed=6 skipped=0`,
> every twin passing, and **one** subtest red —
> `TestMacosUserDeclaredToolsArrive/lsp_servers`, which item 9's ⚠ predicted from a source
> reading and this run confirmed. Its three siblings passed. ⚠ **That subtest no longer
> exists.** Its wiring defect was closed on 2026-09-13, and on 2026-09-25 yolo stopped installing
> language servers on every backend ([`OQ-LSP1`](../../reference/mcp-configuration.md#oq-lsp1)),
> so the subtest went with the recipe table it tested and item 9 is `mise_tools` only. The remaining open threads are
> collected in [Open threads from the first hardware run](#open-threads-from-the-first-hardware-run).
>
> ⚠ **Defect 2 is why "single-line is immune" was wrong** (it was published in the Mac provisioner-measurements runbook, deleted 2026-10-16;
> the retraction now lives in [no `sudo --login` anywhere in this
> backend](../../reference/macos-user-provisioning.md#no-sudo---login-anywhere-in-this-backend)):
> single-line survives the newline half only. Any forwarded command
> containing a shell variable was silently rewritten. Item 6 could not be measured at all until
> its probe was rewritten without variables — and after the fix, the item's own spelling works.

> [!IMPORTANT]
> **Items 5-10 were NEW on 2026-09-12 and had never been run when this callout was written —
> including by their own automated twins.** *(Superseded by the note above, the same day. Kept
> because it is what made the first run readable: every warning it gives about how to read a
> first red turned out to be load-bearing, and [§0.6](#06-the-first-run-is-different-and-the-section-above-does-not-apply-to-it)
> is the section that got the triage right.)* Three things shipped that day — the per-workspace
> home layout, the non-container package FLOOR, and the confined provisioning STAGE — and every
> runtime claim about all three was unmeasured. Six integration tests were then written against
> them, and writing a test measured nothing: **no Mac had executed one**, so the first run was
> the first measurement either way. Item 3 was worth re-running with them, for the reason that
> item states — and was.
>
> **Read items 6-9 in order and stop at the first failure.** They are a dependency chain, not
> a list: no floor means no `mise` and no `npm`, which means the stage's first line fails,
> which means `mise_tools` install nothing. A failure at item 6 explains
> every later one, and reporting them as four bugs would be reporting one.

> [!NOTE]
> **ITEMS 1-4 ALL PASSED on 2026-09-10** — one session on the maintainer's Apple Silicon
> Mac (macOS 26.5, arm64), host `yolo` `0.8.0+1293.g520e848d`, the first live
> `macos-user` session on that machine. Per-item results are recorded under each
> heading below, including the two places the measurement corrected this file.
>
> **This does not retire the runbook.** Every item is still the only instrument for
> its fact, and none of them is pinned by a test — so a change to the privilege
> transition, the Seatbelt profile, the native nix chain or content staging needs
> these four run again. Treat the results as a dated measurement, not a checkbox.
>
> ⚠ **An agent cannot run any of them ON THAT MAC** — and that is a fact about that Mac,
> not about the backend. `sudo -n true` reports `a password is required` there, and every
> macos-user argv leads with `sudo --user=_yolojail`, so an agent attempting a launch hangs
> on the prompt rather than failing. On a host with **passwordless** sudo the same launch is
> unattended, which is why the automated twins exist and why their gate REFUSES to run
> anywhere `sudo -n true` fails rather than risking that hang
> ([§0](#0-what-is-automated-what-is-not-and-what-a-red-job-means)). Items 1-4 stay a human's
> to run for a different reason: nobody has written their twins.

---

## 0. What is automated, what is not, and what a red job means

### 0.1 The map

Every twin lives in `integration/` and is named `TestMacosUser…` — the prefix is enforced by
the gate itself, so the job's `-run '^TestMacosUser'` selects the whole suite by construction
rather than by a list somebody maintains.

| # | Automated twin | Still a human's, and why |
|---|---|---|
| 1 | `TestMacosUserLaunchRunsAsTheSandboxAccountInTheWorkspace` (written 2026-10-01, passed on the scheduled job 2026-10-03) | nothing of the item itself; the one sudo prompt is a human's only on a Mac whose sudo asks |
| 2 | `TestMacosUserLaunchDeniesReadOfHost0644File` (written 2026-10-13, passed on the scheduled job 2026-10-15) | nothing of the denial; the item's own two probes stay a human's smoke test, and ⚠ one of them proves nothing; see the item |
| 3 | partly: `TestMacosUserFloorReachesTheSandboxPath` makes the same re-prepend assertion for the packages the FLOOR declares | naming a package **your own config** declares, which is what the acceptance bar is about |
| 4 | `TestMacosUserStagedSkillsAndBriefingReachTheAgent` (written 2026-11-12, NOT YET RUN) | nothing of the item itself |
| 5 | `TestMacosUserHomeTierIsPerWorkspace` | nothing of the item itself |
| 6 | `TestMacosUserFloorReachesTheSandboxPath` | nothing |
| 7 | `TestMacosUserProvisioningStageRunsAndRecordsItself` | nothing that can be spelled — its ⚠ cwd sub-item is **struck**, its ⚠ timing sub-item is now a logged number |
| 8 | `TestMacosUserAFailingProvisioningStageDoesNotAbortTheLaunch`, which covers a third half the item only implied | **both halves the item names**: the exec-layer fault injection and the interactive veto |
| 9 | `TestMacosUserDeclaredToolsArrive` (three subtests, one launch) | nothing. Its fourth subtest, `lsp_servers`, was deleted on 2026-09-25 with the LSP install recipes; see the item |
| 10 | (a) `TestMacosUserLayoutRefusesAnOccupiedSidecarMirror` | (b) never, deliberately: it poisons an account home permanently |

Nine of the ten have an unattended twin, item 2's among them, which is the one that
establishes the backend is a sandbox at all. **One does not**: item 3, only partly.

### 0.2 The job that runs them

[`.github/workflows/macos-user.yml`](../../../.github/workflows/macos-user.yml) — nightly at
07:00 UTC and on manual dispatch, on `macos-latest` (Apple Silicon, floating label on purpose:
`sandbox-exec` is Apple-deprecated, and a pinned runner would hide the OS release that changes
what the profile does).

**It needs no jail image, and that is the point.** A macos-user launch returns before
`runContainer`, never calls `AutoLoadImage`, and builds its tools with native darwin nix from
this flake instead — so none of the chain that has kept `nightly-macos.yml` red since
2026-09-09 reaches it
([`../../reference/image-staging-vs-baking.md`](../../reference/image-staging-vs-baking.md#the-stock-tag-and-the-question-asked-before-the-build)).
This job can report while that one is blocked.

Three steps stand between a fresh runner and a launch: install nix, install Go, and run
`yolo macos-setup` (idempotent; creates the hidden `_yolojail` account and `/Users/Shared/yolo`).
**The suite will not create that account for you** — a test run must not silently add a system
account to somebody's Mac — so a machine without it produces a countable skip naming the
command, not a mutation.

**You can run the twins on your own Mac**, which is the cheapest way to get an item's answer
without following its steps by hand:

```console
$ sudo -v                                    # prime the ticket; the gate skips if sudo would prompt
$ YOLO_TEST_MACOS_USER=1 go test -count=1 -timeout 0 -v -run '^TestMacosUser' ./integration
```

⚠ **`sudo -v` buys five minutes by default and a launch can outlast it**, in which case a
prompt appears mid-run — harmless at a terminal, fatal to an unattended run. That is the whole
reason the gate probes `sudo -n true` first rather than discovering it inside a launch. The
per-launch deadline is 30 minutes (`YOLO_TEST_MACOS_USER_TIMEOUT`, seconds), sized as a ceiling
on waste rather than an estimate: nobody has measured what a first macos-user launch costs.

### 0.3 A suite that skips must not look like a suite that passes

Every one of these tests skips on every machine that develops this repo — the jail is Linux
and has no `sudo` at all — and `go test` reports a skip as a pass. Left alone, the reward for
writing six of them is a green CI job that asserts nothing.

So the run **declares itself**: `YOLO_TEST_MACOS_USER=1` says "I was scheduled to exercise this
backend", and a declared run that executed **zero** of these tests exits non-zero, printing
every skip and its reason. Unset — a developer's `just test`, the Linux CI job — the same tests
skip quietly, which is correct there. The mechanism and its own tests are in
`integration/macosusergate_test.go`; the declaration lives in the workflow, because only the
step that scheduled the work knows what it was scheduled to do.

**Measured on Linux, 2026-09-12** — every row is the real `TestMain`, not a table of a pure
function:

| What was run | Result |
|---|---|
| the job's exact command, on a host that cannot run one | **exit 1**, `executed=0 skipped=6`, each reason printed |
| the same, declaration unset | exit 0 |
| declared, with a typo in the job's own selector (`^TestMacOSUser`) | **exit 1**, *"No test even reached the gate"* |
| declared, one gated test executing | exit 0, `executed=1 skipped=1` |
| declared, the only gated test clearing the gate and then skipping for its own reason | **exit 1** — a late skip is a skip |
| the guard's call site deleted from `TestMain` | exit 0 — **and `just test-fast` goes red naming it** (that pin costs 0.6s) |

The last two rows are the ones worth knowing. A test that clears the gate and then skips for a
reason of its own has not exercised the backend, and is not counted as if it had. And the guard
is deletable, like anything else — so the deletion is caught on Linux, by the ordinary
landing gate (`just check-ci`), without waiting for a Mac.

### 0.4 Reading a red job

Three shapes, and they want different readers:

1. **`executed=0 skipped=N`, with reasons.** The RUNNER is wrong, not the backend — no
   `_yolojail` account, sudo would prompt, not a Mac. Each reason names its fix. Nothing was
   measured; do not read it as a failure of anything under test.
2. **A test FAILED.** A real finding. Items 6-9 are a dependency chain — the callout at the top
   of this file says why — so start at the lowest-numbered failure and read the rest as its
   consequences. The job deliberately does not stop at the first failure: `go test` orders by
   source position, not by that chain, so failing fast would stop at an arbitrary one and hide
   the items that do not depend on it.
3. ~~**Only the `lsp_servers` subtest failed.**~~ This was the known 2026-09-12 state and not a
   Mac problem. The subtest was deleted on 2026-09-25, when yolo stopped installing language
   servers, so a run can no longer take this shape.

### 0.5 What would close items 1-4

Not a gap to be lamented; a piece of work nobody has done. All four are automatable on the same
passwordless host the other six need, and items 1, 2 and 4 could share one launch's probes:

- **1** — `whoami` is `_yolojail` and `pwd` is the workspace. Two assertions on one probe.
  **Written and passed**; see item 1.
- **2** — a file the host user creates for the purpose, mode 0644, plus the keychain path. Not
  the `~/.ssh` line, and the item says why. **Written and passed**; see item 2.
- **3** — a workspace whose `packages:` declares one non-floor package, and one extra darwin
  derivation to build. The only one of the four with a cost beyond the launch.
- **4** — a launch with a pack selected, then `~/.claude/skills` and the briefing's first line.
  ⚠ **It must not assert a skill COUNT.** Item 4's two runs recorded fourteen and thirteen, and
  both were right: `developing-yolo-jail` was the source-tree-only skill, and the second run used
  a workspace that is not this repo. **Written 2026-11-12**; see item 4. The source-tree special
  case was removed since (commit `66ad2a48d`), so there is no workspace-keyed skill left to
  assert, and the twin asserts the named subset alone.

### 0.6 The FIRST run is different, and the section above does not apply to it

> [!IMPORTANT]
> **Nothing in items 5-10 has ever executed.** They were written on Linux, in a jail that cannot
> run this backend. [§0.4](#04-reading-a-red-job)
> shape 2 says a failing test is "a real finding" — **that is true from the second run onward.**
> On the first, a red is at least as likely to be a defect in the TEST as in the product.
>
> ⚠ **A CI job DOES exercise this backend now**, and that is a narrower fact than it sounds:
> [`macos-user.yml`](../../../.github/workflows/macos-user.yml) has run nightly since
> 2026-09-13 and green since 2026-09-14, but it runs the GATED SUITE — the automated half.
> The items below are the manual half precisely because no job covers them, so the prior
> above is unchanged for every one of them.

Read the first run with that prior, or you will spend it "fixing" working code.

**The darwin classes to suspect first**, in order of how often this repo has actually been bitten:

| Class | Why it passes on Linux | The tell |
| :--- | :--- | :--- |
| **`/var/folders` symlink** | `t.TempDir()` returns `/var/folders/…`, which **is a symlink** to `/private/var/folders/…`. Any assertion comparing a fixture path against code that resolves symlinks (`filepath.EvalSymlinks`, and everything built on it) passes on Linux and fails here. | A path mismatch where the two sides differ only by a `/private` prefix. **Cost three tests across two packages on 2026-09-09**; `AGENTS.md` reproduces it on Linux in one line. |
| **Wording** | Every assertion on a message was written against the string in the tree, not against a run. A reworded remedy or a different error verb fails the test while the behavior is correct. | The test names a substring the output plainly does not contain, and the output looks *right*. |
| **Path shape** | The account home, the workspace sidecar and the store are three different trees here, and a test can assert the wrong one without Linux ever noticing. | An assertion about `/Users/_yolojail/...` failing where the real thing sits under `<ws>/.yolo/home`, or vice versa. |
| **Timing** | Nothing about the 30-minute per-launch ceiling was measured. A `mise install` or a darwin derivation may simply need longer. | A deadline, not an assertion, is what failed. |

**Telling a test bug from a product bug.** The question is not "is the assertion false" — it is
**"would a human running this item by hand call the observed behavior wrong?"** Every item below
states its manual procedure and its pass condition; run the item by hand once, and let the hand
result decide which side is broken. When the hand run agrees with the code, fix the test. When it
agrees with the test, you have found the thing this suite exists to find.

⚠ **Fix a wrong test by correcting the assertion, never by deleting it or loosening it to
tautology.** A test relaxed until it passes is worse than the manual item it replaced, because the
item at least told you it had never been run. If an assertion turns out to rest on something that
cannot be checked here, say so in the test and leave the item manual.

⚠ **Do not "fix" a product behavior to match a test written by someone who never ran it.** Items
6-9 are a dependency chain and items 5 and 10 assert layout rules that
[`macos-user-home-tiers.md`](../../reference/macos-user-home-tiers.md) rules deliberately — a
change there needs the reference consulted, not just a green job.

**What a clean first run would prove**, so the bar is explicit: `executed=N` with `N` matching the
number of `TestMacosUser…` tests, no failures, and the per-item observations in items 5-10 matching
what each says it expects. That would be the first time any runtime claim in either macos-user
design has been measured at all.

---

## 1. The privilege transition

```console
$ YOLO_RUNTIME=macos-user yolo -- bash -lc 'whoami; pwd'
```

**Expect:** `_yolojail`, and the workspace path. One sudo prompt.

This is the whole irreducible remainder: `sudo` running at all, the `-u _yolojail`
switch landing, and the staged binary self-exec'ing as that user. Everything before
and after it is covered by the harnesses above.

**PASSED 2026-09-10, and again on 2026-09-12** (five more launches that session, each of which
had to clear this to reach anything else). It printed `_yolojail` and the workspace path after one
password prompt — `sudo` ran, the `-u` switch landed, and the staged binary
self-exec'd as that user (`internal/macosuser/runplan.go` builds both argvs).

> [!NOTE]
> **The automated twin was written on 2026-10-01**:
> `TestMacosUserLaunchRunsAsTheSandboxAccountInTheWorkspace`
> (`integration/macosuseridentity_test.go`), on the same passwordless host the other twins
> require ([§0.5](#05-what-would-close-items-1-4)). It asserts the item's two facts on one probe,
> plus `id -un`, the uid the host resolves for `_yolojail`, and `$HOME`.
> `TestMacosUserIdentityProbeParsesAnUnsandboxedRun` runs the same probe unsandboxed under
> `-short`. **Passed** on the scheduled job's 2026-10-03 run (GitHub Actions run 37121866798).

## 2. Seatbelt is actually applied

```console
$ YOLO_RUNTIME=macos-user yolo -- bash -lc 'ls /Users/$(logname)/.ssh; ls /Library/Keychains'
```

**Expect:** both refused — but **not with the same message**, and this line claimed
they were until it was first run on 2026-09-10. Measured:

```
ls: /Users/<host user>/.ssh: Permission denied
ls: /Library/Keychains: Operation not permitted
```

The home path denies with `EACCES` and the keychain path with `EPERM`. Either message
is a pass; what fails is `No such file or directory` (see the warning below) or a
listing. Do not read the mismatch as a half-failure — the original wording invited
exactly that.

> [!WARNING]
> **Not `~/.ssh`.** Inside the jail `~` is the SANDBOX's home, which has no `.ssh`,
> so that spelling returns "No such file or directory" — which proves nothing and
> looks like a pass. The check has to name the HOST user's path explicitly, because
> the thing being tested is that the sandbox cannot read a home that is not its own.
> This runbook said `~/.ssh` on its first outing and got exactly that non-answer.

The profile is generated as a pure string and pinned by unit tests; what no test can
check is that the kernel loaded it. A jail that looks right and confines nothing is
the failure this catches, and it is silent otherwise.

**PASSED 2026-09-10**, same session as item 1 — both paths refused, so the kernel
does load the profile. That is the fact no unit test in this repo can reach.

**RE-RUN 2026-09-12 — PASS, on the probe that proves something.** `/Library/Keychains` returned
`Operation not permitted` (`EPERM`), the errno nothing in the filesystem would produce there.
The `~/.ssh` line was deliberately not run, per the ⚠ below.

> [!WARNING]
> **Only the SECOND probe proves anything, and the two errnos above are the evidence.** A
> Seatbelt denial surfaces as `EPERM` — *Operation not permitted* — which is what
> `/Library/Keychains` returned, and nothing in the filesystem would have produced that errno
> there. `~/.ssh` returned `EACCES`, *Permission denied*: the POSIX layer refusing before the
> profile was ever consulted, which is what a foreign uid gets at a 0700 directory (ssh-keygen
> creates `~/.ssh` that way) **on a machine with no sandbox at all**. So the first line is a
> refusal the backend would have earned by doing nothing.
>
> Keep both lines — the first is a cheap smoke test — but if only one can be believed it is the
> keychain one. **An automated twin should not use either**: it should have the host user create
> a mode-0644 file for the purpose, so that "readable without a sandbox" is certain by
> construction rather than by a claim about somebody's home directory.

> [!NOTE]
> **The automated twin was written on 2026-10-13**: `TestMacosUserLaunchDeniesReadOfHost0644File`
> (`integration/macosuserread0644_test.go`) launches the real sandbox against a host-created
> **mode-0644 harmless marker** under `/Users/Shared`, outside the workspace and the home. The
> same sandbox account first reads it without Seatbelt, which excludes the POSIX layer as the
> cause of the refusal. **0644 is the marker's mode, not the profile's**: the production
> root-owned Seatbelt profile remains 0444. `TestMacosUserRead0644ProbeReadsUnsandboxedFixture`
> checks the fixture's permissions, path quoting and probe parser on Linux, with a failed-read
> control; that is not Seatbelt verification. **Passed** on the scheduled job's 2026-10-15 run
> (GitHub Actions run 38733308150), the first native execution.

## 3. The acceptance bar — `packages:` reaches the agent

**Name a package your own config actually declares.** Check first:

```console
$ yolo config-dump 2>/dev/null | grep -A5 '"packages"'
```

then ask for one of those:

```console
$ YOLO_RUNTIME=macos-user yolo -- bash -lc 'which just'   # or any declared package
```

**Expect:** a `/nix/store/…` path.

> [!WARNING]
> **A tool macOS already ships proves nothing here.** `which jq` returning
> `/usr/bin/jq` is not a failure of the acceptance bar — it means `jq` was never in
> `packages:` and the system copy answered. This runbook suggested `jq` on its first
> outing and got that non-answer. Use a package the config declares, or the check
> cannot distinguish "nix delivered it" from "macOS already had it".

<a id="OQ-1"></a>**[OQ-1](#OQ-1), the `path_helper` question.** A login shell (`bash -l`, `zsh -l`, and the
default `zsh` REPL) runs macOS `path_helper`, which puts the system paths (`/usr/local/bin`,
`/opt/homebrew/bin`) ahead of the sandbox PATH. The darwin bootstrap writes `.zprofile`, `.zshrc`
and `.bash_profile` so that the sandbox PATH is prepended again after it. The question asked whether that
re-prepend wins on real hardware, and this item is its check. It was filed in the Go-port Mac
runbook (deleted 2026-10-16) and answered yes on 2026-07-21, 2026-09-10 and 2026-09-12.

This is the backend's founding requirement — it honors `packages:` via native nix or
it does not ship. It exercises the whole native chain in one command: the build, the
GC root, the PATH prefix, and the login-rc re-prepend surviving macOS `path_helper`
(the [OQ-1](#OQ-1) question). A Homebrew path here means the re-prepend lost.

**PASSED 2026-09-10**, same session as items 1 and 2, and it answers
[`OQ-1`](#OQ-1):
the re-prepend HOLDS. Both declared packages resolved into the store profile —

```
/nix/store/…-yolo-noncontainer-packages/bin/just
/nix/store/…-yolo-noncontainer-packages/bin/fzf
```

— and the pair was chosen because **each had a competing host copy to beat**: `fzf`
at `/opt/homebrew/bin/fzf` and `just` at
`~/.local/share/mise/installs/just/1.58.0/just`. Either one answering would have
meant the re-prepend lost to `path_helper` or to mise. Neither did. **Pick the
package the same way when re-running this** — a declared package with no host rival
cannot distinguish a working re-prepend from a lucky PATH.

**RE-RUN 2026-09-12 — PASS, and this was the re-run the ⚠ in item 5 asked for.** `fzf` resolved
to `/nix/store/…-yolo-noncontainer-profile/bin/fzf` (Homebrew's copy still present and still
beaten), so the re-prepend holds now that its value arrives as `$YOLO_DARWIN_LOGIN_PATH` rather
than baked. **Then measured a second time**, deliberately, as the regression check on the
`--login` removal (defect 2): same answer, which is what proved
[`OQ-1`](#OQ-1)
never depended on that flag. Note the profile's name has changed since the 2026-09-10 record —
`yolo-noncontainer-profile`, was `yolo-noncontainer-packages`.

> [!NOTE]
> **Half of this is now asserted every night, for a different package set.**
> `integration/TestMacosUserFloorReachesTheSandboxPath` (item 6) requires each of nine FLOOR
> binaries to resolve into `/nix/store`, and two of them — `git` and `curl` — have a
> `/usr/bin` rival, which is the same "beat `path_helper`" claim this item makes. What it does
> **not** cover is the acceptance bar itself: a package **your config declares**, arriving
> through `packages:` rather than through the floor. Re-run this item by hand whenever the
> login-rc re-prepend changes shape — it did on 2026-09-12, when its value started arriving
> as `$YOLO_DARWIN_LOGIN_PATH` rather than baked.

## 4. Content actually reached the agent

```console
$ YOLO_RUNTIME=macos-user yolo -- bash -lc 'ls ~/.claude/skills; head -3 ~/.claude/CLAUDE.md'
```

**Expect:** the built-in skills, and briefing prose.

The install is covered by test; what is not is that the launch composes and stages
it *for real*, through sudo, into the actual sandbox home.

**PASSED 2026-09-10**, same session. All fourteen built-in skills landed —
`brainstorming`, `configuring-the-jail`, `design-doc`, `developing-yolo-jail`,
`diagnosing-the-jail`, `headful-browser`, `implementation-plan`, `new-project`,
`open-source-project`, `research`, `roadmap`, `system-doc`, `user-stories`,
`vantage-docs` — and `~/.claude/CLAUDE.md` opened with the native-backend briefing
(*"You are confined by a Seatbelt sandbox on the human's REAL machine, not by a…"*).
Worth noting `developing-yolo-jail` is among them: it is the source-tree-only skill,
so its presence also confirms the source-tree probe fired correctly for this
workspace rather than the list being staged blind.

**RE-RUN 2026-09-12 — PASS, with THIRTEEN skills rather than fourteen, and the difference is the
probe working.** The absent one is `developing-yolo-jail`, and the workspace was
`/Users/Shared/yolo/mac-hand` — not the source tree. Read together with the 2026-09-10 result
above, the pair is a better check than either alone: the same list, one entry, decided by
whether the workspace is this repo. `~/.claude/CLAUDE.md` again opened with the native-backend
briefing.

> [!NOTE]
> **The automated twin was written on 2026-11-12**:
> `TestMacosUserStagedSkillsAndBriefingReachTheAgent`
> (`integration/macosuserstagedcontent_test.go`). It selects the claude pack through `packHome`,
> launches, and reads through `~/.claude`: every skill directory holding a `SKILL.md`, and the
> briefing's first line. It asserts that both built-in skills, `configuring-the-jail` and
> `diagnosing-the-jail`, arrived, never a count, and that the briefing opens with
> `# YOLO Environment — setup `. Two things changed since the hand runs above: the built-ins
> are now those two on-demand skills rather than fourteen, and the source-tree-only skill is gone
> (commit `66ad2a48d`), so the workspace no longer decides the list.
> `TestMacosUserStagedContentProbeReadsAFixture` runs the same probe unsandboxed under `-short`
> and checks that each named skill is a real embedded one. **NOT YET RUN on a Mac.**

## 5. The per-workspace home layout — NEW 2026-09-12, NEVER RUN

```console
$ YOLO_RUNTIME=macos-user yolo -- bash -lc 'ls -ld ~/.claude ~/.config ~/.local; ls -l ~/.claude/.credentials.json; cat ~/.claude/.credentials.json | head -c 20'
```

**Expect:** the first three are **symlinks** into `<workspace>/.yolo/home`, the credential is a
**relative** symlink (`../.claude-shared-credentials/.credentials.json`) that nonetheless
**reads**, and a second workspace shows its own `~/.claude/projects` rather than this one's.

Everything about the layout is pinned on Linux against a real filesystem
([`../../reference/macos-user-home-tiers.md`](../../reference/macos-user-home-tiers.md#what-is-measured-and-by-what)),
including the credential resolving through it. What no test here can reach is whether the
**sandbox uid can create `<workspace>/.yolo/home`** through the shared-group ACL. If it cannot,
the boot fails with the layout step named and the existing ACL hint attached —
`yolo macos-fix-permissions <workspace>` — which is the diagnosis to follow rather than a bug
to file.

**MEASURED 2026-09-12 — PASS, completely, and this is the layout's first hardware run.** Read
from the host (the host user is in the `_yolojail` group, so the account home is readable
without a launch):

- all **six** account-home paths are symlinks into `<ws>/.yolo/home` — `.claude`, `.config`,
  `.local`, `.npm-global`, `go`, `.yolo/bin`;
- `.claude-shared-credentials` is a **real directory** in the account home, and the sidecar
  **mirror** points back at it;
- the credential is still spelled **relatively** — `../.claude-shared-credentials/.credentials.json`;
- `~/.yolo/mise` is a real directory in the account home while its sibling `~/.yolo/bin` is a
  symlink, which is item 9's tier check with the contrast that makes it mean something.

⚠ **Not claimed: "the credential reads."** The chain is verifiably correct but its target was
absent, because the reset below destroys the sandbox account's Claude login. The twin proves
resolution with a **probe file**, which is the right instrument and the reason it uses one.

> [!WARNING]
> **An account that predates this refuses to launch, by design.** There is no migration
> ([`OQ-HT2`](../../reference/macos-user-home-tiers.md#oq-ht2)): a real directory where a
> layout symlink belongs is never removed, renamed or copied, so the launch names every
> offender and the reset. If that is what you get, it is the ruling working:
>
> ```console
> $ sudo rm -rf /Users/_yolojail && yolo macos-setup
> ```
>
> You lose that account's agent history, which was ruled affordable because the only session
> this backend ever had was the 2026-09-11 hardware run.
>
> ⚠ **THIS REMEDY BRICKED THE MACHINE UNTIL 2026-09-12, and following it is how the defect was
> found.** `rm -rf` takes the HOME and leaves the ACCOUNT, and every home step
> (`createhomedir`, `chown -R`, `chmod 750`) lived in `macos-setup`'s account-CREATION branch.
> So setup did nothing, printed **"✓ macos-user backend ready … preconditions pass"**, and the
> next launch built the entire native closure before failing **twenty config generators at
> once** with `mkdir /Users/_yolojail: permission denied` — `/Users` is root-owned 0755, so the
> sandbox uid cannot create its own home. The diagnosis then blamed the WORKSPACE ACL and
> prescribed `yolo macos-fix-permissions <workspace>`, which cannot reach `/Users/_yolojail`:
> the same defect shape [item 10](#10-the-two-layout-defects-a-mutation-pass-found--new-2026-09-12-never-run) had just
> been fixed for, one path over.
>
> **Fixed both halves the same day**: setup reprovisions a missing home under an existing
> account (and a failed repair aborts instead of reporting ready), and a launch refuses on one
> stat, before the build, naming `yolo macos-setup`. The command above is now safe to follow.
> ⚠ **The twins could not have found this** — every one of them runs
> `macos-fix-permissions` on a workspace under an account whose home a previous test created.

⚠ **Two more unmeasured facts ride along with this item.** `MISE_DATA_DIR` is now named
(`~/.yolo/mise`) rather than defaulted, so nothing lands in the per-workspace `~/.local`; and
the login rc files re-prepend `$YOLO_DARWIN_LOGIN_PATH` instead of a baked PATH, so **item 3's
`packages:` check is worth re-running** — it is the one that proves the re-prepend still beats
`path_helper`, and its value now arrives by variable. **Neither rides along with the automated
twin either**: the first is item 9's tier check, the second is item 3's, and the twin below
deliberately does not duplicate them.

> [!NOTE]
> **Automated twin: `integration/TestMacosUserHomeTierIsPerWorkspace`.** It runs TWO launches in
> two workspaces and asserts more than the command above can: six account-home paths are
> symlinks into *this* workspace's sidecar, `~/.claude-shared-credentials` is a real directory
> in the account home with the mirror pointing back at it, the credential link is still spelled
> RELATIVELY and still resolves, and the second workspace repoints the account home without the
> first's state being visible — **and without it having been erased**, which "B cannot see A" on
> its own would not distinguish.
>
> It proves the credential chain with a **probe file**, never through `.credentials.json`: on a
> real Mac that file is a live Claude login, and a test that wrote through it would destroy what
> it measured. Running it by hand is the same command as any other twin
> ([§0.2](#02-the-job-that-runs-them)).
>
> ⚠ **Running the item BY HAND needs a pack selected.** `.claude` and
> `.claude-shared-credentials` are pack declarations, so a user config that selects no packs
> produces no `~/.claude` at all — an empty result that looks like a failure and is not. The
> twin writes `packs: ["claude"]` into an isolated user config for exactly this reason.

---

## 6. The floor is on the sandbox's PATH — NEW 2026-09-12, NEVER RUN

**This is the root of the chain. If it fails, items 7-9 cannot pass and need no separate
report.**

```console
$ YOLO_RUNTIME=macos-user yolo -- bash -lc 'for b in mise node npm git rg fd jq gh curl; do printf "%-6s %s\n" "$b" "$(command -v $b || echo MISSING)"; done; which --version 2>&1 | head -1'
```

**Expect:** every name resolves, and each of the first nine resolves into a `/nix/store/…`
profile rather than `/usr/bin`. `which --version` must print **nothing useful** — macOS's own
`/usr/bin/which` has no `--version` — because GNU `which` was removed from the floor on
2026-09-12 and its presence would mean the policy exclusion did not take effect.

**Settles:** that [`OQ-P1`](../../reference/macos-user-provisioning.md#why-it-is-this-way)'s floor
actually reaches the sandbox — the single largest unmeasured claim of the whole pair — and
that [`OQ-P2`](../../reference/macos-user-provisioning.md#why-it-is-this-way)'s no-GNU-userland
ruling is true of the shipped article and not just of the exclusion list.

**MEASURED 2026-09-12 — PASS, and this settles the pair's largest unmeasured claim.** All nine
floor binaries resolved into `/nix/store/…-yolo-noncontainer-profile/bin/` —
`mise node npm git rg fd jq gh curl` — including **`git` and `curl`, which have `/usr/bin`
rivals**, so the re-prepend beats `path_helper` for the floor and not just for `packages:`. And
the policy half in full: all nine `FloorExcludedPolicy` names — `stat grep sed awk find tar
diff patch which` — resolved to **`/usr/bin`**, never the store, so
[`OQ-P2`](../../reference/macos-user-provisioning.md#why-it-is-this-way)'s no-GNU-userland ruling is
true of the shipped article. `which --version` printed `which: illegal option -- -`, which is
Apple's own binary answering.

> [!WARNING]
> ⚠ **THIS ITEM COULD NOT BE MEASURED AT ALL ON ITS FIRST ATTEMPT, and finding out why is what
> exposed defect 2.** The command above is single-line, which the Mac provisioner-measurements
> runbook (deleted 2026-10-16)
> said was immune to the forwarding defect. It is not: sudo(8) leaves **dollar signs** unescaped as well,
> so an intermediate login shell expanded `$b` and `$(command -v $b)` against an empty
> environment and the probe printed **nine blank lines** — with exit 0, the failure mode this
> whole runbook exists to catch. The item was measured with a variable-free probe
> (`command -v mise || echo MISSING-mise; …`), and then the launch was fixed
> ([no `sudo --login`](../../reference/macos-user-provisioning.md#no-sudo---login-anywhere-in-this-backend)),
> so **the spelling above works as written on any binary from 2026-09-12 on**. On an older one,
> use no newlines and no variables.

**If `mise` or `npm` is MISSING**, stop: nothing below can pass, and this is the bug to file,
with the output of `yolo --dry-run` (which names the profile path the launch built).

**How big the floor is, if you need the number:** `len(darwinpkg.FloorNames())` — the image core
minus what darwin cannot build minus the GNU userland. Read it there rather than from a doc; the
count has already drifted once in this corpus, on the commit that removed `which`.

> [!NOTE]
> **Automated twin: `integration/TestMacosUserFloorReachesTheSandboxPath`.** It launches a real
> sandbox and makes both of this item's assertions, and the policy half MORE COMPLETELY than the
> command above: one probe per entry of `darwinpkg.FloorExcludedPolicy` — `stat`, `find`, `sed`,
> `grep`, `awk`, `patch`, `diff`, `tar`, `which` — where absent and "the system's copy answered"
> both pass and only a `/nix/store/…` path fails. That is the whole of
> [`OQ-P2`](../../reference/macos-user-provisioning.md#why-it-is-this-way) rather than its most famous
> entry. The package→binary table is checked against the exclusion list in both directions by a
> Linux test, so a package added to that list without a probe fails `just test-fast` before any
> Mac is involved.
>
> **The `which --version` line above stays the human spelling**; the twin asserts the RESOLVED
> PATH instead, because what `/usr/bin/which` prints for an unknown flag is Apple's business and
> not a claim this repo can pin. Two other spellings that do not survive automation, for anyone
> extending the probe: `ls` reports the generated bashrc's ALIAS rather than a path (the twin
> uses `stat` as the coreutils stand-in), and `$(logname)` — item 2's spelling — fails with no
> controlling terminal.
>
> Running it does not retire this entry: the runbook is still the spec, and a human re-running it
> is still the instrument for everything the gate cannot reach.

---

## 7. The provisioning stage runs, and is confined — NEW 2026-09-12, NEVER RUN

Use a workspace whose config declares one cheap tool, e.g. `{"mise_tools": {"jq": "latest"}}`.

```console
$ YOLO_RUNTIME=macos-user yolo -- true
$ cat <workspace>/.yolo/startup.log
```

**Expect:** the launch prints the provisioning banner and pauses before the agent; the log
exists, is **truncated to this launch** (its first line is `=== yolo provisioning <date> ===`),
and records `mise install` running. No `PROVISIONING FAILED` line.

**MEASURED 2026-09-12 — PASS.** `<ws>/.yolo/startup.log` was exactly three lines:
`=== yolo provisioning 2026-09-12T14:02:20-0400 ===`, then `  ↳ mise install`, then
`  ↳ bootstrap`. No `PROVISIONING FAILED`. The banner's timestamp parses and falls inside the
launch's own window, which is the item-4 check below — the one a mangled script cannot pass
while still exiting 0. So `sandbox-exec` accepted the stage, the confined stage reached the
network (it installed two declared tools from scratch), and it wrote the sidecar.

**Settles:** four of [what a Mac has to settle](../../reference/macos-user-provisioning.md#what-is-measured-and-what-is-not)
at once — that `sandbox-exec` accepts the stage process, that the confined
stage reaches the network, that it can write into the sidecar symlinks, and that
`sudo --user=… env -i … sandbox-exec …` forwards the script **verbatim** rather than mangling
it the way `sudo --login` does. Item 4 is the one to watch: a mangled script does not error,
it provisions nothing and exits 0, so the evidence is the LOG's content, never the exit code.

⚠ **Also time it** ([the one claim still unmeasured](../../reference/macos-user-provisioning.md#the-one-unmeasured-claim--what-a-first-stage-costs)): `time` the first launch of a workspace that declares `mise_tools`. Every `mise install` runs in
series before the agent starts, and nobody knows what that costs. (This said "an LSP-configured
workspace" and counted one `npm install -g` per server until 2026-09-25, when the LSP install
recipes were deleted.) **The twin now carries this**, as two logged numbers — before the stage, and the stage
plus the agent — split at the banner, which is the stage's own first instruction. The first
green nightly is the measurement.

~~⚠ **And note the working directory** (item 9). Run `yolo` once from outside the workspace
tree.~~ **STRUCK 2026-09-12: that launch cannot be spelled.** The workspace *is* the working
directory — `internal/cli/run/runcmd.go` sets it from `os.Getwd()` with no walk-up, no flag, and
no host-side environment override (`YOLO_WORKSPACE` is a jail-side input, read by the config
loader inside the jail). Standing outside the tree does not launch this workspace from
elsewhere; it launches a **different** workspace. The stage then inherits that cwd — `runReal`
sets no `cmd.Dir`, and neither `sudo` without `--login` nor `env -i` changes directory — so it
always runs in the workspace it is provisioning, and a workspace-local `mise.toml` is read.
The reference records the same derivation, so the cwd question is [resolved rather than
owed](../../reference/macos-user-provisioning.md#what-is-measured-and-what-is-not).

> [!NOTE]
> **Automated twin: `integration/TestMacosUserProvisioningStageRunsAndRecordsItself`.** One
> launch settles four of [what a Mac has to
> settle](../../reference/macos-user-provisioning.md#what-is-measured-and-what-is-not) together: the log exists where `provision.StartupLog` says it
> should (so `sandbox-exec` accepted the process and the confined stage could write the
> sidecar), `↳ mise install` succeeded (so it reached the network), no `PROVISIONING FAILED`,
> and the banner's timestamp **parses and falls inside this launch's own window** — which is the
> item-4 check, because a `--login`-mangled script provisions nothing and exits 0. A sentinel
> seeded before the launch pins that no byte of a previous launch survived the truncation.
>
> ⚠ **"Is confined" is only half covered, and the twin covers the runtime half.** That the argv
> carries `/usr/bin/sandbox-exec` and does NOT carry `sudo --login` is pinned by
> `internal/macosuser/provision_test.go` and refused by `PlanInvariants`, so the twin
> deliberately does not re-assert it — and would **not** catch someone deleting `sandbox-exec`
> from the argv. Two tests, two halves; neither is redundant.

---

## 8. A stage that cannot START does not kill the launch — NEW 2026-09-12, NEVER RUN

```console
$ sudo chmod 000 /usr/bin/sandbox-exec     # or point the profile path at a missing file
$ YOLO_RUNTIME=macos-user yolo -- true ; echo "rc=$?"
$ sudo chmod 755 /usr/bin/sandbox-exec     # PUT IT BACK
```

**Expect:** the launch prints *"The provisioning stage could not be started … Launching
anyway"* and **the agent still runs**. It must NOT print *"Provisioning was aborted"*, and
`rc` must not be 1 on account of the stage.

**Settles:** the rule that [a failing stage does not abort the
launch](../../reference/macos-user-provisioning.md#a-failing-stage-does-not-abort-the-launch),
which the code inverted until 2026-09-12 for exactly this class.
The complementary half is the veto: make a declared tool fail to install (a `mise_tools`
version that does not exist), answer **n** at the prompt, and confirm the launch DOES stop.

⚠ **Pick a reversible way to break it.** The `chmod` above is one; restore it in the same
session. Nothing in yolo needs modifying to run this check.

> [!NOTE]
> **A twin exists for a THIRD case this item only implied, and BOTH halves named above stay
> manual.** `integration/TestMacosUserAFailingProvisioningStageDoesNotAbortTheLaunch` gives the
> launch a `mise_tools` version that cannot resolve and, non-interactively, requires the stage
> to fail, say so on the console and in the log, and **let the agent run anyway**. That is
> [that rule](../../reference/macos-user-provisioning.md#a-failing-stage-does-not-abort-the-launch) end-to-end, under a
> real Seatbelt profile, which nothing had ever run. It asserts the EVIDENCE before the verdict —
> the marker in the log and the red console line first — because a stage that silently succeeded
> would otherwise satisfy "the launch survived" while testing nothing.
>
> **Neither half above can be automated as written:**
>
> - **The exec-layer injection.** `chmod 000 /usr/bin/sandbox-exec` is a global, SIP-adjacent
>   mutation with a window in which the machine is broken for every process — no test should
>   make it. No process-local substitute exists either: the stage argv names
>   `/usr/bin/sandbox-exec` absolutely, so a PATH shim cannot reach it, and the profile is
>   installed root-owned by the same launch that consumes it. Closing this needs a SEAM in
>   `internal/macosuser`, not a cleverer test.
> - **The veto.** `provision.Script` gates its prompt on `[ -t 0 ]`, and no test in this suite
>   gives a child a terminal (`cmd.Stdin` is nil, so `/dev/null`) — deliberately, and shared by
>   the whole suite. The twin does assert that **no unanswerable prompt is emitted** without a
>   tty, which is the failure the gating exists to prevent.

---

## 9. `mise_tools` actually arrive — NEW 2026-09-12, NEVER RUN

> [!NOTE]
> **Retitled 2026-09-25: this item was *`mise_tools` and `lsp_servers` actually arrive*.** yolo
> no longer installs a language server on any backend: `lsp_servers` renders agent config and
> nothing else ([`OQ-LSP1`](../../reference/mcp-configuration.md#oq-lsp1)), so there is no
> `lsp_servers` install left to verify here. The `lsp_servers` paragraphs below are kept as the
> record of what the 2026-09-12 run found and the 2026-09-13 wiring did; the wiring
> (`YOLO_LSP_NPM_INSTALL`, `YOLO_LSP_GO_INSTALL`, `macosuser.PlanInvariants`' check) is deleted.

```console
$ YOLO_RUNTIME=macos-user yolo -- bash -lc 'mise ls --installed; ls ~/.yolo/mise/installs'
```

**Expect:** the declared tools are installed, and the mise store is under **`~/.yolo/mise`**, in
the ACCOUNT home.

**MEASURED 2026-09-12 — the `mise_tools` half PASSES, which is the half the verdict turns on.**
Both declared tools installed from scratch (`neovim` nightly and `pipx:swarf` latest) under
`/Users/_yolojail/.yolo/mise/installs`, and the ⚠ tier check holds: that store is a **real
directory in the account home**, not a symlink into any workspace, while its sibling
`~/.yolo/bin` is a symlink. [The retirement](../../reference/macos-user-provisioning.md#the-two-retired-warnings-and-the-rule-that-retired-them) of the `mise_tools` warning was made on code
that had never run; it is now measured and correct.

⚠ **The `lsp_servers` half is NOT evidence either way from this run.** `~/.npm-global/bin` did
not exist, but the measuring host declares `lsp_servers: {}` — so nothing was asked for, and
this run cannot distinguish the predicted wiring defect from an empty declaration. The twin
declares its own, and is the instrument.

**Settles:** the two launch warnings retired on 2026-09-12 — which were removed on the
strength of code that had never run. The `mise_tools` retirement is measured and correct. The
`lsp_servers` one was premature, and the gap it described was **wired shut on 2026-09-13**
rather than papered over with the warning again
([`OQ-P5`](../../reference/macos-user-provisioning.md#why-it-is-this-way)), so an absence here is now
a bug worth reporting rather than a documented limitation.

⚠ **Check the TIER while you are here**, because it is the one thing a later launch cannot
undo: `~/.yolo/mise` must be a real directory in `/Users/_yolojail`, **not** a symlink into any
workspace. A per-workspace mise store is the inverse of every other backend, and a second
workspace's launch is what would reveal it.

> [!NOTE]
> **Automated twin: `integration/TestMacosUserDeclaredToolsArrive`** — three subtests over ONE
> launch (`mise_tools`, `mise_store_is_machine_tier`, `npm_prefix_is_workspace_tier`), since a
> macos-user launch builds a native closure and then installs from the network, so three
> questions in three launches would cost three of those. Nothing of this item is left
> manual, the ⚠ tier check included: it asserts `~/.yolo/mise` is a real directory in the account
> home **after** asserting its sibling `~/.yolo/bin` is a symlink, because without that contrast
> "not a symlink" also passes on a launch where the layout never ran at all. Every failure
> attaches `<workspace>/.yolo/startup.log`, which on a CI run is all its reader gets.

> [!IMPORTANT]
> **The `lsp_servers` half WAS expected to fail, was measured red on 2026-09-12, and the wiring
> defect behind it was closed on 2026-09-13.** The generated bootstrap script installs from
> `$YOLO_LSP_NPM_INSTALL` / `$YOLO_LSP_GO_INSTALL`, and the only producer of either in the tree
> was the container's podman `-e` lines. macos-user set `YOLO_LSP_SERVERS` — the table that
> renders agent config — and nothing else, so the stage execed the script, found an empty
> install list, and **exited 0 having installed nothing**: precisely the "reports success having
> provisioned nothing" mode the stage was warned about.
>
> Both variables now cross into the bootstrap env **and** into the session env file the confined
> stage sources, resolved through the one recipe table both backends share
> ([`OQ-P5`](../../reference/macos-user-provisioning.md#why-it-is-this-way);
> `macosuser.PlanInvariants` refuses a plan carrying only one of the two crossings). The three
> published rows that had said *installed* and were corrected to *MEASURED FALSE* have moved
> again — [`../../guides/macos.md`](../../../userguide/guides/macos.md), [the provisioner
> inventory](../../design/provisioner-evidence.md#1-the-provisioner-inventory-per-environment)'s
> npm/go servers row, and
> [the retired warnings](../../reference/macos-user-provisioning.md#the-two-retired-warnings-and-the-rule-that-retired-them).
>
> ⚠ **Superseded 2026-09-25, before any Mac re-ran it.** The recipe table, both variables and
> the subtest were deleted when yolo stopped installing language servers
> ([`OQ-LSP1`](../../reference/mcp-configuration.md#oq-lsp1)), so the 2026-09-13 wiring was never
> measured on hardware and no longer needs to be.

---

## 10. The two layout defects a mutation pass found — NEW 2026-09-12, NEVER RUN

Both are REFUSAL-message quality rather than data loss, and both were found by reasoning
rather than measurement. **The first has since been fixed and automated; the second is
deliberately neither.**

```console
$ mkdir -p <workspace>/.yolo/home/.claude-shared-credentials   # occupy a MIRROR path
$ YOLO_RUNTIME=macos-user yolo -- true
```

**Expect (FIXED 2026-09-12, and this item is now the verification of the fix):** the launch
refuses, names the path **under the workspace**, and prescribes `sudo rm -rf <that path>` — a
command that reaches it. It still names the account reset beside it, so nobody runs that one
from memory, while saying outright that the reset does not touch a sidecar path. The refusal
collects occupied paths in two groups — account home, workspace sidecar — and offers each the
remedy that reaches it.

~~**Expect (before the fix):** … prescribes `sudo rm -rf /Users/_yolojail`~~ — a command that
does not touch the offending path, so following it left the launch refusing forever. **A remedy
that cannot reach the path it names is worse than none, because it looks actionable.**

**Why it is reachable — ⚠ NOT for the reason this item gave until 2026-09-12.** It said
`run/prepare.go`'s `migrateOldOverlay` copies every `packload.SharedDirs` entry INTO
`<ws>/.yolo/home`. It copies the other way: `migrateOldOverlay(wsState/<dir>,
GlobalHome/<dir>)` — old source first — so it never creates a sidecar copy. The real route is
the era that call exists to repair: **Apple Container mounted no shared dirs until 2026-08-24**
and bound `/home/agent` straight at the workspace state dir, so an AC jail from before then left
a real `.claude-shared-credentials` sitting in that workspace's sidecar. Defect reachable;
mechanism was misstated.

> [!NOTE]
> **Automated twin for the first defect: `integration/TestMacosUserLayoutRefusesAnOccupiedSidecarMirror`**
> — this item's own recipe, plus what a unit test cannot see: the launch **stops**, the agent
> **never runs**, the refusal survives the boot's step wrapper and the sudo boundary intact, and
> nothing later in the boot deletes the directory it declined to migrate (a sentinel file inside
> it is read back afterwards). The message half is pinned separately on Linux, so a regression in
> the wording is caught by `just test-fast` rather than by a Mac.
>
> The twin re-runs `yolo macos-fix-permissions` after creating the occupied directory. That is
> not ceremony: the shared-group ACL inherits only at CREATION, so without it the launch fails on
> permissions several steps before the refusal under test.

**The second, which needs no command:** if `LoadJailPacks` ever fails transiently (a corrupt
or half-written pack root), the bootstrap continues anyway (A12) with an EMPTY link set, so
`install_home_overlay` writes a REAL `~/.claude` — on the account's first launch of that pack,
while `~/.claude` does not exist yet; since 2026-09-27 an earlier launch's `~/.claude` link makes
the install refuse rather than write over it — and every later launch refuses forever,
with the same remedy, which here destroys the machine tier the shared-credentials hook exists
to preserve. If you ever see that refusal on an account you did not touch, this is the likely
route.

> [!CAUTION]
> **The second defect is NOT automated, and must never be.** Reaching it needs a fault injected
> into `LoadJailPacks` — a seam that does not exist — and its failure mode is a **permanently
> poisoned account home** whose only remedy destroys the machine tier the shared-credentials hook
> exists to preserve. No CI job should be able to reach that state by accident, on a Mac that
> belongs to somebody. If it is ever run, it is run on a machine nobody cares about.

---

## 11. Passwordless start and stop: the owner's check — NEW 2026-10-16, NEVER RUN

**Needs the owner's explicit authorization before it runs**: step 1 installs a
sudo rule on a real machine ([MP-B1](../../reference/macos-user-privilege-lifecycle.md#MP-B1)
authorizes the source change only). This is the check
[the privilege lifecycle reference](../../reference/macos-user-privilege-lifecycle.md#verification-coverage)
names. Run it on a Mac set up by an older yolo, with one old session left
running in another terminal.

1. `yolo macos-setup`: one password prompt. It prints
   `Installed /etc/sudoers.d/yolo-jail; visudo accepts it.`, then the probe
   `/usr/bin/sudo -n --user=_yolojail /usr/bin/env /usr/bin/true` running with
   no password and an empty sudo cache, and its ready verdict ends
   "Launches start and stop with no password from now on." The old session
   keeps running.
2. `sudo -k; yolo check --no-build`: these four rows pass in the macOS-user
   section:
   - `Staging directory /Users/Shared/yolo-staged is present`
   - `Staging directory /Users/Shared/yolo-staged is yours`
   - `Staging directory /Users/Shared/yolo-staged is a directory only you can write, with no access list`
   - `sudo runs commands as _yolojail without a password (/etc/sudoers.d/yolo-jail)`
3. `sudo -k; yolo -- /bin/sh -c 'id -un' </dev/null`: prints `_yolojail`, no
   prompt.
4. In a project with a pack whose program installs by capture:
   `sudo -k; yolo capture <bin>`: no prompt.
5. `sudo -k; yolo -- sleep 600 &`, then from a second terminal in the same
   project `sudo -k; yolo stop`: the session ends, no prompt, and
   `ls /Users/Shared/yolo-staged/env` shows none of its files.
6. End the old session. If it ended without removing its files (killed, or its
   sudo could not authenticate at exit), the next `yolo` launch warns
   `Warning: a macos-user session from an older yolo left root-owned files in /var/yolo-jail`
   and names `yolo macos-setup`; running that removes them and prints
   `Removed the root-owned files of 1 ended session(s) an older yolo left in /var/yolo-jail.`
   If the old session removed its own files, there is no warning, and that is a
   pass too.
7. Record each result, with the macOS version, in the
   [privilege lifecycle reference's status line](../../reference/macos-user-privilege-lifecycle.md).

## 12. A Go program in the separate account trusts your login keychain's CA — NEW 2026-10-23, NEVER RUN

This checks [PS-D17](../../reference/provisioner-sets.md#PS-D17). Run it on a Mac where a CA that
signs a site you can reach (a company proxy's, typically) is marked "Always Trust" in **your
login keychain only**, in the default separate-account mode. Nothing here writes a keychain.

1. `yolo -- /bin/sh -c 'echo "$GODEBUG"; echo "$SSL_CERT_FILE"'`: prints
   `x509sslcertoverrideplatform=1` and the session's `….ca-bundle.crt`. The launch prints a line
   beginning `The agent runs as a separate account, so GODEBUG sets x509sslcertoverrideplatform=1`.
   Watch for any password panel during the launch: there must be none.
2. With `packages: ["gh"]`, run `go version <path>` on the host for the `gh` that `yolo -- /bin/sh -c 'command -v gh'` prints, to learn which Go built it. Then
   `yolo -- gh api /zen` behind the proxy. A `gh` built with Go 1.27 or later must succeed; one
   built with an older Go is expected to fail with `x509: certificate signed by unknown authority`,
   which is the limit the launch line names.
3. With a Go 1.27 toolchain on the host, in the project, build a client whose own default for the
   setting is off, as a program whose `go.mod` declares a Go older than 1.27 has it:
   `printf '//go:debug x509sslcertoverrideplatform=0\npackage main\nimport ("fmt";"net/http")\nfunc main(){r,err:=http.Get("https://<a site behind the proxy>");fmt.Println(r!=nil,err)}\n' > /tmp/c.go && go build -o ./c /tmp/c.go`.
   Run `yolo -- ./c`: prints `true <nil>`, because the launch's `GODEBUG` overrides that default.
   Then `yolo -- /usr/bin/env GODEBUG=x509sslcertoverrideplatform=0 ./c`: fails, proving it was the
   setting and not the account's own trust.
4. Remove the CA's trust in Keychain Access, launch again: the launch no longer names it, and step
   3's client fails. Restore it afterwards.
5. Record each result, with the macOS version, in PS-D17's UNMEASURED clause.

## Open threads from the first hardware run

The 2026-09-12 session left these open. None is a product defect that a Mac has shown; each is
either test design or a hardware observation owed by a fix written off a Mac. Item 8's
`sandbox-exec` seam and item 10's never-automate ruling are recorded at those items.

### The twin suite is not idempotent on a persistent Mac

Every twin launches into its own workspace, and a launch repoints the **machine-scope** account
home's layout symlinks at that workspace. The test then deletes the workspace, leaving
`/Users/_yolojail`'s links dangling for whatever runs next. A launch no longer refuses over a
stale link it does not declare, and `ensureLayoutSymlink` repoints a link yolo wrote on the next
launch, so the suite is green; but the account home's last state is whichever test ran last. A
GitHub-hosted runner is fresh every night and never sees it; the maintainer's Mac saw three
tests fail on residue an earlier test in the same run had left.

**What to weigh, not yet decided:** a `t.Cleanup` that removes the links a test's launch created
is the obvious move, but the links are a shared, machine-scope resource, and a cleanup that
deletes the wrong link would brick a developer's account home rather than a temporary
directory. The safer shape may be one launch-shaped fixture the whole file shares. Either way,
ask of the test: **does it fail if the cleanup is deleted?**

### Credentials moved off the sandbox argvs

Until 2026-09-13 every composed credential (hydrated `env_sources`, provider credentials, the
pack env fold) rode the launch, provisioning and capture-driver argvs in cleartext, because
`sudo` scrubs the environment. They now ride the root-owned `0600` session env file the argvs
are wrapped to read ([the session env
file](../../reference/macos-user-provisioning.md#the-session-env-file-is-the-stages-environment)),
and `SandboxArgvEnvProblems` refuses any key outside a closed allowlist. `chmod +a` is an Apple
ACL extension, so the next hardware pass owes:

- the env file's mode and its read ACE for `_yolojail`, as they land on a real Mac;
- whether another account, and separately the invoking user whose `sudo` started it, can read a
  sandbox process's argv on macOS (`sysctl kern.procargs2`; on Linux `/proc/<pid>/cmdline` is
  world-readable, which is why the fix landed regardless);
- whether `sudo` records the `K=V` words of an argv it authorized in that Mac's unified log,
  which depends on the machine's sudoers.

**Deliberately not covered:** the bootstrap argv, which carries the darwin bootstrap's wire
tables rather than composed values. Its one residual is `YOLO_MCP_SERVERS`: an `mcp_servers`
entry may hold a literal key in its `env` block, and that JSON rides the bootstrap argv here and
the podman `-e` line on the container backends. It is a cross-backend question about config
literals, left open; the config's `${VAR}` placeholder hydrated from `env_sources` already
points away from it.

### Launch output reaches the launch log

Until 2026-09-17 nothing the macos-user backend printed reached `<workspace>/.yolo/launch.log`:
the dry-run plan, the Seatbelt profile, the argvs, the warnings and the pack banners were on the
terminal only. `macosuser.SetLaunchWriter` now publishes the pipeline's tee to the backend. A Mac
still owes one observation: that a live launch's plan, profile and argv lines actually land in
the file.

---

## Known-absent, do not report as bugs

- **`mcp_presets`** are not delivered here — the wrappers hardcode Linux paths this
  backend never provisions. The launch says so.
- ~~**`mise_tools` are not installed.**~~ **FIXED 2026-09-12, and unverified on hardware** —
  see items 6, 7 and 9. All three grounds this entry gave are now false: the floor puts `mise`
  on the sandbox's PATH, `MISE_DATA_DIR` names a real machine-wide store, and the confined
  provisioning stage runs `mise install` and the generated bootstrap script before the agent
  starts. Until a Mac says otherwise, treat an absence here as a bug WORTH reporting, with the
  contents of `<workspace>/.yolo/startup.log`.
- **`lsp_servers` are not installed — on any backend, by design, since 2026-09-25.**
  `lsp_servers` renders agent config only, and a configured `command` must already resolve on
  `PATH` ([`OQ-LSP1`](../../reference/mcp-configuration.md#oq-lsp1)); put the server in
  `mise_tools` or `packages`. Do not report its absence. (History: this entry was struck through
  on 2026-09-12, restored the same day, measured red that evening, and wired on 2026-09-13; the
  wiring was deleted with the recipes, unmeasured on hardware.)
- **`per_side_paths` and `resources.pids_limit`** are read and ignored, each for a
  structural reason (no mount namespace; no cgroups, and RLIMIT_NPROC is per-user). Each
  warns. **The other three `resources` keys act here since 2026-10-04, and are unverified on
  hardware.** `resources.memory` is a sampled guard inside the sandbox that stops the
  session's largest process when the session goes over; `resources.cpus` sets four
  parallelism defaults cooperatively, capped at the Mac's CPU count; `resources.io` sets the
  session's disk policy with `setiopolicy_np`. `cache_relocations` is delivered too, as a
  link in the sandbox home the launch names. Treat a misbehavior in any of them as a bug
  WORTH reporting, with the launch output and, for `memory`, the guard's red line.
- ~~**One home for every workspace.**~~ **FIXED 2026-09-12, and unverified on hardware** —
  see item 5, which is the check that settles it.
- **A jail here cannot launch a jail.** `sudo` cannot exec under Seatbelt and
  `sandbox_apply` refuses a second profile, so verify macos-user changes from an
  unsandboxed shell.
