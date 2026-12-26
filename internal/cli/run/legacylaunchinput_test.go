package run

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
)

// writeLegacyLaunchInput publishes the /2 launch input an older yolo wrote, for tests of jails
// that yolo launched: the workspace authority is frozen in the input and the scope file names no
// policy snapshot. Production writes only /3 (writeLaunchInput), so this is the one place a /2
// launch is still made. It returns the input's path, also recorded in o.launchInputFiles.
func writeLegacyLaunchInput(t *testing.T, o *Options, lp *loopholes.Loophole, cname string) string {
	t.Helper()
	input, err := selectedCallBrokerLaunchInputWithDefaults(lp, o.approvedScopes, o.approvedDefaultRoots, o.callBrokerCells,
		o.approvedLoopholeGrants, o.resolvedAuthServiceGrants(), config.ApprovalAuthServicesPath(o.Workspace), o.approvedHTTPBindings)
	if err != nil {
		t.Fatalf("legacy launch input: %v", err)
	}
	input.Version = "yolo.call-broker-launch/2"
	for _, root := range o.approvedScopes[lp.Name] {
		input.Roots = append(input.Roots, root.Repo)
	}
	input.DefaultReadOnlyRoots = composeDefaultReadOnlyRoots(lp.CallBroker, input.Roots, o.approvedDefaultRoots[lp.Name])
	input.EffectiveCells = cloneCellPolicy(o.callBrokerCells[lp.Name])
	for _, grant := range lp.Grants {
		if grant.Kind == "read" {
			read := o.approvedLoopholeGrants[lp.Name]["read"]
			input.ReadStanding = read.Standing == config.LoopholeGrantGranted
			input.ReadGrantStanding, input.ReadWithheld = read.Standing, read.Withheld
			break
		}
	}
	input.ScopeFile, _ = o.scopeFile(lp.Name)
	if grant := o.getSettingsSnapshot(lp.Name); grant != nil {
		input.GrantFile = grant.path
	}
	if o.servicesSession != nil {
		input.FrontJailID = filepath.Base(o.servicesSession.dir)
	} else {
		input.FrontJailID = filepath.Base(hostServiceSocketsDir(cname, o.IsMacOS))
	}
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	replicas := filepath.Join(loopholes.StateDirFor(lp.Name), "replicas")
	if err := os.MkdirAll(replicas, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(replicas, cname+".json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	bound, err := brokerscope.ReadFile(input.ScopeFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := brokerscope.BindCallInput(input.ScopeFile, bound, path); err != nil {
		t.Fatalf("legacy input bind: scope=%q input=%q file=%+v error=%v", input.ScopeFile, path, bound, err)
	}
	if asks, captured := o.callBrokerDelivered[lp.Name]; captured {
		if err := callbrokerinput.PublishDelivered(input.ScopeFile, data, asks); err != nil {
			t.Fatalf("legacy delivered asks: %v", err)
		}
	}
	published, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	trackLaunchInput(o, lp.Name, path, published)
	return path
}
