// Sourced skill architecture and invariants: docs/reference/git-sourced-skills.md
package packsrc

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mschulkind-oss/yolo-jail/internal/nofollow"
	"github.com/mschulkind-oss/yolo-jail/internal/orderedpar"
	"github.com/mschulkind-oss/yolo-jail/internal/pluginpack"
)

const skillPayloadFormat = "1"
const skillEntryLimit = 32768
const skillByteLimit int64 = 256 << 20
const skillListingLimit = 16 << 20
const skillMarkerLimit = 1 << 20
const skillLinkLimit = 4096

// SkillState is a derived caller-local state, not stored in the shared record.
type SkillState string

const (
	SkillReady           SkillState = "READY"
	SkillRefused         SkillState = "REFUSED"
	SkillNotFetched      SkillState = "NOT FETCHED"
	SkillNotMaterialized SkillState = "NOT MATERIALIZED"
)

// SkillRequest is one immutable selected declaration, before any audience gating.
type SkillRequest struct {
	Label, Source, License string
	Projection             *SkillProjectionEvidence
	// StagedDir is used only for an already copied local/shipped carrier.
	StagedDir string
}

// SkillProjectionEvidence is resolver-produced row authority, never authored
// manifest or config vocabulary. A nil evidence value keeps whole-pack legacy
// marker validation unchanged.
type SkillProjectionEvidence struct {
	Mode, Kind, MarkerState   string
	PackRoot, Governor, Child string
	// Directory is a literal repository-relative direct-import path, separate
	// from the legacy address grammar. Manifest sourced rows leave it empty.
	Directory string
}

// SkillResolveOptions controls the grouped writer. Readers take only a record path.
type SkillResolveOptions struct {
	LockPath string
	Force    bool
	Now      func() time.Time
	Waiting  func(string)
	// Prior holds the results of a read pass this invocation already made. A group reuses its
	// validated plan only when the commit selected under the mirror lock equals the plan's commit
	// and the group's rows equal the rows the plan validated; otherwise the plan is validated in full.
	Prior []SkillPayloadResult
}

// SkillOmission records a whole-root omission; counts include omitted entries.
type SkillOmission struct{ Path, Reason string }

// SkillEntry is an object-validated entry. Data is not a checkout or a declared path.
type SkillEntry struct {
	Path, Mode, OID, Target string
	Size                    int64
	Data                    []byte
}

// SkillRowPlan is the validated selected registration content, before notch mapping.
type SkillRowPlan struct {
	Request           SkillRequest
	Kind, MarkerState string
	Path              string
	Marker            []byte
	Entries           []string
	LicenseName       string
	License           []byte
	LicenseNote       string
	Executables       int
}

// SkillPayloadPlan is the common pure object validation result used by both readers and writers.
type SkillPayloadPlan struct {
	Entries            []SkillEntry
	Omissions          []SkillOmission
	Rows               []SkillRowPlan
	ChargedEntries     int
	ChargedBytes       int64
	Files, Executables int
}

// SkillPayloadResult is ONE immutable result per repository/ref group for this invocation.
type SkillPayloadResult struct {
	Repo, Ref, Commit, Payload string
	State                      SkillState
	Reason, Warning            string
	Fetched                    bool
	Plan                       *SkillPayloadPlan
}

func (r SkillPayloadResult) Diagnostic(row string) string {
	if r.State == SkillNotMaterialized {
		return row + ": not materialized — objects present and valid; published payload absent; the next fresh launch or host writer rematerializes from local objects"
	}
	if r.State == SkillReady {
		return row + ": ready at " + r.Commit
	}
	if r.State == SkillNotFetched {
		return row + ": not fetched — " + r.Reason + "; run yolo pack install"
	}
	return row + ": refused at commit " + r.Commit + " — " + r.Reason + "; every selection naming this repository/ref shares the record; pin source to a usable full commit or correct/remove the row (yolo pack update helps only if upstream moved)"
}

// SkillPayloadPath is outside pack trees and agent discovery roots, shared across refs/aliases.
func (s *Store) SkillPayloadPath(repo, commit string) string {
	return filepath.Join(s.Dir, "skill-payloads", SkillPayloadIdentity(repo, commit))
}

type skillGroup struct {
	addr Addr
	rows []SkillRequest
}

func groupSkillRequests(rows []SkillRequest) ([]skillGroup, error) {
	var groups []skillGroup
	index := map[string]int{}
	for _, r := range rows {
		a, err := Parse(r.Source)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", r.Label, err)
		}
		directory := a.Path
		if r.Projection != nil && r.Projection.Directory != "" {
			directory = r.Projection.Directory
		}
		if a.Kind != KindGit || (directory == "" || directory == ".") && (r.Projection == nil || r.Projection.Mode != "raw" || r.Projection.Kind != "marker") {
			return nil, fmt.Errorf("%s: source needs a non-root Git skill directory — correct the skills row", r.Label)
		}
		key := skillPair(a.Repo, a.Ref)
		if i, ok := index[key]; ok {
			groups[i].rows = append(groups[i].rows, r)
		} else {
			index[key] = len(groups)
			groups = append(groups, skillGroup{addr: a, rows: []SkillRequest{r}})
		}
	}
	return groups, nil
}

// ReadSkillPayloads reads one record snapshot, with no lock, fetch, stamp or write.
// A complete valid object tree but absent published payload is NOT MATERIALIZED.
func (s *Store) ReadSkillPayloads(rows []SkillRequest, lockPath string) []SkillPayloadResult {
	groups, err := groupSkillRequests(rows)
	if err != nil {
		return []SkillPayloadResult{{State: SkillRefused, Reason: err.Error()}}
	}
	l, err := loadSkillsLock(lockPath)
	var results []SkillPayloadResult
	for _, g := range groups {
		r := SkillPayloadResult{Repo: g.addr.Repo, Ref: g.addr.Ref, State: SkillNotFetched, Reason: "no shared record"}
		if err != nil {
			r.State = SkillRefused
			r.Reason = err.Error()
		} else if record, ok := l.Pairs[skillPair(r.Repo, r.Ref)]; ok {
			r = s.inspectSkillGroup(g, record.Commit)
		}
		results = append(results, r)
	}
	return results
}

// ResolveSkillPayloads snapshots all requests, groups across declaring packs, and
// serializes each entire group under ONE mirror lock. It never calls checkout Refresh.
func (s *Store) ResolveSkillPayloads(rows []SkillRequest, opts SkillResolveOptions) []SkillPayloadResult {
	rows = append([]SkillRequest(nil), rows...)
	groups, err := groupSkillRequests(rows)
	if err != nil {
		return []SkillPayloadResult{{State: SkillRefused, Reason: err.Error()}}
	}
	// Groups are independent pairs behind their own mirror locks and one record lock, so
	// their fetches overlap; results stay in group order.
	if opts.Waiting != nil {
		var mu sync.Mutex
		waiting := opts.Waiting
		opts.Waiting = func(msg string) {
			mu.Lock()
			defer mu.Unlock()
			waiting(msg)
		}
	}
	return orderedpar.Map(skillGroupResolves, groups, func(g skillGroup) SkillPayloadResult {
		return s.resolveSkillGroup(g, opts)
	})
}

// skillGroupResolves bounds how many repo/ref groups ResolveSkillPayloads resolves at once.
const skillGroupResolves = 4

func (s *Store) resolveSkillGroup(g skillGroup, opts SkillResolveOptions) SkillPayloadResult {
	r := SkillPayloadResult{Repo: g.addr.Repo, Ref: g.addr.Ref, State: SkillNotFetched, Reason: "no shared record"}
	unlock, err := s.lockMirror(r.Repo, opts.Waiting)
	if err != nil {
		r.Reason = err.Error()
		return r
	}
	defer unlock()
	l, err := loadSkillsLock(opts.LockPath)
	if err != nil {
		r.State = SkillRefused
		r.Reason = err.Error()
		return r
	}
	record, recorded := l.Pairs[skillPair(r.Repo, r.Ref)]
	now := time.Now()
	if opts.Now != nil {
		now = opts.Now()
	}
	eligible := !recorded || opts.Force
	mirror := s.mirrorPath(r.Repo)
	if recorded && !opts.Force && !isFullSHA(r.Ref) {
		kind, name, _, e := s.classifyRef(mirror, r.Ref)
		if e != nil {
			r.Warning = "could not classify ref: " + e.Error()
		} else if kind == refUnresolved && record.Kind == "branch" {
			eligible = true
		} else if kind == refBranch {
			// The same probe the pack refresh takes (LPC-D16): fetch only a branch the remote moved.
			// An unanswered probe keeps the recorded payload and says why.
			pb, cancelProbe := s.newBudget()
			moved, perr := s.probeMoved(pb, r.Repo, []refPre{{kind: kind, name: name, local: record.Commit}}, []int{0}, false)
			cancelProbe()
			if perr != nil {
				r.Warning = oneLine(perr)
			}
			eligible = moved
		}
	}
	var candidate string
	var candidateErr error
	if eligible {
		b, cancel := s.newBudget()
		defer cancel()
		// Eligibility is already settled. fetchStep's always arm supplies transport,
		// fsck, pair stamps and tag restoration, not its extra missing-local-ref trigger.
		step := s.fetchStep(b, r.Repo, []Addr{g.addr}, fetchMode{always: true, keepTags: !opts.Force, sourced: true}, now)
		r.Fetched = step.fetched
		candidateErr = step.fetchErr
		if candidateErr == nil {
			candidate, candidateErr = s.revParse(mirror, r.Ref)
			if candidateErr == nil && candidate != "" {
				candidateErr = s.acquireSkillBlobs(b, mirror, candidate)
			} else if candidateErr == nil {
				candidateErr = fmt.Errorf("ref %s names no commit after successful transport — correct source or choose an existing ref", r.Ref)
			}
			var networkFailure *skillBlobFetchError
			if !errors.As(candidateErr, &networkFailure) {
				s.writeStamp(g.addr, now)
			}
		}
	}
	if candidate != "" && candidateErr == nil {
		c := s.inspectSkillGroupPrior(g, candidate, opts.Prior)
		if c.State == SkillReady || c.State == SkillNotMaterialized {
			_, payloadErr := os.Lstat(c.Payload)
			created := os.IsNotExist(payloadErr)
			if err = s.publishSkillPayload(c.Payload, c.Plan); err == nil {
				kind, _, _, kindErr := s.classifyRef(mirror, r.Ref)
				if kindErr != nil {
					err = kindErr
				} else {
					err = s.saveSkillRecord(opts.LockPath, SkillRecord{Repo: r.Repo, Ref: r.Ref, Commit: candidate, Kind: skillRefKind(kind)}, opts.Waiting)
				}
			}
			if err == nil {
				c.State = SkillReady
				c.Fetched = r.Fetched
				return c
			}
			if created {
				_ = RemoveSealedSkillTree(s.Dir, c.Payload)
			}
			candidateErr = err
		} else {
			candidateErr = errors.New(c.Reason)
		}
	}
	if recorded {
		fallback := s.inspectSkillGroupPrior(g, record.Commit, opts.Prior)
		fallback.Fetched = r.Fetched
		if fallback.State == SkillNotMaterialized {
			if err = s.publishSkillPayload(fallback.Payload, fallback.Plan); err != nil {
				fallback.State = SkillRefused
				fallback.Reason = err.Error()
			} else {
				fallback.State = SkillReady
			}
		}
		if candidateErr != nil {
			fallback.Warning = fmt.Sprintf("could not use candidate %s (%s) — recorded %s revalidated for this entire selected group", candidate, candidateErr, record.Commit)
		}
		if r.Warning != "" {
			fallback.Warning = r.Warning
		}
		return fallback
	}
	if candidateErr != nil {
		r.Reason = candidateErr.Error()
	}
	if candidate != "" {
		r.Commit = candidate
		r.Payload = s.SkillPayloadPath(r.Repo, candidate)
		r.State = SkillRefused
	}
	return r
}

var errSkillObjectsMissing = errors.New("sourced skill objects absent")

func (s *Store) inspectSkillGroup(g skillGroup, commit string) SkillPayloadResult {
	r := SkillPayloadResult{Repo: g.addr.Repo, Ref: g.addr.Ref, Commit: commit, Payload: s.SkillPayloadPath(g.addr.Repo, commit)}
	plan, err := s.planSkillPayload(s.mirrorPath(g.addr.Repo), commit, g.rows)
	if err != nil {
		r.State = SkillRefused
		r.Reason = err.Error()
		if errors.Is(err, errSkillObjectsMissing) {
			r.State = SkillNotFetched
		}
		return r
	}
	return s.inspectSkillPlan(g, commit, plan)
}

// inspectSkillGroupPrior is inspectSkillGroup that reuses a plan from prior (this invocation's
// read pass) when that plan is for the same repository, ref and commit and validated exactly the
// group's rows. Objects of a full commit are immutable, so the plan's validation still holds; the
// payload on disk is still checked against it. Any other case validates the commit in full.
func (s *Store) inspectSkillGroupPrior(g skillGroup, commit string, prior []SkillPayloadResult) SkillPayloadResult {
	for _, p := range prior {
		if p.Repo != g.addr.Repo || p.Ref != g.addr.Ref || p.Commit != commit || p.Plan == nil {
			continue
		}
		if skillPlanValidatedRows(p.Plan, g.rows) {
			return s.inspectSkillPlan(g, commit, p.Plan)
		}
		break
	}
	return s.inspectSkillGroup(g, commit)
}

// skillPlanValidatedRows reports whether plan validated exactly rows, in order.
func skillPlanValidatedRows(plan *SkillPayloadPlan, rows []SkillRequest) bool {
	if len(plan.Rows) != len(rows) {
		return false
	}
	for i := range rows {
		if !reflect.DeepEqual(plan.Rows[i].Request, rows[i]) {
			return false
		}
	}
	return true
}

// inspectSkillPlan classifies the published payload of commit against an already validated plan.
func (s *Store) inspectSkillPlan(g skillGroup, commit string, plan *SkillPayloadPlan) SkillPayloadResult {
	r := SkillPayloadResult{Repo: g.addr.Repo, Ref: g.addr.Ref, Commit: commit, Payload: s.SkillPayloadPath(g.addr.Repo, commit)}
	r.Plan = plan
	fi, err := os.Lstat(r.Payload)
	if os.IsNotExist(err) {
		r.State = SkillNotMaterialized
		return r
	}
	if err != nil || !fi.IsDir() {
		r.State = SkillRefused
		r.Reason = "published payload is not a regular directory — remove the damaged payload and run yolo pack install"
		return r
	}
	if err := s.verifySkillPayload(r.Payload, plan); err != nil {
		r.State = SkillRefused
		r.Reason = fmt.Sprintf("published payload invalid: %v — remove the damaged payload and run yolo pack install", err)
		return r
	}
	r.State = SkillReady
	return r
}

// limitedOutput bounds stdout while the subprocess streams; a bound is not an
// allocation after an unbounded Output call. Git's usual deadline/cancellation applies.
func (s *Store) skillObjectRead(mirror string, limit int, args ...string) ([]byte, error) {
	b, cancel := s.newBudget()
	defer cancel()
	cmd := s.gitCmd(b.ctx, mirror, args...)
	isolateSkillGit(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if !mirrorExists(mirror) {
		return nil, fmt.Errorf("%w: local copy of the repository at %s is missing", errSkillObjectsMissing, mirror)
	}
	if err = cmd.Start(); err != nil {
		if errors.Is(err, os.ErrNotExist) && !mirrorExists(mirror) {
			return nil, fmt.Errorf("%w: local copy of the repository at %s is missing", errSkillObjectsMissing, mirror)
		}
		return nil, fmt.Errorf("%w: %v", errSkillObjectsMissing, err)
	}
	data, readErr := io.ReadAll(io.LimitReader(stdout, int64(limit)+1))
	if len(data) > limit || readErr != nil {
		cancel()
	}
	err = cmd.Wait()
	if len(data) > limit {
		return nil, fmt.Errorf("object output %d exceeds bound %d — choose a smaller repository", len(data), limit)
	}
	if readErr != nil {
		return nil, readErr
	}
	if err != nil {
		return nil, fmt.Errorf("%w: git %s: %s", errSkillObjectsMissing, args[0], strings.TrimSpace(stderr.String()))
	}
	return data, nil
}

func (s *Store) planSkillPayload(mirror, commit string, rows []SkillRequest) (*SkillPayloadPlan, error) {
	listing, err := s.skillObjectRead(mirror, skillListingLimit, "ls-tree", "-r", "-t", "-l", "-z", commit)
	if err != nil {
		return nil, err
	}
	p := &SkillPayloadPlan{}
	for _, rec := range bytes.Split(listing, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		meta, name, ok := strings.Cut(string(rec), "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 4 || !skillCleanPath(name) {
			return nil, fmt.Errorf("invalid Git tree entry %q — correct the repository tree", rec)
		}
		e := SkillEntry{Path: name, Mode: fields[0], OID: fields[2]}
		if fields[3] != "-" {
			e.Size, err = strconv.ParseInt(fields[3], 10, 64)
			if err != nil {
				return nil, fmt.Errorf("%w: blob size for %s", errSkillObjectsMissing, name)
			}
		}
		p.ChargedEntries++
		p.ChargedBytes += e.Size
		if p.ChargedEntries > skillEntryLimit {
			return nil, fmt.Errorf("payload entries %d exceed bound %d — choose a smaller repository", p.ChargedEntries, skillEntryLimit)
		}
		if p.ChargedBytes > skillByteLimit {
			return nil, fmt.Errorf("payload bytes %d exceed bound %d — choose a smaller repository", p.ChargedBytes, skillByteLimit)
		}
		p.Entries = append(p.Entries, e)
	}
	// Charge every blob before reading any, including entries that will be omitted.
	if err := s.readSkillBlobs(mirror, p.Entries); err != nil {
		return nil, err
	}
	for i := range p.Entries {
		e := &p.Entries[i]
		if e.Mode == "120000" {
			e.Target = string(e.Data)
			if len(e.Target) > skillLinkLimit {
				return nil, fmt.Errorf("link target %s has %d bytes, bound %d — shorten it", e.Path, len(e.Target), skillLinkLimit)
			}
		}
	}
	return validateSkillPayloadPlan(p, rows)
}

// Unicode simple-fold classes include variants (such as both sigmas) that
// lowercasing alone misses. Preserve invalid UTF-8 bytes in Git path names.
func skillCaseNameKey(name string) string {
	var b strings.Builder
	for len(name) > 0 {
		r, n := utf8.DecodeRuneInString(name)
		if r == utf8.RuneError && n == 1 {
			b.WriteByte(name[0])
			name = name[1:]
			continue
		}
		smallest := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			if next < smallest {
				smallest = next
			}
		}
		b.WriteRune(smallest)
		name = name[n:]
	}
	return b.String()
}

func validateSkillPayloadPlan(p *SkillPayloadPlan, rows []SkillRequest) (*SkillPayloadPlan, error) {
	entries := map[string]*SkillEntry{}
	for i := range p.Entries {
		e := &p.Entries[i]
		entries[e.Path] = e
	}
	omitted := map[string]string{}
	caseGroups := map[string][]string{}
	for _, e := range p.Entries {
		key := path.Dir(e.Path) + "/" + skillCaseNameKey(path.Base(e.Path))
		caseGroups[key] = append(caseGroups[key], e.Path)
	}
	for _, group := range caseGroups {
		if len(group) > 1 {
			sort.Strings(group)
			for _, name := range group {
				omitted[name] = "case-collision group {" + strings.Join(group, ", ") + "}"
			}
		}
	}
	for _, e := range p.Entries {
		switch e.Mode {
		case "040000", "100644", "100755":
		case "120000":
			if _, err := resolveSkillPath(entries, e.Path, "", true); err != nil {
				omitted[e.Path] = err.Error()
			}
		default:
			omitted[e.Path] = "unsupported mode " + e.Mode
		}
	}
	// Descendants of omitted directories and links to omitted targets are omitted
	// too. Never follow a payload link on disk or keep a case group for a selected row.
	for changed := true; changed; {
		changed = false
		for _, e := range p.Entries {
			if _, ok := omitted[e.Path]; ok {
				continue
			}
			for a := path.Dir(e.Path); a != "."; a = path.Dir(a) {
				if why, ok := omitted[a]; ok {
					omitted[e.Path] = "ancestor " + a + " omitted by " + why
					changed = true
					break
				}
			}
			if _, ok := omitted[e.Path]; ok {
				continue
			}
			if e.Mode == "120000" {
				if _, err := resolveEffectiveSkillPath(entries, omitted, e.Path, "", true); err != nil {
					omitted[e.Path] = err.Error()
					changed = true
				}
			}
		}
	}
	for _, request := range rows {
		a, _ := Parse(request.Source)
		dir := a.Path
		if request.Projection != nil && request.Projection.Directory != "" {
			dir = request.Projection.Directory
		}
		if request.StagedDir != "" {
			dir = request.StagedDir
		}
		if dir == "" {
			dir = "."
		}
		row, err := validateSkillRow(entries, omitted, request, dir)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", request.Label, err)
		}
		p.Rows = append(p.Rows, row)
	}
	var kept []SkillEntry
	for _, e := range p.Entries {
		if reason, ok := omitted[e.Path]; ok {
			p.Omissions = append(p.Omissions, SkillOmission{Path: e.Path, Reason: reason})
			continue
		}
		kept = append(kept, e)
		if e.Mode == "100644" || e.Mode == "100755" {
			p.Files++
			if e.Mode == "100755" {
				p.Executables++
			}
		}
	}
	p.Entries = kept
	return p, nil
}

func skillCleanPath(p string) bool {
	return p != "" && p != "." && !strings.HasPrefix(p, "/") && path.Clean(p) == p && !strings.ContainsRune(p, '\x00') && !strings.Contains("/"+p+"/", "/../")
}
func skillWithin(scope, p string) bool {
	return scope == "" || scope == "." || p == scope || strings.HasPrefix(p, scope+"/")
}

// resolveSkillPath walks Git entries, not the filesystem. Supporting cycles are
// kept; selected-directory cycles are refused. A link's target is bounded before use.
func resolveSkillPath(entries map[string]*SkillEntry, p, scope string, allowCycle bool) (string, error) {
	return resolveEffectiveSkillPath(entries, nil, p, scope, allowCycle)
}

func resolveEffectiveSkillPath(entries map[string]*SkillEntry, omitted map[string]string, p, scope string, allowCycle bool) (string, error) {
	seen := map[string]bool{}
	for {
		if p == "." && scope == "" {
			return p, nil
		}
		if !skillWithin(scope, p) {
			return "", fmt.Errorf("link escapes selected directory %s", scope)
		}
		segs := strings.Split(p, "/")
		restart := false
		for i := range segs {
			prefix := strings.Join(segs[:i+1], "/")
			if why, ok := omitted[prefix]; ok {
				return "", fmt.Errorf("link path %s omitted by %s", prefix, why)
			}
			e := entries[prefix]
			if e == nil {
				return "", fmt.Errorf("dangling link path %s", prefix)
			}
			if e.Mode == "120000" {
				if len(e.Target) > skillLinkLimit {
					return "", fmt.Errorf("link target %s has %d bytes, bound %d — shorten it", prefix, len(e.Target), skillLinkLimit)
				}
				if strings.HasPrefix(e.Target, "/") || strings.ContainsRune(e.Target, '\x00') {
					return "", fmt.Errorf("absolute or invalid link %s", prefix)
				}
				if seen[prefix] {
					if allowCycle {
						return prefix, nil
					}
					return "", fmt.Errorf("cyclic link %s", prefix)
				}
				seen[prefix] = true
				target := path.Clean(path.Join(path.Dir(prefix), e.Target))
				if target == ".." || strings.HasPrefix(target, "../") {
					return "", fmt.Errorf("link %s escapes repository root", prefix)
				}
				if !skillWithin(scope, target) {
					return "", fmt.Errorf("link %s escapes selected directory %s", prefix, scope)
				}
				if i+1 < len(segs) {
					target = path.Join(target, strings.Join(segs[i+1:], "/"))
				}
				p = target
				restart = true
				break
			}
			if i+1 < len(segs) && e.Mode != "040000" {
				return "", fmt.Errorf("path crosses non-directory %s", prefix)
			}
		}
		if !restart {
			return p, nil
		}
	}
}

func validateSkillRow(entries map[string]*SkillEntry, omitted map[string]string, request SkillRequest, dir string) (SkillRowPlan, error) {
	row := SkillRowPlan{Request: request, Path: dir, Kind: "marker", MarkerState: "present"}
	if evidence := request.Projection; evidence != nil {
		if evidence.Directory != "" && ScopedPath(evidence.Directory, true) != nil {
			return row, fmt.Errorf("invalid literal projection directory; resolve the selection again")
		}
		if evidence.Mode != "raw" && evidence.Mode != "typed" || evidence.Kind != "marker" && evidence.Kind != "directory" || evidence.MarkerState != "present" && evidence.MarkerState != "absent" {
			return row, fmt.Errorf("unknown/missing projection row kind or marker state; resolve the selection again")
		}
		if evidence.Kind == "directory" {
			if ScopedPath(evidence.PackRoot, true) != nil || ScopedPath(evidence.Governor, false) != nil || evidence.Child == "." || evidence.Child == ".." || evidence.Child == "" || strings.ContainsAny(evidence.Child, "/\\\x00") {
				return row, fmt.Errorf("invalid typed directory eligibility paths; resolve the selection again")
			}
			if evidence.Mode != "typed" || evidence.Governor == "" || evidence.Child == "" || path.Dir(dir) != path.Join(evidence.PackRoot, evidence.Governor) || path.Base(dir) != evidence.Child {
				return row, fmt.Errorf("directory row is not an immediate child of its typed governor; resolve the selection again")
			}
		} else if evidence.MarkerState != "present" {
			return row, fmt.Errorf("marker rows require a present direct regular SKILL.md; repair the marker")
		}
		if evidence.Kind == "directory" && pluginpack.IsPluginContent(func(rel string) ([]byte, error) {
			resolved, err := resolveSkillPath(entries, path.Join(dir, rel), dir, false)
			if err != nil {
				return nil, err
			}
			entry := entries[resolved]
			if entry == nil || entry.Mode != "100644" && entry.Mode != "100755" {
				return nil, fmt.Errorf("not a regular plugin manifest")
			}
			return entry.Data, nil
		}) {
			return row, fmt.Errorf("directory-kind row is a plugin wrapper; import its pack whole")
		}
		row.Kind, row.MarkerState = evidence.Kind, evidence.MarkerState
	}
	for prefix := dir; prefix != "."; prefix = path.Dir(prefix) {
		if e := entries[prefix]; e == nil || e.Mode != "040000" {
			return row, fmt.Errorf("selected path %s absent or crosses a symlink/gitlink — select a real skill directory", prefix)
		}
	}
	for _, e := range entries {
		if !skillWithin(dir, e.Path) {
			continue
		}
		switch e.Mode {
		case "040000", "100644", "100755":
		case "120000":
			if _, err := resolveSkillPath(entries, e.Path, dir, false); err != nil {
				return row, err
			}
		default:
			return row, fmt.Errorf("selected path %s has unsupported mode %s", e.Path, e.Mode)
		}
		if why, ok := omitted[e.Path]; ok {
			return row, fmt.Errorf("selected path %s omitted by %s", e.Path, why)
		}
		if e.Mode == "100755" {
			row.Executables++
		}
		if path.Dir(e.Path) == dir && path.Base(e.Path) != "SKILL.md" {
			row.Entries = append(row.Entries, path.Base(e.Path))
		}
	}
	markerPath := path.Join(dir, "SKILL.md")
	var e *SkillEntry
	if request.Projection != nil {
		e = entries[markerPath]
		if row.MarkerState == "absent" {
			if e != nil {
				return row, fmt.Errorf("absent marker state disagrees with SKILL.md entry; resolve the selection again")
			}
		} else if e == nil || e.Mode != "100644" && e.Mode != "100755" {
			return row, fmt.Errorf("SKILL.md must be a direct regular blob; repair %s", dir)
		}
	} else {
		marker, err := resolveSkillPath(entries, markerPath, dir, false)
		if err != nil {
			return row, fmt.Errorf("SKILL.md: %w", err)
		}
		e = entries[marker]
		if e.Mode != "100644" && e.Mode != "100755" {
			return row, fmt.Errorf("SKILL.md must resolve to a regular blob — correct %s", dir)
		}
	}
	if e != nil {
		if e.Size > skillMarkerLimit {
			return row, fmt.Errorf("SKILL.md bytes %d exceed bound %d — shorten the marker", e.Size, skillMarkerLimit)
		}
		row.Marker = e.Data
	}
	licensePath := request.License
	names := []string{"LICENSE", "LICENSE.md", "LICENSE.txt", "COPYING"}
	if request.Projection != nil && licensePath == "" {
		var own, root []string
		for _, name := range names {
			if entries[path.Join(dir, name)] != nil {
				own = append(own, path.Join(dir, name))
			}
			if entries[name] != nil {
				root = append(root, name)
			}
		}
		if len(own) > 1 {
			return row, fmt.Errorf("conflicting selected licenses %v; keep one conventional license", own)
		}
		if len(own) == 1 {
			resolved, err := resolveEffectiveSkillPath(entries, omitted, own[0], dir, false)
			if err != nil {
				return row, fmt.Errorf("license %s: %w", own[0], err)
			}
			entry := entries[resolved]
			if entry == nil || entry.Mode != "100644" && entry.Mode != "100755" || entry.Size > skillMarkerLimit {
				return row, fmt.Errorf("selected license %s is unsafe or oversized; repair the license", own[0])
			}
			row.LicenseNote = path.Base(own[0]) + " already in selected directory; no license added"
			sort.Strings(row.Entries)
			return row, nil
		}
		if len(root) > 1 {
			return row, fmt.Errorf("conflicting root licenses %v; keep one conventional license", root)
		}
		if len(root) == 1 {
			licensePath = root[0]
		}
	}
	if licensePath == "" {
		for _, n := range names {
			if entries[path.Join(dir, n)] != nil {
				row.LicenseNote = n + " already in selected skill; no license added"
				sort.Strings(row.Entries)
				return row, nil
			}
		}
		for _, n := range names {
			if e := entries[n]; e != nil && (e.Mode == "100644" || e.Mode == "100755") {
				licensePath = n
				break
			}
		}
	}
	if licensePath == "" {
		row.LicenseNote = "no license file found"
		sort.Strings(row.Entries)
		return row, nil
	}
	resolved, err := resolveEffectiveSkillPath(entries, omitted, licensePath, "", false)
	if err != nil {
		return row, fmt.Errorf("license %s: %w", licensePath, err)
	}
	if why, ok := omitted[resolved]; ok {
		return row, fmt.Errorf("license %s omitted by %s", resolved, why)
	}
	e = entries[resolved]
	if e.Mode != "100644" && e.Mode != "100755" {
		return row, fmt.Errorf("license %s is not a regular blob — correct license", licensePath)
	}
	if e.Size > skillMarkerLimit {
		return row, fmt.Errorf("license bytes %d exceed bound %d — choose a smaller license file", e.Size, skillMarkerLimit)
	}
	row.LicenseName = path.Base(licensePath)
	for name := range entries {
		if path.Dir(name) == dir && strings.EqualFold(path.Base(name), row.LicenseName) {
			return row, fmt.Errorf("license basename %s conflicts with skill entry %s — choose another license path or remove the conflict", row.LicenseName, name)
		}
	}
	row.License = e.Data
	row.LicenseNote = "added repository " + licensePath + " as private " + row.LicenseName
	sort.Strings(row.Entries)
	return row, nil
}

func (s *Store) publishSkillPayload(dest string, p *SkillPayloadPlan) error {
	return s.publishSkillPayloadFrom("", dest, p)
}

func (s *Store) publishSkillPayloadFrom(src, dest string, p *SkillPayloadPlan) error {
	if err := os.MkdirAll(s.Dir, 0755); err != nil {
		return err
	}
	base, err := os.OpenRoot(s.Dir)
	if err != nil {
		return err
	}
	defer base.Close()
	parent, err := filepath.Rel(s.Dir, filepath.Dir(dest))
	if err != nil || !filepath.IsLocal(parent) {
		return fmt.Errorf("payload destination is outside its owned store")
	}
	if existing, e := base.Lstat(parent); e == nil && !existing.IsDir() {
		return fmt.Errorf("payload parent %s is a symlink or not a directory — replace it with a real directory and run yolo pack install", parent)
	}
	if err := base.MkdirAll(parent, 0755); err != nil {
		return fmt.Errorf("cannot create payload parent %s: %w — replace any linked ancestor with a real directory and run yolo pack install", parent, err)
	}
	fi, err := base.Lstat(parent)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("payload parent %s is a symlink or not a directory — replace the link with a real directory and run yolo pack install", parent)
	}
	published, err := base.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer published.Close()
	got, err := published.Stat(".")
	if err != nil || !os.SameFile(fi, got) {
		return fmt.Errorf("payload parent changed — retry yolo pack install")
	}
	leaf := filepath.Base(dest)
	if fi, err := published.Lstat(leaf); err == nil {
		if fi.IsDir() {
			return s.verifySkillPayload(dest, p)
		}
		return fmt.Errorf("payload %s is not a directory — remove it and run yolo pack install", dest)
	} else if !os.IsNotExist(err) {
		return err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	temp := ".payload-" + hex.EncodeToString(nonce[:])
	if err := published.Mkdir(temp, 0700); err != nil {
		return err
	}
	scratchPath := filepath.Join(s.Dir, parent, temp)
	defer func() { _ = RemoveSealedSkillTree(s.Dir, scratchPath) }()
	scratch, err := published.OpenRoot(temp)
	if err != nil {
		return err
	}
	defer scratch.Close()
	var dirs []string
	for _, e := range p.Entries {
		rel := filepath.FromSlash(e.Path)
		if err := scratch.MkdirAll(filepath.Dir(rel), 0755); err != nil {
			return err
		}
		switch e.Mode {
		case "040000":
			err = scratch.MkdirAll(rel, 0755)
			dirs = append(dirs, rel)
		case "120000":
			err = scratch.Symlink(e.Target, rel)
		default:
			mode := os.FileMode(0444)
			if e.Mode == "100755" {
				mode = 0555
			}
			if src != "" {
				err = copySkillPayloadFile(src, scratchPath, rel, mode, e.Data)
				break
			}
			var f *os.File
			f, err = scratch.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
			if err == nil {
				_, err = f.Write(e.Data)
				closeErr := f.Close()
				if err == nil {
					err = closeErr
				}
				if err == nil {
					err = scratch.Chmod(rel, mode)
				}
			}
		}
		if err != nil {
			return err
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dirs)))
	for _, dir := range append(dirs, ".") {
		if err := scratch.Chmod(dir, 0555); err != nil {
			return err
		}
	}
	if err := s.parentCtx().Err(); err != nil {
		return err
	}
	if err := published.Rename(temp, leaf); err != nil {
		if fi, e := published.Lstat(leaf); e == nil && fi.IsDir() {
			return s.verifySkillPayload(dest, p)
		}
		return err
	}
	// Prove the winner and its physical ancestors, including our own publication.
	return s.verifySkillPayload(dest, p)
}

func isolateSkillGit(cmd *exec.Cmd) {
	var env []string
	for _, v := range cmd.Env {
		if !strings.HasPrefix(v, "GIT_CONFIG_") {
			env = append(env, v)
		}
	}
	cmd.Env = append(env, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_NO_LAZY_FETCH=1")
}

// readSkillBlobs is one bounded batch, not one process per file. The listing's
// entire charged size was checked before this reads any bytes, omitted ones included.
func (s *Store) readSkillBlobs(mirror string, entries []SkillEntry) error {
	var input strings.Builder
	var requested []*SkillEntry
	for i := range entries {
		e := &entries[i]
		if e.Mode != "040000" && e.Mode != "160000" {
			input.WriteString(e.OID + "\n")
			requested = append(requested, e)
		}
	}
	if len(requested) == 0 {
		return nil
	}
	b, cancel := s.newBudget()
	defer cancel()
	cmd := s.gitCmd(b.ctx, mirror, "cat-file", "--batch")
	isolateSkillGit(cmd)
	cmd.Stdin = strings.NewReader(input.String())
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if !mirrorExists(mirror) {
		return fmt.Errorf("%w: local copy of the repository at %s is missing", errSkillObjectsMissing, mirror)
	}
	if err = cmd.Start(); err != nil {
		if errors.Is(err, os.ErrNotExist) && !mirrorExists(mirror) {
			return fmt.Errorf("%w: local copy of the repository at %s is missing", errSkillObjectsMissing, mirror)
		}
		return fmt.Errorf("%w: %v", errSkillObjectsMissing, err)
	}
	r := bufio.NewReader(stdout)
	var readErr error
	for _, e := range requested {
		header, err := r.ReadString('\n')
		if err != nil {
			readErr = err
			break
		}
		fields := strings.Fields(header)
		if len(fields) != 3 || fields[0] != e.OID || fields[1] != "blob" || fields[2] != strconv.FormatInt(e.Size, 10) {
			readErr = fmt.Errorf("%w: %s", errSkillObjectsMissing, strings.TrimSpace(header))
			break
		}
		e.Data = make([]byte, int(e.Size))
		if _, err = io.ReadFull(r, e.Data); err != nil {
			readErr = err
			break
		}
		if next, err := r.ReadByte(); err != nil || next != '\n' {
			readErr = fmt.Errorf("invalid blob batch for %s", e.Path)
			break
		}
	}
	if readErr != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if readErr != nil {
		return fmt.Errorf("%w: %v", errSkillObjectsMissing, readErr)
	}
	if waitErr != nil {
		return fmt.Errorf("%w: %v: %s", errSkillObjectsMissing, waitErr, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func skillRefKind(kind refKind) string {
	switch kind {
	case refBranch:
		return "branch"
	case refTag:
		return "tag"
	case refCommit:
		return "commit"
	default:
		return "other"
	}
}

// skillBlobFetchError distinguishes failed network work from deterministic
// local enumeration errors, which still pace a successful sourced ref fetch.
type skillBlobFetchError struct {
	cause  error
	detail string
}

func (e *skillBlobFetchError) Error() string {
	return fmt.Sprintf("could not acquire every payload blob: %v: %s — run yolo pack install when the repository is reachable", e.cause, e.detail)
}
func (e *skillBlobFetchError) Unwrap() error { return e.cause }

func (s *Store) acquireSkillBlobs(b budget, mirror, commit string) error {
	listing, err := s.skillObjectRead(mirror, skillListingLimit, "rev-list", "--objects", "--missing=print", commit+"^{tree}")
	if err != nil {
		return err
	}
	var missing strings.Builder
	for _, line := range strings.Split(string(listing), "\n") {
		if oid, ok := strings.CutPrefix(line, "?"); ok {
			if !isFullSHA(oid) {
				return fmt.Errorf("yolo's local copy of the pack's repository reported an invalid missing object %q", oid)
			}
			missing.WriteString(oid + "\n")
		}
	}
	if missing.Len() == 0 {
		return nil
	}
	cmd := s.gitCmd(b.ctx, mirror, withFsck("-c", "fetch.negotiationAlgorithm=noop", "fetch", "origin", "--no-tags", "--no-write-fetch-head", "--recurse-submodules=no", "--filter=blob:none", "--stdin")...)
	cmd.Stdin = strings.NewReader(missing.String())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return &skillBlobFetchError{cause: err, detail: strings.TrimSpace(stderr.String())}
	}
	// The common pure validator, not the fetch status, proves object completeness.
	return nil
}

func (s *Store) verifySkillPayload(root string, p *SkillPayloadPlan) error {
	expected := map[string]SkillEntry{}
	for _, e := range p.Entries {
		expected[e.Path] = e
	}
	seen := map[string]bool{}
	err := nofollow.WalkBelow(s.Dir, root, nil, func(g nofollow.Entry) error {
		rel := filepath.ToSlash(g.Rel)
		if rel == "." {
			if g.Kind != nofollow.Dir || g.Perm&0222 != 0 {
				return fmt.Errorf("payload root is not a sealed directory")
			}
			return nil
		}
		e, ok := expected[rel]
		if !ok {
			return fmt.Errorf("unplanned payload entry %s", rel)
		}
		seen[rel] = true
		switch e.Mode {
		case "040000":
			if g.Kind != nofollow.Dir || g.Perm&0222 != 0 {
				return fmt.Errorf("payload directory %s changed", rel)
			}
		case "120000":
			if g.Kind != nofollow.Symlink || g.Target != e.Target {
				return fmt.Errorf("payload link %s changed", rel)
			}
		default:
			want := os.FileMode(0444)
			if e.Mode == "100755" {
				want = 0555
			}
			if g.Kind != nofollow.File || g.Perm != want {
				return fmt.Errorf("payload file mode %s changed", rel)
			}
			got, err := io.ReadAll(io.LimitReader(g.File, e.Size+1))
			if err != nil {
				return err
			}
			if !bytes.Equal(got, e.Data) {
				return fmt.Errorf("payload file %s changed", rel)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(seen) != len(expected) {
		return fmt.Errorf("payload entries missing: got %d, expected %d", len(seen), len(expected))
	}
	return nil
}

// RemoveSealedSkillTree removes an owned scratch/payload tree after its caller
// has established no live reader owns it. Permission restoration uses no-follow
// descriptors; neither restoration nor removal follows a planted host link.
func RemoveSealedSkillTree(base, root string) error {
	relative, err := filepath.Rel(base, root)
	if err != nil || !filepath.IsLocal(relative) || relative == "." {
		return fmt.Errorf("skill cleanup root is outside its owned base")
	}
	parent, err := os.OpenRoot(base)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer parent.Close()
	// Keep every parent descriptor: removal cannot be redirected by replacing an ancestor.
	parts := strings.Split(relative, string(filepath.Separator))
	here := base
	changed := func() error {
		return fmt.Errorf("skill cleanup root changed — retry cleanup once its owner is stopped")
	}
	for _, part := range parts[:len(parts)-1] {
		here = filepath.Join(here, part)
		info, err := parent.Lstat(part)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return &nofollow.BelowBaseLinkError{Path: here, Base: base}
		}
		child, err := parent.OpenRoot(part)
		if err != nil {
			return err
		}
		defer child.Close()
		actual, err := child.Stat(".")
		if err != nil {
			return err
		}
		if !os.SameFile(info, actual) {
			return changed()
		}
		parent = child
	}
	leaf := parts[len(parts)-1]
	original, err := parent.Lstat(leaf)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	verify := func() error {
		current, err := parent.Lstat(leaf)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if !os.SameFile(original, current) {
			return changed()
		}
		return nil
	}
	if err := verify(); err != nil {
		return err
	}
	// Ordinary trees require neither readable files nor chmod authority over empty directories.
	if err := parent.RemoveAll(leaf); err == nil {
		return nil
	}
	if err := verify(); err != nil {
		return err
	}
	if !original.IsDir() {
		return parent.RemoveAll(leaf)
	}
	selected, err := parent.OpenRoot(leaf)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		if guardErr := verify(); guardErr != nil {
			return guardErr
		}
		return parent.RemoveAll(leaf)
	}
	defer selected.Close()
	actual, err := selected.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(original, actual) {
		return changed()
	}
	// Restoration visits directories only, skipping unreadable entries and foreign-owner chmod
	// failures. Identity/confinement failures are never optional, even during best-effort repair.
	var restore func(*os.Root) error
	restore = func(dir *os.Root) error {
		fd, err := dir.Open(".")
		if err != nil {
			return nil
		}
		defer fd.Close()
		info, err := fd.Stat()
		if err != nil {
			return nil
		}
		_ = fd.Chmod(info.Mode().Perm() | 0700)
		entries, err := fd.ReadDir(-1)
		if err != nil {
			return nil
		}
		for _, entry := range entries {
			info, err := dir.Lstat(entry.Name())
			if err != nil {
				continue
			}
			if !info.IsDir() {
				continue
			}
			child, err := dir.OpenRoot(entry.Name())
			if err != nil {
				current, checkErr := dir.Lstat(entry.Name())
				if checkErr == nil && !os.SameFile(info, current) {
					return changed()
				}
				continue
			}
			actual, err := child.Stat(".")
			if err != nil {
				child.Close()
				continue
			}
			if !os.SameFile(info, actual) {
				child.Close()
				return changed()
			}
			err = restore(child)
			child.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}
	if err := restore(selected); err != nil {
		return err
	}
	if err := verify(); err != nil {
		return err
	}
	return parent.RemoveAll(leaf)
}

// ReadSkillPayloadTree validates recorded launch bytes without Git, the store or
// any fetch capability. It reads every component below root without following
// payload links, then applies the same effective-tree/selected-row validator.
func ReadSkillPayloadTree(root string, rows []SkillRequest) (*SkillPayloadPlan, error) {
	return ReadSkillPayloadTreeBeneath(filepath.Dir(root), root, rows)
}

// ReadSkillPayloadTreeBeneath confines physical ancestors to the launch tree.
func ReadSkillPayloadTreeBeneath(base, root string, rows []SkillRequest) (*SkillPayloadPlan, error) {
	p := &SkillPayloadPlan{}
	err := nofollow.WalkBelow(base, root, nil, func(e nofollow.Entry) error {
		if e.Rel == "." {
			if e.Kind != nofollow.Dir {
				return fmt.Errorf("payload root is not a directory")
			}
			return nil
		}
		entry := SkillEntry{Path: filepath.ToSlash(e.Rel)}
		p.ChargedEntries++
		if p.ChargedEntries > skillEntryLimit {
			return fmt.Errorf("payload entries %d exceed bound %d — restore its launch tree or restart the jail", p.ChargedEntries, skillEntryLimit)
		}
		switch e.Kind {
		case nofollow.Dir:
			entry.Mode = "040000"
		case nofollow.Symlink:
			entry.Mode = "120000"
			entry.Target = e.Target
			entry.Data = []byte(e.Target)
			entry.Size = int64(len(e.Target))
			if len(e.Target) > skillLinkLimit {
				return fmt.Errorf("link target bytes %d exceed bound %d — restore its launch tree or restart", len(e.Target), skillLinkLimit)
			}
		case nofollow.File:
			entry.Mode = "100644"
			if e.Perm&0111 != 0 {
				entry.Mode = "100755"
			}
			fi, err := e.File.Stat()
			if err != nil {
				return err
			}
			entry.Size = fi.Size()
			if p.ChargedBytes+entry.Size > skillByteLimit {
				return fmt.Errorf("payload bytes %d exceed bound %d — restore its launch tree or restart", p.ChargedBytes+entry.Size, skillByteLimit)
			}
			entry.Data, err = io.ReadAll(io.LimitReader(e.File, entry.Size+1))
			if err != nil {
				return err
			}
			if int64(len(entry.Data)) != entry.Size {
				return fmt.Errorf("payload file %s changed during read — retry the attach", entry.Path)
			}
		default:
			return fmt.Errorf("payload path %s has an unsupported file kind — restore its launch tree or restart", entry.Path)
		}
		p.ChargedBytes += entry.Size
		p.Entries = append(p.Entries, entry)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return validateSkillPayloadPlan(p, rows)
}

// CopySkillPayload copies only an already-valid supporting tree, preserving its
// safe relative links (cycles included). Invalid links/modes/case groups are not
// silently copied around. The destination is an exclusive, owned launch path.
func CopySkillPayload(src, dst string) error {
	p, err := ReadSkillPayloadTree(src, nil)
	if err != nil {
		return err
	}
	if len(p.Omissions) != 0 {
		return fmt.Errorf("payload copy has omitted path %s: %s — restore the validated tree", p.Omissions[0].Path, p.Omissions[0].Reason)
	}
	store := &Store{Dir: filepath.Dir(dst)}
	return store.publishSkillPayloadFrom(src, dst, p)
}

// SkillPayloadIdentity is the opaque name a tree record uses, not a manifest path.
func SkillPayloadIdentity(repo, commit string) string {
	sum := sha256.Sum256([]byte(repo + "\n" + commit + "\n" + skillPayloadFormat))
	return hex.EncodeToString(sum[:])
}
