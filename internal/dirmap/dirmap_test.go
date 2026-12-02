package dirmap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func evalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	return dir
}

func piTestDecls(notch Notch, hostMgmt string) Decls {
	d := Decls{
		Notch:          notch,
		HostManagement: hostMgmt,
		Roots: []RootDecl{
			{
				Pack:            "pi",
				At:              ".pi",
				IsDir:           true,
				MeasuredAgainst: "pi 0.99.2",
				Entries: []EntryDecl{
					{Pack: "pi", Pattern: "agent/", IsDir: true, RelocatedBy: []string{"PI_CODING_AGENT_DIR"}},
					{Pack: "pi", Pattern: "agent/settings.json", Class: ClassYours},
					{Pack: "pi", Pattern: "agent/auth.json", Class: ClassState},
					{Pack: "pi", Pattern: "agent/models-store.json", Class: ClassCache},
					{Pack: "pi", Pattern: "agent/npm/", IsDir: true, Class: ClassCache},
					{Pack: "pi", Pattern: "agent/sessions/", IsDir: true, Class: ClassState},
					{Pack: "pi", Pattern: "agent/AGENTS.md", Class: ClassYours},
					{Pack: "pi", Pattern: "agent/AGENTS.override.md", Class: ClassYours, Shadows: "agent/AGENTS.md"},
					{Pack: "pi", Pattern: "agent/APPEND_SYSTEM.md", Class: ClassYours},
					{Pack: "pi", Pattern: "agent/extensions/", IsDir: true, Executes: true},
					{Pack: "pi", Pattern: "agent/*.lock/", IsDir: true, Class: ClassState, Transient: true},
				},
			},
		},
		Composed:           map[string]ComposedInfo{},
		Laid:               map[string]LaidInfo{},
		Retired:            map[string]RetiredInfo{},
		DerivedCredentials: map[string]string{".pi/agent/auth.json": "shared_credentials hook (pi)"},
		Merged:             map[string]string{},
	}
	if notch != NotchHost || hostMgmt != "none" {
		mode := "stateful"
		if notch == NotchHost && hostMgmt == "assert" {
			mode = "rmw"
		}
		d.Composed[".pi/agent/settings.json"] = ComposedInfo{
			Pack:   "pi",
			Kind:   packdecl.KindConfig,
			Source: "pi/settings",
			Mode:   mode,
		}
		d.Composed[".pi/agent/AGENTS.md"] = ComposedInfo{
			Pack:   "pi",
			Kind:   packdecl.KindBriefing,
			Source: "briefing (pi)",
		}
	}
	if notch != NotchHost {
		d.Laid[".pi/agent/auth.json"] = LaidInfo{
			Pack:        "pi",
			Source:      "shared_credentials hook (pi)",
			ExactTarget: "../../.pi-shared-credentials/auth.json",
			OutsideRoot: true,
		}
	}
	return d
}

func TestEvaluateIncidentDanglingLinksAndPartialMove(t *testing.T) {
	home := evalTempDir(t)
	agentDir := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dotfiles := filepath.Join(home, ".dotfiles", "pi")
	// All three links point into deleted ~/.dotfiles/pi.
	for _, name := range []string{"settings.json", "models-store.json", "npm"} {
		if err := os.Symlink(filepath.Join(dotfiles, name), filepath.Join(agentDir, name)); err != nil {
			t.Fatal(err)
		}
	}

	rep := Evaluate(piTestDecls(NotchHost, "assert"), Options{Home: home})
	if len(rep.Roots) != 1 {
		t.Fatalf("got %d roots, want 1", len(rep.Roots))
	}
	dangling := map[string]bool{}
	for _, f := range rep.Roots[0].Findings {
		if f.Kind == FindingDanglingLink {
			dangling[f.RelPath] = true
		}
	}
	for _, want := range []string{"agent/settings.json", "agent/models-store.json", "agent/npm"} {
		if !dangling[want] {
			t.Errorf("missing dangling_link finding for %s; got %+v", want, rep.Roots[0].Findings)
		}
	}

	// Partial move: restore ~/.dotfiles/pi as an empty directory (AM-D5).
	// npm and models-store.json MUST still be dangling links.
	// settings.json is exempt while host apply composes it (HC-D4).
	if err := os.MkdirAll(dotfiles, 0o755); err != nil {
		t.Fatal(err)
	}
	rep2 := Evaluate(piTestDecls(NotchHost, "assert"), Options{Home: home})
	dangling2 := map[string]bool{}
	for _, f := range rep2.Roots[0].Findings {
		if f.Kind == FindingDanglingLink {
			dangling2[f.RelPath] = true
		}
	}
	if dangling2["agent/settings.json"] {
		t.Errorf("settings.json should be exempt when composed at host and target parent exists (HC-D4)")
	}
	for _, want := range []string{"agent/models-store.json", "agent/npm"} {
		if !dangling2[want] {
			t.Errorf("partial move must still report %s as dangling link; got %+v", want, rep2.Roots[0].Findings)
		}
	}

	// Under host_management: none, settings.json is NOT composed, so all three are dangling.
	repNone := Evaluate(piTestDecls(NotchHost, "none"), Options{Home: home})
	danglingNone := map[string]bool{}
	for _, f := range repNone.Roots[0].Findings {
		if f.Kind == FindingDanglingLink {
			danglingNone[f.RelPath] = true
		}
	}
	if !danglingNone["agent/settings.json"] {
		t.Errorf("under host_management: none, settings.json must not be exempt")
	}
}

func TestEvaluateWrongTypeShadowExecutesTransientAndLaid(t *testing.T) {
	home := evalTempDir(t)
	agentDir := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(filepath.Join(agentDir, "extensions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(agentDir, "mantle"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(agentDir, "auth.json.lock"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Wrong type: link at npm -> regular file.
	regFile := filepath.Join(home, "not-a-dir")
	if err := os.WriteFile(regFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(regFile, filepath.Join(agentDir, "npm")); err != nil {
		t.Fatal(err)
	}
	// Shadow: AGENTS.override.md.
	if err := os.WriteFile(filepath.Join(agentDir, "AGENTS.override.md"), []byte("override"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Unexplained file in executes dir.
	if err := os.WriteFile(filepath.Join(agentDir, "extensions", "planted.js"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 0-byte APPEND_SYSTEM.md -> yours, not a finding.
	if err := os.WriteFile(filepath.Join(agentDir, "APPEND_SYSTEM.md"), nil, 0o700); err != nil {
		t.Fatal(err)
	}
	// Laid auth.json link that dangles by design -> laid, NOT a dangling finding!
	if err := os.Symlink("../../.pi-shared-credentials/auth.json", filepath.Join(agentDir, "auth.json")); err != nil {
		t.Fatal(err)
	}

	rep := Evaluate(piTestDecls(NotchJail, ""), Options{Home: home})
	rr := rep.Roots[0]

	var gotWrongType, gotShadow, gotMantle, gotExecutes, gotDanglingAuth, gotLock bool
	for _, f := range rr.Findings {
		switch {
		case f.Kind == FindingWrongType && f.RelPath == "agent/npm":
			gotWrongType = true
		case f.Kind == FindingShadow && f.RelPath == "agent/AGENTS.override.md":
			gotShadow = true
		case f.Kind == FindingUnexplained && f.RelPath == "agent/mantle/":
			gotMantle = true
		case f.Kind == FindingUnexplained && f.RelPath == "agent/extensions/planted.js" && f.Executes && strings.Contains(f.Message, "runs at every pi start"):
			gotExecutes = true
		case f.Kind == FindingDanglingLink && f.RelPath == "agent/auth.json":
			gotDanglingAuth = true
		case strings.Contains(f.RelPath, "auth.json.lock"):
			gotLock = true
		}
	}
	if !gotWrongType {
		t.Errorf("expected wrong_type on agent/npm; findings = %+v", rr.Findings)
	}
	if !gotShadow {
		t.Errorf("expected shadow on agent/AGENTS.override.md; findings = %+v", rr.Findings)
	}
	if !gotMantle {
		t.Errorf("expected unexplained on agent/mantle/; findings = %+v", rr.Findings)
	}
	if !gotExecutes {
		t.Errorf("expected executes unexplained on agent/extensions/planted.js; findings = %+v", rr.Findings)
	}
	if gotDanglingAuth {
		t.Errorf("laid auth.json link must not be reported as dangling")
	}
	if gotLock {
		t.Errorf("transient lock directory must not be reported as a finding")
	}
	if len(rr.Wipe.LaidWarnings) == 0 {
		t.Errorf("expected laid 'never follow' warning in wipe summary for auth.json")
	}
	if !rr.Wipe.HasTransient {
		t.Errorf("expected HasTransient=true in wipe summary")
	}
}

func TestEvaluateRelocatedByUserVsYoloSetDerivedRoot(t *testing.T) {
	home := evalTempDir(t)
	if err := os.MkdirAll(filepath.Join(home, ".pi", "agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	custom := filepath.Join(home, "custom-pi-agent")
	if err := os.MkdirAll(custom, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(custom, "stray.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	// User sets PI_CODING_AGENT_DIR -> relocated finding, entry not walked.
	repUser := Evaluate(piTestDecls(NotchHost, "assert"), Options{
		Home: home,
		Env:  map[string]string{"PI_CODING_AGENT_DIR": custom},
	})
	foundReloc := false
	for _, f := range repUser.Roots[0].Findings {
		if f.Kind == FindingRelocated && f.Variable == "PI_CODING_AGENT_DIR" {
			foundReloc = true
		}
	}
	if !foundReloc {
		t.Fatalf("expected relocated finding for user-set PI_CODING_AGENT_DIR, got %+v", repUser.Roots[0].Findings)
	}

	// Yolo sets PI_CODING_AGENT_DIR -> NO relocated finding; custom evaluated as a derived root (AM-D6, AM-D13).
	repYolo := Evaluate(piTestDecls(NotchJail, ""), Options{
		Home:       home,
		Env:        map[string]string{"PI_CODING_AGENT_DIR": custom},
		YoloSetEnv: map[string]bool{"PI_CODING_AGENT_DIR": true},
	})
	for _, f := range repYolo.Roots[0].Findings {
		if f.Kind == FindingRelocated {
			t.Fatalf("yolo-set PI_CODING_AGENT_DIR must not produce a relocated finding: %+v", f)
		}
	}
	if len(repYolo.Roots) != 2 || !repYolo.Roots[1].DerivedRoot {
		t.Fatalf("expected derived root to be evaluated, got %+v", repYolo.Roots)
	}
	foundStray := false
	for _, f := range repYolo.Roots[1].Findings {
		if f.Kind == FindingUnexplained && f.RelPath == "stray.txt" {
			foundStray = true
		}
	}
	if !foundStray {
		t.Fatalf("expected stray.txt unexplained in derived root, got %+v", repYolo.Roots[1].Findings)
	}
}

func TestSeenRecordFirstRunAndPrintWhenNew(t *testing.T) {
	home := evalTempDir(t)
	agentDir := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "one.txt"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "missing"), filepath.Join(agentDir, "models-store.json")); err != nil {
		t.Fatal(err)
	}
	seenPath := filepath.Join(home, "host-dirmap-seen.json")

	// First run: summarizes unexplained, itemizes dangling link, saves seen record.
	rep := Evaluate(piTestDecls(NotchHost, "assert"), Options{Home: home})
	sr1 := LoadSeenRecord(seenPath)
	if !sr1.FirstRun {
		t.Fatalf("expected FirstRun=true")
	}
	vis1 := FilterWithSeen(rep, sr1)
	if len(vis1) != 1 || vis1[0].FirstRunUnexpCount != 1 || len(vis1[0].Structural) != 1 {
		t.Fatalf("first run visible = %+v", vis1)
	}
	if err := sr1.Save(); err != nil {
		t.Fatal(err)
	}

	// Second run: unexplained is now seen (not printed), dangling link STILL prints!
	sr2 := LoadSeenRecord(seenPath)
	if sr2.FirstRun {
		t.Fatalf("expected FirstRun=false on second load")
	}
	vis2 := FilterWithSeen(rep, sr2)
	if len(vis2) != 1 || len(vis2[0].NewUnexplained) != 0 || len(vis2[0].Structural) != 1 {
		t.Fatalf("second run visible = %+v", vis2)
	}

	// Drop a new unknown file -> prints once, then not on the run after.
	if err := os.WriteFile(filepath.Join(agentDir, "two.txt"), []byte("2"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep3 := Evaluate(piTestDecls(NotchHost, "assert"), Options{Home: home})
	vis3 := FilterWithSeen(rep3, sr2)
	if len(vis3) != 1 || len(vis3[0].NewUnexplained) != 1 || vis3[0].NewUnexplained[0].RelPath != "agent/two.txt" {
		t.Fatalf("third run visible = %+v", vis3)
	}
	if err := sr2.Save(); err != nil {
		t.Fatal(err)
	}

	sr4 := LoadSeenRecord(seenPath)
	vis4 := FilterWithSeen(rep3, sr4)
	if len(vis4) != 1 || len(vis4[0].NewUnexplained) != 0 {
		t.Fatalf("fourth run should not repeat two.txt: %+v", vis4)
	}
}

func TestFromPacksCrossPackAddsToConflictAndRootCollision(t *testing.T) {
	owner := &packload.Pack{
		Name: "pi",
		Decl: &packdecl.Manifest{
			Contributes: []packdecl.Contribution{
				{
					Kind: packdecl.KindDirectory,
					At:   ".pi",
					DirectoryEntries: map[string]packdecl.DirectoryEntry{
						"agent/settings.json": {Class: packdecl.DirectoryClassYours},
					},
				},
			},
		},
	}
	addon := &packload.Pack{
		Name: "subagents-pack",
		Decl: &packdecl.Manifest{
			Contributes: []packdecl.Contribution{
				{
					Kind:   packdecl.KindDirectory,
					AddsTo: ".pi",
					DirectoryEntries: map[string]packdecl.DirectoryEntry{
						"agent/run-history.jsonl": {Class: packdecl.DirectoryClassState},
						"agent/settings.json":     {Class: packdecl.DirectoryClassCache}, // conflicts with owner!
					},
				},
			},
		},
	}
	d := FromPacks([]*packload.Pack{owner, addon}, NotchHost, "assert")
	if len(d.Roots) != 1 {
		t.Fatalf("got %d roots, want 1", len(d.Roots))
	}
	if len(d.Roots[0].Conflicts) != 1 || d.Roots[0].Conflicts[0].Path != "agent/settings.json" {
		t.Fatalf("expected conflict on agent/settings.json, got %+v", d.Roots[0].Conflicts)
	}

	// Root collision: two packs claiming .pi -> skipped with RootCollisions warning, not fatal.
	rival := &packload.Pack{
		Name: "rival-pi",
		Decl: &packdecl.Manifest{
			Contributes: []packdecl.Contribution{
				{Kind: packdecl.KindDirectory, At: ".pi", DirectoryEntries: map[string]packdecl.DirectoryEntry{"a": {Class: packdecl.DirectoryClassYours}}},
			},
		},
	}
	dCol := FromPacks([]*packload.Pack{owner, rival}, NotchHost, "assert")
	if len(dCol.Roots) != 0 || len(dCol.RootCollisions) != 1 {
		t.Fatalf("expected colliding root skipped with 1 collision, got roots=%d collisions=%+v", len(dCol.Roots), dCol.RootCollisions)
	}
}

func TestEvaluateDeadlineOverrun(t *testing.T) {
	home := evalTempDir(t)
	if err := os.MkdirAll(filepath.Join(home, ".pi", "agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	calls := 0
	rep := Evaluate(piTestDecls(NotchHost, "assert"), Options{
		Home:     home,
		Deadline: base.Add(250 * time.Millisecond),
		Now: func() time.Time {
			calls++
			if calls > 1 {
				return base.Add(500 * time.Millisecond)
			}
			return base
		},
	})
	if !rep.TimedOut {
		t.Fatalf("expected TimedOut=true when clock exceeds deadline")
	}
}
