// Keenfs serves keen's agent as a file system (internal/keenfs).
//
// On Plan 9 it posts /srv/keen.$user.$pid... (-s) and mounts it on
// /mnt/keen (-m) in the name space it was started in; run it in the
// background: keenfs &. Elsewhere it listens on -a (unix!/path or
// tcp!host!port) for 9P clients, e.g. plan9port's 9p.
//
// The MCP servers of keen's configuration ($home/.keen/mcp/configs.json,
// or -mcp-config) give the agent their tools, as in keen.
//
// usage: keenfs [-d dir] [-model-config file] [-mcp-config file] [-s srvname] [-m mtpt] [-a addr]
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/mochow13/keen-code/internal/app"
	"github.com/mochow13/keen-code/internal/keenfs"
	keenmcp "github.com/mochow13/keen-code/internal/mcp"
)

func main() {
	dir := flag.String("d", "", "a new session's working `directory` (default: the current one)")
	modelConfig := flag.String("model-config", "", "keen's model configuration `file` (default $home/.keen/configs.json)")
	mcpConfig := flag.String("mcp-config", "", "keen's MCP server configuration `file` (default $home/.keen/mcp/configs.json)")
	srvname := flag.String("s", "", "Plan 9: the `name` posted in /srv (default keen.$user.$pid)")
	mtpt := flag.String("m", "/mnt/keen", "Plan 9: where to mount it (empty: not mounted)")
	addr := flag.String("a", "", "elsewhere: the `address` to listen on, unix!/path or tcp!host!port")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: keenfs [options]\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	log.SetPrefix("keenfs: ")
	log.SetFlags(0)

	if *dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			log.Fatal(err)
		}
		*dir = wd
	}
	_, _, global, resolved, _, err := app.LoadRuntime(*modelConfig)
	if err != nil {
		log.Fatal(err)
	}
	mcp, closeMCP, err := app.StartMCP(context.Background(), func(opts ...keenmcp.Option) (keenmcp.Runtime, error) {
		return keenmcp.NewManager(opts...)
	}, keenmcp.WithConfigPath(*mcpConfig))
	if err != nil {
		if *mcpConfig != "" {
			log.Fatalf("MCP: %v", err)
		}
		log.Printf("MCP unavailable: %v", err)
	}
	defer closeMCP()
	fs := keenfs.New(keenfs.Config{Dir: *dir, Global: global, Resolved: resolved, MCP: mcp})
	defer fs.Close()
	if err := serve(context.Background(), fs, *srvname, *mtpt, *addr); err != nil {
		log.Fatal(err)
	}
}
