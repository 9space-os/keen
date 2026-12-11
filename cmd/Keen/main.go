// Keen is keen's agent in an acme window, by keenfs (/mnt/keen).
//
// Run from acme (Keen in a tag): a new session in the window's directory, or
// with -n N the session N. Text typed after the output is the prompt; a
// newline typed at its end sends it, as in win, and so does Send (for text
// with newlines of its own, pasted). While the agent asks a question (?),
// what is sent answers it: the number of an option, other words, or cancel. The tag's Stop ends the turn, Allow, Session and Deny answer the
// agent's question, Clear starts the conversation anew, Mode build|plan|yolo
// sets the mode; Del closes the session. File names in the output are
// plumbed as anywhere in acme.
//
// When /mnt/keen is not there, Keen starts keenfs, which mounts it in the
// name space Keen runs in.
//
// usage: Keen [-n N] [-k /mnt/keen]
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/fhs/9fans-go/acme"
)

var mnt string

func main() {
	num := flag.Int("n", 0, "attach to session `N` (default: a new one in the current directory)")
	flag.StringVar(&mnt, "k", "/mnt/keen", "where keenfs is mounted")
	flag.Parse()
	log.SetPrefix("Keen: ")
	log.SetFlags(0)

	dir, err := os.Getwd()
	if err != nil {
		log.Fatal(err)
	}
	if err := ensureKeenfs(dir); err != nil {
		log.Fatal(err)
	}
	id := *num
	if id == 0 {
		b, err := os.ReadFile(filepath.Join(mnt, "new"))
		if err != nil {
			log.Fatal(err)
		}
		if id, err = strconv.Atoi(strings.TrimSpace(string(b))); err != nil {
			log.Fatalf("new: %q", b)
		}
		if err := ctl(id, "cd "+dir); err != nil {
			log.Fatal(err)
		}
	} else if st, err := readFile(id, "ctl"); err == nil {
		for _, l := range strings.Split(st, "\n") {
			if d, ok := strings.CutPrefix(l, "dir "); ok {
				dir = d
			}
		}
	} else {
		log.Fatal(err)
	}

	w, err := acme.New()
	if err != nil {
		log.Fatal(err)
	}
	k := &keen{w: w, id: id}
	w.Name("%s/+Keen.%d", strings.TrimSuffix(dir, "/"), id)
	w.Write("tag", []byte(" Send Stop Allow Session Deny Clear"))
	go k.follow()
	k.events()
}

// ensureKeenfs starts keenfs when nothing is mounted at mnt; keenfs mounts
// it in this name space, which keenfs shares.
func ensureKeenfs(dir string) error {
	if _, err := os.Stat(filepath.Join(mnt, "new")); err == nil {
		return nil
	}
	cmd := exec.Command("keenfs", "-d", dir, "-m", mnt)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("keenfs: %v", err)
	}
	for i := 0; i < 50; i++ {
		if _, err := os.Stat(filepath.Join(mnt, "new")); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("keenfs did not mount " + mnt)
}

func path(id int, name string) string {
	return filepath.Join(mnt, strconv.Itoa(id), name)
}

func readFile(id int, name string) (string, error) {
	b, err := os.ReadFile(path(id, name))
	return string(b), err
}

// write writes s to a file of session id in one write.
func write(id int, name, s string) error {
	f, err := os.OpenFile(path(id, name), os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = f.Write([]byte(s))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func ctl(id int, cmd string) error { return write(id, "ctl", cmd) }

type keen struct {
	w  *acme.Win
	id int

	mu sync.Mutex
	q  int // the output point: the rune offset where output goes in
}

// insert puts text in at the output point.
func (k *keen) insert(text string) {
	if text == "" {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.w.Addr("#%d", k.q); err != nil {
		return
	}
	k.w.Write("data", []byte(text))
	k.q += utf8.RuneCountInString(text)
	k.w.Ctl("clean")
}

// follow reads the session's events; after each it takes what the log has
// grown by (its length by stat: the read does not wait) into the window.
func (k *keen) follow() {
	f, err := os.Open(path(k.id, "events"))
	if err != nil {
		k.w.Errf("events: %v", err)
		return
	}
	defer f.Close()
	var off int64
	sync := func() {
		st, err := os.Stat(path(k.id, "log"))
		if err != nil || st.Size() <= off {
			return
		}
		lf, err := os.Open(path(k.id, "log"))
		if err != nil {
			return
		}
		b := make([]byte, st.Size()-off)
		n, _ := lf.ReadAt(b, off)
		lf.Close()
		// a rune cut at the end waits for the rest
		for n > 0 && !utf8.Valid(b[:n]) {
			n--
		}
		off += int64(n)
		k.insert(string(b[:n]))
	}
	sync()
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadString('\n')
		if line != "" {
			sync()
		}
		if err == io.EOF {
			k.w.Ctl("clean")
			k.w.Del(true)
			os.Exit(0)
		}
		if err != nil {
			k.w.Errf("events: %v", err)
			return
		}
	}
}

// events handles the window's events: commands, and the user's edits,
// which move the output point when they come before it.
func (k *keen) events() {
	for e := range k.w.EventChan() {
		switch e.C2 {
		case 'I', 'D':
			if e.C1 != 'K' && e.C1 != 'M' {
				continue
			}
			k.mu.Lock()
			if e.Q0 < k.q {
				if e.C2 == 'I' {
					k.q += e.Q1 - e.Q0
				} else {
					k.q -= min(e.Q1, k.q) - e.Q0
				}
			}
			k.mu.Unlock()
			if e.C1 == 'K' && e.C2 == 'I' && string(e.Text) == "\n" && k.atEnd(e.Q1) {
				if err := k.send(); err != nil {
					k.w.Errf("Send: %v", err)
				}
			}
		case 'x', 'X':
			if !k.execute(strings.TrimSpace(string(e.Text))) {
				k.w.WriteEvent(e)
			}
		case 'l', 'L':
			k.w.WriteEvent(e)
		}
	}
	ctl(k.id, "close")
	os.Exit(0)
}

func (k *keen) execute(cmd string) bool {
	f := strings.Fields(cmd)
	if len(f) == 0 {
		return false
	}
	var err error
	switch f[0] {
	case "Send":
		err = k.send()
	case "Stop":
		err = ctl(k.id, "stop")
	case "Allow", "Session", "Deny":
		if state(k.id) == "question" {
			err = errors.New("the agent asks: type the number of an answer, or your own, and Enter")
			break
		}
		err = write(k.id, "ask", strings.ToLower(f[0]))
	case "Clear":
		err = ctl(k.id, "clear")
	case "Mode":
		err = ctl(k.id, "mode "+strings.Join(f[1:], " "))
	case "Del":
		ctl(k.id, "close")
		k.w.Ctl("clean")
		k.w.Del(true)
		os.Exit(0)
	default:
		return false
	}
	if err != nil {
		k.w.Errf("%s: %v", f[0], err)
	}
	return true
}

// atEnd: q is the end of the body.
func (k *keen) atEnd(q int) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.w.Addr("$"); err != nil {
		return false
	}
	q0, _, err := k.w.ReadAddr()
	return err == nil && q0 == q
}

// send takes the text after the output point out of the window and writes
// it to the prompt; the log shows it again, as the conversation has it.
func (k *keen) send() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.w.Addr("#%d,$", k.q); err != nil {
		return err
	}
	b, err := k.w.ReadAll("xdata")
	if err != nil {
		return err
	}
	text := strings.TrimSpace(string(b))
	if text == "" {
		return nil
	}
	if err := k.w.Addr("#%d,$", k.q); err != nil {
		return err
	}
	if _, err := k.w.Write("data", nil); err != nil {
		return err
	}
	// while a question is pending, what is typed answers it
	if st := state(k.id); st == "question" || st == "asking" {
		return write(k.id, "ask", text)
	}
	return write(k.id, "prompt", text)
}

// state is the session's state of its ctl file: idle, busy, asking (a
// tool's request for permission) or question (the agent's question).
func state(id int) string {
	st, _ := readFile(id, "ctl")
	for _, l := range strings.Split(st, "\n") {
		if s, ok := strings.CutPrefix(l, "state "); ok {
			return s
		}
	}
	return ""
}
