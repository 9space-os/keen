package keenfs

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/mochow13/keen-code/internal/agentcore"
	"github.com/mochow13/keen-code/internal/session"
)

// recorder keeps a turn's transcript for the session's store and the
// assistant's visible answer (response), as the REPL's stream handler does.
type recorder struct {
	items    []session.TranscriptItem
	response string
}

func (r *recorder) text(chunk string) {
	if chunk == "" {
		return
	}
	r.response += chunk
	if n := len(r.items); n > 0 && r.items[n-1].Kind == session.TranscriptItemText {
		r.items[n-1].Content += chunk
		return
	}
	r.items = append(r.items, session.TranscriptItem{Kind: session.TranscriptItemText, Content: chunk})
}

func (r *recorder) reasoning(chunk string) {
	if n := len(r.items); n > 0 && r.items[n-1].Kind == session.TranscriptItemReasoning {
		r.items[n-1].Content += chunk
		return
	}
	r.items = append(r.items, session.TranscriptItem{Kind: session.TranscriptItemReasoning, Content: chunk})
}

func (r *recorder) toolStart(c *agentcore.ToolCall) {
	r.items = append(r.items, session.TranscriptItem{
		Kind:      session.TranscriptItemToolStart,
		ToolStart: &session.ToolStartPayload{Name: c.Name, Input: maps.Clone(c.Input)},
	})
}

func (r *recorder) toolEnd(c *agentcore.ToolCall) {
	r.items = append(r.items, session.TranscriptItem{
		Kind: session.TranscriptItemToolEnd,
		ToolEnd: &session.ToolEndPayload{
			Name: c.Name, Input: maps.Clone(c.Input), Output: c.Output,
			Error: c.Error, DurationNS: c.Duration.Nanoseconds(),
		},
	})
}

// rewind drops the text of a failed attempt before its retry.
func (r *recorder) rewind() {
	for n := len(r.items); n > 0; n = len(r.items) {
		k := r.items[n-1].Kind
		if k != session.TranscriptItemText && k != session.TranscriptItemReasoning {
			break
		}
		r.items = r.items[:n-1]
	}
	var b strings.Builder
	for _, it := range r.items {
		if it.Kind == session.TranscriptItemText {
			b.WriteString(it.Content)
		}
	}
	r.response = b.String()
}

// toolArg is the input a tool call is about: the command, the path, the
// pattern, else the input as JSON.
func toolArg(c *agentcore.ToolCall) string {
	for _, k := range []string{"command", "path", "pattern", "url", "query"} {
		if v, ok := c.Input[k].(string); ok && v != "" {
			return v
		}
	}
	b, _ := json.Marshal(c.Input)
	return string(b)
}

// toolLine is the log's line for a tool call: its name and what it is about,
// a path as acme's plumber takes it.
func toolLine(c *agentcore.ToolCall) string {
	arg := toolArg(c)
	if i := strings.IndexByte(arg, '\n'); i >= 0 {
		arg = arg[:i] + " ..."
	}
	if len(arg) > 200 {
		arg = arg[:200] + " ..."
	}
	if p, ok := c.Input["path"].(string); ok && arg == p {
		if off, ok := c.Input["offset"].(float64); ok && off > 0 {
			arg = fmt.Sprintf("%s:%d", p, int(off))
		}
	}
	return c.Name + ": " + arg
}

// toolResult is "ok", or why the call failed.
func toolResult(c *agentcore.ToolCall) string {
	if c.Error != "" {
		return "error: " + firstLine(c.Error)
	}
	if out, ok := c.Output.(map[string]any); ok {
		if code, ok := out["exit_code"].(int); ok && code != 0 {
			if st, ok := out["stderr"].(string); ok && strings.TrimSpace(st) != "" {
				return "failed: " + firstLine(st)
			}
			return fmt.Sprintf("failed: exit code %d", code)
		}
	}
	return "ok"
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
