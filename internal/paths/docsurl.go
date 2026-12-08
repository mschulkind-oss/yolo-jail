package paths

// DocsBaseURL is the published user-guide root URL.
const DocsBaseURL = "https://docs.yolo-jail.mschulkind.dev"

// DocsPageURL returns the hash-route URL for a page relative to the user guide root
// (for example, "guides/macos.md" -> "https://docs.yolo-jail.mschulkind.dev/#/guides/macos.md").
func DocsPageURL(relPath string) string {
	return DocsBaseURL + "/#/" + relPath
}
