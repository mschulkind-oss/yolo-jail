package compat

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// ToolPresence describes the detection status of a neighboring confinement tool.
type ToolPresence int

const (
	// PresenceAbsent means no evidence of the tool was found.
	PresenceAbsent ToolPresence = iota
	// PresencePartial means partial evidence was found (requires manual step or runs with note).
	PresencePartial
	// PresencePresent means a usable setup was found.
	PresencePresent
)

func (p ToolPresence) String() string {
	switch p {
	case PresencePresent:
		return "present"
	case PresencePartial:
		return "partial"
	default:
		return "absent"
	}
}

// SandVaultDetection holds detection facts for SandVault (§6.1).
type SandVaultDetection struct {
	Presence        ToolPresence
	Version         string
	VersionPath     string
	InstallMarker   string
	Account         string
	SharedWorkspace string
	PartialReason   string
}

// SafehouseDetection holds detection facts for Agent Safehouse (§6.1).
type SafehouseDetection struct {
	Presence     ToolPresence
	Version      string
	VersionPath  string
	Triggers     []string
	IsPartial    bool   // true if safehouse on PATH but no env/config/trusted-workdirs/argv triggers
	ScriptOnPath string // path to safehouse executable
}

// Detection aggregates detection for both neighboring tools.
type Detection struct {
	SandVault SandVaultDetection
	Safehouse SafehouseDetection
}

// BothDetected returns true if both tools have active/usable setups (NB-D13).
func (d *Detection) BothDetected() bool {
	return d.SandVault.Presence == PresencePresent &&
		(d.Safehouse.Presence == PresencePresent || d.Safehouse.Presence == PresencePartial)
}

// RefusalIfBoth returns a RefusalError if both tools are detected, naming both spellings (NB-D13).
func (d *Detection) RefusalIfBoth(verb string) error {
	if d.BothDetected() {
		return NewRefusal(
			"both SandVault and Agent Safehouse setups were detected in this environment",
			fmt.Sprintf("name one tool explicitly: `yolo %s sandvault` or `yolo %s safehouse`", verb, verb),
		)
	}
	return nil
}

// DetectEnv provides injected environment and filesystem readers for read-only detection (P2, NB-D3).
// No binary or script is ever executed.
type DetectEnv struct {
	ReadFile       func(path string) ([]byte, error)
	Stat           func(path string) (fs.FileInfo, error)
	LookupEnv      func(key string) (string, bool)
	Environ        func() []string
	LookPath       func(file string) (string, error)
	DSCLUserExists func(account string) (bool, error)

	User    string
	HomeDir string
	WorkDir string
	Argv    []string // passed Safehouse arguments, e.g. after `--`
}

func (e *DetectEnv) withDefaults() *DetectEnv {
	env := *e
	if env.ReadFile == nil {
		env.ReadFile = os.ReadFile
	}
	if env.Stat == nil {
		env.Stat = os.Stat
	}
	if env.LookupEnv == nil {
		env.LookupEnv = os.LookupEnv
	}
	if env.Environ == nil {
		env.Environ = os.Environ
	}
	if env.LookPath == nil {
		env.LookPath = exec.LookPath
	}
	if env.DSCLUserExists == nil {
		env.DSCLUserExists = realDSCLUserExists
	}
	if env.User == "" {
		env.User = os.Getenv("USER")
	}
	if env.HomeDir == "" {
		if h, err := os.UserHomeDir(); err == nil {
			env.HomeDir = h
		}
	}
	if env.WorkDir == "" {
		if w, err := os.Getwd(); err == nil {
			env.WorkDir = w
		}
	}
	return &env
}

func realDSCLUserExists(account string) (bool, error) {
	if runtime.GOOS != "darwin" {
		return false, nil
	}
	dsclPath := "/usr/bin/dscl"
	if _, err := os.Stat(dsclPath); err != nil {
		dsclPath = "dscl"
	}
	cmd := exec.Command(dsclPath, ".", "-read", "/Users/"+account)
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() != 0 {
		return false, nil
	}
	return false, err
}

var svVersionRegex = regexp.MustCompile(`(?m)^\s*(?:readonly\s+)?VERSION=["']?([^"'\s]+)["']?`)
var safehouseVersionRegex = regexp.MustCompile(`(?m)^\s*(?:readonly\s+)?(?:SAFEHOUSE_)?VERSION=["']?([^"'\s]+)["']?`)

// Detect identifies SandVault and Safehouse without executing any binary or script (P2, NB-D3).
func Detect(rawEnv *DetectEnv) (*Detection, error) {
	var env *DetectEnv
	if rawEnv == nil {
		env = (&DetectEnv{}).withDefaults()
	} else {
		env = rawEnv.withDefaults()
	}

	det := &Detection{}

	// --- 1. SandVault Detection ---
	user := env.User
	markerPath := filepath.Join(env.HomeDir, ".config", "codeofhonor", "sandvault", "install")
	account := "sandvault-" + user
	sharedWorkspace := filepath.Join("/Users/Shared", "sv-"+user)

	markerExists := pathExists(env.Stat, markerPath)
	sharedExists := pathExists(env.Stat, sharedWorkspace)
	accountExists := false
	if env.DSCLUserExists != nil && user != "" {
		ok, _ := env.DSCLUserExists(account)
		accountExists = ok
	}

	det.SandVault.InstallMarker = markerPath
	det.SandVault.Account = account
	det.SandVault.SharedWorkspace = sharedWorkspace

	if markerExists && accountExists && sharedExists {
		det.SandVault.Presence = PresencePresent
	} else if markerExists || accountExists {
		det.SandVault.Presence = PresencePartial
		var missing []string
		if !markerExists {
			missing = append(missing, "install marker "+markerPath)
		}
		if !accountExists {
			missing = append(missing, "account "+account)
		}
		if !sharedExists {
			missing = append(missing, "shared workspace "+sharedWorkspace)
		}
		det.SandVault.PartialReason = fmt.Sprintf("partial SandVault setup: missing %s", strings.Join(missing, ", "))
	} else {
		det.SandVault.Presence = PresenceAbsent
	}

	// Read SandVault version as text (P2, NB-D3)
	if det.SandVault.Presence != PresenceAbsent {
		svPath := findSandVaultScript(env)
		if svPath != "" {
			det.SandVault.VersionPath = svPath
			if data, err := env.ReadFile(svPath); err == nil {
				if m := svVersionRegex.FindStringSubmatch(string(data)); len(m) > 1 {
					det.SandVault.Version = m[1]
				}
			}
		}
		if det.SandVault.Version == "" {
			det.SandVault.Version = "unknown"
		}
	}

	// --- 2. Safehouse Detection ---
	// Triggers (§6.1):
	// 1. A SAFEHOUSE_* variable is set
	// 2. The current directory has a .safehouse file
	// 3. The current directory is in trusted-workdirs
	// 4. The user passed -- <safehouse arguments>
	var safehouseTriggers []string

	// Trigger 1: SAFEHOUSE_* env var
	for _, envEntry := range env.Environ() {
		parts := strings.SplitN(envEntry, "=", 2)
		if strings.HasPrefix(parts[0], "SAFEHOUSE_") {
			safehouseTriggers = append(safehouseTriggers, parts[0])
		}
	}

	// Trigger 2: .safehouse in workdir
	dotSafehouse := filepath.Join(env.WorkDir, ".safehouse")
	if pathExists(env.Stat, dotSafehouse) {
		safehouseTriggers = append(safehouseTriggers, ".safehouse")
	}

	// Trigger 3: workdir in trusted-workdirs
	trustedWorkdirsPath := filepath.Join(env.HomeDir, ".config", "safehouse", "trusted-workdirs")
	if isWorkdirInTrustedFile(env.ReadFile, trustedWorkdirsPath, env.WorkDir) {
		safehouseTriggers = append(safehouseTriggers, "trusted-workdirs")
	}

	// Trigger 4: argv passed
	if len(env.Argv) > 0 {
		safehouseTriggers = append(safehouseTriggers, "argv")
	}

	// Script on PATH check
	var safehouseOnPath string
	if env.LookPath != nil {
		if p, err := env.LookPath("safehouse"); err == nil {
			safehouseOnPath = p
		}
	}
	det.Safehouse.ScriptOnPath = safehouseOnPath

	if len(safehouseTriggers) > 0 {
		det.Safehouse.Presence = PresencePresent
		det.Safehouse.Triggers = safehouseTriggers
	} else if safehouseOnPath != "" {
		// Partial state (§6.1): safehouse is on PATH and none of the others holds.
		// A trial or import still runs, with an empty boundary and the agent the user names,
		// and the report says shell functions could not be read.
		det.Safehouse.Presence = PresencePartial
		det.Safehouse.IsPartial = true
	} else {
		det.Safehouse.Presence = PresenceAbsent
	}

	// Read Safehouse version as text (P2, NB-D3)
	if safehouseOnPath != "" {
		det.Safehouse.VersionPath = safehouseOnPath
		if data, err := env.ReadFile(safehouseOnPath); err == nil {
			if m := safehouseVersionRegex.FindStringSubmatch(string(data)); len(m) > 1 {
				det.Safehouse.Version = m[1]
			}
		}
	}
	if det.Safehouse.Version == "" {
		det.Safehouse.Version = "unknown"
	}

	return det, nil
}

func pathExists(stat func(string) (fs.FileInfo, error), path string) bool {
	if stat == nil || path == "" {
		return false
	}
	_, err := stat(path)
	return err == nil
}

func findSandVaultScript(env *DetectEnv) string {
	if env.LookPath != nil {
		if p, err := env.LookPath("sv"); err == nil {
			return p
		}
	}
	candidates := []string{
		"/opt/homebrew/opt/sandvault/bin/sv",
		"/opt/homebrew/bin/sv",
		"/usr/local/bin/sv",
	}
	for _, c := range candidates {
		if pathExists(env.Stat, c) {
			return c
		}
	}
	return ""
}

func isWorkdirInTrustedFile(readFile func(string) ([]byte, error), trustedFile, workdir string) bool {
	if readFile == nil || trustedFile == "" || workdir == "" {
		return false
	}
	data, err := readFile(trustedFile)
	if err != nil {
		return false
	}
	target := filepath.Clean(workdir)
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if filepath.Clean(line) == target {
			return true
		}
	}
	return false
}
