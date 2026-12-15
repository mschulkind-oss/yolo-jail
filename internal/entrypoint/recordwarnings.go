package entrypoint

// The warnings for a bookkeeping record yolo could not save. Each says what will go wrong,
// in the user's terms, and gives one action. The record's internal name stays in the code.

const recordRetryHint = " Check that the workspace's .yolo folder is writable and has free space, then launch again."

// selectionRecordWarning is the warning for a lost selection record: a later launch reads a
// missing record as "every key is the user's own" and keeps it.
func selectionRecordWarning(agent, name, err string) string {
	return "Warning: yolo could not save which " + agent + " " + name + " settings came from your provider choice (" + err +
		"). If you switch provider later, yolo may keep this launch's provider settings as if you had set them." +
		recordRetryHint
}

// provenanceRecordWarning is the warning for a lost provenance record, which `yolo config diff`
// and `yolo config why` read.
func provenanceRecordWarning(agent, name, err string) string {
	return "Warning: yolo could not save where each " + agent + " " + name + " setting came from (" + err +
		"), so `yolo surface diff " + agent + "` and `yolo config why` may not show it." + recordRetryHint
}

// listRecordWarning is the warning for a lost config-list record: without it every entry reads
// as the user's own, so nothing a pack added is removed.
func listRecordWarning(agent, name, err string) string {
	return "Warning: yolo could not save which entries in " + agent + "'s " + name + " came from packs (" + err +
		"). If you remove a pack later, the entries it added stay." + recordRetryHint
}

// leafRecordWarning is the warning for a lost computed-leaf record (host only): `yolo host apply`
// removes a value it wrote only when this record says it wrote it.
func leafRecordWarning(agent, name, err string) string {
	return "Warning: yolo could not save which values it wrote to the " + agent + " " + name + " file (" + err +
		"). If you change provider later, a value from this provider may stay in that file." +
		" Fix the error, then run yolo host apply again."
}
