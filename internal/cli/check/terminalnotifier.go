package check

import (
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/approvalnotify"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
)

func hasSelectedBrokeredPack(entries []loopholes.ValidateEntry) bool {
	for _, e := range entries {
		if e.Err != "" || e.Loophole == nil || !e.Loophole.Enabled {
			continue
		}
		if e.Loophole.Brokered != nil || e.Loophole.CallBroker != nil {
			return true
		}
	}
	return false
}

func (o *Options) hasTerminalNotifierV3() bool {
	tnPath, ok := o.LookPath("terminal-notifier")
	if !ok {
		return false
	}
	res := o.Exec([]string{tnPath, "-version"}, "", nil, 5*time.Second)
	if !res.Ran || res.Timeout || res.RC != 0 {
		return false
	}
	major, parsed := approvalnotify.ParseTerminalNotifierVersion(res.Stdout + "\n" + res.Stderr)
	return parsed && major >= 3
}

func (o *Options) checkDarwinTerminalNotifier(r *reporter, entries []loopholes.ValidateEntry) {
	if !o.IsMacOS || !hasSelectedBrokeredPack(entries) {
		return
	}
	if o.hasTerminalNotifierV3() {
		return
	}
	r.warn(
		"terminal-notifier >= 3.0 not found (optional macOS approval notifications)",
		"Run `brew install terminal-notifier` for desktop approval notifications (on Intel Macs or macOS < 14, Homebrew builds it from source and requires full Xcode). Until then, approval requests wait for `yolo approve`.",
	)
}
