package prune

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/skillimports"
)

// SkillImportOrphanGrace is the minimum inactivity window before an orphan
// skill-imports/<ws-hash> partition whose workspace is confirmed deleted may be reaped (BGC-D4).
const SkillImportOrphanGrace = 14 * 24 * time.Hour

// SkillImportEntry describes one skill-imports/<ws-hash> partition inspected by PruneSkillImports.
type SkillImportEntry struct {
	Name  string
	Path  string
	Bytes int64
	Why   string
	Err   error
}

// SkillImportsReap is the outcome of PruneSkillImports.
type SkillImportsReap struct {
	Removed   []SkillImportEntry
	Kept      []SkillImportEntry
	Compacted int
	Bytes     int64
	Declined  string
}

// RemovedCount returns the number of orphan partitions removed (or that would be removed in dry-run).
func (r SkillImportsReap) RemovedCount() int {
	n := 0
	for _, e := range r.Removed {
		if e.Err == nil {
			n++
		}
	}
	return n
}

// PruneSkillImports compacts surviving skill-imports/<ws-hash>/objects.git stores losslessly
// and reclaims orphan partitions only when workspace.json proves ENOENT with an accessible
// parent, no live or tracked container matches <ws-hash>, and the partition is past
// SkillImportOrphanGrace (BGC-D4).
func PruneSkillImports(skillImportsDir string, known map[string]struct{}, liveKnown bool,
	containerDir string, now time.Time, apply bool, guard Guard) SkillImportsReap {
	var res SkillImportsReap
	if skillImportsDir == "" {
		return res
	}
	if now.IsZero() {
		now = time.Now()
	}

	entries, err := os.ReadDir(skillImportsDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return res
		}
		res.Declined = fmt.Sprintf("cannot list %s: %v", skillImportsDir, err)
		return res
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	var anyPartition bool
	for _, e := range entries {
		wsHash := e.Name()
		partDir := filepath.Join(skillImportsDir, wsHash)
		info, lerr := os.Lstat(partDir)
		if lerr != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			continue
		}
		anyPartition = true

		wb, werr := skillimports.ReadWorkspaceBreadcrumb(partDir)
		hasBreadcrumb := werr == nil && wb.Workspace != "" && filepath.IsAbs(wb.Workspace)

		orphanEligible := false
		keepWhy := ""
		switch {
		case !liveKnown:
			keepWhy = "liveness unknown"
		case !hasBreadcrumb:
			keepWhy = "legacy without workspace.json"
		case matchesContainerHash(wsHash, known):
			keepWhy = "container known"
		default:
			_, wsErr := os.Stat(wb.Workspace)
			switch {
			case wsErr == nil:
				keepWhy = "workspace exists"
			case !errors.Is(wsErr, fs.ErrNotExist):
				keepWhy = "workspace stat error"
			default:
				if _, parentErr := os.Stat(filepath.Dir(wb.Workspace)); parentErr != nil {
					keepWhy = "parent inaccessible"
				} else if newest, merr := newestPartitionMtime(partDir, info.ModTime()); merr != nil {
					keepWhy = "unreadable partition"
				} else if now.Sub(newest) < SkillImportOrphanGrace {
					keepWhy = "within 14d grace"
				} else {
					orphanEligible = true
				}
			}
		}

		if orphanEligible {
			sz := dirSizeBytes(partDir)
			entry := SkillImportEntry{
				Name:  wsHash,
				Path:  partDir,
				Bytes: sz,
				Why:   "orphan >14d",
			}
			if !apply {
				res.Removed = append(res.Removed, entry)
				res.Bytes += sz
				continue
			}

			var lockBusy bool
			var removeErr error
			ran := guard.Do(func() bool {
				if _, err := os.Stat(wb.Workspace); !errors.Is(err, fs.ErrNotExist) {
					return false
				}
				if _, err := os.Stat(filepath.Dir(wb.Workspace)); err != nil {
					return false
				}
				if containerDir != "" && matchesContainerHash(wsHash, TrackedContainerNames(containerDir)) {
					return false
				}
				newest, merr := newestPartitionMtime(partDir, info.ModTime())
				return merr == nil && now.Sub(newest) >= SkillImportOrphanGrace
			}, func() {
				locked, lerr := skillimports.TryLockForGC(partDir, wb.Workspace, func() error {
					return os.RemoveAll(partDir)
				})
				if lerr != nil {
					removeErr = lerr
					return
				}
				if !locked {
					lockBusy = true
				}
			})

			if !ran || lockBusy {
				why := "recheck declined"
				if lockBusy {
					why = "lock busy"
				}
				res.Kept = append(res.Kept, SkillImportEntry{Name: wsHash, Path: partDir, Why: why})
				continue
			}
			if removeErr != nil {
				entry.Err = removeErr
				res.Removed = append(res.Removed, entry)
				continue
			}
			res.Removed = append(res.Removed, entry)
			res.Bytes += sz
			continue
		}

		res.Kept = append(res.Kept, SkillImportEntry{Name: wsHash, Path: partDir, Why: keepWhy})
		if apply {
			if compactSkillImportObjects(partDir, wb.Workspace) {
				res.Compacted++
			}
		}
	}

	if anyPartition && !liveKnown {
		res.Declined = "runtime liveness unknown — orphan skill-import partition removal skipped"
	}
	return res
}

func matchesContainerHash(wsHash string, known map[string]struct{}) bool {
	prefix := wsHash + "-"
	for cname := range known {
		if cname == wsHash || strings.HasPrefix(cname, prefix) {
			return true
		}
	}
	return false
}

func newestPartitionMtime(partDir string, rootMtime time.Time) (time.Time, error) {
	newest := rootMtime
	err := filepath.WalkDir(partDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
		return nil
	})
	return newest, err
}

func compactSkillImportObjects(partDir, workspacePath string) bool {
	objDir := filepath.Join(partDir, "objects.git")
	info, err := os.Lstat(objDir)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return false
	}

	var compacted bool
	locked, err := skillimports.TryLockForGC(partDir, workspacePath, func() error {
		keepCommits, ok := readSkillImportRecordCommits(filepath.Join(partDir, "records"))
		if !ok {
			return errors.New("unreadable skill-import records")
		}
		if err := syncSkillImportKeepRefs(objDir, keepCommits); err != nil {
			return err
		}
		cmd := exec.Command("git", "--git-dir", objDir, "gc", "--auto", "--quiet", "--prune=14.days.ago")
		cmd.Env = skillimports.IsolatedGitEnv()
		if err := cmd.Run(); err != nil {
			return err
		}
		compacted = true
		return nil
	})
	return err == nil && locked && compacted
}

func readSkillImportRecordCommits(recordsDir string) (map[string]bool, bool) {
	commits := map[string]bool{}
	entries, err := os.ReadDir(recordsDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return commits, true
		}
		return nil, false
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, rerr := os.ReadFile(filepath.Join(recordsDir, e.Name()))
		if rerr != nil {
			return nil, false
		}
		var rec struct {
			Commit string `json:"commit"`
		}
		if uerr := json.Unmarshal(data, &rec); uerr != nil || !isHexCommit(rec.Commit) {
			return nil, false
		}
		commits[strings.ToLower(rec.Commit)] = true
	}
	return commits, true
}

func isHexCommit(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

func syncSkillImportKeepRefs(objDir string, keepCommits map[string]bool) error {
	env := skillimports.IsolatedGitEnv()
	const keepPrefix = "refs/yolo-keep/"

	listCmd := exec.Command("git", "--git-dir", objDir, "for-each-ref", "--format=%(refname)", keepPrefix)
	listCmd.Env = env
	out, err := listCmd.Output()
	if err != nil {
		return err
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		commit := strings.TrimPrefix(line, keepPrefix)
		if !keepCommits[commit] {
			delCmd := exec.Command("git", "--git-dir", objDir, "update-ref", "-d", line)
			delCmd.Env = env
			if derr := delCmd.Run(); derr != nil {
				return derr
			}
		}
	}

	for commit := range keepCommits {
		checkCmd := exec.Command("git", "--git-dir", objDir, "cat-file", "-e", commit+"^{commit}")
		checkCmd.Env = env
		if cerr := checkCmd.Run(); cerr != nil {
			continue
		}
		updCmd := exec.Command("git", "--git-dir", objDir, "update-ref", keepPrefix+commit, commit)
		updCmd.Env = env
		if uerr := updCmd.Run(); uerr != nil {
			return uerr
		}
	}
	return nil
}
