package cli

import (
	"strings"
	"testing"
)

// OQ-RC10: an unset key that has a named verb is pointed at that verb with the right
// arguments, and only a key with none gets the generic `yolo config set`.
func TestConfigWhyNamesTheVerbOfAnUnsetKey(t *testing.T) {
	newNamedVerbFixture(t, "", "")
	for key, want := range map[string]string{
		"allow.git.always":             "set it with `yolo allow git always <capability>`",
		"allow.git.on_request":         "set it with `yolo allow git on_request <capability>`",
		"allow.github":                 "set it with `yolo allow github <capability>`",
		"requests.git.push":            "set it with `yolo request git push <ref>`",
		"requests.git.new_branches":    "set it with `yolo request git new_branches`",
		"requests.github.runs":         "set it with `yolo request github runs <workflow file>`",
		"requests.github.approve_runs": "set it with `yolo request github approve_runs <actor login>`",
		"active_provider.claude":       "set it with `yolo active-provider claude <provider|native>`",
		"active_provider.default":      "set it with `yolo active-provider default <provider|native>`",

		"packs[5]":                 "set it with `yolo pack add <pack>`",
		"machine.resources.memory": "set it with `yolo config set machine.resources.memory <value>`",
	} {
		rc, out, errs := captureStd(t, func() int { return registry["config"]([]string{"config", "why", key}) })
		if rc != 0 || !strings.Contains(out, want) {
			t.Fatalf("config why %s rc=%d stdout=%q stderr=%q; want %q", key, rc, out, errs, want)
		}
		if !strings.Contains(want, "yolo config set") && strings.Contains(out, "yolo config set") {
			t.Fatalf("config why %s offers the generic verb beside the named one: %q", key, out)
		}
	}
}

// GW-D75: the retired `requests.<source>.repos` key names the table that replaces it and the
// migration for an old value, for any source, never the generic `yolo request <source> repos`.
func TestConfigWhyNamesTheReposTableForTheRetiredKey(t *testing.T) {
	newNamedVerbFixture(t, "", "")
	for _, source := range []string{"github", "git"} {
		key := "requests." + source + ".repos"
		rc, out, errs := captureStd(t, func() int { return registry["config"]([]string{"config", "why", key}) })
		for _, want := range []string{"yolo request repos <alias> <host>/<path>", "yolo config migrate"} {
			if rc != 0 || !strings.Contains(out, want) {
				t.Fatalf("config why %s rc=%d stdout=%q stderr=%q; want %q", key, rc, out, errs, want)
			}
		}
		if strings.Contains(out, "yolo request "+source+" repos") {
			t.Fatalf("config why %s names the retired generic verb: %q", key, out)
		}
	}
}

// GW-D42: config why reports each GitHub write cell's shipped default, at the top level and under
// a repos table, and names the request verb that sets an unset one.
func TestConfigWhyReportsGitHubCellShippedDefaults(t *testing.T) {
	newNamedVerbFixture(t, "", "")
	for _, cell := range []string{"comment_prs", "comment_issues", "edit_prs", "edit_issues"} {
		for key, verb := range map[string]string{
			"requests.github.working_set." + cell:             "yolo request github working_set." + cell,
			"repos.infra.requests.github.working_set." + cell: "yolo request repos.infra.github working_set." + cell,
		} {
			rc, out, errs := captureStd(t, func() int { return registry["config"]([]string{"config", "why", key}) })
			if rc != 0 || !strings.Contains(out, "shipped default: true") || !strings.Contains(out, verb) {
				t.Fatalf("config why %s rc=%d stdout=%q stderr=%q", key, rc, out, errs)
			}
		}
	}
	for _, table := range []string{"working_set", "all"} {
		for _, cell := range []string{"approve_prs", "merge_prs"} {
			checkAbsentCell(t, table, cell)
		}
	}
	for _, cell := range []string{"comment_prs", "edit_issues"} {
		checkAbsentCell(t, "all", cell)
	}
}

func checkAbsentCell(t *testing.T, table, cell string) {
	t.Helper()
	for key, verb := range map[string]string{
		"requests.github." + table + "." + cell:             "yolo request github " + table + "." + cell,
		"repos.infra.requests.github." + table + "." + cell: "yolo request repos.infra.github " + table + "." + cell,
	} {
		rc, out, errs := captureStd(t, func() int { return registry["config"]([]string{"config", "why", key}) })
		if rc != 0 || !strings.Contains(out, "shipped default: absent") || !strings.Contains(out, verb) || strings.Contains(out, "shipped default: true") {
			t.Fatalf("config why %s rc=%d stdout=%q stderr=%q", key, rc, out, errs)
		}
	}
}
