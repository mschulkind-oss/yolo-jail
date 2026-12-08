package packsrc

import (
	"context"
	"sync"
)

// CheckCoalescer singleflights repository fetches within one launch pool run.
// A CheckCoalescer is scoped to one launch and discarded when the pool exits;
// it never persists across launches.
type CheckCoalescer struct {
	parent context.Context
	mu     sync.Mutex
	calls  map[any]*coalesceCall
	onWait func() // test hook called when a waiter attaches to an in-flight call
}

type coalesceCall struct {
	done      chan struct{}
	val       any
	err       error
	waiters   int
	finished  bool
	abandoned bool
	cancel    context.CancelFunc
}

// NewCheckCoalescer returns a coalescer whose in-flight leader calls are
// bounded by parent. A nil parent defaults to context.Background().
func NewCheckCoalescer(parent context.Context) *CheckCoalescer {
	if parent == nil {
		parent = context.Background()
	}
	return &CheckCoalescer{
		parent: parent,
		calls:  make(map[any]*coalesceCall),
	}
}

// Do runs fn at most once for key across all callers sharing c, reusing
// completed results for the lifetime of c.
//
// An individual waiter whose ctx is cancelled unblocks immediately with
// ctx.Err() without cancelling the in-flight leader while other waiters remain
// active. When all waiters cancel, the leader's context is cancelled and the
// abandoned entry is removed so a subsequent caller can retry. Cancelling c's
// parent context cancels all active leaders.
func (c *CheckCoalescer) Do(ctx context.Context, key any, fn func(context.Context) (any, error)) (any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c == nil {
		return fn(ctx)
	}

	c.mu.Lock()
	if call, ok := c.calls[key]; ok {
		if call.finished {
			val, err := call.val, call.err
			c.mu.Unlock()
			return val, err
		}
		call.waiters++
		onWait := c.onWait
		c.mu.Unlock()
		if onWait != nil {
			onWait()
		}
		return c.wait(ctx, key, call)
	}

	leaderCtx, leaderCancel := context.WithCancel(c.parent)
	call := &coalesceCall{
		done:    make(chan struct{}),
		waiters: 1,
		cancel:  leaderCancel,
	}
	c.calls[key] = call
	c.mu.Unlock()

	go func() {
		finished := false
		defer func() {
			leaderCancel()
			if !finished {
				c.mu.Lock()
				if c.calls[key] == call {
					delete(c.calls, key)
				}
				c.mu.Unlock()
			}
			close(call.done)
		}()
		val, err := fn(leaderCtx)
		c.mu.Lock()
		call.val, call.err = val, err
		call.finished = true
		finished = true
		if call.abandoned && c.calls[key] == call {
			delete(c.calls, key)
		}
		c.mu.Unlock()
	}()

	return c.wait(ctx, key, call)
}

func (c *CheckCoalescer) wait(ctx context.Context, key any, call *coalesceCall) (any, error) {
	select {
	case <-call.done:
		return call.val, call.err
	case <-ctx.Done():
		c.mu.Lock()
		if !call.finished {
			call.waiters--
			if call.waiters == 0 {
				call.abandoned = true
				if c.calls[key] == call {
					delete(c.calls, key)
				}
				call.cancel()
			}
		}
		c.mu.Unlock()
		return nil, ctx.Err()
	}
}

func coalesceDo[K comparable, T any](c *CheckCoalescer, ctx context.Context, key K, fn func(context.Context) (T, error)) (T, error) {
	var zero T
	v, err := c.Do(ctx, key, func(ctx context.Context) (any, error) {
		return fn(ctx)
	})
	if v == nil {
		return zero, err
	}
	return v.(T), err
}
