package packload

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

const pkcSHA = "0123456789abcdef0123456789abcdef01234567"

// The pack tree record carries the pack's resolved commit, and an attach that reads the record gets
// it back (PKC-D2): YOLO_PACK_COMMIT is the same value on a launch and on a reader of the tree.
func TestThePackTreeRecordCarriesTheCommit(t *testing.T) {
	root := t.TempDir()
	launched := &Pack{Name: "fx", Root: filepath.Join(root, "fx"), Commit: pkcSHA}
	if err := WritePackTreeRecord(root, []*Pack{launched}); err != nil {
		t.Fatal(err)
	}
	entries, recorded, err := ReadPackTreeRecord(root)
	if err != nil || !recorded || len(entries) != 1 {
		t.Fatalf("record = %v, recorded=%v, err=%v", entries, recorded, err)
	}
	if entries[0].Commit != pkcSHA {
		t.Errorf("entry Commit = %q, want %q", entries[0].Commit, pkcSHA)
	}
	attached := &Pack{Name: "fx"}
	entries[0].ApplyNaming(attached)
	if attached.Commit != pkcSHA {
		t.Errorf("ApplyNaming Commit = %q, want %q", attached.Commit, pkcSHA)
	}
}

// A commit-less pack (file://, local clone, embedded) writes no commit key at all, and an older
// _pack-tree.json without the key decodes to Commit == "" (backwards compatibility).
func TestAPackTreeRecordWithoutACommitDecodesEmpty(t *testing.T) {
	root := t.TempDir()
	if err := WritePackTreeRecord(root, []*Pack{{Name: "fx", Root: filepath.Join(root, "fx")}}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, PackTreeRecordName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"commit"`) {
		t.Errorf("a commit-less record writes a commit key: %s", data)
	}
	legacy := `{"packs":[{"name":"fx","dir":"fx"}]}`
	if err := os.WriteFile(filepath.Join(root, PackTreeRecordName), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, recorded, err := ReadPackTreeRecord(root)
	if err != nil || !recorded || len(entries) != 1 {
		t.Fatalf("legacy record = %v, recorded=%v, err=%v", entries, recorded, err)
	}
	if entries[0].Commit != "" {
		t.Errorf("legacy entry Commit = %q, want empty", entries[0].Commit)
	}
}

// PackTreePrograms projects the pack's commit onto each pack-tree Fork, and PackTreeResolve keeps it
// for an ordinary pack-tree build but clears it for a dev checkout override and a prebuilt pin
// (PKC-D1 / PKC-D2).
func TestPackTreeProgramsProjectTheCommitAndResolveClearsItWhereItMustNot(t *testing.T) {
	p := claimPack(t, "fx", packTreeContribution())
	p.Commit = pkcSHA
	if err := os.MkdirAll(filepath.Join(p.Root, "tools", "board-cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.Root, "tools", "board-cli", "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := PackTreePrograms([]*Pack{p})
	if len(got) != 1 || got[0].PackCommit != pkcSHA {
		t.Fatalf("PackTreePrograms PackCommit = %+v, want %s", got, pkcSHA)
	}
	pin := PackTreeResolve(got[0], "linux-amd64", false)
	if pin.Reason != "" || pin.Commit == "" {
		t.Fatalf("a present source did not build: %+v", pin)
	}
	if pin.Fork.PackCommit != pkcSHA {
		t.Errorf("an ordinary build's PackCommit = %q, want %q", pin.Fork.PackCommit, pkcSHA)
	}

	override := got[0]
	override.Checkout = filepath.Join(p.Root, "tools", "board-cli")
	if pin := PackTreeResolve(override, "linux-amd64", false); pin.Fork.PackCommit != "" {
		t.Errorf("a checkout override keeps PackCommit %q, want cleared", pin.Fork.PackCommit)
	}

	prebuilt := got[0]
	prebuilt.From = "tools/absent"
	prebuilt.Prebuilts = map[string]packdecl.PrebuiltBuild{"linux-amd64": {URL: "https://example.invalid/b", SHA256: strings.Repeat("a", 64)}}
	pin = PackTreeResolve(prebuilt, "linux-amd64", false)
	if pin.Fork.Prebuilt == nil || pin.Fork.PackCommit != "" {
		t.Errorf("a prebuilt pin = %+v, want the prebuilt rung with PackCommit cleared", pin)
	}
}

// HonoredInstalls carries the pack's commit onto each pack-tree install at runtime, and the field is
// never serialized (packdecl.Install.PackCommit, json:"-").
func TestHonoredInstallsCarriesThePackCommit(t *testing.T) {
	p := claimPack(t, "fx", packTreeContribution())
	p.Commit = pkcSHA
	installs, _ := p.HonoredInstalls()
	if len(installs) != 1 || installs[0].PackCommit != pkcSHA {
		t.Fatalf("HonoredInstalls = %+v, want PackCommit %s", installs, pkcSHA)
	}
}
