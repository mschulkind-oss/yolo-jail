package run

// mcpauthprelaunch.go is the early canonical-only refresh at `yolo host` (docs/design/
// host-mcp-auth-delivery.md HMA-D3): when a configured sign_in = "once" server's canonical record
// is live but its access token has expired, the launch refreshes it before the host apply gate
// reads it, so the gate keeps the agent's MCP header route instead of stripping it to a plain
// entry. Only the canonical store is touched: Sources is empty, so Claude's native store is never
// opened.

import (
	"context"
	"path/filepath"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// HostOncePreLaunch is one canonical-only refresh pass running in this `yolo host` process. Its
// durable commit is not cancelled by the caller: the caller waits for Finish before the process
// ends, so a rotated refresh token is never lost to an exec.
type HostOncePreLaunch struct {
	names    []string
	stateDir string
	once     []mcpauth.OnceServer
	done     chan struct{}
	err      error
}

// StartHostOncePreLaunch starts the pass for the expired live canonical records of cfg's once
// servers, or returns nil when there is none (warm launches do no network I/O). log takes the
// pass's lines, which must not reach the terminal the agent holds. Any failure to read the
// composition or the store starts nothing: the launch goes on as it did before the pass.
func StartHostOncePreLaunch(cfg *jsonx.OrderedMap, packs []*packload.Pack, home string, log func(string)) *HostOncePreLaunch {
	if !hasOnceServer(cfg) {
		return nil
	}
	share, err := HostHeaderShare(cfg, packs, home, home)
	if err != nil {
		return nil
	}
	// Canonical-only: no source means the pass never reads or writes an agent's native store.
	share.Sources = nil
	stateDir := loopholes.StateDirFor(selectedMCPHostService)
	names := expiredOnceRecordNames(stateDir, share)
	if len(names) == 0 {
		return nil
	}
	p := &HostOncePreLaunch{names: names, stateDir: stateDir, once: share.Once, done: make(chan struct{})}
	go func() {
		defer close(p.done)
		ctx, cancel := context.WithTimeout(context.Background(), onceBoundaryBudget)
		defer cancel()
		p.err = onceBoundaryPass(ctx, stateDir, share, log)
	}()
	return p
}

// Names is the servers whose expired records this pass refreshes, for the launch's notices.
func (p *HostOncePreLaunch) Names() []string { return p.names }

// DeadNames is the servers of this pass whose canonical record a definitive provider refusal
// marked dead. Call it only once the pass has finished (Settled or Finish), or it may read a
// record still being committed. A nil pass names none.
func (p *HostOncePreLaunch) DeadNames() []string {
	if p == nil {
		return nil
	}
	store := &mcpauth.CanonicalStore{Dir: filepath.Join(p.stateDir, "once"), Filename: "records.json", LockName: "records.lock", Wait: 2 * time.Second}
	file, err := store.ReadStatus()
	if err != nil {
		return nil
	}
	var dead []string
	for _, server := range p.once {
		if !onceNameListHas(p.names, server.Name) {
			continue
		}
		for _, record := range file.Records {
			if record.Server == server.Name && record.Identity == server.Identity && record.State == "dead" {
				dead = append(dead, server.Name)
				break
			}
		}
	}
	return dead
}

// Settled reports whether the pass finished within the wait; a nil pass has nothing running.
func (p *HostOncePreLaunch) Settled(within time.Duration) bool {
	if p == nil {
		return true
	}
	timer := time.NewTimer(within)
	defer timer.Stop()
	select {
	case <-p.done:
		return true
	case <-timer.C:
		return false
	}
}

// Finish waits for the pass to end, however long it takes its 30-second bound, and returns its
// error. A nil pass returns nil at once.
func (p *HostOncePreLaunch) Finish() error {
	if p == nil {
		return nil
	}
	<-p.done
	return p.err
}

// expiredOnceRecordNames is the once servers of share whose canonical record is live, holds a
// refresh token, and whose access token has expired. A missing or unreadable store names none.
// It is a strict read, as addManagedRecordUsability's is.
func expiredOnceRecordNames(stateDir string, share mcpauth.Share) []string {
	store := &mcpauth.CanonicalStore{Dir: filepath.Join(stateDir, "once"), Filename: "records.json", LockName: "records.lock", Wait: 2 * time.Second}
	file, err := store.ReadStatus()
	if err != nil {
		return nil
	}
	now := time.Now().UnixMilli()
	var names []string
	for _, server := range share.Once {
		for _, record := range file.Records {
			if record.Server == server.Name && record.Identity == server.Identity && record.State == "live" && record.RefreshToken != "" && record.ExpiresAtMS <= now {
				names = append(names, server.Name)
				break
			}
		}
	}
	return names
}

func onceNameListHas(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
