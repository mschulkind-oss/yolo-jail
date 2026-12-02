package ghbroker

import (
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestScopedOperationHolderAndRevalidation(t *testing.T) {
	b, jail, _ := scopedReadFixture(t, "packs = [\"github\"]\n[allow.github]\non_request = [\"read\"]\n", "ask")

	writeReq := brokerstore.Request{
		Jail:        jail,
		Start:       b.startID,
		Workspace:   b.workspace,
		LaunchID:    b.authority.scope.LaunchID,
		Argv:        []string{"pr", "comment", "--body=hi", "--repo=o/r", "17"},
		Repo:        "o/r",
		Set:         SetReadWrite,
		Policy:      brokerstore.Policy{Window: 15 * time.Minute, MaxWindow: 12 * time.Hour, Uses: 1},
		StdinDigest: "abc",
		CallWrites: []brokerstore.CallWrite{{
			Cell:  "comment_prs",
			Chain: storeRepoChain("o/r"),
			Role:  brokerstore.RoleWithheldWrite,
		}},
	}
	if _, err := b.authority.Revalidate(writeReq); err != nil {
		t.Fatalf("scoped write Revalidate failed: %v", err)
	}

	readReq := brokerstore.Request{
		Jail:        jail,
		Start:       b.startID,
		Workspace:   b.workspace,
		LaunchID:    b.authority.scope.LaunchID,
		Argv:        []string{"pr", "view", "--repo=o/r", "17"},
		Repo:        "o/r",
		Set:         SetReadOnly,
		Policy:      brokerstore.Policy{Window: 15 * time.Minute, MaxWindow: 12 * time.Hour, Uses: 1},
		StdinDigest: "abc",
		CallReads:   []brokerstore.CallRead{{Cell: "", Chain: storeRepoChain("o/r")}},
	}
	if _, err := b.authority.Revalidate(readReq); err != nil {
		t.Fatalf("scoped read Revalidate failed: %v", err)
	}

	// Context identity is still refused on GitHub.
	withCtx := writeReq
	withCtx.ContextName = "prod"
	withCtx.ContextDigest = strings.Repeat("a", 64)
	if _, err := b.authority.Revalidate(withCtx); err == nil {
		t.Fatal("expected context-bound request to be refused on GitHub")
	}

	// Wrong holder / start is refused.
	wrongStart := writeReq
	wrongStart.Start = "other-start"
	if _, err := b.authority.Revalidate(wrongStart); err == nil {
		t.Fatal("expected wrong start to be refused")
	}
	wrongJail := writeReq
	wrongJail.Jail = paths.JailShortHash("other-container")
	if _, err := b.authority.Revalidate(wrongJail); err == nil {
		t.Fatal("expected wrong jail to be refused")
	}
}
