// Package callbrokeridentity resolves host-side classifier and executor identities from one
// selected staged pack tree. It reads declarations and hashes executable bytes; it never runs them.
package callbrokeridentity

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

type stagedPackRootUnavailable struct{ source string }

func (e *stagedPackRootUnavailable) Error() string {
	return fmt.Sprintf("The %s broker runs a program from a pack, but that pack's files are not available yet, so the broker is not active. Select the pack with yolo pack add.", e.source)
}

// IsStagedPackRootUnavailable reports the one identity failure that a pre-stage config pass
// may defer. The launch-input publisher still refuses the unresolved declaration, and the
// staged discovery pass must resolve it from the actual selected tree before publishing.
func IsStagedPackRootUnavailable(err error) bool {
	var unavailable *stagedPackRootUnavailable
	return errors.As(err, &unavailable)
}

// Resolve validates every external classifier/executor program token against the selected staged
// pack's own program contributions and hashes the host-executable file beneath that tree.
func Resolve(packRoot, pack, moduleDir string, broker *loopholedecl.CallBroker) (map[string]loopholedecl.CallBrokerProgramIdentity, error) {
	if broker == nil {
		return nil, nil
	}
	wanted := map[string]bool{}
	if len(broker.Classifier) > 0 {
		if name := programToken(broker.Classifier[0]); name != "" {
			wanted[name] = true
		}
	}
	if name := programToken(broker.Executor); name != "" {
		wanted[name] = true
	}
	if len(wanted) == 0 {
		return nil, nil
	}
	if packRoot == "" || pack == "" {
		return nil, &stagedPackRootUnavailable{source: broker.Source}
	}
	root, err := filepath.EvalSymlinks(packRoot)
	if err != nil {
		return nil, fmt.Errorf("yolo cannot read the files of the %s pack for the %s broker (%w), so that broker is not active. Run yolo check on the host.", pack, broker.Source, err)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("yolo cannot read the files of the %s pack for the %s broker (%w), so that broker is not active. Run yolo check on the host.", pack, broker.Source, err)
	}
	manifestPath, raw, err := readPackManifest(root)
	if err != nil {
		return nil, fmt.Errorf("yolo cannot read the manifest of the %s pack for the %s broker (%w), so that broker is not active. Run yolo check on the host.", pack, broker.Source, err)
	}
	var manifest *packdecl.Manifest
	var problems []string
	if strings.HasSuffix(manifestPath, ".toml") {
		manifest, problems = packdecl.DecodeTOML(raw)
	} else {
		manifest, problems = packdecl.Decode(raw)
	}
	if len(problems) != 0 {
		return nil, fmt.Errorf("The manifest of the %s pack is not valid (%s), so the %s broker is not active. This is a bug in the pack: report it to the pack's author.", pack, strings.Join(problems, "; "), broker.Source)
	}
	moduleRoot, err := filepath.EvalSymlinks(moduleDir)
	if err != nil {
		return nil, fmt.Errorf("yolo cannot read the %s broker's module in the %s pack (%w), so that broker is not active. Run yolo check on the host.", broker.Source, pack, err)
	}
	moduleRoot, err = filepath.Abs(moduleRoot)
	if err != nil || !pathWithin(root, moduleRoot) {
		return nil, fmt.Errorf("The %s broker's module is outside the %s pack's files, so that broker is not active. This is a bug in the pack: report it to the pack's author.", broker.Source, pack)
	}
	moduleManifestPath := loopholedecl.ManifestPath(moduleRoot)
	moduleManifest, err := filepath.EvalSymlinks(moduleManifestPath)
	if err != nil {
		return nil, fmt.Errorf("yolo cannot read the %s broker's module manifest in the %s pack (%w), so that broker is not active. Run yolo check on the host.", broker.Source, pack, err)
	}
	moduleManifest, err = filepath.Abs(moduleManifest)
	if err != nil || !pathWithin(root, moduleManifest) {
		return nil, fmt.Errorf("The %s broker's module manifest is outside the %s pack's files, so that broker is not active. This is a bug in the pack: report it to the pack's author.", broker.Source, pack)
	}
	if _, _, err := loopholedecl.LoadDirTolerant(moduleRoot); err != nil {
		return nil, fmt.Errorf("yolo cannot read the %s broker's module manifest in the %s pack (%w), so that broker is not active. Run yolo check on the host.", broker.Source, pack, err)
	}
	moduleRel, err := filepath.Rel(root, moduleRoot)
	if err != nil {
		return nil, fmt.Errorf("yolo cannot read the %s broker's module in the %s pack (%w), so that broker is not active. Run yolo check on the host.", broker.Source, pack, err)
	}
	declaredModule := false
	for _, contribution := range manifest.Contributions() {
		if contribution.Kind == packdecl.KindLoophole && filepath.ToSlash(moduleRel) == contribution.From {
			declaredModule = true
			break
		}
	}
	if !declaredModule {
		return nil, fmt.Errorf("The %s broker's module is not declared by the %s pack, so that broker is not active. This is a bug in the pack: report it to the pack's author.", broker.Source, pack)
	}
	programs := map[string]packdecl.Install{}
	for _, install := range manifest.InstallContributions() {
		if install.Bin == "" {
			continue
		}
		if _, duplicate := programs[install.Bin]; duplicate {
			return nil, fmt.Errorf("The %s pack declares the program %q more than once, so the %s broker is not active. This is a bug in the pack: report it to the pack's author.", pack, install.Bin, broker.Source)
		}
		programs[install.Bin] = install
	}
	identities := make(map[string]loopholedecl.CallBrokerProgramIdentity, len(wanted))
	for name := range wanted {
		install, ok := programs[name]
		if !ok || !install.IsPackTree() {
			return nil, fmt.Errorf("The %s broker needs the program %q, but the %s pack does not ship it as a host program, so that broker is not active. This is a bug in the pack: report it to the pack's author.", broker.Source, name, pack)
		}
		if filepath.IsAbs(install.PackFrom) || filepath.IsAbs(install.PackRun) || hasDotDotPath(install.PackFrom) || hasDotDotPath(install.PackRun) {
			return nil, fmt.Errorf("The program %q in the %s pack points outside the pack's files, so the %s broker is not active. This is a bug in the pack: report it to the pack's author.", name, pack, broker.Source)
		}
		candidate, err := filepath.Abs(filepath.Join(root, filepath.FromSlash(install.PackFrom), filepath.FromSlash(install.PackRun)))
		if err != nil || !pathWithin(root, candidate) {
			return nil, fmt.Errorf("The program %q in the %s pack points outside the pack's files, so the %s broker is not active. This is a bug in the pack: report it to the pack's author.", name, pack, broker.Source)
		}
		target, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			return nil, fmt.Errorf("The program %q in the %s pack is missing (%w), so the %s broker is not active. Run yolo check on the host.", name, pack, err, broker.Source)
		}
		target, err = filepath.Abs(target)
		if err != nil || !pathWithin(root, target) {
			return nil, fmt.Errorf("The program %q in the %s pack points outside the pack's files, so the %s broker is not active. This is a bug in the pack: report it to the pack's author.", name, pack, broker.Source)
		}
		file, err := os.Open(target)
		if err != nil {
			return nil, fmt.Errorf("yolo cannot read the program %q in the %s pack (%w), so the %s broker is not active. Run yolo check on the host.", name, pack, err, broker.Source)
		}
		info, statErr := file.Stat()
		if statErr != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			_ = file.Close()
			return nil, fmt.Errorf("The program %q in the %s pack is not a regular executable file, so the %s broker is not active. This is a bug in the pack: report it to the pack's author.", name, pack, broker.Source)
		}
		h := sha256.New()
		if _, err := io.Copy(h, file); err != nil {
			_ = file.Close()
			return nil, fmt.Errorf("yolo cannot check the program %q in the %s pack (%w), so the %s broker is not active. Run yolo check on the host.", name, pack, err, broker.Source)
		}
		if err := file.Close(); err != nil {
			return nil, fmt.Errorf("yolo cannot check the program %q in the %s pack (%w), so the %s broker is not active. Run yolo check on the host.", name, pack, err, broker.Source)
		}
		rel, err := filepath.Rel(root, target)
		if err != nil {
			return nil, err
		}
		identities[name] = loopholedecl.CallBrokerProgramIdentity{Pack: pack, Bin: name,
			Path: target, SHA256: fmt.Sprintf("%x", h.Sum(nil)), RelPath: filepath.ToSlash(rel)}
	}
	return identities, nil
}

func readPackManifest(root string) (string, []byte, error) {
	for _, name := range []string{"pack.toml", "pack.json"} {
		candidate := filepath.Join(root, name)
		if _, err := os.Lstat(candidate); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return "", nil, err
		}
		resolved, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			return "", nil, err
		}
		resolved, err = filepath.Abs(resolved)
		if err != nil || !pathWithin(root, resolved) {
			return "", nil, fmt.Errorf("%s points outside the pack's files. This is a bug in the pack: report it to the pack's author.", name)
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return "", nil, err
		}
		if !info.Mode().IsRegular() {
			return "", nil, fmt.Errorf("%s is not a regular file. This is a bug in the pack: report it to the pack's author.", name)
		}
		data, err := os.ReadFile(resolved)
		return resolved, data, err
	}
	return "", nil, fmt.Errorf("The pack has no pack.toml. This is a bug in the pack: report it to the pack's author.")
}

func programToken(token string) string {
	if !strings.HasPrefix(token, "{program:") || !strings.HasSuffix(token, "}") {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(token, "{program:"), "}")
}

func hasDotDotPath(path string) bool {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

func pathWithin(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
