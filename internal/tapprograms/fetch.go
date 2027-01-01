package tapprograms

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/nixchildren"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup"
)

const (
	// DefaultUpdateInterval matches hostfloor.DefaultUpdateInterval (1 hour, PT-D15).
	DefaultUpdateInterval = time.Hour

	busyRetries   = 3
	busyRetryWait = 2 * time.Second
	busyNeedle    = "Another active Homebrew process"
)

// CmdResult is the outcome of one host `brew` subprocess invocation.
type CmdResult struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
	Err      error
}

// FetchRequest asks Fetcher for one tap program's admitted binary on one jail platform.
type FetchRequest struct {
	Formula     string
	Bin         string
	RelPath     string
	Platform    string // "<goos>/<goarch>", e.g. "linux/arm64" or "darwin/arm64"
	HoldUpdates bool   // true when agent_updates holds the contributing pack (PT-D15)
}

// FetchResult is the admitted tap-store binary for a FetchRequest.
type FetchResult struct {
	Formula      string
	Platform     string
	Bin          string
	Digest       string
	Path         string
	Version      string
	FetchedAt    time.Time
	UsedLastGood bool
	HostLogPath  string
}

// FetchError is a yolo-generated refusal for a tap-program operation (PT-D2).
// Its Error() string NEVER contains raw brew stdout or stderr.
type FetchError struct {
	Category    string
	Formula     string
	Platform    string
	ExitCode    int
	HostLogPath string
	NextStep    string
}

func (e *FetchError) Error() string {
	var b strings.Builder
	b.WriteString(e.Category)
	if e.Formula != "" {
		b.WriteString(" for ")
		b.WriteString(e.Formula)
	}
	if e.Platform != "" {
		b.WriteString(" (")
		b.WriteString(e.Platform)
		b.WriteString(")")
	}
	if e.ExitCode != 0 {
		fmt.Fprintf(&b, " [exit %d]", e.ExitCode)
	}
	if e.HostLogPath != "" {
		fmt.Fprintf(&b, "; inspect sensitive host log: %s", e.HostLogPath)
	}
	if e.NextStep != "" {
		b.WriteString("; ")
		b.WriteString(e.NextStep)
	}
	return b.String()
}

// Fetcher runs host-side Homebrew tap fetches and manages the tap store.
type Fetcher struct {
	Dir            string
	LogDir         string
	UpdateInterval time.Duration
	LookPath       func(file string) (string, error)
	RunCmd         func(ctx context.Context, brewPath string, args []string, env []string) CmdResult
	Environ        func() []string
	Now            func() time.Time
	Sleep          func(time.Duration)
}

func (f *Fetcher) dir() string {
	if f.Dir != "" {
		return f.Dir
	}
	return paths.TapProgramsDir()
}

func (f *Fetcher) logDir() string {
	if f.LogDir != "" {
		return f.LogDir
	}
	if f.Dir != "" {
		return filepath.Join(f.Dir, "logs")
	}
	return paths.TapProgramsLogDir()
}

func (f *Fetcher) updateInterval() time.Duration {
	if f.UpdateInterval > 0 {
		return f.UpdateInterval
	}
	return DefaultUpdateInterval
}

func (f *Fetcher) lookPath(file string) (string, error) {
	if f.LookPath != nil {
		return f.LookPath(file)
	}
	return exec.LookPath(file)
}

func (f *Fetcher) environ() []string {
	if f.Environ != nil {
		return append([]string(nil), f.Environ()...)
	}
	return os.Environ()
}

func (f *Fetcher) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

func (f *Fetcher) sleep(d time.Duration) {
	if f.Sleep != nil {
		f.Sleep(d)
		return
	}
	time.Sleep(d)
}

func (f *Fetcher) runCmd(ctx context.Context, brewPath string, args []string, env []string) CmdResult {
	if f.RunCmd != nil {
		return f.RunCmd(ctx, brewPath, args, env)
	}
	// Ctrl-C ends brew and its children too: brew leads its own group, outside the terminal's.
	ctx, stop := procgroup.InterruptContext(ctx)
	defer stop()
	cmd := procgroup.Command(ctx, brewPath, args...)
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := nixchildren.RunChild(cmd)
	exitCode := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			exitCode = ee.ExitCode()
		} else {
			exitCode = -1
		}
	}
	return CmdResult{
		Stdout:   stdout.Bytes(),
		Stderr:   stderr.Bytes(),
		ExitCode: exitCode,
		Err:      err,
	}
}

// brewEnv constructs brew's environment from yolo's own process environment plus
// HOMEBREW_NO_INSTALL_CLEANUP=1 (and HOMEBREW_NO_AUTO_UPDATE=1 on non-update calls).
// It never adds any credential variable (PT-D2, PT-D17).
func (f *Fetcher) brewEnv(isUpdate bool) []string {
	env := f.environ()
	env = setEnv(env, "HOMEBREW_NO_INSTALL_CLEANUP", "1")
	if !isUpdate {
		env = setEnv(env, "HOMEBREW_NO_AUTO_UPDATE", "1")
	}
	return env
}

func setEnv(env []string, key, val string) []string {
	prefix := key + "="
	for i, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			env[i] = prefix + val
			return env
		}
	}
	return append(env, prefix+val)
}

// openSensitiveLog creates a 0600 log file inside the 0700 sensitive host log directory (PT-D2).
func (f *Fetcher) openSensitiveLog(prefix string) (string, *os.File, error) {
	ld := f.logDir()
	if err := os.MkdirAll(ld, 0o700); err != nil {
		return "", nil, fmt.Errorf("creating sensitive tap-program log dir: %w", err)
	}
	_ = os.Chmod(ld, 0o700)
	name := fmt.Sprintf("%s-%s.log", prefix, f.now().UTC().Format("20060102-150405.000000000"))
	p := filepath.Join(ld, name)
	file, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", nil, fmt.Errorf("creating sensitive tap-program log: %w", err)
	}
	return p, file, nil
}

func writeLogEntry(logFile *os.File, args []string, res CmdResult) {
	if logFile == nil {
		return
	}
	_, _ = fmt.Fprintf(logFile, "=== brew %s (exit=%d) ===\n", strings.Join(args, " "), res.ExitCode)
	if len(res.Stdout) > 0 {
		_, _ = fmt.Fprintf(logFile, "--- stdout ---\n%s\n", res.Stdout)
	}
	if len(res.Stderr) > 0 {
		_, _ = fmt.Fprintf(logFile, "--- stderr ---\n%s\n", res.Stderr)
	}
}

// runBrewWithRetry runs brew and retries up to busyRetries times (busyRetryWait apart)
// when brew exits with "Another active Homebrew process" (PT-D6).
func (f *Fetcher) runBrewWithRetry(ctx context.Context, brewPath string, args []string, isUpdate bool, logFile *os.File) CmdResult {
	env := f.brewEnv(isUpdate)
	var res CmdResult
	for attempt := 0; attempt <= busyRetries; attempt++ {
		res = f.runCmd(ctx, brewPath, args, env)
		writeLogEntry(logFile, args, res)
		if res.Err == nil && res.ExitCode == 0 {
			return res
		}
		if !isBusyResult(res) || attempt == busyRetries {
			return res
		}
		f.sleep(busyRetryWait)
	}
	return res
}

func isBusyResult(res CmdResult) bool {
	return bytes.Contains(res.Stderr, []byte(busyNeedle)) || bytes.Contains(res.Stdout, []byte(busyNeedle))
}

// Fetch executes the host-side tap fetch pipeline (steps 1–6 of §4.2) for req.
func (f *Fetcher) Fetch(ctx context.Context, req FetchRequest) (FetchResult, error) {
	goos, goarch, ok := strings.Cut(req.Platform, "/")
	if !ok || goos == "" || goarch == "" {
		return FetchResult{}, &FetchError{
			Category: "invalid jail platform",
			Formula:  req.Formula,
			Platform: req.Platform,
		}
	}
	tap := packdecl.BrewFormulaTap(req.Formula)
	if tap == "" {
		return FetchResult{}, &FetchError{
			Category: "invalid formula",
			Formula:  req.Formula,
			Platform: req.Platform,
			NextStep: "name a fully-qualified formula owner/tap/name",
		}
	}

	storeDir := f.dir()
	lastGood, _ := ReadRecord(storeDir, req.Formula, req.Platform, req.Bin, req.RelPath)
	lastGoodPath, hasLastGood := blobIntact(storeDir, lastGood)

	brewPath, err := f.lookPath("brew")
	if err != nil {
		if hasLastGood {
			return FetchResult{
				Formula:      req.Formula,
				Platform:     req.Platform,
				Bin:          req.Bin,
				Digest:       lastGood.Digest,
				Path:         lastGoodPath,
				Version:      sanitizeVersion(lastGood.Version),
				FetchedAt:    lastGood.FetchedAt,
				UsedLastGood: true,
			}, nil
		}
		return FetchResult{}, &FetchError{
			Category: "brew not found on launch PATH",
			Formula:  req.Formula,
			Platform: req.Platform,
			NextStep: "install Homebrew or add its directory to `host_path`, or bypass with YOLO_ALLOW_MISSING_PROGRAMS=1",
		}
	}

	logPath, logFile, err := f.openSensitiveLog("fetch")
	if err != nil {
		return FetchResult{}, err
	}
	defer func() { _ = logFile.Close() }()

	// Step 1 (PT-D16): check that the tap is already tapped; never run `brew tap`.
	tapRes := f.runBrewWithRetry(ctx, brewPath, []string{"tap"}, false, logFile)
	if tapRes.Err != nil || tapRes.ExitCode != 0 {
		if hasLastGood {
			return lastGoodResult(lastGood, lastGoodPath, logPath), nil
		}
		return FetchResult{}, &FetchError{
			Category:    "brew tap check failed",
			Formula:     req.Formula,
			Platform:    req.Platform,
			ExitCode:    tapRes.ExitCode,
			HostLogPath: logPath,
			NextStep:    "check your Homebrew installation on the host, or bypass with YOLO_ALLOW_MISSING_PROGRAMS=1",
		}
	}
	if !tapListed(tapRes.Stdout, tap) {
		return FetchResult{}, &FetchError{
			Category: "Homebrew tap is not tapped",
			Formula:  req.Formula,
			Platform: req.Platform,
			NextStep: fmt.Sprintf("run `brew tap %s` on the host, or bypass with YOLO_ALLOW_MISSING_PROGRAMS=1", tap),
		}
	}

	// Step 2 (PT-D15): evergreen `brew update` at most once per UpdateInterval under a host-wide
	// lock, unless agent_updates holds this pack and a last-good build already exists.
	if !(req.HoldUpdates && hasLastGood) {
		f.maybeBrewUpdate(ctx, storeDir, brewPath, logFile)
	}

	// Per-(formula, platform) lock covering steps 2b–6 (PT-D6).
	unlockPair, err := acquireLock(storeDir, "pair-"+pairLockKey(req.Formula, req.Platform))
	if err != nil {
		return FetchResult{}, err
	}
	defer unlockPair()

	// Re-read lastGood under the lock in case a concurrent launch just finished admitting it.
	lastGood, _ = ReadRecord(storeDir, req.Formula, req.Platform, req.Bin, req.RelPath)
	lastGoodPath, hasLastGood = blobIntact(storeDir, lastGood)

	// Step 2b: resolve formula version/checksum if `brew info` is available.
	version, checksum := f.probeFormulaMeta(ctx, brewPath, req.Formula, goos, goarch, logFile)
	if hasLastGood && version != "" && checksum != "" &&
		lastGood.Version == version && lastGood.ArchiveChecksum == checksum {
		return FetchResult{
			Formula:     req.Formula,
			Platform:    req.Platform,
			Bin:         req.Bin,
			Digest:      lastGood.Digest,
			Path:        lastGoodPath,
			Version:     sanitizeVersion(lastGood.Version),
			FetchedAt:   lastGood.FetchedAt,
			HostLogPath: logPath,
		}, nil
	}

	// Step 3: `brew fetch --formula --os=<goos> --arch=<goarch> <formula>` and `brew --cache`.
	fetchArgs := []string{"fetch", "--formula", "--os=" + goos, "--arch=" + goarch, req.Formula}
	fetchRes := f.runBrewWithRetry(ctx, brewPath, fetchArgs, false, logFile)
	if fetchRes.Err != nil || fetchRes.ExitCode != 0 {
		if hasLastGood {
			return lastGoodResult(lastGood, lastGoodPath, logPath), nil
		}
		return FetchResult{}, &FetchError{
			Category:    "brew fetch failed",
			Formula:     req.Formula,
			Platform:    req.Platform,
			ExitCode:    fetchRes.ExitCode,
			HostLogPath: logPath,
			NextStep:    "check HOMEBREW_GITHUB_API_TOKEN in your host launch environment and the sensitive host log (never paste it into jail-visible logs), or bypass with YOLO_ALLOW_MISSING_PROGRAMS=1",
		}
	}

	cacheArgs := []string{"--cache", "--formula", "--os=" + goos, "--arch=" + goarch, req.Formula}
	cacheRes := f.runBrewWithRetry(ctx, brewPath, cacheArgs, false, logFile)
	cachePath := lastNonEmptyLine(cacheRes.Stdout)
	if cacheRes.Err != nil || cacheRes.ExitCode != 0 || cachePath == "" {
		if hasLastGood {
			return lastGoodResult(lastGood, lastGoodPath, logPath), nil
		}
		return FetchResult{}, &FetchError{
			Category:    "brew cache path lookup failed",
			Formula:     req.Formula,
			Platform:    req.Platform,
			ExitCode:    cacheRes.ExitCode,
			HostLogPath: logPath,
			NextStep:    "check the sensitive host log on the host, or bypass with YOLO_ALLOW_MISSING_PROGRAMS=1",
		}
	}

	// Step 4: hash archive, extract binary, verify executable format (PT-D4).
	archiveRaw, err := os.ReadFile(cachePath)
	if err != nil {
		if hasLastGood {
			return lastGoodResult(lastGood, lastGoodPath, logPath), nil
		}
		return FetchResult{}, &FetchError{
			Category:    "cached brew download unreadable",
			Formula:     req.Formula,
			Platform:    req.Platform,
			HostLogPath: logPath,
			NextStep:    "check the sensitive host log on the host, or bypass with YOLO_ALLOW_MISSING_PROGRAMS=1",
		}
	}
	if checksum == "" {
		sum := sha256.Sum256(archiveRaw)
		checksum = hex.EncodeToString(sum[:])
	}

	binBytes, err := ExtractBinary(cachePath, req.Bin, req.RelPath)
	if err != nil {
		return FetchResult{}, &FetchError{
			Category:    "tap archive extraction failed: " + err.Error(),
			Formula:     req.Formula,
			Platform:    req.Platform,
			HostLogPath: logPath,
			NextStep:    "fix the formula or pack `path`, or bypass with YOLO_ALLOW_MISSING_PROGRAMS=1",
		}
	}
	if err := VerifyExecutable(binBytes, req.Platform); err != nil {
		return FetchResult{}, &FetchError{
			Category:    "tap binary verification failed: " + err.Error(),
			Formula:     req.Formula,
			Platform:    req.Platform,
			HostLogPath: logPath,
			NextStep:    "ensure the formula publishes a native build for " + req.Platform + ", or bypass with YOLO_ALLOW_MISSING_PROGRAMS=1",
		}
	}

	// Step 5: admit into content-addressed tap store (PT-D3).
	digest, admittedPath, err := Admit(storeDir, req.Bin, binBytes)
	if err != nil {
		return FetchResult{}, err
	}

	// Step 6: record last-good entry (preserving previous digest for retention, PT-D6).
	prevDigest := ""
	if lastGood != nil {
		if lastGood.Digest != digest {
			prevDigest = lastGood.Digest
		} else {
			prevDigest = lastGood.PreviousDigest
		}
	}
	now := f.now().UTC()
	rec := Record{
		Formula:         req.Formula,
		Platform:        req.Platform,
		Bin:             req.Bin,
		RelPath:         req.RelPath,
		Digest:          digest,
		PreviousDigest:  prevDigest,
		Version:         sanitizeVersion(version),
		ArchiveChecksum: checksum,
		FetchedAt:       now,
	}
	if err := WriteRecord(storeDir, rec); err != nil {
		return FetchResult{}, err
	}

	return FetchResult{
		Formula:     req.Formula,
		Platform:    req.Platform,
		Bin:         req.Bin,
		Digest:      digest,
		Path:        admittedPath,
		Version:     rec.Version,
		FetchedAt:   now,
		HostLogPath: logPath,
	}, nil
}

// InstallHost runs `brew install <formula>` on the host for `yolo host` when the binary is
// absent on the launch PATH (PT-D14). Uses the same launch-PATH brew, process env, and
// sensitive host-only output boundary as Fetch.
func (f *Fetcher) InstallHost(ctx context.Context, formula string) error {
	brewPath, err := f.lookPath("brew")
	if err != nil {
		return &FetchError{
			Category: "brew not found on launch PATH",
			Formula:  formula,
			NextStep: "install Homebrew or add its directory to `host_path`, or bypass with YOLO_ALLOW_MISSING_PROGRAMS=1",
		}
	}
	logPath, logFile, err := f.openSensitiveLog("host-install")
	if err != nil {
		return err
	}
	defer func() { _ = logFile.Close() }()

	res := f.runBrewWithRetry(ctx, brewPath, []string{"install", formula}, false, logFile)
	if res.Err != nil || res.ExitCode != 0 {
		return &FetchError{
			Category:    "brew install failed",
			Formula:     formula,
			ExitCode:    res.ExitCode,
			HostLogPath: logPath,
			NextStep:    "check HOMEBREW_GITHUB_API_TOKEN and the sensitive host log on the host, or bypass with YOLO_ALLOW_MISSING_PROGRAMS=1",
		}
	}
	return nil
}

func (f *Fetcher) maybeBrewUpdate(ctx context.Context, storeDir, brewPath string, logFile *os.File) {
	unlock, err := acquireLock(storeDir, "brew-update")
	if err != nil {
		return
	}
	defer unlock()

	last := readUpdateStamp(storeDir)
	now := f.now().UTC()
	if !last.IsZero() && now.Sub(last) < f.updateInterval() {
		return
	}
	res := f.runBrewWithRetry(ctx, brewPath, []string{"update"}, true, logFile)
	if res.Err == nil && res.ExitCode == 0 {
		_ = writeUpdateStamp(storeDir, now)
	}
}

func (f *Fetcher) probeFormulaMeta(ctx context.Context, brewPath, formula, goos, goarch string, logFile *os.File) (version, checksum string) {
	res := f.runBrewWithRetry(ctx, brewPath, []string{"info", "--json=v2", "--variations", formula}, false, logFile)
	if res.Err != nil || res.ExitCode != 0 || len(res.Stdout) == 0 {
		return "", ""
	}
	var payload struct {
		Formulae []struct {
			Versions struct {
				Stable string `json:"stable"`
			} `json:"versions"`
			Urls struct {
				Stable struct {
					Checksum string `json:"checksum"`
				} `json:"stable"`
			} `json:"urls"`
			Variations map[string]struct {
				Urls struct {
					Stable struct {
						Checksum string `json:"checksum"`
					} `json:"stable"`
				} `json:"urls"`
			} `json:"variations"`
		} `json:"formulae"`
	}
	if err := json.Unmarshal(res.Stdout, &payload); err != nil || len(payload.Formulae) == 0 {
		return "", ""
	}
	fm := payload.Formulae[0]
	version = sanitizeVersion(fm.Versions.Stable)
	// Look for a variation key matching goos/goarch if present, else fall back to top-level checksum.
	for k, v := range fm.Variations {
		if variationMatches(k, goos, goarch) && v.Urls.Stable.Checksum != "" {
			return version, v.Urls.Stable.Checksum
		}
	}
	return version, fm.Urls.Stable.Checksum
}

func variationMatches(key, goos, goarch string) bool {
	k := strings.ToLower(key)
	switch goos {
	case "linux":
		if goarch == "arm64" {
			return strings.Contains(k, "arm64_linux") || (strings.Contains(k, "linux") && strings.Contains(k, "arm64"))
		}
		return k == "x86_64_linux" || (strings.Contains(k, "linux") && strings.Contains(k, "x86_64"))
	case "darwin":
		if strings.Contains(k, "linux") {
			return false
		}
		if goarch == "arm64" {
			return strings.HasPrefix(k, "arm64_")
		}
		return !strings.HasPrefix(k, "arm64_")
	}
	return false
}

func tapListed(stdout []byte, tap string) bool {
	want := strings.ToLower(strings.TrimSpace(tap))
	for _, line := range strings.Split(string(stdout), "\n") {
		if strings.ToLower(strings.TrimSpace(line)) == want {
			return true
		}
	}
	return false
}

func lastNonEmptyLine(b []byte) string {
	lines := strings.Split(string(b), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(lines[i]); s != "" {
			return s
		}
	}
	return ""
}

func lastGoodResult(rec *Record, path, logPath string) FetchResult {
	return FetchResult{
		Formula:      rec.Formula,
		Platform:     rec.Platform,
		Bin:          rec.Bin,
		Digest:       rec.Digest,
		Path:         path,
		Version:      sanitizeVersion(rec.Version),
		FetchedAt:    rec.FetchedAt,
		UsedLastGood: true,
		HostLogPath:  logPath,
	}
}

// RunCmdForTesting is the production brew run (Fetcher.runCmd) for tests only: the launch-signal
// tests drive it through the signal arm without a brew to fetch with.
func RunCmdForTesting(ctx context.Context, brewPath string, args []string, env []string) CmdResult {
	return (&Fetcher{}).runCmd(ctx, brewPath, args, env)
}
