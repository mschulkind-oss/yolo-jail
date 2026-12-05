package capture

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// artifactSurfaces narrows the existing capture doors to explicit program outputs.
// Selection owns this whitelist; a whole install prefix is never an artifact.
func artifactSurfaces(roots []string) ([]paths.HomeSurface, error) {
	if len(roots) == 0 {
		return nil, fmt.Errorf("yolo could not capture this program: no output paths were named. Name the files the install produces, then run it again.")
	}
	var out []paths.HomeSurface
	for _, root := range roots {
		if err := checkEntryPath(root); err != nil {
			return nil, fmt.Errorf("yolo could not capture this program: %w", err)
		}
		for _, excluded := range DefaultExcludes() {
			if within(excluded, root) || within(root, excluded) {
				return nil, fmt.Errorf("yolo could not capture this program: %q is inside yolo's own state. Name only the files the program installs, then run it again.", root)
			}
		}
		matched := false
		for _, s := range paths.InstalledProgramSurfaces() {
			rel := filepath.ToSlash(s.HomeRel)
			if root == rel {
				return nil, fmt.Errorf("yolo could not capture this program: %q is a whole install folder. Name the files the program installs inside it, then run it again.", root)
			}
			if strings.HasPrefix(root, rel+"/") {
				// These are common install directories, not a single program's output.
				switch root {
				case ".local/bin", ".local/lib", ".local/share", ".npm-global/bin", ".npm-global/lib", ".npm-global/lib/node_modules", "go/bin", "go/pkg":
					return nil, fmt.Errorf("yolo could not capture this program: %q is a folder shared by many programs. Name the files this program installs, then run it again.", root)
				}
				out = append(out, paths.HomeSurface{HomeRel: root, Subtree: filepath.Join(s.Subtree, filepath.FromSlash(strings.TrimPrefix(root, rel+"/")))})
				matched = true
				break
			}
		}
		if !matched {
			return nil, fmt.Errorf("yolo could not capture this program: %q is not in a folder where programs install. yolo keeps config and login files out of a capture, so name only installed program files, then run it again.", root)
		}
	}
	slices.SortFunc(out, func(a, b paths.HomeSurface) int { return strings.Compare(a.HomeRel, b.HomeRel) })
	for i := 1; i < len(out); i++ {
		if within(out[i-1].HomeRel, out[i].HomeRel) {
			return nil, fmt.Errorf("yolo could not capture this program: the paths %q and %q overlap. Name each file once, then run it again.", out[i-1].HomeRel, out[i].HomeRel)
		}
	}
	return out, nil
}

// programEnvironment is an allowlist, not a credential-name blacklist. The outer
// producer must independently use the sealed jail: this filters the installer's env,
// not its filesystem or network authority. Prefixes are private to that capture home.
func programEnvironment(env []string, home string) []string {
	executablePath := "PATH=/bin:/usr/bin"
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			executablePath = kv
		}
	}
	return []string{executablePath, "HOME=" + home, "NPM_CONFIG_PREFIX=" + filepath.Join(home, ".npm-global"), "NPM_CONFIG_CACHE=" + filepath.Join(home, ".cache/npm"), "NPM_CONFIG_UPDATE_NOTIFIER=false", "NPM_CONFIG_FUND=false", "GOPATH=" + filepath.Join(home, "go"), "GOCACHE=" + filepath.Join(home, ".cache/go-build"), "LANG=C.UTF-8", "PAGER=cat", "GIT_TERMINAL_PROMPT=0"}
}

// ValidateArtifacts is admission's independent check of the driver's output whitelist.
// It applies only to resolved ordinary captures, not historical installer/fork receipts.
func ValidateArtifacts(m *Manifest, roots []string) error {
	surfaces, err := artifactSurfaces(roots)
	if err != nil {
		return err
	}
	if err := checkEntries(m.Entries); err != nil {
		return err
	}
	expected := make([]string, len(surfaces))
	for i, s := range surfaces {
		expected[i] = s.HomeRel
	}
	observed := slices.Clone(m.Surfaces)
	slices.Sort(observed)
	if !slices.Equal(expected, observed) {
		return fmt.Errorf("yolo could not capture this program: the install captured different paths from the ones named. Run it again with the named paths.")
	}
	have := make(map[string]ManifestEntry, len(m.Entries))
	for _, e := range m.Entries {
		have[e.Path] = e
	}
	for _, root := range expected {
		if _, ok := have[root]; !ok {
			return fmt.Errorf("yolo could not capture this program: the install did not produce %q. Fix the pack's install steps, then run it again.", root)
		}
	}
	for _, e := range m.Entries {
		if e.Kind == KindSymlink {
			if err := checkArtifactTarget(m.Home, e.Path, e.Target, expected); err != nil {
				return err
			}
			if err := resolveArtifactLink(m.Home, e.Path, have, expected); err != nil {
				return err
			}
		} else {
			mode, err := strconv.ParseUint(e.Mode, 8, 32)
			if err != nil || mode&0o6002 != 0 {
				return fmt.Errorf("yolo could not capture this program: its install left %q with unsafe permissions. Fix the pack's install steps, then run it again.", e.Path)
			}
		}
		if !inSurfaces(e, expected) {
			return fmt.Errorf("yolo could not capture this program: its install wrote %q, which was not named. Fix the pack's install steps, then run it again.", e.Path)
		}
	}
	return nil
}

func checkArtifactTarget(home, named, target string, roots []string) error {
	if target == "" {
		return fmt.Errorf("yolo could not capture this program: its install left the link %q with no target. Fix the pack's install steps, then run it again.", named)
	}
	resolved := path.Clean(path.Join(path.Dir(named), target))
	if filepath.IsAbs(target) {
		if home == "" || !within(home, target) {
			return fmt.Errorf("yolo could not capture this program: its install left the link %q pointing outside the capture. Fix the pack's install steps, then run it again.", named)
		}
		r, err := filepath.Rel(home, target)
		if err != nil {
			return err
		}
		resolved = filepath.ToSlash(r)
	}
	for _, allowed := range roots {
		if within(allowed, resolved) {
			return nil
		}
	}
	return fmt.Errorf("yolo could not capture this program: the link %q points at %q, which was not named. Name that file too, or fix the pack's install steps, then run it again.", named, target)
}

// Resolve links from the captured entry table, never by following installer paths.
func resolveArtifactLink(home, named string, have map[string]ManifestEntry, roots []string) error {
	cur := named
	for hops := 0; hops < 40; hops++ {
		parts := strings.Split(cur, "/")
		followed := false
		for i := range parts {
			prefix := strings.Join(parts[:i+1], "/")
			e, ok := have[prefix]
			if !ok {
				return fmt.Errorf("yolo could not capture this program: its install left the link %q pointing at nothing. Fix the pack's install steps, then run it again.", named)
			}
			if e.Kind != KindSymlink {
				continue
			}
			if err := checkArtifactTarget(home, prefix, e.Target, roots); err != nil {
				return err
			}
			target := e.Target
			if filepath.IsAbs(target) {
				r, err := filepath.Rel(home, target)
				if err != nil {
					return err
				}
				target = filepath.ToSlash(r)
			} else {
				target = path.Join(path.Dir(prefix), target)
			}
			cur = path.Join(target, strings.Join(parts[i+1:], "/"))
			followed = true
			break
		}
		if !followed {
			return nil
		}
	}
	return fmt.Errorf("yolo could not capture this program: its install left the link %q pointing back at itself. Fix the pack's install steps, then run it again.", named)
}
