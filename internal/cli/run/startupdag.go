package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime/debug"
	"sort"
	"sync"
)

// startupNode declares one unit of work in a startupDAG.
type startupNode struct {
	ID      string
	Order   int
	Deps    []string
	Enabled bool
	Run     func(ctx context.Context, out *nodeBuffer) error
}

// startupDAG is a pure declarative directed acyclic graph of startup nodes.
// Disabled nodes act as immediately satisfied no-ops so dependency edges
// remain static across launch modes.
type startupDAG struct {
	Nodes       []startupNode
	MaxParallel int // 0 means unbounded; positive bounds concurrent running nodes.
}

// nodeBuffer captures per-node disclosures, warnings, and refusal lines so
// runDAG can flush them in canonical Order without interleaved output.
type nodeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write appends p to the node's private buffer.
func (b *nodeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// WriteString appends s to the node's private buffer.
func (b *nodeBuffer) WriteString(s string) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.WriteString(s)
}

// Printf formats and appends to the node's private buffer.
func (b *nodeBuffer) Printf(format string, args ...any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	fmt.Fprintf(&b.buf, format, args...)
}

// Println formats a line and appends it to the node's private buffer.
func (b *nodeBuffer) Println(args ...any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	fmt.Fprintln(&b.buf, args...)
}

// Len returns the number of buffered bytes.
func (b *nodeBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Len()
}

// String returns the buffered text.
func (b *nodeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *nodeBuffer) flushTo(w io.Writer) error {
	if w == nil || b == nil {
		return nil
	}
	b.mu.Lock()
	data := append([]byte(nil), b.buf.Bytes()...)
	b.mu.Unlock()
	if len(data) == 0 {
		return nil
	}
	_, err := w.Write(data)
	return err
}

// validate checks the static graph before any goroutine starts: it rejects
// empty or duplicate node IDs, missing Run callbacks on enabled nodes, unknown
// dependency IDs, and cycles.
func (d startupDAG) validate() error {
	if len(d.Nodes) == 0 {
		return nil
	}
	byID := make(map[string]int, len(d.Nodes))
	for i, n := range d.Nodes {
		if n.ID == "" {
			return fmt.Errorf("startup DAG node at index %d has empty ID", i)
		}
		if prev, dup := byID[n.ID]; dup {
			return fmt.Errorf("startup DAG has duplicate node ID %q (indices %d and %d)", n.ID, prev, i)
		}
		if n.Enabled && n.Run == nil {
			return fmt.Errorf("startup DAG enabled node %q has nil Run callback", n.ID)
		}
		byID[n.ID] = i
	}
	for _, n := range d.Nodes {
		for _, dep := range n.Deps {
			if _, ok := byID[dep]; !ok {
				return fmt.Errorf("startup DAG node %q depends on unknown node %q", n.ID, dep)
			}
		}
	}

	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make([]int, len(d.Nodes))
	var visit func(idx int) error
	visit = func(idx int) error {
		state[idx] = visiting
		n := d.Nodes[idx]
		for _, dep := range n.Deps {
			depIdx := byID[dep]
			switch state[depIdx] {
			case visiting:
				return fmt.Errorf("startup DAG contains cycle involving %q -> %q", n.ID, dep)
			case unvisited:
				if err := visit(depIdx); err != nil {
					return err
				}
			}
		}
		state[idx] = visited
		return nil
	}
	for i := range d.Nodes {
		if state[i] == unvisited {
			if err := visit(i); err != nil {
				return err
			}
		}
	}
	return nil
}

// runDAG validates dag and executes enabled nodes concurrently as soon as all
// of their enabled dependencies succeed. On failure or parent cancellation, it
// cancels siblings, waits for all started goroutines to exit, flushes node
// buffers in ascending Order up to and including the winning failure, and
// returns the lowest-Order non-cancellation error.
func runDAG(ctx context.Context, dag startupDAG, out io.Writer) error {
	if err := dag.validate(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	enabled := make([]startupNode, 0, len(dag.Nodes))
	enabledByID := make(map[string]int, len(dag.Nodes))
	for _, n := range dag.Nodes {
		if !n.Enabled {
			continue
		}
		enabledByID[n.ID] = len(enabled)
		enabled = append(enabled, n)
	}
	if len(enabled) == 0 {
		return nil
	}

	if len(enabled) == 1 {
		if err := ctx.Err(); err != nil {
			return err
		}
		buf := &nodeBuffer{}
		err := runNodeSafe(ctx, enabled[0], buf)
		_ = buf.flushTo(out)
		return err
	}

	nCount := len(enabled)
	remainingDeps := make([]int, nCount)
	dependents := make([][]int, nCount)
	buffers := make([]*nodeBuffer, nCount)
	errs := make([]error, nCount)

	for i, n := range enabled {
		buffers[i] = &nodeBuffer{}
		seenDep := make(map[int]struct{}, len(n.Deps))
		for _, depID := range n.Deps {
			depIdx, ok := enabledByID[depID]
			if !ok {
				// Disabled dependencies are immediately satisfied no-ops.
				continue
			}
			if _, dup := seenDep[depIdx]; dup {
				continue
			}
			seenDep[depIdx] = struct{}{}
			remainingDeps[i]++
			dependents[depIdx] = append(dependents[depIdx], i)
		}
	}

	ready := make([]int, 0, nCount)
	for i := range enabled {
		if remainingDeps[i] == 0 {
			ready = append(ready, i)
		}
	}
	sortIndicesByOrder := func(idxs []int) {
		sort.SliceStable(idxs, func(a, b int) bool {
			ia, ib := idxs[a], idxs[b]
			if enabled[ia].Order != enabled[ib].Order {
				return enabled[ia].Order < enabled[ib].Order
			}
			return ia < ib
		})
	}
	sortIndicesByOrder(ready)

	regionCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	type nodeResult struct {
		idx int
		err error
	}
	doneCh := make(chan nodeResult, nCount)
	var wg sync.WaitGroup
	defer wg.Wait()

	inFlight := 0
	failed := false
	startNode := func(idx int) {
		inFlight++
		wg.Add(1)
		go func(i int, node startupNode, buf *nodeBuffer) {
			defer wg.Done()
			doneCh <- nodeResult{idx: i, err: runNodeSafe(regionCtx, node, buf)}
		}(idx, enabled[idx], buffers[idx])
	}

	for {
		for !failed && regionCtx.Err() == nil && len(ready) > 0 && (dag.MaxParallel <= 0 || inFlight < dag.MaxParallel) {
			next := ready[0]
			ready = ready[1:]
			startNode(next)
		}
		if inFlight == 0 {
			break
		}
		res := <-doneCh
		inFlight--
		errs[res.idx] = res.err
		if res.err != nil {
			if !failed {
				failed = true
				cancel()
			}
			continue
		}
		if !failed && regionCtx.Err() == nil {
			added := false
			for _, depIdx := range dependents[res.idx] {
				remainingDeps[depIdx]--
				if remainingDeps[depIdx] == 0 {
					ready = append(ready, depIdx)
					added = true
				}
			}
			if added {
				sortIndicesByOrder(ready)
			}
		}
	}

	wg.Wait()

	canonical := make([]int, nCount)
	for i := range canonical {
		canonical[i] = i
	}
	sortIndicesByOrder(canonical)

	winPos := -1
	var winErr error
	parentCancelled := ctx.Err() != nil

	// First pass: lowest-Order non-derived-cancellation failure wins.
	for pos, idx := range canonical {
		err := errs[idx]
		if err == nil {
			continue
		}
		if !parentCancelled && errors.Is(err, context.Canceled) {
			continue
		}
		winPos = pos
		winErr = err
		break
	}
	// Fallback: if every failure was a cancellation (e.g. parent cancel or a
	// node explicitly returning context.Canceled), pick the lowest-Order failure.
	if winPos == -1 {
		for pos, idx := range canonical {
			if errs[idx] != nil {
				winPos = pos
				winErr = errs[idx]
				break
			}
		}
	}
	if winErr == nil && ctx.Err() != nil {
		winErr = ctx.Err()
	}

	for pos, idx := range canonical {
		if winPos >= 0 && pos > winPos {
			break
		}
		_ = buffers[idx].flushTo(out)
	}

	return winErr
}

func runNodeSafe(ctx context.Context, node startupNode, buf *nodeBuffer) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("startup DAG node %q panicked: %v\n%s", node.ID, r, debug.Stack())
		}
	}()
	return node.Run(ctx, buf)
}
