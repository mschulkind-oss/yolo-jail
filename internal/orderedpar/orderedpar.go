// Package orderedpar runs independent calls concurrently under a bound and returns
// their results in input order, so output built from them is deterministic.
package orderedpar

import "sync"

// Map calls fn on every item with at most limit calls in flight (limit < 1 is 1) and
// returns the results at the items' own indexes. fn must be safe to call concurrently.
func Map[T, R any](limit int, items []T, fn func(T) R) []R {
	out := make([]R, len(items))
	if limit < 1 {
		limit = 1
	}
	if limit == 1 || len(items) < 2 {
		for i, item := range items {
			out[i] = fn(item)
		}
		return out
	}
	slots := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i, item := range items {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			out[i] = fn(item)
		}()
	}
	wg.Wait()
	return out
}
