// Keenfs serves keen's agent as a file system (internal/keenfs).
//
// On Plan 9 it posts /srv/keen.$user.$pid... (-s) and mounts it on
// /mnt/keen (-m) in the name space it was started in; run it in the
// background: keenfs &. Elsewhere it listens on -a (unix!/path or
// tcp!host!port) for 9P clients, e.g. plan9port's 9p.
//
// usage: keenfs [-d dir] [-model-config file] [-s srvname] [-m mtpt] [-a addr]
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/mochow13/keen-code/internal/app"
	"github.com/mochow13/keen-code/internal/keenfs"
)

func main() {
	dir := flag.String("d", "", "a new session's working `directory` (default: the current one)")
	modelConfig := flag.String("model-config", "", "keen's model configuration `file` (default $home/.keen/configs.json)")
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
	fs := keenfs.New(keenfs.Config{Dir: *dir, Global: global, Resolved: resolved})
	defer fs.Close()
	if err := serve(context.Background(), fs, *srvname, *mtpt, *addr); err != nil {
		log.Fatal(err)
	}
}
