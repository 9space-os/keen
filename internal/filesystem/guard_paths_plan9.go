package filesystem

import (
	"path/filepath"
	"strings"
)

// On Plan 9 the users' directories are in /usr and the sources in /sys/src:
// both stay open. Blocked are the programs, the system's configuration and
// keys, and the synthetic file systems, whose files block or act when read.
func defaultBlockedPaths() []string {
	return []string{
		"/adm",
		"/cfg",
		"/lib",
		"/bin",
		"/rc",
		"/386", "/amd64", "/arm", "/arm64", "/mips", "/power", "/power64",
		"/riscv64", "/sparc", "/spim",
		"/dev",
		"/env",
		"/fd",
		"/mnt",
		"/net",
		"/net.alt",
		"/proc",
		"/srv",
	}
}

// isDeviceName: a kernel device's name (#c/cons, #s), which is not relative
// to the working directory.
func isDeviceName(path string) bool {
	return strings.HasPrefix(filepath.Clean(path), "#")
}
