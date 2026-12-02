package loopholegrant

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// SnapshotSchema is the schema identifier for <workspace>/.yolo/access/<launch-id>.json.
const SnapshotSchema = "yolo.access.snapshot/1"

// Snapshot is the sanitized per-launch non-broker loophole standing written by the launch
// and rewritten atomically by live apply. It holds only grant standings and valued-kind
// values, never settings or secrets.
type Snapshot struct {
	Schema    string             `json:"schema"`
	LaunchID  string             `json:"launch_id"`
	Workspace string             `json:"workspace"`
	Container string             `json:"container,omitempty"`
	Loopholes []SnapshotLoophole `json:"loopholes"`
}

// SnapshotLoophole is one grant-declaring loophole's sanitized standing in Snapshot.
type SnapshotLoophole struct {
	Loophole string          `json:"loophole"`
	Pack     string          `json:"pack"`
	Access   string          `json:"access,omitempty"`
	Kinds    map[string]Kind `json:"kinds"`
}

func validSnapshotLaunchID(id string) bool {
	return id != "" && !strings.ContainsAny(id, "/\\.")
}

func copyKinds(src map[string]Kind) map[string]Kind {
	out := make(map[string]Kind, len(src))
	for k, v := range src {
		v.Values = append([]string(nil), v.Values...)
		out[k] = v
	}
	return out
}

func (s Snapshot) check() error {
	if s.Schema != SnapshotSchema {
		return fmt.Errorf("access snapshot: unexpected schema %q", s.Schema)
	}
	if !validSnapshotLaunchID(s.LaunchID) {
		return errors.New("access snapshot: invalid launch_id")
	}
	for _, lp := range s.Loopholes {
		if lp.Loophole == "" {
			return errors.New("access snapshot: loophole entry has no name")
		}
		for k, kind := range lp.Kinds {
			if k == "" || !kind.Standing.Valid() {
				return fmt.Errorf("access snapshot: invalid kind %q on %q", k, lp.Loophole)
			}
		}
	}
	return nil
}

// WriteSnapshot atomically writes <workspace>/.yolo/access/<launch-id>.json.
func WriteSnapshot(workspace string, snap Snapshot) error {
	if workspace == "" {
		return errors.New("access snapshot: workspace is empty")
	}
	if snap.Schema == "" {
		snap.Schema = SnapshotSchema
	}
	if snap.Workspace == "" {
		snap.Workspace = workspace
	}
	if snap.Loopholes == nil {
		snap.Loopholes = []SnapshotLoophole{}
	}
	sort.Slice(snap.Loopholes, func(i, j int) bool {
		return snap.Loopholes[i].Loophole < snap.Loopholes[j].Loophole
	})
	if err := snap.check(); err != nil {
		return err
	}
	if _, err := paths.EnsureWorkspaceStateDir(workspace); err != nil {
		return err
	}
	yr, err := paths.OpenStateDirRoot(paths.WorkspaceStateDir(workspace))
	if err != nil {
		return err
	}
	defer yr.Close()
	if err := yr.Mkdir(paths.WorkspaceAccessDirName, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	dir, err := paths.OpenStateSubdirRoot(yr, paths.WorkspaceAccessDirName, paths.WorkspaceAccessDir(workspace))
	if err != nil {
		return err
	}
	defer dir.Close()
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	tmp := "." + snap.LaunchID + ".tmp"
	_ = dir.Remove(tmp)
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(data, '\n'))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = dir.Remove(tmp)
		return werr
	}
	if err := dir.Rename(tmp, snap.LaunchID+".json"); err != nil {
		_ = dir.Remove(tmp)
		return err
	}
	return nil
}

// ReadSnapshot reads <workspace>/.yolo/access/<launch-id>.json, refusing symlinks,
// malformed data, and snapshots whose workspace or launch_id does not match.
func ReadSnapshot(workspace, launchID, expectedWorkspace string) (*Snapshot, error) {
	if workspace == "" || !validSnapshotLaunchID(launchID) {
		return nil, os.ErrNotExist
	}
	yr, err := paths.OpenStateDirRoot(paths.WorkspaceStateDir(workspace))
	if err != nil {
		return nil, err
	}
	defer yr.Close()
	dir, err := paths.OpenStateSubdirRoot(yr, paths.WorkspaceAccessDirName, paths.WorkspaceAccessDir(workspace))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	name := launchID + ".json"
	f, err := dir.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) {
		return nil, errNotRegular
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errNotRegular
	}
	data, err := io.ReadAll(io.LimitReader(f, fileCap+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > fileCap {
		return nil, fmt.Errorf("access snapshot %s exceeds %d bytes", filepath.Join(paths.WorkspaceAccessDir(workspace), name), fileCap)
	}
	var snap Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return nil, err
	}
	if err := snap.check(); err != nil {
		return nil, err
	}
	if snap.LaunchID != launchID {
		return nil, errors.New("access snapshot: launch_id mismatch")
	}
	if expectedWorkspace != "" && snap.Workspace != expectedWorkspace {
		return nil, errors.New("access snapshot: workspace mismatch")
	}
	return &snap, nil
}

// UpdateSnapshotLoophole atomically updates one loophole's entry in
// <workspace>/.yolo/access/<launch-id>.json from block, preserving other loopholes.
func UpdateSnapshotLoophole(workspace, launchID, container, loopholeName string, block Block) error {
	if !validSnapshotLaunchID(launchID) {
		return errors.New("access snapshot: invalid launch_id")
	}
	snap, err := ReadSnapshot(workspace, launchID, workspace)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		snap = &Snapshot{
			Schema:    SnapshotSchema,
			LaunchID:  launchID,
			Workspace: workspace,
			Container: container,
			Loopholes: []SnapshotLoophole{},
		}
	}
	if snap.Container == "" {
		snap.Container = container
	}
	pack := block.Pack
	if pack == "" {
		pack = loopholeName
	}
	entry := SnapshotLoophole{
		Loophole: loopholeName,
		Pack:     pack,
		Access:   block.Access,
		Kinds:    copyKinds(block.Kinds),
	}
	replaced := false
	for i := range snap.Loopholes {
		if snap.Loopholes[i].Loophole == loopholeName {
			snap.Loopholes[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		snap.Loopholes = append(snap.Loopholes, entry)
	}
	return WriteSnapshot(workspace, *snap)
}
