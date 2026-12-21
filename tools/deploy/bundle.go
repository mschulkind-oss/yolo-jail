package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const wrapperStartEnv = "YOLO_WRAPPER_START_NS"

var (
	inputFiles = map[string]bool{
		"go.mod":                         true,
		"go.sum":                         true,
		"flake.nix":                      true,
		"flake.lock":                     true,
		"Justfile":                       true,
		"scripts/build-go.sh":            true,
		"scripts/stage-source-bundle.sh": true,
		"scripts/dev-wrapper.sh":         true,
	}
	inputDirs = []string{"vendor/", "cmd/", "internal/", "packs/", "tools/deploy/"}

	requiredSnapshotInputs = []string{
		"flake.nix",
		"flake.lock",
		"Justfile",
		"scripts/build-go.sh",
		"scripts/stage-source-bundle.sh",
		"scripts/dev-wrapper.sh",
		"go.mod",
		"tools/deploy/bundle.go",
	}

	devBundleNameRe = regexp.MustCompile(`^[0-9a-f]{16}-[0-9a-f]{32}$`)
)

func insideSnapshot(rel string) bool {
	if inputFiles[rel] {
		return true
	}
	for _, prefix := range inputDirs {
		if strings.HasPrefix(rel, prefix) {
			return true
		}
	}
	return false
}

func randomHex16() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func gitCleanEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "GIT_") || k == "YOLO_REPO_ROOT" {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func binaryLists(scriptPath string) (shipped, darwin []string, err error) {
	data, err := os.ReadFile(scriptPath)
	if err != nil {
		return nil, nil, err
	}
	text := string(data)
	readList := func(name string) ([]string, error) {
		re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(name) + `=\(([^)]*)\)$`)
		m := re.FindStringSubmatch(text)
		if m == nil {
			return nil, fmt.Errorf("stage script has no %s declaration: %s", name, scriptPath)
		}
		fields := strings.Fields(m[1])
		if len(fields) == 0 {
			return nil, fmt.Errorf("stage script has an invalid %s declaration", name)
		}
		seen := make(map[string]bool, len(fields))
		for _, f := range fields {
			if seen[f] {
				return nil, fmt.Errorf("stage script has duplicate %s entry %q", name, f)
			}
			seen[f] = true
		}
		return fields, nil
	}
	shipped, err = readList("SHIPPED_BINARIES")
	if err != nil {
		return nil, nil, err
	}
	darwinHost, err := readList("DARWIN_HOST_BINARIES")
	if err != nil {
		return nil, nil, err
	}
	guest, err := readList("GUEST_BINARIES")
	if err != nil {
		return nil, nil, err
	}
	seen := make(map[string]bool, len(darwinHost))
	darwin = append(darwin, darwinHost...)
	for _, n := range darwinHost {
		seen[n] = true
	}
	for _, n := range guest {
		if !seen[n] {
			darwin = append(darwin, n)
			seen[n] = true
		}
	}
	return shipped, darwin, nil
}

func hostPlatform(root string) (string, string, error) {
	goEnv := func(key string) (string, error) {
		cmd := exec.Command("go", "env", key)
		cmd.Dir = root
		cmd.Env = gitCleanEnv()
		out, err := cmd.Output()
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(out)), nil
	}
	goos, err := goEnv("GOHOSTOS")
	if err != nil {
		return "", "", err
	}
	goarch, err := goEnv("GOHOSTARCH")
	if err != nil {
		return "", "", err
	}
	if goos != "linux" && goos != "darwin" {
		return "", "", fmt.Errorf("matched bundles are supported on Linux and macOS, not %s", goos)
	}
	return goos, goarch, nil
}

func gitPaths(repo string) (map[string]bool, error) {
	env := gitCleanEnv()
	ls := func(args ...string) ([]string, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = env
		out, err := cmd.Output()
		if err != nil {
			return nil, err
		}
		var paths []string
		for _, part := range bytes.Split(out, []byte{0}) {
			if len(part) > 0 {
				paths = append(paths, string(part))
			}
		}
		return paths, nil
	}
	tracked, err := ls("ls-files", "-z", "--cached")
	if err != nil {
		return nil, err
	}
	untracked, err := ls("ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	candidates := make(map[string]bool)
	for _, p := range append(tracked, untracked...) {
		if p != "" && insideSnapshot(p) && p != ".git" && !strings.HasPrefix(p, ".git/") {
			candidates[p] = true
		}
	}
	if len(candidates) == 0 {
		return candidates, nil
	}
	sorted := make([]string, 0, len(candidates))
	for p := range candidates {
		sorted = append(sorted, p)
	}
	sort.Strings(sorted)
	cmd := exec.Command("git", "check-ignore", "--no-index", "-z", "--stdin")
	cmd.Dir = repo
	cmd.Env = env
	cmd.Stdin = strings.NewReader(strings.Join(sorted, "\x00"))
	out, _ := cmd.Output()
	for _, ig := range bytes.Split(out, []byte{0}) {
		delete(candidates, string(ig))
	}
	return candidates, nil
}

func checkSnapshotSymlink(repo, rel string, selected map[string]bool) (string, error) {
	src := filepath.Join(repo, filepath.FromSlash(rel))
	st, err := os.Lstat(src)
	if err != nil || st.Mode()&os.ModeSymlink == 0 {
		return "", nil
	}
	resolved, err := filepath.EvalSymlinks(src)
	if err != nil {
		return "", err
	}
	repoReal, err := filepath.EvalSymlinks(repo)
	if err != nil {
		return "", err
	}
	relTarget, err := filepath.Rel(repoReal, resolved)
	if err != nil || relTarget == ".." || strings.HasPrefix(relTarget, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("required input symlink escapes snapshot: %s -> %s", rel, resolved)
	}
	posixTarget := filepath.ToSlash(relTarget)
	if !selected[posixTarget] {
		return "", fmt.Errorf("required input symlink target is not in snapshot: %s -> %s", rel, posixTarget)
	}
	return posixTarget, nil
}

func copyRepoFileNoFollow(repo, rel, dst string) (fs.FileMode, error) {
	parts := strings.Split(rel, "/")
	cur := repo
	for _, part := range parts[:len(parts)-1] {
		cur = filepath.Join(cur, part)
		st, err := os.Lstat(cur)
		if err != nil {
			return 0, err
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
			return 0, fmt.Errorf("snapshot parent is not a real directory: %s", cur)
		}
	}
	full := filepath.Join(cur, parts[len(parts)-1])
	fd, err := syscall.Open(full, syscall.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return 0, err
	}
	srcFile := os.NewFile(uintptr(fd), full)
	defer srcFile.Close()
	st, err := srcFile.Stat()
	if err != nil {
		return 0, err
	}
	if !st.Mode().IsRegular() {
		return 0, fmt.Errorf("snapshot input is no longer a regular file: %s", rel)
	}
	dstFile, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, err
	}
	defer dstFile.Close()
	if _, err := io.Copy(dstFile, srcFile); err != nil {
		return 0, err
	}
	return st.Mode().Perm(), nil
}

func collectInputs(repo string) ([]string, error) {
	repoReal, err := filepath.EvalSymlinks(repo)
	if err != nil {
		return nil, err
	}
	selected, err := gitPaths(repoReal)
	if err != nil {
		return nil, err
	}
	for _, rel := range requiredSnapshotInputs {
		if !selected[rel] {
			return nil, fmt.Errorf("required snapshot input missing: %s", rel)
		}
		if _, err := os.Stat(filepath.Join(repoReal, filepath.FromSlash(rel))); err != nil {
			return nil, fmt.Errorf("required snapshot input missing: %s", rel)
		}
	}
	var sorted []string
	for rel := range selected {
		sorted = append(sorted, rel)
	}
	sort.Strings(sorted)
	var existing []string
	for _, rel := range sorted {
		full := filepath.Join(repoReal, filepath.FromSlash(rel))
		st, err := os.Lstat(full)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			if _, err := checkSnapshotSymlink(repoReal, rel, selected); err != nil {
				return nil, err
			}
		} else if !st.Mode().IsRegular() {
			return nil, fmt.Errorf("unsupported snapshot input type: %s", rel)
		}
		existing = append(existing, rel)
	}
	return existing, nil
}

func snapshotIdentity(root string) (string, error) {
	type entry struct {
		rel     string
		kind    byte
		content []byte
	}
	var entries []entry
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.Type()&os.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			entries = append(entries, entry{rel: rel, kind: 'L', content: []byte(target)})
			return nil
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			kind := byte('F')
			if info.Mode()&0o111 != 0 {
				kind = 'X'
			}
			entries = append(entries, entry{rel: rel, kind: kind, content: data})
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].rel < entries[j].rel })
	h := sha256.New()
	var lenBuf [8]byte
	for _, e := range entries {
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(e.rel)))
		h.Write(lenBuf[:])
		h.Write([]byte(e.rel))
		h.Write([]byte{e.kind})
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(e.content)))
		h.Write(lenBuf[:])
		h.Write(e.content)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func freezeSnapshot(repo, destination string) (string, error) {
	repoReal, err := filepath.EvalSymlinks(repo)
	if err != nil {
		return "", err
	}
	inputs, err := collectInputs(repoReal)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return "", err
	}
	if err := os.Mkdir(destination, 0o755); err != nil {
		return "", err
	}
	selected := make(map[string]bool, len(inputs))
	for _, rel := range inputs {
		selected[rel] = true
	}
	for _, rel := range inputs {
		target := filepath.Join(destination, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return "", err
		}
		resolvedTarget, err := checkSnapshotSymlink(repoReal, rel, selected)
		if err != nil {
			return "", err
		}
		copyRel := rel
		if resolvedTarget != "" {
			copyRel = resolvedTarget
		}
		mode, err := copyRepoFileNoFollow(repoReal, copyRel, target)
		if err != nil {
			return "", err
		}
		if err := os.Chmod(target, mode); err != nil {
			return "", err
		}
	}
	return snapshotIdentity(destination)
}

func dirNames(dir string) (map[string]bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(entries))
	for _, e := range entries {
		out[e.Name()] = true
	}
	return out, nil
}

func equalNameSet(got map[string]bool, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for _, w := range want {
		if !got[w] {
			return false
		}
	}
	return true
}

func validateBundleContents(bundle string, shipped, guest []string, hostOS, hostArch string) error {
	st, err := os.Lstat(bundle)
	if err != nil || !st.IsDir() {
		return errors.New("incomplete matched bundle: share/yolo-jail is not a directory")
	}
	names, err := dirNames(bundle)
	if err != nil || !equalNameSet(names, []string{"flake.nix", "flake.lock", "yolo-build-stamp.json", "bin"}) {
		return errors.New("incomplete matched bundle: unexpected or missing share/yolo-jail entries")
	}
	bins := filepath.Join(bundle, "bin")
	if st, err := os.Lstat(bins); err != nil || !st.IsDir() {
		return errors.New("incomplete matched bundle: bin is not a directory")
	}
	expected := map[string][]string{
		fmt.Sprintf("linux-%s", hostArch): shipped,
	}
	if hostOS == "darwin" {
		expected[fmt.Sprintf("darwin-%s", hostArch)] = guest
	}
	binDirs, err := dirNames(bins)
	if err != nil || len(binDirs) != len(expected) {
		return errors.New("incomplete matched bundle: target helper directories do not match this host")
	}
	for k := range expected {
		if !binDirs[k] {
			return errors.New("incomplete matched bundle: target helper directories do not match this host")
		}
	}
	for dirname, wantNames := range expected {
		d := filepath.Join(bins, dirname)
		if st, err := os.Lstat(d); err != nil || !st.IsDir() {
			return fmt.Errorf("incomplete matched bundle: %s is not a directory", dirname)
		}
		gotNames, err := dirNames(d)
		if err != nil || !equalNameSet(gotNames, wantNames) {
			return fmt.Errorf("incomplete matched bundle: %s does not contain the declared ship set", dirname)
		}
		for name := range gotNames {
			bst, err := os.Lstat(filepath.Join(d, name))
			if err != nil || !bst.Mode().IsRegular() || bst.Mode()&0o111 == 0 {
				return fmt.Errorf("incomplete matched bundle: %s/%s is not an executable file", dirname, name)
			}
		}
	}
	return nil
}

type buildStamp struct {
	SnapshotIdentity string `json:"snapshotIdentity"`
	BuildKind        string `json:"buildKind"`
	Version          string `json:"version"`
	Commit           string `json:"commit"`
}

func validatePair(launcher, bundle, identity, buildKind string, stamps *[2]string) error {
	for _, p := range []string{
		launcher,
		filepath.Join(bundle, "flake.nix"),
		filepath.Join(bundle, "flake.lock"),
		filepath.Join(bundle, "yolo-build-stamp.json"),
	} {
		st, err := os.Lstat(p)
		if err != nil {
			return fmt.Errorf("incomplete matched bundle: missing %s: %w", p, err)
		}
		if !st.Mode().IsRegular() {
			return fmt.Errorf("incomplete matched bundle: %s is not a regular file", p)
		}
	}
	lst, _ := os.Lstat(launcher)
	if lst.Mode()&0o111 == 0 {
		return errors.New("incomplete matched bundle: native launcher is not executable")
	}
	raw, err := os.ReadFile(filepath.Join(bundle, "yolo-build-stamp.json"))
	if err != nil {
		return err
	}
	var stamp buildStamp
	if err := json.Unmarshal(raw, &stamp); err != nil {
		return err
	}
	if stamp.SnapshotIdentity != identity || stamp.BuildKind != buildKind {
		return errors.New("incomplete matched bundle: launcher and bundle identity metadata differ")
	}
	if stamps != nil && (stamp.Version != stamps[0] || stamp.Commit != stamps[1]) {
		return errors.New("matched bundle is stamped for a different commit or dirtiness")
	}
	cmd := exec.Command(launcher, "--version", "--full")
	cmd.Env = gitCleanEnv()
	out, err := cmd.Output()
	if err != nil {
		return err
	}
	fields := make(map[string]bool)
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields[strings.TrimSpace(line)] = true
	}
	if !fields["snapshot identity: "+identity] || !fields["build kind: "+buildKind] {
		return errors.New("incomplete matched bundle: native launcher identity does not match bundle metadata")
	}
	if stamps != nil {
		v := stamps[0]
		if v == "" || v == "unknown" {
			v = "unstamped"
		}
		c := stamps[1]
		if c == "" || c == "unknown" {
			c = "unknown"
		}
		if !fields["build stamp: "+v] || !fields["commit: "+c] {
			return errors.New("matched bundle launcher is stamped for a different commit or dirtiness")
		}
	}
	return nil
}

func validateBundle(root, identity, buildKind string, shipped, guest []string, hostOS, hostArch string, stamps *[2]string) error {
	st, err := os.Lstat(root)
	if err != nil || !st.IsDir() {
		return errors.New("incomplete matched bundle: output root must contain only bin and share")
	}
	rootNames, err := dirNames(root)
	if err != nil || !equalNameSet(rootNames, []string{"bin", "share"}) {
		return errors.New("incomplete matched bundle: output root must contain only bin and share")
	}
	binDir := filepath.Join(root, "bin")
	if bst, err := os.Lstat(binDir); err != nil || !bst.IsDir() {
		return errors.New("incomplete matched bundle: native bin must contain only yolo")
	}
	binNames, err := dirNames(binDir)
	if err != nil || !equalNameSet(binNames, []string{"yolo"}) {
		return errors.New("incomplete matched bundle: native bin must contain only yolo")
	}
	bundle := filepath.Join(root, "share", "yolo-jail")
	if err := validatePair(filepath.Join(binDir, "yolo"), bundle, identity, buildKind, stamps); err != nil {
		return err
	}
	if shipped != nil && guest != nil && hostOS != "" && hostArch != "" {
		return validateBundleContents(bundle, shipped, guest, hostOS, hostArch)
	}
	return nil
}

func assembleBundle(snapshot, destination, identity, buildKind, version, commit string) error {
	snapReal, err := filepath.EvalSymlinks(snapshot)
	if err != nil {
		return err
	}
	if err := os.Mkdir(destination, 0o755); err != nil {
		return err
	}
	hostOS, hostArch, err := hostPlatform(snapReal)
	if err != nil {
		return err
	}
	shipped, guest, err := binaryLists(filepath.Join(snapReal, "scripts", "stage-source-bundle.sh"))
	if err != nil {
		return err
	}
	hasYolo := false
	for _, s := range shipped {
		if s == "yolo" {
			hasYolo = true
			break
		}
	}
	if !hasYolo {
		return errors.New("stage script's SHIPPED_BINARIES has no yolo, so the bundle cannot supply the launcher")
	}

	env := make([]string, 0, len(os.Environ())+6)
	for _, kv := range gitCleanEnv() {
		k, _, _ := strings.Cut(kv, "=")
		if k == "BUILD_GO_CMDS" {
			continue
		}
		env = append(env, kv)
	}
	guestOS := ""
	if hostOS == "darwin" {
		guestOS = "darwin"
	}
	env = append(env,
		"VERSION="+version,
		"COMMIT="+commit,
		"SNAPSHOT_IDENTITY="+identity,
		"BUILD_KIND="+buildKind,
		"YOLO_BUNDLE_ARCHES="+hostArch,
		"YOLO_BUNDLE_GUEST_OSES="+guestOS,
	)

	share := filepath.Join(destination, "share", "yolo-jail")
	cmd := exec.Command(filepath.Join(snapReal, "scripts", "stage-source-bundle.sh"), share)
	cmd.Dir = snapReal
	cmd.Env = env
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}

	if hostOS == "darwin" {
		hasGuestYolo := false
		for _, g := range guest {
			if g == "yolo" {
				hasGuestYolo = true
				break
			}
		}
		if !hasGuestYolo {
			return errors.New("stage script's darwin set has no yolo, so the bundle cannot supply the launcher")
		}
	}

	launcher := filepath.Join(share, "bin", fmt.Sprintf("%s-%s", hostOS, hostArch), "yolo")
	if st, err := os.Stat(launcher); err != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("native launcher build missing: %s", launcher)
	}
	binDir := filepath.Join(destination, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return err
	}
	if err := copyFileExact(launcher, filepath.Join(binDir, "yolo"), 0o755); err != nil {
		return err
	}
	return validateBundle(destination, identity, buildKind, shipped, guest, hostOS, hostArch, nil)
}

func copyFileExact(src, dst string, perm fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if d.Type()&os.ModeSymlink != 0 {
			linkTarget, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(linkTarget, target)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return copyFileExact(p, target, info.Mode().Perm())
	})
}

func makeReadonly(root string) error {
	var paths []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != root && d.Type()&os.ModeSymlink == 0 {
			paths = append(paths, p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for i := len(paths) - 1; i >= 0; i-- {
		p := paths[i]
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if info.IsDir() {
			if err := os.Chmod(p, 0o555); err != nil {
				return err
			}
		} else {
			if err := os.Chmod(p, (info.Mode().Perm()&0o111)|0o444); err != nil {
				return err
			}
		}
	}
	return os.Chmod(root, 0o555)
}

func publishAssembledBundle(home, assembled, identity string, shipped, guest []string, hostOS, hostArch string, stamps [2]string) (string, error) {
	root := filepath.Join(home, ".local", "share", "yolo-jail", "dev-bundles")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	staging, err := os.MkdirTemp(root, ".building-")
	if err != nil {
		return "", err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(staging)
		}
	}()
	if err := copyTree(assembled, staging); err != nil {
		return "", err
	}
	now := time.Now()
	_ = os.Chtimes(staging, now, now)
	if err := validateBundle(staging, identity, "development", shipped, guest, hostOS, hostArch, &stamps); err != nil {
		return "", err
	}
	if err := makeReadonly(staging); err != nil {
		return "", err
	}
	final := filepath.Join(root, fmt.Sprintf("%s-%s", identity[:16], randomHex16()))
	if err := os.Rename(staging, final); err != nil {
		return "", err
	}
	cleanup = false
	return final, nil
}

func touchReusedBundle(bundle string) bool {
	now := time.Now()
	return os.Chtimes(bundle, now, now) == nil
}

func reapDevBundles(launcher, root string) {
	cmd := exec.Command(launcher, "internal", "dev-bundle-reap", "--dir", root)
	cmd.Stdout = nil
	cmd.Stderr = os.Stderr
	_ = cmd.Run()
}

type devBuildFailedError struct {
	cause    error
	root     string
	hostOS   string
	hostArch string
}

func (e *devBuildFailedError) Error() string {
	return fmt.Sprintf("building this checkout's development bundle failed: %s. Fix the build error above and rerun.", strings.TrimRight(e.cause.Error(), "."))
}

func validateFallbackBundle(candidate, hostOS, hostArch string) (*buildStamp, error) {
	name := filepath.Base(candidate)
	if !devBundleNameRe.MatchString(name) {
		return nil, fmt.Errorf("not a published development bundle name: %s", name)
	}
	if err := validateBundle(candidate, "", "development", nil, nil, "", "", nil); err == nil {
		// unreachable without identity; check layout explicitly below
	}
	rootNames, err := dirNames(candidate)
	if err != nil || !equalNameSet(rootNames, []string{"bin", "share"}) {
		return nil, errors.New("incomplete matched bundle: output root must contain only bin and share")
	}
	binNames, err := dirNames(filepath.Join(candidate, "bin"))
	if err != nil || !equalNameSet(binNames, []string{"yolo"}) {
		return nil, errors.New("incomplete matched bundle: native bin must contain only yolo")
	}
	bundle := filepath.Join(candidate, "share", "yolo-jail")
	bundleNames, err := dirNames(bundle)
	if err != nil || !equalNameSet(bundleNames, []string{"flake.nix", "flake.lock", "yolo-build-stamp.json", "bin"}) {
		return nil, errors.New("incomplete matched bundle: unexpected or missing share/yolo-jail entries")
	}
	raw, err := os.ReadFile(filepath.Join(bundle, "yolo-build-stamp.json"))
	if err != nil {
		return nil, err
	}
	var stamp buildStamp
	if err := json.Unmarshal(raw, &stamp); err != nil {
		return nil, err
	}
	if stamp.SnapshotIdentity == "" || !strings.HasPrefix(stamp.SnapshotIdentity, name[:16]) {
		return nil, errors.New("development bundle's stamp names another snapshot than its directory")
	}
	targets := []string{fmt.Sprintf("linux-%s", hostArch)}
	if hostOS == "darwin" {
		targets = append(targets, fmt.Sprintf("darwin-%s", hostArch))
	}
	gotTargets, err := dirNames(filepath.Join(bundle, "bin"))
	if err != nil || !equalNameSet(gotTargets, targets) {
		return nil, errors.New("development bundle's helpers are not for this host")
	}
	for _, dirname := range targets {
		entries, err := os.ReadDir(filepath.Join(bundle, "bin", dirname))
		if err != nil || len(entries) == 0 {
			return nil, fmt.Errorf("incomplete matched bundle: %s is empty or not executable", dirname)
		}
		for _, e := range entries {
			info, err := os.Lstat(filepath.Join(bundle, "bin", dirname, e.Name()))
			if err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
				return nil, fmt.Errorf("incomplete matched bundle: %s is empty or not executable", dirname)
			}
		}
	}
	stamps := [2]string{stamp.Version, stamp.Commit}
	if err := validatePair(filepath.Join(candidate, "bin", "yolo"), bundle, stamp.SnapshotIdentity, "development", &stamps); err != nil {
		return nil, err
	}
	return &stamp, nil
}

func fallbackDevLauncher(root, hostOS, hostArch string) (string, *buildStamp) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", nil
	}
	type cand struct {
		mtime time.Time
		path  string
	}
	var list []cand
	for _, e := range entries {
		if !devBundleNameRe.MatchString(e.Name()) {
			continue
		}
		p := filepath.Join(root, e.Name())
		info, err := os.Lstat(p)
		if err != nil {
			continue
		}
		list = append(list, cand{mtime: info.ModTime(), path: p})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].mtime.After(list[j].mtime) })
	for _, c := range list {
		if !touchReusedBundle(c.path) {
			continue
		}
		if stamp, err := validateFallbackBundle(c.path, hostOS, hostArch); err == nil {
			return filepath.Join(c.path, "bin", "yolo"), stamp
		}
		_ = os.Chtimes(c.path, c.mtime, c.mtime)
	}
	return "", nil
}

func sourceStamps(repo string) (string, string) {
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = gitCleanEnv()
		out, err := cmd.Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	return git("describe", "--tags", "--dirty", "--always", "--long", "--abbrev=12"),
		git("rev-parse", "--short=12", "HEAD")
}

func buildDevBundle(repo, home string) (string, error) {
	repoReal, err := filepath.EvalSymlinks(repo)
	if err != nil {
		return "", err
	}
	homeReal, err := filepath.EvalSymlinks(home)
	if err != nil {
		homeReal = home
	}
	version, commit := sourceStamps(repoReal)
	stamps := [2]string{version, commit}
	root := filepath.Join(homeReal, ".local", "share", "yolo-jail", "dev-bundles")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	td, err := os.MkdirTemp("", "yolo-matched-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(td)

	snapshot := filepath.Join(td, "snapshot")
	identity, err := freezeSnapshot(repoReal, snapshot)
	if err != nil {
		return "", err
	}
	hostOS, hostArch, err := hostPlatform(snapshot)
	if err != nil {
		return "", err
	}
	shipped, guest, err := binaryLists(filepath.Join(snapshot, "scripts", "stage-source-bundle.sh"))
	if err != nil {
		return "", err
	}
	matches, _ := filepath.Glob(filepath.Join(root, identity[:16]+"-*"))
	sort.Strings(matches)
	for _, candidate := range matches {
		if !touchReusedBundle(candidate) {
			continue
		}
		if err := validateBundle(candidate, identity, "development", shipped, guest, hostOS, hostArch, &stamps); err == nil {
			return filepath.Join(candidate, "bin", "yolo"), nil
		}
	}

	output := filepath.Join(td, "bundle")
	fmt.Fprintf(os.Stderr, "Building a development bundle for this checkout (%s-%s): the source changed since the last one. Later runs of the same source reuse it.\n", hostOS, hostArch)
	started := time.Now()
	if err := assembleBundle(snapshot, output, identity, "development", version, commit); err != nil {
		return "", &devBuildFailedError{cause: err, root: root, hostOS: hostOS, hostArch: hostArch}
	}
	published, err := publishAssembledBundle(homeReal, output, identity, shipped, guest, hostOS, hostArch, stamps)
	if err != nil {
		return "", &devBuildFailedError{cause: err, root: root, hostOS: hostOS, hostArch: hostArch}
	}
	fmt.Fprintf(os.Stderr, "Built the development bundle in %.0f s.\n", time.Since(started).Seconds())
	launcher := filepath.Join(published, "bin", "yolo")
	reapDevBundles(launcher, root)
	return launcher, nil
}

func publishInstallGeneration(launcher, bundle, identity string, env, shipped, guest []string, hostOS, hostArch string) (string, error) {
	cmd := exec.Command(launcher, "internal", "bundle-dir", "--stage")
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	staged := strings.TrimSpace(string(out))
	if err := copyTree(bundle, staged); err != nil {
		return "", err
	}
	if err := validatePair(launcher, staged, identity, "installed", nil); err != nil {
		return "", err
	}
	if err := validateBundleContents(staged, shipped, guest, hostOS, hostArch); err != nil {
		return "", err
	}
	act := exec.Command(launcher, "internal", "bundle-dir", "--activate", staged)
	act.Env = env
	act.Stdout = os.Stdout
	act.Stderr = os.Stderr
	if err := act.Run(); err != nil {
		return "", err
	}
	return staged, nil
}

func atomicInstallLauncher(source, gobin, name string) (string, error) {
	if err := os.MkdirAll(gobin, 0o755); err != nil {
		return "", err
	}
	staged := filepath.Join(gobin, fmt.Sprintf(".%s-install-%s", name, randomHex16()))
	if err := copyFileExact(source, staged, 0o755); err != nil {
		return "", err
	}
	dst := filepath.Join(gobin, name)
	if err := os.Rename(staged, dst); err != nil {
		_ = os.Remove(staged)
		return "", err
	}
	return dst, nil
}

type bundleOpts struct {
	repo  string
	mode  string
	home  string
	gobin string
	name  string
	argv0 string
	cwd   string
	args  []string
}

func bundleCommand(opts bundleOpts) (string, error) {
	startedNS := wrapperStartNS
	switch opts.mode {
	case "build-dev", "dev":
		launcher, err := buildDevBundle(opts.repo, opts.home)
		notice := "Matched development bundle: " + launcher
		if err != nil {
			var fail *devBuildFailedError
			if !errors.As(err, &fail) || opts.mode == "build-dev" {
				return "", err
			}
			fb, stamp := fallbackDevLauncher(fail.root, fail.hostOS, fail.hostArch)
			if fb == "" {
				return "", fmt.Errorf("%v There is no earlier development bundle to run instead", fail)
			}
			launcher = fb
			commit := stamp.Commit
			if commit == "" {
				commit = "unknown"
			}
			ver := stamp.Version
			if ver == "" {
				ver = "unstamped"
			}
			notice = fmt.Sprintf("matched-bundle: %v\nYour checkout's edits are NOT running. Running the last development build instead: commit %s, build stamp %s, at %s", fail, commit, ver, launcher)
		}
		if opts.mode == "build-dev" {
			return launcher, nil
		}
		if _, set := os.LookupEnv("YOLO_REPO_ROOT"); set {
			fmt.Fprintln(os.Stderr, "Ignoring obsolete YOLO_REPO_ROOT; remove that export and invoke the matched bundle by path.")
		}
		var childEnv []string
		for _, kv := range os.Environ() {
			k, _, _ := strings.Cut(kv, "=")
			if k == "YOLO_REPO_ROOT" || k == wrapperStartEnv {
				continue
			}
			childEnv = append(childEnv, kv)
		}
		childEnv = append(childEnv, wrapperStartEnv+"="+strconv.FormatInt(startedNS, 10))
		fmt.Fprintln(os.Stderr, notice)
		shown := launcher
		if opts.argv0 != "" && filepath.Base(opts.argv0) != devWrapper {
			shown = opts.argv0
		}
		if opts.cwd != "" {
			if err := os.Chdir(opts.cwd); err != nil {
				return "", err
			}
		}
		argv := append([]string{shown}, opts.args...)
		return "", syscall.Exec(launcher, argv, childEnv)

	case "install":
		if os.Getenv("YOLO_VERSION") != "" {
			return "", errors.New("'just install' is host-only — refusing inside a jail (YOLO_VERSION set)")
		}
		version, commit := sourceStamps(opts.repo)
		state := filepath.Join(opts.home, ".local", "share", "yolo-jail")
		if err := os.MkdirAll(state, 0o755); err != nil {
			return "", err
		}
		var env []string
		for _, kv := range gitCleanEnv() {
			k, _, _ := strings.Cut(kv, "=")
			if k == "HOME" {
				continue
			}
			env = append(env, kv)
		}
		env = append(env, "HOME="+opts.home)
		td, err := os.MkdirTemp("", "yolo-matched-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(td)

		snapshot := filepath.Join(td, "snapshot")
		identity, err := freezeSnapshot(opts.repo, snapshot)
		if err != nil {
			return "", err
		}
		shipped, guest, err := binaryLists(filepath.Join(snapshot, "scripts", "stage-source-bundle.sh"))
		if err != nil {
			return "", err
		}
		hostOS, hostArch, err := hostPlatform(snapshot)
		if err != nil {
			return "", err
		}
		output := filepath.Join(td, "bundle")
		if err := assembleBundle(snapshot, output, identity, "installed", version, commit); err != nil {
			return "", err
		}
		launcher := filepath.Join(output, "bin", "yolo")
		gobin := opts.gobin
		if gobin == "" {
			gobin, err = resolveGobin("")
			if err != nil {
				return "", err
			}
		}
		mig := exec.Command(launcher, "internal", "migrate-host", "--gobin="+gobin, "--name="+opts.name)
		mig.Env = env
		mig.Stdout = os.Stdout
		mig.Stderr = os.Stderr
		if err := mig.Run(); err != nil {
			return "", err
		}
		if _, err := publishInstallGeneration(launcher, filepath.Join(output, "share", "yolo-jail"), identity, env, shipped, guest, hostOS, hostArch); err != nil {
			return "", err
		}
		installed, err := atomicInstallLauncher(launcher, gobin, opts.name)
		if err != nil {
			return "", err
		}
		if resolved, err := exec.LookPath(opts.name); err == nil {
			realResolved, _ := filepath.EvalSymlinks(resolved)
			realInstalled, _ := filepath.EvalSymlinks(installed)
			if realResolved != realInstalled {
				fmt.Fprintf(os.Stderr, "\n⚠ WARNING: this install is NOT the %s your shell runs.\n    installed:  %s\n    resolves:   %s\n  Every launch will keep using the older one. Put %s ahead of it on PATH (or remove %s), then run 'hash -r'.\n\n", opts.name, installed, resolved, gobin, resolved)
			}
			if resolved != installed {
				fmt.Fprintf(os.Stderr, "⚠ PATH resolves %s to %s, not the copy just installed at %s.\n  Remove the other install, or put %s earlier in PATH.\n", opts.name, resolved, installed, gobin)
			}
		}
		return installed, nil

	default:
		return "", fmt.Errorf("unknown matched bundle mode: %s", opts.mode)
	}
}

func runBundleCLI(args []string) error {
	if len(args) < 1 {
		return errors.New("usage: bundle <build-dev|dev|install> [flags] [-- args...]")
	}
	mode := args[0]
	rest := args[1:]
	var forwarded []string
	for i, a := range rest {
		if a == "--" {
			forwarded = rest[i+1:]
			rest = rest[:i]
			break
		}
	}
	fs := flag.NewFlagSet("bundle "+mode, flag.ContinueOnError)
	repo := fs.String("repo", "", "repo root")
	home := fs.String("home", "", "home dir")
	gobin := fs.String("gobin", "", "GOBIN override")
	name := fs.String("name", "yolo", "launcher name")
	argv0 := fs.String("argv0", "", "argv0 override for dev mode")
	cwd := fs.String("cwd", "", "working directory to chdir to before exec")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if _, err := validateName(*name); err != nil {
		return err
	}
	if *repo == "" {
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		*repo = wd
	}
	if *home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		*home = h
	}
	res, err := bundleCommand(bundleOpts{
		repo:  *repo,
		mode:  mode,
		home:  *home,
		gobin: *gobin,
		name:  *name,
		argv0: *argv0,
		cwd:   *cwd,
		args:  forwarded,
	})
	if err != nil {
		return err
	}
	if mode == "build-dev" && res != "" {
		fmt.Println(res)
	}
	if mode == "install" && res != "" {
		reportInstalled(res, sourceVersion(*repo))
	}
	return nil
}
