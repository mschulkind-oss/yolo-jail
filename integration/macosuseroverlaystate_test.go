package integration

import (
	"strings"
	"testing"
)

// G36 ON A MAC — THE OVERLAY INSTALL KEEPS THE AGENT STATE BESIDE ITS DESTINATIONS.
//
// WHAT IT SETTLES. The skills and briefing the host stages for the sandbox account are
// copied over its home at every boot (entrypoint.InstallHomeOverlay). The copy used to
// replace the first REAL directory below the home's layout symlinks, which for a pack whose
// skills live at `.<agent>/agent/skills` is `~/.<agent>/agent` — the agent's whole state
// dir. So every launch deleted the state the previous session had written, and even the
// config the same boot had just generated.
//
// The Linux gate reproduces the wipe with the real layout code for every shipped pack
// (internal/entrypoint/darwinoverlaystate_test.go). What it cannot reach, and this can: the
// destination list surviving the host-owned, sealed staging, the bootstrap reading it
// as the sandbox user from the staging root (macosuser.StateDir()), and the install's symlink containment check
// resolving the REAL /Users/_yolojail and /Users/Shared paths without refusing them.
//
// THE PACK IS omp, not pi, on purpose: it has pi's layout — a `scope: workspace` state dir
// with the destinations one level below it — and no `needs`, so the launch does not also
// bring up openai-auth's loophole and this test measures one thing.
func TestMacosUserOverlayInstallKeepsTheAgentStateBesideItsSkills(t *testing.T) {
	requireMacosUser(t)
	packHome(t, `{"packs": ["omp"]}`)
	ws := macosUserWorkspace(t, `{}`)

	// Launch 1 writes agent state where omp keeps it, AS THE SANDBOX USER — so the state
	// has the owner and the ACL a real session's would, rather than the test runner's.
	r1 := runMacosUser(t, ws, `
mkdir -p "$HOME/.oh-omp/agent/sessions"
printf 'omp sign-in' > "$HOME/.oh-omp/agent/auth.json"
printf 'a session' > "$HOME/.oh-omp/agent/sessions/it.jsonl"
echo "=== PLANTED ==="
printf 'auth|%s\n' "$(cat "$HOME/.oh-omp/agent/auth.json" 2>/dev/null || echo ABSENT)"
echo "=== END PLANTED ==="
`)
	if r1.rc != 0 {
		t.Fatalf("the first macos-user launch failed (rc %d), so nothing below is a statement "+
			"about the overlay install.\nstdout:\n%s\nstderr:\n%s", r1.rc, r1.stdout, r1.stderr)
	}
	if got := macosUserHomeProbeFields(t, r1.stdout, "PLANTED")["auth"]; got != "omp sign-in" {
		t.Fatalf("the first launch could not plant omp's state (read back %q), so its survival "+
			"below would prove nothing", got)
	}

	// Launch 2: its boot installs the overlay again. Everything planted must still be there,
	// the config this boot generated must be there, and the skills must have arrived.
	r2 := runMacosUser(t, ws, `
echo "=== STATE ==="
printf 'auth|%s\n' "$(cat "$HOME/.oh-omp/agent/auth.json" 2>/dev/null || echo GONE)"
printf 'session|%s\n' "$(cat "$HOME/.oh-omp/agent/sessions/it.jsonl" 2>/dev/null || echo GONE)"
if [ -n "$PI_CODING_AGENT_DIR" ]; then d=SET; else d=UNSET; fi
printf 'sessiondir|%s\n' "$d"
if [ -n "$PI_CODING_AGENT_DIR" ] && [ -f "$PI_CODING_AGENT_DIR/models.yml" ]; then g=PRESENT; else g=GONE; fi
printf 'generated|%s\n' "$g"
if [ -f "$HOME/.oh-omp/agent/skills/configuring-the-jail/SKILL.md" ]; then s=PRESENT; else s=ABSENT; fi
printf 'skills|%s\n' "$s"
if [ -f "$HOME/.oh-omp/agent/AGENTS.md" ]; then b=PRESENT; else b=ABSENT; fi
printf 'briefing|%s\n' "$b"
if [ -L "$HOME/.oh-omp" ]; then l=SYMLINK; elif [ -d "$HOME/.oh-omp" ]; then l=DIR; else l=ABSENT; fi
printf 'layout|%s\n' "$l"
echo "=== END STATE ==="
`)
	if r2.rc != 0 {
		t.Fatalf("the second macos-user launch failed (rc %d). If stderr names "+
			"install_home_overlay, read its message: the install refuses a symbolic link the "+
			"home layout did not lay on the way to a destination, a link at a destination in "+
			"the account home, and a directory that resolves outside the sandbox home and the "+
			"workspace sidecar — and on a real Mac that refusal would be a false one.\n"+
			"stdout:\n%s\nstderr:\n%s", r2.rc, r2.stdout, r2.stderr)
	}
	state := macosUserHomeProbeFields(t, r2.stdout, "STATE")
	for key, want := range map[string]string{
		"auth":    "omp sign-in",
		"session": "a session",
		// THE GENERATED CONFIG IS THE SESSION'S since omp declared a session home (839c23f6f;
		// docs/reference/per-session-profiles.md SP-D37): a session pass renders omp's surfaces into its own
		// directory, which the session names in PI_CODING_AGENT_DIR, and leaves the shared
		// ~/.oh-omp/agent copies alone (SP-D2). Every macos-user launch is a session pass, so the
		// shared models.yml this test once read is no longer written, and the test reads the
		// file where the launch says it is.
		"sessiondir": "SET",
		"generated":  "PRESENT",
		"skills":     "PRESENT",
		"briefing":   "PRESENT",
		// HOME IS THE WORKSPACE'S SIDECAR since slice 12a (MMP-D25), so omp's `scope: workspace`
		// state dir is a real directory in it, not the account home's link into the sidecar it
		// was before; a link here would mean the layout still treats HOME as the shared account
		// home. The Mac run of 2026-11-03 read the old SYMLINK premise as a failure.
		"layout": "DIR",
	} {
		if got := state[key]; got != want {
			t.Errorf("%s = %q after the second launch, want %q.\n"+
				"GONE for auth, session or generated is G36 itself: the overlay install replaced "+
				"~/.oh-omp/agent — the directory ABOVE its destinations — instead of only "+
				"~/.oh-omp/agent/skills and ~/.oh-omp/agent/AGENTS.md "+
				"(docs/reference/macos-user-home-tiers.md#the-overlay-replaces-its-destinations-and-nothing-else).",
				key, got, want)
		}
	}
	if t.Failed() {
		t.Logf("second launch stderr:\n%s", strings.TrimSpace(r2.stderr))
	}
}
