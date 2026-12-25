package run

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// The attach receipt is a fail-closed record kept beside a running jail's pack tree (design §3).
// This file holds its format, the stamp comparison, and the reader and writer. Nothing calls the
// reader or writer yet; a later task wires them into the attach.

// attachReceiptVersion is the only format version a reader accepts.
const attachReceiptVersion = 1

// attachReceiptMaxBytes bounds what a reader will open (design §3, 8 MiB).
const attachReceiptMaxBytes = 8 << 20

// receiptRow is one named input of the stamp. Identity is a hash, never a raw value.
type receiptRow struct{ Name, Identity string }

// attachReceipt is the stored record. Its pack results and verdict join it in later tasks.
type attachReceipt struct {
	Stamp []receiptRow
}

// receiptHeader is the first line of the file: the format version and the SHA-256 of the body
// line that follows it.
type receiptHeader struct {
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
}

// receiptNow is the clock a writer uses for its freshness rule. A test sets it forward; it never
// sleeps.
var receiptNow = time.Now

// attachReceiptPath is the receipt's file name beside tree, never inside it.
func attachReceiptPath(tree string) string { return tree + ".attach-receipt.json" }

// firstStampDifference names the first row where stored and now differ, and returns "" when they
// are equal. A row present on one side only is named too. It reads nothing and changes nothing.
func firstStampDifference(stored, now []receiptRow) string {
	n := len(stored)
	if len(now) > n {
		n = len(now)
	}
	for i := 0; i < n; i++ {
		switch {
		case i >= len(now):
			return stored[i].Name
		case i >= len(stored):
			return now[i].Name
		case stored[i] != now[i]:
			return stored[i].Name
		}
	}
	return ""
}

// writeAttachReceipt stores r beside tree: a header line, then the body line, written to a
// temporary file in the same directory and renamed into place, so a reader never sees half of it.
func writeAttachReceipt(tree string, r attachReceipt) error {
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	header, err := json.Marshal(receiptHeader{Version: attachReceiptVersion, SHA256: hex.EncodeToString(sum[:])})
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	buf.Write(header)
	buf.WriteByte('\n')
	buf.Write(body)
	buf.WriteByte('\n')

	path := attachReceiptPath(tree)
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op once the rename has moved it
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// readAttachReceipt returns the stored receipt beside tree, or a reason it is not usable: "absent"
// when there is no file, "unreadable" for anything damaged or not a plain file of this user,
// "version" for another format version, and "checksum" when the body does not hash to the header's
// value. A refused read returns no contents.
func readAttachReceipt(tree string) (attachReceipt, string) {
	path := attachReceiptPath(tree)
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return attachReceipt{}, "absent"
	}
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 || fi.Size() > attachReceiptMaxBytes {
		return attachReceipt{}, "unreadable"
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Geteuid() {
		return attachReceipt{}, "unreadable"
	}
	// O_NOFOLLOW refuses a symlink swapped in after the Lstat above.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return attachReceipt{}, "unreadable"
	}
	raw, err := readAllCapped(f, attachReceiptMaxBytes)
	f.Close()
	if err != nil {
		return attachReceipt{}, "unreadable"
	}
	nl := bytes.IndexByte(raw, '\n')
	if nl < 0 {
		return attachReceipt{}, "unreadable"
	}
	var h receiptHeader
	if err := json.Unmarshal(raw[:nl], &h); err != nil {
		return attachReceipt{}, "unreadable"
	}
	if h.Version != attachReceiptVersion {
		return attachReceipt{}, "version"
	}
	body := bytes.TrimSuffix(raw[nl+1:], []byte("\n"))
	var r attachReceipt
	if err := json.Unmarshal(body, &r); err != nil {
		return attachReceipt{}, "unreadable"
	}
	sum := sha256.Sum256(body)
	if hex.EncodeToString(sum[:]) != h.SHA256 {
		return attachReceipt{}, "checksum"
	}
	return r, ""
}

// readAllCapped reads f to its end, failing if it holds more than limit bytes.
func readAllCapped(f *os.File, limit int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, errors.New("attach receipt over its size limit")
	}
	return raw, nil
}
