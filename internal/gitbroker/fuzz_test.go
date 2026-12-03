package gitbroker

import (
	"net/url"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/gitproto"
)

// urlForm reports whether remote is written as scheme://..., and its lower-cased scheme.
func urlForm(remote string) (string, bool) {
	scheme, _, ok := strings.Cut(remote, "://")
	return strings.ToLower(scheme), ok
}

func allowedScheme(s string) bool {
	return s == "ssh" || s == "https" || s == "git+ssh" || s == "ssh+git"
}

// FuzzTransportAndSSH throws arbitrary remote text at the three parsers that decide what the
// host's ssh or https client is handed (gitproto.Identity, transportOf, splitSSH) and at
// sshArgv. Whatever they accept must be the narrow shape the broker approves: an allowed
// scheme, no %-escape, query or fragment in a URL form, no `ext::`/`fd::` helper form, and no
// "-"-prefixed host, user or path that ssh could read as an option. sshArgv must keep the
// destination and command after one "--".
func FuzzTransportAndSSH(f *testing.F) {
	for _, s := range []string{
		"git@github.com:o/r.git", "ssh://git@github.com/o/r", "https://github.com/o/r.git",
		"ssh://git@github.com/o/%2e%2e/r", "ssh://h/p?x=1", "ssh://h/p#f", "ext::sh -c id",
		"fd::3", "file:///etc", "http://h/o/r", "git://h/o/r", "-oProxyCommand=x:p", "-x@h:p",
		"ssh://-h/p", "ssh://-u@h/p", "u@h:-p", "ssh://u%40x@h/p", "ssh://h:22/p", "git+ssh://h/~/p",
		"u@[::1]:p", "ssh://[::1]:2222/p", "https://u:p@h/o/r", "HTTPS://H/O/R", "ssh://h/p%20q",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, remote string) {
		scheme, isURL := urlForm(remote)
		id, idErr := gitproto.Identity(remote)
		transport, trErr := transportOf(remote)
		target, spErr := splitSSH(remote)

		if idErr == nil {
			if isURL && !allowedScheme(scheme) {
				t.Fatalf("Identity accepted scheme %q in %q", scheme, remote)
			}
			if isURL && strings.ContainsAny(remote, "?#") {
				t.Fatalf("Identity accepted a query or fragment in %q", remote)
			}
			_, idPath, _ := strings.Cut(id, "/")
			if strings.HasPrefix(id, "-") || hasDotDotSegment(idPath) {
				t.Fatalf("Identity gave %q for %q", id, remote)
			}
		}
		if trErr == nil {
			if strings.HasPrefix(remote, "-") {
				t.Fatalf("transportOf accepted %q", remote)
			}
			if i := strings.Index(remote, "::"); i > 0 && isURLSchemeChars(remote[:i]) {
				t.Fatalf("transportOf accepted the remote-helper form %q", remote)
			}
			if isURL && !allowedScheme(scheme) {
				t.Fatalf("transportOf accepted scheme %q in %q", scheme, remote)
			}
			if isURL && strings.ContainsAny(remote, "?#") {
				t.Fatalf("transportOf accepted a query or fragment in %q", remote)
			}
			if idErr != nil {
				t.Fatalf("transportOf accepted %q that Identity refuses: %v", remote, idErr)
			}
			if transport != transportSSH && transport != transportHTTPS {
				t.Fatalf("transportOf gave %q for %q", transport, remote)
			}
			if (scheme == "https") != (transport == transportHTTPS) && isURL {
				t.Fatalf("transportOf gave %q for %q", transport, remote)
			}
		}
		if spErr == nil {
			if isURL && !strings.HasPrefix(scheme, "ssh") && scheme != "git+ssh" {
				t.Fatalf("splitSSH accepted scheme %q in %q", scheme, remote)
			}
			if isURL {
				if strings.Contains(remote, "%") {
					t.Fatalf("splitSSH accepted a %%-escape in %q", remote)
				}
				if strings.ContainsAny(remote, "?#") {
					t.Fatalf("splitSSH accepted a query or fragment in %q", remote)
				}
			}
			if strings.HasPrefix(target.dest, "-") || strings.HasPrefix(target.path, "-") || target.path == "" {
				t.Fatalf("splitSSH accepted option-shaped %+v from %q", target, remote)
			}
			if user, _, ok := strings.Cut(target.dest, "@"); ok && !validSSHUser(user) {
				t.Fatalf("splitSSH accepted user %q from %q", user, remote)
			}
		}

		argv, err := sshArgv(remote, "git-upload-pack", "")
		if err != nil {
			return
		}
		if trErr != nil || spErr != nil {
			t.Fatalf("sshArgv accepted %q that transportOf (%v) or splitSSH (%v) refuses", remote, trErr, spErr)
		}
		dd := -1
		for i, a := range argv {
			if a == "--" {
				if dd >= 0 {
					break
				}
				dd = i
			}
		}
		if dd < 0 || dd != len(argv)-3 {
			t.Fatalf("sshArgv %q has no single trailing -- before dest and command", argv)
		}
		fixed := map[string]bool{"-x": true, "-T": true, "-o": true, "-p": true, "ClearAllForwardings=yes": true,
			"PermitLocalCommand=no": true, "ConnectTimeout=30": true, "SendEnv=GIT_PROTOCOL": true}
		for i, a := range argv[:dd] {
			if fixed[a] || (i > 0 && argv[i-1] == "-p" && a == target.port) {
				continue
			}
			t.Fatalf("sshArgv put %q before -- for %q", a, remote)
		}
		if argv[dd+1] != target.dest || strings.HasPrefix(argv[dd+1], "-") {
			t.Fatalf("sshArgv destination %q for %q", argv[dd+1], remote)
		}
		if !strings.HasPrefix(argv[dd+2], "git-upload-pack '") {
			t.Fatalf("sshArgv command %q for %q", argv[dd+2], remote)
		}
	})
}

func hasDotDotSegment(s string) bool {
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// endpointParts takes a remote apart independently of the broker: user, lower-cased host,
// port, and path. ok is false for a spelling it does not read.
func endpointParts(s string) (user, host, port, path string, ok bool) {
	if _, isURL := urlForm(s); isURL {
		u, err := url.Parse(s)
		if err != nil {
			return
		}
		if u.User != nil {
			user = u.User.String()
		}
		return user, strings.ToLower(u.Hostname()), u.Port(), u.Path, true
	}
	colon := strings.IndexByte(s, ':')
	if colon < 0 {
		return
	}
	h, p := s[:colon], s[colon+1:]
	if at := strings.LastIndexByte(h, '@'); at >= 0 {
		user, h = h[:at], h[at+1:]
	}
	return user, strings.ToLower(strings.Trim(h, "[]")), "", p, true
}

func dotDots(s string) int {
	n := 0
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			n++
		}
	}
	return n
}

// FuzzEquivalentEndpoint pins equivalentEndpoint to the claim its comment makes: two different
// spellings are equated only when they name one host, port and user, and the paths differ by
// nothing a ".." segment could change.
func FuzzEquivalentEndpoint(f *testing.F) {
	for _, p := range [][2]string{
		{"git@github.com:o/r.git", "ssh://git@github.com/o/r"},
		{"https://github.com/o/r", "https://github.com/o/r.git/"},
		{"git@github.com:o/r", "git@github.com:o/../r"},
		{"git@github.com:o/r", "git@github.com:2222/o/r"},
		{"ssh://git@github.com/o/r", "ssh://git@github.com:22/o/r"},
		{"ssh://git@github.com/o/r", "ssh://root@github.com/o/r"},
		{"ssh://git@github.com/o/r", "ssh://git@gitlab.com/o/r"},
		{"https://github.com/o/r", "https://github.com/o/../r"},
		{"https://github.com/o/r", "https://u@github.com/o/r"},
	} {
		f.Add(p[0], p[1])
	}
	f.Fuzz(func(t *testing.T, a, b string) {
		if !equivalentEndpoint(a, b) {
			return
		}
		if !equivalentEndpoint(b, a) {
			t.Fatalf("equivalentEndpoint(%q, %q) is not symmetric", a, b)
		}
		if a == b {
			return
		}
		ua, ha, pa, patha, oka := endpointParts(a)
		ub, hb, pb, pathb, okb := endpointParts(b)
		if !oka || !okb {
			t.Fatalf("equated %q and %q, which an independent parse cannot read", a, b)
		}
		if ha != hb || pa != pb || ua != ub {
			t.Fatalf("equated %q and %q that differ in host, port or user: %q/%q/%q vs %q/%q/%q", a, b, ua, ha, pa, ub, hb, pb)
		}
		if dotDots(patha) != dotDots(pathb) {
			t.Fatalf("equated %q and %q that differ by a .. segment", a, b)
		}
	})
}

// FuzzJudgePush checks judge's two promises over any three refs and any cover verdicts: a ref
// outside refs/heads/ and refs/tags/ is always refused, and a push with one refused ref is
// refused whole.
func FuzzJudgePush(f *testing.F) {
	f.Add("refs/heads/a", "refs/tags/v1", "refs/heads/b", uint8(7), true)
	f.Add("refs/heads/a", "refs/notes/x", "refs/heads/b", uint8(7), true)
	f.Add("refs/heads/a", "HEAD", "refs/pull/1/head", uint8(7), true)
	f.Add("refs/heads/a", "refs/heads/b", "refs/heads/c", uint8(5), true)
	f.Add("refs/heads/a", "refs/heads/b", "refs/heads/c", uint8(7), false)
	f.Add("refs/heads", "refs/tag/x", "refs/REFS/heads/x", uint8(7), true)
	f.Add("", "refs/heads/", "refs/tags/", uint8(7), true)
	f.Fuzz(func(t *testing.T, r1, r2, r3 string, mask uint8, haveCover bool) {
		cmds := []gitproto.Command{{Ref: r1}, {Ref: r2}, {Ref: r3}}
		var cover coverer
		if haveCover {
			cover = func(c gitproto.Command) (string, string, bool) {
				for i, x := range cmds {
					if x.Ref == c.Ref {
						return "working-set", "x", mask>>uint(i)&1 == 1
					}
				}
				return "", "", false
			}
		}
		_, reasons, _ := judge(cmds, cover)
		if len(reasons) != len(cmds) {
			t.Fatalf("judge gave %d reasons for %d commands", len(reasons), len(cmds))
		}
		anyRefused := false
		for i, c := range cmds {
			outside := !strings.HasPrefix(c.Ref, "refs/heads/") && !strings.HasPrefix(c.Ref, "refs/tags/")
			if outside && reasons[i] == "" {
				t.Fatalf("judge covered %q, outside refs/heads/ and refs/tags/", c.Ref)
			}
			if reasons[i] != "" {
				anyRefused = true
			}
		}
		if anyRefused {
			for i, r := range reasons {
				if r == "" {
					t.Fatalf("judge refused a push but let %q through: %q", cmds[i].Ref, reasons)
				}
			}
		}
	})
}
