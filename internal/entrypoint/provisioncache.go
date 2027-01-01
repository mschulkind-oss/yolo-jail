package entrypoint

// provisioncache.go is the warm-start proof for the container's provisioning stage (docs/design/
// container-boot-and-teardown-perf.md §2.11, CBT-D11). A record of the last provisioning run that
// exited 0 lets the stage skip `mise ls --missing` and `mise install`, and the bootstrap script,
// when a live check proves again what they would have proved. A hash match alone never skips:
// every answer below is a hit only when its digest matches AND the things it guarantees are
// still on disk. Anything it cannot prove runs the step as before.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/provision"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// provisionCacheFile is the record beside the other provisioning state in jailMainDir.
const provisionCacheFile = "provision-cache.json"

// provisionCacheRecord is what the last successful provisioning stage left behind.
type provisionCacheRecord struct {
	MiseDigest      string   `json:"mise_digest"`
	MiseDirs        []string `json:"mise_dirs"`
	BootstrapDigest string   `json:"bootstrap_digest"`
	BootstrapOK     bool     `json:"bootstrap_ok"`
}

// provisionSkips is what this session's stage may skip. Each field is a hit under the rules in
// the file comment; a zero value runs the step.
type provisionSkips struct {
	mise      bool
	bootstrap bool
	// miseDigest and miseDirs are what this session's stage would record on success.
	miseDigest string
	miseDirs   []string
}

// miseConfigFiles are the files mise reads its configuration from on this jail: the workspace's
// four mise files and lock, the parents of the workspace, and the global and system configs.
func miseConfigFiles(e *Env) []string {
	return []string{
		"/mise.toml", "/.mise.toml", "/mise.jail.toml", "/.mise.jail.toml",
		"/workspace/mise.toml", "/workspace/.mise.toml", "/workspace/mise.jail.toml",
		"/workspace/.mise.jail.toml", "/workspace/mise.lock",
		filepath.Join(e.Home, ".config", "mise", "config.toml"),
		"/etc/mise/config.toml",
	}
}

// miseVersionFiles are files mise reads tool versions from when enabled. Their presence makes
// the mise answer unprovable, so the step runs.
var miseVersionFiles = []string{"/workspace/.nvmrc", "/workspace/.node-version", "/workspace/.python-version", "/workspace/.tool-versions"}

// miseDigest hashes the inputs mise resolves from: the session's mise keys, the resolved mise
// binary, every MISE_* variable, and each configuration file's presence and bytes. ok is false
// when the configuration uses a feature this proof does not cover (hooks, a template other than
// {{config_root}}, or a version file), so the step must run.
func miseDigest(e *Env) (digest string, ok bool) {
	for _, v := range miseVersionFiles {
		if _, err := os.Stat(v); err == nil {
			return "", false
		}
	}
	h := sha256.New()
	fmt.Fprintf(h, "key:%s\n", miseSessionKey(e))
	if bin, err := exec.LookPath("mise"); err == nil {
		fmt.Fprintf(h, "bin:%s\n", bin)
		if fi, err := os.Stat(bin); err == nil {
			fmt.Fprintf(h, "binstat:%d:%d\n", fi.Size(), fi.ModTime().UnixNano())
		}
	} else {
		return "", false
	}
	var miseEnv []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "MISE_") {
			miseEnv = append(miseEnv, kv)
		}
	}
	sort.Strings(miseEnv)
	for _, kv := range miseEnv {
		fmt.Fprintf(h, "env:%s\n", kv)
	}
	for _, p := range miseConfigFiles(e) {
		b, err := os.ReadFile(p)
		if err != nil {
			if os.IsNotExist(err) {
				fmt.Fprintf(h, "absent:%s\n", p)
				continue
			}
			return "", false
		}
		if bytes.Contains(b, []byte("hooks")) || bytes.Contains(bytes.ReplaceAll(b, []byte("{{config_root}}"), nil), []byte("{{")) {
			return "", false
		}
		fmt.Fprintf(h, "file:%s:%d\n", p, len(b))
		h.Write(b)
		h.Write([]byte("\n"))
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

// miseToolDirs lists the installed tool directories under the jail's mise data directory, each
// one resolved through symlinks. It returns nil when the data directory is unknown.
func miseToolDirs(e *Env) []string {
	data := e.Getenv("MISE_DATA_DIR")
	if data == "" {
		return nil
	}
	matches, _ := filepath.Glob(filepath.Join(data, "installs", "*", "*"))
	var dirs []string
	for _, m := range matches {
		if fi, err := os.Stat(m); err == nil && fi.IsDir() {
			dirs = append(dirs, m)
		}
	}
	sort.Strings(dirs)
	return dirs
}

// bootstrapDigest hashes the bootstrap script this session generated, without the retry hint,
// which quotes the launch's own command line and so differs between launches.
func bootstrapDigest(e *Env) string {
	script := BootstrapScript(e)
	script = strings.ReplaceAll(script, missingRetryQuoted(e), "")
	sum := sha256.Sum256([]byte(script))
	return hex.EncodeToString(sum[:])
}

// missingRetryQuoted is the retry hint the bootstrap prints when a program is missing, quoted as
// it is baked into the script (BootstrapScript). It is the one part of the script that varies
// between launches without changing what the script does.
func missingRetryQuoted(e *Env) string {
	return shquote.Quote("          " + paths.AllowMissingProgramsEnv + "=1 " + launchInvocation(e))
}

// readProvisionCache reads the record; a missing or unreadable record is an empty one.
func readProvisionCache() provisionCacheRecord {
	var rec provisionCacheRecord
	b, err := os.ReadFile(mainStatePath(provisionCacheFile))
	if err != nil {
		return rec
	}
	if json.Unmarshal(b, &rec) != nil {
		return provisionCacheRecord{}
	}
	return rec
}

// decideProvisionSkips computes what this session's stage may skip before it runs. The mise
// answer is a hit when the digest matches, the run is not --update, and every tool directory
// recorded after the last success still exists. The bootstrap answer additionally needs the mise
// answer (no Node version can have changed), a matching script digest, the last run having
// installed everything (BootstrapOK), every declared program still present as an executable,
// and no declared Node floor: a floor needs its own resolution proof, so its script runs.
func decideProvisionSkips(e *Env) provisionSkips {
	var s provisionSkips
	if e.Getenv(paths.LaunchUpdateEnv) == "1" {
		return s
	}
	rec := readProvisionCache()
	if d, ok := miseDigest(e); ok {
		s.miseDigest = d
		s.miseDirs = miseToolDirs(e)
		s.mise = rec.MiseDigest == d && recordedDirsExist(rec.MiseDirs)
	}
	if !s.mise {
		return s
	}
	s.bootstrap = rec.BootstrapOK && rec.BootstrapDigest == bootstrapDigest(e) &&
		allowMissingPrograms(e) == "" && len(declaredNodeFloors(e)) == 0 && programsPresent(e)
	return s
}

// recordedDirsExist reports whether every recorded tool directory still exists, following symlinks.
func recordedDirsExist(dirs []string) bool {
	for _, d := range dirs {
		if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
			return false
		}
	}
	return true
}

// programsPresent proves every declared readiness program is still an executable at its path.
// A program built from source, delivered by brew, or any other kind is not proven by presence, so
// it makes the answer false and the script runs.
func programsPresent(e *Env) bool {
	for _, p := range declaredReadyPrograms(e) {
		if p.inst.Kind != "npm" && p.inst.Kind != "native" {
			return false
		}
		fi, err := os.Stat(p.Bin)
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
			return false
		}
	}
	return true
}

// applySkips returns the stage with each proven step replaced by its no-op form. A step whose
// exact text is not in the stage is left alone, so an unmatched proof runs the step as before.
func applySkips(stage string, s provisionSkips) string {
	if s.mise {
		stage = strings.Replace(stage, provision.StepMiseInstall, provision.SkippedStep("mise_install"), 1)
	}
	if s.bootstrap {
		stage = strings.Replace(stage, provision.StepRunBootstrap, provision.SkippedStep("bootstrap"), 1)
	}
	return stage
}

// recordProvisionCache writes the record after a stage that exited 0. A failed stage clears it so
// the next launch proves nothing from it. The bootstrap is recorded as installed-everything only
// when no missing-program hatch was set: without the hatch, a missing program refuses the launch.
func recordProvisionCache(e *Env, s provisionSkips, rc int) {
	if rc != 0 {
		_ = os.Remove(mainStatePath(provisionCacheFile))
		return
	}
	rec := readProvisionCache()
	if s.miseDigest != "" {
		rec.MiseDigest = s.miseDigest
		rec.MiseDirs = s.miseDirs
	} else {
		rec.MiseDigest = ""
		rec.MiseDirs = nil
	}
	rec.BootstrapDigest = bootstrapDigest(e)
	rec.BootstrapOK = allowMissingPrograms(e) == ""
	b, err := json.Marshal(rec)
	if err != nil {
		return
	}
	_ = writeMainState(provisionCacheFile, string(b))
}
