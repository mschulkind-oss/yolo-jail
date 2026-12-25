---
title: "Implementation plan: finish pinning live credential reload in the `--access-only` auth brokers"
date: 2026-12-25
status: accepted
stage: DECIDED
planning-actions: none
next: "Build Task s1: add the legacy-adoption reload test in internal/oauthbroker/access_reload_test.go"
depends-on:
  - access-only-broker-credential-reload.md
tags: [plan, auth, oauth, claude, copilot, credentials, tests]
summary: "Tree-grounded build hand-off for OQ-ACR1 Option A. Commit 818e7c977 already landed four of the live-reload regression tests; one test-only task remains, covering adoption of a newer legacy shared login while the Claude access handler is running."
---

# Implementation plan: finish pinning live credential reload in the `--access-only` auth brokers

**Written against:** `cb2e6a4e474ad8c8ae06d73e51bd38c102ce42fa`, 2026-12-25. Planning only; this document changes no code. **Design:** [`access-only-broker-credential-reload.md`](access-only-broker-credential-reload.md), ruled by [`OQ-ACR1`](access-only-broker-credential-reload.md#OQ-ACR1) Option A.

**Precedence:** the design wins on behavior, the tree wins on fact, and this plan is advice and the first thing to be wrong. Never twist code to match it.

**What remains:** one test. The design's status line says no test has landed; that was true at the commit it was verified against (`648a4ff13`) and is not true now.

## Already landed: do not rebuild

Commit `818e7c977` landed these tests with no production change. Design [§3](access-only-broker-credential-reload.md#3-normative-closure-plan) names each mode.

| Required mode | Test | State |
| :--- | :--- | :--- |
| Claude, single file | `TestClaudeAccessOnlyServesCredentialsRewrittenAfterStart` | landed |
| Claude, split store, canonical file replaced | `TestClaudeAccessOnlyServesCanonicalReplacementAfterStart` | landed |
| Claude, split store, legacy file adopted (`syncLocked`) | none | **missing: Task s1** |
| Copilot, after `Broker.Replace` | `TestAccessHandlerServesCredentialsReplacedAfterStart` | landed |
| Extra: corrupt rewrite fails instead of serving the old token | `TestClaudeAccessOnlyFailsClosedOnCorruptRewrittenCredentials` | landed |

The Claude tests are in [`internal/oauthbroker/access_reload_test.go`](../../internal/oauthbroker/access_reload_test.go); the Copilot test is in [`internal/copilotauth/access_reload_test.go`](../../internal/copilotauth/access_reload_test.go).

**Terms.** The *split store* is the Claude broker's normal layout: a host-only *canonical* file holds the login, and a *legacy* shared file is kept beside it for jails that still read it. *Adoption* is `syncLocked` copying a newer login from the legacy file into the canonical one.

## Map

| Path | Task | Change |
| :--- | :--- | :--- |
| `internal/oauthbroker/access_reload_test.go` | `s1` | Append one test. |

## Reuse

All of these are already in package `oauthbroker`'s tests or production code; add no helper and no import.

- `writeAccessOnlyCreds`, `failOnUpstream`, and `requestAccessToken` in `access_reload_test.go`.
- `startAccessUnixServer` in `access_test.go`. It serves the handler on a real Unix socket, so the test uses the same client path as `yolo claude-auth token`.
- `oauthFromCreds` and `stringField`, to read the canonical file back.

## Traps

- **The new test passes as soon as it is written.** The behavior already exists, so there is no red run on the unmodified tree. Prove the test by breaking the code temporarily, as Task s1 describes.
- **Set the file times explicitly.** `syncLocked` adopts the legacy file only when its modification time is strictly later than the canonical file's. Two quick writes can share a time, so use `os.Chtimes`; never sleep.
- **Remove the right `syncLocked` call in the proof.** It is the one in `doRefreshLockedOAuth` (`internal/oauthbroker/refresh.go:331`). The call at `:441` belongs to the background tick, which access requests do not use.
- **The timestamp guard is already covered.** With `!lfi.ModTime().After(cfi.ModTime())` removed from `store.go:193`, `TestClaudeAccessOnlyServesCanonicalReplacementAfterStart` fails. Do not add a second test for it.

## Tasks

### Task s1: Pin adoption of a newer legacy login by the running Claude access handler

- **After:** none
- **Seat:** test-write
- **Waits on questions:** none
- **Scope:** `internal/oauthbroker/access_reload_test.go`
- **Verify:** `go test -short -count=1 -run 'TestClaudeAccessOnly' ./internal/oauthbroker`
- **Criteria:**
  - **c1:** `TestClaudeAccessOnlyAdoptsNewerLegacyLoginAfterStart` builds `BuildAccessHandler` once over a split store, writes a different login to the legacy file with a strictly later modification time, and the next token request returns the new login's access token without restarting the handler.
  - **c2:** The same test asserts that the canonical file now holds the new access token and that no upstream request was made.
  - **c3:** With the `s.syncLocked()` call in `doRefreshLockedOAuth` temporarily removed, the new test fails with `legacy login not adopted`; with the call restored, every `TestClaudeAccessOnly*` test passes.
  - **c4:** The commit changes only `internal/oauthbroker/access_reload_test.go`.

**Settled, do not re-open** ([`OQ-ACR1`](access-only-broker-credential-reload.md#OQ-ACR1)): "pin existing per-request disk reload in both `--access-only` brokers (`internal/oauthbroker/` and `internal/copilotauth/`) with regression tests and preserve standing store-isolation and wire-bridge caching rulings."

**Preconditions.** Stop and report, without committing, if any of these fails:

- `git status --short internal/oauthbroker` prints nothing.
- `rg -n 'TestClaudeAccessOnlyAdoptsNewerLegacyLoginAfterStart' internal/oauthbroker` finds nothing. A match means the task has already landed.
- `rg -n 's\.syncLocked\(\)' internal/oauthbroker/refresh.go` finds the call inside `doRefreshLockedOAuth`. A moved line is fine; a missing call is not.

**Test.** Append this to `internal/oauthbroker/access_reload_test.go`:

```go
// TestClaudeAccessOnlyAdoptsNewerLegacyLoginAfterStart pins the split store's other writer: a
// newer login in the legacy shared file (an interception jail's enrollment) is adopted into the
// canonical by the next request (syncLocked, CL-D9) while the handler is live.
func TestClaudeAccessOnlyAdoptsNewerLegacyLoginAfterStart(t *testing.T) {
	upstreamCalls := failOnUpstream(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_BROKER_STATE_DIR", filepath.Join(home, "broker-state"))
	saved := []string{RefreshLockPath, CanonicalPath, ViewRegistryDir, RelaySourcePath}
	t.Cleanup(func() {
		RefreshLockPath, CanonicalPath, ViewRegistryDir, RelaySourcePath = saved[0], saved[1], saved[2], saved[3]
	})
	ConfigureStore()

	legacy := LegacyCredsPath()
	writeAccessOnlyCreds(t, legacy, "account-a-access")
	writeAccessOnlyCreds(t, CanonicalPath, "account-a-access")
	sock := startAccessUnixServer(t, BuildAccessHandler(legacy))
	if got := requestAccessToken(t, sock); got != "account-a-access" {
		t.Fatalf("startup token = %q, want account-a-access", got)
	}

	writeAccessOnlyCreds(t, legacy, "account-b-access")
	// Set the order explicitly: two writes in quick succession can share a modification time,
	// and syncLocked adopts the legacy file only when it is strictly newer.
	canonicalInfo, err := os.Stat(CanonicalPath)
	if err != nil {
		t.Fatal(err)
	}
	newer := canonicalInfo.ModTime().Add(time.Second)
	if err := os.Chtimes(legacy, newer, newer); err != nil {
		t.Fatal(err)
	}
	if got := requestAccessToken(t, sock); got != "account-b-access" {
		t.Fatalf("after newer legacy login token = %q, want account-b-access (legacy login not adopted)", got)
	}
	canonical, err := oauthFromCreds(CanonicalPath)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := stringField(canonical, "accessToken"); got != "account-b-access" {
		t.Fatalf("canonical token = %q, want account-b-access (served without adoption)", got)
	}
	if upstreamCalls.Load() != 0 {
		t.Fatalf("upstream calls = %d, want 0", upstreamCalls.Load())
	}
}
```

**Prove it can fail.**

1. Delete the `s.syncLocked()` line in `doRefreshLockedOAuth`.
2. Run the **Verify** command. Expect exactly one failing test:

   ```text
   --- FAIL: TestClaudeAccessOnlyAdoptsNewerLegacyLoginAfterStart
       after newer legacy login token = "account-a-access", want account-b-access (legacy login not adopted)
   ```

3. Restore the file with `git checkout -- internal/oauthbroker/refresh.go`.

The planner ran the test and this proof at the commit above. The test passed on the unmodified tree, including five runs under `-race`, and failed as shown with the line removed.

**Gates.** The **Verify** command, then `just format`, then commit. Outside a tillr lane, also run `just done`; a lane refuses that recipe and leaves it to the landing gate.

**Fences.** Stop and report if the test needs any production change. The design keeps these as they are:

- `internal/oauthbroker/*.go` production files, including the timestamp guard in `syncLocked`.
- `internal/copilotauth/`, whose test has landed.
- `internal/wirebridged/copilotroute.go`, whose short-lived token cache is intentional.

**Commit message:** `test(oauthbroker): pin legacy login adoption by the live access handler`. No `TCB-Audit` trailer is needed: `.github/CODEOWNERS` does not list `internal/oauthbroker`.

**Report.** Paste the failing output from the proof, the passing **Verify** output, and the `just done` result if it was run.

## Ships with

- **Integration test:** none. The unit test already crosses a real Unix socket, and the ruling changes no launch path.
- **User-facing docs, CLI help, and config:** none; behavior does not change.
- **After s1 lands:** every mode in the table above is covered. The design's status line, the roadmap entry, and this plan are then reconciled at graduation, not in Task s1.

## Don't

- Don't add a reload signal, a file watcher, or a cache invalidation step. Both brokers read the disk on every request, so there is nothing to invalidate.
- Don't import native host logins, such as `~/.claude/.credentials.json`, into yolo's stores. The design keeps them separate.
- Don't redeem a login from a credential view inside `DoAccessToken`. That would add an upstream request to token calls, which the design declines.
