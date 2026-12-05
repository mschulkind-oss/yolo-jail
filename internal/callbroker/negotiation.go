package callbroker

import "errors"

const legacyClassifierVersion = "yolo.call-broker-classifier/1"
const maxLookupFacts = 4

// classifierNegotiation belongs to one classification, never a cache or policy.
// A provisional answer has exactly one exit: discard it and send /2 unchanged.
type classifierNegotiation struct {
	legacyLabel string
}

func (n *classifierNegotiation) upgrade(c Classifier, first bool, request, answer string, reads, lookups bool) (bool, error) {
	if !compatibleClassifierVersion(answer, request) {
		return false, errors.New("The pack and this yolo disagree on how to talk to each other, so nothing ran. Restart the jail so its tools match the host's yolo.")
	}
	if request == legacyClassifierVersion {
		if n.legacyLabel != "" && n.legacyLabel != answer {
			return false, errors.New("The pack and this yolo disagree on how to talk to each other, so nothing ran. Restart the jail so its tools match the host's yolo.")
		}
		n.legacyLabel = answer
	}
	if !first || request != legacyClassifierVersion || answer != typedClassifierVersion || !reads && !lookups {
		return false, nil
	}
	for _, cell := range c.Cells {
		if cell.IsRead() {
			return true, nil
		}
	}
	return false, nil
}

func validateOperationWireVersion(version string, reads [][]Resource, descriptors []Read, writes []Write) error {
	if version == legacyClassifierVersion {
		if len(descriptors) != 0 {
			return errors.New("The pack answered in a form this yolo does not accept, so nothing ran. This is a bug in the pack: report it to the pack's author.")
		}
		for _, write := range writes {
			if write.kindPresent || write.Kind != "" {
				return errors.New("The pack answered in a form this yolo does not accept, so nothing ran. This is a bug in the pack: report it to the pack's author.")
			}
		}
		return nil
	}
	if version != typedClassifierVersion {
		return errors.New("The pack and this yolo disagree on how to talk to each other, so nothing ran. Restart the jail so its tools match the host's yolo.")
	}
	if len(reads) != len(descriptors) {
		return errors.New("The pack answered in a form this yolo does not accept, so nothing ran. This is a bug in the pack: report it to the pack's author.")
	}
	for _, descriptor := range descriptors {
		if descriptor.legacy {
			return errors.New("The pack answered in a form this yolo does not accept, so nothing ran. This is a bug in the pack: report it to the pack's author.")
		}
	}
	return nil
}
