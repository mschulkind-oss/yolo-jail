package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

type waiverFile struct {
	Waiver []struct {
		ID      string `toml:"id"`
		Reason  string `toml:"reason"`
		Expires any    `toml:"expires"`
	} `toml:"waiver"`
}

type govulnStreamObj struct {
	OSV *struct {
		ID      string   `json:"id"`
		Aliases []string `json:"aliases"`
	} `json:"osv"`
	Finding *struct {
		OSV          string `json:"osv"`
		FixedVersion string `json:"fixed_version"`
		Trace        []struct {
			Module   string `json:"module"`
			Package  string `json:"package"`
			Function string `json:"function"`
		} `json:"trace"`
	} `json:"finding"`
}

func loadWaivers(path string, today time.Time) (map[string]string, []string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]string{}, nil
		}
		return map[string]string{}, []string{fmt.Sprintf("%s: %v", path, err)}
	}
	var wf waiverFile
	if _, err := toml.Decode(string(raw), &wf); err != nil {
		return map[string]string{}, []string{fmt.Sprintf("%s: not valid TOML: %v", path, err)}
	}
	active := map[string]string{}
	var problems []string
	for i, w := range wf.Waiver {
		n := i + 1
		var missing []string
		if w.ID == "" {
			missing = append(missing, "id")
		}
		if w.Reason == "" {
			missing = append(missing, "reason")
		}
		if w.Expires == nil {
			missing = append(missing, "expires")
		}
		if len(missing) > 0 {
			idLabel := w.ID
			if idLabel == "" {
				idLabel = "?"
			}
			problems = append(problems, fmt.Sprintf("%s: waiver #%d (%s) is missing %s; each waiver needs id, reason and expires",
				path, n, idLabel, strings.Join(missing, ", ")))
			continue
		}
		var exp time.Time
		switch v := w.Expires.(type) {
		case time.Time:
			exp = time.Date(v.Year(), v.Month(), v.Day(), 0, 0, 0, 0, time.UTC)
		case string:
			parsed, err := time.Parse("2006-01-02", v)
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: waiver %s has expires = %q, which is not an ISO date (YYYY-MM-DD)", path, w.ID, v))
				continue
			}
			exp = parsed
		default:
			problems = append(problems, fmt.Sprintf("%s: waiver %s has invalid expires type", path, w.ID))
			continue
		}
		if exp.Before(today) {
			problems = append(problems, fmt.Sprintf("%s: waiver %s expired on %s; fix the vulnerability or renew the waiver with a new `expires`",
				path, w.ID, exp.Format("2006-01-02")))
			continue
		}
		active[w.ID] = w.Reason
	}
	return active, problems
}

func judgeGovulncheck(streamText, waiversPath string, today time.Time) (int, []string, error) {
	active, problems := loadWaivers(waiversPath, today)
	aliases := map[string][]string{}
	type reachedInfo struct {
		where string
		fix   string
	}
	reached := map[string]reachedInfo{}

	dec := json.NewDecoder(strings.NewReader(streamText))
	for {
		var obj govulnStreamObj
		if err := dec.Decode(&obj); err == io.EOF {
			break
		} else if err != nil {
			return 1, nil, err
		}
		if obj.OSV != nil {
			aliases[obj.OSV.ID] = obj.OSV.Aliases
		}
		if obj.Finding != nil && len(obj.Finding.Trace) > 0 && obj.Finding.Trace[0].Function != "" {
			if _, exists := reached[obj.Finding.OSV]; !exists {
				first := obj.Finding.Trace[0]
				pkgOrMod := first.Package
				if pkgOrMod == "" {
					pkgOrMod = first.Module
				}
				if pkgOrMod == "" {
					pkgOrMod = "?"
				}
				reached[obj.Finding.OSV] = reachedInfo{
					where: pkgOrMod + "." + first.Function,
					fix:   obj.Finding.FixedVersion,
				}
			}
		}
	}

	report := append([]string(nil), problems...)
	var osvIDs []string
	for id := range reached {
		osvIDs = append(osvIDs, id)
	}
	sort.Strings(osvIDs)
	for _, osv := range osvIDs {
		ids := append([]string{osv}, aliases[osv]...)
		waived := false
		for _, id := range ids {
			if _, ok := active[id]; ok {
				waived = true
				break
			}
		}
		if waived {
			continue
		}
		info := reached[osv]
		aliasStr := "no aliases"
		if len(ids) > 1 {
			aliasStr = strings.Join(ids[1:], ", ")
		}
		fixStr := "; no fix released"
		if info.fix != "" {
			fixStr = "; fixed in " + info.fix
		}
		report = append(report, fmt.Sprintf(
			"reachable vulnerability %s (%s) in %s%s\n  https://pkg.go.dev/vuln/%s\n  to waive it, add to .govulncheck-waivers.toml:\n      [[waiver]]\n      id = %q\n      reason = \"why this is acceptable\"\n      expires = \"YYYY-MM-DD\"",
			osv, aliasStr, info.where, fixStr, osv, osv))
	}
	if len(report) > 0 {
		return 1, report, nil
	}
	return 0, nil, nil
}

func runGovulncheck(args []string, inr io.Reader, outw, errw io.Writer) int {
	fs := flag.NewFlagSet("govulncheck", flag.ContinueOnError)
	fs.SetOutput(errw)
	waivers := fs.String("waivers", ".govulncheck-waivers.toml", "waivers TOML file")
	todayStr := fs.String("today", "", "override YYYY-MM-DD date")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if *todayStr != "" {
		parsed, err := time.Parse("2006-01-02", *todayStr)
		if err != nil {
			fmt.Fprintf(errw, "govulncheck: invalid --today %q: %v\n", *todayStr, err)
			return 2
		}
		today = parsed
	}
	var raw []byte
	var err error
	if fs.NArg() > 0 {
		raw, err = os.ReadFile(fs.Arg(0))
	} else {
		raw, err = io.ReadAll(inr)
	}
	if err != nil {
		fmt.Fprintf(errw, "check-govulncheck: %v\n", err)
		return 1
	}
	if strings.TrimSpace(string(raw)) == "" {
		fmt.Fprintln(errw, "check-govulncheck: no govulncheck output to judge (did govulncheck run?)")
		return 1
	}
	code, report, err := judgeGovulncheck(string(raw), *waivers, today)
	if err != nil {
		fmt.Fprintf(errw, "check-govulncheck: cannot read govulncheck JSON: %v\n", err)
		return 1
	}
	for _, line := range report {
		fmt.Fprintln(outw, line)
	}
	if code == 0 {
		fmt.Fprintln(outw, "govulncheck: no reachable unwaived vulnerabilities")
	}
	return code
}
