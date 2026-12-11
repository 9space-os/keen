package ninep

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fhs/9fans-go/plan9"
)

// ErrNotFound: Lookup found no child of that name.
var ErrNotFound = errors.New("file does not exist")

var qidPath atomic.Uint64

// NewQid is a qid of a new file: a path no other has.
func NewQid(dir bool) plan9.Qid {
	q := plan9.Qid{Path: qidPath.Add(1)}
	if dir {
		q.Type = plan9.QTDIR
	}
	return q
}

// NewStat is the Dir of a new file or directory (perm with plan9.DMDIR),
// owned by the user who runs the server.
func NewStat(name string, perm plan9.Perm) plan9.Dir {
	u := user()
	now := uint32(time.Now().Unix())
	return plan9.Dir{
		Qid:   NewQid(perm&plan9.DMDIR != 0),
		Mode:  perm,
		Atime: now, Mtime: now,
		Name: name, Uid: u, Gid: u, Muid: u,
	}
}

func user() string {
	for _, v := range []string{"user", "USER"} {
		if u := os.Getenv(v); u != "" {
			return u
		}
	}
	return "none"
}

// FuncDir is a directory whose children a function gives (they may come and go).
type FuncDir struct {
	D    plan9.Dir
	List func() []Node
}

func (d *FuncDir) Stat() plan9.Dir  { return d.D }
func (d *FuncDir) Children() []Node { return d.List() }

func (d *FuncDir) Lookup(name string) (Node, error) {
	for _, n := range d.List() {
		if n.Stat().Name == name {
			return n, nil
		}
	}
	return nil, ErrNotFound
}

// FuncFile is a file whose length and handle functions give.
type FuncFile struct {
	D      plan9.Dir
	Length func() int64 // nil: 0
	OpenFn func(mode uint8) (Handle, error)
}

func (f *FuncFile) Stat() plan9.Dir {
	d := f.D
	if f.Length != nil {
		d.Length = uint64(f.Length())
	}
	return d
}

func (f *FuncFile) Open(mode uint8) (Handle, error) { return f.OpenFn(mode) }

var errReadOnly = errors.New("permission denied")

// Bytes is a handle that reads a snapshot taken at open and refuses writes.
type Bytes []byte

func (b Bytes) Read(_ context.Context, p []byte, off int64) (int, error) {
	if off >= int64(len(b)) {
		return 0, nil
	}
	return copy(p, b[off:]), nil
}
func (Bytes) Write(context.Context, []byte, int64) (int, error) { return 0, errReadOnly }
func (Bytes) Close() error                                      { return nil }

// Collect is a handle that gathers what is written and gives it to Done
// when the file is closed (clunked): one message per open, however many
// writes it takes. It reads nothing.
type Collect struct {
	mu   sync.Mutex
	buf  []byte
	Done func([]byte)
}

func (c *Collect) Read(context.Context, []byte, int64) (int, error) { return 0, nil }

func (c *Collect) Write(_ context.Context, p []byte, _ int64) (int, error) {
	c.mu.Lock()
	c.buf = append(c.buf, p...)
	c.mu.Unlock()
	return len(p), nil
}

func (c *Collect) Close() error {
	c.mu.Lock()
	b := c.buf
	c.buf = nil
	c.mu.Unlock()
	if c.Done != nil {
		c.Done(b)
	}
	return nil
}

// Lines is a handle that gives each write to Do as one command (ctl files):
// its error is the write's. Reads give Read's text, taken at open.
type Lines struct {
	Bytes
	Do func(string) error
}

func (l Lines) Write(_ context.Context, p []byte, _ int64) (int, error) {
	if err := l.Do(string(p)); err != nil {
		return 0, err
	}
	return len(p), nil
}
