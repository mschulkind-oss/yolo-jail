package packsrc

import "testing"

// PrimeGitVersion's answer is the one GitVersion gives, with no git run: PATH holds no git here,
// so asking it would fail.
func TestPrimeGitVersionIsTheAnswerGitVersionGives(t *testing.T) {
	prev, had := gitVersions.Load(storeGit())
	t.Cleanup(func() {
		if had {
			gitVersions.Store(storeGit(), prev)
		} else {
			gitVersions.Delete(storeGit())
		}
	})
	t.Setenv("PATH", t.TempDir())
	PrimeGitVersion("9.8.7")
	if v, err := (&Store{}).GitVersion(); err != nil || v != "9.8.7" {
		t.Fatalf("GitVersion = %q, %v; want the primed 9.8.7 without running git", v, err)
	}
}
