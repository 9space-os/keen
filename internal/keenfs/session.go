package keenfs

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/mochow13/keen-code/internal/agentcore"
	"github.com/mochow13/keen-code/internal/app"
	replpermissions "github.com/mochow13/keen-code/internal/cli/repl/permissions"
	"github.com/mochow13/keen-code/internal/config"
	"github.com/mochow13/keen-code/internal/llm"
	"github.com/mochow13/keen-code/internal/usage"
)

// Session is one conversation with the agent: the directory N of keenfs.
type Session struct {
	id  int
	dir string

	life context.Context
	stop context.CancelFunc

	core     agentcore.AgentCore
	sessions *app.Session
	perms    *replpermissions.Requester

	mu      sync.Mutex
	changed chan struct{} // closed when the streams grow or the state changes
	log     []byte
	events  []byte
	busy    bool
	turns   int                // started so far
	cancel  context.CancelFunc // of the running turn
	mode    agentcore.Mode
	ask     *replpermissions.Request
	usage   *agentcore.TokenUsage
	closed  bool
}

func newSession(id int, dir string, cfg Config) (*Session, error) {
	if cfg.Resolved == nil || cfg.Resolved.Provider == "" {
		return nil, errors.New("no provider configured (keen's configs.json)")
	}
	resolved := *cfg.Resolved
	client, err := llm.NewClient(&resolved)
	if err != nil {
		return nil, err
	}
	life, stop := context.WithCancel(context.Background())
	s := &Session{id: id, dir: dir, life: life, stop: stop, changed: make(chan struct{}), mode: agentcore.ModeBuild}
	s.core = agentcore.New(client, dir, &resolved, cfg.Global)
	s.core.SetMode(agentcore.ModeBuild)
	projectPerms, err := config.LoadProjectPermissions(dir)
	if err != nil {
		projectPerms = config.NewProjectPermissions()
	}
	s.perms = replpermissions.NewRequester(projectPerms)
	usageCh := make(chan usage.Record, 64)
	go func() {
		for {
			select {
			case <-usageCh:
			case <-life.Done():
				return
			}
		}
	}()
	s.core.SetupTools(life, s.perms, s, nil, cfg.MCP, false, usageCh)
	if s.sessions, err = app.NewSession(s.core, dir); err != nil {
		s.sessions = app.NewSessionWithoutStore(s.core)
	}
	go s.permissions()
	return s, nil
}

// notify wakes the readers waiting for more; s.mu is held.
func (s *Session) notify() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// emit appends to the log (as it is) and to the events (one line).
func (s *Session) emit(logText, kind, arg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log = append(s.log, logText...)
	s.events = append(s.events, kind...)
	if arg != "" {
		s.events = append(s.events, ' ')
		s.events = append(s.events, escape(arg)...)
	}
	s.events = append(s.events, '\n')
	s.notify()
}

// line starts the log's text on a line of its own; s.mu is not held.
func (s *Session) nl() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.log) > 0 && s.log[len(s.log)-1] != '\n' {
		return "\n"
	}
	return ""
}

// escape keeps an event on one line: \ and newline as \\ and \n.
func escape(s string) string {
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`).Replace(s)
}

// Prompt starts a turn with text; the answer comes in the streams.
func (s *Session) Prompt(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.busy {
		s.mu.Unlock()
		s.emit(s.nl()+"! busy: a turn is running (echo stop >ctl)\n", "error", "busy")
		return
	}
	ctx, cancel := context.WithCancel(s.life)
	s.busy, s.cancel = true, cancel
	s.turns++
	s.notify()
	s.mu.Unlock()
	s.emit(s.nl()+"> "+strings.ReplaceAll(text, "\n", "\n> ")+"\n", "user", text)
	go s.run(ctx, text)
}

func (s *Session) run(ctx context.Context, text string) {
	err := s.turn(ctx, text)
	switch {
	case err == nil:
		s.emit(s.nl(), "done", "")
	case errors.Is(err, context.Canceled):
		s.emit(s.nl()+"! stopped\n", "error", "stopped")
	default:
		s.emit(s.nl()+"! "+err.Error()+"\n", "error", err.Error())
	}
	s.mu.Lock()
	s.busy, s.cancel, s.ask = false, nil, nil
	s.notify()
	s.mu.Unlock()
}

// turn runs one turn as the REPL does: the answer and the tool calls into
// the streams and the transcript, the assistant's message into the history
// and the session's store.
func (s *Session) turn(ctx context.Context, text string) error {
	turn, err := s.sessions.StartTurn(ctx, text)
	if err != nil {
		return err
	}
	defer turn.Close()
	turn.ConfigureMemory(s.dir, false)
	var rec recorder
	finish := func(err error) error {
		msg := agentcore.Message{Role: agentcore.RoleAssistant, Content: rec.response, TurnMemory: turn.Memory()}
		if err == nil {
			s.core.AppendMessage(msg)
			return s.sessions.AppendAssistantTurn(rec.items, msg, false, "")
		}
		if rec.response != "" || (msg.TurnMemory != nil && !msg.TurnMemory.IsEmpty()) {
			s.core.AppendMessage(msg)
			_ = s.sessions.AppendAssistantTurn(rec.items, msg, errors.Is(err, context.Canceled), err.Error())
		}
		return err
	}
	for {
		var ev agentcore.StreamEvent
		var ok bool
		select {
		case ev, ok = <-turn.Events:
		case <-ctx.Done():
			return finish(ctx.Err())
		}
		if !ok {
			if ctx.Err() != nil {
				return finish(ctx.Err())
			}
			return finish(nil)
		}
		switch ev.Type {
		case agentcore.StreamEventTypeChunk:
			rec.text(ev.Content)
			s.emit(ev.Content, "text", ev.Content)
		case agentcore.StreamEventTypeReasoningChunk:
			rec.reasoning(ev.Content)
			s.emit("", "think", ev.Content)
		case agentcore.StreamEventTypeToolStart:
			if ev.ToolCall != nil {
				rec.toolStart(ev.ToolCall)
				s.emit(s.nl()+"\t"+toolLine(ev.ToolCall)+"\n", "tool", ev.ToolCall.Name+" "+toolArg(ev.ToolCall))
			}
		case agentcore.StreamEventTypeToolEnd:
			if ev.ToolCall != nil {
				turn.RecordToolCall(ev.ToolCall, rec.response)
				rec.toolEnd(ev.ToolCall)
				res := toolResult(ev.ToolCall)
				l := ""
				if res != "ok" {
					l = s.nl() + "\t\t" + res + "\n"
				}
				s.emit(l, "end", ev.ToolCall.Name+" "+res)
			}
		case agentcore.StreamEventTypeUsage:
			s.mu.Lock()
			s.usage = ev.Usage
			s.mu.Unlock()
		case agentcore.StreamEventTypeRetry:
			rec.rewind()
			s.emit(s.nl()+"! retrying\n", "retry", fmt.Sprint(ev.Attempt))
		case agentcore.StreamEventTypeAutoCompactionApplied:
			c := ev.AutoCompaction
			if c == nil || len(c.Replacement) == 0 {
				return finish(errors.New("automatic compaction applied without replacement history"))
			}
			replacement := s.core.WithoutSystemMessages(c.Replacement)
			msg := agentcore.Message{Role: agentcore.RoleAssistant, Content: rec.response, TurnMemory: turn.Memory()}
			if err := s.sessions.AppendAutoCompaction(rec.items, msg, replacement); err != nil {
				return err
			}
			s.core.ReplaceMessages(replacement)
			rec = recorder{}
			turn.ResetMemory()
			s.emit(s.nl()+"! context compacted\n", "compact", "")
		case agentcore.StreamEventTypeDone:
			return finish(nil)
		case agentcore.StreamEventTypeIncomplete, agentcore.StreamEventTypeError:
			err := ev.Error
			if err == nil {
				err = errors.New("LLM stream incomplete")
			}
			return finish(err)
		}
	}
}

// EmitDiff (agentcore.DiffEmitter): an edit's diff into the streams.
func (s *Session) EmitDiff(lines []agentcore.EditDiffLine) {
	const max = 60
	var b strings.Builder
	b.WriteString(s.nl())
	for i, l := range lines {
		if i == max {
			fmt.Fprintf(&b, "\t\t... %d lines more\n", len(lines)-max)
			break
		}
		c := " "
		switch l.Kind {
		case agentcore.EditDiffLineAdded:
			c = "+"
		case agentcore.EditDiffLineRemoved:
			c = "-"
		case agentcore.EditDiffLineHunk:
			c = ""
		}
		b.WriteString("\t\t" + c + l.Content + "\n")
	}
	var ev strings.Builder
	for _, l := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
		ev.WriteString(strings.TrimPrefix(l, "\t\t") + "\n")
	}
	s.emit(b.String(), "diff", strings.TrimPrefix(ev.String(), "\n"))
}

// permissions answers the tools' requests by the ask file.
func (s *Session) permissions() {
	for {
		select {
		case req := <-s.perms.GetRequestChan():
			s.mu.Lock()
			s.ask = req
			s.notify()
			s.mu.Unlock()
			q := question(req)
			s.emit(s.nl()+"? "+q+"\n", "ask", q)
		case <-s.life.Done():
			return
		}
	}
}

func question(r *replpermissions.Request) string {
	what := r.Path
	if r.ResolvedPath != "" && r.ResolvedPath != r.Path {
		what += " (" + r.ResolvedPath + ")"
	}
	if r.IsDangerous {
		return fmt.Sprintf("%s wants to run a dangerous command: %s; echo allow or deny >ask", r.ToolName, what)
	}
	return fmt.Sprintf("%s wants %s; echo allow, session (for this tool from now on) or deny >ask", r.ToolName, what)
}

// Answer answers the question pending in ask.
func (s *Session) Answer(word string) error {
	word = strings.ToLower(strings.TrimSpace(word))
	var c replpermissions.Choice
	switch word {
	case "allow", "yes", "y":
		c = replpermissions.ChoiceAllow
	case "session", "always":
		c = replpermissions.ChoiceAllowSession
	case "deny", "no", "n":
		c = replpermissions.ChoiceDeny
	default:
		return fmt.Errorf("answer allow, session or deny, not %q", word)
	}
	s.mu.Lock()
	req := s.ask
	s.ask = nil
	s.mu.Unlock()
	if req == nil {
		return errors.New("no question pending")
	}
	s.perms.SendResponse(c, req.ToolName)
	s.emit("\t\t"+word+"\n", "answer", word)
	return nil
}

// Question is the pending question, or "".
func (s *Session) Question() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ask == nil {
		return ""
	}
	return question(s.ask) + "\n"
}

// Ctl runs a command of the session's ctl file.
func (s *Session) Ctl(cmd string) error {
	f := strings.Fields(cmd)
	if len(f) == 0 {
		return nil
	}
	switch f[0] {
	case "stop":
		s.mu.Lock()
		cancel := s.cancel
		s.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return nil
	case "mode":
		if len(f) != 2 {
			return errors.New("usage: mode build|plan|yolo")
		}
		m := agentcore.Mode(f[1])
		switch m {
		case agentcore.ModeBuild, agentcore.ModePlan, agentcore.ModeYolo:
		default:
			return errors.New("usage: mode build|plan|yolo")
		}
		s.mu.Lock()
		s.mode = m
		s.mu.Unlock()
		s.core.SetMode(m)
		s.perms.SetYoloMode(m == agentcore.ModeYolo)
		return nil
	case "clear":
		s.mu.Lock()
		busy := s.busy
		s.mu.Unlock()
		if busy {
			return errors.New("a turn is running")
		}
		s.core.ClearMessages()
		s.sessions.Reset()
		s.perms.ResetSessionPermissions()
		s.emit(s.nl()+"! cleared\n", "clear", "")
		return nil
	}
	return fmt.Errorf("unknown command %q", f[0])
}

// Status is the session's ctl file read.
func (s *Session) Status() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.core.Config()
	state := "idle"
	if s.ask != nil {
		state = "asking"
	} else if s.busy {
		state = "busy"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "dir %s\nprovider %s\nmodel %s\nmode %s\nstate %s\n", s.dir, cfg.Provider, cfg.Model, s.mode, state)
	if id := s.sessions.CurrentID(); id != "" {
		fmt.Fprintf(&b, "session %s\n", id)
	}
	if s.usage != nil {
		fmt.Fprintf(&b, "tokens %d in %d out\n", s.usage.InputTokens, s.usage.OutputTokens)
	}
	return b.String()
}

// read reads a stream at off: what is there, else it waits. The log gives
// EOF (0 bytes) at its end when no turn runs; the events only when the
// session is closed: a client follows them across turns.
func (s *Session) read(ctx context.Context, events bool, p []byte, off int64) (int, error) {
	for {
		s.mu.Lock()
		data := s.log
		if events {
			data = s.events
		}
		if off < int64(len(data)) {
			n := copy(p, data[off:])
			s.mu.Unlock()
			return n, nil
		}
		if s.closed || (!events && !s.busy) {
			s.mu.Unlock()
			return 0, nil
		}
		ch := s.changed
		s.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return 0, errors.New("interrupted")
		}
	}
}

func (s *Session) length(events bool) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if events {
		return int64(len(s.events))
	}
	return int64(len(s.log))
}

func (s *Session) close() {
	s.mu.Lock()
	s.closed = true
	s.notify()
	s.mu.Unlock()
	s.stop()
}

// fresh: no turn has been started (the session may move to another directory).
func (s *Session) fresh() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turns == 0 && !s.closed
}
