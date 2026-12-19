package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

type packEditOptions struct {
	Handle, Git, Ref, Local, LocalPathInput, Subdir, SkillsDir, Namespace string
	Only, Exclude                                                         []string
	Bare, Dirty, DryRun, HasSubdir, HasSkillsDir, Project, ProjectLocal   bool
}

func packEditArgs(verb string, args []string, errw io.Writer) (packEditOptions, int) {
	var o packEditOptions
	fail := func(message string) (packEditOptions, int) {
		fmt.Fprintf(errw, "yolo pack %s: %s — see `yolo pack --help`\n", verb, message)
		return o, 2
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "--dry-run":
			o.DryRun = true
		case "--project":
			if o.ProjectLocal {
				return fail("choose only one of --project or --project-local")
			}
			o.Project = true
		case "--project-local":
			if o.Project {
				return fail("choose only one of --project or --project-local")
			}
			o.ProjectLocal = true
		case "--bare":
			if verb != "add" {
				return fail("remove takes only --subdir, --skills-dir and --dry-run")
			}
			if o.Bare {
				return fail("--bare may be given once")
			}
			o.Bare = true
		case "--dirty":
			if verb != "add" {
				return fail("remove takes only --subdir, --skills-dir and --dry-run")
			}
			if o.Dirty {
				return fail("--dirty may be given once")
			}
			o.Dirty = true
		case "--git", "--ref", "--local", "--subdir", "--skills-dir", "--namespace", "--only", "--exclude":
			if verb == "remove" && a != "--subdir" && a != "--skills-dir" {
				return fail("remove takes only --subdir, --skills-dir and --dry-run")
			}
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
				return fail(a + " needs a value")
			}
			i++
			value := args[i]
			if value == "" {
				return fail(a + " needs a non-empty value")
			}
			switch a {
			case "--git":
				if o.Git != "" {
					return fail("--git may be given once")
				}
				o.Git = value
			case "--ref":
				if o.Ref != "" {
					return fail("--ref may be given once")
				}
				o.Ref = value
			case "--local":
				if o.Local != "" {
					return fail("--local may be given once")
				}
				o.Local = value
			case "--subdir":
				if o.HasSubdir {
					return fail("--subdir may be given once")
				}
				o.Subdir = value
				o.HasSubdir = true
				if err := packsrc.ScopedPath(value, false); err != nil {
					return fail(err.Error())
				}
			case "--skills-dir":
				if o.HasSkillsDir {
					return fail("--skills-dir may be given once")
				}
				o.SkillsDir = value
				o.HasSkillsDir = true
				if err := packsrc.ScopedPath(value, true); err != nil {
					return fail(err.Error())
				}
			case "--namespace":
				if o.Namespace != "" {
					return fail("--namespace may be given once")
				}
				o.Namespace = value
			case "--only":
				o.Only = append(o.Only, value)
			case "--exclude":
				o.Exclude = append(o.Exclude, value)
			}
		default:
			if strings.HasPrefix(a, "-") {
				return fail("unknown flag " + a)
			}
			if o.Handle != "" {
				return fail("name one pack at a time; " + fmt.Sprintf("%q", a) + " is a second one")
			}
			o.Handle = a
		}
	}
	if verb == "add" {
		if isLocalPackInput(o.Handle) {
			if o.Git != "" {
				return fail("give either a local path or --git, not both")
			}
			o.LocalPathInput = o.Handle
			o.Handle = ""
		} else if strings.HasPrefix(o.Git, "file://") {
			o.LocalPathInput = o.Git
			o.Git = ""
		}
	}
	if o.Handle != "" && o.Git != "" {
		return fail("give either a pack name or --git, not both")
	}
	if o.LocalPathInput != "" && o.Local != "" {
		return fail("--local cannot be combined with a local pack path")
	}
	if o.Handle == "" && o.Git == "" && o.Local == "" && o.LocalPathInput == "" {
		return fail("name the pack, for example `yolo pack " + verb + " local/matt`")
	}
	if o.Dirty && o.Local == "" && o.LocalPathInput == "" {
		return fail("--dirty requires --local or a local pack path")
	}
	if o.Dirty && o.Local != "" && o.Git == "" {
		return fail("--dirty requires --git (remote-less --local packs always read the live directory)")
	}
	if o.Ref != "" && o.Git == "" && o.LocalPathInput == "" {
		return fail("--ref requires --git or a local pack path")
	}
	if strings.Contains(o.Handle, "://") {
		return fail(fmt.Sprintf("%q is an address, not a pack name. Use `yolo pack add --git URL`", o.Handle))
	}
	if o.Only != nil || o.Exclude != nil || o.HasSkillsDir {
		if err := (packsrc.SkillSelection{Dir: o.SkillsDir, Only: o.Only, Exclude: o.Exclude}).Validate(); err != nil {
			return fail(err.Error())
		}
	}
	return o, 0
}

func isLocalPackInput(s string) bool {
	return strings.HasPrefix(s, "file://") ||
		strings.HasPrefix(s, "/") ||
		s == "~" || strings.HasPrefix(s, "~/") ||
		s == "." || strings.HasPrefix(s, "./") ||
		s == ".." || strings.HasPrefix(s, "../")
}

func (o packEditOptions) value() any {
	if o.Git == "" && o.Local == "" && !o.Dirty && !o.HasSubdir && !o.HasSkillsDir && o.Only == nil && o.Exclude == nil && !o.Bare && o.Namespace == "" {
		return o.Handle
	}
	table := jsonx.NewOrderedMap()
	if o.Git != "" {
		table.Set("git", o.Git)
		if o.Ref != "" {
			table.Set("ref", o.Ref)
		}
		if o.Local != "" {
			table.Set("local", o.Local)
		}
		if o.Dirty {
			table.Set("dirty", true)
		}
	} else if o.Local != "" {
		table.Set("local", o.Local)
	} else {
		table.Set("pack", o.Handle)
	}
	if o.HasSubdir {
		table.Set("subdir", o.Subdir)
	}
	if o.HasSkillsDir || o.Only != nil || o.Exclude != nil {
		skills := jsonx.NewOrderedMap()
		if o.HasSkillsDir {
			skills.Set("dir", o.SkillsDir)
		}
		for _, list := range []struct {
			key    string
			values []string
		}{{"only", o.Only}, {"exclude", o.Exclude}} {
			if list.values != nil {
				items := make([]any, len(list.values))
				for i, s := range list.values {
					items[i] = s
				}
				skills.Set(list.key, items)
			}
		}
		table.Set("skills", skills)
	}
	if o.Bare {
		table.Set("bare", true)
	}
	if o.Namespace != "" {
		table.Set("namespace", o.Namespace)
	}
	return table
}
