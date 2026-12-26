package mcpauth

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// rootDirShare is a one-replica share whose replica names its store beside the host home
// (`{ "root": { "dir" } }`, MA-D19/MA-D20), with the replica's root fields set by the caller.
func rootDirShare(t *testing.T, mutate func(*Replica)) Share {
	t.Helper()
	lock := packdecl.MCPAuthLock{Protocol: "flock", Path: "auth.lock"}
	r := Replica{
		Pack:       "codex",
		DeriveFile: filepath.Join(t.TempDir(), "derive.lua"),
		RootDir:    &ReplicaRoot{Dir: filepath.Join(t.TempDir(), "home")},
		Store:      "auth.json",
		Lock:       lock,
		Decl:       packdecl.MCPAuth{Format: "json", Store: "auth.json", Lock: &lock},
		Shared:     []SharedEntry{},
	}
	mutate(&r)
	return Share{Version: 1, Jail: "host-codex", Workspace: t.TempDir(), WrittenAt: time.Now().UTC(), Replicas: []Replica{r}}
}

// A `root.dir` replica with an absolute, clean host home validates and decodes; the same share
// with a relative dir, or with both root shapes, is refused as an unsafe path.
func TestReplicaRootDirValidatesOnlyAnAbsoluteCleanHome(t *testing.T) {
	ok := rootDirShare(t, func(*Replica) {})
	if err := ok.Validate(); err != nil {
		t.Fatalf("a root.dir replica with an absolute home is refused: %v", err)
	}
	data, err := json.Marshal(ok)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeShare(data)
	if err != nil {
		t.Fatalf("DecodeShare refused a root.dir share: %v", err)
	}
	if decoded.Replicas[0].RootDir == nil || decoded.Replicas[0].RootDir.Dir != ok.Replicas[0].RootDir.Dir {
		t.Fatalf("root.dir did not round-trip: %+v", decoded.Replicas[0].RootDir)
	}

	for name, mutate := range map[string]func(*Replica){
		"relative dir":     func(r *Replica) { r.RootDir.Dir = "relative/home" },
		"unclean dir":      func(r *Replica) { r.RootDir.Dir += "/../x" },
		"empty dir":        func(r *Replica) { r.RootDir.Dir = "" },
		"both root shapes": func(r *Replica) { r.Root = []string{"home", "codex"} },
		"no root at all":   func(r *Replica) { r.RootDir = nil },
	} {
		s := rootDirShare(t, mutate)
		if err := s.Validate(); err == nil {
			t.Errorf("%s: Validate accepted the share", name)
		}
	}
}
