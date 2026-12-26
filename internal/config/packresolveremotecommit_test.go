package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// routeRemoteGit makes git reach the local repository local whenever an argument names the remote
// address remote, so a pack fetched from a remote address (git+https://) runs offline. It puts a
// `git` shim first on PATH: the store runs `git` from PATH and reads the address from its
// arguments, so the address stays remote for ResolvePack while the bytes come from local.
func routeRemoteGit(t *testing.T, remote, local string) {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\n" +
		"n=$#\ni=0\n" +
		"while [ $i -lt $n ]; do\n" +
		"  a=$1; shift; i=$((i+1))\n" +
		"  case \"$a\" in\n" +
		"    " + remote + "*) set -- \"$@\" 'file://" + local + "'\"${a#" + remote + "}\" ;;\n" +
		"    *) set -- \"$@\" \"$a\" ;;\n" +
		"  esac\n" +
		"done\n" +
		"exec '" + realGit + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// A pack fetched from a REMOTE git address carries its full resolved SHA on both the resolved pack
// and the loaded pack (PKC-D1). The address is remote for ResolvePack; git reaches the fixture
// repository offline through routeRemoteGit.
func TestResolvePackCarriesTheFullSHAForARemoteGitAddress(t *testing.T) {
	useProfileKeysHome(t)
	repo := gitPackRepo(t, map[string]string{
		"pack.json":         `{"name":"remotefx"}`,
		"skills/s/SKILL.md": "---\nname: s\ndescription: d\n---\nthe pack's own skill\n",
	}, nil)
	head, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimSpace(string(head))
	routeRemoteGit(t, "https://example.invalid/acme/remotefx", repo)

	source := "git+https://example.invalid/acme/remotefx?ref=main"
	syncFetchedPack(t, source)
	res, err := ResolvePack(PackEntry{Source: source, Name: "remotefx"}, ResolvePackSpec{Getenv: noPackRoot})
	if err != nil {
		t.Fatal(err)
	}
	if res.Pack == nil || res.Commit != want || res.Pack.Commit != want {
		t.Errorf("remote Commit = %q, Pack.Commit = %q, want %q on both", res.Commit, res.Pack.Commit, want)
	}
}
