package entrypoint

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// renameLoopEntry is injectable so tests can replace the inspected entry at the atomic move
// boundary and verify that a raced-in file is restored rather than unlinked.
var renameLoopEntry = renameNoReplaceBetweenAt

func removeLoopingLink(home string, found loopInspection) error {
	if !found.cycle || !found.inHome {
		return fmt.Errorf("loop is not confined to the jail home")
	}
	rel, err := relativeHomePath(home, found.link)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return fmt.Errorf("open jail home for confined symlink repair: %w", err)
	}
	defer root.Close()

	parent, base := filepath.Split(rel)
	parent = filepath.Clean(parent)
	if parent == "" {
		parent = "."
	}
	parentRoot, err := openRealHomeParent(root, parent)
	if err != nil {
		return err
	}
	defer parentRoot.Close()
	parentDir, err := parentRoot.Open(".")
	if err != nil {
		return fmt.Errorf("open confined symlink parent %s: %w", filepath.Dir(found.link), err)
	}
	defer parentDir.Close()

	before, err := parentRoot.Lstat(base)
	if err != nil {
		return fmt.Errorf("yolo found a symlink loop at %s and was about to remove it, but could not check it first (%w), so yolo left it alone. If %s is still a link, remove it with rm %s. Then start the jail again", found.link, err, found.link, found.link)
	}
	if before.Mode()&os.ModeSymlink == 0 || !os.SameFile(found.info, before) {
		return fmt.Errorf("yolo found a symlink loop at %s and was about to remove it, but the path changed first, so yolo left it alone. If %s is still a link, remove it with rm %s. Then start the jail again", found.link, found.link, found.link)
	}
	if target, err := parentRoot.Readlink(base); err != nil || target != found.rawTarget {
		return fmt.Errorf("yolo found a symlink loop at %s and was about to remove it, but the path changed first, so yolo left it alone. If %s is still a link, remove it with rm %s. Then start the jail again", found.link, found.link, found.link)
	}

	for range 16 {
		token := make([]byte, 12)
		if _, err := rand.Read(token); err != nil {
			return fmt.Errorf("yolo found a symlink loop at %s but could not move it aside safely (%v), so it left it alone. Remove it with rm %s, then start the jail again", found.link, err, found.link)
		}
		quarantine := ".yolo-loop-quarantine-" + hex.EncodeToString(token)
		if err := parentRoot.Mkdir(quarantine, 0o700); err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return fmt.Errorf("yolo found a symlink loop at %s but could not move it aside safely (%v), so it left it alone. Remove it with rm %s, then start the jail again", found.link, err, found.link)
		}
		quarantineInfo, err := parentRoot.Lstat(quarantine)
		if err != nil || !quarantineInfo.IsDir() || quarantineInfo.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("yolo found a symlink loop at %s but could not move it aside safely, so it left it alone. Remove it with rm %s, then start the jail again", found.link, found.link)
		}
		quarantineRoot, err := parentRoot.OpenRoot(quarantine)
		if err != nil {
			return fmt.Errorf("yolo found a symlink loop at %s but could not move it aside safely (%v), so it left it alone. Remove it with rm %s, then start the jail again", found.link, err, found.link)
		}
		openedInfo, err := quarantineRoot.Stat(".")
		if err != nil || !os.SameFile(quarantineInfo, openedInfo) {
			_ = quarantineRoot.Close()
			return fmt.Errorf("yolo found a symlink loop at %s but could not move it aside safely, so it left it alone. Remove it with rm %s, then start the jail again", found.link, found.link)
		}
		quarantineDir, err := quarantineRoot.Open(".")
		if err != nil {
			_ = quarantineRoot.Close()
			_ = parentRoot.Remove(quarantine)
			return fmt.Errorf("yolo found a symlink loop at %s but could not move it aside safely (%v), so it left it alone. Remove it with rm %s, then start the jail again", found.link, err, found.link)
		}

		moveErr := renameLoopEntry(int(parentDir.Fd()), base, int(quarantineDir.Fd()), "entry")
		if moveErr != nil {
			_ = quarantineDir.Close()
			_ = quarantineRoot.Close()
			_ = parentRoot.Remove(quarantine)
			if errors.Is(moveErr, unix.EEXIST) {
				continue
			}
			return fmt.Errorf("yolo found a symlink loop at %s but could not move it aside safely (%v), so it left it alone. Remove it with rm %s, then start the jail again", found.link, moveErr, found.link)
		}

		moved, statErr := quarantineRoot.Lstat("entry")
		movedTarget, targetErr := quarantineRoot.Readlink("entry")
		if statErr != nil || targetErr != nil || moved.Mode()&os.ModeSymlink == 0 ||
			!os.SameFile(found.info, moved) || movedTarget != found.rawTarget {
			restoreErr := renameLoopEntry(int(quarantineDir.Fd()), "entry", int(parentDir.Fd()), base)
			_ = quarantineDir.Close()
			_ = quarantineRoot.Close()
			if restoreErr != nil {
				preserved := filepath.Join(filepath.Dir(found.link), quarantine, "entry")
				return fmt.Errorf("yolo moved the looping link %s to %s, then found something new at %s (%v), so it stopped. Nothing was deleted. Keep what you want from the two paths, delete the rest, then start the jail again", found.link, preserved, found.link, restoreErr)
			}
			_ = parentRoot.Remove(quarantine)
			return fmt.Errorf("yolo found a symlink loop at %s and was about to remove it, but it changed first, so yolo put it back and left it alone. If %s is still a link, remove it with rm %s. Then start the jail again", found.link, found.link, found.link)
		}

		// The exact inspected symlink now sits in a private, same-parent quarantine. Recheck
		// its identity there before unlinking; no path outside the anchored home is traversed.
		current, statErr := quarantineRoot.Lstat("entry")
		currentTarget, targetErr := quarantineRoot.Readlink("entry")
		if statErr != nil || targetErr != nil || !os.SameFile(found.info, current) || currentTarget != found.rawTarget {
			restoreErr := renameLoopEntry(int(quarantineDir.Fd()), "entry", int(parentDir.Fd()), base)
			_ = quarantineDir.Close()
			_ = quarantineRoot.Close()
			if restoreErr != nil {
				preserved := filepath.Join(filepath.Dir(found.link), quarantine, "entry")
				return fmt.Errorf("yolo moved the looping link %s to %s, then found something new at %s (%v), so it stopped. Nothing was deleted. Keep what you want from the two paths, delete the rest, then start the jail again", found.link, preserved, found.link, restoreErr)
			}
			_ = parentRoot.Remove(quarantine)
			return fmt.Errorf("yolo found a symlink loop at %s and was about to remove it, but it changed first, so yolo put it back and left it alone. If %s is still a link, remove it with rm %s. Then start the jail again", found.link, found.link, found.link)
		}
		if err := quarantineRoot.Remove("entry"); err != nil {
			_ = quarantineDir.Close()
			_ = quarantineRoot.Close()
			preserved := filepath.Join(filepath.Dir(found.link), quarantine, "entry")
			return fmt.Errorf("yolo moved the looping link out of %s to %s but could not delete it (%w). Delete it with rm %s, then start the jail again", found.link, preserved, err, preserved)
		}
		_ = quarantineDir.Close()
		_ = quarantineRoot.Close()
		if err := parentRoot.Remove(quarantine); err != nil {
			return fmt.Errorf("yolo removed the looping link at %s, but could not delete the empty folder it moved it into, %s (%w). Delete it with rmdir %s, then start the jail again", found.link, filepath.Join(filepath.Dir(found.link), quarantine), err, filepath.Join(filepath.Dir(found.link), quarantine))
		}
		return nil
	}
	return fmt.Errorf("yolo found a symlink loop at %s but could not move it aside safely, so it left it alone. Remove it with rm %s, then start the jail again", found.link, found.link)
}

func openRealHomeParent(home *os.Root, rel string) (*os.Root, error) {
	current, err := home.OpenRoot(".")
	if err != nil {
		return nil, fmt.Errorf("open confined jail home: %w", err)
	}
	if rel == "." {
		return current, nil
	}
	for _, part := range splitPath(rel) {
		info, err := current.Lstat(part)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			_ = current.Close()
			return nil, fmt.Errorf("yolo found a symlink loop below %s but did not remove it, because %s is not a plain folder. Check it with ls -ld %s, fix or remove it, then start the jail again", filepath.Join(home.Name(), rel), filepath.Join(home.Name(), rel), filepath.Join(home.Name(), rel))
		}
		next, err := current.OpenRoot(part)
		if err != nil {
			_ = current.Close()
			return nil, fmt.Errorf("yolo could not open %s to check a symlink loop below it (%w). Check it with ls -ld, then start the jail again", filepath.Join(home.Name(), rel), err)
		}
		opened, err := next.Stat(".")
		_ = current.Close()
		if err != nil || !os.SameFile(info, opened) {
			_ = next.Close()
			return nil, fmt.Errorf("yolo found a symlink loop below %s but did not remove it, because that folder changed while yolo was checking. Start the jail again", filepath.Join(home.Name(), rel))
		}
		current = next
	}
	return current, nil
}

func relativeHomePath(home, path string) (string, error) {
	homeAbs, err := filepath.Abs(home)
	if err != nil {
		return "", err
	}
	pathAbs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(filepath.Clean(homeAbs), filepath.Clean(pathAbs))
	if err != nil || rel == "." || rel == ".." || filepath.IsAbs(rel) || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("the link %s leaves the jail's home, so yolo left it alone. Remove it with rm %s, then start the jail again", path, path)
	}
	return rel, nil
}

func splitPath(rel string) []string {
	var parts []string
	for rel != "." && rel != string(filepath.Separator) {
		part := filepath.Base(rel)
		parts = append([]string{part}, parts...)
		rel = filepath.Dir(rel)
	}
	return parts
}
