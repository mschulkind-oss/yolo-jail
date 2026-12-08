package entrypoint

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// HostFileDisposition classifies an existing regular file on disk against a pack's pinned source
// bytes and optional upstream provenance metadata (docs/reference/herdr-agent-integration.md#host-notch-ownership-and-existing-files,
// G4, HAI-D3, HAI-D12).
type HostFileDisposition uint8

const (
	// HostFileIdentical means the existing file's bytes equal the pack's source byte-for-byte.
	HostFileIdentical HostFileDisposition = iota
	// HostFileNewerMarker means the existing file carries an upstream marker version strictly
	// greater than the pack's pinned marker (HAI-D3: never downgrade).
	HostFileNewerMarker
	// HostFilePristineOlder means the existing file's SHA-256 matches an unmodified older
	// upstream release listed in the pack's provenance table (HAI-D12: archive and replace).
	HostFilePristineOlder
	// HostFileUnmatched means the existing file does not match the pin, any pristine older
	// release, or a newer marker (user edit or unknown origin: refuse untouched with next step).
	HostFileUnmatched
)

type hostFileProvenance struct {
	Upstream  string
	MarkerKey string
	File      packload.ProvenanceFile
}

// ClassifyExistingHostFile is the pure decision function over source bytes, existing regular-file
// bytes, and optional provenance metadata. When it returns HostFileNewerMarker, the second return
// value is the existing file's parsed marker version.
func ClassifyExistingHostFile(srcBytes, existingBytes []byte, prov *packload.ProvenanceFile, markerKey string) (HostFileDisposition, int) {
	if bytes.Equal(srcBytes, existingBytes) {
		return HostFileIdentical, 0
	}
	if prov != nil && markerKey != "" {
		if m, ok := packload.ParseMarkerVersion(existingBytes, markerKey); ok && m > prov.Marker {
			return HostFileNewerMarker, m
		}
	}
	if prov != nil && len(prov.PristineOlder) > 0 {
		sum := sha256.Sum256(existingBytes)
		digest := hex.EncodeToString(sum[:])
		if _, ok := prov.PristineOlder[digest]; ok {
			return HostFilePristineOlder, 0
		}
	}
	return HostFileUnmatched, 0
}

// readRegularFileNoFollow opens path without following symlinks and reads its bytes.
func readRegularFileNoFollow(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	return io.ReadAll(f)
}
