package messagegallery

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

const (
	// UpdateEnv enables rewriting committed capture JSON files on test runs.
	UpdateEnv = "YOLO_UPDATE_MESSAGE_CAPTURES"
	// CapturesRelDir is the repository-relative directory holding committed captures.
	CapturesRelDir = "internal/messagegallery/captures"
)

// CapturePath returns the path to a scenario's committed capture JSON file.
func CapturePath(repoRoot, domain, id string) string {
	return filepath.Join(repoRoot, CapturesRelDir, domain, id+".json")
}

// ScrubbedEnv holds the test-local scrubbed environment directories and values (D8).
type ScrubbedEnv struct {
	Root         string
	HomeDir      string
	ConfigDir    string
	DataDir      string
	StateDir     string
	CacheDir     string
	EmptyPathDir string
	FixtureRoot  string
	Values       map[string]string
}

// Getenv looks up key in the scrubbed environment.
func (e ScrubbedEnv) Getenv(key string) string {
	return e.Values[key]
}

var explicitCredentialVars = []string{
	"GITHUB_TOKEN",
	"GH_TOKEN",
	"ANTHROPIC_API_KEY",
	"OPENAI_API_KEY",
	"AWS_ACCESS_KEY_ID",
	"AWS_SECRET_ACCESS_KEY",
	"AWS_SESSION_TOKEN",
	"GOOGLE_API_KEY",
	"GEMINI_API_KEY",
	"AZURE_OPENAI_API_KEY",
	"CEREBRAS_API_KEY",
	"OPENROUTER_API_KEY",
	"KILO_API_KEY",
	"NPM_TOKEN",
	"DOCKER_AUTH_CONFIG",
}

// ScrubEnv configures a test-local scrubbed process environment using t.Setenv
// so the developer's shell HOME, TMPDIR, GOENV, and Go caches are untouched (D8).
func ScrubEnv(t *testing.T) ScrubbedEnv {
	t.Helper()
	rawTmp := t.TempDir()
	root, err := filepath.EvalSymlinks(rawTmp)
	if err != nil {
		root = rawTmp
	}

	env := ScrubbedEnv{
		Root:         root,
		HomeDir:      filepath.Join(root, "home"),
		ConfigDir:    filepath.Join(root, "config"),
		DataDir:      filepath.Join(root, "data"),
		StateDir:     filepath.Join(root, "state"),
		CacheDir:     filepath.Join(root, "cache"),
		EmptyPathDir: filepath.Join(root, "empty-bin"),
		FixtureRoot:  filepath.Join(root, "fixture"),
		Values:       make(map[string]string),
	}

	for _, dir := range []string{
		env.HomeDir, env.ConfigDir, env.DataDir, env.StateDir,
		env.CacheDir, env.EmptyPathDir, env.FixtureRoot,
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("create scrubbed dir %s: %v", dir, err)
		}
	}

	set := func(k, v string) {
		t.Setenv(k, v)
		env.Values[k] = v
	}

	set("HOME", env.HomeDir)
	set("XDG_CONFIG_HOME", env.ConfigDir)
	set("XDG_DATA_HOME", env.DataDir)
	set("XDG_STATE_HOME", env.StateDir)
	set("XDG_CACHE_HOME", env.CacheDir)
	set("PATH", env.EmptyPathDir)
	set("YOLO_NO_AUTO_CAPTURE", "1")
	set("YOLO_NO_PROGRAM_READINESS", "1")
	set("YOLO_NO_UPDATE_CHECK", "1")

	for _, k := range explicitCredentialVars {
		t.Setenv(k, "")
	}
	for _, entry := range os.Environ() {
		k, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if isCredentialEnvName(k) {
			t.Setenv(k, "")
		}
	}

	return env
}

func isCredentialEnvName(k string) bool {
	upper := strings.ToUpper(k)
	for _, suffix := range []string{"_TOKEN", "_API_KEY", "_SECRET", "_SECRET_KEY", "_PASSWORD", "_CREDENTIALS"} {
		if strings.HasSuffix(upper, suffix) {
			return true
		}
	}
	return false
}

// FakeExec records commands invoked through a scenario's fake exec seam (D1).
type FakeExec struct {
	mu       sync.Mutex
	commands []string
}

// Record logs one command invocation.
func (f *FakeExec) Record(name string, args ...string) {
	cmd := name
	if len(args) > 0 {
		cmd = name + " " + strings.Join(args, " ")
	}
	f.mu.Lock()
	f.commands = append(f.commands, cmd)
	f.mu.Unlock()
}

// Commands returns a copy of all recorded commands.
func (f *FakeExec) Commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.commands))
	copy(out, f.commands)
	return out
}

// VariantContext is passed to a VariantSpec.Run callback.
type VariantContext struct {
	T        *testing.T
	Env      ScrubbedEnv
	Recorder *Recorder
	Exec     *FakeExec
	Stderr   *StreamWriter
	Stdout   *StreamWriter
	LogOnly  *StreamWriter
	BootLog  *StreamWriter
}

// Mark records a named mark on the variant's Recorder.
func (c *VariantContext) Mark(name string) {
	c.Recorder.Mark(name)
}

// RunScenario executes all variants of s, checks attribution, required facts,
// fixture-tree effects, fake-exec log, and sanitization, and then compares or
// updates the committed capture JSON under YOLO_UPDATE_MESSAGE_CAPTURES=1.
func RunScenario(t *testing.T, s Scenario) {
	t.Helper()
	repoRoot, err := FindModuleRoot()
	if err != nil {
		t.Fatalf("find module root: %v", err)
	}
	RunScenarioWithRoot(t, repoRoot, s)
}

// RunScenarioWithRoot runs s using repoRoot for emit-site resolution and capture storage.
func RunScenarioWithRoot(t *testing.T, repoRoot string, s Scenario) {
	t.Helper()
	cap, err := ExecuteScenario(t, repoRoot, s)
	if err != nil {
		t.Fatalf("scenario %s: %v", s.ID, err)
	}

	if err := SanitizeCapture(cap); err != nil {
		t.Fatalf("scenario %s: %v", s.ID, err)
	}

	encoded, err := Encode(cap)
	if err != nil {
		t.Fatalf("scenario %s: encode: %v", s.ID, err)
	}

	path := CapturePath(repoRoot, s.Domain, s.ID)
	if os.Getenv(UpdateEnv) == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("scenario %s: mkdir %s: %v", s.ID, filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, encoded, 0o644); err != nil {
			t.Fatalf("scenario %s: write %s: %v", s.ID, path, err)
		}
		return
	}

	committed, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("scenario %s: read committed capture %s: %v\nrun: %s=1 go test -count=1 -run %s ./%s",
			s.ID, path, err, UpdateEnv, s.OwnerTest, s.OwnerPackage)
	}
	if !bytes.Equal(committed, encoded) {
		t.Fatalf("scenario %s: committed capture %s differs from current output\nrun: %s=1 go test -count=1 -run %s ./%s",
			s.ID, path, UpdateEnv, s.OwnerTest, s.OwnerPackage)
	}
}

// ExecuteScenario runs s's variants and checks all invariants, returning the resulting Capture.
func ExecuteScenario(t *testing.T, repoRoot string, s Scenario) (Capture, error) {
	t.Helper()
	stage := s.Stage
	if stage == 0 {
		stage = 1
	}

	cap := Capture{
		Schema:        Schema,
		ID:            s.ID,
		Title:         s.Title,
		Domain:        s.Domain,
		Story:         s.Story,
		OwnerPackage:  s.OwnerPackage,
		OwnerTest:     s.OwnerTest,
		Entry:         s.Entry,
		EvidenceClass: s.EvidenceClass,
		Supplements:   s.Supplements,
		Support:       s.Support,
		Declarations:  slices.Clone(s.Declarations),
		WordingPins:   slices.Clone(s.WordingPins),
		Outcome:       OutcomeDoesNotAsk,
	}

	if s.Uncovered != nil {
		cap.Status = "uncovered"
		cap.Uncovered = s.Uncovered
		return cap, nil
	}

	for _, vs := range s.Variants {
		env := ScrubEnv(t)
		beforeTree, err := SnapshotTree(env.FixtureRoot)
		if err != nil {
			return cap, fmt.Errorf("variant %s: snapshot fixture tree: %w", vs.Name, err)
		}

		witnessMark := vs.WitnessMark
		if witnessMark == "" {
			witnessMark = s.WitnessMark
		}
		rec := NewRecorder(RecorderConfig{
			RepoRoot:      repoRoot,
			Entry:         s.Entry,
			EvidenceClass: s.EvidenceClass,
			Stage:         stage,
			WitnessMark:   witnessMark,
		})
		execLog := &FakeExec{}

		ctx := &VariantContext{
			T:        t,
			Env:      env,
			Recorder: rec,
			Exec:     execLog,
			Stderr:   rec.Writer(StreamStderr),
			Stdout:   rec.Writer(StreamStdout),
			LogOnly:  rec.Writer(StreamLogOnly),
			BootLog:  rec.Writer(StreamBootLog),
		}

		outcome, runErr := vs.Run(ctx)
		if runErr != nil {
			return cap, fmt.Errorf("variant %s: run: %w", vs.Name, runErr)
		}
		if errs := rec.Errors(); len(errs) > 0 {
			return cap, fmt.Errorf("variant %s: recorder errors: %v", vs.Name, errs[0])
		}
		if err := rec.ValidateAndBindWitnesses(witnessMark); err != nil {
			return cap, fmt.Errorf("variant %s: witness: %w", vs.Name, err)
		}

		afterTree, err := SnapshotTree(env.FixtureRoot)
		if err != nil {
			return cap, fmt.Errorf("variant %s: post-run snapshot: %w", vs.Name, err)
		}
		if err := CheckAllowedFiles(DiffTree(beforeTree, afterTree), s.Effects.AllowedFiles); err != nil {
			return cap, fmt.Errorf("variant %s: %w", vs.Name, err)
		}
		if err := CheckAllowedCommands(execLog.Commands(), s.Effects.AllowedCommands); err != nil {
			return cap, fmt.Errorf("variant %s: %w", vs.Name, err)
		}

		v := Variant{
			Name:           vs.Name,
			Width:          vs.Width,
			WidthNotProbed: vs.WidthNotProbed,
			TTY:            vs.TTY,
			Color:          vs.Color,
			Platform:       vs.Platform,
			Outcome:        outcome,
			Declarations:   slices.Clone(vs.Declarations),
			ConfigOrigin:   vs.ConfigOrigin,
			Segments:       rec.Segments(),
			Marks:          rec.Marks(),
		}

		if err := CheckRequiredFacts(s.RequiredFacts, v); err != nil {
			return cap, fmt.Errorf("variant %s: %w", vs.Name, err)
		}

		cap.Variants = append(cap.Variants, v)
		cap.Outcome = outcome
	}

	if label := HelperLabelForCapture(cap); label != "" {
		cap.HelperLabel = label
	}

	return cap, nil
}

// SnapshotTree hashes every file and records every entry under root.
func SnapshotTree(root string) (map[string]string, error) {
	snap := make(map[string]string)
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
		if d.IsDir() {
			snap[rel] = "dir"
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			snap[rel] = "symlink:" + target
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		snap[rel] = "file:" + hex.EncodeToString(sum[:])
		return nil
	})
	return snap, err
}

// DiffTree returns sorted relative paths that were added, modified, or removed.
func DiffTree(before, after map[string]string) []string {
	var changed []string
	for k, bv := range before {
		if av, ok := after[k]; !ok || av != bv {
			changed = append(changed, k)
		}
	}
	for k := range after {
		if _, ok := before[k]; !ok {
			changed = append(changed, k)
		}
	}
	slices.Sort(changed)
	return changed
}

// CheckAllowedFiles verifies that every changed path is declared in allowed (D2).
func CheckAllowedFiles(changed, allowed []string) error {
	for _, p := range changed {
		if !slices.Contains(allowed, p) {
			return fmt.Errorf("undeclared fixture tree write/change: %q (allowed: %v)", p, allowed)
		}
	}
	return nil
}

// CheckAllowedCommands verifies that every recorded fake-exec command is declared in allowed (D1).
func CheckAllowedCommands(recorded, allowed []string) error {
	for _, cmd := range recorded {
		if !slices.Contains(allowed, cmd) {
			return fmt.Errorf("undeclared fake-exec command: %q (allowed: %v)", cmd, allowed)
		}
	}
	return nil
}

var ansiStripRe = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

// CheckRequiredFacts verifies all required-fact assertions against v, including
// "before mark X" ordering (B3, B4).
func CheckRequiredFacts(facts []RequiredFact, v Variant) error {
	for _, fact := range facts {
		streams := fact.Streams
		if len(streams) == 0 {
			streams = []string{StreamStderr, StreamStdout}
		}

		limit := len(v.Segments)
		if fact.BeforeMark != "" {
			found := false
			for _, m := range v.Marks {
				if m.Name == fact.BeforeMark {
					limit = m.SegmentIndex
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("required fact %q: mark %q was not recorded", fact.Description, fact.BeforeMark)
			}
		}

		var rawBuf, plainBuf strings.Builder
		for i := 0; i < limit && i < len(v.Segments); i++ {
			seg := v.Segments[i]
			if !slices.Contains(streams, seg.Stream) {
				continue
			}
			rawBuf.WriteString(seg.Text)
			plainBuf.WriteString(ansiStripRe.ReplaceAllString(seg.Text, ""))
		}
		rawText := rawBuf.String()
		plainText := plainBuf.String()

		matched := false
		switch {
		case fact.Check != nil:
			matched = fact.Check(plainText)
		case fact.Pattern != nil:
			matched = fact.Pattern.MatchString(plainText) || fact.Pattern.MatchString(rawText)
		case fact.Substring != "":
			matched = strings.Contains(plainText, fact.Substring) || strings.Contains(rawText, fact.Substring)
		}
		if !matched {
			if fact.BeforeMark != "" {
				return fmt.Errorf("required fact %q failed before mark %q", fact.Description, fact.BeforeMark)
			}
			return fmt.Errorf("required fact %q failed", fact.Description)
		}
	}
	return nil
}
