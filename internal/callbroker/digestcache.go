package callbroker

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"sync"
	"syscall"
	"time"
)

// digestCacheRacyWindow is how long a file's change time must have been in the past
// before its contents are trusted to a cached digest. A write that lands in the same
// timestamp tick as an earlier stat keeps the same ctime; hashing only once the ctime
// is this old means such a write cannot hide behind an unchanged stat key.
const digestCacheRacyWindow = 250 * time.Millisecond

// digestCacheMaxEntries bounds the cache. Overflow clears it rather than evicting one
// entry, which keeps the bookkeeping trivial for the handful of pinned executables.
const digestCacheMaxEntries = 256

// fileStatKey identifies one version of a file's inode and metadata. Any write, rename,
// chmod or replacement changes at least one field, so a matching key means the bytes
// hashed earlier are still the bytes behind the open descriptor.
type fileStatKey struct {
	dev     uint64
	ino     uint64
	size    int64
	mode    uint32
	mtimeNS int64
	ctimeNS int64
}

// fileDigestCache memoizes SHA-256 digests of pinned executables by stat key. The
// clock and read hook are injected so tests can decide the racy window and count reads
// without sleeping; they are set before use and never changed while a digest runs.
type fileDigestCache struct {
	mu      sync.Mutex
	entries map[fileStatKey]string
	now     func() time.Time
	onRead  func()
}

// defaultFileDigestCache serves every pinned-executable checksum in this package.
var defaultFileDigestCache = &fileDigestCache{now: time.Now}

// sum returns the SHA-256 hex digest of the open file. A cached digest is returned
// only for the same stat key; otherwise the file is streamed. The digest is stored
// only when the read started at least digestCacheRacyWindow after the file's ctime.
func (c *fileDigestCache) sum(file *os.File, info os.FileInfo) (string, error) {
	c.mu.Lock()
	nowFn := c.now
	onReadFn := c.onRead
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		c.mu.Unlock()
		return hashFile(file, onReadFn)
	}
	key := newFileStatKey(st)
	cached, hit := c.entries[key]
	c.mu.Unlock()
	if hit {
		return cached, nil
	}
	readStart := nowFn()
	digest, err := hashFile(file, onReadFn)
	if err != nil {
		return "", err
	}
	if readStart.Sub(time.Unix(0, key.ctimeNS)) >= digestCacheRacyWindow {
		c.store(key, digest)
	}
	return digest, nil
}

func hashFile(file *os.File, onRead func()) (string, error) {
	if onRead != nil {
		onRead()
	}
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (c *fileDigestCache) store(key fileStatKey, digest string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil || len(c.entries) >= digestCacheMaxEntries {
		c.entries = make(map[fileStatKey]string, digestCacheMaxEntries)
	}
	c.entries[key] = digest
}
