package packload

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

func roundTripReceipt(t *testing.T, p *Pack) *Pack {
	t.Helper()
	raw, err := EncodePackReceipt(p)
	if err != nil {
		t.Fatalf("encode %s: %v", p.Name, err)
	}
	got, err := DecodePackReceipt(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("decode %s: %v", p.Name, err)
	}
	return got
}

func fixtureDiskPack(t *testing.T) (string, *Pack) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"pack.json":                         []byte(`{"name":"fixture","contributes":[{"kind":"loophole","from":"loopholes/audio"}]}`),
		"loopholes/audio/manifest.jsonc":    []byte(`{"name":"audio","version":1}`),
		"loopholes/audio/extra/ignored.txt": []byte("x"),
	}
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p, problems, err := ReadSelectedPackPath(root, "fixture", nil, []string{"loopholes/audio/extra/**"}, false)
	if err != nil || len(problems) != 0 {
		t.Fatalf("read fixture: problems=%v err=%v", problems, err)
	}
	return root, p
}

func TestReceiptCodecKeepsEveryEmbeddedPack(t *testing.T) {
	embedded := Embedded()
	if len(embedded) == 0 {
		t.Fatal("no embedded packs to round-trip")
	}
	for _, p := range embedded {
		got := roundTripReceipt(t, p)
		if !reflect.DeepEqual(got, p) {
			t.Fatalf("embedded pack %s changed across the receipt", p.Name)
		}
	}

	base := embedded[0]
	t.Run("origDecl", func(t *testing.T) {
		p := *base
		p.origDecl = base.Decl
		if got := roundTripReceipt(t, &p); !reflect.DeepEqual(got, &p) {
			t.Fatal("origDecl changed across the receipt")
		}
	})

	t.Run("sourcedSkills", func(t *testing.T) {
		p := *base
		p.sourcedSkills = map[int]SourcedSkill{
			0: {Row: 0, By: packdecl.Contribution{Kind: packdecl.KindSkills, Source: "https://example.test/repo"},
				Outcome: packsrc.SkillPayloadResult{Repo: "repo", Ref: "main", Commit: "abc", State: packsrc.SkillReady, Fetched: true,
					Plan: &packsrc.SkillPayloadPlan{Entries: []packsrc.SkillEntry{}, Rows: []packsrc.SkillRowPlan{{Marker: []byte("m"), Entries: []string{}}}}}},
		}
		if got := roundTripReceipt(t, &p); !reflect.DeepEqual(got, &p) {
			t.Fatal("sourcedSkills changed across the receipt")
		}
	})

	t.Run("pathBackedProjectionSource", func(t *testing.T) {
		root, p := fixtureDiskPack(t)
		p.projectionSource = os.DirFS(root)
		got := roundTripReceipt(t, p)
		if !reflect.DeepEqual(got, p) {
			t.Fatal("path-backed projectionSource changed across the receipt")
		}
	})

	t.Run("pathBackedEmbeddedMetadata", func(t *testing.T) {
		_, p := fixtureDiskPack(t)
		got := roundTripReceipt(t, p)
		if !reflect.DeepEqual(got, p) {
			t.Fatal("path-backed embeddedMetadata changed across the receipt")
		}
	})
}

func TestReceiptCodecRefusesWhatItCannotKeep(t *testing.T) {
	files := fstest.MapFS{
		"fixture/pack.json": {Data: []byte(`{"name":"fixture"}`), Mode: 0o444},
	}
	memPack, _, err := ReadSelectedPackFS(files, "fixture", "/diagnostic/fixture", "fixture", nil, nil)
	if err != nil || memPack == nil {
		t.Fatalf("construct fs-backed pack: err=%v", err)
	}
	if _, err := EncodePackReceipt(memPack); err == nil {
		t.Fatal("receipt kept a ReadSelectedPackFS binding")
	}

	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	rootPack := &Pack{Name: "rooted", Root: t.TempDir(), Decl: &packdecl.Manifest{}, projectionSource: root.FS()}
	if _, err := EncodePackReceipt(rootPack); err == nil {
		t.Fatal("receipt kept an os.OpenRoot projectionSource")
	}

	mapPack := &Pack{Name: "mapped", Root: t.TempDir(), Decl: &packdecl.Manifest{}, projectionSource: fstest.MapFS{}}
	if _, err := EncodePackReceipt(mapPack); err == nil {
		t.Fatal("receipt kept an fstest.MapFS projectionSource")
	}
}
