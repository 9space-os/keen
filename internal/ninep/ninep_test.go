//go:build !plan9

// The tests use the 9P client of 9fans-go, which exists only off Plan 9
// (there the kernel is the client); they run on the host.

package ninep

import (
	"context"
	"io"
	"net"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/fhs/9fans-go/plan9"
	"github.com/fhs/9fans-go/plan9/client"
)

// block is a handle whose reads wait until their context ends.
type block struct{}

func (block) Read(ctx context.Context, _ []byte, _ int64) (int, error) {
	<-ctx.Done()
	return 0, ctx.Err()
}
func (block) Write(context.Context, []byte, int64) (int, error) { return 0, errReadOnly }
func (block) Close() error                                      { return nil }

func testTree(got *[]string) Dir {
	hello := &FuncFile{D: NewStat("hello", 0444), Length: func() int64 { return 6 },
		OpenFn: func(uint8) (Handle, error) { return Bytes("hello\n"), nil }}
	in := &FuncFile{D: NewStat("in", 0222),
		OpenFn: func(uint8) (Handle, error) {
			return &Collect{Done: func(b []byte) { *got = append(*got, string(b)) }}, nil
		}}
	wait := &FuncFile{D: NewStat("wait", 0444), OpenFn: func(uint8) (Handle, error) { return block{}, nil }}
	sub := &FuncDir{D: NewStat("sub", plan9.DMDIR|0555), List: func() []Node { return []Node{hello} }}
	return &FuncDir{D: NewStat("/", plan9.DMDIR|0555), List: func() []Node { return []Node{hello, in, wait, sub} }}
}

func serve(t *testing.T, root Dir) net.Conn {
	srv, cli := net.Pipe()
	go func() {
		Serve(context.Background(), srv, root)
		srv.Close()
	}()
	t.Cleanup(func() { cli.Close() })
	return cli
}

func TestFiles(t *testing.T) {
	var got []string
	c, err := client.NewConn(serve(t, testTree(&got)))
	if err != nil {
		t.Fatal(err)
	}
	fs, err := c.Attach(nil, "glenda", "")
	if err != nil {
		t.Fatal(err)
	}
	f, err := fs.Open("sub/../sub/hello", plan9.OREAD)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(f)
	f.Close()
	if err != nil || string(b) != "hello\n" {
		t.Fatalf("read: %q %v", b, err)
	}

	w, err := fs.Open("in", plan9.OWRITE|plan9.OTRUNC)
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("one "))
	w.Write([]byte("message"))
	w.Close()
	if len(got) != 1 || got[0] != "one message" {
		t.Fatalf("collected: %q", got)
	}

	d, err := fs.Open(".", plan9.OREAD)
	if err != nil {
		t.Fatal(err)
	}
	ents, err := d.Dirreadall()
	d.Close()
	var names []string
	for _, e := range ents {
		names = append(names, e.Name)
	}
	sort.Strings(names)
	if err != nil || strings.Join(names, " ") != "hello in sub wait" {
		t.Fatalf("dir: %v %v", names, err)
	}
	if st, err := fs.Stat("hello"); err != nil || st.Length != 6 {
		t.Fatalf("stat: %v %v", st, err)
	}
	if _, err := fs.Open("nothing", plan9.OREAD); err == nil {
		t.Fatal("open of a missing file worked")
	}
	if _, err := fs.Open("hello", plan9.OWRITE); err != nil {
		t.Fatalf("open for writing: %v", err)
	}
}

// TestFlush: a read that blocks is flushed; its answer never comes, and the
// connection goes on.
func TestFlush(t *testing.T) {
	var got []string
	conn := serve(t, testTree(&got))
	rpc := func(tx *plan9.Fcall) *plan9.Fcall {
		t.Helper()
		if err := plan9.WriteFcall(conn, tx); err != nil {
			t.Fatal(err)
		}
		rx, err := plan9.ReadFcall(conn)
		if err != nil {
			t.Fatal(err)
		}
		return rx
	}
	if rx := rpc(&plan9.Fcall{Type: plan9.Tversion, Tag: plan9.NOTAG, Msize: 8192, Version: "9P2000"}); rx.Type != plan9.Rversion {
		t.Fatalf("version: %v", rx)
	}
	rpc(&plan9.Fcall{Type: plan9.Tattach, Tag: 1, Fid: 0, Afid: plan9.NOFID, Uname: "glenda"})
	if rx := rpc(&plan9.Fcall{Type: plan9.Twalk, Tag: 1, Fid: 0, Newfid: 1, Wname: []string{"wait"}}); rx.Type != plan9.Rwalk {
		t.Fatalf("walk: %v", rx)
	}
	if rx := rpc(&plan9.Fcall{Type: plan9.Topen, Tag: 1, Fid: 1, Mode: plan9.OREAD}); rx.Type != plan9.Ropen {
		t.Fatalf("open: %v", rx)
	}
	plan9.WriteFcall(conn, &plan9.Fcall{Type: plan9.Tread, Tag: 7, Fid: 1, Count: 100})
	time.Sleep(50 * time.Millisecond)
	if rx := rpc(&plan9.Fcall{Type: plan9.Tflush, Tag: 8, Oldtag: 7}); rx.Type != plan9.Rflush || rx.Tag != 8 {
		t.Fatalf("flush: %v", rx)
	}
	// the next answer must be the stat's, not the flushed read's
	if rx := rpc(&plan9.Fcall{Type: plan9.Tstat, Tag: 7, Fid: 1}); rx.Type != plan9.Rstat || rx.Tag != 7 {
		t.Fatalf("after flush: %v", rx)
	}
}
