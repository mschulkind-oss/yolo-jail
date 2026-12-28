package sharedartifacts

import (
	"os"
	"sort"
)

// TierReport is one configured tier as the stores and prune reports show it: its truthful
// capabilities (SDA-D4) and the full-copy bytes each consumer was attributed under its root
// (OQ-SDA3). A configured root that does not exist yet is reported as such and never created.
type TierReport struct {
	Name       TierName
	Root       string
	Exists     bool
	Capability TierCapability
	// Consumers is sorted by BytesCopied descending, then ConsumerID, so the largest copier leads.
	Consumers []ConsumerUsage
	// ConsumersErr names a consumers.json that does not read; the bytes are then unknown, not zero.
	ConsumersErr string
}

// ReportTiers describes every configured tier of cfg. It probes only roots that already exist, so
// a read-only report never creates a tier directory.
func ReportTiers(cfg TierConfig) []TierReport {
	var out []TierReport
	for _, t := range cfg.AllConfiguredTiers() {
		rep := TierReport{Name: t.Name, Root: t.Root}
		info, err := os.Stat(t.Root)
		if err != nil || !info.IsDir() {
			rep.Capability = TierCapability{Name: t.Name, Root: t.Root, Configured: true, Filesystem: "absent"}
			out = append(out, rep)
			continue
		}
		rep.Exists = true
		single := TierConfig{}
		switch t.Name {
		case TierFast:
			single.FastRoot = t.Root
		case TierCold:
			single.ColdRoot = t.Root
		default:
			single.DefaultRoot = t.Root
		}
		if caps, err := ProbeTierCapabilities(single, ""); err == nil && len(caps) == 1 {
			rep.Capability = caps[0]
		} else {
			rep.Capability = TierCapability{Name: t.Name, Root: t.Root, Configured: true, Filesystem: "unknown"}
		}
		usage, err := (&ConsumerLedger{Root: t.Root}).AllUsage()
		if err != nil {
			rep.ConsumersErr = err.Error()
		}
		for _, u := range usage {
			rep.Consumers = append(rep.Consumers, u)
		}
		sort.Slice(rep.Consumers, func(i, j int) bool {
			if rep.Consumers[i].BytesCopied != rep.Consumers[j].BytesCopied {
				return rep.Consumers[i].BytesCopied > rep.Consumers[j].BytesCopied
			}
			return rep.Consumers[i].ConsumerID < rep.Consumers[j].ConsumerID
		})
		out = append(out, rep)
	}
	return out
}
