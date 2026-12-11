package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"syscall"

	"github.com/mochow13/keen-code/internal/keenfs"
	"github.com/mochow13/keen-code/internal/ninep"
)

const orclose = 64 // open(2): remove the file when it is closed

// serve posts one end of a pipe in /srv and mounts it on mtpt, then serves
// the other end until the last reference to it is gone. The /srv entry is
// opened ORCLOSE: it goes when keenfs exits.
func serve(ctx context.Context, fs *keenfs.FS, srvname, mtpt, addr string) error {
	if addr != "" {
		return errors.New("-a: on Plan 9 keenfs posts in /srv (-s)")
	}
	if srvname == "" {
		srvname = fmt.Sprintf("keen.%s.%d", os.Getenv("user"), os.Getpid())
	}
	p := make([]int, 2)
	if err := syscall.Pipe(p); err != nil {
		return err
	}
	srv, err := syscall.Create("/srv/"+srvname, syscall.O_WRONLY|syscall.O_CLOEXEC|orclose, 0600)
	if err != nil {
		return err
	}
	defer syscall.Close(srv)
	if _, err := syscall.Write(srv, []byte(strconv.Itoa(p[0]))); err != nil {
		return err
	}
	conn := os.NewFile(uintptr(p[1]), "keenfs")
	done := make(chan error, 1)
	go func() { done <- ninep.Serve(ctx, conn, fs.Root()) }()
	if mtpt != "" {
		if err := syscall.Mount(p[0], -1, mtpt, syscall.MREPL, ""); err != nil {
			return fmt.Errorf("mount on %s: %v", mtpt, err)
		}
	}
	syscall.Close(p[0])
	return <-done
}
