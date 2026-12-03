// Package capturerecords is the shared, config-free capture-receipt reader.
//
// It replaces the CLI-private captureRecords adapter so internal/cli, internal/cli/run,
// internal/prune, and internal/entrypoint share one receipt parser and record filter without
// pulling internal/config into internal/capture or internal/prune.
package capturerecords

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
)

const (
	ReceiptKindCapture    = "capture"
	ReceiptKindBuild      = "build"
	ReceiptActRecord      = "record"
	ReceiptActMaterialize = "materialize"
	ReceiptTimeLayout     = "2006-01-02T15:04:05Z"
	HostOriginMark        = "+host"
)

// ParsedReceipt is one parsed line of receipts.jsonl.
type ParsedReceipt struct {
	Compatibility string
	Schema        int
	Kind          string
	Bin           string
	Declared      string
	Spec          string
	Resolved      string
	SHA256        string
	Bytes         int64
	Path          string
	Platform      string
	Act           string
	Time          string
	Revision      string
	Recipe        string
	Toolchain     string
	Fork          string
	Series        string
	// PatchBranch is the patch branch's commit id a patched build was built from, "" otherwise.
	PatchBranch string
	Tree        string
	Tag         string
	Version     string
}

// ParseLine decodes one JSONL receipt line.
func ParseLine(line string) (ParsedReceipt, error) {
	var raw struct {
		Schema        int    `json:"schema"`
		Kind          string `json:"kind"`
		Bin           string `json:"bin"`
		Declared      string `json:"declared"`
		Spec          string `json:"spec"`
		Resolved      string `json:"resolved"`
		SHA256        string `json:"sha256"`
		Bytes         *int64 `json:"bytes"`
		Path          string `json:"path"`
		Platform      string `json:"platform"`
		Compatibility string `json:"compatibility"`
		Revision      string `json:"revision"`
		Recipe        string `json:"recipe"`
		Toolchain     string `json:"toolchain"`
		Fork          string `json:"fork"`
		Series        string `json:"series"`
		PatchBranch   string `json:"patch_branch"`
		Tree          string `json:"tree"`
		Tag           string `json:"tag"`
		Version       string `json:"version"`
		Act           string `json:"act"`
		Time          string `json:"time"`
	}
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		return ParsedReceipt{}, err
	}
	if raw.Kind == "" {
		return ParsedReceipt{}, fmt.Errorf("no %q field", "kind")
	}
	r := ParsedReceipt{
		Schema: raw.Schema, Kind: raw.Kind, Bin: raw.Bin, Declared: raw.Declared,
		Spec: raw.Spec, Resolved: raw.Resolved, SHA256: raw.SHA256, Path: raw.Path,
		Platform: raw.Platform, Compatibility: raw.Compatibility, Act: raw.Act, Time: raw.Time, Bytes: -1,
		Revision: raw.Revision, Recipe: raw.Recipe, Toolchain: raw.Toolchain,
		Fork: raw.Fork, Series: raw.Series, PatchBranch: raw.PatchBranch, Tree: raw.Tree, Tag: raw.Tag, Version: raw.Version,
	}
	if raw.Bytes != nil {
		r.Bytes = *raw.Bytes
	}
	return r, nil
}

// ReadFile parses a JSONL receipt file and returns every valid receipt line of the given kind
// (or all kinds when kind == ""). An absent file returns nil, nil. Unparseable lines are skipped.
func ReadFile(path, kind string) ([]ParsedReceipt, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	var out []ParsedReceipt
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		r, err := ParseLine(line)
		if err != nil {
			continue
		}
		if kind != "" && r.Kind != kind {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// Read is the shared capture.Records adapter: it reads one entry's receipts.jsonl and returns
// the `act:"record"` lines keyed to that entry as capture.Records.
func Read(entryDir string) ([]capture.Record, error) {
	key := filepath.Base(entryDir)
	path := capture.ReceiptsPath(entryDir)
	lines, err := ReadFile(path, "")
	if err != nil {
		return nil, err
	}
	out := make([]capture.Record, 0, len(lines))
	for _, r := range lines {
		if r.Act != ReceiptActRecord || r.Resolved != key {
			continue
		}
		var t time.Time
		if parsed, terr := time.Parse(ReceiptTimeLayout, r.Time); terr == nil {
			t = parsed
		}
		switch r.Kind {
		case ReceiptKindCapture:
			out = append(out, capture.Record{
				Key: r.Resolved, Bin: r.Bin, Platform: r.Platform, Time: t, Digest: r.SHA256, Compatibility: r.Compatibility,
			})
		case ReceiptKindBuild:
			if r.Declared == "" {
				continue
			}
			out = append(out, capture.Record{
				Key: r.Resolved, Bin: r.Bin, Platform: r.Platform, Source: r.Declared, Revision: r.Revision,
				Recipe: r.Recipe, Time: t, Digest: r.SHA256,
				Fork: r.Fork, Series: r.Series, PatchBranch: r.PatchBranch, Tree: r.Tree, Tag: r.Tag, Version: r.Version,
			})
		}
	}
	return out, nil
}

// FloorRead is Read with a host capture's +host origin mark stripped from Platform.
func FloorRead(entryDir string) ([]capture.Record, error) {
	recs, err := Read(entryDir)
	for i := range recs {
		recs[i].Platform = strings.TrimSuffix(recs[i].Platform, HostOriginMark)
	}
	return recs, err
}
