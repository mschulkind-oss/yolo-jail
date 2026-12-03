package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/ioprio"
	officialpacks "github.com/mschulkind-oss/yolo-jail/packs"
)

// THE GITHUB PACK TELLS EVERY AGENT HOW `gh` BEHAVES IN A JAIL (docs/design/boundary-broker.md
// BB-D68), so an agent does not learn each rule by failing once: `gh` is a forwarder at
// ~/.yolo/bin/block/gh and not a blocker, filters work, an in-scope write waits for one exact
// host Allow-once decision, raw GraphQL is refused while gh's own commands work, and a branch
// with a slash goes into a `gh api` path. Since the briefing diet (docs/reference/agent-briefings.md
// BD-D2) the manual is the pack's `yolo-gh` skill and the briefing is a pointer naming it.
// Driven through the production staging, briefing and skills paths, so deleting either file or
// the contribution that delivers it fails here.
func TestTheGitHubPackBriefsEveryAgentOnGHInTheJail(t *testing.T) {
	shipped, err := officialpacks.FS.ReadFile("github/skills/yolo-gh/SKILL.md")
	if err != nil {
		t.Fatalf("the github pack ships no yolo-gh skill: %v", err)
	}
	prose := string(shipped)
	flat := strings.Join(strings.Fields(prose), " ")
	for _, want := range []string{
		"`gh` here is `~/.yolo/bin/block/gh`, the github pack's forwarder, not a blocker.",
		"`--jq` and `--template` work as in `gh`",
		"files a pending request, waits briefly for the host",
		"exact host approval",
		"joins this workspace's **working set**",
		// The working set's shipped cells (github-write-scopes.md GW-D42, GW-D56): comments and
		// edits run, an approval, a merge and a DELETE ask.
		"An approval (`gh pr review --approve`, or a review `event=APPROVE`) and a merge always ask;",
		"and any `DELETE`.",
		"`--for 15m` for that kind of write on it for a time, and, for a creation, the project request then `yolo config apply`.",
		"The human runs these directly on the host, not through `yolo host-run`.",
		"start `yolo wait <id>` in the background",
		"A configured `on_request` hook is optional; its output is never consent.",
		"Raw `gh api graphql` is always refused; `gh`'s own commands",
		"`repos/OWNER/REPO/branches/MS%2Fmain`",
		"`gh auth status` names the login",
		// The workspace entry (docs/reference/workspace-widening.md WW-D6): where to add a
		// repository, that the user approves it with `yolo config apply`, and that nothing changes
		// before then.
		"A repository this workspace has no remote for stays out of scope until the user approves it.",
		"Run `yolo request repos <alias> github.com/OWNER/REPO`, which writes this project's config",
		"ask the user to run the same command on the host, in this workspace",
		"Then run `yolo config check`, and ask the user to run `yolo config apply` on the host, in this workspace, and answer y to the repository-scope prompt.",
		"In a jail started by this yolo, the running broker takes the repository at its next call; an older one needs a restart. Nothing changes before that y.",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("the yolo-gh skill lacks %q:\n%s", want, prose)
		}
	}
	// The retired route: the repository-scope check is `yolo config check` (config only), not the
	// shape check `yolo check --no-build`, which skips no readiness section the agent needs here.
	for _, gone := range []string{"Then run `yolo check --no-build`, and ask the user"} {
		if strings.Contains(flat, gone) {
			t.Errorf("the yolo-gh skill still names the retired route %q:\n%s", gone, prose)
		}
	}

	home := packHome(t)
	writeUserPacks(t, home, `["claude", "pi", "github"]`)
	pinLauncherInJail(t, false)
	emptyLoopholeDirs(t)
	o := goldenOptions(t.TempDir(), home)
	o.Stdout, o.Stderr = discardBuf(), discardBuf()
	_, packs, proses, err := o.stagePacks("yolo-ws-abcd1234")
	if err != nil {
		t.Fatalf("stagePacks: %v", err)
	}
	cfg, _ := persistenceFixture(t, "")
	o.ensureDurableDir("podman", cfg)
	staging, err := o.refreshJailBriefings("yolo-ws-abcd1234", cfg, "podman",
		stagedPacks{packs: packs, briefings: proses}, ioprio.Normal)
	if err != nil {
		t.Fatalf("refreshJailBriefings: %v", err)
	}
	pointer, err := officialpacks.FS.ReadFile("github/briefing/gh.md")
	if err != nil {
		t.Fatalf("the github pack ships no briefing: %v", err)
	}
	if !strings.Contains(string(pointer), "**yolo-gh** skill") {
		t.Errorf("the github briefing does not name the yolo-gh skill:\n%s", pointer)
	}
	// Broadcast: every agent's briefing carries the pointer once, and none carries the manual.
	for _, dest := range []string{".claude/CLAUDE.md", ".pi/agent/AGENTS.md"} {
		raw, err := os.ReadFile(filepath.Join(staging, briefingStagingName(dest)))
		if err != nil {
			t.Fatalf("no %s briefing written: %v", dest, err)
		}
		if n := strings.Count(string(raw), strings.TrimRight(string(pointer), "\n")); n != 1 {
			t.Errorf("%s carries the github pointer %d times, want 1:\n%s", dest, n, raw)
		}
		if strings.Contains(string(raw), "`gh` here is `~/.yolo/bin/block/gh`") {
			t.Errorf("%s still carries the gh manual; it belongs in the yolo-gh skill:\n%s", dest, raw)
		}
	}
	// And every agent's skills directory holds the skill the pointer names.
	_, targets, skillStaging := stageSkillTargets(t, "yolo-ws-abcd1235")
	for _, dest := range []string{".claude/skills", ".pi/agent/skills"} {
		names, ok := stagedFor(t, targets, skillStaging, dest)
		if !ok || !hasName(names, "yolo-gh") {
			t.Errorf("%s staged %v (target %v), want the yolo-gh skill", dest, names, ok)
		}
	}
}
