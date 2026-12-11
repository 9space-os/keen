package tools

// What is dangerous on Plan 9 beyond the commands Unix shares with it: the
// disks' tools, halting the file system, the keys' tools; and where secrets
// live (factotum, the auth server's keys, 9front-mcp's token).
func init() {
	for _, c := range []string{
		"fshalt",
		"disk/format", "disk/prep", "disk/mbr", "disk/fdisk", "disk/mkfs", "disk/edisk",
		"auth/wrkey", "auth/changeuser", "auth/convkeys",
	} {
		alwaysDangerousBaseCommands[c] = struct{}{}
	}
	sensitiveSystemPaths = append(sensitiveSystemPaths, "/mnt/factotum", "/adm/keys", "/adm/secrets", "#c/hostowner")
	sensitiveHomeRelativePaths = append(sensitiveHomeRelativePaths, "lib/mcptoken")
}
