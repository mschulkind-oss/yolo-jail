package copilotauth

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const PiCopilotProviderKey = "github-copilot"

// ErrNoCopilotEntry indicates an auth.json file exists and is valid JSON,
// but has no "github-copilot" entry.
var ErrNoCopilotEntry = errors.New("auth.json has no \"github-copilot\" entry")

// PiOAuthEntry is the shape pi stores under "github-copilot" in auth.json.
type PiOAuthEntry struct {
	Type          string `json:"type"`
	Refresh       string `json:"refresh"`
	Access        string `json:"access,omitempty"`
	Expires       int64  `json:"expires,omitempty"`
	EnterpriseURL string `json:"enterpriseUrl,omitempty"`
}

// HostPiAgentDir returns the host pi agent directory ($PI_CODING_AGENT_DIR if
// set, else ~/.pi/agent).
func HostPiAgentDir() string {
	if dir := os.Getenv("PI_CODING_AGENT_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(paths.Home(), ".pi", "agent")
}

// DefaultImportCandidates returns the default legacy auth.json paths searched
// by `yolo copilot-auth import` and `yolo copilot-auth status`: first the
// machine-shared `.pi-shared-credentials/auth.json`, then the host pi agent
// directory's `auth.json`.
func DefaultImportCandidates() []string {
	return []string{
		filepath.Join(paths.GlobalHome(), ".pi-shared-credentials", "auth.json"),
		filepath.Join(HostPiAgentDir(), "auth.json"),
	}
}

// ReadPiCopilotEntry reads a "github-copilot" OAuth entry from authPath without
// mutating authPath, returning the entry and normalized enterprise domain.
func ReadPiCopilotEntry(authPath string) (PiOAuthEntry, string, error) {
	f, err := os.Open(authPath)
	if err != nil {
		return PiOAuthEntry{}, "", err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, MaxStateReadBytes+1))
	if err != nil {
		return PiOAuthEntry{}, "", fmt.Errorf("read %s: %w", authPath, err)
	}
	if len(data) > MaxStateReadBytes {
		return PiOAuthEntry{}, "", fmt.Errorf("%s exceeds 1 MiB limit", authPath)
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return PiOAuthEntry{}, "", fmt.Errorf("decode %s: %w", authPath, err)
	}
	rawEntry, ok := raw[PiCopilotProviderKey]
	if !ok {
		return PiOAuthEntry{}, "", fmt.Errorf("%s: %w", authPath, ErrNoCopilotEntry)
	}

	var entry PiOAuthEntry
	if err := json.Unmarshal(rawEntry, &entry); err != nil {
		return PiOAuthEntry{}, "", fmt.Errorf("decode %s[%q]: %w", authPath, PiCopilotProviderKey, err)
	}
	if entry.Type != "" && entry.Type != "oauth" {
		return PiOAuthEntry{}, "", fmt.Errorf("%s[%q] has type %q, expected \"oauth\"", authPath, PiCopilotProviderKey, entry.Type)
	}
	if entry.Refresh == "" {
		return PiOAuthEntry{}, "", fmt.Errorf("%s[%q] has no refresh token", authPath, PiCopilotProviderKey)
	}
	if entry.Refresh == "yolo-wire-bridge" {
		return PiOAuthEntry{}, "", fmt.Errorf("%s[%q] holds a synthetic yolo-wire-bridge placeholder, not a GitHub OAuth refresh token; run `yolo copilot-auth login`", authPath, PiCopilotProviderKey)
	}

	domain, err := NormalizeEnterpriseDomain(entry.EnterpriseURL)
	if err != nil {
		return PiOAuthEntry{}, "", fmt.Errorf("%s[%q]: %w", authPath, PiCopilotProviderKey, err)
	}
	return entry, domain, nil
}

// FindLegacyPiCopilotAuth returns the first candidate path that contains a
// readable "github-copilot" OAuth entry.
func FindLegacyPiCopilotAuth(candidates []string) (string, bool) {
	for _, path := range candidates {
		if path == "" {
			continue
		}
		if _, _, err := ReadPiCopilotEntry(path); err == nil {
			return path, true
		}
	}
	return "", false
}
