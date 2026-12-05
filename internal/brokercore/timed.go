package brokercore

import (
	"fmt"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// SelectedTimedLimit loads only cap metadata. Selection is not approval
// authority: the store still requires its source-specific live revalidator.
func SelectedTimedLimit(source string, q brokerstore.Request) (brokerstore.TimedBound, error) {
	packs, _, _, complete := config.UserScopeSelectedPacksWithNotes()
	defer packload.ReleaseEmbedded()
	if !complete {
		return brokerstore.TimedBound{}, fmt.Errorf("yolo could not read which packs are selected, so it cannot check the time limit for %s. Run yolo config check on the host, then run the command again.", source)
	}
	var selected *loopholedecl.Manifest
	for _, pack := range packs {
		modules, refusals, warnings, err := packload.ReadableLoopholeModules(pack)
		if err != nil || len(refusals)+len(warnings) != 0 {
			return brokerstore.TimedBound{}, fmt.Errorf("yolo could not read the selected packs, so it cannot check the time limit. Run yolo config check on the host, then run the command again.")
		}
		for _, module := range modules {
			if module.Decl == nil {
				continue
			}
			matches := module.Decl.CallBroker != nil && module.Decl.CallBroker.Source == source || module.Decl.Brokered != nil && module.Decl.Brokered.Source == source
			if !matches {
				continue
			}
			if selected != nil {
				return brokerstore.TimedBound{}, fmt.Errorf("More than one selected pack declares %s, so yolo cannot tell which time limit applies. Remove one of them with yolo pack remove, then run the command again.", source)
			}
			selected = module.Decl
		}
	}
	if selected == nil {
		return brokerstore.TimedBound{}, fmt.Errorf("No selected pack declares %s, so yolo cannot check its time limit. Run yolo pack add for the pack that provides it, then run the command again.", source)
	}
	if selected.Brokered != nil {
		cap := time.Duration(0)
		if selected.Brokered.ReadMaxFor != "" {
			var err error
			cap, err = time.ParseDuration(selected.Brokered.ReadMaxFor)
			if err != nil || cap <= 0 {
				return brokerstore.TimedBound{}, fmt.Errorf("The pack's read_max_for is not a positive duration, so yolo cannot check its time limit. This is a bug in the pack: report it to the pack's author.")
			}
		}
		return brokerstore.RoleTimedLimit(q, nil, true, cap, q.Policy.MaxWindow)
	}
	var cells []brokerstore.TimedCell
	for _, cell := range selected.CallBroker.Cells {
		kind := cell.Kind
		if kind == "" {
			kind = "write"
		}
		cap := time.Duration(0)
		if cell.MaxFor != "" {
			var err error
			cap, err = time.ParseDuration(cell.MaxFor)
			if err != nil || cap <= 0 {
				return brokerstore.TimedBound{}, fmt.Errorf("The pack's max_for for %s is not a positive duration, so yolo cannot check its time limit. This is a bug in the pack: report it to the pack's author.", cell.Name)
			}
		}
		cells = append(cells, brokerstore.TimedCell{Name: cell.Name, Kind: kind, Maximum: cap})
	}
	return brokerstore.RoleTimedLimit(q, cells, false, 0, 0)
}
