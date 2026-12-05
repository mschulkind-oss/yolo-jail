package run

import (
	"strings"
	"testing"

	officialpacks "github.com/mschulkind-oss/yolo-jail/packs"
)

// TestNoShippedPackOffersTheRemovedApproveFlags: `yolo approve --add` and `--remember` are
// removed (git-broker.md GB-D28, github-write-scopes.md OQ-GW2), and the CLI refuses both. The
// text the git and github packs ship into every jail, their briefings, their skills and the github-broker's
// loophole description, must not tell an agent to relay either to the human.
func TestNoShippedPackOffersTheRemovedApproveFlags(t *testing.T) {
	for _, file := range []string{
		"git/briefing/git.md",
		"git/skills/yolo-git/SKILL.md",
		"github/briefing/gh.md",
		"github/skills/yolo-gh/SKILL.md",
		"github/loopholes/github-broker/loophole.toml",
		"github/README.md",
	} {
		b, err := officialpacks.FS.ReadFile(file)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for _, removed := range []string{"--add", "--remember"} {
			if strings.Contains(string(b), removed) {
				t.Errorf("%s still offers the removed `yolo approve %s`", file, removed)
			}
		}
	}
}

// TestYoloGitSkillPointsToTheStandingCheckBeforePushOrRequest: the shipped yolo-git skill
// sends an agent to `yolo access --json git` before `yolo access -- git push` or `yolo request`.
func TestYoloGitSkillPointsToTheStandingCheckBeforePushOrRequest(t *testing.T) {
	b, err := officialpacks.FS.ReadFile("git/skills/yolo-git/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	check := strings.Index(text, "yolo access --json git")
	if check < 0 {
		t.Fatal("the yolo-git skill does not name `yolo access --json git`")
	}
	for _, later := range []string{"yolo access --json -- git push", "yolo request"} {
		i := strings.Index(text, later)
		if i < 0 {
			t.Fatalf("the yolo-git skill does not mention %q", later)
		}
		if check > i {
			t.Errorf("the skill names %q before the standing check `yolo access --json git`", later)
		}
	}
}
