package run

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// gitBrokerEnvRewrites reads the git pack's GIT_CONFIG_KEY_<n>/GIT_CONFIG_VALUE_<n> pairs from
// packs/git/pack.toml: the env-scope spelling of the same rewrites composeGitconfig writes.
func gitBrokerEnvRewrites(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "packs", "git", "pack.toml"))
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^vars\.GIT_CONFIG_KEY_\d+ = "url\.yolo::(.+)\.insteadOf"$`)
	var got []string
	for _, m := range re.FindAllStringSubmatch(string(raw), -1) {
		got = append(got, m[1])
	}
	if len(got) == 0 {
		t.Fatal("packs/git/pack.toml declares no GIT_CONFIG_KEY_<n> rewrite; the pin has nothing to compare")
	}
	return got
}

// TestComposedGitconfigMatchesTheGitPackRewrites pins the generator's rewrite set to the git
// pack's env rewrites: a form added to one and not the other would route only one channel.
func TestComposedGitconfigMatchesTheGitPackRewrites(t *testing.T) {
	want := gitBrokerEnvRewrites(t)
	if strings.Join(gitBrokerRewriteBases, " ") != strings.Join(want, " ") {
		t.Fatalf("gitBrokerRewriteBases = %v, packs/git/pack.toml declares %v", gitBrokerRewriteBases, want)
	}
	got := composeGitconfig("", "", "", true)
	for _, base := range want {
		section := `[url "yolo::` + base + `"]` + "\n\tinsteadOf = " + base + "\n"
		if !strings.Contains(got, section) {
			t.Errorf("composed config lacks %q:\n%s", section, got)
		}
	}
	if strings.Contains(composeGitconfig("", "", "", false), "yolo::") {
		t.Errorf("a config without the git-broker must not carry yolo:: rewrites")
	}
}

// TestGitBrokerRewriteResolvesWithGitConfigEnvUnset runs real git against the production
// generator's output with every GIT_CONFIG_* variable removed, the way a child that strips
// `git rev-parse --local-env-vars` runs it. Remotes must still resolve through yolo::, and
// a config without the broker must leave them alone.
func TestGitBrokerRewriteResolvesWithGitConfigEnvUnset(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	cases := map[string]string{
		"git@github.com:owner/repo.git":        "yolo::git@github.com:owner/repo.git",
		"ssh://git@example.com/owner/repo.git": "yolo::ssh://git@example.com/owner/repo.git",
		"https://github.com/owner/repo.git":    "yolo::https://github.com/owner/repo.git",
		"git+ssh://git@example.com/o/r.git":    "yolo::git+ssh://git@example.com/o/r.git",
		"ssh+git://git@example.com/o/r.git":    "yolo::ssh+git://git@example.com/o/r.git",
	}
	resolve := func(t *testing.T, gitBroker bool, url string) string {
		t.Helper()
		home := t.TempDir()
		cfgDir := filepath.Join(home, ".config", "git")
		if err := os.MkdirAll(cfgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "config"),
			[]byte(composeGitconfig("", "", "", gitBroker)), 0o644); err != nil {
			t.Fatal(err)
		}
		var env []string
		for _, kv := range os.Environ() {
			if strings.HasPrefix(kv, "GIT_CONFIG_") || strings.HasPrefix(kv, "HOME=") ||
				strings.HasPrefix(kv, "XDG_CONFIG_HOME=") || strings.HasPrefix(kv, "GIT_CONFIG_GLOBAL=") {
				continue
			}
			env = append(env, kv)
		}
		env = append(env, "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
			"GIT_CONFIG_NOSYSTEM=1")
		cmd := exec.Command("git", "ls-remote", "--get-url", url)
		cmd.Dir = home
		cmd.Env = env
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git ls-remote --get-url %s: %v", url, err)
		}
		return strings.TrimSpace(string(out))
	}
	for in, want := range cases {
		if got := resolve(t, true, in); got != want {
			t.Errorf("with the broker: %s resolved to %q, want %q", in, got, want)
		}
		if got := resolve(t, false, in); got != in {
			t.Errorf("without the broker: %s resolved to %q, want it unchanged", in, got)
		}
	}
}

// TestGitIdentityMountArgsWritesBrokerRewritesWithoutIdentity pins the call site: with the
// git-broker served and no host identity or gitignore, the composed config still carries the
// rewrites, and with it not served no config is written at all.
func TestGitIdentityMountArgsWritesBrokerRewritesWithoutIdentity(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	o, wsState := gitIdentityTestOpts(t, nil)
	o.frontedHost = []string{"git-broker"}
	args, err := o.gitIdentityMountArgs("podman", wsState, map[string]struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	if len(args) == 0 {
		t.Fatal("git-broker served but no composed config mounted")
	}
	body, err := os.ReadFile(filepath.Join(wsState, "yolo-gitconfig"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `[url "yolo::git@"]`) {
		t.Errorf("composed config lacks the git-broker rewrites:\n%s", body)
	}

	o, wsState = gitIdentityTestOpts(t, nil)
	args, err = o.gitIdentityMountArgs("podman", wsState, map[string]struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	if len(args) != 0 {
		t.Errorf("no identity, no gitignore, no broker: want no mount, got %v", args)
	}
}
