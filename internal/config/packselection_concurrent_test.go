package config

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// TestSelectPacksConcurrentResolvesInParallelAndPreservesOrder uses an event-driven barrier
// to prove Concurrent:true actually runs Resolve calls concurrently, while preserving
// entry order in Configured/Packs and FailFast error selection.
func TestSelectPacksConcurrentResolvesInParallelAndPreservesOrder(t *testing.T) {
	entries := []PackEntry{
		EmbeddedPackEntry("claude"),
		EmbeddedPackEntry("codex"),
	}
	entered := make(chan string, len(entries))
	release := make(chan struct{})

	var sel PackSelection
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		sel, err = SelectPacks(entries, PackSelectSpec{
			Concurrent: true,
			FailFast:   true,
			Resolve: func(e PackEntry) (*packload.Pack, error) {
				entered <- e.Name
				<-release
				return embeddedResolve(e)
			},
		})
	}()

	for i := 0; i < len(entries); i++ {
		select {
		case <-entered:
		case <-time.After(10 * time.Second):
			close(release)
			t.Fatalf("only %d of %d Resolve calls entered concurrently", i, len(entries))
		}
	}
	close(release)
	<-done

	if err != nil {
		t.Fatalf("SelectPacks failed: %v", err)
	}
	if len(sel.Configured) != 2 || sel.Configured[0].Name != "claude" || sel.Configured[1].Name != "codex" {
		t.Fatalf("Configured order = %v, want [claude codex]", selectionNames(sel.Configured))
	}
}

func TestSelectPacksConcurrentFailFastReturnsFirstInEntryOrder(t *testing.T) {
	errFirst := errors.New("first-entry-failed")
	errSecond := errors.New("second-entry-failed")
	firstReady := make(chan struct{})
	secondFailed := make(chan struct{})

	entries := []PackEntry{
		{Name: "first"},
		{Name: "second"},
	}
	_, err := SelectPacks(entries, PackSelectSpec{
		Concurrent: true,
		FailFast:   true,
		Resolve: func(e PackEntry) (*packload.Pack, error) {
			if e.Name == "second" {
				close(firstReady)
				close(secondFailed)
				return nil, errSecond
			}
			select {
			case <-secondFailed:
			case <-time.After(10 * time.Second):
			}
			return nil, errFirst
		},
	})
	<-firstReady
	if !errors.Is(err, errFirst) {
		t.Fatalf("err = %v, want %v (first in entry order)", err, errFirst)
	}
}

func TestSelectPacksConcurrentJoinPreservesAnnounceAndAddedOrder(t *testing.T) {
	entries := []PackEntry{EmbeddedPackEntry("claude")}
	var announced []string
	sel, err := SelectPacks(entries, PackSelectSpec{
		Concurrent: true,
		FailFast:   true,
		Resolve:    embeddedResolve,
		Announce: func(cause string) {
			announced = append(announced, cause)
		},
		Join: func(p *packload.Pack) (*packload.Pack, error) {
			return embeddedResolve(EmbeddedPackEntry(p.Name))
		},
	})
	if err != nil {
		t.Fatalf("SelectPacks failed: %v", err)
	}
	want := []string{"claude", "claude-auth", "wire-bridge", "mcp-auth"}
	if got := selectionNames(sel.Packs()); !slices.Equal(got, want) {
		t.Fatalf("Packs() = %v, want %v", got, want)
	}
	if len(announced) != len(sel.Added) {
		t.Fatalf("announced %d causes, added %d packs", len(announced), len(sel.Added))
	}
}
