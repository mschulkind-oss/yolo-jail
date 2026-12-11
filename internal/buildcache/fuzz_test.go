package buildcache

import "testing"

func FuzzParseTemplate(f *testing.F) {
	seeds := []string{
		`v1-node-{{ .Platform }}-{{ checksum "package-lock.json" }}`,
		`v1-{{ .OS }}-{{ .Arch }}-{{ .Branch }}-{{ .Toolchain }}`,
		`v1-{{ .Platform`,
		`v1-{{ .Platform {{ .OS }} }}`,
		`v1-{{ checksum "../secret" }}`,
		`v1-{{ .Unknown }}`,
		`v1-$HOME`,
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		tmpl, err := ParseTemplate(raw)
		if err != nil {
			return
		}
		// Any parsed template must evaluate without panicking on a synthetic context.
		_, _ = tmpl.Eval(EvalContext{
			SrcDir:    t.TempDir(),
			Platform:  "linux/amd64",
			OS:        "linux",
			Arch:      "amd64",
			Branch:    "main",
			Toolchain: "0123456789abcdef",
		})
	})
}

func FuzzValidatePath(f *testing.F) {
	seeds := []string{
		"node_modules",
		"packages/*/tsconfig.tsbuildinfo",
		"packages/**/dist",
		"/etc/passwd",
		"../secret",
		".git/config",
		`a\b`,
		"a\x00b",
		"packages/[unclosed",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, p string) {
		_ = ValidatePath(p)
	})
}
