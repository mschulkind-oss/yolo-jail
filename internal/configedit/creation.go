package configedit

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"golang.org/x/sys/unix"
)

const createdConfigMode os.FileMode = 0o600

func applyProspectiveTargeted(workspace string, target config.ResolvedEditTarget, mutation Mutation, options ApplyOptions) (*Plan, error) {
	if !target.IsProspective() || !options.Target.IsProspective() || target.Format != configdoc.TOML {
		return nil, fmt.Errorf("yolo cannot create this config file. This is a bug in yolo, so report it")
	}
	plan, err := PlanEdit(nil, configdoc.TOML, mutation)
	if err != nil {
		return nil, fmt.Errorf("yolo could not plan the new config file: %w", err)
	}
	_, _, err = validateProspectiveTarget(workspace, target, plan.Updated, true, options)
	if err != nil {
		return nil, err
	}
	if options.DryRun || plan.Noop {
		if err := target.VerifyProspectiveAbsence(); err != nil {
			return nil, err
		}
		return plan, nil
	}

	parentPath := filepath.Dir(target.PhysicalPath)
	parent, release, err := openLockedParentDirectory(parentPath, options.HeldParentLock)
	if err != nil {
		return nil, err
	}
	defer release()
	if options.onProspectiveLocked != nil {
		options.onProspectiveLocked()
	}
	if err := verifyHeldParent(parent, parentPath, target); err != nil {
		return nil, err
	}
	if err := target.VerifyProspectiveAbsence(); err != nil {
		return nil, err
	}
	validatedSnapshot, preexisting, err := validateProspectiveTarget(workspace, target, plan.Updated, false, options)
	if err != nil {
		return nil, err
	}
	if err := target.VerifyProspectiveAbsence(); err != nil {
		return nil, err
	}
	if err := verifyHeldParent(parent, parentPath, target); err != nil {
		return nil, err
	}

	leaf := filepath.Base(target.PhysicalPath)
	temp, tempInfo, err := writeCreationTemp(parent, leaf, plan.Updated)
	if err != nil {
		return nil, fmt.Errorf("yolo could not prepare the new file %s: %w", target.PhysicalPath, err)
	}
	defer func() { _ = unix.Unlinkat(int(parent.Fd()), temp, 0) }()
	if err := verifyHeldParent(parent, parentPath, target); err != nil {
		return nil, err
	}
	if err := target.VerifyProspectiveAbsence(); err != nil {
		return nil, err
	}
	if options.onProspectiveBeforePublish != nil {
		options.onProspectiveBeforePublish()
	}
	if err := unix.Linkat(int(parent.Fd()), temp, int(parent.Fd()), leaf, 0); err != nil {
		if errors.Is(err, unix.EEXIST) {
			return nil, fmt.Errorf("%s appeared while yolo was creating it, so yolo did not replace it. Keep that file and run the command again", target.PhysicalPath)
		}
		return nil, fmt.Errorf("yolo could not create %s without replacing a file: %w", target.PhysicalPath, err)
	}
	if err := parent.Sync(); err != nil {
		return nil, rollbackCreation(parent, parentPath, leaf, tempInfo, fmt.Errorf("yolo could not save the folder that holds the new config: %w", err))
	}
	publishedInfo, err := statRegularAt(parent, leaf)
	if err != nil || !os.SameFile(tempInfo, publishedInfo) {
		if err == nil {
			err = fmt.Errorf("the new config file was swapped before yolo could check it")
		}
		return nil, rollbackCreation(parent, parentPath, leaf, tempInfo, err)
	}
	if options.onProspectivePublished != nil {
		options.onProspectivePublished()
	}
	if err := verifyHeldParent(parent, parentPath, target); err != nil {
		return nil, rollbackCreation(parent, parentPath, leaf, tempInfo, err)
	}
	actualBytes, err := readOwnedRegularAt(parent, leaf, tempInfo)
	if err != nil {
		return nil, rollbackCreation(parent, parentPath, leaf, tempInfo, fmt.Errorf("yolo could not read back the new config file: %w", err))
	}
	if !bytes.Equal(actualBytes, plan.Updated) {
		return nil, rollbackCreation(parent, parentPath, leaf, tempInfo, fmt.Errorf("the new config file does not hold what yolo validated"))
	}
	actualTarget, err := config.NewExplicitEditTarget(workspace, target.PhysicalPath, target.Role, target.Format)
	if err != nil {
		return nil, rollbackCreation(parent, parentPath, leaf, tempInfo, fmt.Errorf("yolo could not check the new config file: %w", err))
	}
	input, err := config.NewConfigReadInput(target.PhysicalPath, actualBytes)
	if err != nil {
		return nil, rollbackCreation(parent, parentPath, leaf, tempInfo, err)
	}
	// The published file is checked against the same pre-existing problems its plan tolerated.
	actual, err := config.ValidateExplicitEditTolerating(workspace, actualTarget, input, preexisting)
	if err != nil {
		return nil, rollbackCreation(parent, parentPath, leaf, tempInfo, fmt.Errorf("the new config file is invalid: %w", err))
	}
	actualSnapshot, ok := actual.SnapshotJSON()
	if !ok || actualSnapshot != validatedSnapshot {
		return nil, rollbackCreation(parent, parentPath, leaf, tempInfo, fmt.Errorf("the new config file does not mean what yolo planned. This is a bug in yolo, so report it"))
	}
	if err := verifyHeldParent(parent, parentPath, target); err != nil {
		return nil, rollbackCreation(parent, parentPath, leaf, tempInfo, err)
	}
	publishedAfter, err := statRegularAt(parent, leaf)
	if err != nil || !os.SameFile(tempInfo, publishedAfter) {
		if err == nil {
			err = fmt.Errorf("the new config file was swapped while yolo checked it")
		}
		return nil, rollbackCreation(parent, parentPath, leaf, tempInfo, err)
	}
	if options.Verify != nil {
		if err := options.Verify(nil, actualBytes); err != nil {
			return nil, rollbackCreation(parent, parentPath, leaf, tempInfo, fmt.Errorf("the new config failed verification: %w", err))
		}
	}
	if err := verifyHeldParent(parent, parentPath, target); err != nil {
		return nil, rollbackCreation(parent, parentPath, leaf, tempInfo, err)
	}
	finalInfo, err := statRegularAt(parent, leaf)
	if err != nil || !os.SameFile(tempInfo, finalInfo) {
		if err == nil {
			err = fmt.Errorf("the new config file was swapped after yolo checked it")
		}
		return nil, rollbackCreation(parent, parentPath, leaf, tempInfo, err)
	}
	finalBytes, err := readOwnedRegularAt(parent, leaf, tempInfo)
	if err != nil || !bytes.Equal(finalBytes, plan.Updated) {
		if err == nil {
			err = fmt.Errorf("the new config file changed after yolo checked it")
		}
		return nil, rollbackCreation(parent, parentPath, leaf, tempInfo, err)
	}
	if err := unix.Unlinkat(int(parent.Fd()), temp, 0); err != nil {
		return nil, fmt.Errorf("yolo created %s and checked it, but could not remove the temporary file %s. Inspect that file, then delete it: %w", target.PhysicalPath, filepath.Join(parentPath, temp), err)
	}
	if err := parent.Sync(); err != nil {
		return nil, fmt.Errorf("yolo created %s and checked it, but could not save its folder. Inspect the file before you run the command again: %w", target.PhysicalPath, err)
	}
	return plan, nil
}

// validateProspectiveTarget validates the new file's candidate bytes and returns the validated
// snapshot and the problems the config already had without the file, which it tolerated.
func validateProspectiveTarget(workspace string, target config.ResolvedEditTarget, candidate []byte, notify bool, options ApplyOptions) (string, []string, error) {
	if err := target.VerifyProspectiveAbsence(); err != nil {
		return "", nil, err
	}
	var preexisting []string
	result, err := target.ValidateProspective(workspace, candidate)
	if err != nil && config.EditProblems(err) != nil {
		// The config without this file is the one before the edit; what it already fails
		// validation for does not refuse creating the file (config.EditProblems).
		_, absentErr := target.ValidateProspective(workspace, []byte{})
		if preexisting = config.EditProblems(absentErr); preexisting != nil {
			result, err = target.ValidateProspectiveTolerating(workspace, candidate, preexisting)
		}
	}
	if err != nil {
		return "", nil, fmt.Errorf("the new config would be invalid: %w", err)
	}
	snapshot, ok := result.SnapshotJSON()
	if !ok {
		return "", nil, fmt.Errorf("yolo could not validate the new config. This is a bug in yolo, so report it")
	}
	if notify && options.OnValidated != nil {
		options.OnValidated(result)
	}
	return snapshot, preexisting, nil
}

func verifyHeldParent(parent *os.File, parentPath string, target config.ResolvedEditTarget) error {
	if err := verifyParentDirectory(parent, parentPath); err != nil {
		return err
	}
	return target.VerifyProspectiveParent()
}

func writeCreationTemp(parent *os.File, leaf string, data []byte) (string, os.FileInfo, error) {
	for range 16 {
		token := make([]byte, 12)
		if _, err := rand.Read(token); err != nil {
			return "", nil, err
		}
		name := "." + leaf + ".yolo-create-" + hex.EncodeToString(token)
		fd, err := unix.Openat(int(parent.Fd()), name, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, uint32(createdConfigMode.Perm()))
		if errors.Is(err, unix.EEXIST) {
			continue
		}
		if err != nil {
			return "", nil, err
		}
		file := os.NewFile(uintptr(fd), name)
		if err := file.Chmod(createdConfigMode); err != nil {
			_ = file.Close()
			_ = unix.Unlinkat(int(parent.Fd()), name, 0)
			return "", nil, err
		}
		if _, err := file.Write(data); err != nil {
			_ = file.Close()
			_ = unix.Unlinkat(int(parent.Fd()), name, 0)
			return "", nil, err
		}
		if err := file.Sync(); err != nil {
			_ = file.Close()
			_ = unix.Unlinkat(int(parent.Fd()), name, 0)
			return "", nil, err
		}
		info, statErr := file.Stat()
		closeErr := file.Close()
		if statErr != nil {
			_ = unix.Unlinkat(int(parent.Fd()), name, 0)
			return "", nil, statErr
		}
		if closeErr != nil {
			_ = unix.Unlinkat(int(parent.Fd()), name, 0)
			return "", nil, closeErr
		}
		return name, info, nil
	}
	return "", nil, fmt.Errorf("could not allocate a unique temporary config name")
}

// readOwnedRegularAt rejects links, special files, and replacement inodes before reading bytes.
func readOwnedRegularAt(parent *os.File, name string, own os.FileInfo) ([]byte, error) {
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("the new config path is not a regular file")
	}
	if !os.SameFile(own, info) {
		return nil, fmt.Errorf("the new config path no longer names the file yolo created")
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func statRegularAt(parent *os.File, name string) (os.FileInfo, error) {
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("the new config path is not a regular file")
	}
	return info, nil
}

func rollbackCreation(parent *os.File, parentPath, leaf string, own os.FileInfo, cause error) error {
	fd := int(parent.Fd())
	targetPath := filepath.Join(parentPath, leaf)
	for range 16 {
		token := make([]byte, 12)
		if _, err := rand.Read(token); err != nil {
			return fmt.Errorf("%w. yolo then could not name a temporary file to remove the new config (%v). Inspect %s before you run the command again", cause, err, targetPath)
		}
		quarantine := "." + leaf + ".yolo-rollback-" + hex.EncodeToString(token)
		err := renameNoReplaceAt(fd, leaf, quarantine)
		if errors.Is(err, unix.EEXIST) {
			continue
		}
		if errors.Is(err, unix.ENOENT) {
			return fmt.Errorf("%w. The new config file is already gone, so nothing is left behind", cause)
		}
		if err != nil {
			return fmt.Errorf("%w. yolo could not safely move the new config file aside. Inspect %s and keep it before you run the command again: %v", cause, targetPath, err)
		}
		movedInfo, statErr := statRegularAt(parent, quarantine)
		if statErr == nil && os.SameFile(own, movedInfo) {
			quarantinePath := filepath.Join(parentPath, quarantine)
			if err := unix.Unlinkat(fd, quarantine, 0); err != nil {
				return fmt.Errorf("%w. yolo could not delete the new config file, which is now at %s. Inspect it before you run the command again: %v", cause, quarantinePath, err)
			}
			_ = parent.Sync()
			return fmt.Errorf("%w. yolo removed the new config file", cause)
		}
		restoreErr := renameNoReplaceAt(fd, quarantine, leaf)
		if restoreErr != nil {
			return fmt.Errorf("%w. yolo kept an external replacement at %s, because moving it back to %s would overwrite another file (%v). Inspect both paths before you run the command again", cause, filepath.Join(parentPath, quarantine), targetPath, restoreErr)
		}
		return fmt.Errorf("%w. Something else replaced the new file, so yolo put that external replacement back at %s and did not delete it. Inspect it before you run the command again", cause, targetPath)
	}
	return fmt.Errorf("%w. yolo could not name a temporary file to remove the new config. Inspect %s before you run the command again", cause, targetPath)
}
