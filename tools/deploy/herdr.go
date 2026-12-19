package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
)

type herdrFileEntry struct {
	Agent         string            `json:"agent"`
	Into          string            `json:"into"`
	SHA256        string            `json:"sha256"`
	Marker        int               `json:"marker"`
	PristineOlder map[string]string `json:"pristine_older,omitempty"`
}

type herdrProvenance struct {
	Upstream  string                    `json:"upstream"`
	Tag       string                    `json:"tag"`
	Version   string                    `json:"version"`
	MarkerKey string                    `json:"marker_key"`
	Files     map[string]herdrFileEntry `json:"files"`
}

func runHerdrCLI(args []string) error {
	if len(args) != 3 {
		return fmt.Errorf("usage: refresh-herdr-provenance <pack-dir> <prov-path> <version>")
	}
	return refreshHerdrProvenance(args[0], args[1], args[2])
}

func refreshHerdrProvenance(packDir, provPath, version string) error {
	const markerKey = "HERDR_INTEGRATION_VERSION="
	var existing herdrProvenance
	if data, err := os.ReadFile(provPath); err == nil {
		if err := json.Unmarshal(data, &existing); err != nil {
			return fmt.Errorf("parse existing %s: %w", provPath, err)
		}
	}

	entries := []struct {
		rel, agent, into string
	}{
		{"files/pi/herdr-agent-state.ts", "pi", ".pi/agent/extensions/herdr-agent-state.ts"},
		{"files/omp/herdr-omp-agent-state.ts", "omp", ".oh-omp/agent/extensions/herdr-omp-agent-state.ts"},
		{"files/claude/herdr-agent-state.sh", "claude", ".claude/hooks/herdr-agent-state.sh"},
		{"files/codex/herdr-agent-state.sh", "codex", ".codex/herdr-agent-state.sh"},
		{"files/copilot/herdr-agent-state.sh", "copilot", ".copilot/hooks/herdr-agent-state.sh"},
		{"files/opencode/plugins/herdr-agent-state.js", "opencode", ".config/opencode/plugins/herdr-agent-state.js"},
		{"files/opencode/herdr-tui-session.js", "opencode", ".config/opencode/herdr-tui-session.js"},
		{"files/opencode/herdr-opencode/tui.js", "opencode", ".config/opencode/herdr-opencode/tui.js"},
		{"files/agy/herdr-agent-state.sh", "antigravity-cli", ".gemini/config/hooks/herdr-agent-state.sh"},
	}

	markerRe := regexp.MustCompile(regexp.QuoteMeta(markerKey) + `(\d+)`)
	filesOut := make(map[string]herdrFileEntry, len(entries))
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(packDir, filepath.FromSlash(e.rel)))
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		digest := hex.EncodeToString(sum[:])
		m := markerRe.FindSubmatch(data)
		if m == nil {
			return fmt.Errorf("%s missing %s<N>", e.rel, markerKey)
		}
		marker, err := strconv.Atoi(string(m[1]))
		if err != nil {
			return err
		}

		pristine := map[string]string{}
		if existing.Files != nil {
			if prev, ok := existing.Files[e.rel]; ok {
				for k, v := range prev.PristineOlder {
					pristine[k] = v
				}
				if prev.SHA256 != "" && prev.SHA256 != digest && prev.Marker > 0 && prev.Marker < marker {
					tag := existing.Tag
					if tag == "" {
						tag = "older"
					}
					pristine[prev.SHA256] = fmt.Sprintf("%s (v%d)", tag, prev.Marker)
				}
			}
		}

		outEntry := herdrFileEntry{
			Agent:  e.agent,
			Into:   e.into,
			SHA256: digest,
			Marker: marker,
		}
		if len(pristine) > 0 {
			outEntry.PristineOlder = pristine
		}
		filesOut[e.rel] = outEntry
	}

	out := herdrProvenance{
		Upstream:  "herdr",
		Tag:       "v" + version,
		Version:   version,
		MarkerKey: markerKey,
		Files:     filesOut,
	}
	encoded, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(provPath, append(encoded, '\n'), 0o644)
}
