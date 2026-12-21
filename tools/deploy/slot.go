package main

import (
	"bytes"
	"debug/buildinfo"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

const (
	yoloMain   = "github.com/mschulkind-oss/yolo-jail/cmd/yolo"
	devWrapper = "dev-wrapper.sh"
)

// legacyNames mirrors internal/hostmigrate.LegacyNames.
var legacyNames = map[string]bool{
	"yolo":                          true,
	"yolo-ps":                       true,
	"yolo-host-processes":           true,
	"yolo-claude-oauth-broker-host": true,
}

var replaceableKinds = map[string]bool{
	"absent":   true,
	"deployed": true,
	"dev":      true,
	"link":     true,
	"legacy":   true,
	"dangling": true,
}

type slotError struct {
	msg string
}

func (e *slotError) Error() string { return e.msg }

func cleanProbeEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "GIT_") || k == "YOLO_VERSION" || k == "YOLO_REPO_ROOT" {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func validateName(name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.Contains(name, "/") || strings.HasPrefix(name, "-") {
		return "", &slotError{fmt.Sprintf("launcher name %q is not a plain file name; pass one such as yolo-dev", name)}
	}
	for i := 0; i < len(name); i++ {
		if name[i] < 0x20 || name[i] == 0x7f {
			return "", &slotError{fmt.Sprintf("launcher name %q is not a plain file name; pass one such as yolo-dev", name)}
		}
	}
	if strings.HasSuffix(name, ".test") {
		return "", &slotError{fmt.Sprintf("launcher name %q ends in .test, which yolo reads as a Go test binary; pass another name, such as yolo-dev", name)}
	}
	return name, nil
}

func nameArg(name string) string {
	if name == "yolo" {
		return ""
	}
	return " " + name
}

func resolveGobin(explicit string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	cmd := exec.Command("go", "env", "GOBIN")
	cmd.Env = cleanProbeEnv()
	out, err := cmd.Output()
	if err != nil {
		return "", &slotError{fmt.Sprintf("cannot ask Go for GOBIN (%v); install Go (`just setup`) or pass --gobin", err)}
	}
	if raw := strings.TrimSpace(string(out)); raw != "" {
		return raw, nil
	}
	cmd = exec.Command("go", "env", "GOPATH")
	cmd.Env = cleanProbeEnv()
	out, err = cmd.Output()
	if err != nil {
		return "", &slotError{fmt.Sprintf("cannot ask Go for GOBIN (%v); install Go (`just setup`) or pass --gobin", err)}
	}
	return filepath.Join(strings.TrimSpace(string(out)), "bin"), nil
}

func goMainPackage(path string) string {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return ""
	}
	return info.Path
}

func isYoloBuild(path string) bool {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Mode()&0o111 == 0 {
		return false
	}
	return goMainPackage(path) == yoloMain
}

func versionFields(path string) map[string]string {
	if !isYoloBuild(path) {
		return nil
	}
	cmd := exec.Command(path, "--version", "--full")
	cmd.Env = cleanProbeEnv()
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	fields := make(map[string]string)
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(line, ": ")
		if ok {
			fields[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return fields
}

func describeYolo(path string) string {
	fields := versionFields(path)
	kind, stamp := fields["build kind"], fields["build stamp"]
	switch kind {
	case "installed":
		return strings.TrimSpace("the deployed yolo launcher " + stamp)
	case "development":
		return strings.TrimSpace("a yolo development build " + stamp)
	}
	if stamp != "" {
		return "a yolo binary " + stamp
	}
	return "a yolo binary"
}

func inPythonVenv(target string) bool {
	parent := filepath.Base(filepath.Dir(target))
	if parent != "bin" && parent != "Scripts" {
		return false
	}
	_, err := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(target)), "pyvenv.cfg"))
	return err == nil
}

func hasPythonShebang(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var buf [256]byte
	n, _ := f.Read(buf[:])
	line := buf[:n]
	if idx := bytes.IndexByte(line, '\n'); idx >= 0 {
		line = line[:idx]
	}
	return bytes.HasPrefix(line, []byte("#!")) && bytes.Contains(line, []byte("python"))
}

func isDevWrapperTarget(target string) bool {
	return filepath.Base(target) == devWrapper && filepath.Base(filepath.Dir(target)) == "scripts"
}

func classifySlot(slot, repo string) (string, string) {
	st, err := os.Lstat(slot)
	if err != nil {
		if os.IsNotExist(err) {
			return "absent", "nothing"
		}
		return "foreign", fmt.Sprintf("unreadable path (%v)", err)
	}
	if st.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(slot)
		if err != nil {
			return "dangling", "an unreadable symlink"
		}
		abs := target
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(filepath.Dir(slot), target)
		}
		if _, err := os.Stat(abs); err != nil {
			what := "symlink"
			if isDevWrapperTarget(target) {
				what = "dev launcher link"
			}
			return "dangling", fmt.Sprintf("a dangling %s to %s", what, target)
		}
		resolved, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return "dangling", fmt.Sprintf("a dangling symlink to %s", target)
		}
		if isDevWrapperTarget(target) {
			checkout := filepath.Dir(filepath.Dir(resolved))
			if repo == "" {
				return "dev", fmt.Sprintf("the dev launcher for the checkout at %s", checkout)
			}
			repoReal, err := filepath.EvalSymlinks(repo)
			if err == nil && checkout == repoReal {
				return "dev", fmt.Sprintf("the dev launcher for the checkout at %s", checkout)
			}
			return "other-dev", fmt.Sprintf("the dev launcher for another checkout, at %s", checkout)
		}
		if isYoloBuild(resolved) {
			return "link", fmt.Sprintf("a symlink to %s at %s", describeYolo(resolved), resolved)
		}
		if legacyNames[filepath.Base(slot)] && inPythonVenv(abs) {
			return "legacy", fmt.Sprintf("a pre-Go Python yolo-jail console script linking into %s", filepath.Dir(filepath.Dir(abs)))
		}
		return "foreign", fmt.Sprintf("a symlink to %s, which is not a yolo build", target)
	}
	if st.Mode().IsRegular() {
		if isYoloBuild(slot) {
			return "deployed", describeYolo(slot)
		}
		if legacyNames[filepath.Base(slot)] && hasPythonShebang(slot) {
			return "legacy", "a pre-Go Python yolo script"
		}
		return "foreign", "a file that is not a yolo build"
	}
	if st.IsDir() {
		return "foreign", "a directory"
	}
	return "foreign", fmt.Sprintf("a special file (mode %#o)", st.Mode())
}

func checkSlot(slot, mode, repo string) (string, string, error) {
	kind, desc := classifySlot(slot, repo)
	other := "deploy yolo-stable"
	if mode == "dev" {
		other = "deploy-dev yolo-dev"
	}
	if kind == "other-dev" {
		return "", "", &slotError{fmt.Sprintf(
			"%s is %s; it was left untouched.\n  Run `just deploy-dev%s` in that checkout, or remove the link (rm %s) and re-run here; or install under another name: just %s",
			slot, desc, nameArg(filepath.Base(slot)), slot, other,
		)}
	}
	if !replaceableKinds[kind] {
		return "", "", &slotError{fmt.Sprintf(
			"%s holds %s; it is not something `just deploy` or `just deploy-dev` installed, so it was left untouched.\n  Inspect it (ls -l %s), move it aside if it is yours to replace, and re-run; or keep it and install under another name: just %s",
			slot, desc, slot, other,
		)}
	}
	return kind, desc, nil
}

// sourceVersion is the version a checkout's build will carry: the git describe that
// bundleCommand stamps into the launcher (sourceStamps), so the deploy output names the
// version being installed, not the one it replaces.
func sourceVersion(repo string) string {
	v, _ := sourceStamps(repo)
	return stampLabel(v)
}

// reportInstalled names the launcher just written and the version it carries.
func reportInstalled(installed, ver string) {
	fmt.Printf("Installed %s (%s)\n", installed, ver)
}

// reportReplaced names the launcher a deploy replaced and the version that replaces it.
func reportReplaced(desc, ver string) {
	fmt.Printf("Replaced %s with %s.\n", desc, ver)
}

// stampLabel names a version for human output; an empty stamp (no git) says so.
func stampLabel(v string) string {
	if v == "" {
		return "unknown"
	}
	return v
}

func reportSlot(slot, kind, desc string) {
	if kind == "absent" {
		fmt.Printf("Launcher slot %s: empty.\n", slot)
	} else {
		fmt.Printf("Launcher slot %s: replacing %s.\n", slot, desc)
	}
}

func warnSlotPath(slot string) {
	name := filepath.Base(slot)
	resolved, err := exec.LookPath(name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "⚠ %s is not on PATH, so `%s` does not run this launcher yet. Add %s to PATH, then run 'hash -r'.\n", filepath.Dir(slot), name, filepath.Dir(slot))
		return
	}
	absResolved, _ := filepath.Abs(resolved)
	absSlot, _ := filepath.Abs(slot)
	if absResolved != absSlot {
		fmt.Fprintf(os.Stderr, "⚠ PATH resolves %s to %s, not %s. Remove that one or put %s earlier in PATH, then run 'hash -r'.\n", name, resolved, slot, filepath.Dir(slot))
	}
}

type launcherEntry struct {
	path      string
	kind      string
	buildKind string
	desc      string
}

func listLaunchers(gobin string) []launcherEntry {
	entries, err := os.ReadDir(gobin)
	if err != nil {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var out []launcherEntry
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(gobin, e.Name())
		kind, desc := classifySlot(p, "")
		switch kind {
		case "deployed", "link":
			realP, err := filepath.EvalSymlinks(p)
			if err != nil {
				realP = p
			}
			out = append(out, launcherEntry{path: p, kind: kind, buildKind: versionFields(realP)["build kind"], desc: desc})
		case "dev":
			out = append(out, launcherEntry{path: p, kind: kind, buildKind: "development", desc: desc})
		}
	}
	return out
}

func checkNoOtherDeployed(slot string) error {
	mine, _ := filepath.EvalSymlinks(slot)
	for _, entry := range listLaunchers(filepath.Dir(slot)) {
		if entry.buildKind != "installed" {
			continue
		}
		otherReal, _ := filepath.EvalSymlinks(entry.path)
		if otherReal == mine {
			continue
		}
		other := filepath.Base(entry.path)
		sName := filepath.Base(slot)
		return &slotError{fmt.Sprintf(
			"%s is another deployed launcher (%s). Deployed launchers share ONE installed flake bundle, so deploying %s would make %s refuse to launch. Nothing was changed. Choose one:\n"+
				"  just deploy-dev%s   # make %s the dev launcher, then re-run just deploy%s\n"+
				"  just deploy%s       # redeploy %s instead; %s then refuses until it is redeployed or made the dev launcher\n"+
				"  just undeploy%s     # remove %s (a stale copy, say), then re-run just deploy%s",
			entry.path, entry.desc, sName, other,
			nameArg(other), other, nameArg(sName),
			nameArg(other), other, sName,
			nameArg(other), other, nameArg(sName),
		)}
	}
	return nil
}

// installBundle is the install step slotDeploy runs; a test substitutes it to exercise the deploy
// output without a nix bundle build.
var installBundle = bundleCommand

func slotDeploy(repo, home, gobin, name string) (string, error) {
	validName, err := validateName(name)
	if err != nil {
		return "", err
	}
	slot := filepath.Join(gobin, validName)
	kind, desc, err := checkSlot(slot, "deploy", repo)
	if err != nil {
		return "", err
	}
	if err := checkNoOtherDeployed(slot); err != nil {
		return "", err
	}
	reportSlot(slot, kind, desc)
	ver := sourceVersion(repo)
	installed, err := installBundle(bundleOpts{
		repo:  repo,
		mode:  "install",
		home:  home,
		gobin: gobin,
		name:  validName,
	})
	if err != nil {
		return "", err
	}
	reportInstalled(installed, ver)
	if kind == "dev" {
		fmt.Printf("Switched %s from the dev launcher to a deployed one (%s); `just deploy-dev%s` switches it back.\n", validName, ver, nameArg(validName))
	} else if kind != "absent" {
		reportReplaced(desc, ver)
	}
	return slot, nil
}

func slotDeployDev(repo, gobin, name string) (string, error) {
	validName, err := validateName(name)
	if err != nil {
		return "", err
	}
	slot := filepath.Join(gobin, validName)
	repoReal, err := filepath.EvalSymlinks(repo)
	if err != nil {
		repoReal = repo
	}
	wrapper := filepath.Join(repoReal, "scripts", devWrapper)
	st, err := os.Stat(wrapper)
	if err != nil || !st.Mode().IsRegular() || st.Mode()&0o111 == 0 {
		return "", &slotError{fmt.Sprintf("%s is missing or not executable; run deploy-dev from a yolo-jail checkout", wrapper)}
	}
	kind, desc, err := checkSlot(slot, "dev", repo)
	if err != nil {
		return "", err
	}
	reportSlot(slot, kind, desc)
	if err := os.MkdirAll(gobin, 0o755); err != nil {
		return "", err
	}
	staged := filepath.Join(gobin, fmt.Sprintf(".%s-dev-%s", validName, randomHex16()))
	if err := os.Symlink(wrapper, staged); err != nil {
		return "", err
	}
	if err := os.Rename(staged, slot); err != nil {
		_ = os.Remove(staged)
		return "", err
	}
	fmt.Printf("Installed %s -> %s (checkout %s): every run builds (or reuses) a bundle matched to this checkout. `just deploy%s` switches %s back to a deployed launcher.\n",
		slot, wrapper, sourceVersion(repoReal), nameArg(validName), validName)
	switch kind {
	case "deployed":
		fmt.Printf("Replaced the deployed launcher. Its installed flake bundle is kept for any other deployed launcher; `just undeploy%s` removes %s.\n", nameArg(validName), validName)
	case "absent", "dev":
	default:
		fmt.Printf("Replaced %s.\n", desc)
	}
	warnSlotPath(slot)
	return slot, nil
}

func runSlotCLI(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: slot <inspect|path|list|deploy|deploy-dev> [flags]")
	}
	cmd := args[0]
	fs := flag.NewFlagSet("slot "+cmd, flag.ContinueOnError)
	name := fs.String("name", "yolo", "launcher name")
	gobinFlag := fs.String("gobin", "", "GOBIN override")
	repoFlag := fs.String("repo", "", "repo root")
	homeFlag := fs.String("home", "", "home directory")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if (cmd == "deploy" || cmd == "deploy-dev") && os.Getenv("YOLO_VERSION") != "" {
		return fmt.Errorf("'just %s' is host-only — refusing inside a jail (YOLO_VERSION set). Run it on the host; in a jail, test Go changes with: just dev -- <args>", cmd)
	}
	gobin, err := resolveGobin(*gobinFlag)
	if err != nil {
		return err
	}
	validName, err := validateName(*name)
	if err != nil {
		return err
	}
	repo := *repoFlag
	if (cmd == "deploy" || cmd == "deploy-dev") && repo == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		repo = cwd
	}
	if repo != "" {
		if r, err := filepath.EvalSymlinks(repo); err == nil {
			repo = r
		}
	}
	home := *homeFlag
	if home == "" {
		home, _ = os.UserHomeDir()
	}

	switch cmd {
	case "path":
		fmt.Println(filepath.Join(gobin, validName))
	case "inspect":
		kind, desc := classifySlot(filepath.Join(gobin, validName), repo)
		fmt.Printf("%s\t%s\n", kind, desc)
	case "list":
		for _, l := range listLaunchers(gobin) {
			bk := l.buildKind
			if bk == "" {
				bk = "-"
			}
			fmt.Printf("%s\t%s\t%s\t%s\n", l.path, l.kind, bk, l.desc)
		}
	case "deploy":
		_, err = slotDeploy(repo, home, gobin, validName)
	case "deploy-dev":
		_, err = slotDeployDev(repo, gobin, validName)
	default:
		return fmt.Errorf("unknown slot subcommand %q", cmd)
	}
	var se *slotError
	if errors.As(err, &se) {
		return errors.New(se.msg)
	}
	return err
}
