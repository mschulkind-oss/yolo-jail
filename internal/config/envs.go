package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

const envsKey = "envs"

var envNameRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// ValidEnvName reports whether name is a valid named execution environment identifier.
func ValidEnvName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	return envNameRE.MatchString(name)
}

// ValidShimName reports whether cmd is a valid bare command name for a generated shim
// (no path separators, no traversal, no whitespace or NUL).
func ValidShimName(cmd string) bool {
	if cmd == "" || cmd == "." || cmd == ".." {
		return false
	}
	if strings.ContainsAny(cmd, "/\\ \t\r\n\x00") {
		return false
	}
	return true
}

// ExecEnv is one `[envs.<name>]` named execution environment ("virtualenv") from user config.
// Core knows no language or tool names; packs, setup, packages, loopholes, shims, and env
// variables are all declared by the user's configuration.
type ExecEnv struct {
	Name        string
	Description string
	Setup       string
	Packs       []string
	Packages    []string
	Profile     map[string]string
	Network     string
	Loopholes   []string
	Workdir     string
	ScratchRoot string
	Ephemeral   bool
	Shims       []string
	Env         map[string]string
}

var knownEnvFields = set(
	"description", "setup", "packs", "packages", "profile",
	"network", "loopholes", "workdir", "scratch_root", "ephemeral",
	"shims", "env",
)

// UserEnvsFromConfig decodes all valid `[envs.<name>]` tables from the user config.
// It never consults a workspace config: named execution environments are user scope only.
func UserEnvsFromConfig() map[string]ExecEnv {
	return UserEnvs(UserScopeConfigOrEmpty())
}

// LookupEnv returns the named execution environment from the user config.
func LookupEnv(name string) (ExecEnv, bool) {
	envs := UserEnvsFromConfig()
	e, ok := envs[name]
	return e, ok
}

// UserEnvs decodes every valid `[envs.<name>]` table in cfg, leaving out any that fail to decode.
func UserEnvs(cfg *jsonx.OrderedMap) map[string]ExecEnv {
	out := map[string]ExecEnv{}
	if cfg == nil {
		return out
	}
	raw, ok := cfg.Get(envsKey)
	if !ok || raw == nil {
		return out
	}
	m, ok := asMap(raw)
	if !ok {
		return out
	}
	for _, name := range m.Keys() {
		if !ValidEnvName(name) {
			continue
		}
		entry, _ := m.Get(name)
		if env, err := decodeExecEnv(name, entry); err == nil {
			out[name] = env
		}
	}
	return out
}

func decodeExecEnv(name string, raw any) (ExecEnv, error) {
	m, ok := asMap(raw)
	if !ok {
		return ExecEnv{}, fmt.Errorf("config.envs.%s: expected a table (got %s)", name, pyReprValue(raw))
	}
	env := ExecEnv{Name: name}
	for _, k := range m.Keys() {
		v, _ := m.Get(k)
		if _, known := knownEnvFields[k]; !known {
			return ExecEnv{}, fmt.Errorf("config.envs.%s: %q is not an env field. Remove it:\n    yolo config unset envs.%s.%s --user", name, k, name, k)
		}
		switch k {
		case "description":
			s, ok := v.(string)
			if !ok {
				return ExecEnv{}, fmt.Errorf("config.envs.%s.description: expected a string (got %s)", name, pyReprValue(v))
			}
			env.Description = s
		case "setup":
			s, ok := v.(string)
			if !ok {
				return ExecEnv{}, fmt.Errorf("config.envs.%s.setup: expected a string (got %s)", name, pyReprValue(v))
			}
			env.Setup = s
		case "network":
			s, ok := v.(string)
			if !ok {
				return ExecEnv{}, fmt.Errorf("config.envs.%s.network: expected a string (got %s)", name, pyReprValue(v))
			}
			env.Network = s
		case "workdir":
			s, ok := v.(string)
			if !ok {
				return ExecEnv{}, fmt.Errorf("config.envs.%s.workdir: expected a string (got %s)", name, pyReprValue(v))
			}
			env.Workdir = s
		case "scratch_root":
			s, ok := v.(string)
			if !ok {
				return ExecEnv{}, fmt.Errorf("config.envs.%s.scratch_root: expected a string (got %s)", name, pyReprValue(v))
			}
			env.ScratchRoot = s
		case "ephemeral":
			b, ok := v.(bool)
			if !ok {
				return ExecEnv{}, fmt.Errorf("config.envs.%s.ephemeral: expected a boolean (got %s)", name, pyReprValue(v))
			}
			env.Ephemeral = b
		case "packs", "packages", "loopholes", "shims":
			list, err := decodeEnvStringList(name, k, v)
			if err != nil {
				return ExecEnv{}, err
			}
			switch k {
			case "packs":
				env.Packs = list
			case "packages":
				env.Packages = list
			case "loopholes":
				env.Loopholes = list
			case "shims":
				for _, cmd := range list {
					if !ValidShimName(cmd) {
						return ExecEnv{}, fmt.Errorf("config.envs.%s.shims: invalid command name %q (must be a bare executable name without slashes or whitespace)", name, cmd)
					}
				}
				env.Shims = list
			}
		case "profile":
			prof, err := decodeEnvProfile(name, v)
			if err != nil {
				return ExecEnv{}, err
			}
			env.Profile = prof
		case "env":
			em, ok := asMap(v)
			if !ok {
				return ExecEnv{}, fmt.Errorf("config.envs.%s.env: expected a table of string values (got %s)", name, pyReprValue(v))
			}
			vars := make(map[string]string, len(em.Keys()))
			for _, ek := range em.Keys() {
				if ek == "" || strings.ContainsAny(ek, "=\x00") {
					return ExecEnv{}, fmt.Errorf("config.envs.%s.env: invalid variable name %q", name, ek)
				}
				ev, _ := em.Get(ek)
				s, ok := ev.(string)
				if !ok {
					return ExecEnv{}, fmt.Errorf("config.envs.%s.env.%s: expected a string (got %s)", name, ek, pyReprValue(ev))
				}
				vars[ek] = s
			}
			env.Env = vars
		}
	}
	return env, nil
}

func decodeEnvStringList(envName, field string, raw any) ([]string, error) {
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("config.envs.%s.%s: expected a list of strings (got %s)", envName, field, pyReprValue(raw))
	}
	out := make([]string, 0, len(items))
	for i, item := range items {
		s, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("config.envs.%s.%s[%d]: expected a string (got %s)", envName, field, i, pyReprValue(item))
		}
		if s == "" {
			return nil, fmt.Errorf("config.envs.%s.%s[%d]: must not be empty", envName, field, i)
		}
		out = append(out, s)
	}
	return out, nil
}

func decodeEnvProfile(envName string, raw any) (map[string]string, error) {
	if s, ok := raw.(string); ok {
		if s == "" {
			return nil, fmt.Errorf("config.envs.%s.profile: must not be empty", envName)
		}
		return map[string]string{"*": s}, nil
	}
	m, ok := asMap(raw)
	if !ok {
		return nil, fmt.Errorf("config.envs.%s.profile: expected a string or table (got %s)", envName, pyReprValue(raw))
	}
	out := make(map[string]string, len(m.Keys()))
	for _, k := range m.Keys() {
		v, _ := m.Get(k)
		s, ok := v.(string)
		if !ok || s == "" {
			return nil, fmt.Errorf("config.envs.%s.profile.%s: expected a non-empty string (got %s)", envName, k, pyReprValue(v))
		}
		out[k] = s
	}
	return out, nil
}

// ExpandEnvPath expands a leading `~/` in a configured env path (workdir or scratch_root)
// against the current user's home directory.
func ExpandEnvPath(p string) string {
	if p == "~" {
		if h, err := os.UserHomeDir(); err == nil && h != "" {
			return h
		}
	}
	if strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil && h != "" {
			return filepath.Join(h, p[2:])
		}
	}
	return p
}

// PackEntriesFromNames lowers a list of pack names (e.g. from `[envs.<name>].packs`)
// using the user's configured `pack_sources` and shipped embedded packs.
func PackEntriesFromNames(names []string) ([]PackEntry, error) {
	raw := make([]any, len(names))
	for i, n := range names {
		raw[i] = n
	}
	userCfg := UserScopeConfigOrEmpty()
	var rawSources any
	if value, ok := userCfg.Get("pack_sources"); ok {
		rawSources = value
	}
	sourceDefs, err := packsrc.ParseSourceDefinitions(rawSources)
	if err != nil {
		return nil, err
	}
	entries, problems := checkReadablePacksFromEmbeddedNames(raw, sourceDefs, nil, packload.EmbeddedNames())
	if len(problems) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	return entries, nil
}

// validateEnvs refuses `[envs.*]` in a workspace file (envs are user scope only) and
// validates every `[envs.<name>]` table in the user config.
func validateEnvs(config *jsonx.OrderedMap, workspace string, errs *[]string, edit ...*editValidationContext) {
	wsTables := map[string]bool{}
	if wsCfg, err := loadValidationWorkspaceConfig(workspace, edit...); err == nil && wsCfg != nil {
		if v, ok := wsCfg.Get(envsKey); ok && v != nil {
			if m, isMap := asMap(v); isMap {
				for _, name := range m.Keys() {
					wsTables[name] = true
					add(errs, fmt.Sprintf("config.envs.%s: a project cannot define named execution environments; envs are yours. Move it to your user config and remove it here:\n    yolo config unset envs.%s --project", name, name))
				}
			} else {
				add(errs, "config.envs: a project cannot define named execution environments; envs are yours. Remove it:\n    yolo config unset envs --project")
			}
		}
	}

	v, ok := config.Get(envsKey)
	if !ok || v == nil {
		return
	}
	m, isMap := asMap(v)
	if !isMap {
		if len(wsTables) == 0 {
			add(errs, "config.envs: expected a table of named execution environments (got "+pyReprValue(v)+")")
		}
		return
	}

	userSetups := UserSetups(config)
	names := append([]string(nil), m.Keys()...)
	sort.Strings(names)
	for _, name := range names {
		if wsTables[name] {
			continue
		}
		if !ValidEnvName(name) {
			add(errs, fmt.Sprintf("config.envs.%s: invalid environment name %q (use letters, digits, '.', '_' or '-', starting with a letter or digit)", name, name))
			continue
		}
		raw, _ := m.Get(name)
		env, err := decodeExecEnv(name, raw)
		if err != nil {
			add(errs, err.Error())
			continue
		}
		if env.Setup != "" {
			if _, _, err := setup.Select("", "", env.Setup, userSetups, runtime.GOOS); err != nil {
				add(errs, fmt.Sprintf("config.envs.%s.setup: %v", name, err))
			}
		}
	}
}
