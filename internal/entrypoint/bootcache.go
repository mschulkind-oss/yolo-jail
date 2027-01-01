package entrypoint

// bootcache.go is the fail-closed input-digest cache for the boot's two expensive artifact
// families (docs/design/container-boot-and-teardown-perf.md §2.5, CBT-D5):
//
//	launch_dir  generate_shims → generate_agent_launchers → generate_package_manager_launchers
//	            → deliver_launch_flags, into the block, launch, floor-pending and private dirs
//	ca_bundle   generate_ca_bundle, into the CA bundle, extras and env files
//	ld_cache    generate_ld_cache, the saved /run/ld.so.cache (ldcache.go)
//
// A record holds the digest of every input the family reads, each output's mode and SHA-256,
// the CA variables the family exported, and the ordered warnings and notes it printed. A hit
// needs ALL of: the digest matches, every output passes os.Lstat as a regular file with the
// recorded permission bits and content hash, and no file the record does not name sits in a
// family directory. The record lives in an agent-writable directory, so it is trusted for
// nothing but "these were the inputs": the bytes on disk are re-proved on every hit.
//
// Any miss, unreadable or corrupt record, symlink, extra file, tampered byte or I/O error
// falls through to full generation, which then rewrites the record best-effort. The cache
// never fails a boot. A hit replays every recorded warning and note: a disclosure is never
// suppressible (OQ-RO3, docs/reference/report-tiers.md).

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

const (
	bootCacheFileName = ".boot-cache.json"
	bootCacheVersion  = 1

	familyLaunchDir = "launch_dir"
	familyCABundle  = "ca_bundle"
)

type bootCacheOutput struct {
	SHA256 string `json:"sha256"`
	Mode   uint32 `json:"mode"`
}

// bootCacheLine is one recorded disclosure; Warn false is a boot-log-only note.
type bootCacheLine struct {
	Warn bool   `json:"warn"`
	Text string `json:"text"`
}

type bootCacheRecord struct {
	InputDigest string                     `json:"input_digest"`
	Outputs     map[string]bootCacheOutput `json:"outputs"`
	Absent      []string                   `json:"absent,omitempty"`
	Env         map[string]string          `json:"env,omitempty"`
	Lines       []bootCacheLine            `json:"lines,omitempty"`
}

type bootCacheFile struct {
	Version  int                        `json:"version"`
	Families map[string]bootCacheRecord `json:"families"`
	Surfaces map[string]bootCacheRecord `json:"surfaces,omitempty"`
}

// bootCacheState is the one pass's cache bookkeeping, on the Env the boot runs.
type bootCacheState struct {
	launchDigest string
	launchHit    bool
	launchActive bool
	launchFails  int
	launchErr    bool
	// lines are the disclosures the family's generators themselves printed, captured per
	// generator call (never the step runner's progress or timing lines, which run outside it).
	lines []bootCacheLine
}

func (e *Env) bootCachePath() string { return filepath.Join(e.GeneratedBinDir(), bootCacheFileName) }

func (e *Env) launchDirs() []string {
	return []string{e.BlockDir(), e.LaunchDir(), e.FloorPendingDir(), e.PrivateClientDir()}
}

// ---- reading and writing the record file ------------------------------------------------

func readBootCache(e *Env) bootCacheFile {
	empty := bootCacheFile{Version: bootCacheVersion, Families: map[string]bootCacheRecord{}}
	info, err := os.Lstat(e.bootCachePath())
	if err != nil || !info.Mode().IsRegular() {
		return empty
	}
	raw, err := os.ReadFile(e.bootCachePath())
	if err != nil {
		return empty
	}
	var f bootCacheFile
	if json.Unmarshal(raw, &f) != nil || f.Version != bootCacheVersion || f.Families == nil {
		return empty
	}
	return f
}

// storeBootCache records one family, best-effort: a failure here changes nothing but the next
// boot's hit.
func storeBootCache(e *Env, family string, rec bootCacheRecord) {
	f := readBootCache(e)
	f.Families[family] = rec
	writeBootCacheFile(e, f)
}

// dropBootCacheFamily removes one family's record, best-effort. A family that must not be replayed
// until it has run again (ld_cache, before its ldconfig starts) is dropped first, so a failed run
// leaves no record behind.
func dropBootCacheFamily(e *Env, family string) {
	f := readBootCache(e)
	if _, ok := f.Families[family]; !ok {
		return
	}
	delete(f.Families, family)
	writeBootCacheFile(e, f)
}

func writeBootCacheFile(e *Env, f bootCacheFile) {
	raw, err := json.Marshal(f)
	if err != nil {
		return
	}
	if err := os.MkdirAll(e.GeneratedBinDir(), 0o755); err != nil {
		return
	}
	_, _ = WriteInPlaceIfChanged(e.bootCachePath(), append(raw, '\n'), 0o644)
}

// ---- output snapshot and verification -----------------------------------------------------

func hashFile(path string) (string, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), true
}

// snapshotFiles records the named files and every file under dirs. It reports false when
// anything cannot be recorded faithfully (a symlink, a device, an unreadable file): such a
// generation is simply not cached.
func snapshotFiles(files, absentOK, dirs []string) (outputs map[string]bootCacheOutput, absent []string, ok bool) {
	outputs = map[string]bootCacheOutput{}
	add := func(path string, info fs.FileInfo) bool {
		if !info.Mode().IsRegular() {
			return false
		}
		sum, ok := hashFile(path)
		if !ok {
			return false
		}
		outputs[path] = bootCacheOutput{SHA256: sum, Mode: uint32(info.Mode().Perm())}
		return true
	}
	for _, p := range files {
		info, err := os.Lstat(p)
		if err != nil {
			return nil, nil, false
		}
		if !add(p, info) {
			return nil, nil, false
		}
	}
	for _, p := range absentOK {
		info, err := os.Lstat(p)
		switch {
		case err == nil:
			if !add(p, info) {
				return nil, nil, false
			}
		case os.IsNotExist(err):
			absent = append(absent, p)
		default:
			return nil, nil, false
		}
	}
	for _, d := range dirs {
		if _, err := os.Lstat(d); os.IsNotExist(err) {
			continue
		}
		bad := false
		err := filepath.WalkDir(d, func(p string, de fs.DirEntry, err error) error {
			if err != nil {
				bad = true
				return err
			}
			if de.IsDir() {
				return nil
			}
			info, err := de.Info()
			if err != nil || !add(p, info) {
				bad = true
				return fs.SkipAll
			}
			return nil
		})
		if err != nil || bad {
			return nil, nil, false
		}
	}
	sort.Strings(absent)
	return outputs, absent, true
}

// verifyOutputs is the hit check's on-disk half. dirs are walked for files the record does not
// name: an extra file, a symlink or any non-regular entry is a miss.
func verifyOutputs(rec bootCacheRecord, dirs []string) bool {
	for path, want := range rec.Outputs {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || uint32(info.Mode().Perm()) != want.Mode {
			return false
		}
		if sum, ok := hashFile(path); !ok || sum != want.SHA256 {
			return false
		}
	}
	for _, path := range rec.Absent {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return false
		}
	}
	for _, d := range dirs {
		if _, err := os.Lstat(d); os.IsNotExist(err) {
			continue
		}
		clean := true
		err := filepath.WalkDir(d, func(p string, de fs.DirEntry, err error) error {
			if err != nil {
				clean = false
				return err
			}
			if de.IsDir() {
				return nil
			}
			if _, named := rec.Outputs[p]; !named || !de.Type().IsRegular() {
				clean = false
				return fs.SkipAll
			}
			return nil
		})
		if err != nil || !clean {
			return false
		}
	}
	return true
}

func replayLines(e *Env, lines []bootCacheLine) {
	if e.warnedOnce == nil {
		e.warnedOnce = make(map[string]struct{})
	}
	for _, l := range lines {
		// A replayed line is one the miss already printed: mark it, so a later warnOnce /
		// noteOnce of the same text (the pack-skew readers) does not print it a second time.
		if l.Warn {
			e.warn(l.Text)
			e.warnedOnce[l.Text] = struct{}{}
		} else {
			e.note(l.Text)
			e.warnedOnce["note\x00"+l.Text] = struct{}{}
		}
	}
}

// ---- capturing what a generation prints ---------------------------------------------------

type bootCapture struct {
	mu               sync.Mutex
	lines            []bootCacheLine
	origErr, origLog io.Writer
}

type captureWriter struct {
	c    *bootCapture
	warn bool
	dst  io.Writer
	buf  bytes.Buffer
}

func (w *captureWriter) Write(p []byte) (int, error) {
	w.c.mu.Lock()
	w.buf.Write(p)
	for {
		raw := w.buf.Bytes()
		i := bytes.IndexByte(raw, '\n')
		if i < 0 {
			break
		}
		w.c.lines = append(w.c.lines, bootCacheLine{Warn: w.warn, Text: string(raw[:i])})
		w.buf.Next(i + 1)
	}
	w.c.mu.Unlock()
	if w.dst != nil {
		return w.dst.Write(p)
	}
	return len(p), nil
}

// startCapture tees e's two disclosure sinks. The originals still receive every byte.
func startCapture(e *Env) *bootCapture {
	c := &bootCapture{origErr: e.Stderr, origLog: e.LogOnly}
	e.Stderr = &captureWriter{c: c, warn: true, dst: c.origErr}
	e.LogOnly = &captureWriter{c: c, warn: false, dst: c.origLog}
	return c
}

func (c *bootCapture) stop(e *Env) []bootCacheLine {
	e.Stderr, e.LogOnly = c.origErr, c.origLog
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]bootCacheLine(nil), c.lines...)
}

// ---- input digests ------------------------------------------------------------------------

type digester struct {
	h interface{ Write([]byte) (int, error) }
}

func (d digester) str(parts ...string) {
	for _, p := range parts {
		_, _ = d.h.Write([]byte(p))
		_, _ = d.h.Write([]byte{0})
	}
}

func (d digester) file(path string) {
	info, err := os.Lstat(path)
	switch {
	case err != nil:
		d.str("file", path, "absent")
	case info.Mode()&os.ModeSymlink != 0:
		// The generators read through symlinks (os.ReadFile), so the target's bytes are the input: a
		// rotated certificate behind a symlink must miss, not replay the old bundle.
		target, _ := os.Readlink(path)
		if tinfo, err := os.Stat(path); err != nil || !tinfo.Mode().IsRegular() {
			d.str("file", path, "symlink", target, "unreadable")
			return
		}
		sum, _ := hashFile(path)
		d.str("file", path, "symlink", target, sum)
	case !info.Mode().IsRegular():
		d.str("file", path, "irregular", info.Mode().String())
	default:
		sum, _ := hashFile(path)
		d.str("file", path, sum)
	}
}

// listing digests a directory's entries. A missing directory and an empty one are the same input:
// a generator that creates an empty install prefix on the first boot must not turn the second
// boot's identical inputs into a miss.
func (d digester) listing(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		d.str("dir", dir, "unreadable")
		return
	}
	d.str("dir", dir)
	for _, en := range ents {
		d.str(en.Name(), en.Type().String())
	}
}

// buildStamp names the running binary by its content hash, so a new build never trusts a record
// the old one wrote, whatever its size, mtime or build flags (a hermetic build may carry the same
// mtime and size as the last one). Hashed once per process: the boot digests it twice.
var buildStampOnce struct {
	once sync.Once
	val  string
}

func buildStamp() string {
	buildStampOnce.once.Do(func() {
		var parts []string
		if bi, ok := debug.ReadBuildInfo(); ok {
			parts = append(parts, bi.Main.Version, bi.GoVersion)
			for _, s := range bi.Settings {
				parts = append(parts, s.Key+"="+s.Value)
			}
		}
		if exe, err := os.Executable(); err == nil {
			if raw, err := os.ReadFile(exe); err == nil {
				sum := sha256.Sum256(raw)
				parts = append(parts, "exe="+hex.EncodeToString(sum[:]))
			} else {
				parts = append(parts, "exe=unreadable")
			}
		} else {
			parts = append(parts, "exe=unknown")
		}
		buildStampOnce.val = strings.Join(parts, ";")
	})
	return buildStampOnce.val
}

// perLaunchEnv are the variables the launch sets fresh on every start (a new launch id, a new
// trace carrier). They reach no generator's output, so digesting them would only make every warm
// restart a miss.
var perLaunchEnv = map[string]bool{"YOLO_LAUNCH_ID": true, "YOLO_TRACEPARENT": true}

// digestEnvVars hashes every variable the Env carries except the per-launch ones, not a hand-kept
// list of readers: a generator that starts reading a new one is covered without anyone remembering
// to add it here.
func digestEnvVars(d digester, e *Env) {
	keys := make([]string, 0, len(e.Vars))
	for k := range e.Vars {
		if !perLaunchEnv[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		d.str("var", k, e.Vars[k])
	}
	for _, k := range []string{"HOME", "MISE_DATA_DIR", DarwinLoginPathEnv} {
		d.str("proc", k, os.Getenv(k))
	}
}

func digestPackTree(d digester, root string) {
	if root == "" {
		d.str("packs", "none")
		return
	}
	d.file(filepath.Join(root, packload.PackTreeRecordName))
	var packDirs []string
	if rec, ok, err := packload.ReadPackTreeRecord(root); err == nil && ok {
		for _, entry := range rec {
			packDirs = append(packDirs, filepath.Join(root, filepath.FromSlash(entry.Dir)))
		}
	} else {
		d.listing(root)
		if ents, err := os.ReadDir(root); err == nil {
			for _, en := range ents {
				if !en.IsDir() {
					continue
				}
				sub := filepath.Join(root, en.Name())
				if en.Name() == "_official" {
					d.listing(sub)
					if offEnts, err := os.ReadDir(sub); err == nil {
						for _, oe := range offEnts {
							if oe.IsDir() {
								packDirs = append(packDirs, filepath.Join(sub, oe.Name()))
							}
						}
					}
					continue
				}
				packDirs = append(packDirs, sub)
			}
		}
	}
	for _, packDir := range packDirs {
		d.str("packdir", packDir)
		d.file(filepath.Join(packDir, "pack.toml"))
		d.file(filepath.Join(packDir, "pack.json"))
		d.file(filepath.Join(packDir, "pack.jsonc"))
		d.file(filepath.Join(packDir, ".claude-plugin", "plugin.json"))
		p, _ := packload.LoadDirStagedForUse(packDir, "")
		if p == nil || p.Decl == nil {
			continue
		}
		for _, c := range p.Decl.Contributions() {
			if c.Kind != packdecl.KindFiles || !strings.HasPrefix(c.Into, programCompatibilityDir+"/") {
				continue
			}
			staged := packdecl.StagedSourcePath(c.From)
			if staged != "" && staged != "." {
				d.file(filepath.Join(packDir, filepath.FromSlash(staged)))
			}
		}
	}
}

// isLaunchDirOutput reports whether dir is one of the family's own output directories: BootPath
// names the block and launch dirs too, and the generators rewrite those every pass, so listing them
// as inputs would make every second pass a miss.
func isLaunchDirOutput(e *Env, dir string) bool {
	for _, out := range e.launchDirs() {
		if filepath.Clean(out) == filepath.Clean(dir) {
			return true
		}
	}
	return false
}

func launchDirDigest(e *Env) string {
	h := sha256.New()
	d := digester{h}
	d.str("boot-cache", string(rune(bootCacheVersion)), familyLaunchDir, buildStamp(), runtime.GOOS, runtime.GOARCH,
		e.Home, e.WorkspaceDir(), e.ShimBinDir)
	digestEnvVars(d, e)
	digestPackTree(d, e.Getenv("YOLO_PACK_ROOT"))
	for _, dir := range strings.Split(imageProbePath(e), ":") {
		if dir != "" {
			digestListing(e, d, dir)
		}
	}
	// generate_shims' blocker and real-binary lookups read BootPath, which includes the per-home
	// install prefixes (NpmBin, GoBin, LocalBin) and the mise shims: a tool installed there after a
	// record was written must miss, not replay the old "not installed" verdict.
	for _, dir := range append(strings.Split(BootPath(e), ":"), e.MiseShims()) {
		if dir != "" && !isLaunchDirOutput(e, dir) {
			digestListing(e, d, dir)
		}
	}
	digestListing(e, d, filepath.Join(e.Home, AgentEnvDirRel))
	digestListing(e, d, filepath.Join(e.Home, AgentEnvDirRel, ProviderKeysSubdir))
	if target, err := os.Readlink(imageNodePath); err == nil {
		d.str("imagenode", target)
	}
	d.str("imagenodeversion", imageNodeVersion())
	digestListing(e, d, miseNodeStoreDir())
	for _, bin := range packageFloorNodes() {
		d.str("floornode", bin, nodeVersionAt(bin))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ---- the launch_dir family, driven from the boot step table -------------------------------

// launchDirStep wraps one of the four launch-dir generators. The first opens the family (and
// may satisfy the whole of it from a verified record), the last closes it by recording the
// outputs. Called outside the boot table (yolo check, a test) the wrapper is simply never
// used: the plain generators are unchanged.
func launchDirStep(first, last bool, fn func(*Env) error) func(*Env) error {
	return func(e *Env) error {
		if first {
			beginLaunchDirFamily(e)
		}
		st := e.bootCache
		if st != nil && st.launchHit {
			return nil
		}
		var c *bootCapture
		if st != nil && st.launchActive {
			c = startCapture(e)
		}
		err := fn(e)
		if c != nil {
			st.lines = append(st.lines, c.stop(e)...)
		}
		if err != nil && e.bootCache != nil {
			e.bootCache.launchErr = true
		}
		if last {
			endLaunchDirFamily(e, err)
		}
		return err
	}
}

// bootCachedGen is what the step runner runs for a generator step: the generator itself, or for a
// member of the launch_dir family the same generator behind the cache. The table keeps naming the
// plain generators, so what the boot runs stays readable (and pinned) from it.
func bootCachedGen(step string, gen func(*Env) error) func(*Env) error {
	switch step {
	case "generate_shims":
		return launchDirStep(true, false, gen)
	case "generate_agent_launchers", "generate_package_manager_launchers":
		return launchDirStep(false, false, gen)
	case "deliver_launch_flags":
		return launchDirStep(false, true, gen)
	}
	return gen
}

func beginLaunchDirFamily(e *Env) {
	st := &bootCacheState{}
	e.bootCache = st
	e.execInv = newExecInventory(e)
	digest := launchDirDigest(e)
	st.launchDigest = digest
	rec, ok := readBootCache(e).Families[familyLaunchDir]
	if ok && rec.InputDigest == digest && verifyOutputs(rec, e.launchDirs()) {
		st.launchHit = true
		e.note("boot_cache_hit=true family=" + familyLaunchDir)
		e.trace.Mark("boot_cache_hit.launch_dir.true")
		replayLines(e, rec.Lines)
		return
	}
	e.note("boot_cache_hit=false family=" + familyLaunchDir)
	e.trace.Mark("boot_cache_hit.launch_dir.false")
	st.launchActive = true
	st.launchFails = len(e.genFailures)
}

func endLaunchDirFamily(e *Env, lastErr error) {
	st := e.bootCache
	if st == nil || !st.launchActive {
		return
	}
	st.launchActive = false
	lines := st.lines
	if lastErr != nil || st.launchErr || len(e.genFailures) != st.launchFails {
		return
	}
	outputs, absent, ok := snapshotFiles(nil, nil, e.launchDirs())
	if !ok {
		return
	}
	storeBootCache(e, familyLaunchDir, bootCacheRecord{
		InputDigest: st.launchDigest, Outputs: outputs, Absent: absent, Lines: lines,
	})
}

// ---- the ca_bundle family -------------------------------------------------------------------

func caOutputs(e *Env) []string {
	return []string{filepath.Join(e.Home, caBundleRel), filepath.Join(e.Home, CAEnvFileRel)}
}

// applyCATrustCached is the generate_ca_bundle step: a verified record skips the PEM parsing and
// the writes, exports the recorded variables and replays the recorded disclosures.
func applyCATrustCached(e *Env) error {
	user := userCAValues(e)
	digest := caDigest(e, user)
	if rec, ok := readBootCache(e).Families[familyCABundle]; ok && rec.InputDigest == digest &&
		verifyOutputs(rec, nil) {
		e.note("boot_cache_hit=true family=" + familyCABundle)
		e.trace.Mark("boot_cache_hit.ca_bundle.true")
		keys := make([]string, 0, len(rec.Env))
		for k := range rec.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			setEnvBoth(e, k, rec.Env[k])
		}
		replayLines(e, rec.Lines)
		return nil
	}
	e.note("boot_cache_hit=false family=" + familyCABundle)
	e.trace.Mark("boot_cache_hit.ca_bundle.false")
	c := startCapture(e)
	vars, err := applyCATrustVars(e, user)
	lines := c.stop(e)
	if err != nil {
		return err
	}
	outputs, absent, ok := snapshotFiles(caOutputs(e), []string{filepath.Join(e.Home, ExtraCAFileRel)}, nil)
	if !ok {
		return nil
	}
	env := map[string]string{}
	for _, kv := range vars {
		env[kv[0]] = kv[1]
	}
	storeBootCache(e, familyCABundle, bootCacheRecord{
		InputDigest: digest, Outputs: outputs, Absent: absent, Env: env, Lines: lines,
	})
	return nil
}

func caDigest(e *Env, user map[string]string) string {
	h := sha256.New()
	d := digester{h}
	d.str("boot-cache", string(rune(bootCacheVersion)), familyCABundle, buildStamp(), e.Home)
	for _, k := range []string{"SSL_CERT_FILE", HostCAFileEnv, nodeExtraCAVar} {
		d.str("var", k, e.Getenv(k))
	}
	for _, k := range CABundleVars {
		d.str("var", k, e.Getenv(k))
	}
	ukeys := make([]string, 0, len(user))
	for k := range user {
		ukeys = append(ukeys, k)
	}
	sort.Strings(ukeys)
	for _, k := range ukeys {
		d.str("user", k, user[k])
	}
	paths := []string{e.Getenv("SSL_CERT_FILE"), e.Getenv(HostCAFileEnv)}
	paths = append(paths, splitPathList(e.Getenv(nodeExtraCAVar))...)
	paths = append(paths, splitPathList(user[nodeExtraCAVar])...)
	for _, p := range paths {
		if p = strings.TrimSpace(p); p != "" {
			d.file(p)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}
