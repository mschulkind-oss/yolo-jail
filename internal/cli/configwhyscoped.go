package cli

// configwhyscoped.go is `yolo config why scopes[.<alias>]` and `contexts[.<name>]`: what the
// scoped broker policy resolves to, beyond the file:line list every key gets. It names the
// source, the rule words, the ceiling, the ask, the read and write cells, the context NAME and
// any withdrawal. It adds names and rules, never a context's field values (a profile, a provider account).

import (
	"fmt"
	"io"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

func configWhyScopedPolicy(out io.Writer, workspace string, steps []configdoc.Step) {
	view, err := config.InspectScopedPolicy(workspace)
	if err != nil {
		fmt.Fprintf(out, "  scoped policy: unavailable — %s; run `yolo config check` and fix the finding it names\n", termsafe.Visible(err.Error()))
		return
	}
	name := ""
	if len(steps) >= 2 && !steps[1].IsIndex {
		name = steps[1].Key
	}
	for _, line := range scopedPolicyLines(view, steps[0].Key, name) {
		fmt.Fprintf(out, "  %s\n", line)
	}
}

// scopedPolicyLines renders the inspection for one table ("scopes" or "contexts"), narrowed to
// name when it is not empty. It is pure so the approval and check surfaces can share its words.
func scopedPolicyLines(view config.ScopedPolicyInspection, table, name string) []string {
	var lines []string
	if table == "contexts" {
		for _, c := range view.Contexts {
			if name != "" && c.Name != name {
				continue
			}
			status := "selected"
			if !c.Selected {
				status = "inert (source not selected; add its pack with `yolo pack add <pack>`)"
			}
			lines = append(lines, fmt.Sprintf("context %s: source %s, %s; fields set: %s (values are not shown)",
				termsafe.Visible(c.Name), termsafe.Visible(c.Source), status, scopedNames(c.Fields)))
		}
		if len(lines) == 0 {
			lines = append(lines, "no context"+scopedNamed(name)+" is declared; add one with `yolo config set contexts.<name>.source <source> --user`")
		}
		return lines
	}
	for _, sc := range view.Scopes {
		if name != "" && sc.Alias != name {
			continue
		}
		status := "selected"
		if !sc.Selected {
			status = "inert (source not selected; add its pack with `yolo pack add <pack>`)"
		}
		kind := "ask (workspace)"
		if sc.Layer == "ceiling" {
			kind = "allowed by your user config"
		}
		lines = append(lines, fmt.Sprintf("scope %s: source %s, resource %s, %s, %s",
			termsafe.Visible(sc.Alias), termsafe.Visible(sc.Source), termsafe.Visible(sc.Resource), kind, status))
		if sc.Layer == "ceiling" {
			lines = append(lines, fmt.Sprintf("  your user config allows: always %s; on_request %s; never %s; context %s",
				scopedNames(sc.Always), scopedNames(sc.OnReq), scopedNames(sc.Never), scopedContextName(sc.Context)))
			continue
		}
		read := sc.Read
		if read == "" {
			read = "not written"
		}
		lines = append(lines, fmt.Sprintf("  ask: read %s; writes %s", read, scopedNames(sc.Writes)))
		for _, r := range view.Requests {
			if strings.HasPrefix(r.Path, "scopes."+sc.Alias+".requests") && r.Status == config.ReadableRequestSkipped {
				lines = append(lines, fmt.Sprintf("  withdrawn: %s counts as absent (%s); let projects ask for it with `yolo allow` on the host", termsafe.Visible(r.Path), termsafe.Visible(r.Reason)))
			}
		}
	}
	for _, w := range view.WritesRemain {
		if name == "" || w.Alias == name {
			lines = append(lines, fmt.Sprintf("writes remain after read removal: scope %s still asks %s with no read; remove them with `yolo config unset scopes.%s.requests` --project, then host `yolo config apply`", termsafe.Visible(w.Alias), scopedNames(w.Writes), termsafe.Visible(w.Alias)))
		}
	}
	if len(lines) == 0 {
		lines = append(lines, "no scope"+scopedNamed(name)+" is declared; add one with `yolo config set scopes.<alias>.source <source>` and `.resource`")
	}
	return lines
}

func scopedNames(v []string) string {
	if len(v) == 0 {
		return "none"
	}
	return termsafe.Visible(strings.Join(v, ", "))
}

func scopedNamed(name string) string {
	if name == "" {
		return ""
	}
	return " named " + termsafe.Visible(name)
}

func scopedContextName(name string) string {
	if name == "" {
		return "none"
	}
	return termsafe.Visible(name)
}
