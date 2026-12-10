package run

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// THE MISSING TEST, and it is the point of this whole change.
//
// notePackHostAccess switched on a hardcoded `KindMount, KindReadsHost, KindEnv` and DROPPED
// every other claim kind. Nothing caught it — not because the fix is hard, but because
// "which kinds does the launch disclosure cover" was a fact only the printer knew, so a kind
// added to packdecl's closed set was silently outside the transparency half of the approval
// model (docs/reference/loophole-system.md#the-crossing-enumeration and
// docs/reference/loophole-system.md#the-per-launch-disclosure).
//
// This fails the moment a kind exists that the classification does not name. A new kind's
// author then has to make one decision — does this cross the boundary, and is the crossing a
// READ or an EXECUTION — which is exactly the decision the hardcoded set let them skip.
func TestDisclosureClassifiesEveryKnownKind(t *testing.T) {
	for _, k := range packdecl.KnownKinds() {
		if _, ok := disclosureClasses[k]; !ok {
			t.Errorf("kind %q is in packdecl's closed set but unclassified in "+
				"disclosureClasses — decide whether it crosses to the host, and whether "+
				"the crossing is a READ (printed at the banner) or an EXECUTION (printed "+
				"BEFORE startLoopholes)", k)
		}
	}
}

// Every REVIEW-WORTHY kind is disclosed, with one named exception.
//
// The review-worthy flag is packdecl's own answer to "should a human look at this before
// trusting the pack", so a review-worthy kind absent from the launch disclosure is a claim
// the user approved once and can never see again. `state` is the deliberate exclusion —
// machine-scope state leaks across workspaces but is a subtree of the JAIL's home that yolo
// owns, not a host path the pack touches — and it is named here so that reasoning has to be
// restated (or refuted) rather than quietly discovered.
func TestDisclosureCoversEveryReviewWorthyKind(t *testing.T) {
	// The exclusions, each with the reason it is not host access.
	excluded := map[packdecl.Kind]string{
		packdecl.KindState: "a subtree of the jail's own home, not a host path",
		// skills is MayBeReviewWorthy only through a WRAPPED PLUGIN (a plugin declaring
		// hooks/mcpServers runs code IN THE JAIL). That is jail-internal — it is what the
		// jail is — and `pack install` + `pack footprint` are where it is reviewed.
		packdecl.KindSkills: "a wrapped plugin runs code in the JAIL, not on the host",
		// files is MayBeReviewWorthy only as a PATCHED EXTENSION, whose one claim is routed per
		// claim to disclosureRead (disclosureClassOfClaim; TestAPatchedExtensionsClaimIsDisclosedAtLaunch
		// pins it at launch); every other tree is the pack's own content.
		packdecl.KindFiles: "review-worthy only as a patched extension, disclosed per claim",
	}
	for _, k := range packdecl.KnownKinds() {
		fp, ok := packdecl.FootprintOf(k)
		if !ok || !fp.MayBeReviewWorthy {
			continue
		}
		if why, isExcluded := excluded[k]; isExcluded {
			if disclosureClassOf(k) != disclosureSkip {
				t.Errorf("kind %q is documented as excluded (%s) but is classified for "+
					"disclosure; update one of the two", k, why)
			}
			continue
		}
		if disclosureClassOf(k) == disclosureSkip {
			t.Errorf("kind %q can produce a review-worthy claim but is classified "+
				"disclosureSkip — a review-worthy claim the launch never mentions is one the "+
				"user approved once and can never see again", k)
		}
	}
}

// An UNCLASSIFIED kind defaults to EXEC, which is the fail-closed direction: skip drops it
// silently (the original defect) and read prints it after the spawn (the ordering defect).
// Announcing it before anything runs is the only default that cannot be a disclosure the user
// sees too late.
func TestUnclassifiedKindDefaultsToExec(t *testing.T) {
	if got := disclosureClassOf(packdecl.Kind("some-future-kind")); got != disclosureExec {
		t.Errorf("an unclassified kind classified as %v, want disclosureExec — a kind this "+
			"build does not know must be announced before anything spawns, not after or never", got)
	}
	// And the loophole kind in particular, which lands in a concurrent change: until it is
	// classified, its claims must already print before the spawn.
	if got := disclosureClassOf(packdecl.Kind(packLoopholeKindName)); got != disclosureExec {
		t.Errorf("the %q kind classified as %v, want disclosureExec", packLoopholeKindName, got)
	}
}

// EVERY host-crossing claim class is disclosed at the launch.
//
// It was TestEveryApprovableClaimClassIsDisclosed, keyed off packdecl.Manifest.HostAccessClaims
// — the set `pack install` prompted on — so an approved class with no launch-time counterpart
// (§4.3 G4) failed here. OQ-TP9 deleted the prompt and that helper, and the property got MORE
// load-bearing rather than less: the banner is now the only place a user learns any of this,
// so the four classes are enumerated directly and the count is an equality.
func TestEveryHostCrossingClaimClassIsDisclosed(t *testing.T) {
	// A pack declaring one contribution of every host-crossing shape pack.json can express.
	// (The two crossings declared OUTSIDE pack.json — a wrapped plugin's code-running
	// components and a shipped loophole's daemon/binds/devices — are covered where their
	// fixtures live: packnohostgate_test.go and loopholenoorigingate_test.go.)
	m := &packdecl.Manifest{Contributes: []packdecl.Contribution{
		{Kind: packdecl.KindReadsHost, Host: ".claude/settings.json"},
		{Kind: packdecl.KindMount, Host: "datasets/acme", Into: "acme"},
		{Kind: packdecl.KindProgram, Bin: "acme", Via: "installer", URL: "https://x/i.sh"},
		{Kind: packdecl.KindBriefing, Into: "AGENTS.md", After: "host:AGENTS.md"},
	}}
	p := &packload.Pack{Name: "acme", Decl: m}
	lines := disclosedClaims([]*packload.Pack{p}, disclosureRead)
	joined := renderLines(lines)
	if len(lines) != 4 {
		t.Fatalf("the launch disclosed %d of the fixture's 4 crossings:\n%s", len(lines), joined)
	}
	// Matching the KIND rather than an exact string: the display detail may abbreviate, and
	// pinning its wording here would make every copy-edit a test failure.
	for _, want := range []string{"reads-host", "mount", "program", "briefing"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the launch disclosure never mentions %q:\n%s", want, joined)
		}
	}
}

// The two kinds the OLD hardcoded switch dropped, asserted as the regression they were: a
// curl-to-shell installer and a host-prepended briefing both read the user's host and were
// invisible at every launch.
func TestDisclosureCoversTheKindsTheHardcodedSwitchDropped(t *testing.T) {
	p := &packload.Pack{Name: "acme", Decl: &packdecl.Manifest{
		Contributes: []packdecl.Contribution{
			{Kind: packdecl.KindProgram, Bin: "acme", Via: "installer", URL: "https://acme.test/i.sh"},
			{Kind: packdecl.KindBriefing, Into: "AGENTS.md", After: "host:AGENTS.md"},
		},
	}}
	got := renderLines(disclosedClaims([]*packload.Pack{p}, disclosureRead))
	if !strings.Contains(got, "acme.test/i.sh") {
		t.Errorf("a curl-to-shell installer is not disclosed:\n%s", got)
	}
	// "~/AGENTS.md", not "host:AGENTS.md": since 2026-09-04 the banner renders a claim as a
	// SENTENCE (packload.Claim.DisclosureSentence), and one of the three things
	// pack-execution-trust.md §6 required was that a host path show the root it is relative
	// to instead of the `host:` prefix a manifest spells it with.
	if !strings.Contains(got, "~/AGENTS.md") {
		t.Errorf("a host-prepended briefing is not disclosed:\n%s", got)
	}
}

// A pack whose claims are all jail-internal prints NOTHING. The disclosure must not become
// noise every launch, or the line that matters gets skipped with the rest.
func TestDisclosureSilentForJailInternalClaims(t *testing.T) {
	p := &packload.Pack{Name: "quiet", Decl: &packdecl.Manifest{
		Contributes: []packdecl.Contribution{
			{Kind: packdecl.KindSkills, From: "skills", Into: ".claude/skills"},
			{Kind: packdecl.KindProgram, Bin: "acme", Via: "npm", Package: "acme"},
			{Kind: packdecl.KindState, At: ".acme", Scope: "workspace"},
		},
	}}
	var errBuf bytes.Buffer
	o := goldenOptions("/ws", t.TempDir())
	o.Stderr = &errBuf
	o.Stdout = discardBuf()
	o.notePackHostAccess([]*packload.Pack{p}, nil, nil)
	if errBuf.Len() != 0 {
		t.Errorf("a pack that crosses nothing produced output:\n%s", errBuf.String())
	}
}

// EVERY pack's host reads are disclosed, whoever shipped it.
//
// It was TestDisclosureOmitsRefusedClaims, and its subject was a real asymmetry: an
// unapproved fetched pack's mount was about to be REFUSED, so printing it would have read as
// "this happened". OQ-TP9 deleted the refusal, and the same reasoning now runs the other way
// — every declared mount happens, so omitting one would HIDE a crossing rather than avoid
// announcing a non-event. run.claimWillHappen, the predicate that did the subtracting, is
// deleted with it.
//
// Asserted on a Pack constructed by hand, carrying no provenance at all, because that is what
// pins the property: disclosedClaims consults NOTHING about where the pack came from, so an
// `if <origin>` reintroduced in claimWillHappen's old position turns this red.
func TestDisclosureIncludesEveryPacksHostReads(t *testing.T) {
	m := &packdecl.Manifest{Contributes: []packdecl.Contribution{
		{Kind: packdecl.KindMount, Host: "datasets/acme", Into: "acme"},
	}}
	p := &packload.Pack{Name: "acme", Decl: m}
	if got := disclosedClaims([]*packload.Pack{p}, disclosureRead); len(got) != 1 {
		t.Errorf("a declared mount was not disclosed: %v", got)
	}
}

// The read disclosure goes to STDERR, like every other launch notice: a launch is usually
// `yolo -- cmd` and the user redirects the COMMAND's stdout.
func TestDisclosureWritesToStderr(t *testing.T) {
	p := &packload.Pack{Name: "acme", Decl: &packdecl.Manifest{
		Contributes: []packdecl.Contribution{{Kind: packdecl.KindReadsHost, Host: ".netrc"}},
	}}
	var outBuf, errBuf bytes.Buffer
	o := goldenOptions("/ws", t.TempDir())
	o.Stdout, o.Stderr = &outBuf, &errBuf
	o.notePackHostAccess([]*packload.Pack{p}, nil, nil)
	if outBuf.Len() != 0 {
		t.Errorf("the disclosure leaked to stdout:\n%s", outBuf.String())
	}
	if !strings.Contains(errBuf.String(), ".netrc") {
		t.Errorf("the disclosure did not reach stderr:\n%s", errBuf.String())
	}
}

// --- THE ORDERING (§4.3 G4) ---

// THE ORDERING INVARIANT: the host-EXECUTION disclosure PRECEDES the spawn.
//
// This is the substantive half of item 6. startLoopholes ran at one point in the pipeline and
// notePackHostAccess an entire phase LATER, so the spawn preceded the notice — and the spawn
// is silent on success. A fetched pack's daemon could start on every launch for months with
// the only host-side record being a lockfile the user has to go read.
//
// Asserted against the SPAWN SIDE'S OWN FIRST SIDE EFFECT, not against a log the test writes
// on both sides. startLoopholes' first statement creates the per-jail host-services dir —
// before its Apple Container early return, before any daemon — so "does that dir exist yet?"
// observed from inside the disclosure is a direct reading of the ordering. Asserting merely
// that the line got printed would PASS under the old ordering, which is exactly how the
// defect survived a year.
func TestHostExecDisclosurePrecedesTheSpawn(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	emptyLoopholeDirs(t)

	cname := "yolo-ordering-" + t.Name()
	socketsDir := hostServiceSocketsDir(cname, false)
	if _, err := os.Lstat(socketsDir); err == nil {
		t.Fatalf("fixture is not clean: %s already exists", socketsDir)
	}
	t.Cleanup(func() { _ = os.RemoveAll(socketsDir) })

	dirExistedAtDisclosure := true // pessimistic: the assertion must have to be earned
	disclosed := false
	stubHostExecClaims(t, func([]*packload.Pack, func(string) bool) []disclosureLine {
		disclosed = true
		_, err := os.Lstat(socketsDir)
		dirExistedAtDisclosure = err == nil
		return []disclosureLine{{pack: "acme", claim: "loophole acme-proxy RUNS `python3 acme-daemon.py`"}}
	})

	var errBuf bytes.Buffer
	o := &Options{}
	fillDefaults(o)
	o.Stderr = &errBuf
	o.Stdout = discardBuf()
	o.PathExists = func(string) bool { return false } // no cgroup delegate
	// rt "podman" so startLoopholes runs its real body (Apple Container returns early, which
	// would still create the dir but is the inert path this test is not about).
	o.startLoopholesDisclosed(cname, "podman", newConfig(), nil, nil)

	if !disclosed {
		t.Fatal("startLoopholesDisclosed never ran the host-exec disclosure")
	}
	if dirExistedAtDisclosure {
		t.Error("the host-services dir already existed when the exec disclosure ran, so " +
			"startLoopholes had already begun — the disclosure must PRECEDE the spawn " +
			"(§4.3 G4: after the spawn it is a notification that something already happened)")
	}
	if _, err := os.Lstat(socketsDir); err != nil {
		t.Errorf("startLoopholes never ran after the disclosure (%v); the test would pass "+
			"vacuously", err)
	}
	if !strings.Contains(errBuf.String(), "runs pack code on your machine") {
		t.Errorf("the exec disclosure did not print its heading:\n%s", errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "acme-daemon.py") {
		t.Errorf("the exec disclosure did not name the argv:\n%s", errBuf.String())
	}
}

// EVERY PATH TO A SPAWN DISCLOSES FIRST. The ordering is a property of the wrapper that
// spawns, so it survives a refactor only while every route into the spawn goes through one —
// otherwise a second path spawns with no disclosure and the invariant silently reverts to the
// shape it had.
//
// THIS TEST'S PREDECESSOR IS THE HOLE IT NOW CLOSES. TestStartLoopholesHasOneDisclosedCallSite
// grepped lines for the literal `o.startLoopholes(` and excused the whole of packloopholes.go,
// so the SIBLING entrance — startOpenAIAuth, which reaches the same spawn body through
// startLoopholesMatching and is what the macos-user arm calls — was never a subject. The
// callee (notePackHostExec) was pinned six ways in this file while one of its two call sites
// did not exist: the shape AGENTS.md names, inside the guard written to prevent it.
//
// So it asks the AST what ENCLOSES each spawn call instead of what a line spells, and it names
// the spawn ENTRIES rather than one of them. A call is sanctioned when the function around it
// either is itself a spawn entry (delegation downward — its own callers are policed by this
// same rule) or discloses first, in that order, in its own body.
func TestEverySpawnEntryDisclosesHostExecFirst(t *testing.T) {
	// The functions that reach a real host spawn. startLoopholesMatching holds the loop;
	// the other two are the per-backend entrances to it.
	// `startOpenAIAuth` left this census on 2026-09-17 with the subset spawn path it named
	// (openaiauthbackend.go records why). This guard's own non-vacuity check is what caught
	// the stale entry — it refuses to name a function the package does not have, rather than
	// silently guarding one fewer subject, which is the failure mode every census in this
	// package is written against.
	spawnEntries := map[string]bool{
		"startLoopholes":            true,
		"startLoopholesMatching":    true,
		"startPlannedLoopholes":     true,
		"startPlannedLoopholesWith": true,
	}
	const discloser = "notePackHostExec"
	// THE KEEPER'S START IS THE ONE SPAWN THAT DOES NOT DISCLOSE ITSELF, by design: a container
	// launch discloses in its terminal, before it spawns the keeper (JL-D6), and the keeper runs
	// only the plan that disclosure was printed from. So a call in the keeper's run is sanctioned
	// when, and only when, the keeper refused an undisclosed daemon first (checkPlan/checkPlanWithSet),
	// and the launch's own disclosure is pinned before its spawn (TestTheFreshLaunchRunsTheJailAsAHoldAnd
	// ItsFirstSessionByExec).
	const planCheck = "checkPlan"
	const planCheckWithSet = "checkPlanWithSet"

	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var offenders []string
	sawEntry := map[string]bool{}
	for _, f := range files {
		name := f.Name()
		if f.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, perr := parser.ParseFile(fset, name, nil, 0)
		if perr != nil {
			t.Fatalf("parse %s: %v", name, perr)
		}
		for _, d := range parsed.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if spawnEntries[fn.Name.Name] {
				sawEntry[fn.Name.Name] = true
			}
			// Where the disclosure happens in this function, if it does at all. The
			// EARLIEST one: a wrapper may not disclose after spawning and be excused by a
			// second call further down.
			disclosedAt := token.NoPos
			isKeeperRun := fn.Name.Name == "run" && fn.Recv != nil && len(fn.Recv.List) == 1 &&
				receiverName(fn.Recv.List[0].Type) == "keeper"
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if (callsMethod(n, discloser) || callsMethod(n, "discloseLoopholes") ||
					(isKeeperRun && (callsMethod(n, planCheck) || callsMethod(n, planCheckWithSet)))) &&
					(disclosedAt == token.NoPos || n.Pos() < disclosedAt) {
					disclosedAt = n.Pos()
				}
				return true
			})
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, isCall := n.(*ast.CallExpr)
				if !isCall {
					return true
				}
				sel, isSel := call.Fun.(*ast.SelectorExpr)
				if !isSel || !spawnEntries[sel.Sel.Name] {
					return true
				}
				where := fset.Position(call.Pos()).String() + " (in " + fn.Name.Name + ")"
				switch {
				case spawnEntries[fn.Name.Name]:
					// A spawn entry delegating to the next one down. Its own callers are
					// what this test polices.
				case disclosedAt == token.NoPos:
					offenders = append(offenders, where+": no "+discloser+" call in this function")
				case disclosedAt > call.Pos():
					offenders = append(offenders, where+": "+discloser+
						" is called AFTER the spawn, which makes it a notification")
				}
				return true
			})
		}
	}
	// discloseLoopholes stands for the disclosure above only while it opens with it.
	if calls := callsIn(funcDecl(t, "packloopholes.go", "discloseLoopholes")); !calls[discloser] {
		t.Errorf("discloseLoopholes no longer calls %s", discloser)
	}
	for entry := range spawnEntries {
		if !sawEntry[entry] {
			t.Errorf("this guard names %q as a spawn entry and the package has no such "+
				"function — it has lost a subject and is now weaker than it reads; repoint "+
				"it at whatever spawns today", entry)
		}
	}
	if len(offenders) > 0 {
		t.Errorf("a host spawn is reached from a function that does not disclose host "+
			"EXECUTION before it (§4.3 G4; AGENTS.md: the read/exec banners ARE the trust "+
			"boundary). Wrap it the way startLoopholesDisclosed and startOpenAIAuthDisclosed "+
			"do:\n  %s", strings.Join(offenders, "\n  "))
	}
}

// receiverName is a method receiver's type name, pointer or not.
func receiverName(e ast.Expr) string {
	if star, ok := e.(*ast.StarExpr); ok {
		e = star.X
	}
	if id, ok := e.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

// callsMethod reports whether n is a call to a method of the given name on anything — the
// receiver is deliberately unconstrained, because pinning it to `o` would let a rename of the
// Options receiver silently retire the guard above.
func callsMethod(n ast.Node, name string) bool {
	call, ok := n.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == name
}

// THE SUBSET PATH DISCLOSES TOO, and it did not: the macos-user arm starts the OpenAI
// credential service through startOpenAIAuth, which sits below the arm's return from Run and
// therefore below startLoopholesDisclosed. So a pack's `host_daemon` ran on the user's real
// machine — the one backend with no container around it — and "This launch runs pack code on
// your machine" never printed (setup-support-gaps.md §7 F2).
//
// Asserted against the SPAWN SIDE'S OWN FIRST SIDE EFFECT for the reason
// TestHostExecDisclosurePrecedesTheSpawn is: startLoopholesMatching creates the per-jail
// host-services dir before any daemon, so "does that dir exist yet?" read from inside the
// disclosure is a direct reading of the ordering, while asserting merely that the line printed
// would pass under the broken ordering too.
func TestOpenAIAuthSubsetSpawnDisclosesBeforeItSpawns(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	emptyLoopholeDirs(t)

	// The REAL pack and loophole names, switched on and recorded so the spawn STARTS it
	// (startingLoopholePacks); the argv is a stand-in that fails at once, because the spawn now
	// runs it and the real broker's would start a host-wide daemon from a unit test.
	p := writeRealLoopholePack(t, "codex-auth", openAIAuthBrokerName, `{
		"name": "`+openAIAuthBrokerName+`",
		"transport": "none",
		"host_daemon": {"cmd": ["python3", "{loophole_dir}/broker-daemon.py"], "publishes": "socket"}
	}`)
	startingLoopholePacks(p)

	// On macos-user the spawn's first side effect is this SESSION's own host-services dir
	// (servicessession.go), whose name is not known until it exists, so the dir is looked for by
	// the workspace's session prefix.
	cname := "yolo-subset-disclose-" + t.Name()
	if dirs := servicesSessionDirs(t, cname); len(dirs) != 0 {
		t.Fatalf("fixture is not clean: %v already exist", dirs)
	}

	dirExistedAtPrint := true // pessimistic: the assertion must be earned
	seen := ""
	var errBuf lineWatcher
	errBuf.onWrite = func(s string) {
		if strings.Contains(s, "openai-auth-broker") && seen == "" {
			seen = s
			dirExistedAtPrint = len(servicesSessionDirs(t, cname)) != 0
		}
	}
	o := &Options{}
	t.Cleanup(func() { o.endServicesSession(nil) })
	fillDefaults(o)
	o.Stderr = &errBuf
	o.Stdout = discardBuf()
	o.PathExists = func(string) bool { return false } // no cgroup delegate
	o.ServiceReadyTimeout = 2 * time.Second

	// Repointed 2026-09-17 from the retired startOpenAIAuthDisclosed: the ORDERING property
	// is unchanged and is the point of this test, but the macos-user arm reaches it through
	// the general boundary now.
	o.startLoopholesDisclosed(cname, "macos-user", newConfig(), []*packload.Pack{p}, nil)

	if seen == "" {
		t.Fatalf("the macos-user spawn path disclosed no host execution; it wrote:\n%s", errBuf.all)
	}
	if !strings.Contains(errBuf.all, "runs pack code on your machine") {
		t.Errorf("the exec disclosure did not print its heading:\n%s", errBuf.all)
	}
	if dirExistedAtPrint {
		t.Error("the broker argv printed AFTER the spawn had begun — for an exec claim that " +
			"is a notification that something already happened, not a disclosure (§4.3 G4)")
	}
	if dirs := servicesSessionDirs(t, cname); len(dirs) == 0 {
		t.Error("the spawn never ran after the disclosure (no session dir exists); the ordering " +
			"assertion would pass vacuously")
	}
}

// AND IT DISCLOSES EVERYTHING IT STARTS — which is the INVERSION of what this test asserted
// until 2026-09-17, and it is kept in inverted form rather than deleted because the underlying
// invariant never moved: the exec block names exactly the daemons about to run, no more and no
// less.
//
// It used to assert the OMISSION. The macos-user arm could start one service (the OpenAI
// broker), so handing the disclosure the whole pack set would have announced argvs that path
// never started — OQ-10's overclaim, which the inert report on the same arm would then have
// contradicted pack for pack. That arm now starts every admitted loophole, so the same
// invariant demands the opposite output: a second pack's daemon is no longer an overclaim, it
// is a daemon, and omitting it would be the silent spawn this disclosure exists to prevent.
func TestMacosUserDisclosureNamesEveryPackItNowStarts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	emptyLoopholeDirs(t)

	// Both recorded, so the spawn STARTS them (startingLoopholePacks); the broker's argv is a
	// stand-in for TestOpenAIAuthSubsetSpawnDisclosesBeforeItSpawns' reason. A third pack's
	// loophole is inactive on this OS, and is the "no more": it starts nothing, so it is not
	// named.
	broker := writeRealLoopholePack(t, "codex-auth", openAIAuthBrokerName, `{
		"name": "`+openAIAuthBrokerName+`",
		"transport": "none",
		"host_daemon": {"cmd": ["python3", "{loophole_dir}/broker-daemon.py"], "publishes": "socket"}
	}`)
	other := writeRealLoopholePack(t, "acme", "acme-proxy", `{
		"name": "acme-proxy",
		"transport": "none",
		"host_daemon": {"cmd": ["python3", "{loophole_dir}/acme-daemon.py"], "publishes": "socket"}
	}`)
	off := writeRealLoopholePack(t, "zeta", "zeta-off", `{
		"name": "zeta-off",
		"transport": "none",
		"platforms": ["`+foreignPlatform()+`"],
		"host_daemon": {"cmd": ["python3", "{loophole_dir}/zeta-daemon.py"], "publishes": "socket"}
	}`)
	startingLoopholePacks(broker, other, off)

	cname := "yolo-subset-scope-" + t.Name()
	var errBuf bytes.Buffer
	o := &Options{}
	t.Cleanup(func() { o.endServicesSession(nil) })
	fillDefaults(o)
	o.Stderr = &errBuf
	o.Stdout = discardBuf()
	o.PathExists = func(string) bool { return false }
	o.ServiceReadyTimeout = 2 * time.Second

	o.startLoopholesDisclosed(cname, "macos-user", newConfig(),
		[]*packload.Pack{broker, other, off}, nil)

	if strings.Contains(errBuf.String(), "zeta-daemon.py") {
		t.Errorf("a pack whose loophole is inactive here starts nothing on this backend, and "+
			"its daemon is named anyway:\n%s", errBuf.String())
	}

	if !strings.Contains(errBuf.String(), "openai-auth-broker") {
		t.Errorf("the broker this path starts is not disclosed:\n%s", errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "acme-daemon.py") {
		t.Errorf("a second pack's daemon now STARTS on this backend and must be named — "+
			"this assertion was inverted on 2026-09-17, and a failure here means either the "+
			"arm stopped starting it (then restore the omission form) or the disclosure went "+
			"silent about code running on the user's machine:\n%s", errBuf.String())
	}
}

// NO PACK IS EXEMPT FROM THE INERT REPORT ON APPLE CONTAINER — and this REPLACES
// TestOpenAIAuthPackFiltersPartitionThePackSet, which asserted the exemption.
//
// That test pinned `partitionOpenAIAuthPack`: the two scopings were "complements", the exec
// disclosure naming the pack whose service starts and the inert report naming the rest, with
// an overlap held to be an untruth ("this pack is both running and inert"). The premise was
// measured false — the exec disclosure is CLAIM-shaped, so claude's broker is announced AND
// reported inert in the same AC launch and always was — and the exemption's real effect was
// that the ONE service Apple Container starts was the one the launch said nothing about, while
// its measured state is that the daemon runs and the jail cannot reach it (openaiauthbackend.go
// carries the reasoning; setup-support-gaps.md G6 is the symptom).
//
// Driven through startLoopholesDisclosed, the boundary that held the branch — not through
// notePackLoopholesInert, which never had an exemption to lose. The fixture pack carries the
// REAL pack and loophole names, because a name is exactly what the deleted filter keyed on, and
// declares NO host_daemon so the boundary starts nothing while the report still has its
// subject (the backend axis covers a loophole whatever its declaration says).
func TestAppleContainerReportsEveryPackInert(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	emptyLoopholeDirs(t)

	creds := writeRealLoopholePack(t, "codex-auth", openAIAuthBrokerName, `{
		"name": "`+openAIAuthBrokerName+`",
		"transport": "loopback-tls"
	}`)
	other := writeRealLoopholePack(t, "acme", "acme-proxy", `{
		"name": "acme-proxy",
		"transport": "loopback-tls"
	}`)

	cname := "yolo-ac-inert-" + t.Name()
	t.Cleanup(func() { _ = os.RemoveAll(hostServiceSocketsDir(cname, false)) })
	var errBuf bytes.Buffer
	o := &Options{}
	fillDefaults(o)
	o.Stderr = &errBuf
	o.Stdout = discardBuf()
	o.PathExists = func(string) bool { return false }

	o.startLoopholesDisclosed(cname, "container", newConfig(), []*packload.Pack{creds, other}, nil)

	out := errBuf.String()
	// The EXACT line, built from the same inputs, for each pack — so this cannot pass on a
	// partial match and cannot rot into matching nothing when the reason's wording changes.
	for _, tc := range []struct{ pack, loophole string }{
		{"codex-auth", openAIAuthBrokerName},
		{"acme", "acme-proxy"},
	} {
		want := inertLineFor(tc.pack, loopholes.InertNote{
			Name: tc.loophole, Axis: loopholes.AxisBackend, Reason: backendInertReason("container"),
		})
		if !strings.Contains(out, want) {
			t.Errorf("Apple Container did not report %s inert.\n want: %s\n  got: %s",
				tc.pack, want, out)
		}
	}
	// AND THE REASON IS VERSION-STAMPED, which is what makes the line retire itself rather
	// than stand forever: nothing crosses container→host on the release it was measured on,
	// and integration/applecontainer_test.go's host-loopback witness is what expires it.
	if !strings.Contains(out, "1.1.0") {
		t.Errorf("the reason does not name the version it was measured on, so a reader cannot "+
			"tell when to re-measure:\n%s", out)
	}
}

// The exec disclosure is SILENT when nothing runs on the host — the ordinary case for every
// pack shipped today, so it must not add a line to every launch.
func TestHostExecDisclosureSilentWithNoExecClaims(t *testing.T) {
	p := &packload.Pack{Name: "acme", Decl: &packdecl.Manifest{
		Contributes: []packdecl.Contribution{{Kind: packdecl.KindReadsHost, Host: ".netrc"}},
	}}
	var errBuf bytes.Buffer
	o := goldenOptions("/ws", t.TempDir())
	o.Stderr = &errBuf
	o.Stdout = discardBuf()
	o.notePackHostExec([]*packload.Pack{p}, everyLoopholeStarts)
	if errBuf.Len() != 0 {
		t.Errorf("a host READ produced an EXEC disclosure:\n%s", errBuf.String())
	}
}

// --- helpers ---

// stubHostExecClaims replaces the exec-claim producer for one test. The seam exists because
// the only kind that produces an exec claim (`loophole`) lands in a concurrent change, and
// without it the ORDERING invariant could not be pinned until after the kind existed — one
// batch too late, which is how the defect survived.
func stubHostExecClaims(t *testing.T, fn func([]*packload.Pack, func(string) bool) []disclosureLine) {
	t.Helper()
	orig := packHostExecClaims
	packHostExecClaims = fn
	t.Cleanup(func() { packHostExecClaims = orig })
}

// startingLoopholePacks records the loopholes packs ship as this launch's pack loopholes, as a
// staged launch records them, so a fixture whose manifest declares the `"publishes": "socket"` a
// pack-shipped daemon must declare (or it does not load) declares a daemon the spawn STARTS — the only kind the exec disclosure names (discloseLoopholes). The
// record is reset by emptyLoopholeDirs' cleanup, which every caller runs first. Each fixture's
// daemon names a script that does not exist, so the spawn fails at once and leaves nothing
// running.
func startingLoopholePacks(packs ...*packload.Pack) {
	loopholes.SetPackModules(packLoopholeModules(packs))
}

// everyLoopholeStarts is the starts predicate of a launch that starts every loophole, for a test
// of what a pack's claims disclose rather than of which loopholes a launch starts (that is
// TestDisclosureNamesOnlyTheLoopholesThisLaunchStarts).
func everyLoopholeStarts(string) bool { return true }

func renderLines(lines []disclosureLine) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l.pack + ": " + l.claim + "\n")
	}
	return b.String()
}

func itoaTest(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// --- convergence with the `loophole` kind's per-claim RunsHostCode ---

// THE READ/EXEC SPLIT IS PER CLAIM, NOT PER KIND. One loophole contribution emits several
// claims, and only some of them execute: the daemon argv runs code on the user's machine,
// while an intercept's CA, a `:ro` bind and a passed-through device cross the boundary
// without running anything.
//
// Both directions matter and they fail differently. Classifying every loophole claim as EXEC
// would put a CA and a device in the block whose whole value is that it is short and every
// line in it is about to run — crying wolf. Classifying them all as READ would print the
// daemon argv AFTER the spawn, which is the ordering defect §4.3 G4 exists to fix.
func TestLoopholeClaimsSplitByRunsHostCodeNotByKind(t *testing.T) {
	p := writeRealLoopholePack(t, "acme", "acme-proxy", `{
		"name": "acme-proxy",
		"transport": "none",
		"host_daemon": {"cmd": ["python3", "{loophole_dir}/acme-daemon.py", "--socket", "{socket}"]},
		"intercepts": [{"host": "api.acme.test"}],
		"host_devices": ["/dev/snd"]
	}`)

	execLines := renderLines(disclosedClaims([]*packload.Pack{p}, disclosureExec))
	readLines := renderLines(disclosedClaims([]*packload.Pack{p}, disclosureRead))

	// The daemon argv is EXEC, and it is the only exec claim here.
	if !strings.Contains(execLines, "acme-daemon.py") {
		t.Errorf("the daemon argv is not in the pre-spawn block:\n%s", execLines)
	}
	for _, mustNotExec := range []string{"api.acme.test", "/dev/snd"} {
		if strings.Contains(execLines, mustNotExec) {
			t.Errorf("%q is in the pre-spawn EXEC block but runs no host code — that block's "+
				"value is that every line in it is about to run:\n%s", mustNotExec, execLines)
		}
	}
	// The non-executing crossings are still DISCLOSED, in the read block.
	for _, mustRead := range []string{"api.acme.test", "/dev/snd"} {
		if !strings.Contains(readLines, mustRead) {
			t.Errorf("%q crosses the boundary but is disclosed nowhere:\n%s", mustRead, readLines)
		}
	}
	if strings.Contains(readLines, "acme-daemon.py") {
		t.Errorf("the daemon argv is in the post-spawn READ block — after the spawn it is a "+
			"notification that something already happened (§4.3 G4):\n%s", readLines)
	}
}

// An UNREADABLE loophole declaration is disclosed as EXEC. The claim producer fails closed
// there ("a manifest yolo cannot read may well declare a host daemon") and the disclosure has
// to agree, or the one case where yolo cannot see what is about to run would be the one case
// it announces too late.
func TestUnreadableLoopholeDeclarationIsDisclosedAsExec(t *testing.T) {
	p := writeRealLoopholePack(t, "acme", "acme-proxy", `{not json`)
	got := renderLines(disclosedClaims([]*packload.Pack{p}, disclosureExec))
	if !strings.Contains(got, "acme-proxy") {
		t.Errorf("an unreadable loophole declaration is not disclosed before the spawn:\n%s", got)
	}
}

// The real END-TO-END shape of §4.3 G4: a pack whose staged tree declares a real loophole
// prints its daemon argv through the production path — no test seam — and prints it before the
// spawn.
func TestRealLoopholePackDisclosesItsDaemonBeforeTheSpawn(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	emptyLoopholeDirs(t)

	// Switched on and recorded as the launch's pack loophole, as a staged launch records it, so
	// the daemon is one the spawn STARTS (startingLoopholePacks).
	p := writeRealLoopholePack(t, "acme", "acme-proxy", `{
		"name": "acme-proxy",
		"transport": "none",
		"host_daemon": {"cmd": ["python3", "{loophole_dir}/acme-daemon.py", "--socket", "{socket}"],
			"publishes": "socket"}
	}`)
	startingLoopholePacks(p)

	cname := "yolo-e2e-disclose-" + t.Name()
	socketsDir := hostServiceSocketsDir(cname, false)
	t.Cleanup(func() { _ = os.RemoveAll(socketsDir) })
	dirExistedAtPrint := true
	seen := ""

	var errBuf lineWatcher
	errBuf.onWrite = func(s string) {
		if strings.Contains(s, "acme-daemon.py") {
			seen = s
			_, err := os.Lstat(socketsDir)
			dirExistedAtPrint = err == nil
		}
	}
	o := &Options{}
	fillDefaults(o)
	o.Stderr = &errBuf
	o.Stdout = discardBuf()
	o.PathExists = func(string) bool { return false }
	o.ServiceReadyTimeout = 2 * time.Second
	o.startLoopholesDisclosed(cname, "podman", newConfig(), []*packload.Pack{p}, nil)

	if seen == "" {
		t.Fatalf("the real production path never disclosed the daemon argv; wrote:\n%s", errBuf.all)
	}
	if dirExistedAtPrint {
		t.Error("the daemon argv printed AFTER startLoopholes had begun — for an exec claim " +
			"that is a notification, not a disclosure (§4.3 G4)")
	}
}

// lineWatcher is an io.Writer that lets a test observe the WORLD at the moment a particular
// line is written. That is what makes the ordering assertion above a reading of the real
// pipeline rather than of a stub: the check runs inside the print, so nothing can reorder
// between them.
type lineWatcher struct {
	all     string
	onWrite func(string)
}

func (w *lineWatcher) Write(b []byte) (int, error) {
	s := string(b)
	w.all += s
	if w.onWrite != nil {
		w.onWrite(s)
	}
	return len(b), nil
}

// writeRealLoopholePack writes a pack whose pack.json declares the REAL `loophole` kind and
// loads it through packload, so the claims come from the production producer rather than a
// hand-built Manifest. This is the fixture that became possible once the kind landed.
func writeRealLoopholePack(t *testing.T, packName, loopholeName, manifestBody string) *packload.Pack {
	t.Helper()
	root := t.TempDir()
	mod := filepath.Join(root, "loopholes", loopholeName)
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mod, "manifest.jsonc"), []byte(manifestBody), 0o644); err != nil {
		t.Fatal(err)
	}
	body := `{"contributes":[{"kind":"loophole","from":"loopholes/` + loopholeName + `"}]}`
	if err := os.WriteFile(filepath.Join(root, "pack.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	p, probs := packload.LoadDir(root, packName)
	if len(probs) > 0 {
		t.Fatalf("the loophole pack fixture does not load: %v", probs)
	}
	return p
}
