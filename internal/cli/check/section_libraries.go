package check

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

type packageLibrary struct {
	Package   string
	StorePath string
	Soname    string
}

type packageLibraryClassification struct {
	packageLibrary
	Status string
	Target string
}

func classifyPackageLibraries(expected []packageLibrary, manifest map[string]string) []packageLibraryClassification {
	var result []packageLibraryClassification
	seen := map[packageLibrary]bool{}
	for _, entry := range expected {
		if seen[entry] {
			continue
		}
		seen[entry] = true
		target, exists := manifest[entry.Soname]
		status := "missing"
		if exists {
			status = "shadowed"
			if strings.HasPrefix(filepath.Clean(target), filepath.Clean(entry.StorePath)+string(filepath.Separator)) {
				status = "linked"
			}
		}
		result = append(result, packageLibraryClassification{packageLibrary: entry, Status: status, Target: target})
	}
	return result
}

// readLibraryManifest reads the already-realized image farm without mounting an
// image, creating a container, or writing a manifest. Targets are store paths;
// store-local link chains are followed when available on this host.
func readLibraryManifest(farm string) (map[string]string, error) {
	entries, err := os.ReadDir(filepath.Join(farm, "lib"))
	if err != nil {
		return nil, err
	}
	manifest := make(map[string]string)
	for _, entry := range entries {
		if !packageSharedObject(entry.Name()) {
			continue
		}
		path := filepath.Join(farm, "lib", entry.Name())
		target, err := os.Readlink(path)
		if err != nil {
			return nil, fmt.Errorf("read /lib/%s symlink: %w", entry.Name(), err)
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		if resolved, err := filepath.EvalSymlinks(target); err == nil {
			target = resolved
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		manifest[entry.Name()] = filepath.Clean(target)
	}
	return manifest, nil
}

func packageSharedObject(name string) bool {
	return strings.HasPrefix(name, "lib") && strings.Contains(name, ".so")
}

func expectedPackageLibraries(outputs []run.PackageLibraryOutput) ([]packageLibrary, error) {
	var result []packageLibrary
	seen := map[run.PackageLibraryOutput]bool{}
	for _, output := range outputs {
		if seen[output] {
			continue
		}
		seen[output] = true
		info, err := os.Stat(output.StorePath)
		if err != nil {
			return nil, fmt.Errorf("read %s output %s: %w", output.Package, output.StorePath, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%s output %s is not a directory", output.Package, output.StorePath)
		}
		entries, err := os.ReadDir(filepath.Join(output.StorePath, "lib"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if !entry.IsDir() && packageSharedObject(entry.Name()) {
				result = append(result, packageLibrary{Package: output.Package, StorePath: output.StorePath, Soname: entry.Name()})
			}
		}
	}
	return result, nil
}

func (o *Options) sectionPackageLibraries(r *reporter, merged *jsonx.OrderedMap, repoRoot string, native bool) {
	packages := config.EffectivePackages(merged, config.PlatformLinux)
	if native || len(packages) == 0 {
		return
	}
	r.sectionHeader("Package libraries")
	defer r.blank()
	resolve := o.ResolvePackageLibraries
	if resolve == nil {
		resolve = run.ResolvePackageLibraries
	}
	resolved, err := resolve(repoRoot, packages)
	if err != nil {
		r.fail("Could not resolve package libraries: "+err.Error(), "Check the [install] nix entries with `yolo config why install.nix`, then run `yolo check` again.")
		return
	}
	_, err = os.Stat(resolved.FarmPath)
	if os.IsNotExist(err) {
		r.skip("Package libraries not checked: image /lib farm is not realized", "Run `yolo check` without --no-build to build this config's image, then check its library links.")
		return
	}
	if err != nil {
		r.fail("Could not read image /lib farm: "+err.Error(), "Run `yolo check` again after restoring access to the image's Nix store paths.")
		return
	}
	manifest, err := readLibraryManifest(resolved.FarmPath)
	if err != nil {
		r.fail("Could not read image /lib manifest: "+err.Error(), "Run `yolo check` again after restoring access to the image's Nix store paths.")
		return
	}
	expected, err := expectedPackageLibraries(resolved.Outputs)
	if err != nil {
		r.fail("Could not read package libraries: "+err.Error(), "Run `yolo check` without --no-build to realize this config's package outputs, then retry.")
		return
	}
	for _, entry := range classifyPackageLibraries(expected, manifest) {
		switch entry.Status {
		case "shadowed":
			r.warn(fmt.Sprintf("%s: /lib/%s is shadowed by %s", entry.Package, entry.Soname, entry.Target), "Review competing [install] nix entries with `yolo config why install.nix`; remove or align conflicting versions with `yolo config set`, then run `yolo check` again.")
		case "missing":
			r.warn(fmt.Sprintf("%s: %s is missing from /lib", entry.Package, entry.Soname), "Run `yolo check` without --no-build to rebuild this config's image; if the link stays absent, report the package and soname at "+issuesURL+".")
		}
	}
}
