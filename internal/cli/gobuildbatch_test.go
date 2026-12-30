package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseGoBuildCommand(t *testing.T) {
	cases := []struct {
		name  string
		build string
		ok    bool
		want  goBuildSpec
	}{
		{name: "plain package", build: "go build ./cmd/tillr-item", ok: true,
			want: goBuildSpec{ModuleRoot: ".", Pkg: "./cmd/tillr-item", OutBase: "tillr-item"}},
		{name: "explicit -o", build: "go build -o bin/x ./cmd/x", ok: true,
			want: goBuildSpec{ModuleRoot: ".", Pkg: "./cmd/x", OutPath: "bin/x", OutBase: "x"}},
		{name: "-o= form", build: "go build -o=bin/x ./cmd/x", ok: true,
			want: goBuildSpec{ModuleRoot: ".", Pkg: "./cmd/x", OutPath: "bin/x", OutBase: "x"}},
		{name: "double-dash long flag", build: "go build --o bin/x ./cmd/x", ok: true,
			want: goBuildSpec{ModuleRoot: ".", Pkg: "./cmd/x", OutPath: "bin/x", OutBase: "x"}},
		{name: "cd prefix", build: "cd sub/mod && go build -o out ./cmd/a", ok: true,
			want: goBuildSpec{ModuleRoot: "sub/mod", Pkg: "./cmd/a", OutPath: "out", OutBase: "a"}},
		{name: "-C module dir", build: "go build -C sub/mod -o out ./cmd/a", ok: true,
			want: goBuildSpec{ModuleRoot: "sub/mod", Pkg: "./cmd/a", OutPath: "out", OutBase: "a"}},
		{name: "-C= module dir", build: "go build -C=sub/mod ./cmd/a", ok: true,
			want: goBuildSpec{ModuleRoot: "sub/mod", Pkg: "./cmd/a", OutBase: "a"}},
		{name: "go -C before build", build: "go -C sub/mod build -o out ./cmd/a", ok: true,
			want: goBuildSpec{ModuleRoot: "sub/mod", Pkg: "./cmd/a", OutPath: "out", OutBase: "a"}},
		{name: "go -C= before build", build: "go -C=sub/mod build ./cmd/a", ok: true,
			want: goBuildSpec{ModuleRoot: "sub/mod", Pkg: "./cmd/a", OutBase: "a"}},
		{name: "go -C before build with env and flags", build: "CGO_ENABLED=0 go -C tillr-drain build -trimpath -ldflags='-s -w' -o ../.bin/tillr-drain ./cmd/tillr-drain", ok: true,
			want: goBuildSpec{ModuleRoot: "tillr-drain", Env: []string{"CGO_ENABLED=0"}, Flags: []string{"-trimpath", "-ldflags=-s -w"}, Pkg: "./cmd/tillr-drain", OutPath: "../.bin/tillr-drain", OutBase: "tillr-drain"}},
		{name: "cd and go -C before build rejected", build: "cd sub && go -C sub2 build ./cmd/a", ok: false},
		{name: "duplicate -C before and after build rejected", build: "go -C sub build -C sub2 ./cmd/a", ok: false},
		{name: "duplicate -C before build rejected", build: "go -C sub -C sub2 build ./cmd/a", ok: false},
		{name: "go -C absolute before build rejected", build: "go -C /abs build ./cmd/a", ok: false},
		{name: "go -C parent escape before build rejected", build: "go -C ../x build ./cmd/a", ok: false},
		{name: "go -C= empty before build rejected", build: "go -C= build ./cmd/a", ok: false},
		{name: "go -C expansion before build rejected", build: `go -C "$DIR" build ./cmd/a`, ok: false},
		{name: "go -C missing dir before build rejected", build: "go -C build ./cmd/a", ok: false},
		{name: "cd and -C both rejected", build: "cd sub && go build -C sub2 ./cmd/a", ok: false},
		{name: "-C not first rejected", build: "go build -trimpath -C sub ./cmd/a", ok: false},
		{name: "-C absolute rejected", build: "go build -C /abs ./cmd/a", ok: false},
		{name: "cd parent escape rejected", build: "cd ../x && go build ./cmd/a", ok: false},
		{name: "second && rejected", build: "cd a && cd b && go build ./cmd/a", ok: false},
		{name: "env assignments sorted", build: "CGO_ENABLED=0 GOARCH=amd64 go build ./cmd/a", ok: true,
			want: goBuildSpec{ModuleRoot: ".", Env: []string{"CGO_ENABLED=0", "GOARCH=amd64"}, Pkg: "./cmd/a", OutBase: "a"}},
		{name: "quoted env value", build: `CGO_CFLAGS="-I inc" go build ./cmd/a`, ok: true,
			want: goBuildSpec{ModuleRoot: ".", Env: []string{"CGO_CFLAGS=-I inc"}, Pkg: "./cmd/a", OutBase: "a"}},
		{name: "duplicate env rejected", build: "CGO_ENABLED=0 CGO_ENABLED=1 go build ./cmd/a", ok: false},
		{name: "HOME env rejected", build: "HOME=/x go build ./cmd/a", ok: false},
		{name: "GOFLAGS env rejected", build: "GOFLAGS=-n go build ./cmd/a", ok: false},
		{name: "GOENV env rejected", build: "GOENV=/x go build ./cmd/a", ok: false},
		{name: "GO111MODULE=off rejected", build: "GO111MODULE=off go build ./cmd/a", ok: false},
		{name: "GO111MODULE=on accepted", build: "GO111MODULE=on go build ./cmd/a", ok: true,
			want: goBuildSpec{ModuleRoot: ".", Env: []string{"GO111MODULE=on"}, Pkg: "./cmd/a", OutBase: "a"}},
		{name: "GOOS=windows rejected", build: "GOOS=windows go build ./cmd/a", ok: false},
		{name: "GOOS=linux accepted", build: "GOOS=linux go build ./cmd/a", ok: true,
			want: goBuildSpec{ModuleRoot: ".", Env: []string{"GOOS=linux"}, Pkg: "./cmd/a", OutBase: "a"}},
		{name: "wrong verb rejected", build: "go test ./cmd/a", ok: false},
		{name: "bool flags canonical", build: "go build -race -trimpath=true -buildvcs=false ./cmd/a", ok: true,
			want: goBuildSpec{ModuleRoot: ".", Flags: []string{"-race", "-trimpath", "-buildvcs=false"}, Pkg: "./cmd/a", OutBase: "a"}},
		{name: "buildvcs auto", build: "go build -buildvcs=auto ./cmd/a", ok: true,
			want: goBuildSpec{ModuleRoot: ".", Flags: []string{"-buildvcs=auto"}, Pkg: "./cmd/a", OutBase: "a"}},
		{name: "value flags preserved in order", build: "go build -ldflags=-s -gcflags '-N -l' -tags netgo ./cmd/a", ok: true,
			want: goBuildSpec{ModuleRoot: ".", Flags: []string{"-ldflags=-s", "-gcflags=-N -l", "-tags=netgo"}, Pkg: "./cmd/a", OutBase: "a"}},
		{name: "buildmode exe accepted", build: "go build -buildmode exe ./cmd/a", ok: true,
			want: goBuildSpec{ModuleRoot: ".", Flags: []string{"-buildmode=exe"}, Pkg: "./cmd/a", OutBase: "a"}},
		{name: "buildmode pie accepted", build: "go build -buildmode=pie ./cmd/a", ok: true,
			want: goBuildSpec{ModuleRoot: ".", Flags: []string{"-buildmode=pie"}, Pkg: "./cmd/a", OutBase: "a"}},
		{name: "buildmode c-archive rejected", build: "go build -buildmode=c-archive ./cmd/a", ok: false},
		{name: "buildmode shared rejected", build: "go build -buildmode=shared ./cmd/a", ok: false},
		{name: "-n rejected", build: "go build -n ./cmd/a", ok: false},
		{name: "--n rejected", build: "go build --n ./cmd/a", ok: false},
		{name: "-n=true rejected", build: "go build -n=true ./cmd/a", ok: false},
		{name: "-n=false rejected", build: "go build -n=false ./cmd/a", ok: false},
		{name: "-i rejected", build: "go build -i ./cmd/a", ok: false},
		{name: "-json rejected", build: "go build -json ./cmd/a", ok: false},
		{name: "-toolexec rejected", build: "go build -toolexec x ./cmd/a", ok: false},
		{name: "-overlay rejected", build: "go build -overlay o.json ./cmd/a", ok: false},
		{name: "unknown flag rejected", build: "go build -frob ./cmd/a", ok: false},
		{name: "bool with bad value rejected", build: "go build -race=maybe ./cmd/a", ok: false},
		{name: "empty -o rejected", build: "go build -o= ./cmd/a", ok: false},
		{name: "trailing slash -o rejected", build: "go build -o bin/ ./cmd/a", ok: false},
		{name: "duplicate -o rejected", build: "go build -o a -o b ./cmd/a", ok: false},
		{name: "double-dash end flags", build: "go build -- ./cmd/a", ok: true,
			want: goBuildSpec{ModuleRoot: ".", Pkg: "./cmd/a", OutBase: "a"}},
		{name: "no package rejected", build: "go build", ok: false},
		{name: "implicit dot rejected", build: "go build -o x", ok: false},
		{name: "two packages rejected", build: "go build ./cmd/a ./cmd/b", ok: false},
		{name: "go file rejected", build: "go build ./cmd/a/main.go", ok: false},
		{name: "wildcard rejected", build: "go build ./cmd/...", ok: false},
		{name: "quoted wildcard rejected", build: "go build './cmd/*'", ok: false},
		{name: "root package rejected", build: "go build .", ok: false},
		{name: "absolute package rejected", build: "go build /abs/cmd/a", ok: false},
		{name: "parent package rejected", build: "go build ../cmd/a", ok: false},
		{name: "single segment version rejected", build: "go build ./v2", ok: false},
		{name: "version package uses parent name", build: "go build ./cmd/tool/v2", ok: true,
			want: goBuildSpec{ModuleRoot: ".", Pkg: "./cmd/tool/v2", OutBase: "tool"}},
		{name: "version v1 keeps its name", build: "go build ./cmd/tool/v1", ok: true,
			want: goBuildSpec{ModuleRoot: ".", Pkg: "./cmd/tool/v1", OutBase: "v1"}},
		{name: "pipe rejected", build: "go build ./cmd/a | cat", ok: false},
		{name: "semicolon rejected", build: "go build ./cmd/a; rm -rf x", ok: false},
		{name: "single ampersand rejected", build: "go build ./cmd/a & x", ok: false},
		{name: "redirect rejected", build: "go build ./cmd/a > log", ok: false},
		{name: "backtick rejected", build: "go build `x` ./cmd/a", ok: false},
		{name: "command substitution rejected", build: "go build ./cmd/$(x)", ok: false},
		{name: "backtick in double quotes rejected", build: "go build -o \"`x`\" ./cmd/a", ok: false},
		{name: "dollar in double quotes rejected", build: "go build -tags \"$X\" ./cmd/a", ok: false},
		{name: "newline rejected", build: "go build ./cmd/a\nrm x", ok: false},
		{name: "comment rejected", build: "go build ./cmd/a # x", ok: false},
		{name: "glob rejected", build: "go build ./cmd/a*", ok: false},
		{name: "unterminated quote rejected", build: "go build -tags 'x ./cmd/a", ok: false},
		{name: "home -o accepted for plain parse", build: `go build -o "$HOME/.local/bin/x" ./cmd/x`, ok: true,
			want: goBuildSpec{ModuleRoot: ".", Pkg: "./cmd/x", OutPath: "$HOME/.local/bin/x", OutBase: "x"}},
		{name: "unquoted brace home rejected", build: "go build -o ${HOME}/bin/x ./cmd/x", ok: false},
		{name: "quoted brace home accepted for plain parse", build: `go build -o "${HOME}/bin/x" ./cmd/x`, ok: true,
			want: goBuildSpec{ModuleRoot: ".", Pkg: "./cmd/x", OutPath: "${HOME}/bin/x", OutBase: "x"}},
		{name: "tilde -o accepted", build: "go build -o ~/bin/x ./cmd/x", ok: true,
			want: goBuildSpec{ModuleRoot: ".", Pkg: "./cmd/x", OutPath: "~/bin/x", OutBase: "x"}},
		{name: "expansion in -o middle rejected", build: `go build -o "$HOME/a/$X" ./cmd/x`, ok: false},
		{name: "unquoted dollar elsewhere rejected", build: "go build -o x $Y ./cmd/x", ok: false},
		{name: "single quotes keep dollar literal", build: "go build -tags '$X' ./cmd/x", ok: true,
			want: goBuildSpec{ModuleRoot: ".", Flags: []string{"-tags=$X"}, Pkg: "./cmd/x", OutBase: "x"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseGoBuildCommand(tc.build)
			if ok != tc.ok {
				t.Fatalf("parseGoBuildCommand(%q) ok = %v, want %v (spec %+v)", tc.build, ok, tc.ok, got)
			}
			if !ok {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("parseGoBuildCommand(%q) = %+v, want %+v", tc.build, got, tc.want)
			}
		})
	}
}

func TestDefaultGoExecName(t *testing.T) {
	cases := []struct {
		pkg string
		ok  bool
		out string
	}{
		{"./cmd/tillr-item", true, "tillr-item"},
		{"./cmd/tool/v2", true, "tool"},
		{"./cmd/tool/v10", true, "tool"},
		{"./cmd/tool/v1", true, "v1"},
		{"./cmd/tool/v0", true, "v0"},
		{"./cmd/tool/v02", true, "v02"},
		{"./cmd/v2", true, "cmd"},
		{"./v2", false, ""},
		{"./v10", false, ""},
		{"./", false, ""},
		{".", false, ""},
		{"./cmd/a/main.go", false, ""},
		{"./cmd/...", false, ""},
		{"../cmd/a", false, ""},
		{"cmd/a", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.pkg, func(t *testing.T) {
			got, ok := defaultGoExecName(tc.pkg)
			if ok != tc.ok || got != tc.out {
				t.Fatalf("defaultGoExecName(%q) = (%q, %v), want (%q, %v)", tc.pkg, got, ok, tc.out, tc.ok)
			}
		})
	}
}

func TestValidateBatchOutputTarget(t *testing.T) {
	excludeBin := func(rel string) bool { return rel == "bin" }
	cases := []struct {
		name     string
		spec     goBuildSpec
		kind     string
		produces []string
		excluded func(string) bool
		want     string
		ok       bool
	}{
		{name: "pack-tree explicit relative", spec: goBuildSpec{ModuleRoot: ".", OutPath: "out/x", OutBase: "x"},
			kind: goBuildKindPackTree, want: "out/x", ok: true},
		{name: "pack-tree omitted -o uses outBase", spec: goBuildSpec{ModuleRoot: "mod", OutBase: "x"},
			kind: goBuildKindPackTree, want: "mod/x", ok: true},
		{name: "pack-tree module-relative -o", spec: goBuildSpec{ModuleRoot: "mod", OutPath: "run", OutBase: "x"},
			kind: goBuildKindPackTree, want: "mod/run", ok: true},
		{name: "pack-tree escape rejected", spec: goBuildSpec{ModuleRoot: "mod", OutPath: "../../x", OutBase: "x"},
			kind: goBuildKindPackTree, ok: false},
		{name: "pack-tree dot rejected", spec: goBuildSpec{ModuleRoot: ".", OutPath: ".", OutBase: "x"},
			kind: goBuildKindPackTree, ok: false},
		{name: "pack-tree absolute rejected", spec: goBuildSpec{ModuleRoot: ".", OutPath: "/tmp/x", OutBase: "x"},
			kind: goBuildKindPackTree, ok: false},
		{name: "pack-tree home rejected", spec: goBuildSpec{ModuleRoot: ".", OutPath: "$HOME/x", OutBase: "x"},
			kind: goBuildKindPackTree, ok: false},
		{name: "pack-tree existing dir -o bin rejected", spec: goBuildSpec{ModuleRoot: ".", OutPath: "bin", OutBase: "x"},
			kind: goBuildKindPackTree, excluded: excludeBin, ok: false},
		{name: "pack-tree omitted -o existing dir rejected", spec: goBuildSpec{ModuleRoot: ".", OutBase: "bin"},
			kind: goBuildKindPackTree, excluded: excludeBin, ok: false},
		{name: "pack-tree non-dir target accepted", spec: goBuildSpec{ModuleRoot: ".", OutPath: "run", OutBase: "x"},
			kind: goBuildKindPackTree, excluded: excludeBin, want: "run", ok: true},
		{name: "plain produces exact match", spec: goBuildSpec{ModuleRoot: ".", OutPath: "$HOME/.local/bin/tool", OutBase: "tool"},
			kind: goBuildKindPlainSource, produces: []string{".local/bin/tool"}, want: ".local/bin/tool", ok: true},
		{name: "plain braces form", spec: goBuildSpec{ModuleRoot: ".", OutPath: "${HOME}/.local/bin/tool", OutBase: "tool"},
			kind: goBuildKindPlainSource, produces: []string{".local/bin/tool"}, want: ".local/bin/tool", ok: true},
		{name: "plain tilde form", spec: goBuildSpec{ModuleRoot: ".", OutPath: "~/.local/bin/tool", OutBase: "tool"},
			kind: goBuildKindPlainSource, produces: []string{".local/bin/tool"}, want: ".local/bin/tool", ok: true},
		{name: "plain multi produces rejected", spec: goBuildSpec{ModuleRoot: ".", OutPath: "$HOME/a", OutBase: "a"},
			kind: goBuildKindPlainSource, produces: []string{"a", "b"}, ok: false},
		{name: "plain mismatched produces rejected", spec: goBuildSpec{ModuleRoot: ".", OutPath: "$HOME/a", OutBase: "a"},
			kind: goBuildKindPlainSource, produces: []string{"b"}, ok: false},
		{name: "plain relative -o rejected", spec: goBuildSpec{ModuleRoot: ".", OutPath: "a", OutBase: "a"},
			kind: goBuildKindPlainSource, produces: []string{"a"}, ok: false},
		{name: "plain omitted -o rejected", spec: goBuildSpec{ModuleRoot: ".", OutBase: "a"},
			kind: goBuildKindPlainSource, produces: []string{"a"}, ok: false},
		{name: "plain escaping home rejected", spec: goBuildSpec{ModuleRoot: ".", OutPath: "$HOME/../x", OutBase: "x"},
			kind: goBuildKindPlainSource, produces: []string{"x"}, ok: false},
		{name: "unknown kind rejected", spec: goBuildSpec{ModuleRoot: ".", OutPath: "x", OutBase: "x"},
			kind: "other", ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := validateBatchOutputTarget(tc.spec, tc.kind, tc.produces, tc.excluded)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("validateBatchOutputTarget = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}

// writeTestTree creates the files under root; a path ending in "/" creates a directory.
func writeTestTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, rel)
		if strings.HasSuffix(rel, "/") {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestIsMainPackage(t *testing.T) {
	cases := []struct {
		name    string
		files   map[string]string
		symlink [2]string // link path, target path (both relative to root)
		pkg     string
		want    bool
	}{
		{name: "ordinary main", files: map[string]string{"cmd/a/main.go": "package main\n"}, pkg: "./cmd/a", want: true},
		{name: "main with test file ignored", files: map[string]string{"cmd/a/main.go": "package main\n", "cmd/a/x_test.go": "package other\n"}, pkg: "./cmd/a", want: true},
		{name: "library package rejected", files: map[string]string{"internal/lib/lib.go": "package lib\n"}, pkg: "./internal/lib", want: false},
		{name: "mixed clauses rejected", files: map[string]string{"cmd/a/a.go": "package main\n", "cmd/a/b_linux.go": "//go:build linux\n\npackage other\n"}, pkg: "./cmd/a", want: false},
		{name: "no sources rejected", files: map[string]string{"cmd/a/": ""}, pkg: "./cmd/a", want: false},
		{name: "only test files rejected", files: map[string]string{"cmd/a/a_test.go": "package main\n"}, pkg: "./cmd/a", want: false},
		{name: "unparsable rejected", files: map[string]string{"cmd/a/main.go": "not go code\n"}, pkg: "./cmd/a", want: false},
		{name: "missing package rejected", files: map[string]string{}, pkg: "./cmd/a", want: false},
		{name: "symlinked source rejected", files: map[string]string{"real/main.go": "package main\n", "cmd/a/": ""},
			symlink: [2]string{"cmd/a/main.go", "real/main.go"}, pkg: "./cmd/a", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			writeTestTree(t, root, tc.files)
			if tc.symlink[0] != "" {
				if err := os.Symlink(filepath.Join(root, tc.symlink[1]), filepath.Join(root, tc.symlink[0])); err != nil {
					t.Fatal(err)
				}
			}
			if got := isMainPackage(root, ".", tc.pkg); got != tc.want {
				t.Fatalf("isMainPackage(%q) = %v, want %v", tc.pkg, got, tc.want)
			}
		})
	}
	t.Run("package is resolved under the module root", func(t *testing.T) {
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		writeTestTree(t, root, map[string]string{"sub/cmd/a/main.go": "package main\n", "cmd/a/lib.go": "package lib\n"})
		if !isMainPackage(root, "sub", "./cmd/a") {
			t.Fatal("main package under the module root should be proven")
		}
		if isMainPackage(root, ".", "./cmd/a") {
			t.Fatal("the root-level package with the same path is a library and must not be proven")
		}
	})
}

func TestOutputTargetExcludedAndGoMod(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTestTree(t, root, map[string]string{
		"go.mod":            "module x\n",
		"bin/":              "",
		"file":              "x",
		"cmd/a/main.go":     "package main\n",
		"nested/go.mod":     "module x/nested\n",
		"nested/cmd/b/x.go": "package main\n",
	})
	if !outputTargetExcluded(root, "bin") {
		t.Fatal("existing directory target should be excluded")
	}
	if outputTargetExcluded(root, "new-file") {
		t.Fatal("missing destination should be a valid new file target")
	}
	if !outputTargetExcluded(root, "file/child") {
		t.Fatal("parent that is a regular file should be excluded")
	}
	if !hasGoModBoundary(root, ".", "./cmd/a") {
		t.Fatal("root go.mod with clean package should pass")
	}
	if hasGoModBoundary(root, "bin", "./cmd/b") {
		t.Fatal("module root without go.mod should fail")
	}
	if hasGoModBoundary(root, ".", "./nested/cmd/b") {
		t.Fatal("nested go.mod along pkg path should exclude")
	}
}

func goCand(idx int, pack, base, lock string) goBuildCandidate {
	return goBuildCandidate{
		Index: idx, Kind: goBuildKindPackTree, Pack: pack, Source: "s", Revision: "r",
		Platform: "linux", Runtime: "rt", LockPath: lock, Parsed: true,
		Spec: goBuildSpec{ModuleRoot: ".", Pkg: "./cmd/" + base, OutBase: base},
	}
}

func allowAll() goBuildChecks {
	return goBuildChecks{
		HasGoMod:       func(string, string, string) bool { return true },
		IsMainPackage:  func(string, string, string) bool { return true },
		OutputExcluded: func(string, string) bool { return false },
	}
}

func unitMembers(units []goBuildUnit) [][]int {
	var out [][]int
	for _, u := range units {
		var ids []int
		for _, m := range u.Members {
			ids = append(ids, m.Index)
		}
		out = append(out, ids)
	}
	return out
}

func TestPlanGoBuildBatches(t *testing.T) {
	t.Run("groups compatible members in first-member order", func(t *testing.T) {
		a := goCand(0, "p", "a", "l-a")
		b := goCand(1, "p", "b", "l-b")
		c := goCand(2, "p", "c", "l-c")
		units := planGoBuildBatches([]goBuildCandidate{a, b, c}, allowAll())
		if len(units) != 1 || !units[0].Batch || !reflect.DeepEqual(unitMembers(units), [][]int{{0, 1, 2}}) {
			t.Fatalf("units = %v", unitMembers(units))
		}
	})
	t.Run("singletons stay per-program", func(t *testing.T) {
		units := planGoBuildBatches([]goBuildCandidate{goCand(0, "p", "a", "l-a")}, allowAll())
		if len(units) != 1 || units[0].Batch {
			t.Fatalf("singleton should be a non-batch unit: %+v", units)
		}
	})
	t.Run("canonical key splits", func(t *testing.T) {
		base := goCand(0, "p", "a", "l-a")
		mutate := []func(*goBuildCandidate){
			func(c *goBuildCandidate) { c.Pack = "other" },
			func(c *goBuildCandidate) { c.Source = "other" },
			func(c *goBuildCandidate) { c.Revision = "other" },
			func(c *goBuildCandidate) { c.Platform = "darwin" },
			func(c *goBuildCandidate) { c.Runtime = "other" },
			func(c *goBuildCandidate) { c.SealPacks = "other" },
			func(c *goBuildCandidate) { c.NodeFloor = "18" },
		}
		for i, m := range mutate {
			other := goCand(1, "p", "b", "l-b")
			m(&other)
			units := planGoBuildBatches([]goBuildCandidate{base, other}, allowAll())
			if len(units) != 2 || units[0].Batch || units[1].Batch {
				t.Fatalf("mutation %d should split the batch: %v", i, unitMembers(units))
			}
		}
	})
	t.Run("different modules env flags and outBase share one batch", func(t *testing.T) {
		a := goCand(0, "p", "a", "l-a")
		b := goCand(1, "p", "b", "l-b")
		b.Spec.ModuleRoot = "sub"
		b.Spec.Env = []string{"CGO_ENABLED=1"}
		b.Spec.Flags = []string{"-race"}
		c := goCand(2, "p", "a", "l-c")
		c.Spec.Pkg = "./cmd/a/v2"
		units := planGoBuildBatches([]goBuildCandidate{a, b, c}, allowAll())
		if len(units) != 1 || !units[0].Batch || !reflect.DeepEqual(unitMembers(units), [][]int{{0, 1, 2}}) {
			t.Fatalf("expected one combined batch, got %v", unitMembers(units))
		}
	})
	t.Run("build caches excluded", func(t *testing.T) {
		a := goCand(0, "p", "a", "l-a")
		b := goCand(1, "p", "b", "l-b")
		b.BuildCaches = 1
		units := planGoBuildBatches([]goBuildCandidate{a, b}, allowAll())
		if len(units) != 2 || units[0].Batch || units[1].Batch {
			t.Fatalf("build_caches member must stay per-program: %v", unitMembers(units))
		}
	})
	t.Run("unparsed members stay per-program", func(t *testing.T) {
		a := goCand(0, "p", "a", "l-a")
		b := goCand(1, "p", "b", "l-b")
		b.Parsed = false
		units := planGoBuildBatches([]goBuildCandidate{a, b}, allowAll())
		if len(units) != 2 || units[0].Batch {
			t.Fatalf("unparsed member must stay per-program: %v", unitMembers(units))
		}
	})
	t.Run("nested go.mod excluded through hasGoMod", func(t *testing.T) {
		a := goCand(0, "p", "a", "l-a")
		b := goCand(1, "p", "b", "l-b")
		checks := allowAll()
		checks.HasGoMod = func(_, _, pkg string) bool { return pkg != "./cmd/b" }
		units := planGoBuildBatches([]goBuildCandidate{a, b}, checks)
		if len(units) != 2 || units[0].Batch {
			t.Fatalf("excluded member should dissolve the batch: %v", unitMembers(units))
		}
	})
	t.Run("non-main excluded through isMainPackage", func(t *testing.T) {
		a := goCand(0, "p", "a", "l-a")
		b := goCand(1, "p", "b", "l-b")
		checks := allowAll()
		checks.IsMainPackage = func(_, _, pkg string) bool { return pkg != "./cmd/b" }
		units := planGoBuildBatches([]goBuildCandidate{a, b}, checks)
		if len(units) != 2 || units[0].Batch {
			t.Fatalf("non-main member should dissolve the batch: %v", unitMembers(units))
		}
	})
	t.Run("existing directory output excluded", func(t *testing.T) {
		a := goCand(0, "p", "a", "l-a")
		b := goCand(1, "p", "b", "l-b")
		b.Spec.OutPath = "bin"
		checks := allowAll()
		checks.OutputExcluded = func(_, rel string) bool { return rel == "bin" }
		units := planGoBuildBatches([]goBuildCandidate{a, b}, checks)
		if len(units) != 2 || units[0].Batch {
			t.Fatalf("directory output should dissolve the batch: %v", unitMembers(units))
		}
	})
	t.Run("plain-source skips pack-tree source guards", func(t *testing.T) {
		a := goCand(0, "p", "a", "l-a")
		a.Kind = goBuildKindPlainSource
		a.Spec.OutPath = "$HOME/.local/bin/a"
		a.Produces = []string{".local/bin/a"}
		b := goCand(1, "p", "b", "l-b")
		b.Kind = goBuildKindPlainSource
		b.Spec.OutPath = "$HOME/.local/bin/b"
		b.Produces = []string{".local/bin/b"}
		checks := goBuildChecks{}
		units := planGoBuildBatches([]goBuildCandidate{a, b}, checks)
		if len(units) != 1 || !units[0].Batch {
			t.Fatalf("plain-source members should batch without source checks: %v", unitMembers(units))
		}
	})
	t.Run("duplicate lock paths partitioned", func(t *testing.T) {
		a := goCand(0, "p", "a", "same")
		b := goCand(1, "p", "b", "same")
		units := planGoBuildBatches([]goBuildCandidate{a, b}, allowAll())
		if len(units) != 2 || units[0].Batch {
			t.Fatalf("duplicate lock paths must not share a batch: %v", unitMembers(units))
		}
	})
}

func TestParseGoBuildCommandDotPackageAndMultiModuleBatch(t *testing.T) {
	spec, ok := parseGoBuildCommand(`go -C tillr-cli build -trimpath -ldflags='-s -w' -o ../.bin/tillr .`)
	if !ok {
		t.Fatalf("expected dot package with explicit -o to parse")
	}
	if spec.ModuleRoot != "tillr-cli" || spec.Pkg != "." || spec.OutPath != "../.bin/tillr" || spec.OutBase != "" {
		t.Fatalf("unexpected spec: %+v", spec)
	}
	if _, ok := parseGoBuildCommand(`go -C tillr-cli build -trimpath .`); ok {
		t.Fatalf("expected dot package without -o to be rejected")
	}

	root := t.TempDir()
	modDir := filepath.Join(root, "tillr-cli")
	if err := os.MkdirAll(modDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modDir, "go.mod"), []byte("module example.com/tillr-cli\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !hasGoModBoundary(root, "tillr-cli", ".") {
		t.Fatalf("expected hasGoModBoundary=true for pkg == .")
	}

	cands := []goBuildCandidate{
		{Index: 0, Kind: goBuildKindPackTree, Pack: "tillr", Source: "s", Revision: "r", Platform: "linux/amd64", LockPath: "l-0", Parsed: true,
			Spec: goBuildSpec{ModuleRoot: "tillr-cli", Pkg: ".", OutPath: "../.bin/tillr"}},
		{Index: 1, Kind: goBuildKindPackTree, Pack: "tillr", Source: "s", Revision: "r", Platform: "linux/amd64", LockPath: "l-1", Parsed: true,
			Spec: goBuildSpec{ModuleRoot: "tillr-bridge", Pkg: ".", OutPath: "../.bin/tillr-bridge"}},
		{Index: 2, Kind: goBuildKindPackTree, Pack: "tillr", Source: "s", Revision: "r", Platform: "linux/amd64", LockPath: "l-2", Parsed: true,
			Spec: goBuildSpec{ModuleRoot: "tillr-bridge", Pkg: "./adapters/flapboard", OutPath: "../.bin/tillr-bridge-flapboard", OutBase: "flapboard"}},
		{Index: 3, Kind: goBuildKindPackTree, Pack: "tillr", Source: "s", Revision: "r", Platform: "linux/amd64", LockPath: "l-3", Parsed: true,
			Spec: goBuildSpec{ModuleRoot: "tillr-bridge", Pkg: "./adapters/other", OutPath: "../.bin/tillr-bridge-other", OutBase: "other"}},
	}
	units := planGoBuildBatches(cands, allowAll())
	if len(units) != 1 || !units[0].Batch || !reflect.DeepEqual(unitMembers(units), [][]int{{0, 1, 2, 3}}) {
		t.Fatalf("expected all 4 tillr-style members in one batch, got %v", unitMembers(units))
	}

	invs, outRels := planGoBatchInvocations([]goBuildSpec{cands[0].Spec, cands[1].Spec, cands[2].Spec, cands[3].Spec})
	if len(invs) != 3 {
		t.Fatalf("expected 3 sub-invocations (2 single-file + 1 grouped subpkg), got %d: %+v", len(invs), invs)
	}
	wantRels := []string{
		".local/lib/yolo-go-batch/0/bin",
		".local/lib/yolo-go-batch/1/bin",
		".local/lib/yolo-go-batch/2/flapboard",
		".local/lib/yolo-go-batch/2/other",
	}
	if !reflect.DeepEqual(outRels, wantRels) {
		t.Fatalf("outRels = %v, want %v", outRels, wantRels)
	}
	script := renderMultiGoBatchScript(invs, "")
	if !strings.Contains(script, `cd tillr-cli && go build -trimpath -o "$_yolo_bo/0"/bin .`) ||
		!strings.Contains(script, `cd tillr-bridge && go build -trimpath -o "$_yolo_bo/2"/ ./adapters/flapboard ./adapters/other`) {
		t.Fatalf("unexpected multi-invocation script:\n%s", script)
	}
}

func TestRenderBatchGoBuildScript(t *testing.T) {
	cases := []struct {
		name string
		mr   string
		env  []string
		fl   []string
		pkgs []string
		want string
	}{
		{name: "root module", mr: ".", pkgs: []string{"./cmd/a", "./cmd/b"},
			want: `_yolo_bo="$HOME/.local/lib/yolo-go-batch" && mkdir -p "$_yolo_bo" && go build -trimpath -o "$_yolo_bo/" ./cmd/a ./cmd/b`},
		{name: "subdir module with flags and env", mr: "sub/mod", env: []string{"CGO_ENABLED=0"}, fl: []string{"-trimpath", "-ldflags=-s -w"}, pkgs: []string{"./cmd/a"},
			want: `_yolo_bo="$HOME/.local/lib/yolo-go-batch" && mkdir -p "$_yolo_bo" && cd sub/mod && CGO_ENABLED=0 go build -trimpath '-ldflags=-s -w' -o "$_yolo_bo/" ./cmd/a`},
		{name: "quoted env value and odd module dir", mr: "my dir", env: []string{"CFLAGS=-I a b"}, pkgs: []string{"./cmd/a"},
			want: `_yolo_bo="$HOME/.local/lib/yolo-go-batch" && mkdir -p "$_yolo_bo" && cd 'my dir' && CFLAGS='-I a b' go build -trimpath -o "$_yolo_bo/" ./cmd/a`},
		{name: "single quote escaped", mr: ".", fl: []string{"-tags=it's"}, pkgs: []string{"./cmd/a"},
			want: `_yolo_bo="$HOME/.local/lib/yolo-go-batch" && mkdir -p "$_yolo_bo" && go build -trimpath '-tags=it'"'"'s' -o "$_yolo_bo/" ./cmd/a`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := renderBatchGoBuildScript(tc.mr, tc.env, tc.fl, tc.pkgs, ""); got != tc.want {
				t.Fatalf("renderBatchGoBuildScript =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

func TestParseGoBuildFailurePackages(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want []string
	}{
		{name: "empty", out: "", want: nil},
		{name: "single header", out: "# example.com/m/cmd/a\ncmd/a/main.go:3:1: boom\n", want: []string{"example.com/m/cmd/a"}},
		{name: "multiple headers deduplicated in order", out: "# example.com/m/cmd/b\nx\n# example.com/m/cmd/a\ny\n# example.com/m/cmd/b\n", want: []string{"example.com/m/cmd/b", "example.com/m/cmd/a"}},
		{name: "crlf tolerated", out: "# example.com/m/cmd/a\r\nerr\r\n", want: []string{"example.com/m/cmd/a"}},
		{name: "non-header hash ignored", out: "#include <x>\nfoo # bar\n", want: nil},
		{name: "empty header ignored", out: "# \n", want: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseGoBuildFailurePackages(tc.out); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("parseGoBuildFailurePackages = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestRenderBatchGoBuildScriptTrimpath pins the default -trimpath of BGB-D3: a parsed
// batch line gets -trimpath unless the author wrote -trimpath or -trimpath=false.
func TestRenderBatchGoBuildScriptTrimpath(t *testing.T) {
	cases := []struct {
		name  string
		build string
		want  string
	}{
		{name: "no trimpath injected", build: "go build ./cmd/a",
			want: `_yolo_bo="$HOME/.local/lib/yolo-go-batch" && mkdir -p "$_yolo_bo" && go build -trimpath -o "$_yolo_bo/" ./cmd/a`},
		{name: "explicit trimpath not duplicated", build: "go build -trimpath ./cmd/a",
			want: `_yolo_bo="$HOME/.local/lib/yolo-go-batch" && mkdir -p "$_yolo_bo" && go build -trimpath -o "$_yolo_bo/" ./cmd/a`},
		{name: "trimpath=true not duplicated", build: "go build -trimpath=true ./cmd/a",
			want: `_yolo_bo="$HOME/.local/lib/yolo-go-batch" && mkdir -p "$_yolo_bo" && go build -trimpath -o "$_yolo_bo/" ./cmd/a`},
		{name: "trimpath=false respected", build: "go build -trimpath=false ./cmd/a",
			want: `_yolo_bo="$HOME/.local/lib/yolo-go-batch" && mkdir -p "$_yolo_bo" && go build -trimpath=false -o "$_yolo_bo/" ./cmd/a`},
		{name: "explicit CGO_ENABLED preserved with injected trimpath", build: "CGO_ENABLED=0 go build ./cmd/a",
			want: `_yolo_bo="$HOME/.local/lib/yolo-go-batch" && mkdir -p "$_yolo_bo" && CGO_ENABLED=0 go build -trimpath -o "$_yolo_bo/" ./cmd/a`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec, ok := parseGoBuildCommand(tc.build)
			if !ok {
				t.Fatalf("parseGoBuildCommand(%q) rejected", tc.build)
			}
			if got := renderBatchGoBuildScript(spec.ModuleRoot, spec.Env, spec.Flags, []string{spec.Pkg}, ""); got != tc.want {
				t.Fatalf("renderBatchGoBuildScript =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}
