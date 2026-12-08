package packload

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestDisplaySourcePath(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home", "alice")

	t.Run("fetched git pack returns pack-relative slash path", func(t *testing.T) {
		treeDir := filepath.Join(home, ".local", "share", "yolo-jail", "packs", "trees", "deadbeef1234")
		stagedRoot := filepath.Join(t.TempDir(), "pack-trees", "gen1", "acme_2ftools")
		p := &Pack{
			Name:       "acme/tools",
			Root:       stagedRoot,
			SourceRoot: treeDir,
		}
		got := p.DisplaySourcePath(filepath.Join(stagedRoot, "skills", "deploy"), home)
		if got != "skills/deploy" {
			t.Errorf("DisplaySourcePath(Root/skills/deploy) = %q, want %q", got, "skills/deploy")
		}
		if strings.Contains(got, "packs/trees/") {
			t.Errorf("DisplaySourcePath leaked packs/trees/: %q", got)
		}
		gotFromSource := p.DisplaySourcePath(filepath.Join(treeDir, "skills", "deploy"), home)
		if gotFromSource != "skills/deploy" {
			t.Errorf("DisplaySourcePath(SourceRoot/skills/deploy) = %q, want %q", gotFromSource, "skills/deploy")
		}
	})

	t.Run("embedded shipped pack returns pack-relative slash path", func(t *testing.T) {
		embeddedRoot := filepath.Join(home, ".local", "share", "yolo-jail", "embedded-packs", "abc123", "claude")
		stagedRoot := filepath.Join(t.TempDir(), "pack-trees", "gen1", "claude")
		p := &Pack{
			Name:       "claude",
			Official:   true,
			Root:       stagedRoot,
			SourceRoot: embeddedRoot,
		}
		got := p.DisplaySourcePath(filepath.Join(stagedRoot, "skills", "helper"), home)
		if got != "skills/helper" {
			t.Errorf("DisplaySourcePath(staged) = %q, want %q", got, "skills/helper")
		}
		if strings.Contains(got, "embedded-packs/") {
			t.Errorf("DisplaySourcePath leaked embedded-packs/: %q", got)
		}
		inPlace := &Pack{
			Name:     "claude",
			Official: true,
			Root:     embeddedRoot,
		}
		gotInPlace := inPlace.DisplaySourcePath(filepath.Join(embeddedRoot, "skills", "helper"), home)
		if gotInPlace != "skills/helper" {
			t.Errorf("DisplaySourcePath(inPlace) = %q, want %q", gotInPlace, "skills/helper")
		}
	})

	t.Run("local pack returns tilde-shortened editable SourcePath", func(t *testing.T) {
		editableRoot := filepath.Join(home, ".config", "yolo-jail", "packs", "mine")
		stagedRoot := filepath.Join(t.TempDir(), "pack-trees", "gen1", "local_2fmine")
		p := &Pack{
			Name:       "local/mine",
			Local:      true,
			Root:       stagedRoot,
			SourceRoot: editableRoot,
		}
		got := p.DisplaySourcePath(filepath.Join(stagedRoot, "skills", "review"), home)
		want := "~/.config/yolo-jail/packs/mine/skills/review"
		if got != want {
			t.Errorf("DisplaySourcePath(staged local) = %q, want %q", got, want)
		}

		inPlace := &Pack{
			Name:  "local/mine",
			Local: true,
			Root:  editableRoot,
		}
		gotInPlace := inPlace.DisplaySourcePath(filepath.Join(editableRoot, "skills", "review"), home)
		if gotInPlace != want {
			t.Errorf("DisplaySourcePath(in-place local) = %q, want %q", gotInPlace, want)
		}
	})
}
