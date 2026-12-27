package run

// imageidentity.go holds the launch's one image identity (identityMemo): the eval that names the
// image, shared by the image step and whatever else asks for it during the launch
// (programcapture.go), moved here from imageprewarm.go when the prewarm was wired into the
// startup region.

import (
	"context"
	"sync"

	"github.com/mschulkind-oss/yolo-jail/internal/image"
)

// identityMemo is one launch's image identity, evaluated by whichever of the prewarm and the image
// step asks first; the other takes that answer, waiting for it while it runs. An eval that failed is
// not kept: the next to ask evaluates again, as the image step would have (a Ctrl-C at the terminal
// fails the prewarm's).
type identityMemo struct {
	// ctx ends an eval in flight (image.EvalImageIdentityContext): the prewarm's, ended when the
	// launch returns. nil is context.Background().
	ctx     context.Context
	mu      sync.Mutex
	running chan struct{} // closed when the eval in flight ends; nil before the first
	id      string
	ok      bool
}

// eval is image.AutoLoadOptions.EvalIdentity for this launch.
func (m *identityMemo) eval(repoRoot string) (string, bool) {
	m.mu.Lock()
	if m.running == nil || (!m.ok && isClosed(m.running)) {
		running := make(chan struct{})
		m.running = running
		m.mu.Unlock()
		id, ok := identityEval(m.context(), repoRoot)
		m.mu.Lock()
		m.id, m.ok = id, ok
		m.mu.Unlock()
		close(running)
		return id, ok
	}
	running := m.running
	m.mu.Unlock()
	<-running
	m.mu.Lock()
	id, ok := m.id, m.ok
	m.mu.Unlock()
	if !ok {
		return identityEval(m.context(), repoRoot)
	}
	return id, ok
}

// context is m.ctx, or context.Background() when it is nil.
func (m *identityMemo) context() context.Context {
	if m.ctx == nil {
		return context.Background()
	}
	return m.ctx
}

// identityEval is the eval itself: a var so a test can count evals.
var identityEval = image.EvalImageIdentityContext

// isClosed reports whether c is closed, without blocking.
func isClosed(c chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}
