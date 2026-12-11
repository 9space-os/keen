// Package keenfs serves keen's agent as files, the Plan 9 way to give a
// program its user interfaces: rc and cat, acme (Keen), or any program that
// reads and writes files, here or over the network.
//
//	/mnt/keen/
//		ctl	read: the default directory, provider, model, and the
//			MCP servers: "mcp name state tools N [error ...]"
//		new	open: a new session N; read: N
//		N/
//			prompt	write: a message (one per open), which starts a turn
//			log	read: the conversation as text; at its end the read
//				waits while a turn runs and gives EOF when it is over
//			events	read: the same as lines "kind text" (text with \ and
//				newline as \\ and \n): user, text, think, tool, end,
//				diff, ask, question, answer, retry, compact, clear,
//				error, done;
//				at its end the read waits for more until the session
//				is closed
//			ask	read: the question pending; write: to a tool's request
//				allow, session or deny; to the agent's question
//				(ask_user) the number of an option, other words or
//				cancel
//			ctl	read: dir, provider, model, mode, state (idle, busy,
//				asking, question), session, tokens; write: stop, mode
//				build|plan|yolo, clear, close, cd dir (before the
//				first turn: the session works in dir)
package keenfs

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/fhs/9fans-go/plan9"

	"github.com/mochow13/keen-code/internal/config"
	keenmcp "github.com/mochow13/keen-code/internal/mcp"
	"github.com/mochow13/keen-code/internal/ninep"
)

// Config is what every session starts from.
type Config struct {
	Dir      string // a new session's working directory
	Global   *config.GlobalConfig
	Resolved *config.ResolvedConfig
	MCP      keenmcp.Runtime // may be nil
}

// FS is keenfs' tree.
type FS struct {
	cfg  Config
	root *ninep.FuncDir
	ctl  ninep.Node
	new  ninep.Node

	mu       sync.Mutex
	sessions map[int]*sessionNode
	next     int
}

type sessionNode struct {
	s   *Session
	dir *ninep.FuncDir
}

func New(cfg Config) *FS {
	f := &FS{cfg: cfg, sessions: map[int]*sessionNode{}}
	f.root = &ninep.FuncDir{D: ninep.NewStat("/", plan9.DMDIR|0555), List: f.list}
	f.ctl = &ninep.FuncFile{D: ninep.NewStat("ctl", 0444), OpenFn: func(uint8) (ninep.Handle, error) {
		return ninep.Bytes(f.status()), nil
	}}
	f.new = &ninep.FuncFile{D: ninep.NewStat("new", 0444), OpenFn: func(uint8) (ninep.Handle, error) {
		id, err := f.NewSession(f.cfg.Dir)
		if err != nil {
			return nil, err
		}
		return ninep.Bytes(strconv.Itoa(id) + "\n"), nil
	}}
	return f
}

// Root is the tree's root, for ninep.Serve.
func (f *FS) Root() ninep.Dir { return f.root }

func (f *FS) list() []ninep.Node {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := make([]int, 0, len(f.sessions))
	for id := range f.sessions {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	nodes := []ninep.Node{f.ctl, f.new}
	for _, id := range ids {
		nodes = append(nodes, f.sessions[id].dir)
	}
	return nodes
}

func (f *FS) status() string {
	var b strings.Builder
	r := f.cfg.Resolved
	if r == nil || r.Provider == "" {
		fmt.Fprintf(&b, "dir %s\nprovider none\n", f.cfg.Dir)
	} else {
		fmt.Fprintf(&b, "dir %s\nprovider %s\nmodel %s\n", f.cfg.Dir, r.Provider, r.Model)
	}
	if f.cfg.MCP != nil {
		for _, st := range f.cfg.MCP.Servers() {
			fmt.Fprintf(&b, "mcp %s %s tools %d", st.Name, st.State, st.ToolCount)
			if st.LastError != "" {
				fmt.Fprintf(&b, " error %s", strings.ReplaceAll(st.LastError, "\n", " "))
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// NewSession makes session N, working in dir.
func (f *FS) NewSession(dir string) (int, error) {
	f.mu.Lock()
	f.next++
	id := f.next
	f.mu.Unlock()
	s, err := newSession(id, dir, f.cfg)
	if err != nil {
		return 0, err
	}
	n := &sessionNode{s: s}
	n.dir = &ninep.FuncDir{D: ninep.NewStat(strconv.Itoa(id), plan9.DMDIR|0555), List: f.sessionFiles(n)}
	f.mu.Lock()
	f.sessions[id] = n
	f.mu.Unlock()
	return id, nil
}

// Session is session N, or nil.
func (f *FS) Session(id int) *Session {
	f.mu.Lock()
	defer f.mu.Unlock()
	if n := f.sessions[id]; n != nil {
		return n.s
	}
	return nil
}

func (f *FS) remove(id int) {
	f.mu.Lock()
	var s *Session
	if n := f.sessions[id]; n != nil {
		s = n.s
	}
	delete(f.sessions, id)
	f.mu.Unlock()
	if s != nil {
		s.close()
	}
}

// Close ends all sessions.
func (f *FS) Close() {
	f.mu.Lock()
	ids := make([]int, 0, len(f.sessions))
	for id := range f.sessions {
		ids = append(ids, id)
	}
	f.mu.Unlock()
	for _, id := range ids {
		f.remove(id)
	}
}

type stream struct {
	s      *Session
	events bool
}

func (h stream) Read(ctx context.Context, p []byte, off int64) (int, error) {
	return h.s.read(ctx, h.events, p, off)
}
func (stream) Write(context.Context, []byte, int64) (int, error) {
	return 0, fmt.Errorf("permission denied")
}
func (stream) Close() error { return nil }

// chdir moves session n, which has had no turn, to dir: a new session there.
func (f *FS) chdir(n *sessionNode, dir string) error {
	f.mu.Lock()
	old := n.s
	f.mu.Unlock()
	if !old.fresh() {
		return fmt.Errorf("cd: the session has had a turn; open new for another")
	}
	if fi, err := os.Stat(dir); err != nil {
		return err
	} else if !fi.IsDir() {
		return fmt.Errorf("cd: %s is not a directory", dir)
	}
	s, err := newSession(old.id, dir, f.cfg)
	if err != nil {
		return err
	}
	f.mu.Lock()
	n.s = s
	f.mu.Unlock()
	old.close()
	return nil
}

func (f *FS) sessionFiles(n *sessionNode) func() []ninep.Node {
	cur := func() *Session {
		f.mu.Lock()
		defer f.mu.Unlock()
		return n.s
	}
	prompt := &ninep.FuncFile{D: ninep.NewStat("prompt", 0222), OpenFn: func(uint8) (ninep.Handle, error) {
		s := cur()
		return &ninep.Collect{Done: func(b []byte) { s.Prompt(string(b)) }}, nil
	}}
	log := &ninep.FuncFile{D: ninep.NewStat("log", 0444), Length: func() int64 { return cur().length(false) },
		OpenFn: func(uint8) (ninep.Handle, error) { return stream{cur(), false}, nil }}
	events := &ninep.FuncFile{D: ninep.NewStat("events", 0444), Length: func() int64 { return cur().length(true) },
		OpenFn: func(uint8) (ninep.Handle, error) { return stream{cur(), true}, nil }}
	ask := &ninep.FuncFile{D: ninep.NewStat("ask", 0666), OpenFn: func(uint8) (ninep.Handle, error) {
		s := cur()
		return ninep.Lines{Bytes: ninep.Bytes(s.Question()), Do: s.Answer}, nil
	}}
	ctl := &ninep.FuncFile{D: ninep.NewStat("ctl", 0666), OpenFn: func(uint8) (ninep.Handle, error) {
		s := cur()
		return ninep.Lines{Bytes: ninep.Bytes(s.Status()), Do: func(cmd string) error {
			c := strings.TrimSpace(cmd)
			switch {
			case c == "close":
				f.remove(s.id)
				return nil
			case strings.HasPrefix(c, "cd "):
				return f.chdir(n, strings.TrimSpace(c[3:]))
			}
			return s.Ctl(cmd)
		}}, nil
	}}
	files := []ninep.Node{ask, ctl, events, log, prompt}
	return func() []ninep.Node { return files }
}
