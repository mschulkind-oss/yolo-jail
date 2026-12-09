package messagegallery

import (
	"fmt"
	"strings"
)

// PumpOnlyLabel is the helper_label assigned to unwitnessed pump-only helper
// scenarios (D-SMG2, B11).
const PumpOnlyLabel = "pump only"

// ValidateAndBindWitnesses enforces D-SMG2 witness rules for Stage 2+ driven
// and async segments and binds Segment.WitnessMark on accepted caller segments.
//
// For caller evidence, every driven or async segment requires:
//   - Stage >= 2;
//   - a non-empty witnessMark name;
//   - a matching Mark recorded earlier in the same variant (SegmentIndex <= segIndex);
//   - an entry-backed production stack on that Mark (entry on stack, no test frames between mark and entry);
//   - arrival on a StreamWriter handed exclusively to the entry.
func (r *Recorder) ValidateAndBindWitnesses(witnessMark string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if witnessMark == "" {
		witnessMark = r.witnessMark
	}

	if r.evidence != EvidenceCaller {
		return nil
	}

	for i := range r.segments {
		seg := &r.segments[i]
		if seg.Attribution != AttrDriven && seg.Attribution != AttrAsync {
			continue
		}
		if r.stage <= 1 {
			return fmt.Errorf("stage 1 accepts %s segments only; got %s from %s", AttrSync, seg.Attribution, seg.Emitter)
		}
		if witnessMark == "" {
			return fmt.Errorf("caller scenario has %s segment %d without a named witness mark (unwitnessed pump-only scenario must use %s evidence labelled %q)",
				seg.Attribution, i, EvidenceHelper, PumpOnlyLabel)
		}

		var w *StreamWriter
		if i < len(r.segWriters) {
			w = r.segWriters[i]
		}
		if w == nil || !w.IsExclusive() {
			return fmt.Errorf("segment %d (%s) did not arrive on a writer handed exclusively to entry %q", i, seg.Attribution, r.entry)
		}

		if err := validateWitnessMarkForSegment(r.marks, witnessMark, i, r.entry, r.allowTestProductionFrames); err != nil {
			return err
		}
		seg.WitnessMark = witnessMark
	}

	return nil
}

func validateWitnessMarkForSegment(marks []Mark, witnessMark string, segIndex int, entry string, allowTestProd bool) error {
	var prior *Mark
	sawLater := false
	for idx := range marks {
		m := &marks[idx]
		if m.Name != witnessMark {
			continue
		}
		if m.SegmentIndex <= segIndex {
			prior = m
		} else {
			sawLater = true
		}
	}

	if prior == nil {
		if sawLater {
			return fmt.Errorf("witness mark %q was recorded after %s segment %d", witnessMark, AttrAsync+"/"+AttrDriven, segIndex)
		}
		return fmt.Errorf("witness mark %q was not recorded in this variant", witnessMark)
	}

	if err := checkEntryBackedMarkStack(prior.Stack, entry, allowTestProd); err != nil {
		return fmt.Errorf("witness mark %q: %w", witnessMark, err)
	}
	return nil
}

func checkEntryBackedMarkStack(stack []StackFrame, entry string, allowTestProd bool) error {
	if entry == "" {
		return fmt.Errorf("no declared entry to back witness mark")
	}
	entryIdx := -1
	for i, f := range stack {
		if !allowTestProd && strings.HasSuffix(f.File, "_test.go") {
			return fmt.Errorf("test frame %q appeared between mark and entry %q", f.Func, entry)
		}
		if matchesEntry(f.Func, f.Func, entry) {
			entryIdx = i
			break
		}
	}
	if entryIdx < 0 {
		return fmt.Errorf("recorded without entry %q on stack", entry)
	}
	return nil
}

// HelperLabelForCapture returns "pump only" when c is a helper scenario whose
// recorded segments are all driven or async with no witness mark (B11).
func HelperLabelForCapture(c Capture) string {
	if c.EvidenceClass != EvidenceHelper {
		return ""
	}
	totalSegs := 0
	for _, v := range c.Variants {
		for _, seg := range v.Segments {
			totalSegs++
			if seg.Attribution != AttrDriven && seg.Attribution != AttrAsync {
				return ""
			}
			if seg.WitnessMark != "" {
				return ""
			}
		}
	}
	if totalSegs == 0 {
		return ""
	}
	return PumpOnlyLabel
}
