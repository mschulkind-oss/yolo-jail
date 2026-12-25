package capture

import (
	"fmt"
	"io"
	"sync"
)

// CopySink gathers the copy-fallback reports of every Materialize and CopyTree that shares it, so a
// process prints ONE summary line for them rather than one line per capture. A caller that shares a
// sink must Flush it before the process exits or replaces itself, or the disclosure is lost.
type CopySink struct {
	mu       sync.Mutex
	captures int
	homes    map[string]bool
	files    int
	bytes    int64
}

// add records one capture's copy report. The capture's own bytes are this workspace's, as reportCopy says.
func (s *CopySink) add(home string, res *MaterializeResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.homes == nil {
		s.homes = map[string]bool{}
	}
	s.captures++
	s.homes[home] = true
	s.files += res.Copied
	s.bytes += res.CopiedBytes
}

// Flush writes the one summary line for everything recorded, and nothing when nothing was copied.
func (s *CopySink) Flush(w io.Writer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w == nil || s.captures == 0 {
		return
	}
	fmt.Fprintf(w, "yolo: %d capture(s) copied across filesystems into %d home(s): %d files (%d bytes) "+
		"could be neither reflinked nor hardlinked. Those bytes are this workspace's own, and every other "+
		"workspace will pay for them again; run `yolo check` for the storage layout.\n",
		s.captures, len(s.homes), s.files, s.bytes)
	s.captures, s.homes, s.files, s.bytes = 0, nil, 0, 0
}
