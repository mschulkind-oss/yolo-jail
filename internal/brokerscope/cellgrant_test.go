package brokerscope

import "testing"

func TestCellGrantValidationAndRoundTrip(t *testing.T) {
	valid := []struct {
		g    Grant
		want string
	}{
		{Grant{Kind: KindCell, Repo: "github.com/o/r", Cell: "working_set.merge_prs", Value: "true"}, "cell github.com/o/r working_set.merge_prs=true"},
		{Grant{Kind: KindCell, Repo: "github.com/o/r", Cell: "all.comment_issues", Value: "ask"}, "cell github.com/o/r all.comment_issues=ask"},
		{Grant{Kind: KindCell, Repo: "github.com/o/r", Cell: "all.approve_prs", Value: "false"}, "cell github.com/o/r all.approve_prs=false"},
		{Grant{Kind: KindCell, Repo: "github.com/o/*", Cell: "all.merge_prs", Value: "true", RepoPattern: true}, "cell pattern:github.com/o/* all.merge_prs=true"},
	}
	for _, tc := range valid {
		if !ValidGrant(tc.g) {
			t.Errorf("ValidGrant(%+v) = false, want true", tc.g)
			continue
		}
		if got := tc.g.String(); got != tc.want {
			t.Errorf("String() = %q, want %q", got, tc.want)
		}
		back, ok := ParseGrant(tc.g.String())
		if !ok || back != tc.g {
			t.Errorf("ParseGrant(%q) = (%+v, %v), want (%+v, true)", tc.g.String(), back, ok, tc.g)
		}
	}
	if GrantTakesName(KindCell) {
		t.Fatal("GrantTakesName(KindCell) = true, want false")
	}

	invalid := []Grant{
		{Kind: KindCell, Repo: "github.com/o/r", Cell: "", Value: "true"},
		{Kind: KindCell, Repo: "github.com/o/r", Cell: "merge_prs", Value: "true"},
		{Kind: KindCell, Repo: "github.com/o/r", Cell: "other.merge_prs", Value: "true"},
		{Kind: KindCell, Repo: "github.com/o/r", Cell: "working_set.merge_prs", Value: "maybe"},
		{Kind: KindCell, Repo: "github.com/o/r", Cell: "working_set.merge_prs", Value: ""},
		{Kind: KindCell, Repo: "github.com/o/r", Cell: "working_set.merge_prs", Value: "true", Branch: "main"},
		{Kind: KindRead, Repo: "github.com/o/r", Cell: "working_set.merge_prs", Value: "true"},
	}
	for _, g := range invalid {
		if ValidGrant(g) {
			t.Errorf("ValidGrant(%+v) = true, want false", g)
		}
	}
	for _, s := range []string{"cell github.com/o/r working_set.merge_prs", "cell github.com/o/r working_set.merge_prs=maybe", "cell github.com/o/r merge_prs=true"} {
		if _, ok := ParseGrant(s); ok {
			t.Errorf("ParseGrant(%q) = true, want false", s)
		}
	}
}
