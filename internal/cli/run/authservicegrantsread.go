package run

// AuthServiceGrantsGranted is the auth-service set a launch of workspace freezes as granted: the
// same read resolvedAuthServiceGrants makes for the launch input. Exported so the CLI's end-to-end
// test pins the production read, not a copy of it.
func AuthServiceGrantsGranted(workspace string) []string {
	o := &Options{Workspace: workspace}
	return o.resolvedAuthServiceGrants().Granted
}
