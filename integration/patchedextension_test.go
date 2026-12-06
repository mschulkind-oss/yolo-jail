package integration

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

// patchedextension_test.go is the container-level cell for a PATCHED EXTENSION
// (docs/reference/pi-extensions.md §8, delivery): a pack whose `files`
// contribution names an upstream and a `git format-patch --base` series in place of `from`, and an
// agent pack that owns the list entry naming the tree, delivered by fresh launches with nobody
// pinning anything. No agent is started (AGENTS.md: no agent tests); the jail runs bash, and the
// test reads files and the launch's own lines.
//
//  1. The first launch checks the upstream, replays the series onto the newest version it fits,
//     builds the tree in a sealed capture jail, admits it, and mounts a per-launch copy read-only at
//     `~/<into>`; the agent's list names it, the jail is handed the build, and the launch discloses
//     the extension and the build.
//     The contributing pack also declares a surface of its own for the agent, under the agent's
//     home directory and fed by a host read, as pack matt's pi `automode` surface is: the build
//     jail's seal drops the agent pack, so its boot renders no pack surface (PPX-D41), and the
//     user's own jail renders it.
//  2. A version the series does not fit is held: `yolo pack update` reports the conflict with the
//     git recipe that rebases the series (PF-D85); the next launch still mounts the previous build
//     and its line names what holds it; and the recipe, run as printed, stops at the same conflict
//     in a clone of the upstream.
//
// HERMETIC, like patchedfork_test.go, whose upstream fixture it shares: the upstream is a local git
// repository (git+file://). The fixture uses a private HOME-derived capture/pack store, linking
// only the run's explicitly shared children.

const (
	patchTreeAgentPack = "ptree-agent"
	patchTreeAgentBin  = "ptreeagent"
	patchTreeExtPack   = "ptree-ext"
	patchTreeName      = "ptree"
	patchTreeInto      = ".ptreeagent/ext/" + patchTreeName
	patchTreeAutomode  = ".ptreeagent/ext/automode/config.json"
)

func TestPatchedExtensionIsBuiltMountedReadOnlyAndHeldAtAConflict(t *testing.T) {
	requireJail(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	up := patchFixtureUpstream{t: t, dir: t.TempDir()}
	up.git("init", "-q", "-b", "main")
	base := up.release("1.0.0", "ten", "v1.0.0")

	// THE SERIES: one member, exported from a branch of the upstream with its base named.
	ext := t.TempDir()
	up.git("checkout", "-q", "-b", "series")
	body, err := os.ReadFile(filepath.Join(up.dir, "f.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(up.dir, "f.txt"), []byte(strings.Replace(string(body), "ten\n", "patched\n", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	up.git("commit", "-qam", "patch line ten")
	up.git("format-patch", "-q", "--base="+base, "-o", filepath.Join(ext, "patches"), "main..series")
	up.git("checkout", "-q", "main")
	up.git("branch", "-q", "-D", "series")
	v11 := up.release("1.1.0", "ten", "v1.1.0")

	writeManifest := func(dir, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "pack.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// THE OWNING AGENT PACK: a program (never run here) and the settings surface whose list names
	// the tree. Its installer exists only so the declaration is a whole one.
	agent := t.TempDir()
	if err := os.WriteFile(filepath.Join(agent, "install.sh"), []byte("#!/bin/bash\nexit 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Its home directory is its state, as pi's `~/.pi` is, and the tree lands inside it, as a pi
	// extension's does.
	writeManifest(agent, `{"name":"`+patchTreeAgentPack+`","contributes":[`+
		`{"kind":"program","bin":"`+patchTreeAgentBin+`","via":"installer","url":"file:///ctx/packs/`+patchTreeAgentPack+`/install.sh"},`+
		`{"kind":"state","at":".ptreeagent","scope":"workspace"},`+
		`{"kind":"config","config":[{"agent":"`+patchTreeAgentBin+`","name":"settings","codec":"json",`+
		`"path":"~/.ptreeagent/settings.json"}]}]}`)
	// THE CONTRIBUTING PACK: the patched extension, the list entry that makes the agent load it, and
	// a surface of its own for the agent, under the agent's home directory and fed by a host read.
	writeManifest(ext, `{"name":"`+patchTreeExtPack+`","contributes":[`+
		`{"kind":"files","into":"`+patchTreeInto+`","source":"git+file://`+up.dir+`?ref=main",`+
		`"patches":"patches","build":"true","produces":["f.txt"]},`+
		`{"kind":"config-list","surface":"`+patchTreeAgentBin+`/settings","path":"/packages",`+
		`"add":["~/`+patchTreeInto+`"]},`+
		`{"kind":"config","config":[{"agent":"`+patchTreeAgentBin+`","name":"automode","codec":"json",`+
		`"path":"~/`+patchTreeAutomode+`","readsHost":true,"managed":{"autoMode":true}}]}]}`)
	packHome(t, `{"packs": [{"source": "file://`+agent+`", "name": "`+patchTreeAgentPack+`"}, `+
		`{"source": "file://`+ext+`", "name": "`+patchTreeExtPack+`"}]}`)
	withPrivateFixtureYoloStore(t)

	state := filepath.Join(os.Getenv("HOME"), ".local", "share", "yolo-jail")
	store := filepath.Join(state, "captures", "auto")
	before := captureEntryNames(t, store)
	owner := patchTreeExtPack + "/" + patchTreeName
	record := (&packsrc.Store{Dir: filepath.Join(state, "packs")}).CheckRecordPath(owner)
	_ = os.Remove(record)
	t.Cleanup(func() {
		removeNewCaptureEntries(t, store, before, patchTreeName)
		_ = os.Remove(record)
	})

	// The jail's probe: the patched line, whether the tree can be written, what the jail was handed,
	// and the agent's settings as rendered.
	probe := `d="$HOME/` + patchTreeInto + `"
echo "LINE10=$(sed -n 10p "$d/f.txt")"
if touch "$d/.probe" 2>/dev/null; then echo TREE_WRITABLE; else echo TREE_READONLY; fi
echo "TREES=$YOLO_PATCHED_TREES"
echo "SETTINGS=$(tr -d ' \n' < "$HOME/.ptreeagent/settings.json")"
echo "AUTOMODE=$(tr -d ' \n' < "$HOME/` + patchTreeAutomode + `")"`
	launch := func(what string, opts ...runOption) string {
		t.Helper()
		r := runCommand(t, t.TempDir(), append(jailRunArgs(), "--", "bash", "-c", probe),
			append([]runOption{withoutFixtureProgramInstall(), withHostSemantics()}, opts...)...)
		out := r.combined()
		if r.rc != 0 {
			t.Fatalf("%s: rc %d\n%s", what, r.rc, out)
		}
		return out
	}

	// 1. THE FIRST LAUNCH builds and mounts the tree, read-only, where the agent's list names it.
	out := launch("the first launch")
	for _, w := range []string{
		"LINE10=patched",
		"TREE_READONLY",
		`"~/` + patchTreeInto + `"`,
		`AUTOMODE={"autoMode":true}`,
		"This launch uses these patched extensions:",
		"extension " + owner + ": ~/" + patchTreeInto + ", a patched extension of git+file://" + up.dir + "?ref=main + 1 patch",
		"built extension " + owner + ": v1.1.0 (" + v11[:8] + ") + 1 patch; this jail runs it",
	} {
		if !strings.Contains(out, w) {
			t.Errorf("the first launch lacks %q:\n%s", w, out)
		}
	}
	if !strings.Contains(out, "TREES=") || !strings.Contains(out[strings.Index(out, "TREES="):], owner) {
		t.Errorf("the jail was not handed the extension's build in YOLO_PATCHED_TREES:\n%s", out)
	}
	added := newCaptureEntries(t, store, before, patchTreeName)
	if live := liveCaptureEntries(t, store, added); len(live) != 1 || len(added) != 1 {
		t.Fatalf("the first launch added %d live tree entries, want one: %v", len(live), live)
	}
	receipts, receiptIdentity := buildReceiptSnapshot(t, store, added[0])
	if receipts[0].Bin != patchTreeName || receipts[0].Fork != owner || receipts[0].Series == "" || receipts[0].Revision != v11 {
		t.Fatalf("the first tree build receipt does not identify its executed patch build: %+v", receipts[0])
	}
	t.Logf("tree build execution receipt: count=1 key=%s digest=%s revision=%s series=%s",
		receipts[0].Key, receipts[0].Digest, receipts[0].Revision, receipts[0].Series)
	if got := newCaptureEntries(t, store, before, patchTreeAgentBin); len(got) != 0 {
		t.Fatalf("the owning installer's disabled auto-capture added entries: %v", got)
	}
	userConfig := filepath.Join(os.Getenv("HOME"), ".config", "yolo-jail", "config.jsonc")
	if data, err := os.ReadFile(packsrc.ForkLockPath(userConfig)); err == nil && strings.Contains(string(data), owner) {
		t.Errorf("a patched extension was pinned in the fork lock:\n%s", data)
	}

	// 2. A VERSION THE SERIES DOES NOT FIT is FATAL (docs/reference/patched-forks.md PF-D81): the update
	// FAILS with the conflict's error, whose Repair recipe rebases onto the conflicting commit, and
	// builds no older fit or base; the next launch refuses before its jail starts, its error block
	// naming the rebase and the bypass that mounts the previous build; with that bypass the jail
	// mounts it, held.
	v12 := up.release("1.2.0", "upstream-ten", "v1.2.0")
	updRun := runCommand(t, t.TempDir(), []string{"pack", "update"}, withHostSemantics())
	upd := updRun.combined()
	heldStep := "yolo pack status` prints the git commands that rebase it"
	if updRun.rc == 0 || !hasPatchFailureBlock(upd, owner, "v1.2.0", v12, "f.txt") {
		t.Fatalf("yolo pack update did not fail on the conflict at v1.2.0 with its rebase: rc %d\n%s", updRun.rc, upd)
	}
	refused := runCommand(t, t.TempDir(), append(jailRunArgs(), "--", "bash", "-c", probe),
		withoutFixtureProgramInstall(), withHostSemantics())
	if refused.rc == 0 || strings.Contains(refused.combined(), "LINE10=") ||
		!strings.Contains(refused.combined(), "ERROR: extension "+owner+": patch series does not apply to upstream v1.2.0") ||
		!strings.Contains(refused.combined(), "\nStart anyway:\n  YOLO_ALLOW_PATCH_FAILURES="+owner+" yolo ") {
		t.Fatalf("the launch after v1.2.0 was not refused with its error block: rc %d\n%s", refused.rc, refused.combined())
	}
	out = launch("the bypassed launch after v1.2.0", withEnv("YOLO_ALLOW_PATCH_FAILURES=1"))
	if !strings.Contains(out, "LINE10=patched") || !strings.Contains(out, "TREE_READONLY") {
		t.Fatalf("the held launch does not mount the previous build:\n%s", out)
	}
	if want := "held at v1.1.0 (" + v11[:8] + "): upstream v1.2.0 (" + v12[:8] + ") does not take " +
		"0001-patch-line-ten.patch — `" + heldStep; !strings.Contains(out, want) {
		t.Errorf("the held launch's extension line lacks %q:\n%s", want, out)
	}
	if got := newCaptureEntries(t, store, before, patchTreeName); len(got) != 1 || got[0] != receipts[0].Key {
		t.Fatalf("the held launch changed the built tree entry identity: %v, original %s", got, receipts[0].Key)
	}
	heldReceipts, heldIdentity := buildReceiptSnapshot(t, store, receipts[0].Key)
	if !bytes.Equal(heldIdentity, receiptIdentity) || heldReceipts[0] != receipts[0] {
		t.Errorf("the held launch changed the build receipt identity/count: before=%+v after=%+v", receipts, heldReceipts)
	}
	t.Logf("held build identity unchanged: key=%s build-receipt-count=%d", heldReceipts[0].Key, len(heldReceipts))
	if got := newCaptureEntries(t, store, before, patchTreeAgentBin); len(got) != 0 {
		t.Errorf("the held launch captured the owning installer despite both fixture suppression dials: %v", got)
	}
	// The error's own Repair recipe, its clone, apply and rebase run as printed, stops at the same
	// conflict, mid-rebase in the clone it made.
	var recipe []string
	for _, line := range strings.Split(upd, "\n") {
		if c, ok := strings.CutPrefix(line, "    git "); ok {
			recipe = append(recipe, "git "+c)
		}
	}
	if len(recipe) < 3 || recipe[2] != "git rebase "+v12 {
		t.Fatalf("the update's Repair recipe is %q, want the clone, the apply and the rebase onto %s", recipe, v12)
	}
	work := t.TempDir()
	cmd := exec.Command("bash", "-c", strings.Join(recipe[:3], " && "))
	cmd.Dir = work
	cmd.Env = append(packsrc.CleanGitEnv(os.Environ()), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_EDITOR=true", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
	said, err := cmd.CombinedOutput()
	clone := filepath.Join(work, strings.ReplaceAll(owner, "/", "-")+"-rebase")
	if fi, statErr := os.Stat(filepath.Join(clone, ".git", "rebase-merge")); err == nil || statErr != nil || !fi.IsDir() {
		t.Errorf("the conflict's own Repair recipe did not stop mid-rebase in %s (%v):\n%s", clone, err, said)
	}
}
