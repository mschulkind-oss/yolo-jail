package mcpauthdaemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// A `{ "root": { "dir" } }` replica (the Linux host's real home, MA-D20) is rooted at that
// directory, not at a launch's state slice: its base is the directory itself and its root opens
// through os.OpenRoot, so the broker reads the store the host Codex keeps there. Indexing a
// slice name out of a replica with no slice (Root) would panic here.
func TestRootDirReplicaIsRootedAtTheHostHome(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "auth.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	lock := packdecl.MCPAuthLock{Protocol: "flock", Path: "auth.lock"}
	replica := mcpauth.Replica{
		Pack:    "codex",
		Store:   "auth.json",
		Lock:    lock,
		Decl:    packdecl.MCPAuth{Format: "json", Store: "auth.json", Lock: &lock},
		RootDir: &mcpauth.ReplicaRoot{Dir: home},
	}
	b := broker{share: mcpauth.Share{Workspace: t.TempDir()}}
	if got := b.replicaBase(replica); got != home {
		t.Fatalf("replicaBase = %q, want the host home %q", got, home)
	}
	root, err := b.root(replica)
	if err != nil {
		t.Fatalf("root(host home): %v", err)
	}
	defer root.Close()
	if _, err := root.Stat("auth.json"); err != nil {
		t.Fatalf("the host home's store is not reachable through the root: %v", err)
	}
}
