package cli

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func resolveLocalPackAdd(o *packEditOptions) error {
	if o.LocalPathInput == "" {
		return nil
	}
	raw := o.LocalPathInput
	if strings.HasPrefix(raw, "file://") {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") || u.Path == "" {
			return fmt.Errorf("invalid file:// pack path %q; pass a local directory path such as ~/code/<pack>", raw)
		}
		raw = u.Path
	}
	home := paths.Home()
	if raw == "~" {
		raw = home
	} else if strings.HasPrefix(raw, "~/") {
		raw = filepath.Join(home, strings.TrimPrefix(raw, "~/"))
	}
	absPath, err := filepath.Abs(raw)
	if err != nil {
		return fmt.Errorf("resolve %q: %w", o.LocalPathInput, err)
	}
	if canon, err := filepath.EvalSymlinks(absPath); err == nil {
		absPath = canon
	}
	fi, err := os.Stat(absPath)
	if err != nil {
		return fmt.Errorf("local pack path %q is not accessible: %w", absPath, err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("local pack path %q is not a directory", absPath)
	}

	remoteLessFallback := func() error {
		if o.Project {
			return fmt.Errorf(
				"remote-less local pack %q cannot be added to shared yolo-jail.toml; "+
					"use `--project-local` to add it to yolo-jail.local.toml, or add a git remote (`git -C %s remote add origin <owner/repo-url>`) for a dual local/remote entry",
				absPath, absPath,
			)
		}
		if o.Ref != "" {
			return fmt.Errorf("--ref requires a git remote on %q (remote-less local packs always read the live directory)", absPath)
		}
		if o.Dirty {
			return fmt.Errorf("--dirty requires a git remote on %q (remote-less local packs always read the live directory)", absPath)
		}
		o.Local = portableHomePath(absPath, home)
		o.LocalPathInput = ""
		return nil
	}

	topBytes, err := gitOutput(absPath, "rev-parse", "--show-toplevel")
	if err != nil {
		return remoteLessFallback()
	}
	toplevel := strings.TrimSpace(topBytes)
	if canonTop, err := filepath.EvalSymlinks(toplevel); err == nil {
		toplevel = canonTop
	}

	if absPath != toplevel && !o.HasSubdir {
		rel, relErr := filepath.Rel(toplevel, absPath)
		if relErr == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			o.Subdir = filepath.ToSlash(rel)
			o.HasSubdir = true
		}
	}

	remoteURL, err := gitPrimaryRemote(toplevel)
	if err != nil {
		// Re-use absPath (without inferred subdir) if the repo has no remote, or toplevel if subdir was inferred.
		if o.HasSubdir {
			o.Subdir = ""
			o.HasSubdir = false
		}
		return remoteLessFallback()
	}

	if o.Ref == "" {
		if branch, bErr := gitOutput(toplevel, "symbolic-ref", "--short", "HEAD"); bErr == nil {
			o.Ref = strings.TrimSpace(branch)
		}
	}

	o.Git = remoteURL
	o.Local = portableHomePath(toplevel, home)
	o.LocalPathInput = ""
	return nil
}

func gitPrimaryRemote(repoDir string) (string, error) {
	if out, err := gitOutput(repoDir, "remote", "get-url", "origin"); err == nil {
		if u := strings.TrimSpace(out); u != "" {
			return u, nil
		}
	}
	remotesOut, err := gitOutput(repoDir, "remote")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(remotesOut, "\n") {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		if out, err := gitOutput(repoDir, "remote", "get-url", name); err == nil {
			if u := strings.TrimSpace(out); u != "" {
				return u, nil
			}
		}
	}
	return "", fmt.Errorf("no remotes")
}

func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func portableHomePath(absPath, home string) string {
	if home == "" {
		return absPath
	}
	if canonHome, err := filepath.EvalSymlinks(home); err == nil {
		home = canonHome
	}
	if absPath == home {
		return "~"
	}
	rel, err := filepath.Rel(home, absPath)
	if err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
		return "~/" + filepath.ToSlash(rel)
	}
	return absPath
}
