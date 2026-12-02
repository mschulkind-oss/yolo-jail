package ghbroker

import (
	"net/url"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
)

// labels.go is the `labels` user grant (docs/design/github-write-scopes.md GW-D53): `labels = true`
// covers `gh label create`, `gh label edit`, and their REST endpoints (`POST repos/{o}/{r}/labels`
// and `PATCH repos/{o}/{r}/labels/{name}`). `label delete` (GW-D55) and `label clone` (asks) are
// never covered.

// GrantLabels is the user grant kind for creating and editing repository labels.
const GrantLabels = brokerscope.KindLabels

func labelsOf(argv []string, t writeTarget) bool {
	if t.Kind != targetRepo || t.Repo == "" {
		return false
	}
	p, err := parseArgv(argv)
	if err != nil || p.cmd == nil {
		return false
	}
	switch p.cmd.path {
	case "label create", "label edit":
		return true
	case "api":
		return apiLabel(p, t.Repo)
	}
	return false
}

func apiLabel(p *parsed, repo string) bool {
	if len(p.positionals) != 1 || strings.ContainsAny(p.positionals[0], "?#") {
		return false
	}
	path, why := apiEndpointPath(p.positionals[0])
	if why != "" {
		return false
	}
	m := apiRepoPathRE.FindStringSubmatch(path)
	if m == nil || !strings.EqualFold(m[1]+"/"+m[2], repo) {
		return false
	}
	rest := strings.Split(strings.Trim(m[3], "/"), "/")
	for _, seg := range rest {
		if d, err := url.PathUnescape(seg); err != nil || d != seg {
			return false
		}
	}
	method := "POST"
	if vals := p.values("method"); len(vals) > 0 {
		method = strings.ToUpper(vals[len(vals)-1])
	} else if !p.has("field") && !p.has("raw-field") && !p.has("input") {
		method = "GET"
	}
	return (method == "POST" && len(rest) == 1 && rest[0] == "labels") ||
		(method == "PATCH" && len(rest) == 2 && rest[0] == "labels" && rest[1] != "")
}

func labelsGrantHeld(grants []brokerscope.Grant, repo string) bool {
	for _, g := range grants {
		if g.Kind == GrantLabels && grantRepoCovers(g, repo) {
			return true
		}
	}
	return false
}
