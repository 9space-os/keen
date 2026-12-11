//go:build !plan9

package main

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"

	"github.com/mochow13/keen-code/internal/keenfs"
	"github.com/mochow13/keen-code/internal/ninep"
)

// serve listens on addr (unix!/path or tcp!host!port) and serves each
// connection; Plan 9's -s and -m do not apply.
func serve(ctx context.Context, fs *keenfs.FS, _, _, addr string) error {
	f := strings.SplitN(addr, "!", 3)
	var network, address string
	switch {
	case len(f) == 2 && f[0] == "unix":
		network, address = "unix", f[1]
		os.Remove(address)
	case len(f) == 3 && f[0] == "tcp":
		network, address = "tcp", net.JoinHostPort(f[1], f[2])
	default:
		return errors.New("-a unix!/path or tcp!host!port needed")
	}
	l, err := net.Listen(network, address)
	if err != nil {
		return err
	}
	defer l.Close()
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		go func() {
			ninep.Serve(ctx, c, fs.Root())
			c.Close()
		}()
	}
}
