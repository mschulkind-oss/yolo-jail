package storagetiers

// MountIdentity is the /proc/self/mountinfo entry covering a root: its mount point, filesystem
// type, per-mount options, and the kernel mount ID the statx probe returned.
type MountIdentity struct {
	MountID    uint64
	MountPoint string
	FSType     string
	Options    []string
}
