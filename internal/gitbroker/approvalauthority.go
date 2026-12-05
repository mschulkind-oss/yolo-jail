package gitbroker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokercore"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/gitproto"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// approvalauthority.go is the host's authority over a push that asks for approval
// (docs/reference/git-broker.md, GB-D8 and GB-D16 to GB-D23): what a request for one is, and
// the check every step of its life re-runs against the launch's live scope file: filing it,
// deciding it with `yolo approve`, and spending its grant.
//
// A push's request is the whole push (GB-D4, GB-D17): its argv is `git-receive-pack`, one
// "<old> <new> <ref>" per ref command, and one "push-option=<value>" per push option the push
// sends upstream (a server acts on them: GitLab merges or sets CI variables by them), its repository is the remote's identity
// (gitproto.Identity), and its stdin digest is that of nothing, since the new ids already name
// what the push sends. The answers are Allow once, Deny, Allow push to the refs for a time and
// Add the refs to the working set (GB-D16, GB-D26): Allow once is one use of that exact push,
// held by the workspace, for 15 minutes; the other two are entries per ref, in the working-set
// store (pushEntries).

// setPush is the request set of a push that asked for approval, and the audit set a push an
// Allow once covered falls in.
const setPush = "push"

// setFetch is the request set of a credentialed fetch that asked for approval.
const setFetch = "fetch"

// pushPolicy is every push request's fixed policy: Allow once is one use for 15 minutes
// (GB-D16), and `yolo approve --for <duration>` may run as long as MaxWindow (GB-D26).
var pushPolicy = brokerstore.Policy{Window: 15 * time.Minute, MaxWindow: 24 * time.Hour, Uses: 1}

// fetchPolicy is every fetch request's fixed policy: Allow once is one use for 15 minutes,
// and `yolo approve --for <duration>` may run as long as the 15-minute native read cap.
var fetchPolicy = brokerstore.Policy{Window: 15 * time.Minute, MaxWindow: 15 * time.Minute, Uses: 1}

// pushStdinDigest is a push request's stdin digest: SHA-256 of nothing.
var pushStdinDigest = func() string {
	sum := sha256.Sum256(nil)
	return hex.EncodeToString(sum[:])
}()

// pushOptionPrefix starts a push option's line in a push request's argv. A ref command's line
// starts with an object id, so the two never collide.
const pushOptionPrefix = "push-option="

// pushArgv is the canonical command of a push: `git-receive-pack`, then each ref command as
// "<old> <new> <ref>", then each push option as "push-option=<value>", each in the order the
// push sent them.
func pushArgv(cmds []gitproto.Command, opts []string) []string {
	argv := []string{serviceReceivePack}
	for _, c := range cmds {
		argv = append(argv, c.Old+" "+c.New+" "+c.Ref)
	}
	for _, o := range opts {
		argv = append(argv, pushOptionPrefix+o)
	}
	return argv
}

// checkPushArgv reports why argv is not a push request's command, or nil.
func checkPushArgv(argv []string) error {
	if len(argv) < 2 || argv[0] != serviceReceivePack {
		return errors.New("the request is not a push of at least one ref")
	}
	options := false
	for i, line := range argv[1:] {
		if o, ok := strings.CutPrefix(line, pushOptionPrefix); ok {
			if i == 0 || strings.ContainsAny(o, "\n\x00") {
				return errors.New("the request holds a malformed push option")
			}
			options = true
			continue
		}
		if options {
			return errors.New("the request holds a ref command after its push options")
		}
		f := strings.Split(line, " ")
		if len(f) != 3 || !objectID(f[0]) || !objectID(f[1]) {
			return errors.New("the request holds a malformed ref command")
		}
		if !strings.HasPrefix(f[2], "refs/heads/") && !strings.HasPrefix(f[2], "refs/tags/") {
			return errors.New("the request names a ref outside refs/heads/ and refs/tags/, which no approval covers")
		}
	}
	return nil
}

// objectID reports whether s is an object id as git writes one.
func objectID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// holderJail is the jail a launch's requests are filed under: the short hash of the container
// its scope file names. The broker serves that one jail, so the holder comes from the host's
// scope file, never from the connection.
func holderJail(sf brokerscope.File) string { return paths.JailShortHash(sf.Container) }

// revalidatePush is the push policy's revalidation of q against the scope file at path, bound
// as bound, while the broker lifetime start is live: the holder is that launch, the command is
// a push of refs under refs/heads/ and refs/tags/, the live scope still approves a remote of
// q's repository, and a read grant still covers it (BB-D108). It returns the fixed policy.
func revalidatePush(path string, bound brokerscope.File, start string, q brokerstore.Request) (brokerstore.Policy, error) {
	if q.HasScopedRoles() || q.ContextDigest != "" || q.ContextName != "" {
		return brokerstore.Policy{}, errors.New("native scoped operation approval is not active; retry through the supported native write path")
	}
	if q.Start != start || q.LaunchID != bound.LaunchID || q.Workspace != bound.Workspace || q.Jail != holderJail(bound) {
		return brokerstore.Policy{}, errors.New("The broker that filed this request has stopped or restarted, so nothing ran. Run the same command again; if it fails the same way, restart the jail.")
	}
	if q.Set != setPush || q.StdinDigest != pushStdinDigest {
		return brokerstore.Policy{}, errors.New("the request is not a git push request")
	}
	if err := checkPushArgv(q.Argv); err != nil {
		return brokerstore.Policy{}, err
	}
	f, err := brokercore.Live(Source, path, bound, start)
	if err != nil {
		return brokerstore.Policy{}, err
	}
	if f.Form != brokerscope.FormRemoteURL {
		return brokerstore.Policy{}, errors.New("scope file is not a remote-url scope")
	}
	if !repoInScope(f, q.Repo) {
		return brokerstore.Policy{}, fmt.Errorf("%s is no longer in this workspace's approved scope", q.Repo)
	}
	if !config.PolicyModelApproved(bound.Workspace, Source) {
		if !brokerscope.HoldsRead(f.Grants) || !brokerscope.ReadCovers(f.Grants, q.Repo, func(g, r string) bool { return g == r }) {
			return brokerstore.Policy{}, errors.New(config.BrokerNoReadRefusal(Source, ReadCapability, q.Repo, f.LiveScope))
		}
	}
	return pushPolicy, nil
}

func revalidateFetch(path string, bound brokerscope.File, start string, q brokerstore.Request) (brokerstore.Policy, error) {
	if q.Start != start || q.LaunchID != bound.LaunchID || q.Workspace != bound.Workspace || q.Jail != holderJail(bound) {
		return brokerstore.Policy{}, errors.New("The broker that filed this request has stopped or restarted, so nothing ran. Run the same command again; if it fails the same way, restart the jail.")
	}
	if q.Set != setFetch || q.StdinDigest != pushStdinDigest {
		return brokerstore.Policy{}, errors.New("the request is not a git fetch request")
	}
	if err := brokerstore.ValidateOperationBinding(q); err != nil {
		return brokerstore.Policy{}, err
	}
	if len(q.CallReads) != 1 || len(q.CallWrites) != 0 || q.ContextDigest != "" || q.ContextName != "" {
		return brokerstore.Policy{}, errors.New("the request does not name a single fetch read")
	}
	if len(q.Argv) != 2 || q.Argv[0] != serviceUploadPack || q.Argv[1] == "" {
		return brokerstore.Policy{}, errors.New("the request does not name a git fetch remote")
	}
	remoteURL := q.Argv[1]
	f, err := brokercore.Live(Source, path, bound, start)
	if err != nil {
		return brokerstore.Policy{}, err
	}
	if f.Form != brokerscope.FormRemoteURL {
		return brokerstore.Policy{}, errors.New("scope file is not a remote-url scope")
	}
	if !scopeContains(f, remoteURL) {
		return brokerstore.Policy{}, fmt.Errorf("%s is no longer in this workspace's approved scope", remoteURL)
	}
	if err := brokerscope.ValidateCurrentWithMatcher(path, bound, remoteURL, equivalentEndpoint); err != nil {
		return brokerstore.Policy{}, err
	}
	decision, denial, err := evaluateFetchDecision(f, remoteURL)
	if err != nil {
		return brokerstore.Policy{}, err
	}
	if decision == brokerpolicy.Refuse {
		return brokerstore.Policy{}, errors.New(denial)
	}
	return fetchPolicy, nil
}

// repoInScope reports whether a remote the scope approves has identity repo.
func repoInScope(f brokerscope.File, repo string) bool {
	for _, approved := range f.Repos {
		if id, err := gitproto.Identity(approved); err == nil && id == repo {
			return true
		}
	}
	return false
}

// ApprovalAuthority is the git store's revalidation for a host front end (`yolo approve`): it
// derives the scope file from the request's validated launch id, never from a path a caller
// gives, and confirms the request only while the broker lifetime that filed it is live.
func ApprovalAuthority(q brokerstore.Request) (brokerstore.Policy, error) {
	if q.LaunchID == "" || strings.ContainsAny(q.LaunchID, "/\\.") {
		return brokerstore.Policy{}, errors.New("This request does not name a valid jail launch, so nothing ran. Deny it, then have the agent run the command again.")
	}
	path := paths.BrokerScopeFile(Source, q.LaunchID)
	f, err := brokerscope.ReadFile(path)
	if err != nil {
		return brokerstore.Policy{}, err
	}
	if q.Set == setFetch {
		return revalidateFetch(path, f, q.Start, q)
	}
	return revalidatePush(path, f, q.Start, q)
}

// StoreAudit is the git store's required audit hook (brokercore.StoreAudit).
func StoreAudit(log *brokeraudit.Log) func(context.Context, string, brokerstore.Request, brokerstore.Grant) error {
	return brokercore.StoreAudit(log, Source)
}

// ApprovalStore is the git source's host store as a front end opens it: its revalidation is
// ApprovalAuthority, its per-ref answers are pushEntries, and every request, decision and spent
// grant is audited.
func ApprovalStore() *brokerstore.Store {
	return &brokerstore.Store{Dir: paths.BrokerSourceDir(Source), Source: Source, Revalidate: ApprovalAuthority, PublishRecords: true,
		Entries: pushEntries, NativeTimedPolicy: true, TimedLimit: approvalTimedLimit, Audit: StoreAudit(brokeraudit.Open(paths.BrokerAuditLog(), nil))}
}

func approvalTimedLimit(q brokerstore.Request) (brokerstore.TimedBound, error) {
	return brokercore.SelectedTimedLimit(Source, q)
}

// pushEntries is the timed working-set entries `yolo approve <id> --for <duration>` records for
// push request q: one per ref the request needed approval for (every ref when the request does
// not say), in q's workspace and repository (GB-D26). A tag's entry is of the tag kind.
func pushEntries(q brokerstore.Request) ([]brokerstore.WorkingEntry, error) {
	if q.HasScopedRoles() {
		return brokerstore.OperationEntries(q)
	}
	if err := checkPushArgv(q.Argv); err != nil {
		return nil, err
	}
	needed := map[string]bool{}
	for _, r := range q.NeedsApproval {
		needed[r] = true
	}
	var out []brokerstore.WorkingEntry
	for _, line := range q.Argv[1:] {
		if strings.HasPrefix(line, pushOptionPrefix) {
			continue
		}
		f := strings.Split(line, " ")
		c := gitproto.Command{Old: f[0], New: f[1], Ref: f[2]}
		if len(needed) > 0 && !needed[c.Ref] {
			continue
		}
		e := brokerstore.WorkingEntry{Workspace: q.Workspace, Repo: q.Repo, Kind: brokerstore.WorkingBranch, Resource: c.Ref, By: "human"}
		if strings.HasPrefix(c.Ref, "refs/tags/") {
			e.Kind = brokerstore.WorkingTag
		}
		out = append(out, e)
	}
	return out, nil
}

// pushRequest is the request a push of cmds to repo files from this broker, unfiled.
func (b *Broker) pushRequest(repo string, cmds []gitproto.Command, opts []string) brokerstore.Request {
	q := PushAsk(repo, cmds, opts, nil)
	q.Jail, q.Start, q.Workspace, q.LaunchID, q.Launch = holderJail(b.bound), b.start, b.bound.Workspace, b.bound.LaunchID, b.bound.JailLaunchID
	q.Digest = brokerstore.CommandDigest(q)
	return q
}

// PushAsk is what a push of cmds with the push options opts to repo asks the store, before a
// broker binds its jail, workspace and launch: the argv, set, policy and stdin digest, and, when
// needs (the refs nothing else covered) is non-nil, NeedsApproval and the About a request shows.
// pushRequest builds on it, and the approval fixtures' capture test
// (internal/cli/approvalcapture_test.go) files it, so a change here shows up as fixture drift.
func PushAsk(repo string, cmds []gitproto.Command, opts, needs []string) brokerstore.Request {
	q := brokerstore.Request{Argv: pushArgv(cmds, opts), Repo: repo, Set: setPush, Policy: pushPolicy,
		StdinDigest: pushStdinDigest}
	if needs != nil {
		q.NeedsApproval, q.About = needs, pushAbout(repo, cmds, needs)
	}
	return q
}

func fetchAbout(repo string) brokerstore.About {
	where := "a git remote"
	if repo != "" && brokerstore.SafeLabel(repo) {
		where = repo
	}
	return brokerstore.About{Action: "fetch", Target: where, Headline: "fetch from " + where}
}

func FetchAsk(remoteURL, repo string) brokerstore.Request {
	return brokerstore.Request{
		Argv:        []string{serviceUploadPack, remoteURL},
		Repo:        repo,
		Set:         setFetch,
		Policy:      fetchPolicy,
		StdinDigest: pushStdinDigest,
		CallReads:   []brokerstore.CallRead{{Cell: ReadCapability, Chain: []brokerstore.CallResource{{Type: "repo", ID: repo}}}},
		About:       fetchAbout(repo),
	}
}

func (b *Broker) fetchRequest(remoteURL, repo string) brokerstore.Request {
	q := FetchAsk(remoteURL, repo)
	q.Jail, q.Start, q.Workspace, q.LaunchID, q.Launch = holderJail(b.bound), b.start, b.bound.Workspace, b.bound.LaunchID, b.bound.JailLaunchID
	q.Digest = brokerstore.CommandDigest(q)
	return q
}
