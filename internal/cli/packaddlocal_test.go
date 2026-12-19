package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/testconfig"
)

func initLocalGitPackRepo(t *testing.T, dir, remoteURL, branch string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.toml"), []byte("name = \"demo\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", branch)
	runGit("config", "user.name", "Test")
	runGit("config", "user.email", "test@example.com")
	runGit("add", "pack.toml")
	runGit("-c", "commit.gpgsign=false", "commit", "-m", "init")
	if remoteURL != "" {
		runGit("remote", "add", "origin", remoteURL)
	}
}

func TestPackAddLocalGitPathDualEntry(t *testing.T) {
	project := testconfig.Workspace(t, "")
	user := testconfig.User(t, packAddUserTOML)
	t.Setenv("HOME", user.Root)
	t.Setenv("YOLO_VERSION", "")

	repoDir := filepath.Join(user.Root, "code", "tillr-charters")
	initLocalGitPackRepo(t, repoDir, "https://github.com/mschulkind-oss/tillr-charters", "main")

	rc, out, errw := runPackCapture(t, project.Root, []string{"add", "~/code/tillr-charters"})
	if rc != 0 || errw != "" {
		t.Fatalf("pack add ~/code/tillr-charters rc=%d out=%q err=%q", rc, out, errw)
	}
	raw, err := os.ReadFile(user.Path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		`git = "https://github.com/mschulkind-oss/tillr-charters"`,
		`ref = "main"`,
		`local = "~/code/tillr-charters"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("config.toml missing %q:\n%s", want, text)
		}
	}
}

func TestPackAddGitFileURLAndDirty(t *testing.T) {
	project := testconfig.Workspace(t, "")
	user := testconfig.User(t, packAddUserTOML)
	t.Setenv("HOME", user.Root)
	t.Setenv("YOLO_VERSION", "")

	repoDir := filepath.Join(user.Root, "code", "my-pack")
	initLocalGitPackRepo(t, repoDir, "https://github.com/acme/my-pack", "main")

	rc, out, errw := runPackCapture(t, project.Root, []string{"add", "--git", "file://" + repoDir, "--ref", "main", "--dirty"})
	if rc != 0 || errw != "" {
		t.Fatalf("pack add --git file://... rc=%d out=%q err=%q", rc, out, errw)
	}
	raw, err := os.ReadFile(user.Path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		`git = "https://github.com/acme/my-pack"`,
		`ref = "main"`,
		`local = "~/code/my-pack"`,
		`dirty = true`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("config.toml missing %q:\n%s", want, text)
		}
	}
}

func TestPackAddLocalGitSubdir(t *testing.T) {
	project := testconfig.Workspace(t, "")
	user := testconfig.User(t, packAddUserTOML)
	t.Setenv("HOME", user.Root)
	t.Setenv("YOLO_VERSION", "")

	repoDir := filepath.Join(user.Root, "code", "mono")
	initLocalGitPackRepo(t, repoDir, "https://github.com/acme/mono", "main")
	subDir := filepath.Join(repoDir, "packs", "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "pack.toml"), []byte("name = \"sub\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rc, out, errw := runPackCapture(t, project.Root, []string{"add", subDir})
	if rc != 0 || errw != "" {
		t.Fatalf("pack add subdir rc=%d out=%q err=%q", rc, out, errw)
	}
	raw, err := os.ReadFile(user.Path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		`git = "https://github.com/acme/mono"`,
		`local = "~/code/mono"`,
		`subdir = "packs/sub"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("config.toml missing %q:\n%s", want, text)
		}
	}
}

func TestPackAddGitExplicitLocalAndDirty(t *testing.T) {
	project := testconfig.Workspace(t, "")
	user := testconfig.User(t, packAddUserTOML)
	t.Setenv("HOME", user.Root)
	t.Setenv("YOLO_VERSION", "")

	rc, out, errw := runPackCapture(t, project.Root, []string{
		"add", "--git", "https://github.com/acme/tools", "--ref", "main", "--local", "~/code/tools", "--dirty",
	})
	if rc != 0 || errw != "" {
		t.Fatalf("pack add --git --local --dirty rc=%d out=%q err=%q", rc, out, errw)
	}
	raw, err := os.ReadFile(user.Path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		`git = "https://github.com/acme/tools"`,
		`local = "~/code/tools"`,
		`dirty = true`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("config.toml missing %q:\n%s", want, text)
		}
	}
}

func TestPackAddRemoteLessLocalPacks(t *testing.T) {
	project := testconfig.Workspace(t, "")
	user := testconfig.User(t, packAddUserTOML)
	t.Setenv("HOME", user.Root)
	t.Setenv("YOLO_VERSION", "")

	plainDir := filepath.Join(user.Root, "code", "plain-pack")
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rc, out, errw := runPackCapture(t, project.Root, []string{"add", plainDir})
	if rc != 0 || errw != "" {
		t.Fatalf("plain dir user config: rc=%d out=%q errw=%q", rc, out, errw)
	}
	rawUser, err := os.ReadFile(user.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawUser), `local = "~/code/plain-pack"`) {
		t.Fatalf("user config missing local entry:\n%s", rawUser)
	}

	noRemoteDir := filepath.Join(user.Root, "code", "local-only-git")
	initLocalGitPackRepo(t, noRemoteDir, "", "main")

	rc, _, errw = runPackCapture(t, project.Root, []string{"add", noRemoteDir, "--project"})
	if rc != 1 || !strings.Contains(errw, "--project-local") || !strings.Contains(errw, "remote add origin") {
		t.Fatalf("no-remote git dir --project: rc=%d errw=%q, want --project-local + remote add hints", rc, errw)
	}

	rc, out, errw = runPackCapture(t, project.Root, []string{"add", noRemoteDir, "--project-local"})
	if rc != 0 || errw != "" {
		t.Fatalf("no-remote git dir --project-local: rc=%d out=%q errw=%q", rc, out, errw)
	}
	rawLocal, err := os.ReadFile(filepath.Join(project.Root, "yolo-jail.local.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawLocal), `local = "~/code/local-only-git"`) || strings.Contains(string(rawLocal), `git =`) {
		t.Fatalf("yolo-jail.local.toml want remote-less local entry, got:\n%s", rawLocal)
	}
}

func TestPackAddProjectAndProjectLocalScopes(t *testing.T) {
	project := testconfig.Workspace(t, "")
	user := testconfig.User(t, packAddUserTOML)
	t.Setenv("HOME", user.Root)
	t.Setenv("YOLO_VERSION", "")

	repoDir := filepath.Join(user.Root, "code", "tillr-charters")
	initLocalGitPackRepo(t, repoDir, "https://github.com/mschulkind-oss/tillr-charters", "main")

	t.Run("--project writes yolo-jail.toml", func(t *testing.T) {
		rc, out, errw := runPackCapture(t, project.Root, []string{"add", "~/code/tillr-charters", "--project"})
		if rc != 0 || errw != "" {
			t.Fatalf("pack add --project rc=%d out=%q err=%q", rc, out, errw)
		}
		raw, err := os.ReadFile(filepath.Join(project.Root, "yolo-jail.toml"))
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		for _, want := range []string{
			`git = "https://github.com/mschulkind-oss/tillr-charters"`,
			`ref = "main"`,
			`local = "~/code/tillr-charters"`,
		} {
			if !strings.Contains(text, want) {
				t.Errorf("yolo-jail.toml missing %q:\n%s", want, text)
			}
		}
	})

	t.Run("--project-local writes yolo-jail.local.toml", func(t *testing.T) {
		rc, out, errw := runPackCapture(t, project.Root, []string{"add", "~/code/tillr-charters", "--project-local", "--dirty"})
		if rc != 0 || errw != "" {
			t.Fatalf("pack add --project-local rc=%d out=%q err=%q", rc, out, errw)
		}
		raw, err := os.ReadFile(filepath.Join(project.Root, "yolo-jail.local.toml"))
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		for _, want := range []string{
			`git = "https://github.com/mschulkind-oss/tillr-charters"`,
			`local = "~/code/tillr-charters"`,
			`dirty = true`,
		} {
			if !strings.Contains(text, want) {
				t.Errorf("yolo-jail.local.toml missing %q:\n%s", want, text)
			}
		}
	})
}
