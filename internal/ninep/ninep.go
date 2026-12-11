// Package ninep serves a tree of files over 9P2000, for keenfs: directories
// list and look up their children, files are opened and give a handle that
// reads and writes.
//
// Reads and writes run each in a goroutine of their own and may block (a
// file that waits for more to come); a Tflush cancels the context of the
// request it names, and that request's answer is not sent: 9P allows no
// answer to a tag after its Rflush. The rest (walk, open, clunk, stat) is
// answered in the order it comes.
//
// No authentication (Tauth is refused), no create, remove or wstat beyond
// what changes nothing: the tree is the server's.
package ninep

import (
	"context"
	"errors"
	"io"
	"sync"

	"github.com/fhs/9fans-go/plan9"
)

// Node is a file or a directory; Stat gives its Dir (name, qid, mode, length).
type Node interface {
	Stat() plan9.Dir
}

// Dir is a directory: its children, and one by name.
type Dir interface {
	Node
	Children() []Node
	Lookup(name string) (Node, error)
}

// File is opened with a 9P mode (plan9.OREAD, OWRITE, ORDWR, with OTRUNC).
type File interface {
	Node
	Open(mode uint8) (Handle, error)
}

// Handle is an open file. Read and Write may block until ctx is done.
type Handle interface {
	Read(ctx context.Context, p []byte, off int64) (int, error)
	Write(ctx context.Context, p []byte, off int64) (int, error)
	Close() error
}

const (
	maxMsize = 64*1024 + plan9.IOHDRSZ
	version  = "9P2000"
)

var (
	errNoFid    = errors.New("unknown fid")
	errFidInUse = errors.New("fid in use")
	errNotOpen  = errors.New("fid not open")
	errIsOpen   = errors.New("fid already open")
	errNotDir   = errors.New("not a directory")
	errPerm     = errors.New("permission denied")
	errNoAuth   = errors.New("authentication not required")
	errDirOff   = errors.New("bad offset in directory read")
)

type fid struct {
	path   []Node // from the root to the node: walking .. pops
	open   bool
	handle Handle   // open file
	dir    [][]byte // open directory: its entries as stat bytes
	dirOff int64    // offset after the entries read so far
	dirIdx int
}

func (f *fid) node() Node { return f.path[len(f.path)-1] }

// request is a read or write in progress.
type request struct {
	tag     uint16
	cancel  context.CancelFunc
	flushed bool // its Rflush is sent; its answer must not be
}

type conn struct {
	root  Dir
	r     io.Reader
	w     io.Writer
	msize uint32

	wmu sync.Mutex // writes of answers; with mu: flushed checked before

	mu   sync.Mutex
	fids map[uint32]*fid
	reqs map[uint16]*request
	wg   sync.WaitGroup
}

// Serve answers the 9P conversation on rw until it ends (EOF or a broken
// message), then closes the files left open.
func Serve(ctx context.Context, rw io.ReadWriter, root Dir) error {
	c := &conn{root: root, r: rw, w: rw, msize: maxMsize, fids: map[uint32]*fid{}, reqs: map[uint16]*request{}}
	ctx, cancel := context.WithCancel(ctx)
	defer func() {
		cancel()
		c.wg.Wait()
		c.clunkAll()
	}()
	for {
		t, err := plan9.ReadFcall(c.r)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil
			}
			return err
		}
		c.handle(ctx, t)
	}
}

func (c *conn) clunkAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for n, f := range c.fids {
		if f.handle != nil {
			f.handle.Close()
		}
		delete(c.fids, n)
	}
}

// respond sends r for tag: the answer to a request handled in order.
func (c *conn) respond(tag uint16, r *plan9.Fcall) {
	c.wmu.Lock()
	r.Tag = tag
	plan9.WriteFcall(c.w, r)
	c.wmu.Unlock()
}

func (c *conn) error(tag uint16, err error) {
	c.respond(tag, &plan9.Fcall{Type: plan9.Rerror, Ename: err.Error()})
}

// reply sends r as the answer to the read or write q, unless q was flushed:
// then its tag may already name a new request.
func (c *conn) reply(q *request, r *plan9.Fcall) {
	c.mu.Lock()
	q.cancel()
	if q.flushed {
		c.mu.Unlock()
		return
	}
	if c.reqs[q.tag] == q {
		delete(c.reqs, q.tag)
	}
	c.wmu.Lock()
	c.mu.Unlock()
	r.Tag = q.tag
	plan9.WriteFcall(c.w, r)
	c.wmu.Unlock()
}

func rerror(err error) *plan9.Fcall {
	return &plan9.Fcall{Type: plan9.Rerror, Ename: err.Error()}
}

func (c *conn) fid(n uint32) (*fid, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f := c.fids[n]
	if f == nil {
		return nil, errNoFid
	}
	return f, nil
}

func (c *conn) handle(ctx context.Context, t *plan9.Fcall) {
	switch t.Type {
	case plan9.Tversion:
		c.clunkAll()
		msize := min(t.Msize, maxMsize)
		v := version
		if len(t.Version) < len(version) || t.Version[:len(version)] != version {
			v = "unknown"
		}
		c.msize = msize
		c.respond(t.Tag, &plan9.Fcall{Type: plan9.Rversion, Msize: msize, Version: v})
	case plan9.Tauth:
		c.error(t.Tag, errNoAuth)
	case plan9.Tattach:
		c.mu.Lock()
		if c.fids[t.Fid] != nil {
			c.mu.Unlock()
			c.error(t.Tag, errFidInUse)
			return
		}
		c.fids[t.Fid] = &fid{path: []Node{c.root}}
		c.mu.Unlock()
		c.respond(t.Tag, &plan9.Fcall{Type: plan9.Rattach, Qid: c.root.Stat().Qid})
	case plan9.Tflush:
		c.mu.Lock()
		if q := c.reqs[t.Oldtag]; q != nil {
			q.flushed = true
			q.cancel()
			delete(c.reqs, t.Oldtag)
		}
		c.mu.Unlock()
		c.respond(t.Tag, &plan9.Fcall{Type: plan9.Rflush})
	case plan9.Twalk:
		c.walk(t)
	case plan9.Topen:
		c.open(t)
	case plan9.Tcreate:
		c.error(t.Tag, errPerm)
	case plan9.Tread, plan9.Twrite:
		f, err := c.fid(t.Fid)
		if err != nil {
			c.error(t.Tag, err)
			return
		}
		rctx, cancel := context.WithCancel(ctx)
		q := &request{tag: t.Tag, cancel: cancel}
		c.mu.Lock()
		c.reqs[t.Tag] = q
		c.mu.Unlock()
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			if t.Type == plan9.Tread {
				c.read(rctx, q, f, t)
			} else {
				c.write(rctx, q, f, t)
			}
		}()
	case plan9.Tclunk, plan9.Tremove:
		c.mu.Lock()
		f := c.fids[t.Fid]
		delete(c.fids, t.Fid)
		c.mu.Unlock()
		if f == nil {
			c.error(t.Tag, errNoFid)
			return
		}
		if f.handle != nil {
			f.handle.Close()
		}
		if t.Type == plan9.Tremove {
			c.error(t.Tag, errPerm)
			return
		}
		c.respond(t.Tag, &plan9.Fcall{Type: plan9.Rclunk})
	case plan9.Tstat:
		f, err := c.fid(t.Fid)
		if err != nil {
			c.error(t.Tag, err)
			return
		}
		d := f.node().Stat()
		b, err := d.Bytes()
		if err != nil {
			c.error(t.Tag, err)
			return
		}
		c.respond(t.Tag, &plan9.Fcall{Type: plan9.Rstat, Stat: b})
	case plan9.Twstat:
		c.wstat(t)
	default:
		c.error(t.Tag, errors.New("bad message"))
	}
}

func (c *conn) walk(t *plan9.Fcall) {
	f, err := c.fid(t.Fid)
	if err != nil {
		c.error(t.Tag, err)
		return
	}
	if f.open {
		c.error(t.Tag, errIsOpen)
		return
	}
	path := append([]Node(nil), f.path...)
	var qids []plan9.Qid
	for i, name := range t.Wname {
		d, ok := path[len(path)-1].(Dir)
		if !ok {
			err = errNotDir
		} else if name == ".." {
			if len(path) > 1 {
				path = path[:len(path)-1]
			}
		} else if n, e := d.Lookup(name); e != nil {
			err = e
		} else {
			path = append(path, n)
		}
		if err != nil {
			if i == 0 {
				c.error(t.Tag, err)
				return
			}
			c.respond(t.Tag, &plan9.Fcall{Type: plan9.Rwalk, Wqid: qids})
			return
		}
		qids = append(qids, path[len(path)-1].Stat().Qid)
	}
	c.mu.Lock()
	if t.Newfid != t.Fid && c.fids[t.Newfid] != nil {
		c.mu.Unlock()
		c.error(t.Tag, errFidInUse)
		return
	}
	c.fids[t.Newfid] = &fid{path: path}
	c.mu.Unlock()
	c.respond(t.Tag, &plan9.Fcall{Type: plan9.Rwalk, Wqid: qids})
}

func (c *conn) open(t *plan9.Fcall) {
	f, err := c.fid(t.Fid)
	if err != nil {
		c.error(t.Tag, err)
		return
	}
	if f.open {
		c.error(t.Tag, errIsOpen)
		return
	}
	n := f.node()
	switch n := n.(type) {
	case Dir:
		if t.Mode&3 != plan9.OREAD || t.Mode&plan9.OTRUNC != 0 {
			c.error(t.Tag, errPerm)
			return
		}
		for _, ch := range n.Children() {
			d := ch.Stat()
			b, err := d.Bytes()
			if err != nil {
				c.error(t.Tag, err)
				return
			}
			f.dir = append(f.dir, b)
		}
	case File:
		h, err := n.Open(t.Mode)
		if err != nil {
			c.error(t.Tag, err)
			return
		}
		f.handle = h
	default:
		c.error(t.Tag, errPerm)
		return
	}
	f.open = true
	c.respond(t.Tag, &plan9.Fcall{Type: plan9.Ropen, Qid: n.Stat().Qid, Iounit: c.msize - plan9.IOHDRSZ})
}

func (c *conn) read(ctx context.Context, q *request, f *fid, t *plan9.Fcall) {
	if !f.open {
		c.reply(q, rerror(errNotOpen))
		return
	}
	count := min(t.Count, c.msize-plan9.IOHDRSZ)
	if f.handle == nil {
		// a directory: whole entries from where the last read ended
		c.mu.Lock()
		if t.Offset == 0 {
			f.dirOff, f.dirIdx = 0, 0
		} else if int64(t.Offset) != f.dirOff {
			c.mu.Unlock()
			c.reply(q, rerror(errDirOff))
			return
		}
		var data []byte
		for f.dirIdx < len(f.dir) && len(data)+len(f.dir[f.dirIdx]) <= int(count) {
			data = append(data, f.dir[f.dirIdx]...)
			f.dirIdx++
		}
		f.dirOff += int64(len(data))
		c.mu.Unlock()
		c.reply(q, &plan9.Fcall{Type: plan9.Rread, Data: data})
		return
	}
	p := make([]byte, count)
	n, err := f.handle.Read(ctx, p, int64(t.Offset))
	if err != nil && !errors.Is(err, io.EOF) {
		c.reply(q, rerror(err))
		return
	}
	c.reply(q, &plan9.Fcall{Type: plan9.Rread, Data: p[:n]})
}

func (c *conn) write(ctx context.Context, q *request, f *fid, t *plan9.Fcall) {
	if !f.open || f.handle == nil {
		c.reply(q, rerror(errNotOpen))
		return
	}
	n, err := f.handle.Write(ctx, t.Data, int64(t.Offset))
	if err != nil {
		c.reply(q, rerror(err))
		return
	}
	c.reply(q, &plan9.Fcall{Type: plan9.Rwrite, Count: uint32(n)})
}

// wstat: only a stat that changes nothing (sync) or sets the length of a
// file to 0, which its open with OTRUNC does as well.
func (c *conn) wstat(t *plan9.Fcall) {
	f, err := c.fid(t.Fid)
	if err != nil {
		c.error(t.Tag, err)
		return
	}
	d, err := plan9.UnmarshalDir(t.Stat)
	if err != nil {
		c.error(t.Tag, err)
		return
	}
	var null plan9.Dir
	null.Null()
	if d.Length == 0 {
		if _, ok := f.node().(File); ok {
			d.Length = null.Length
		}
	}
	if *d != null {
		c.error(t.Tag, errPerm)
		return
	}
	c.respond(t.Tag, &plan9.Fcall{Type: plan9.Rwstat})
}
