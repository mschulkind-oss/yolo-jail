package configmigrate

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateMultiRemoteGitGrants(t *testing.T) {
	const userTOML = "packs = [\"git\"]\n[allow.git]\nalways = [\"fetch\"]\non_request = [\"push\", \"push_tags\", \"new_branches\"]\n"

	t.Run("two remotes grants on both", func(t *testing.T) {
		home := env(t)
		ws := filepath.Join(home, "ws")
		userDir := filepath.Join(home, ".config", "yolo-jail")
		write(t, filepath.Join(userDir, "config.toml"), userTOML)
		write(t, filepath.Join(ws, ".git", "config"),
			"[core]\n\tbare = false\n"+
				"[remote \"origin\"]\n\turl = https://github.com/mschulkind-oss/polyclav.git\n"+
				"[remote \"scoop\"]\n\turl = git@github.com:mschulkind-oss/scoop-bucket.git\n")
		write(t, filepath.Join(ws, ".git", "HEAD"), "ref: refs/heads/main\n")
		write(t, filepath.Join(ws, "yolo-jail.local.jsonc"), `{
  "brokered": {"git": {"grants": [
    {"kind": "branch", "repo": "github.com/mschulkind-oss/polyclav", "branch": "main"},
    {"kind": "tag", "repo": "github.com/mschulkind-oss/polyclav", "tag": "v*"},
    {"kind": "create-branch", "repo": "github.com/mschulkind-oss/polyclav"},
    {"kind": "branch", "repo": "github.com/mschulkind-oss/scoop-bucket", "branch": "main"}
  ]}}
}
`)

		p := plan(t, Request{UserConfigDir: userDir, Workspace: ws})
		if !p.Equal {
			t.Fatalf("Plan.Equal = false, differences: %+v", p.Differences)
		}
		if _, err := Apply(p, ApplyOptions{}); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		gotBytes, err := os.ReadFile(filepath.Join(ws, "yolo-jail.local.toml"))
		if err != nil {
			t.Fatalf("read yolo-jail.local.toml: %v", err)
		}
		got := string(gotBytes)
		for _, want := range []string{
			"[repos.origin.requests]",
			`push = ["main"]`,
			`push_tags = ["v*"]`,
			"new_branches = true",
			"[repos.scoop.requests]",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("yolo-jail.local.toml missing %q:\n%s", want, got)
			}
		}
		if strings.Contains(got, ".requests.git") {
			t.Errorf("yolo-jail.local.toml must write git lines directly under [repos.<name>.requests], got:\n%s", got)
		}
	})

	t.Run("remote named all uses claimed table name", func(t *testing.T) {
		home := env(t)
		ws := filepath.Join(home, "ws")
		userDir := filepath.Join(home, ".config", "yolo-jail")
		write(t, filepath.Join(userDir, "config.toml"), userTOML)
		write(t, filepath.Join(ws, ".git", "config"),
			"[core]\n\tbare = false\n"+
				"[remote \"origin\"]\n\turl = https://github.com/acme/one.git\n"+
				"[remote \"all\"]\n\turl = https://github.com/acme/all.git\n")
		write(t, filepath.Join(ws, ".git", "HEAD"), "ref: refs/heads/main\n")
		write(t, filepath.Join(ws, "yolo-jail.local.jsonc"), `{
  "brokered": {"git": {"grants": [
    {"kind": "branch", "repo": "github.com/acme/all", "branch": "main"}
  ]}}
}
`)

		p := plan(t, Request{UserConfigDir: userDir, Workspace: ws})
		if !p.Equal {
			t.Fatalf("Plan.Equal = false, differences: %+v", p.Differences)
		}
		got := string(target(t, p, filepath.Join(ws, "yolo-jail.local.jsonc")).Bytes)
		for _, want := range []string{
			"[repos.acme-all]",
			`repo = "github.com/acme/all"`,
			"[repos.acme-all.requests]",
			`push = ["main"]`,
		} {
			if !strings.Contains(got, want) {
				t.Errorf("converted TOML missing %q:\n%s", want, got)
			}
		}
	})

	t.Run("non-remote repo grant refuses without widening", func(t *testing.T) {
		home := env(t)
		ws := filepath.Join(home, "ws")
		userDir := filepath.Join(home, ".config", "yolo-jail")
		write(t, filepath.Join(userDir, "config.toml"), userTOML)
		gitRemotes(t, ws, "https://github.com/acme/one.git", "git@github.com:acme/two.git")
		write(t, filepath.Join(ws, "yolo-jail.local.jsonc"), `{
  "brokered": {"git": {"grants": [
    {"kind": "branch", "repo": "github.com/acme/other", "branch": "main"}
  ]}}
}
`)

		g, err := Discover(Request{UserConfigDir: userDir, Workspace: ws})
		if err != nil {
			t.Fatal(err)
		}
		_, err = Plan(g)
		var ineq *InequalityError
		if !errors.As(err, &ineq) {
			t.Fatalf("Plan error = %v, want InequalityError", err)
		}
	})

	t.Run("single-remote workspace still uses [requests.git]", func(t *testing.T) {
		home := env(t)
		ws := filepath.Join(home, "ws")
		userDir := filepath.Join(home, ".config", "yolo-jail")
		write(t, filepath.Join(userDir, "config.toml"), userTOML)
		gitRemotes(t, ws, "https://github.com/acme/one.git")
		write(t, filepath.Join(ws, "yolo-jail.local.jsonc"), `{
  "brokered": {"git": {"grants": [
    {"kind": "branch", "repo": "github.com/acme/one", "branch": "main"}
  ]}}
}
`)

		p := plan(t, Request{UserConfigDir: userDir, Workspace: ws})
		if !p.Equal {
			t.Fatalf("Plan.Equal = false, differences: %+v", p.Differences)
		}
		got := string(target(t, p, filepath.Join(ws, "yolo-jail.local.jsonc")).Bytes)
		if !strings.Contains(got, "[requests.git]") || strings.Contains(got, "[repos.") {
			t.Errorf("single-remote workspace should lower to [requests.git], got:\n%s", got)
		}
	})

	t.Run("wildcard and pattern grants stay whole unconverted", func(t *testing.T) {
		for _, repo := range []string{"*", "github.com/acme/*"} {
			t.Run(repo, func(t *testing.T) {
				home := env(t)
				ws := filepath.Join(home, "ws")
				userDir := filepath.Join(home, ".config", "yolo-jail")
				write(t, filepath.Join(userDir, "config.toml"), userTOML)
				gitRemotes(t, ws, "https://github.com/acme/one.git", "git@github.com:acme/two.git")
				write(t, filepath.Join(ws, "yolo-jail.local.jsonc"), `{
  "brokered": {"git": {"grants": [
    {"kind": "branch", "repo": "`+repo+`", "branch": "main"}
  ]}}
}
`)
				g, err := Discover(Request{UserConfigDir: userDir, Workspace: ws})
				if err != nil {
					t.Fatal(err)
				}
				if old := g.Old(); len(old) != 0 {
					t.Fatalf("len(g.Old()) = %d, want 0 (retained whole unconverted)", len(old))
				}
				p, err := Plan(g)
				if err != nil {
					t.Fatalf("Plan: %v", err)
				}
				if len(p.Targets) != 0 {
					t.Fatalf("len(p.Targets) = %d, want 0", len(p.Targets))
				}
			})
		}
	})
}
