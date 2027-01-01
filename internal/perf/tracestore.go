package perf

// Admission owns every content effect, independently of the legacy TraceSink. Callers supply
// explicit host-only roots. No constructor here reads HOME, registers jail sources, or wires a
// launch. The protocol is nonblocking flock on Linux/Darwin; uncertainty declines recording.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const (
	MaxRetainedTraces    = 50
	MaxTraceContentBytes = int64(1 << 20)
	MaxStoreContentBytes = int64(10000000)
	diagnosticBytes      = 512
	identityLimit        = 512
)

var (
	admissionLockTimeout = 15 * time.Second
	maxRetainedTraces    = MaxRetainedTraces
)

// TraceMetadata retains only the seven public metadata keys. Workspace is a short code,
// never a locator; source registration belongs to the separate, host-private root.
type TraceMetadata struct {
	Trace     string `json:"trace"`
	Kind      string `json:"kind"`
	Start     int64  `json:"start"`
	Jail      string `json:"jail"`
	Workspace string `json:"workspace"`
	Version   string `json:"version"`
	Commit    string `json:"commit"`
}

// TraceWorkspaceFile is the host-private file within a trace's private directory
// recording the originating host workspace path for `yolo trace list` display.
// It never enters public meta.json or trace exports (OQ-TR3, startup-tracing.md §5.3).
const TraceWorkspaceFile = "workspace.json"

// TraceWorkspaceRecord is the JSON payload of TraceWorkspaceFile.
//
// Setup is the launch's setup name and SetupKind its notch ("jail", "guest" or "host"), recorded
// as soon as the launch resolves them so a trace that stops early still knows them. Both stay
// out of the public meta.json, which keeps its seven keys.
type TraceWorkspaceRecord struct {
	Path      string `json:"path,omitempty"`
	Setup     string `json:"setup,omitempty"`
	SetupKind string `json:"setup_kind,omitempty"`
}

// TraceUsage exposes counts, not filesystem paths or private source payloads.
type TraceUsage struct {
	Traces int
	Bytes  int64
}

// TraceStore serializes physical-peak admission across independent processes. Each operation
// opens a separate admission descriptor: unlocking another operation's file description cannot
// release its protection. Close requires callers first to close their claims/writers.
type TraceStore struct {
	root, private    *os.Root
	rootInfo         fs.FileInfo
	privateInfo      fs.FileInfo
	admissionInfo    fs.FileInfo
	inventoryObserve func() // Test hook observing full-store inventory walks.
}

// TraceClaim holds a shared lock on one admitted directory/lock identity. A parent keeps its
// claim until its child's successful Join is acknowledged, then closes only its own descriptor.
type TraceClaim struct {
	store              *TraceStore
	id                 string
	dir                *os.Root
	dirInfo            fs.FileInfo
	lock               *os.File
	lockInfo           fs.FileInfo
	mu                 sync.Mutex
	closed             bool
	diagnostic         bool
	publisher          bool
	launcherCreated    bool
	publication        TracePublicationState
	publicationMeta    *TraceMetadata
	pendingControl     *pendingRegistration
	publicationObserve func(string, *os.File) // Fault tests observe real descriptor boundaries; never substitute I/O.
}

// TraceWriter is one exclusively created lane, appended synchronously without buffering or
// fsync. It holds its own live claim even when the creating claim closes. A failed/short append
// disables the lane; any physically written tail stays charged and is never retried.
type TraceWriter struct {
	claim    *TraceClaim
	file     *os.File
	name     string
	info     fs.FileInfo
	mu       sync.Mutex
	disabled bool
	launcher bool
}

type storeIdentity struct {
	Root      [2]uint64 `json:"root"`
	Private   [2]uint64 `json:"private"`
	Admission [2]uint64 `json:"admission"`
	Directory [2]uint64 `json:"directory"`
	Lock      [2]uint64 `json:"lock"`
}

type storeEntry struct {
	id       string
	bytes    int64
	meta     TraceMetadata
	identity storeIdentity
	known    bool
	migrated bool
	pending  *pendingRegistration
}

type storeInventory struct {
	bytes        int64
	entries      []storeEntry
	unrecognized []UnrecognizedTrace
}

// UnrecognizedTrace names a trace-store entry that failed structural recognition. Its bytes stay
// counted against the caps, but it is never read, joined, adopted, or pruned.
type UnrecognizedTrace struct {
	ID     string
	Path   string
	Reason string
}

const (
	metadataSlotBytes    = 452
	publicationSealBytes = 33
)

type pendingRegistration struct {
	Version       uint8     `json:"version"`
	Trace         string    `json:"trace"`
	Start         int64     `json:"start"`
	LauncherLane  bool      `json:"launcher_lane"`
	MetaSlotBytes int64     `json:"meta_slot_bytes"`
	MetaSlot      [2]uint64 `json:"meta_slot"`
	SealSlot      [2]uint64 `json:"seal_slot"`
}

// TracePublicationState distinguishes exposure, an identical no-op, and frozen refusal.
type TracePublicationState uint8

const (
	TracePublicationUnavailable TracePublicationState = iota
	TracePublished
	TraceAlreadyPublished
	TracePublicationConflict
)

type TracePublicationResult struct{ State TracePublicationState }

func readStoreBytes(r *os.Root, name string, size int) ([]byte, fs.FileInfo, error) {
	f, err := safeStoreFile(r, name, os.O_RDONLY)
	if err != nil {
		return nil, nil, err
	}
	i, se := f.Stat()
	p, re := io.ReadAll(io.LimitReader(f, int64(size+1)))
	ce := f.Close()
	if se != nil || re != nil || ce != nil || len(p) != size || i.Size() != int64(size) {
		return nil, nil, traceDeclinedAccounting("store metadata or seal record size is invalid")
	}
	return p, i, nil
}

func exactStoreJSON(p []byte, target any, keys []string) bool {
	d := json.NewDecoder(bytes.NewReader(p))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return false
		}
		name, ok := key.(string)
		if !ok || seen[name] {
			return false
		}
		seen[name] = true
		var value json.RawMessage
		if d.Decode(&value) != nil || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return false
		}
		switch name {
		case "root", "private", "admission", "directory", "lock", "meta_slot", "seal_slot":
			var pair []json.RawMessage
			if json.Unmarshal(value, &pair) != nil || len(pair) != 2 {
				return false
			}
			for _, part := range pair {
				var number uint64
				if bytes.Equal(bytes.TrimSpace(part), []byte("null")) || json.Unmarshal(part, &number) != nil {
					return false
				}
			}
		}
	}
	if _, err := d.Token(); err != nil || d.Decode(new(any)) != io.EOF || len(seen) != len(keys) {
		return false
	}
	for _, key := range keys {
		if !seen[key] {
			return false
		}
	}
	return json.Unmarshal(p, target) == nil
}

func pendingControl(rootInfo fs.FileInfo, r *os.Root, id string) (*pendingRegistration, error) {
	f, err := safeStoreFile(r, ".pending", os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	i, se := f.Stat()
	p, re := io.ReadAll(io.LimitReader(f, identityLimit+1))
	ce := f.Close()
	var control pendingRegistration
	if se != nil || !sameDev(i, rootInfo) || re != nil || ce != nil || len(p) > identityLimit || !exactStoreJSON(p, &control, []string{"version", "trace", "start", "launcher_lane", "meta_slot_bytes", "meta_slot", "seal_slot"}) || control.Version != 1 || control.Trace != id || control.Start <= 0 || !control.LauncherLane || control.MetaSlotBytes != metadataSlotBytes || control.MetaSlot[1] == 0 || control.SealSlot[1] == 0 {
		return nil, traceDeclinedAccounting("pending trace registration is unreadable or invalid")
	}
	return &control, nil
}

func validPendingMetadata(p []byte, id string, start int64) (TraceMetadata, error) {
	var m TraceMetadata
	var fields map[string]json.RawMessage
	if json.Unmarshal(p, &fields) != nil || len(fields) != 7 {
		return m, traceDeclinedAccounting("trace metadata JSON is malformed")
	}
	for _, key := range []string{"trace", "kind", "start", "jail", "workspace", "version", "commit"} {
		v, ok := fields[key]
		if !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return m, traceDeclinedAccounting("trace metadata is missing required fields")
		}
	}
	if !exactStoreJSON(p, &m, []string{"trace", "kind", "start", "jail", "workspace", "version", "commit"}) || !validPendingSnapshot(m, id, start) {
		return m, traceDeclinedAccounting("trace metadata values are invalid")
	}
	return m, nil
}

func validPendingSnapshot(m TraceMetadata, id string, start int64) bool {
	if m.Trace != id || m.Start != start || start <= 0 || (m.Kind != "launch" && m.Kind != "attach" && m.Kind != "incomplete") {
		return false
	}
	for _, v := range []string{m.Kind, m.Jail, m.Workspace, m.Version, m.Commit} {
		if len(v) > 64 || strings.IndexFunc(v, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._+-", r))
		}) >= 0 {
			return false
		}
	}
	return true
}

// readStrictIdentity reads and validates .identity with exact 5-key JSON and nonzero inodes (TR-D24).
func readStrictIdentity(rootInfo fs.FileInfo, r *os.Root) (storeIdentity, error) {
	f, err := safeStoreFile(r, ".identity", os.O_RDONLY)
	if err != nil {
		return storeIdentity{}, err
	}
	ii, ise := f.Stat()
	identityBytes, readErr := io.ReadAll(io.LimitReader(f, identityLimit+1))
	closeErr := f.Close()
	var id storeIdentity
	if ise != nil || !sameDev(ii, rootInfo) || readErr != nil || closeErr != nil || len(identityBytes) > identityLimit ||
		!exactStoreJSON(identityBytes, &id, []string{"root", "private", "admission", "directory", "lock"}) ||
		id.Root[1] == 0 || id.Private[1] == 0 || id.Admission[1] == 0 || id.Directory[1] == 0 || id.Lock[1] == 0 {
		return storeIdentity{}, traceDeclinedAccounting("trace identity record is unreadable or invalid")
	}
	return id, nil
}

// Recognition is private admission evidence, not an offline public-reader requirement.
func recognizePending(rootInfo fs.FileInfo, r *os.Root, id string) (*pendingRegistration, TraceMetadata, error) {
	return recognizePendingWithMode(rootInfo, r, id, true)
}

// recognizePendingMigrated re-verifies all non-inode pending/published invariants after a
// cross-filesystem store migration (TR-D24).
func recognizePendingMigrated(rootInfo fs.FileInfo, r *os.Root, id string) (*pendingRegistration, TraceMetadata, error) {
	return recognizePendingWithMode(rootInfo, r, id, false)
}

func recognizePendingWithMode(rootInfo fs.FileInfo, r *os.Root, id string, checkInodes bool) (*pendingRegistration, TraceMetadata, error) {
	if _, err := readStrictIdentity(rootInfo, r); err != nil {
		return nil, TraceMetadata{}, err
	}
	control, err := pendingControl(rootInfo, r, id)
	if err != nil {
		return nil, TraceMetadata{}, err
	}
	seal, si, err := readStoreBytes(r, ".publication-seal", publicationSealBytes)
	if err != nil {
		return nil, TraceMetadata{}, err
	}
	if checkInodes {
		if !matchesInodeOnDev(control.SealSlot, si, rootInfo) {
			return nil, TraceMetadata{}, traceDeclinedAccounting("pending publication seal inode does not match registration")
		}
	} else if !sameDev(si, rootInfo) {
		return nil, TraceMetadata{}, traceDeclinedAccounting("pending publication seal is on a different device")
	}
	_, publicErr := r.Lstat("meta.json")
	_, slotErr := r.Lstat(".meta-slot")
	name := ".meta-slot"
	published := publicErr == nil
	if published {
		if !errors.Is(slotErr, fs.ErrNotExist) {
			return nil, TraceMetadata{}, traceDeclinedAccounting("published trace still has a pending metadata slot")
		}
		name = "meta.json"
	} else if !errors.Is(publicErr, fs.ErrNotExist) || slotErr != nil {
		return nil, TraceMetadata{}, traceDeclinedAccounting("pending trace metadata slot is missing or inconsistent")
	}
	p, mi, err := readStoreBytes(r, name, metadataSlotBytes)
	if err != nil {
		return nil, TraceMetadata{}, err
	}
	if checkInodes {
		if !matchesInodeOnDev(control.MetaSlot, mi, rootInfo) {
			return nil, TraceMetadata{}, traceDeclinedAccounting("pending metadata slot inode does not match registration")
		}
	} else if !sameDev(mi, rootInfo) {
		return nil, TraceMetadata{}, traceDeclinedAccounting("pending metadata slot is on a different device")
	}
	m := TraceMetadata{Trace: id, Start: control.Start}
	if published {
		digest := sha256.Sum256(p)
		if seal[0] != 1 || !bytes.Equal(seal[1:], digest[:]) {
			return nil, m, traceDeclinedAccounting("published trace metadata digest does not match seal")
		}
		m, err = validPendingMetadata(p, id, control.Start)
		if err != nil {
			return nil, m, err
		}
	} else if !bytes.Equal(seal, make([]byte, publicationSealBytes)) || !bytes.Equal(p, bytes.Repeat([]byte(" "), metadataSlotBytes)) {
		return nil, m, traceDeclinedAccounting("uninitialized pending metadata slot or seal was modified")
	}
	return control, m, nil
}

func openClaimDirFD(c *TraceClaim) (*os.File, error) {
	f, err := c.dir.Open(".")
	if err != nil {
		return nil, traceDeclinedOwnership("trace directory handle could not be opened")
	}
	i, err := f.Stat()
	if err != nil || !owned(i, true) || !os.SameFile(i, c.dirInfo) {
		f.Close()
		return nil, traceDeclinedOwnership("trace directory ownership or identity changed")
	}
	return f, nil
}

func (c *TraceClaim) writePendingSlot(name string, p []byte, identity [2]uint64) error {
	f, err := safeStoreFile(c.dir, name, os.O_RDWR)
	if err != nil {
		return err
	}
	i, se := f.Stat()
	if se != nil || !matchesInodeOnDev(identity, i, c.store.rootInfo) || i.Size() != int64(len(p)) {
		f.Close()
		return traceDeclinedAccounting("pending publication slot identity or size changed")
	}
	if c.publicationObserve != nil {
		c.publicationObserve(name+".write", f)
	}
	n, we := f.WriteAt(p, 0)
	if c.publicationObserve != nil {
		c.publicationObserve(name+".close", f)
	}
	ce := f.Close()
	if we != nil || n != len(p) || ce != nil {
		return traceDeclinedAccounting("pending publication slot write was incomplete")
	}
	return nil
}

// PublishPending performs at most one physical attempt. Uncertainty freezes the owner; an
// identical successful request only revalidates the exact registered snapshot, never rewrites.
func (c *TraceClaim) PublishPending(meta TraceMetadata) (TracePublicationResult, error) {
	unavailable := TracePublicationResult{State: TracePublicationUnavailable}
	if !c.mu.TryLock() {
		return unavailable, traceDeclinedLocking("trace claim lock is already held")
	}
	defer c.mu.Unlock()
	if !c.publisher || c.closed {
		return unavailable, traceDeclinedAccounting("trace claim is closed or not the pending publisher")
	}
	repeated := c.publicationMeta != nil
	if repeated {
		if *c.publicationMeta != meta {
			c.publication = TracePublicationConflict
			return TracePublicationResult{State: c.publication}, traceDeclinedAccounting("trace publication metadata conflicts with an earlier attempt")
		}
		if c.publication != TracePublished {
			return TracePublicationResult{State: c.publication}, traceDeclinedAccounting("trace publication already failed and cannot be retried")
		}
	} else {
		frozen := meta
		c.publicationMeta = &frozen
		c.publication = TracePublicationUnavailable
	}
	if c.pendingControl == nil || !validPendingSnapshot(meta, c.id, c.pendingControl.Start) {
		return unavailable, traceDeclinedAccounting("trace publication metadata is invalid")
	}
	p, err := json.Marshal(meta)
	if err != nil || len(p) > metadataSlotBytes {
		return unavailable, traceDeclinedRoom("trace metadata exceeds the reserved publication slot")
	}
	p = append(p, bytes.Repeat([]byte(" "), metadataSlotBytes-len(p))...)
	f, err := c.store.admission()
	if err != nil {
		return unavailable, err
	}
	defer f.Close()
	if repeated {
		_, _, err := recognizePending(c.store.rootInfo, c.dir, c.id)
		actual, _, re := readStoreBytes(c.dir, "meta.json", metadataSlotBytes)
		if c.validate() != nil || err != nil || re != nil || !bytes.Equal(actual, p) {
			c.publication = TracePublicationUnavailable
			return unavailable, traceDeclinedAccounting("published trace snapshot could not be revalidated")
		}
		return TracePublicationResult{State: TraceAlreadyPublished}, nil
	}
	c.publication = TracePublicationUnavailable
	if err := c.validate(); err != nil {
		return unavailable, err
	}
	control, _, err := recognizePending(c.store.rootInfo, c.dir, c.id)
	if err != nil {
		return unavailable, err
	}
	if _, err = validPendingMetadata(p, c.id, control.Start); err != nil {
		return unavailable, err
	}
	if err := c.admit(0); err != nil {
		return unavailable, err
	}
	c.store.invalidateLedger()
	dirfd, err := openClaimDirFD(c)
	if err != nil {
		return unavailable, err
	}
	if err = c.writePendingSlot(".meta-slot", p, control.MetaSlot); err != nil {
		dirfd.Close()
		return unavailable, err
	}
	digest := sha256.Sum256(p)
	seal := append([]byte{1}, digest[:]...)
	if err = c.writePendingSlot(".publication-seal", seal, control.SealSlot); err != nil {
		dirfd.Close()
		return unavailable, err
	}
	if err := c.validate(); err != nil {
		dirfd.Close()
		return unavailable, err
	}
	if c.publicationObserve != nil {
		c.publicationObserve("rename", dirfd)
	}
	renameErr := renameNoReplaceAt(int(dirfd.Fd()), ".meta-slot", "meta.json")
	if c.publicationObserve != nil {
		c.publicationObserve("directory.close", dirfd)
	}
	closeErr := dirfd.Close()
	// Even uncertain syscall/close results cannot retry. Reconcile only the registered inode,
	// sealed digest, and exact bytes; other content is retained and never adopted.
	finalControl, _, recognitionErr := recognizePending(c.store.rootInfo, c.dir, c.id)
	actual, _, readErr := readStoreBytes(c.dir, "meta.json", metadataSlotBytes)
	exactSnapshot := c.validate() == nil && recognitionErr == nil && *finalControl == *c.pendingControl && readErr == nil && bytes.Equal(actual, p)
	if renameErr != nil || closeErr != nil {
		if !exactSnapshot {
			return unavailable, traceDeclinedAccounting("pending metadata publication could not be verified")
		}
	} else if !exactSnapshot {
		return unavailable, traceDeclinedAccounting("published metadata snapshot does not match registration")
	}
	c.publication = TracePublished
	return TracePublicationResult{State: TracePublished}, nil
}

var errTraceLive = errors.New("trace has a live claim")

// traceDecline is a declined admission whose category is one of the fixed causes below; the
// message carries the path-free reason for the host log, the category names it for callers.
type traceDecline struct {
	category string
	msg      string
}

func (e *traceDecline) Error() string { return e.msg }

func traceDeclinedCause(cause, why, next string) error {
	return &traceDecline{category: cause, msg: fmt.Sprintf("trace recording declined: %s unavailable (%s); keep the legacy timing log, or %s", cause, why, next)}
}

func traceDeclinedOwnership(why string) error {
	return traceDeclinedCause("ownership", why, "ensure the host trace store directories and files are owned by you with 0700/0600 permissions")
}

func traceDeclinedLocking(why string) error {
	return traceDeclinedCause("locking", why, "retry once concurrent yolo launches finish")
}

func traceDeclinedAccounting(why string) error {
	return traceDeclinedCause("accounting", why, "remove unrecognized or corrupt entries from the host trace store")
}

func traceDeclinedRoom(why string) error {
	return traceDeclinedCause("room", why, "close active jails and remove old traces from the host trace store")
}

// traceDeclinedAt declines naming the path it judged and why; the next step is to keep the
// legacy timing log or make that path a real directory the user owns.
func traceDeclinedAt(path, why string) error {
	return fmt.Errorf("trace recording declined: %s %s; keep the legacy timing log, or make that path a real directory you own", path, why)
}

func validStoreID(id string) bool {
	p, err := hex.DecodeString(id)
	return len(id) == 32 && strings.ToLower(id) == id && err == nil && len(p) == 16 && id != strings.Repeat("0", 32)
}

func inode(info fs.FileInfo) [2]uint64 {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return [2]uint64{}
	}
	return [2]uint64{uint64(s.Dev), uint64(s.Ino)}
}

func dev(info fs.FileInfo) (uint64, bool) {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(s.Dev), true
}

func ino(info fs.FileInfo) (uint64, bool) {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok || s.Ino == 0 {
		return 0, false
	}
	return uint64(s.Ino), true
}

func sameDev(a, b fs.FileInfo) bool {
	da, oka := dev(a)
	db, okb := dev(b)
	return oka && okb && da == db
}

func matchesInodeOnDev(persisted [2]uint64, current, devAnchor fs.FileInfo) bool {
	if persisted[1] == 0 {
		return false
	}
	curIno, ok := ino(current)
	if !ok || curIno != persisted[1] {
		return false
	}
	return sameDev(current, devAnchor)
}

func owned(info fs.FileInfo, directory bool) bool {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok || s.Uid != uint32(os.Geteuid()) || inode(info) == [2]uint64{} {
		return false
	}
	if directory {
		return info.IsDir() && info.Mode().Perm() == 0o700
	}
	return info.Mode().IsRegular() && info.Mode().Perm() == 0o600 && s.Nlink == 1
}

func openStoreRoot(path string) (*os.Root, fs.FileInfo, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, nil, traceDeclinedOwnership("trace store root path must be absolute and canonical")
	}
	// No symlink guessing for what yolo writes: the root itself is judged by name (Lstat), and
	// OpenRoot plus O_NOFOLLOW guard everything created beneath it. Ancestors above the root
	// belong to the user's own layout (macOS /var, Silverblue /home), so a link there is followed.
	for p := path; ; p = filepath.Dir(p) {
		stat := os.Stat
		if p == path {
			stat = os.Lstat
		}
		i, err := stat(p)
		if err != nil && !(p == path && errors.Is(err, fs.ErrNotExist)) {
			return nil, nil, traceDeclinedAt(p, "cannot be inspected: "+err.Error())
		}
		if err == nil && !i.IsDir() {
			why := "is not a directory"
			if i.Mode()&fs.ModeSymlink != 0 {
				why = "is a symbolic link, and yolo never follows a link at the trace store itself"
			}
			return nil, nil, traceDeclinedAt(p, why)
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, nil, traceDeclinedOwnership("trace store root directory could not be created")
	}
	i, err := os.Lstat(path)
	if err != nil || !owned(i, true) {
		return nil, nil, traceDeclinedOwnership("trace store root directory must be owned by you with 0700 permissions")
	}
	r, err := os.OpenRoot(path)
	if err != nil {
		return nil, nil, traceDeclinedOwnership("trace store root directory could not be opened")
	}
	opened, err := r.Stat(".")
	if err != nil || !os.SameFile(i, opened) {
		r.Close()
		return nil, nil, traceDeclinedOwnership("trace store root directory changed during open")
	}
	return r, i, nil
}

// OpenTraceStore accepts disjoint, canonical, owner-only host roots. The private root is an
// explicit seam for future source bookkeeping, outside public logs and service retirement.
// Only empty admission locks/directories may be created here; all content requires admission.
func OpenTraceStore(root, private string) (*TraceStore, error) {
	within := func(a, b string) bool { return a == b || strings.HasPrefix(a, b+string(os.PathSeparator)) }
	if within(root, private) || within(private, root) {
		return nil, traceDeclinedOwnership("public and private trace store roots must be disjoint")
	}
	r, ri, err := openStoreRoot(root)
	if err != nil {
		return nil, err
	}
	p, pi, err := openStoreRoot(private)
	if err != nil {
		r.Close()
		return nil, err
	}
	s := &TraceStore{root: r, private: p, rootInfo: ri, privateInfo: pi}
	f, err := paths.OpenRootCreate(r, ".admission", os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		s.Close()
		return nil, traceDeclinedOwnership("trace store admission lock file could not be created")
	}
	defer f.Close()
	s.admissionInfo, err = f.Stat()
	if err != nil || !owned(s.admissionInfo, false) || s.admissionInfo.Size() != 0 || !sameDev(s.admissionInfo, s.rootInfo) {
		s.Close()
		return nil, traceDeclinedOwnership("trace store admission lock file must be an empty 0600 file you own")
	}
	// Prove this backend rejects a conflicting, independently opened file description.
	if flockExclusive(int(f.Fd())) != nil {
		s.Close()
		return nil, traceDeclinedLocking("trace store admission lock could not be acquired")
	}
	probe, err := r.OpenFile(".admission", os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		s.Close()
		return nil, traceDeclinedLocking("trace store admission lock probe could not be opened")
	}
	probeErr := syscall.Flock(int(probe.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	probe.Close()
	syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	if !errors.Is(probeErr, syscall.EWOULDBLOCK) && !errors.Is(probeErr, syscall.EAGAIN) {
		s.Close()
		return nil, traceDeclinedCause("locking", "filesystem flock does not isolate conflicting descriptors", "move the host trace store to a filesystem that supports flock")
	}
	return s, nil
}

func (s *TraceStore) Close() error {
	rootErr := s.root.Close()
	privateErr := s.private.Close()
	if rootErr != nil || privateErr != nil {
		return traceDeclinedOwnership("trace store root handle could not be closed cleanly")
	}
	return nil
}

func (s *TraceStore) admission() (*os.File, error) {
	for _, pair := range []struct {
		r *os.Root
		i fs.FileInfo
	}{{s.root, s.rootInfo}, {s.private, s.privateInfo}} {
		i, err := os.Lstat(pair.r.Name())
		if err != nil || !owned(i, true) || !os.SameFile(i, pair.i) {
			return nil, traceDeclinedOwnership("trace store root ownership or directory identity changed")
		}
	}
	f, err := safeStoreFile(s.root, ".admission", os.O_RDWR)
	if err != nil {
		return nil, err
	}
	i, err := f.Stat()
	if err != nil || !os.SameFile(i, s.admissionInfo) || i.Size() != 0 {
		f.Close()
		return nil, traceDeclinedOwnership("trace store admission lock file identity or size changed")
	}
	if flockExclusive(int(f.Fd())) != nil {
		f.Close()
		return nil, traceDeclinedLocking("trace store admission lock is held by another process or unavailable")
	}
	return f, nil
}

func flockExclusive(fd int) error {
	deadline := time.Now().Add(admissionLockTimeout)
	backoff := 200 * time.Microsecond
	for {
		err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return nil
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			return err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return err
		}
		if backoff > remaining {
			backoff = remaining
		}
		time.Sleep(backoff)
		if backoff < 5*time.Millisecond {
			backoff *= 2
			if backoff > 5*time.Millisecond {
				backoff = 5 * time.Millisecond
			}
		}
	}
}

func safeStoreFile(r *os.Root, name string, flags int) (*os.File, error) {
	before, err := r.Lstat(name)
	if err != nil || !owned(before, false) {
		return nil, traceDeclinedOwnership("trace store file is missing, unowned, or has invalid permissions")
	}
	f, err := r.OpenFile(name, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, traceDeclinedOwnership("trace store file could not be opened without following links")
	}
	i, err := f.Stat()
	if err != nil || !owned(i, false) || !os.SameFile(before, i) {
		f.Close()
		return nil, traceDeclinedOwnership("trace store file ownership or identity changed")
	}
	return f, nil
}

// All physical content, including unknown files, controls and crash-left copies, is counted.
// A link, nonregular file, incompatible permissions or unbounded tree cannot be safely counted.
func storeTreeBytes(r *os.Root) (int64, error) {
	rootInfo, err := r.Stat(".")
	if err != nil {
		return 0, traceDeclinedOwnership("trace store directory could not be inspected")
	}
	total, _, err := storeSubtreeBytes(r, rootInfo, 0, true)
	return total, err
}

func storeSubtreeBytes(r *os.Root, devAnchor fs.FileInfo, entries int, countRoot bool) (int64, int, error) {
	var total int64
	err := fs.WalkDir(r.FS(), ".", func(name string, d fs.DirEntry, walkErr error) error {
		if name == "." && !countRoot {
			if walkErr != nil {
				return traceDeclinedAccounting("trace store tree could not be walked or exceeded entry limit")
			}
			i, err := r.Lstat(name)
			if err != nil || !owned(i, true) || !sameDev(i, devAnchor) {
				return traceDeclinedOwnership("trace store entry is unowned, a symlink, on a different device, or has invalid permissions")
			}
			return nil
		}
		entries++
		if walkErr != nil || entries > 100000 {
			return traceDeclinedAccounting("trace store tree could not be walked or exceeded entry limit")
		}
		i, err := r.Lstat(name)
		if err != nil || !owned(i, d.IsDir()) || !sameDev(i, devAnchor) {
			return traceDeclinedOwnership("trace store entry is unowned, a symlink, on a different device, or has invalid permissions")
		}
		if d.IsDir() {
			return nil
		}
		if i.Size() < 0 || i.Size() > MaxStoreContentBytes || total > MaxStoreContentBytes-i.Size() {
			return traceDeclinedRoom("trace store content exceeds the global byte cap")
		}
		total += i.Size()
		return nil
	})
	return total, entries, err
}

// storeRootTreeBytes walks a store root once, validating ownership, permissions, device identity,
// and byte/entry caps while returning total bytes, ordered top-level subdirectory names, per-subdir
// byte totals, and top-level non-directory names. When onSubdir is non-nil, it is invoked with
// each top-level subdirectory's already-open *os.Root before it is closed.
func storeRootTreeBytes(r *os.Root, onSubdir func(name string, sub *os.Root, bytes int64) error) (int64, []string, map[string]int64, map[string]bool, error) {
	rootInfo, err := r.Stat(".")
	if err != nil || !owned(rootInfo, true) {
		return 0, nil, nil, nil, traceDeclinedOwnership("trace store directory could not be inspected")
	}
	topEntries, err := fs.ReadDir(r.FS(), ".")
	if err != nil {
		return 0, nil, nil, nil, traceDeclinedAccounting("trace store directory could not be read")
	}
	var total int64
	entries := 1 // "."
	var subdirNames []string
	subdirBytes := make(map[string]int64, len(topEntries))
	nonDirs := map[string]bool{}
	for _, d := range topEntries {
		name := d.Name()
		entries++
		if entries > 100000 {
			return 0, nil, nil, nil, traceDeclinedAccounting("trace store tree could not be walked or exceeded entry limit")
		}
		i, err := r.Lstat(name)
		if err != nil || !owned(i, d.IsDir()) || !sameDev(i, rootInfo) {
			return 0, nil, nil, nil, traceDeclinedOwnership("trace store entry is unowned, a symlink, on a different device, or has invalid permissions")
		}
		if !d.IsDir() {
			nonDirs[name] = true
			if onSubdir != nil && name == ledgerFileName && i.Size() == ledgerBytes {
				continue
			}
			if i.Size() < 0 || i.Size() > MaxStoreContentBytes || total > MaxStoreContentBytes-i.Size() {
				return 0, nil, nil, nil, traceDeclinedRoom("trace store content exceeds the global byte cap")
			}
			total += i.Size()
			continue
		}
		sub, err := r.OpenRoot(name)
		if err != nil {
			return 0, nil, nil, nil, traceDeclinedOwnership("trace directory could not be opened")
		}
		subBytes, nextEntries, err := storeSubtreeBytes(sub, rootInfo, entries, false)
		if err != nil {
			sub.Close()
			return 0, nil, nil, nil, err
		}
		entries = nextEntries
		if total > MaxStoreContentBytes-subBytes {
			sub.Close()
			return 0, nil, nil, nil, traceDeclinedRoom("trace store content exceeds the global byte cap")
		}
		if onSubdir != nil {
			if err := onSubdir(name, sub, subBytes); err != nil {
				sub.Close()
				return 0, nil, nil, nil, err
			}
		}
		sub.Close()
		total += subBytes
		subdirNames = append(subdirNames, name)
		subdirBytes[name] = subBytes
	}
	return total, subdirNames, subdirBytes, nonDirs, nil
}

func storeJSON(r *os.Root, name string, target any, limit int64) error {
	f, err := safeStoreFile(r, name, os.O_RDONLY)
	if err != nil {
		return err
	}
	defer f.Close()
	p, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(p)) > limit || json.Unmarshal(p, target) != nil {
		return traceDeclinedAccounting("trace store JSON record is unreadable or invalid")
	}
	return nil
}

func (s *TraceStore) identity(di, li fs.FileInfo) storeIdentity {
	return storeIdentity{Root: inode(s.rootInfo), Private: inode(s.privateInfo), Admission: inode(s.admissionInfo), Directory: inode(di), Lock: inode(li)}
}

func (s *TraceStore) matchesIdentity(id storeIdentity, di, li fs.FileInfo) bool {
	return matchesInodeOnDev(id.Root, s.rootInfo, s.rootInfo) &&
		matchesInodeOnDev(id.Private, s.privateInfo, s.privateInfo) &&
		matchesInodeOnDev(id.Admission, s.admissionInfo, s.rootInfo) &&
		matchesInodeOnDev(id.Directory, di, s.rootInfo) &&
		matchesInodeOnDev(id.Lock, li, s.rootInfo)
}

func (s *TraceStore) isMigrationCandidate(id storeIdentity, di, li fs.FileInfo) bool {
	if !owned(di, true) || !sameDev(di, s.rootInfo) || !owned(li, false) || li.Size() != 0 || !sameDev(li, s.rootInfo) {
		return false
	}
	return id.Root != inode(s.rootInfo) || id.Private != inode(s.privateInfo)
}

func recognizeNonPendingMeta(rootInfo fs.FileInfo, r *os.Root, id string) (TraceMetadata, bool) {
	f, err := safeStoreFile(r, "meta.json", os.O_RDONLY)
	if err != nil {
		return TraceMetadata{}, false
	}
	mi, se := f.Stat()
	p, re := io.ReadAll(io.LimitReader(f, MaxTraceContentBytes+1))
	ce := f.Close()
	var m TraceMetadata
	if se != nil || !sameDev(mi, rootInfo) || re != nil || ce != nil || int64(len(p)) > MaxTraceContentBytes || json.Unmarshal(p, &m) != nil || m.Trace != id {
		return TraceMetadata{}, false
	}
	_, slotErr := r.Lstat(".meta-slot")
	_, sealErr := r.Lstat(".publication-seal")
	return m, errors.Is(slotErr, fs.ErrNotExist) && errors.Is(sealErr, fs.ErrNotExist)
}

// skippableUnrecognized is the only unrecognized shape that does not decline the store: no pending
// control or slot/seal leftovers and no readable meta.json, so no lifecycle or liveness evidence
// is lost by skipping it.
func skippableUnrecognized(r *os.Root) bool {
	for _, name := range []string{".pending", ".meta-slot", ".publication-seal"} {
		if _, err := r.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}
	if _, err := r.Lstat("meta.json"); errors.Is(err, fs.ErrNotExist) {
		return true
	}
	f, err := safeStoreFile(r, "meta.json", os.O_RDONLY)
	if err != nil {
		return false
	}
	p, re := io.ReadAll(io.LimitReader(f, MaxTraceContentBytes+1))
	f.Close()
	var m TraceMetadata
	return re != nil || int64(len(p)) > MaxTraceContentBytes || json.Unmarshal(p, &m) != nil
}

func (s *TraceStore) inventory() (storeInventory, error) {
	if s.inventoryObserve != nil {
		s.inventoryObserve()
	}
	var inv storeInventory
	var entries []storeEntry
	var declineErr error
	public, _, _, _, err := storeRootTreeBytes(s.root, func(id string, r *os.Root, subBytes int64) error {
		e := storeEntry{id: id, bytes: subBytes}
		if validStoreID(e.id) {
			di, de := r.Stat(".")
			li, le := r.Lstat("lock")
			strictID, ie := readStrictIdentity(s.rootInfo, r)
			failReason := "unrecognized trace identity or metadata"
			if ie == nil {
				e.identity = strictID
			} else {
				failReason = "invalid or missing .identity"
			}
			if de == nil && le == nil && ie == nil && owned(li, false) && li.Size() == 0 {
				if s.matchesIdentity(e.identity, di, li) {
					if _, pe := r.Lstat(".pending"); pe == nil {
						registration, meta, pe := recognizePending(s.rootInfo, r, e.id)
						if pe == nil {
							e.pending, e.meta, e.known = registration, meta, true
						} else {
							failReason = "pending trace verification failed"
						}
					} else if errors.Is(pe, fs.ErrNotExist) {
						if meta, ok := recognizeNonPendingMeta(s.rootInfo, r, e.id); ok {
							e.meta, e.known = meta, true
						} else {
							failReason = "meta.json is invalid or has leftover pending markers"
						}
					}
				} else if s.isMigrationCandidate(e.identity, di, li) {
					// Cross-filesystem migration or store-root relocation (TR-D24): re-verify
					// every non-inode invariant and classify as read-only migrated-inactive.
					if _, pe := r.Lstat(".pending"); pe == nil {
						registration, meta, pe := recognizePendingMigrated(s.rootInfo, r, e.id)
						if pe == nil {
							e.pending, e.meta, e.known, e.migrated = registration, meta, true, true
						} else {
							failReason = "migrated pending trace seal or metadata verification failed"
						}
					} else if errors.Is(pe, fs.ErrNotExist) {
						if meta, ok := recognizeNonPendingMeta(s.rootInfo, r, e.id); ok {
							e.meta, e.known, e.migrated = meta, true, true
						} else {
							failReason = "migrated meta.json is invalid or has leftover pending markers"
						}
					}
				} else {
					failReason = "inode mismatch on unrelocated store root"
				}
			}
			if !e.known {
				entryPath := filepath.Join(s.root.Name(), e.id)
				if skippableUnrecognized(r) {
					inv.unrecognized = append(inv.unrecognized, UnrecognizedTrace{ID: e.id, Path: entryPath, Reason: failReason})
				} else if declineErr == nil {
					declineErr = traceDeclinedCause(
						"accounting",
						fmt.Sprintf("trace entry %s failed verification at %s (%s)", e.id, entryPath, failReason),
						fmt.Sprintf("remove that entry from the host trace store (e.g. rm -rf %s)", entryPath),
					)
				}
			}
		}
		if e.known || !validStoreID(e.id) {
			entries = append(entries, e)
		}
		return nil
	})
	if err != nil {
		return inv, err
	}
	private, privateDirs, privateByID, privateNonDirs, err := storeRootTreeBytes(s.private, nil)
	if err != nil {
		return inv, err
	}
	if public > MaxStoreContentBytes-private {
		return inv, traceDeclinedRoom("trace store public and private content exceed the global byte cap")
	}
	inv.bytes = public + private
	for _, id := range privateDirs {
		if validStoreID(id) && privateByID[id] > MaxTraceContentBytes {
			return inv, traceDeclinedRoom("private trace directory exceeds the per-trace byte cap")
		}
	}
	if declineErr != nil {
		return inv, declineErr
	}
	for _, e := range entries {
		if privateNonDirs[e.id] {
			return inv, traceDeclinedOwnership("private trace directory is unowned, on a different device, or has invalid permissions")
		}
		if n, ok := privateByID[e.id]; ok {
			e.bytes += n
		}
		if e.bytes > MaxTraceContentBytes {
			return inv, traceDeclinedRoom("trace exceeds the per-trace byte cap")
		}
		inv.entries = append(inv.entries, e)
	}
	if len(inv.entries) > maxRetainedTraces {
		return inv, traceDeclinedRoom("trace store exceeds the retained trace count cap")
	}
	return inv, nil
}

// Unrecognized lists the entries that failed structural recognition, by exact ID, path and reason.
func (s *TraceStore) Unrecognized() ([]UnrecognizedTrace, error) {
	f, err := s.admission()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	i, err := s.inventory()
	return i.unrecognized, err
}

func (s *TraceStore) Usage() (TraceUsage, error) {
	f, err := s.admission()
	if err != nil {
		return TraceUsage{}, err
	}
	defer f.Close()
	i, err := s.inventory()
	return TraceUsage{Traces: len(i.entries), Bytes: i.bytes}, err
}

func (c *TraceClaim) validate() error {
	if c.closed {
		return traceDeclinedAccounting("trace claim is already closed")
	}
	di, err := c.store.root.Lstat(c.id)
	if err != nil || !owned(di, true) || !os.SameFile(di, c.dirInfo) || !sameDev(di, c.store.rootInfo) {
		return traceDeclinedOwnership("trace directory ownership or identity changed")
	}
	li, err := c.dir.Lstat("lock")
	if err != nil || !owned(li, false) || li.Size() != 0 || !os.SameFile(li, c.lockInfo) || !sameDev(li, c.store.rootInfo) {
		return traceDeclinedOwnership("trace lock file ownership or identity changed")
	}
	var id storeIdentity
	if storeJSON(c.dir, ".identity", &id, identityLimit) != nil || !c.store.matchesIdentity(id, di, li) {
		return traceDeclinedAccounting("trace identity record does not match the store")
	}
	if c.pendingControl != nil {
		control, err := pendingControl(c.store.rootInfo, c.dir, c.id)
		if err != nil {
			return err
		}
		if *control != *c.pendingControl {
			return traceDeclinedAccounting("pending trace registration changed")
		}
	}
	return nil
}

// Join never creates a directory or lock. Each child/writer opens and claims its own description.
func (s *TraceStore) Join(id string) (*TraceClaim, error) {
	f, err := s.admission()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := s.inventory(); err != nil {
		return nil, err
	}
	return s.join(id)
}

func (s *TraceStore) join(id string) (*TraceClaim, error) {
	if !validStoreID(id) {
		return nil, traceDeclinedAccounting("trace ID is invalid")
	}
	di, err := s.root.Lstat(id)
	if err != nil || !owned(di, true) {
		return nil, traceDeclinedOwnership("trace directory is missing, unowned, or has invalid permissions")
	}
	r, err := s.root.OpenRoot(id)
	if err != nil {
		return nil, traceDeclinedOwnership("trace directory could not be opened")
	}
	f, err := safeStoreFile(r, "lock", os.O_RDWR)
	if err != nil {
		r.Close()
		return nil, err
	}
	li, err := f.Stat()
	if err != nil {
		f.Close()
		r.Close()
		return nil, traceDeclinedOwnership("trace lock file could not be inspected")
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil {
		f.Close()
		r.Close()
		return nil, traceDeclinedLocking("trace claim shared lock is held exclusively or unavailable")
	}
	c := &TraceClaim{store: s, id: id, dir: r, dirInfo: di, lock: f, lockInfo: li}
	if _, pe := r.Lstat(".pending"); pe == nil {
		c.pendingControl, err = pendingControl(s.rootInfo, r, id)
		if err != nil {
			c.Close()
			return nil, err
		}
	} else if !errors.Is(pe, fs.ErrNotExist) {
		c.Close()
		return nil, traceDeclinedAccounting("pending trace registration could not be inspected")
	}
	if err := c.validate(); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func storeCreate(r *os.Root, name string, p []byte) error {
	f, err := r.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return traceDeclinedOwnership("trace store file could not be created")
	}
	n, err := f.Write(p)
	ce := f.Close()
	if err != nil || n != len(p) || ce != nil {
		return traceDeclinedAccounting("trace store file write was incomplete")
	}
	return nil
}

// Mint admits before allocating metadata, identity or diagnostic content. At capacity, only
// positively identified inactive traces are pruned, oldest start then lexicographically least ID.
func (s *TraceStore) Mint(meta TraceMetadata) (*TraceClaim, error) {
	return s.mint(meta, false)
}

// MintPending protects the original start and physically reserves publication capacity.
func (s *TraceStore) MintPending(id string, originalStart int64) (*TraceClaim, error) {
	if originalStart <= 0 {
		return nil, traceDeclinedAccounting("pending trace start time is invalid")
	}
	return s.mint(TraceMetadata{Trace: id, Start: originalStart}, true)
}

func (s *TraceStore) mint(meta TraceMetadata, pending bool) (*TraceClaim, error) {
	if !validStoreID(meta.Trace) {
		return nil, traceDeclinedAccounting("trace ID is invalid")
	}
	for _, value := range []string{meta.Kind, meta.Jail, meta.Workspace, meta.Version, meta.Commit} {
		if len(value) > 64 || strings.IndexFunc(value, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-+", r))
		}) >= 0 {
			return nil, traceDeclinedAccounting("trace metadata field contains invalid characters or exceeds length limit")
		}
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return nil, traceDeclinedAccounting("trace metadata could not be encoded")
	}
	if int64(len(data)+identityLimit+diagnosticBytes) > MaxTraceContentBytes {
		return nil, traceDeclinedRoom("trace metadata exceeds the per-trace byte cap")
	}
	f, err := s.admission()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	inv, err := s.inventory()
	if err != nil {
		return nil, err
	}
	if _, err := s.root.Lstat(meta.Trace); !errors.Is(err, fs.ErrNotExist) {
		return nil, traceDeclinedAccounting("trace ID already exists in the host trace store")
	}
	// An orphan private entry must never be adopted by a new trace with the same ID.
	if _, err := s.private.Lstat(meta.Trace); !errors.Is(err, fs.ErrNotExist) {
		return nil, traceDeclinedAccounting("orphan private trace entry already exists for this trace ID")
	}
	need := int64(len(data) + identityLimit + diagnosticBytes)
	if pending {
		need = identityLimit + diagnosticBytes + identityLimit + metadataSlotBytes + publicationSealBytes
	}
	sort.Slice(inv.entries, func(i, j int) bool {
		a, b := inv.entries[i], inv.entries[j]
		return a.meta.Start < b.meta.Start || (a.meta.Start == b.meta.Start && a.id < b.id)
	})
	for _, e := range inv.entries {
		if len(inv.entries) < maxRetainedTraces && inv.bytes <= MaxStoreContentBytes-need {
			break
		}
		if !e.known {
			continue
		}
		if err := s.prune(e); err != nil {
			if errors.Is(err, errTraceLive) {
				continue
			}
			return nil, err
		}
		inv, err = s.inventory()
		if err != nil {
			return nil, err
		}
	}
	if len(inv.entries) >= maxRetainedTraces || inv.bytes > MaxStoreContentBytes-need {
		return nil, traceDeclinedRoom("trace store is full of active traces and has no room to admit a new trace")
	}
	s.invalidateLedger()
	if s.root.Mkdir(meta.Trace, 0o700) != nil {
		return nil, traceDeclinedOwnership("trace directory could not be created")
	}
	r, err := s.root.OpenRoot(meta.Trace)
	if err != nil {
		return nil, traceDeclinedOwnership("trace directory could not be opened")
	}
	defer r.Close()
	if err := storeCreate(r, "lock", nil); err != nil {
		return nil, err
	}
	lock, err := safeStoreFile(r, "lock", os.O_RDWR)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil {
		return nil, traceDeclinedLocking("trace claim shared lock could not be acquired")
	}
	di, err := r.Stat(".")
	if err != nil {
		return nil, traceDeclinedOwnership("trace directory could not be inspected")
	}
	li, err := lock.Stat()
	if err != nil {
		return nil, traceDeclinedOwnership("trace lock file could not be inspected")
	}
	identity, err := json.Marshal(s.identity(di, li))
	if err != nil || len(identity) > identityLimit {
		return nil, traceDeclinedAccounting("trace identity record could not be encoded")
	}
	if err := storeCreate(r, ".identity", identity); err != nil {
		return nil, err
	}
	if err := storeCreate(r, ".diagnostic", []byte(strings.Repeat(" ", diagnosticBytes))); err != nil {
		return nil, err
	}
	if pending {
		if err := storeCreate(r, ".meta-slot", bytes.Repeat([]byte(" "), metadataSlotBytes)); err != nil {
			return nil, err
		}
		if err := storeCreate(r, ".publication-seal", make([]byte, publicationSealBytes)); err != nil {
			return nil, err
		}
		mi, me := r.Lstat(".meta-slot")
		si, se := r.Lstat(".publication-seal")
		if me != nil || se != nil {
			return nil, traceDeclinedAccounting("pending trace slots could not be inspected")
		}
		registration := pendingRegistration{Version: 1, Trace: meta.Trace, Start: meta.Start, LauncherLane: true, MetaSlotBytes: metadataSlotBytes, MetaSlot: inode(mi), SealSlot: inode(si)}
		control, err := json.Marshal(registration)
		if err != nil || len(control) > identityLimit {
			return nil, traceDeclinedAccounting("pending trace registration could not be encoded")
		}
		if err := storeCreate(r, ".pending", control); err != nil {
			return nil, err
		}
	} else if err := storeCreate(r, "meta.json", data); err != nil {
		return nil, err
	}
	// Initial claim remains held until the returned independent claim is acquired.
	claim, err := s.join(meta.Trace)
	if err == nil {
		claim.publisher = pending
	}
	return claim, err
}

func (s *TraceStore) prune(e storeEntry) error {
	r, err := s.root.OpenRoot(e.id)
	if err != nil {
		return traceDeclinedOwnership("trace directory could not be opened for pruning")
	}
	defer r.Close()
	f, err := safeStoreFile(r, "lock", os.O_RDWR)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return errTraceLive
		}
		return traceDeclinedLocking("trace prune exclusive lock could not be acquired")
	}
	di, de := s.root.Lstat(e.id)
	li, le := f.Stat()
	identity, ie := readStrictIdentity(s.rootInfo, r)
	if de != nil || le != nil || ie != nil || identity != e.identity {
		return traceDeclinedAccounting("trace identity changed before pruning")
	}
	if e.migrated {
		if !s.isMigrationCandidate(identity, di, li) {
			return traceDeclinedAccounting("migrated trace identity changed before pruning")
		}
		if e.pending != nil {
			registration, _, err := recognizePendingMigrated(s.rootInfo, r, e.id)
			if err != nil {
				return err
			}
			if *registration != *e.pending {
				return traceDeclinedAccounting("migrated pending trace registration changed before pruning")
			}
		} else if _, ok := recognizeNonPendingMeta(s.rootInfo, r, e.id); !ok {
			return traceDeclinedAccounting("migrated trace metadata changed before pruning")
		}
	} else {
		if !s.matchesIdentity(identity, di, li) {
			return traceDeclinedAccounting("trace identity changed before pruning")
		}
		if e.pending != nil {
			registration, _, err := recognizePending(s.rootInfo, r, e.id)
			if err != nil {
				return err
			}
			if *registration != *e.pending {
				return traceDeclinedAccounting("pending trace registration changed before pruning")
			}
		}
	}
	// Tree contents have already been conservatively verified under admission. Neither private
	// source locators nor workspace source cleanup is implemented or authorized by this removal.
	s.invalidateLedger()
	if err := s.private.RemoveAll(e.id); err != nil {
		return traceDeclinedOwnership("private trace directory could not be removed")
	}
	if err := s.root.RemoveAll(e.id); err != nil {
		return traceDeclinedOwnership("trace directory could not be removed")
	}
	return nil
}

func (c *TraceClaim) ID() string { return c.id }

func (c *TraceClaim) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	lockErr := c.lock.Close()
	dirErr := c.dir.Close()
	if lockErr != nil {
		return traceDeclinedLocking("trace claim lock handle could not be closed cleanly")
	}
	if dirErr != nil {
		return traceDeclinedOwnership("trace claim directory handle could not be closed cleanly")
	}
	return nil
}

const (
	ledgerFileName         = ".ledger"
	ledgerBytes            = 128
	ledgerRevalidateMargin = int64(64 * 1024)
)

type storeLedger struct {
	Version        uint8 `json:"v"`
	StoreBytes     int64 `json:"b"`
	RootMtimeNs    int64 `json:"rm"`
	PrivateMtimeNs int64 `json:"pm"`
}

func encodeLedger(l storeLedger) ([]byte, bool) {
	p, err := json.Marshal(l)
	if err != nil || len(p) > ledgerBytes {
		return nil, false
	}
	if len(p) < ledgerBytes {
		p = append(p, bytes.Repeat([]byte(" "), ledgerBytes-len(p))...)
	}
	return p, true
}

func (s *TraceStore) readLedger() (storeLedger, bool) {
	f, err := safeStoreFile(s.root, ledgerFileName, os.O_RDONLY)
	if err != nil {
		return storeLedger{}, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() != ledgerBytes {
		return storeLedger{}, false
	}
	p, err := io.ReadAll(io.LimitReader(f, ledgerBytes+1))
	if err != nil || len(p) != ledgerBytes {
		return storeLedger{}, false
	}
	var l storeLedger
	if json.Unmarshal(p, &l) != nil || l.Version != 1 || l.StoreBytes < 0 {
		return storeLedger{}, false
	}
	ri, err := s.root.Stat(".")
	if err != nil {
		return storeLedger{}, false
	}
	pi, err := s.private.Stat(".")
	if err != nil {
		return storeLedger{}, false
	}
	if l.RootMtimeNs != ri.ModTime().UnixNano() || l.PrivateMtimeNs != pi.ModTime().UnixNano() {
		return storeLedger{}, false
	}
	return l, true
}

func (s *TraceStore) writeLedger(storeBytes int64) {
	if storeBytes < 0 {
		return
	}
	ri, err := s.root.Stat(".")
	if err != nil {
		return
	}
	pi, err := s.private.Stat(".")
	if err != nil {
		return
	}
	p, ok := encodeLedger(storeLedger{
		Version:        1,
		StoreBytes:     storeBytes,
		RootMtimeNs:    ri.ModTime().UnixNano(),
		PrivateMtimeNs: pi.ModTime().UnixNano(),
	})
	if !ok {
		return
	}
	f, err := safeStoreFile(s.root, ledgerFileName, os.O_RDWR)
	if err == nil {
		defer f.Close()
		info, se := f.Stat()
		if se != nil || info.Size() != ledgerBytes {
			return
		}
		_, _ = f.WriteAt(p, 0)
		return
	}
	if _, le := s.root.Lstat(ledgerFileName); !errors.Is(le, fs.ErrNotExist) {
		return
	}
	if storeCreate(s.root, ledgerFileName, p) != nil {
		return
	}
	// Creating .ledger updates s.root's mtime; refresh RootMtimeNs in-place without changing size.
	ri, err = s.root.Stat(".")
	if err != nil {
		return
	}
	p, ok = encodeLedger(storeLedger{
		Version:        1,
		StoreBytes:     storeBytes,
		RootMtimeNs:    ri.ModTime().UnixNano(),
		PrivateMtimeNs: pi.ModTime().UnixNano(),
	})
	if !ok {
		return
	}
	if created, ce := safeStoreFile(s.root, ledgerFileName, os.O_RDWR); ce == nil {
		_, _ = created.WriteAt(p, 0)
		created.Close()
	}
}

func (s *TraceStore) invalidateLedger() {
	f, err := safeStoreFile(s.root, ledgerFileName, os.O_RDWR)
	if err != nil {
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() != ledgerBytes {
		return
	}
	p, ok := encodeLedger(storeLedger{Version: 1, StoreBytes: -1})
	if !ok {
		return
	}
	_, _ = f.WriteAt(p, 0)
}

func (s *TraceStore) recordWriteBytes(written int64) {
	if written <= 0 {
		return
	}
	l, ok := s.readLedger()
	if !ok {
		return
	}
	if l.StoreBytes > MaxStoreContentBytes-written {
		s.invalidateLedger()
		return
	}
	s.writeLedger(l.StoreBytes + written)
}

func (c *TraceClaim) traceBytes() (int64, error) {
	pubBytes, _, err := storeSubtreeBytes(c.dir, c.store.rootInfo, 0, false)
	if err != nil {
		return 0, err
	}
	pi, err := c.store.private.Lstat(c.id)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return pubBytes, nil
		}
		return 0, traceDeclinedOwnership("private trace directory could not be inspected")
	}
	if !owned(pi, true) || !sameDev(pi, c.store.privateInfo) {
		return 0, traceDeclinedOwnership("private trace directory is unowned, on a different device, or has invalid permissions")
	}
	privSub, err := c.store.private.OpenRoot(c.id)
	if err != nil {
		return 0, traceDeclinedOwnership("private trace directory could not be opened")
	}
	defer privSub.Close()
	privBytes, _, err := storeSubtreeBytes(privSub, c.store.privateInfo, 0, false)
	if err != nil {
		return 0, err
	}
	if pubBytes > MaxTraceContentBytes-privBytes {
		return 0, traceDeclinedRoom("trace has reached the per-trace byte cap")
	}
	return pubBytes + privBytes, nil
}

func (c *TraceClaim) admit(n int64) error {
	if n < 0 {
		return traceDeclinedAccounting("requested trace write size is negative")
	}
	if err := c.validate(); err != nil {
		return err
	}
	if l, ok := c.store.readLedger(); ok && n <= MaxStoreContentBytes-ledgerRevalidateMargin && l.StoreBytes <= MaxStoreContentBytes-n-ledgerRevalidateMargin {
		tb, err := c.traceBytes()
		if err != nil {
			return err
		}
		if tb > MaxTraceContentBytes-n {
			return traceDeclinedRoom("trace has reached the per-trace byte cap")
		}
		return nil
	}
	inv, err := c.store.inventory()
	if err != nil {
		return err
	}
	if inv.bytes > MaxStoreContentBytes-n {
		return traceDeclinedRoom("trace store has reached the global byte cap")
	}
	for _, e := range inv.entries {
		if e.id == c.id {
			if !e.known {
				return traceDeclinedAccounting("trace entry is unrecognized in store inventory")
			}
			if e.bytes > MaxTraceContentBytes-n {
				return traceDeclinedRoom("trace has reached the per-trace byte cap")
			}
			c.store.writeLedger(inv.bytes)
			return nil
		}
	}
	return traceDeclinedAccounting("trace entry is missing from store inventory")
}

func (c *TraceClaim) Usage() (TraceUsage, error) {
	if !c.mu.TryLock() {
		return TraceUsage{}, traceDeclinedLocking("trace claim lock is already held")
	}
	defer c.mu.Unlock()
	f, err := c.store.admission()
	if err != nil {
		return TraceUsage{}, err
	}
	defer f.Close()
	if err := c.validate(); err != nil {
		return TraceUsage{}, err
	}
	inv, err := c.store.inventory()
	if err != nil {
		return TraceUsage{}, err
	}
	for _, e := range inv.entries {
		if e.id == c.id {
			return TraceUsage{Traces: 1, Bytes: e.bytes}, nil
		}
	}
	return TraceUsage{}, traceDeclinedAccounting("trace entry is missing from store inventory")
}

func validStoreName(name string) bool {
	return name != "" && len(name) <= 128 && name != "meta.json" && name != "lock" && !strings.HasPrefix(name, ".") && filepath.Base(name) == name && !strings.ContainsAny(name, "/\\\x00")
}

func (c *TraceClaim) CreateWriter(name string) (*TraceWriter, error) {
	return c.createWriter(name, false)
}

// CreateLauncherWriter is reserved to the original pending publisher, never a joined claim.
func (c *TraceClaim) CreateLauncherWriter() (*TraceWriter, error) {
	return c.createWriter(TraceFileName("launcher", os.Getpid()), true)
}

func (c *TraceClaim) createWriter(name string, launcher bool) (*TraceWriter, error) {
	if !c.mu.TryLock() {
		return nil, traceDeclinedLocking("trace claim lock is already held")
	}
	defer c.mu.Unlock()
	if !validStoreName(name) {
		return nil, traceDeclinedAccounting("trace writer file name is invalid")
	}
	f, err := c.store.admission()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err := c.admit(0); err != nil {
		return nil, err
	}
	_, pe := c.dir.Lstat(".pending")
	if launcher {
		if !c.publisher || c.launcherCreated || pe != nil {
			return nil, traceDeclinedAccounting("launcher writer is only available once on the original pending publisher")
		}
		entries, err := fs.ReadDir(c.dir.FS(), ".")
		if err != nil {
			return nil, traceDeclinedAccounting("trace directory could not be read")
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), "launcher-") && strings.HasSuffix(entry.Name(), ".jsonl") {
				return nil, traceDeclinedAccounting("launcher trace writer already exists")
			}
		}
	} else if pe == nil && strings.HasPrefix(name, "launcher-") && strings.HasSuffix(name, ".jsonl") {
		return nil, traceDeclinedAccounting("launcher writer name is reserved while trace publication is pending")
	}
	if launcher {
		c.launcherCreated = true
	}
	claim, err := c.store.join(c.id)
	if err != nil {
		return nil, err
	}
	file, err := claim.dir.OpenFile(name, os.O_WRONLY|os.O_APPEND|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		claim.Close()
		return nil, traceDeclinedOwnership("trace writer file could not be created")
	}
	info, err := file.Stat()
	if err != nil || !owned(info, false) {
		file.Close()
		removeCreatedLane(claim, name, info)
		claim.Close()
		return nil, traceDeclinedOwnership("trace writer file is unowned or has invalid permissions")
	}
	if syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		file.Close()
		removeCreatedLane(claim, name, info)
		claim.Close()
		return nil, traceDeclinedLocking("trace writer exclusive lock could not be acquired")
	}
	return &TraceWriter{claim: claim, file: file, name: name, info: info, launcher: launcher}, nil
}

func (w *TraceWriter) Write(p []byte) (int, error) {
	if !w.mu.TryLock() {
		return 0, traceDeclinedLocking("trace writer lock is already held")
	}
	defer w.mu.Unlock()
	if w.disabled {
		return 0, traceDeclinedAccounting("trace writer lane is closed or disabled")
	}
	f, err := w.claim.store.admission()
	if err != nil {
		w.disabled = true
		return 0, err
	}
	defer f.Close()
	i, err := w.claim.dir.Lstat(w.name)
	if err != nil || !owned(i, false) || !os.SameFile(i, w.info) {
		w.disabled = true
		return 0, traceDeclinedOwnership("trace writer file ownership or identity changed")
	}
	if err := w.claim.admit(int64(len(p))); err != nil {
		w.disabled = true
		return 0, err
	}
	n, err := w.file.Write(p)
	if n > 0 {
		w.claim.store.recordWriteBytes(int64(n))
	}
	if err != nil || n != len(p) {
		w.disabled = true
		return n, traceDeclinedAccounting("trace writer append failed or was incomplete")
	}
	return n, nil
}

// discard ends a writer whose header admission failed, unlinking the lane file it created so an
// aborted open leaves no zero-byte lane behind. Nothing was admitted to that file, so nothing is
// uncounted by removing it.
func (w *TraceWriter) discard() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.disabled = true
	_ = w.file.Close()
	removeCreatedLane(w.claim, w.name, w.info)
	_ = w.claim.Close()
}

// removeCreatedLane unlinks the lane file an open just created with O_EXCL, but only while the name
// still names that same file. A nil info means the file's identity is unknown, so it is kept.
func removeCreatedLane(claim *TraceClaim, name string, info fs.FileInfo) {
	if info == nil {
		return
	}
	if now, err := claim.dir.Lstat(name); err == nil && os.SameFile(now, info) {
		_ = claim.dir.Remove(name)
	}
}

func (w *TraceWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.disabled = true
	fileErr := w.file.Close()
	claimErr := w.claim.Close()
	if fileErr != nil {
		return traceDeclinedAccounting("trace writer file handle could not be closed cleanly")
	}
	if claimErr != nil {
		return claimErr
	}
	return nil
}

// Replace and ReplacePrivate admit the full new temporary copy, without discounting the old
// snapshot. Failed publication retains old data; unknown temporary cleanup retains charged bytes.
func (c *TraceClaim) Replace(name string, p []byte) error {
	return c.replace(name, p, false)
}

func (c *TraceClaim) ReplacePrivate(name string, p []byte) error {
	return c.replace(name, p, true)
}

// Read returns the contents of name from this trace's public directory, checking claim validity
// and file ownership without following links.
func (c *TraceClaim) Read(name string) ([]byte, error) {
	return c.read(name, false)
}

// ReadPrivate returns the contents of name from this trace's host-private directory, checking
// claim validity and file ownership without following links.
func (c *TraceClaim) ReadPrivate(name string) ([]byte, error) {
	return c.read(name, true)
}

func (c *TraceClaim) read(name string, private bool) ([]byte, error) {
	if !c.mu.TryLock() {
		return nil, traceDeclinedLocking("trace claim lock is already held")
	}
	defer c.mu.Unlock()
	if !validStoreName(name) {
		return nil, traceDeclinedAccounting("trace file name is invalid")
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	r := c.dir
	if private {
		var err error
		r, err = c.store.private.OpenRoot(c.id)
		if err != nil {
			return nil, err
		}
		defer r.Close()
	}
	if _, err := r.Lstat(name); err != nil {
		return nil, err
	}
	f, err := safeStoreFile(r, name, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	info, se := f.Stat()
	p, re := io.ReadAll(io.LimitReader(f, MaxTraceContentBytes+1))
	ce := f.Close()
	if se != nil || re != nil || ce != nil || info.Size() != int64(len(p)) {
		return nil, traceDeclinedAccounting("trace file could not be read cleanly")
	}
	if int64(len(p)) > MaxTraceContentBytes {
		return nil, traceDeclinedRoom("trace file exceeds the per-trace byte cap")
	}
	if !owned(info, false) {
		return nil, traceDeclinedOwnership("trace file is unowned or has invalid permissions")
	}
	return p, nil
}

// RemovePrivate removes name from this trace's host-private directory when it exists and is an
// owned regular file, under admission and claim validation.
func (c *TraceClaim) RemovePrivate(name string) error {
	if !c.mu.TryLock() {
		return traceDeclinedLocking("trace claim lock is already held")
	}
	defer c.mu.Unlock()
	if !validStoreName(name) {
		return traceDeclinedAccounting("trace file name is invalid")
	}
	if err := c.validate(); err != nil {
		return err
	}
	f, err := c.store.admission()
	if err != nil {
		return err
	}
	defer f.Close()
	r, err := c.store.private.OpenRoot(c.id)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	defer r.Close()
	info, err := r.Lstat(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if !owned(info, false) {
		return traceDeclinedOwnership("private trace file is unowned or has invalid permissions")
	}
	c.store.invalidateLedger()
	return r.Remove(name)
}

// ListPrivate returns sorted regular file names in this trace's host-private directory
// matching prefix. Missing private directory returns nil, nil.
func (c *TraceClaim) ListPrivate(prefix string) ([]string, error) {
	if !c.mu.TryLock() {
		return nil, traceDeclinedLocking("trace claim lock is already held")
	}
	defer c.mu.Unlock()
	if err := c.validate(); err != nil {
		return nil, err
	}
	r, err := c.store.private.OpenRoot(c.id)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer r.Close()
	entries, err := fs.ReadDir(r.FS(), ".")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, prefix) && e.Type().IsRegular() {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (c *TraceClaim) replace(name string, p []byte, private bool) error {
	if !c.mu.TryLock() {
		return traceDeclinedLocking("trace claim lock is already held")
	}
	defer c.mu.Unlock()
	if !validStoreName(name) {
		return traceDeclinedAccounting("trace file name is invalid")
	}
	if !private && c.pendingControl != nil && strings.HasPrefix(name, "launcher-") && strings.HasSuffix(name, ".jsonl") {
		return traceDeclinedAccounting("launcher writer name is reserved while trace publication is pending")
	}
	f, err := c.store.admission()
	if err != nil {
		return err
	}
	defer f.Close()
	if err := c.admit(int64(len(p))); err != nil {
		return err
	}
	c.store.invalidateLedger()
	r := c.dir
	if private {
		if err := c.store.private.Mkdir(c.id, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return traceDeclinedOwnership("private trace directory could not be created")
		}
		r, err = c.store.private.OpenRoot(c.id)
		if err != nil {
			return traceDeclinedOwnership("private trace directory could not be opened")
		}
		defer r.Close()
	}
	old, err := r.Lstat(name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) || err == nil && !owned(old, false) {
		return traceDeclinedOwnership("existing trace file is unowned or could not be inspected")
	}
	if old != nil {
		// An active lane must not become unlinked content hidden from physical accounting.
		previous, err := safeStoreFile(r, name, os.O_RDWR)
		if err != nil {
			return err
		}
		defer previous.Close() // Close the old copy before releasing machine admission.
		if syscall.Flock(int(previous.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			return traceDeclinedLocking("existing trace file is locked by an active writer")
		}
	}
	temp := ".replace-" + newTraceID().String()
	if err := storeCreate(r, temp, p); err != nil {
		return err // Any partial temp remains counted; do not reclaim unknown publication credit.
	}
	now, err := r.Lstat(name)
	if old == nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return traceDeclinedAccounting("trace file appeared concurrently during replacement")
		}
	} else if err != nil || !owned(now, false) || !os.SameFile(old, now) {
		return traceDeclinedOwnership("trace file ownership or identity changed during replacement")
	}
	if err := c.validate(); err != nil {
		return err
	}
	if r.Rename(temp, name) != nil {
		return traceDeclinedAccounting("trace file replacement rename failed")
	}
	return nil
}

// Diagnostic has a single, bounded, physically preallocated slot. It may write only a sanitized
// category once; no raw payload, paths or private locator enter the diagnostic. The allocation
// was charged at mint before creating it, and its length never grows, even after a short write.
func (c *TraceClaim) Diagnostic(category string) error {
	if !c.mu.TryLock() {
		return traceDeclinedLocking("trace claim lock is already held")
	}
	defer c.mu.Unlock()
	if c.diagnostic || len(category) > 64 || category == "" || SegmentName(category) != category {
		return traceDeclinedAccounting("diagnostic slot is already used or category is invalid")
	}
	f, err := c.store.admission()
	if err != nil {
		return err
	}
	defer f.Close()
	if err := c.admit(0); err != nil {
		return err
	}
	d, err := safeStoreFile(c.dir, ".diagnostic", os.O_RDWR)
	if err != nil {
		return err
	}
	defer d.Close()
	info, err := d.Stat()
	if err != nil || info.Size() != diagnosticBytes {
		return traceDeclinedAccounting("diagnostic slot size is invalid")
	}
	initial, err := io.ReadAll(io.LimitReader(d, diagnosticBytes+1))
	if err != nil || string(initial) != strings.Repeat(" ", diagnosticBytes) {
		return traceDeclinedAccounting("diagnostic slot was already written or modified")
	}
	p := []byte(fmt.Sprintf("{\"category\":%q}\n", category))
	p = append(p, []byte(strings.Repeat(" ", diagnosticBytes-len(p)))...)
	c.diagnostic = true
	n, err := d.WriteAt(p, 0)
	if err != nil || n != len(p) {
		return traceDeclinedAccounting("diagnostic slot write was incomplete")
	}
	return nil
}
