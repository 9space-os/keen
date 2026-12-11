//go:build !plan9

package filesystem

func defaultBlockedPaths() []string {
	return []string{
		"/etc",
		"/usr",
		"/bin",
		"/sbin",
		"/lib",
		"/lib64",
		"/proc",
		"/sys",
		"/dev",
		"/root",
	}
}

func isDeviceName(string) bool {
	return false
}
