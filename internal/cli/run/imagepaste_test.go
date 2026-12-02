package run

import (
	"bytes"
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/clipimage"
)

func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPrepareImagePasteDisclosures(t *testing.T) {
	if !hasPasteProxy {
		t.Skip("paste arm is Linux-only until darwin proxy port")
	}
	env := func(kv map[string]string) func(string) string {
		return func(k string) string { return kv[k] }
	}
	has := func(names ...string) func(string) (string, error) {
		m := map[string]bool{}
		for _, n := range names {
			m[n] = true
		}
		return func(n string) (string, error) {
			if m[n] {
				return "/usr/bin/" + n, nil
			}
			return "", errors.New("not found")
		}
	}

	cases := []struct {
		name       string
		enabled    bool
		reader     clipimage.Reader
		wantActive bool
		wantSub    string
	}{
		{
			name:       "disabled by user config",
			enabled:    false,
			reader:     clipimage.Reader{GOOS: "linux", Getenv: env(map[string]string{"WAYLAND_DISPLAY": "w-0"}), LookPath: has("wl-paste")},
			wantActive: false,
			wantSub:    "image paste: off — disabled by image_paste = false in user config; run yolo config set --user image_paste true to re-enable",
		},
		{
			name:       "no graphical session",
			enabled:    true,
			reader:     clipimage.Reader{GOOS: "linux", Getenv: env(nil), LookPath: has("wl-paste")},
			wantActive: false,
			wantSub:    "image paste: off — no graphical session (DISPLAY and WAYLAND_DISPLAY unset)",
		},
		{
			name:       "no clipboard reader installed",
			enabled:    true,
			reader:     clipimage.Reader{GOOS: "linux", Getenv: env(map[string]string{"DISPLAY": ":0"}), LookPath: has()},
			wantActive: false,
			wantSub:    "image paste: off — no clipboard reader on this host; install wl-clipboard (wl-paste) or xclip",
		},
		{
			name:       "active with wl-paste",
			enabled:    true,
			reader:     clipimage.Reader{GOOS: "linux", Getenv: env(map[string]string{"WAYLAND_DISPLAY": "w-0"}), LookPath: has("wl-paste")},
			wantActive: true,
			wantSub:    "image paste: Ctrl+V with an image on the host clipboard saves it to .yolo/paste/ and types its path (wl-paste)",
		},
		{
			name:       "darwin active with osascript",
			enabled:    true,
			reader:     clipimage.Reader{GOOS: "darwin", Getenv: env(nil), LookPath: has("osascript")},
			wantActive: true,
			wantSub:    "image paste: Ctrl+V with an image on the host clipboard saves it to .yolo/paste/ and types its path (osascript)",
		},
		{
			name:       "darwin missing osascript",
			enabled:    true,
			reader:     clipimage.Reader{GOOS: "darwin", Getenv: env(nil), LookPath: has()},
			wantActive: false,
			wantSub:    "image paste: off — no clipboard reader on this host (osascript is not on PATH); add /usr/bin to PATH",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			o := &Options{
				Workspace:        t.TempDir(),
				Stderr:           &stderr,
				ImagePasteConfig: func() bool { return tc.enabled },
				ImagePasteReader: func() clipimage.Reader { return tc.reader },
			}
			s := o.prepareImagePaste(o.pr(&stderr), jailWorkspace)
			if (s != nil) != tc.wantActive {
				t.Fatalf("active = %v, want %v (stderr=%q)", s != nil, tc.wantActive, stderr.String())
			}
			if (o.onImagePaste != nil) != tc.wantActive {
				t.Fatalf("onImagePaste set = %v, want %v", o.onImagePaste != nil, tc.wantActive)
			}
			if !strings.Contains(stderr.String(), tc.wantSub) {
				t.Errorf("disclosure = %q, want substring %q", stderr.String(), tc.wantSub)
			}
		})
	}
}

func TestImagePasteSessionHappyPathNoImageAndRefusal(t *testing.T) {
	if !hasPasteProxy {
		t.Skip("paste arm is Linux-only until darwin proxy port")
	}
	ws := t.TempDir()
	now := time.Date(2026, 12, 2, 18, 0, 0, 0, time.UTC)
	pngBytes := testPNG(t)
	mode := "png"

	var term, launchLog bytes.Buffer
	stderr := teeLog{w: &term, log: &launchLog}
	o := &Options{
		Workspace:        ws,
		Stderr:           stderr,
		Now:              func() time.Time { return now },
		ImagePasteConfig: func() bool { return true },
		ImagePasteReader: func() clipimage.Reader {
			return clipimage.Reader{
				GOOS: "linux",
				Getenv: func(k string) string {
					if k == "WAYLAND_DISPLAY" {
						return "w-0"
					}
					return ""
				},
				LookPath: func(n string) (string, error) {
					if n == "wl-paste" {
						return "/usr/bin/wl-paste", nil
					}
					return "", errors.New("no")
				},
				Run: func(_ context.Context, _ int64, _ []byte, _ string, args ...string) ([]byte, error) {
					if len(args) > 0 && args[0] == "--list-types" {
						switch mode {
						case "png":
							return []byte("image/png\n"), nil
						case "text":
							return []byte("text/plain\n"), nil
						case "webp":
							return []byte("image/webp\n"), nil
						}
					}
					return pngBytes, nil
				},
			}
		},
	}

	out := o.pr(stderr)
	s := o.prepareImagePaste(out, jailWorkspace)
	if s == nil {
		t.Fatalf("expected active session, term=%q", term.String())
	}
	term.Reset()

	// 1. Image on clipboard -> saved to .yolo/paste/, logged to launch.log only, path returned.
	gotPath, ok := s.handlePaste()
	if !ok || !strings.HasPrefix(gotPath, "/workspace/.yolo/paste/20261202T180000Z-") || !strings.HasSuffix(gotPath, ".png") {
		t.Fatalf("handlePaste(png) = (%q, %v)", gotPath, ok)
	}
	if term.Len() != 0 {
		t.Fatalf("nothing may be printed to terminal mid-session, got %q", term.String())
	}
	if !strings.Contains(launchLog.String(), "image paste: 20261202T180000Z-") || !strings.Contains(launchLog.String(), "image/png") || !strings.Contains(launchLog.String(), "2x2") {
		t.Errorf("launch.log missing per-paste record: %q", launchLog.String())
	}
	name := filepath.Base(gotPath)
	if _, err := os.Stat(filepath.Join(clipimage.StoreDir(ws), name)); err != nil {
		t.Fatalf("saved paste file missing: %v", err)
	}

	// 2. Text only (no image) -> quietly returns false, no refusal recorded.
	mode = "text"
	if p, ok := s.handlePaste(); ok || p != "" {
		t.Fatalf("handlePaste(text) = (%q, %v), want ('', false)", p, ok)
	}

	// 3. Unsupported image type -> returns false and records refusal for end-of-session summary.
	mode = "webp"
	if p, ok := s.handlePaste(); ok || p != "" {
		t.Fatalf("handlePaste(webp) = (%q, %v), want ('', false)", p, ok)
	}

	// End-of-session summary prints count + refusal with paste-arm phrasing.
	s.reportSummary(out)
	summary := term.String()
	for _, want := range []string{
		"image paste: 1 image pasted into .yolo/paste/ this session",
		"image/webp",
		"paste again",
	} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary = %q, want substring %q", summary, want)
		}
	}
}

func TestReapWorkspacePastesSweepsExpiredFiles(t *testing.T) {
	ws := t.TempDir()
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	oldTime := now.Add(-clipimage.MaxAge - time.Hour)
	oldName, err := clipimage.Save(ws, []byte("old"), oldTime, bytes.NewReader([]byte{1, 2, 3, 4}))
	if err != nil {
		t.Fatal(err)
	}
	freshName, err := clipimage.Save(ws, []byte("new"), now, bytes.NewReader([]byte{5, 6, 7, 8}))
	if err != nil {
		t.Fatal(err)
	}
	o := &Options{Workspace: ws, Now: func() time.Time { return now }}
	o.reapWorkspacePastes(nil)
	if _, err := os.Stat(filepath.Join(clipimage.StoreDir(ws), oldName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired paste %s was not removed: %v", oldName, err)
	}
	if _, err := os.Stat(filepath.Join(clipimage.StoreDir(ws), freshName)); err != nil {
		t.Fatalf("fresh paste %s was removed: %v", freshName, err)
	}
}

// TestBothLaunchAndAttachWireImagePaste pins the call sites in run.go so deleting either
// prepareImagePaste or reportSummary fails at unit time.
func TestBothLaunchAndAttachWireImagePaste(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "run.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, fnName := range []string{"runContainer", "attachExisting"} {
		var body *ast.BlockStmt
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if ok && fd.Name.Name == fnName {
				body = fd.Body
				break
			}
		}
		if body == nil {
			t.Fatalf("%s not found in run.go", fnName)
		}
		pos := map[string]token.Pos{}
		ast.Inspect(body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			var name string
			switch fun := call.Fun.(type) {
			case *ast.Ident:
				name = fun.Name
			case *ast.SelectorExpr:
				name = fun.Sel.Name
			}
			switch name {
			case "prepareImagePaste", "runArmedSession", "reportSummary":
				if _, seen := pos[name]; !seen {
					pos[name] = call.Pos()
				}
			}
			return true
		})
		for _, need := range []string{"prepareImagePaste", "runArmedSession", "reportSummary"} {
			if pos[need] == token.NoPos {
				t.Errorf("%s does not call %s", fnName, need)
			}
		}
		if pos["prepareImagePaste"] >= pos["runArmedSession"] || pos["runArmedSession"] >= pos["reportSummary"] {
			t.Errorf("%s call order wrong: prepareImagePaste < runArmedSession < reportSummary required", fnName)
		}
	}
}

// TestMacosUserLaunchWiresImagePaste pins the macos-user call site in run.go so deleting
// prepareImagePaste, SetImagePaste, or reportSummary around MacosUserRun fails at unit time.
func TestMacosUserLaunchWiresImagePaste(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "run.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var body *ast.BlockStmt
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if ok && fd.Name.Name == "Run" {
			body = fd.Body
			break
		}
	}
	if body == nil {
		t.Fatal("Run not found in run.go")
	}
	pos := map[string]token.Pos{}
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		switch sel.Sel.Name {
		case "prepareImagePaste", "SetImagePaste", "MacosUserRun", "reportSummary":
			if _, seen := pos[sel.Sel.Name]; !seen {
				pos[sel.Sel.Name] = call.Pos()
			}
		}
		return true
	})
	for _, need := range []string{"prepareImagePaste", "SetImagePaste", "MacosUserRun", "reportSummary"} {
		if pos[need] == token.NoPos {
			t.Errorf("Run macos-user path does not call %s", need)
		}
	}
	if pos["prepareImagePaste"] >= pos["SetImagePaste"] ||
		pos["SetImagePaste"] >= pos["MacosUserRun"] ||
		pos["MacosUserRun"] >= pos["reportSummary"] {
		t.Errorf("Run macos-user call order wrong: prepareImagePaste < SetImagePaste < MacosUserRun < reportSummary required")
	}
}
