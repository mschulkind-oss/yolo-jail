package ghbroker

import (
	"context"
	"net/url"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
)

// releases.go is the `releases` user grant (docs/design/github-write-scopes.md GW-D52): a
// grant naming `"draft"` or `"publish"` (or both; `"publish"` does not imply `"draft"`) lets
// the broker create and edit releases on a tag that already exists, unasked. A covered
// `release create` is sent with `--verify-tag`. A missing tag asks, naming `git push origin
// <tag>` under `push_tags`; deletes and asset uploads are never covered.

// GrantReleases is the user grant kind for creating and editing releases on existing tags.
const GrantReleases = brokerscope.KindReleases

type releaseAction struct {
	Tag      string // the tag name the release names
	Mode     string // "draft" or "publish"
	IsCreate bool   // true for `release create` (gets --verify-tag) or POST repos/{o}/{r}/releases
}

// releasesOf is the release create or edit the canonical argv asks for, ok false for anything
// else: `gh release create <tag>` (with no asset files), `gh release edit <tag>`, or a plain
// `gh api` POST repos/{o}/{r}/releases / PATCH repos/{o}/{r}/releases/{id} with `tag_name`.
func releasesOf(argv []string, t writeTarget) (releaseAction, bool) {
	if t.Kind != targetRepo || t.Repo == "" {
		return releaseAction{}, false
	}
	p, err := parseArgv(argv)
	if err != nil || p.cmd == nil {
		return releaseAction{}, false
	}
	switch p.cmd.path {
	case "release create":
		if len(p.positionals) != 1 || p.positionals[0] == "" {
			return releaseAction{}, false
		}
		mode := "publish"
		if p.has("draft") {
			mode = "draft"
		}
		return releaseAction{Tag: p.positionals[0], Mode: mode, IsCreate: true}, true
	case "release edit":
		if len(p.positionals) != 1 || p.positionals[0] == "" {
			return releaseAction{}, false
		}
		// If --tag renames the release to a different tag, require that tag to exist too by
		// checking the target tag; otherwise check the positional tag.
		tag := p.positionals[0]
		if vals := p.values("tag"); len(vals) > 0 && vals[len(vals)-1] != "" {
			tag = vals[len(vals)-1]
		}
		mode := "publish"
		if vals := p.values("draft"); p.has("draft") && (len(vals) == 0 || !strings.EqualFold(vals[len(vals)-1], "false")) {
			mode = "draft"
		}
		return releaseAction{Tag: tag, Mode: mode, IsCreate: false}, true
	case "api":
		return apiRelease(p, t.Repo)
	}
	return releaseAction{}, false
}

func apiRelease(p *parsed, repo string) (releaseAction, bool) {
	if len(p.positionals) != 1 || p.has("input") || strings.ContainsAny(p.positionals[0], "?#") {
		return releaseAction{}, false
	}
	path, why := apiEndpointPath(p.positionals[0])
	if why != "" {
		return releaseAction{}, false
	}
	m := apiRepoPathRE.FindStringSubmatch(path)
	if m == nil || !strings.EqualFold(m[1]+"/"+m[2], repo) {
		return releaseAction{}, false
	}
	rest := strings.Split(strings.Trim(m[3], "/"), "/")
	for _, seg := range rest {
		if d, err := url.PathUnescape(seg); err != nil || d != seg {
			return releaseAction{}, false
		}
	}
	method := "POST"
	if vals := p.values("method"); len(vals) > 0 {
		method = strings.ToUpper(vals[len(vals)-1])
	} else if !p.has("field") && !p.has("raw-field") {
		method = "GET"
	}
	isCreate := false
	switch {
	case method == "POST" && len(rest) == 1 && rest[0] == "releases":
		isCreate = true
	case method == "PATCH" && len(rest) == 2 && rest[0] == "releases" && numericID(rest[1]):
		isCreate = false
	default:
		return releaseAction{}, false
	}
	var tag string
	mode := "publish"
	for _, long := range []string{"field", "raw-field"} {
		for _, v := range p.values(long) {
			k, val, _ := strings.Cut(v, "=")
			if long == "field" && strings.HasPrefix(val, "@") {
				return releaseAction{}, false
			}
			switch k {
			case "tag_name":
				tag = val
			case "draft":
				if strings.EqualFold(val, "true") {
					mode = "draft"
				} else {
					mode = "publish"
				}
			}
		}
	}
	if tag == "" {
		return releaseAction{}, false
	}
	return releaseAction{Tag: tag, Mode: mode, IsCreate: isCreate}, true
}

func releasesGrantHeld(grants []brokerscope.Grant, repo, mode string) bool {
	for _, g := range grants {
		if g.Kind == GrantReleases && grantRepoCovers(g, repo) &&
			(mode == "" || g.Release == mode) {
			return true
		}
	}
	return false
}

// verifiedReleaseArgv returns argv with `--verify-tag` added when argv is `gh release create`.
func verifiedReleaseArgv(argv []string) []string {
	p, err := parseArgv(argv)
	if err != nil || p.cmd == nil || p.cmd.path != "release create" || p.has("verify-tag") {
		return argv
	}
	f := p.cmd.flagByLong("verify-tag")
	if f == nil {
		return argv
	}
	p.flags = append(p.flags, flagUse{flag: f})
	return p.canonical()
}

func (b *Broker) tagExists(ctx context.Context, fs *factSession, repo, tag string) (bool, error) {
	var refObj struct {
		Ref string `json:"ref"`
	}
	err := b.hostRead(ctx, fs, repo, "repos/"+repo+"/git/ref/tags/"+url.PathEscape(tag), &refObj)
	if err != nil {
		return false, err
	}
	return refObj.Ref == "refs/tags/"+tag, nil
}

func (b *Broker) releasesCovered(ctx context.Context, fs *factSession, t writeTarget, argv []string, stderr func([]byte)) ([]string, string, bool, error) {
	a, ok := releasesOf(argv, t)
	if !ok {
		return nil, "", false, nil
	}
	exists, err := b.tagExists(ctx, fs, t.Repo, a.Tag)
	switch {
	case isFactLimitErr(err):
		return nil, "", false, err
	case isFactWithheldErr(err):
		stderr([]byte("github-broker: fact read for tag " + a.Tag + " on " + t.Repo + " is withheld (" + err.Error() +
			"). This workspace's lasting permission to publish releases does not apply, so this release needs the human's approval.\n"))
		return nil, "", false, err
	case err != nil || !exists:
		stderr([]byte("github-broker: tag " + a.Tag + " does not exist on " + t.Repo +
			". A lasting permission to publish releases covers existing tags only, so this release needs the human's approval. To avoid that, push the tag first with `git push origin " + a.Tag + "` under `push_tags`.\n"))
		return nil, "", false, nil
	}
	if a.IsCreate {
		return verifiedReleaseArgv(argv), a.Mode, true, nil
	}
	return argv, a.Mode, true, nil
}
