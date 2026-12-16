package prune

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// staleTempRootFloor is the minimum age of an unleased entry under paths.TempRoot()
// before `yolo prune` considers it stale.
const staleTempRootFloor = 24 * time.Hour

// defaultOwnedTempRoot returns paths.TempRoot() only when it resolves to yolo's own
// per-user directory (`yolo-jail` or `yolo-jail-<uid>`), never a shared TMPDIR or `/tmp`.
func defaultOwnedTempRoot() string {
	root, err := paths.TempRoot()
	if err != nil || root == "" {
		return ""
	}
	base := filepath.Base(root)
	if base != "yolo-jail" && !strings.HasPrefix(base, "yolo-jail-") {
		return ""
	}
	return root
}

// PruneTempRoot sweeps stale ephemeral entries under an owned paths.TempRoot() directory.
//
//   - Symlinks and entries not owned by this euid are skipped.
//   - Directories carrying a `.lease` file are probed via packload.ProbeLease: held or
//     unknown leases are kept; free leases older than embeddedReapFloor are reaped.
//   - Unleased entries (files or directories) are reaped only once older than
//     staleTempRootFloor (24h).
func PruneTempRoot(dir string, apply bool, now time.Time) EmbeddedReap {
	var r EmbeddedReap
	if dir == "" {
		return r
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			r.Declined = fmt.Sprintf("could not list %s: %v", dir, err)
		}
		return r
	}
	for _, de := range entries {
		name := de.Name()
		p := filepath.Join(dir, name)
		fi, err := os.Lstat(p)
		if err != nil {
			continue
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			r.skip(whyUnrecognized)
			continue
		}
		if !ownedByEuid(fi) {
			r.skip(whyOtherUser)
			continue
		}
		e := EmbeddedEntry{Name: name, Path: p}
		age := now.Sub(fi.ModTime())

		if fi.IsDir() {
			leasePath := filepath.Join(p, packload.EmbeddedLeaseName)
			if _, lerr := os.Lstat(leasePath); lerr == nil {
				state, unlock, perr := packload.ProbeLease(p)
				switch state {
				case packload.LeaseHeld:
					r.keep(e, whyHeld, "")
					continue
				case packload.LeaseUnknown:
					r.keep(e, whyCouldNotAsk, errText(perr))
					continue
				case packload.LeaseFree:
					if age < embeddedReapFloor {
						unlock()
						r.keep(e, whyYoung, "")
						continue
					}
					e.Bytes = entrySize(p)
					r.Bytes += e.Bytes
					if apply {
						e.Err = os.RemoveAll(p)
					}
					unlock()
					r.Removed = append(r.Removed, e)
					continue
				default:
					unlock()
				}
			}
		}

		if age < staleTempRootFloor {
			r.keep(e, whyYoung, "")
			continue
		}
		e.Bytes = entrySize(p)
		r.Bytes += e.Bytes
		if apply {
			e.Err = os.RemoveAll(p)
		}
		r.Removed = append(r.Removed, e)
	}
	return r
}
