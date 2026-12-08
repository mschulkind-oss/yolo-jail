package packload

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// FileProvenance describes a pack's vendored upstream files (e.g. packs/herdr/provenance.json).
// It drives both host-side G4 adoption/pristine-older replacement (docs/reference/herdr-agent-integration.md#host-notch-ownership-and-existing-files,
// HAI-D3, HAI-D12) and the offline digest tripwire + `yolo check` probe.
type FileProvenance struct {
	Upstream  string                    `json:"upstream"`
	Tag       string                    `json:"tag"`
	Version   string                    `json:"version"`
	MarkerKey string                    `json:"marker_key"`
	Files     map[string]ProvenanceFile `json:"files"`
}

// ProvenanceFile records the pinned digest, marker version, and pristine older digests
// for one vendored file keyed by its pack-relative `from` path.
type ProvenanceFile struct {
	Agent         string            `json:"agent"`
	Into          string            `json:"into"`
	SHA256        string            `json:"sha256"`
	Marker        int               `json:"marker"`
	PristineOlder map[string]string `json:"pristine_older,omitempty"`
}

// LoadFileProvenance reads and validates a pack's provenance JSON file.
func LoadFileProvenance(path string) (*FileProvenance, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var fp FileProvenance
	if err := json.Unmarshal(data, &fp); err != nil {
		return nil, fmt.Errorf("parse provenance %s: %w", path, err)
	}
	if fp.Upstream == "" {
		return nil, fmt.Errorf("provenance %s: missing upstream", path)
	}
	return &fp, nil
}

// ParseMarkerVersion scans data for the first line containing markerKey (such as
// "HERDR_INTEGRATION_VERSION=") and parses the positive integer immediately following it.
// Returns (0, false) if absent or malformed.
func ParseMarkerVersion(data []byte, markerKey string) (int, bool) {
	if markerKey == "" {
		return 0, false
	}
	needle := []byte(markerKey)
	for _, line := range bytes.Split(data, []byte("\n")) {
		idx := bytes.Index(line, needle)
		if idx < 0 {
			continue
		}
		rest := strings.TrimSpace(string(line[idx+len(needle):]))
		// Stop at the first non-digit (in case of trailing comments or punctuation).
		end := 0
		for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
			end++
		}
		if end == 0 {
			return 0, false
		}
		v, err := strconv.Atoi(rest[:end])
		if err != nil || v <= 0 {
			return 0, false
		}
		return v, true
	}
	return 0, false
}
