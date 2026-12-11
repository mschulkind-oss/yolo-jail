package packdecl

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestBuildCachesTOMLAndJSONParity(t *testing.T) {
	tomlManifest := []byte(`
name = "pi-fork"

[[program]]
bin = "pi"
via = "source"
fork_of = "pi"
source = "git+https://github.com/example/pi-fork?ref=main"
build = "npm ci && npm run build"
produces = [".npm-global/bin/pi"]

  [[program.build_caches]]
  key = 'v1-node-{{ .Platform }}-{{ checksum "package-lock.json" }}'
  restore_keys = ['v1-node-{{ .Platform }}-']
  paths = ["node_modules", "packages/*/tsconfig.tsbuildinfo"]

[[files]]
into = ".pi/extensions/ext"
source = "git+https://github.com/example/ext?ref=main"
patches = "patches"
build = "npm ci && npm run build"
produces = ["dist/index.js"]

  [[files.build_caches]]
  key = 'v1-ext-{{ checksum "package-lock.json" }}'
  paths = ["node_modules"]
`)

	jsonManifest := []byte(`{
  "name": "pi-fork",
  "contributes": [
    {
      "kind": "program",
      "bin": "pi",
      "via": "source",
      "fork_of": "pi",
      "source": "git+https://github.com/example/pi-fork?ref=main",
      "build": "npm ci && npm run build",
      "produces": [".npm-global/bin/pi"],
      "build_caches": [
        {
          "key": "v1-node-{{ .Platform }}-{{ checksum \"package-lock.json\" }}",
          "restore_keys": ["v1-node-{{ .Platform }}-"],
          "paths": ["node_modules", "packages/*/tsconfig.tsbuildinfo"]
        }
      ]
    },
    {
      "kind": "files",
      "into": ".pi/extensions/ext",
      "source": "git+https://github.com/example/ext?ref=main",
      "patches": "patches",
      "build": "npm ci && npm run build",
      "produces": ["dist/index.js"],
      "build_caches": [
        {
          "key": "v1-ext-{{ checksum \"package-lock.json\" }}",
          "paths": ["node_modules"]
        }
      ]
    }
  ]
}`)

	fromTOML, problems := DecodeTOML(tomlManifest)
	if len(problems) > 0 {
		t.Fatalf("DecodeTOML problems: %v", problems)
	}
	fromJSON, problems := Decode(jsonManifest)
	if len(problems) > 0 {
		t.Fatalf("Decode JSON problems: %v", problems)
	}

	wantProg := []BuildCache{{
		Key:         `v1-node-{{ .Platform }}-{{ checksum "package-lock.json" }}`,
		RestoreKeys: []string{`v1-node-{{ .Platform }}-`},
		Paths:       []string{"node_modules", "packages/*/tsconfig.tsbuildinfo"},
	}}
	wantFiles := []BuildCache{{
		Key:   `v1-ext-{{ checksum "package-lock.json" }}`,
		Paths: []string{"node_modules"},
	}}

	if got := fromTOML.Contributions()[0].BuildCaches; !reflect.DeepEqual(got, wantProg) {
		t.Fatalf("TOML program BuildCaches = %#v, want %#v", got, wantProg)
	}
	if got := fromJSON.Contributions()[0].BuildCaches; !reflect.DeepEqual(got, wantProg) {
		t.Fatalf("JSON program BuildCaches = %#v, want %#v", got, wantProg)
	}
	if got := fromTOML.Contributions()[1].BuildCaches; !reflect.DeepEqual(got, wantFiles) {
		t.Fatalf("TOML files BuildCaches = %#v, want %#v", got, wantFiles)
	}
	if got := fromJSON.Contributions()[1].BuildCaches; !reflect.DeepEqual(got, wantFiles) {
		t.Fatalf("JSON files BuildCaches = %#v, want %#v", got, wantFiles)
	}

	encoded, err := EncodeTOML(fromJSON)
	if err != nil {
		t.Fatalf("EncodeTOML: %v", err)
	}
	redecoded, problems := DecodeTOML(encoded)
	if len(problems) > 0 {
		t.Fatalf("re-DecodeTOML problems: %v\n%s", problems, encoded)
	}
	if got := redecoded.Contributions()[0].BuildCaches; !reflect.DeepEqual(got, wantProg) {
		t.Fatalf("round-tripped program BuildCaches = %#v, want %#v", got, wantProg)
	}
}

func TestBuildCachesValidationRefusals(t *testing.T) {
	validFork := func(caches []BuildCache) Contribution {
		return Contribution{
			Kind:        KindProgram,
			Bin:         "pi",
			Via:         ViaSource,
			ForkOf:      "pi",
			Source:      "git+https://github.com/example/pi-fork?ref=main",
			Build:       "npm ci",
			Produces:    []string{".npm-global/bin/pi"},
			BuildCaches: caches,
		}
	}

	manyCaches := make([]BuildCache, MaxBuildCaches+1)
	for i := range manyCaches {
		manyCaches[i] = BuildCache{Key: fmt.Sprintf("k-%d", i), Paths: []string{fmt.Sprintf("dir-%d", i)}}
	}
	manyRestore := make([]string, MaxRestoreKeys+1)
	for i := range manyRestore {
		manyRestore[i] = fmt.Sprintf("rk-%d-", i)
	}
	manyPaths := make([]string, MaxBuildCachePaths+1)
	for i := range manyPaths {
		manyPaths[i] = fmt.Sprintf("p-%d", i)
	}

	cases := []struct {
		name string
		c    Contribution
		want string
	}{
		{
			name: "npm program without build",
			c: Contribution{
				Kind:        KindProgram,
				Bin:         "pi",
				Via:         "npm",
				Package:     "pi",
				BuildCaches: []BuildCache{{Key: "k", Paths: []string{"node_modules"}}},
			},
			want: `requires "build"`,
		},
		{
			name: "brew program without build",
			c: Contribution{
				Kind:        KindProgram,
				Bin:         "tool",
				Via:         ViaBrew,
				Formula:     "owner/tap/tool",
				BuildCaches: []BuildCache{{Key: "k", Paths: []string{"out"}}},
			},
			want: `requires "build"`,
		},
		{
			name: "static files without build",
			c: Contribution{
				Kind:        KindFiles,
				From:        "files",
				Into:        ".config/tool",
				BuildCaches: []BuildCache{{Key: "k", Paths: []string{"out"}}},
			},
			want: `requires "build"`,
		},
		{
			name: "loophole without build",
			c: Contribution{
				Kind:        KindLoophole,
				Name:        "h",
				BuildCaches: []BuildCache{{Key: "k", Paths: []string{"out"}}},
			},
			want: `requires "build"`,
		},
		{
			name: "empty build_caches slice",
			c:    validFork([]BuildCache{}),
			want: "must contain 1 to 8 entries",
		},
		{
			name: "too many build_caches entries",
			c:    validFork(manyCaches),
			want: "maximum is 8",
		},
		{
			name: "empty key",
			c:    validFork([]BuildCache{{Key: "", Paths: []string{"node_modules"}}}),
			want: "must not be empty",
		},
		{
			name: "unknown placeholder",
			c:    validFork([]BuildCache{{Key: "v1-{{ .Env }}", Paths: []string{"node_modules"}}}),
			want: "unknown placeholder",
		},
		{
			name: "too many restore_keys",
			c:    validFork([]BuildCache{{Key: "v1", RestoreKeys: manyRestore, Paths: []string{"node_modules"}}}),
			want: "maximum is 8",
		},
		{
			name: "duplicate restore_keys",
			c:    validFork([]BuildCache{{Key: "v1", RestoreKeys: []string{"v1-", "v1-"}, Paths: []string{"node_modules"}}}),
			want: "duplicate restore_key",
		},
		{
			name: "empty paths",
			c:    validFork([]BuildCache{{Key: "v1", Paths: nil}}),
			want: "must contain 1 to 32 entries",
		},
		{
			name: "too many paths",
			c:    validFork([]BuildCache{{Key: "v1", Paths: manyPaths}}),
			want: "maximum is 32",
		},
		{
			name: "duplicate path in same entry",
			c:    validFork([]BuildCache{{Key: "v1", Paths: []string{"node_modules", "node_modules"}}}),
			want: "duplicate path",
		},
		{
			name: "duplicate path across entries",
			c: validFork([]BuildCache{
				{Key: "v1", Paths: []string{"node_modules"}},
				{Key: "v2", Paths: []string{"node_modules"}},
			}),
			want: "already declared in build_caches[0]",
		},
		{
			name: "absolute path",
			c:    validFork([]BuildCache{{Key: "v1", Paths: []string{"/etc/passwd"}}}),
			want: "must be relative",
		},
		{
			name: "dotdot path",
			c:    validFork([]BuildCache{{Key: "v1", Paths: []string{"../secret"}}}),
			want: `must not contain ".."`,
		},
		{
			name: "git path",
			c:    validFork([]BuildCache{{Key: "v1", Paths: []string{".git/objects"}}}),
			want: "must not target .git",
		},
		{
			name: "backslash path",
			c:    validFork([]BuildCache{{Key: "v1", Paths: []string{`a\b`}}}),
			want: "not backslashes",
		},
		{
			name: "nul path",
			c:    validFork([]BuildCache{{Key: "v1", Paths: []string{"a\x00b"}}}),
			want: "NUL bytes",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probs := validateContribution("contributes[0]", tc.c)
			joined := strings.Join(probs, "\n")
			if !strings.Contains(joined, tc.want) {
				t.Fatalf("problems = %q, want substring %q", joined, tc.want)
			}
		})
	}
}

func TestBuildCachesExcludedFromRecipes(t *testing.T) {
	a := Install{
		Kind:     InstallKindSource,
		Bin:      "pi",
		Source:   "git+https://github.com/example/pi?ref=main",
		Build:    "npm ci && npm run build",
		Produces: []string{".npm-global/bin/pi"},
	}
	b := a
	b.BuildCaches = []BuildCache{{
		Key:         `v1-{{ checksum "package-lock.json" }}`,
		RestoreKeys: []string{"v1-"},
		Paths:       []string{"node_modules"},
	}}
	if a.SourceRecipe() != b.SourceRecipe() {
		t.Fatalf("SourceRecipe changed when BuildCaches added: %q vs %q", a.SourceRecipe(), b.SourceRecipe())
	}

	pa := Install{
		Kind:     InstallKindSource,
		Bin:      "tool",
		PackFrom: "src",
		PackRun:  "bin/tool",
		Build:    "make",
	}
	pb := pa
	pb.BuildCaches = b.BuildCaches
	if pa.PackTreeRecipe() != pb.PackTreeRecipe() {
		t.Fatalf("PackTreeRecipe changed when BuildCaches added: %q vs %q", pa.PackTreeRecipe(), pb.PackTreeRecipe())
	}
}
