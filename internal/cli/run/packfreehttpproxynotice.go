package run

import (
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/setupcensus"
)

// noteHTTPProxyDeclinedOn says, on the launch's own terminal, which pack-free `[http_proxy.<name>]`
// entries granted to this workspace the backend declines to start (PFHP-D8). Apple Container starts
// only the services HostServiceAdmittedOn admits, so a granted proxy there is never started and the
// jail cannot reach it. The notice is not suppressible and names the next step; its words are the
// census's notice for the cell (setupcensus.AppleContainer, "http_proxy"). A workspace with no granted
// proxy prints nothing and starts nothing (PFHP-D6): the granted set is the only input.
func (o *Options) noteHTTPProxyDeclinedOn(rt string, cfg *jsonx.OrderedMap) {
	if rt != "container" { // parity: Warned — Apple Container declines pack-free proxies (HostServiceAdmittedOn)
		return
	}
	var declined []string
	for _, lp := range o.hostLoopholeSet(cfg).All() {
		if lp == nil || lp.Source != loopholes.SourceCoreHTTPProxy {
			continue
		}
		if !HostServiceAdmittedOn(rt, lp.Name, false) {
			declined = append(declined, lp.Name)
		}
	}
	if len(declined) == 0 {
		return
	}
	n := setupcensus.Warning(setupcensus.AppleContainer, "http_proxy")
	o.pr(o.Stderr).print(n.Line("HTTP proxy " + richtext.Escape(strings.Join(declined, ", ")) + " granted to this workspace is not started"))
}
