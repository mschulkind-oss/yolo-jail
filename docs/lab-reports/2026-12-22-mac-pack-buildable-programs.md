---
title: "Mac: pack-buildable programs Task 10 (macos-user both modes, Apple Container, yolo host)"
date: 2026-12-22
tags: [lab-report, macos, apple-container, seatbelt, yolo-host, packs, programs, witnesses]
summary: "Task 10's native evidence on the owner's Mac. Run-as-you mode now passes done steps 1 to 4 (the capture bootstrap fixed in 71df3f2af), and account mode still does. Apple Container passes 1 to 4 and the override's broken-build refusal. A Mac's yolo host passes 1 to 4 and 6 by hand. Step 5 is blocked on every Mac cell by the lack of an https darwin artifact. Two step 6 tests fail on their own fixtures, not on behavior, and three macos-user cleanup tests are stale against JD-14."
---

# Mac: pack-buildable programs, Task 10

**Run on 2026-12-22 on the owner's Mac:** Apple M1 Max, arm64, macOS 26.5 (25F71), Apple Container 1.8.0 (Homebrew). The provisioned sandbox account is `_yolojail` (UID 602).

- **macos-user:** integration suite run from main `792c8daca` (`go test -count=1 -timeout 0 -v ./integration`, which builds its own matched bundle).
- **Apple Container:** the same, from main `e032b3122`, with `YOLO_SETUP=apple-container-self YOLO_RUNTIME=container`.
- **`yolo host`:** run by hand with the dev-bundle launcher `yolo-jail 0.23.0+166.ge032b3122b9c` (`just build-dev-bundle`), in a throwaway HOME.

This is [Task 10](../design/pack-buildable-programs-plan.md#task-10--macos-user-and-a-macs-yolo-host-after-9-needs-a-real-mac) and the Mac rows of the design's [§11](../design/pack-buildable-programs.md#11-what-done-looks-like). Result summaries are beside this report in [`2026-12-22-mac-pack-buildable-programs/`](2026-12-22-mac-pack-buildable-programs/), with the owner's username and an employer CA name redacted.

## Observed

| Cell | Steps 1–3 (build, edit rebuilds once, no change builds nothing) | Step 4 (override) | Step 5 (prebuilt) | Step 6 (broken build) |
|---|---|---|---|---|
| macos-user, account mode | **Pass** | **Pass** | Skipped: needs an https darwin artifact | **Behavior passes; the test fails on its own check** |
| macos-user, run-as-you mode | **Pass** (failed on 2026-10-23; fixed by `71df3f2af`) | **Pass** | Skipped: same | **Behavior passes; the test fails on its own check** |
| Apple Container | **Pass** | **Pass**, and the override's broken checkout refuses the launch (pass) | Skipped: the in-test TLS server is trusted through `SSL_CERT_FILE`, which darwin's root pool ignores | **The broken program is refused correctly; the test fails on its fixture** |
| A Mac's `yolo host` (by hand) | **Pass** | **Pass** | Not run: same artifact blocker | **Pass**, with one difference noted below |

### macos-user (`-run '^TestMacosUser.*PackTree'`)

[`macosuser-packtree-results.txt`](2026-12-22-mac-pack-buildable-programs/macosuser-packtree-results.txt):

- `TestMacosUserPackTreeProgramBuildsOnceAndRebuildsOnChange`: **PASS**, both account and self.
- `TestMacosUserPackTreeProgramOverrideBuildsTheCheckout`: **PASS**, both account and self.
- `TestMacosUserPackTreeProgramUsesThePrebuiltWithoutSources`: SKIP, both. It needs `YOLO_TEST_DARWIN_PREBUILT_URL` and `YOLO_TEST_DARWIN_PREBUILT_SHA256`.
- `TestMacosUserPackTreeProgramBuildFailureRefusesOnlyIt`: **FAIL**, both, at `macosuserprograms_test.go:231` ("the launch did not stop for the broken build").
  - The launch did stop: `✗ Provisioning refused the launch (exit 78)`. The refusal names `mupacktree-x`, `.yolo/logs/build-…`, `yolo pack build mupacktree`, and `YOLO_ALLOW_MISSING_PROGRAMS=1`.
  - The test fails because the refusal's suggested command is `YOLO_ALLOW_MISSING_PROGRAMS=1 yolo run --accept-config-changes -- bash -lc 'echo SESSION-RAN'`. That contains the very string `SESSION-RAN` the test uses to detect that the session ran.
  - With both checks changed **locally, uncommitted** to an exact-line match (`(?m)^SESSION-RAN$`), the test **passes** in both modes, including the bypass half ([`step6-patched-results.txt`](2026-12-22-mac-pack-buildable-programs/step6-patched-results.txt)). The file was then reverted.
- **Three more tests match the pattern and fail:** `TestMacosUserANormalExitLeavesNoStagedPackTree`, `TestMacosUserATrueSessionKeepsNoPackTree` and `TestMacosUserASessionsLingeringProcessDoesNotKeepItsPackTree`. Each expects the session's staged pack tree removed within 30 s of exit.
  - Since `94b69651e` (2026-12-15), `finishPackTree` (`internal/macosuser/packtreeproof.go`) deliberately keeps content-keyed trees (`cacheContentKeyedPackTrees = true`, JD-14) until `yolo prune --apply`. The trees left (`…seatbelt-yolo-account.sha256-b6e6d368…`) are content-keyed.
  - So the tests are stale against that design, not a regression.

### Apple Container (`-run '^(TestPackTreeProgram.*)$'`)

[`ac-packtree-results.txt`](2026-12-22-mac-pack-buildable-programs/ac-packtree-results.txt). Every launch named `setup apple-container-self (Apple Container, as you; bridged)`.

- `TestPackTreeProgramBuildsOnceAndRebuildsOnChange`: **PASS**.
- `TestPackTreeProgramOverrideBuildsTheCheckout`: **PASS**.
- `TestPackTreeProgramOverrideBuildFailureRefusesTheLaunch`: **PASS**.
- `TestPackTreeProgramUsesThePrebuiltWithoutSources` and `…OverItsSourceOnlyWithTheOptIn`: SKIP, because of `SSL_CERT_FILE` and darwin's root pool.
- `TestPackTreeProgramBuildFailureRefusesOnlyIt`: **FAIL**, at `:172` ("the refusal names the pack's other program too") and `:184` (the bypass run exits 1).
  - The broken program is refused correctly, with its host build log.
  - The fixture's second program installs from `file:///ctx/packs/packtreefail/install.sh`, a path hardcoded in `integration/packtreeprogram_test.go`. That's where Podman puts pack trees. Apple Container puts them at `/home/agent/.yolo-packs`, so `curl: (37) Could not open file /ctx/packs/packtreefail/install.sh`.
  - So the "other" program's install fails on this backend, and the bypass run can't start it.
- The Apple Container jail has no outbound network on this Mac (host IP forwarding is off by the owner's ruling). None of these builds needed it.

### A Mac's `yolo host` (by hand)

I ran this by hand because `integration/hostfloorpacktree_test.go` skips on darwin: "a Mac's `yolo host` does not build a pack's own tree yet". That skip message is now out of date.

- **Fixture:** a scratch pack `fx/pack`, whose program `hostpt-x` has `via: pack`, `from: tools/x`, and a build writing a `/bin/sh` script that prints `x-<VERSION>`.
- **Config:** a throwaway HOME with `host_management = "own"`, set with `yolo config set … --user` in that HOME only.

| Step | Output | Evidence |
|---|---|---|
| 1. First launch builds and runs it | `x-1`. The build ran in the capture sandbox ("building it in a separate sandboxed macOS account"), and `installed hostpt-x tree 3447c9ba → …/host-floor/bin/hostpt-x`. | [`host-step1.txt`](2026-12-22-mac-pack-buildable-programs/host-step1.txt) |
| 2. Edit `VERSION` and relaunch | `x-2`. One `build program` line and one `built` line. | [`host-step2.txt`](2026-12-22-mac-pack-buildable-programs/host-step2.txt) |
| 3. Relaunch with no change | `x-2`, with no build line and no `built` line. | [`host-step3.txt`](2026-12-22-mac-pack-buildable-programs/host-step3.txt) |
| 4. Set `programs.overrides.hostpt-x` to a checkout; relaunch, relaunch unchanged, edit | `x-dev1` with one build, and the launch names `built from your checkout … (programs.overrides.hostpt-x in ~/.config/yolo-jail/config.toml)`. Then `x-dev1` with no build. Then `x-dev2` with one build. | [`host-step4a.txt`](2026-12-22-mac-pack-buildable-programs/host-step4a.txt), [`4b`](2026-12-22-mac-pack-buildable-programs/host-step4b.txt), [`4c`](2026-12-22-mac-pack-buildable-programs/host-step4c.txt) |
| 6. Break the build (`echo building; exit 3`) | Only `hostpt-x` is refused: `could not install hostpt-x: … failed with exit status 3; its log: …/logs/build-jail-fork-28108f7a1cf9e88d.log — retry: yolo pack build fx/pack --setup host-self`. It exits 127, and the earlier good build is not served (§10: no older build after a newer one failed). `yolo host -- /bin/echo SESSION-RAN` still runs. | [`host-step6a.txt`](2026-12-22-mac-pack-buildable-programs/host-step6a.txt), [`host-step6b.txt`](2026-12-22-mac-pack-buildable-programs/host-step6b.txt) |

**The difference at step 6:** the `yolo host` refusal doesn't mention `YOLO_ALLOW_MISSING_PROGRAMS`, and setting it changes nothing. That fits `yolo host` resolving only the program being launched, so there's no launch-wide stop for the variable to lift. Whether the §11 wording ("with `YOLO_ALLOW_MISSING_PROGRAMS=1` it starts") should say so for `yolo host` is a docs question.

**An observation from step 6:** the run-as-you reaper's holder list for the failed build's guest pack tree named `container` and `com.apple.Virtualization` processes. Those belonged to the Apple Container integration run going on at the same time as the same user. Run-as-you mode can't tell them apart from the sandbox's own processes (`guestprocs.go`), so the tree's removal waits for them. That's by design for that mode, but it is visible.

## What this settles, and what's still owed

- **Settled:** run-as-you mode's capture bootstrap. Steps 1 to 4 now pass on hardware in both macos-user modes, on Apple Container, and on a Mac's `yolo host`. The six done steps have now been attempted on every Mac cell.
- **Owed, step 5 on every Mac cell:** it needs an https-hosted darwin/arm64 artifact and its sha256 (`YOLO_TEST_DARWIN_PREBUILT_URL` and `YOLO_TEST_DARWIN_PREBUILT_SHA256`). I didn't publish one.
- **Owed, step 6 tests:** they need two test fixes before they can pass on this Mac (below). The behavior they check passed when observed directly.

## Open (filed as yolo-jail tickets)

1. **`TestMacosUserPackTreeProgramBuildFailureRefusesOnlyIt`** can't pass. Its check for `SESSION-RAN` matches the refusal's own suggested command. An exact-line match fixes it, and was verified locally.
2. **`TestPackTreeProgramBuildFailureRefusesOnlyIt`** hardcodes `file:///ctx/packs/…`, which is Podman's in-jail pack path. It fails on Apple Container.
3. **`TestMacosUserA{NormalExitLeavesNoStagedPackTree,TrueSessionKeepsNoPackTree,SessionsLingeringProcessDoesNotKeepItsPackTree}`** are stale against JD-14's retention of content-keyed trees.
4. **`integration/hostfloorpacktree_test.go`**'s darwin skip message is out of date, now that a Mac's `yolo host` builds a pack's tree. Steps 1 to 4 and 6 above could become a darwin test.
