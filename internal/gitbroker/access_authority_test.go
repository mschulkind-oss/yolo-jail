package gitbroker

import (
	"context"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// A user config the authority read cannot parse withholds standing authority. The readout must
// say so, and name the next step, rather than print the scope as if it still applied.
func TestGitAccessStatusReportsWithheldAuthority(t *testing.T) {
	f := newFixture(t, "")
	writeUserConfig(t, "{ this is not valid config")
	status, err := f.broker.accessStatus(context.Background(), paths.HostServicesDirName(holderJail(f.broker.bound)))
	if err != nil {
		t.Fatal(err)
	}
	if status.AuthorityError == "" {
		t.Fatalf("withheld authority reported no authority_error: %+v", status)
	}
	if !strings.Contains(status.Next, "yolo check") {
		t.Fatalf("withheld authority names no next step: %q", status.Next)
	}
}

// A readable user config reports no authority error and keeps the readout's own next step.
func TestGitAccessStatusHasNoAuthorityErrorWhenAuthorityReads(t *testing.T) {
	f := newFixture(t, "")
	status, err := f.broker.accessStatus(context.Background(), paths.HostServicesDirName(holderJail(f.broker.bound)))
	if err != nil {
		t.Fatal(err)
	}
	if status.AuthorityError != "" || len(status.AuthorityWarnings) != 0 {
		t.Fatalf("readable authority reported a problem: error=%q warnings=%v", status.AuthorityError, status.AuthorityWarnings)
	}
	if strings.Contains(status.Next, "yolo check") {
		t.Fatalf("readable authority names a withheld-authority step: %q", status.Next)
	}
}

// A repository named by more than one remote is listed once, in the order first seen.
func TestGitAccessStatusListsEachRepositoryOnce(t *testing.T) {
	f := newFixture(t, "")
	const other = "git@fixture.test:o/other.git"
	f.setScope(origin, other, origin, other)
	status, err := f.broker.accessStatus(context.Background(), paths.HostServicesDirName(holderJail(f.broker.bound)))
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Repositories) != 2 || !strings.Contains(status.Repositories[0], "fixture.test/o/r") || !strings.Contains(status.Repositories[1], "fixture.test/o/other") {
		t.Fatalf("repositories not deduplicated in first-seen order: %v", status.Repositories)
	}
}
