package orderedpar

import (
	"sync"
	"sync/atomic"
	"testing"
)

// TestMapKeepsInputOrderWhenCompletionIsReversed releases the calls in reverse index order,
// so completion order is the opposite of input order, and requires results at input indexes.
func TestMapKeepsInputOrderWhenCompletionIsReversed(t *testing.T) {
	const n = 4
	gates := make([]chan struct{}, n)
	for i := range gates {
		gates[i] = make(chan struct{})
	}
	started := make(chan int, n)
	done := make(chan []int)
	go func() {
		done <- Map(n, []int{0, 1, 2, 3}, func(i int) int {
			started <- i
			<-gates[i]
			return i * 10
		})
	}()
	for range n {
		<-started // all n are in flight at once
	}
	for i := n - 1; i >= 0; i-- {
		close(gates[i])
	}
	got := <-done
	for i, v := range got {
		if v != i*10 {
			t.Fatalf("result %d = %d, want %d (got %v)", i, v, i*10, got)
		}
	}
}

// TestMapNeverExceedsLimit holds every call until the limit is reached and fails on a
// call beyond it.
func TestMapNeverExceedsLimit(t *testing.T) {
	const limit = 2
	var inFlight, peak atomic.Int32
	var mu sync.Mutex
	reached := make(chan struct{})
	var once sync.Once
	Map(limit, make([]int, 6), func(int) int {
		cur := inFlight.Add(1)
		mu.Lock()
		if cur > peak.Load() {
			peak.Store(cur)
		}
		mu.Unlock()
		if cur == limit {
			once.Do(func() { close(reached) })
		}
		<-reached // the second concurrent call opens the gate for everyone
		inFlight.Add(-1)
		return 0
	})
	if peak.Load() != limit {
		t.Fatalf("peak concurrency = %d, want %d", peak.Load(), limit)
	}
}
