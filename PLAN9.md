# keen on 9space

This repository is keen-code (MIT, Copyright (c) 2025 Motta Kin; see
`LICENSE` and `README.md`) with a port to 9space, a distribution built on
9front (Plan 9). The port is on branch `plan9`; `upstream` is keen-code's
repository. It lives in 9space as `tools/keen` (`KEEN_DIR` of
`dist/paths.env`).

On Plan 9 keen has no terminal user interface: Bubble Tea needs a Unix
terminal. Instead the agent is a file server, and its clients are small
programs. That is the Plan 9 way: rc, cat and echo are clients too, and so is
any machine that mounts the server.

## Programs

- `keenfs` (`cmd/keenfs`) serves the agent's sessions as files. On Plan 9 it
  posts itself in `/srv/keen.$user.PID` and mounts on `/mnt/keen` (`-s NAME`,
  `-m DIR` change both). Elsewhere it listens on `-a unix!PATH` or
  `-a tcp!HOST!PORT`. `-d DIR` is the directory new sessions start in. It
  reads keen's configuration (`$home/.keen/configs.json`) as keen does, and
  starts the MCP servers of `$home/.keen/mcp/configs.json` (`-mcp-config`),
  whose tools the sessions get as keen's REPL gives them (skills).
- `Keen` (`cmd/Keen`) is a session in an acme window. Run it from acme's tag
  in a directory. If nothing is mounted on `/mnt/keen` it starts keenfs.

The files (`internal/keenfs`):

| File | What |
|---|---|
| `/mnt/keen/new` | read: makes a session and gives its number N |
| `/mnt/keen/ctl` | read: directory, provider, model, the MCP servers (`mcp NAME STATE tools N`) |
| `N/prompt` | write: a prompt starts a turn |
| `N/log` | read: the conversation as text; at its end the read waits while a turn runs |
| `N/events` | read: the same as lines for programs (`user`, `text`, `tool`, `end`, `diff`, `ask`, `question`, `answer`, `done`, `error`, ...); at its end the read waits until the session is closed |
| `N/ask` | read: what is pending. Write `allow`, `session` (this tool from now on) or `deny` to answer a tool's request; the number of an option, other words, or `cancel` to answer the agent's question (ask_user). Both show as `?` in the log |
| `N/ctl` | read: the session's state (`idle`, `busy`, `asking`: a tool's request, `question`: the agent's); write `stop`, `mode build`, `mode plan`, `mode yolo`, `clear`, `cd DIR` (before the first prompt), `close` |

```rc
n=`{cat /mnt/keen/new}
echo 'what does main.go do?' >/mnt/keen/$n/prompt
cat /mnt/keen/$n/log
```

## Changes for Plan 9

- The shell tool is `rc` (`internal/tools/shell_plan9.go`). It runs through
  9front-mcp's `rcexec` (`MCP_DIR/rcexec`), so the command gets a note group
  and a name space of its own.
- The system prompt adds 9front-mcp's Plan 9 guide (`MCP_DIR/plan9guide`),
  which covers rc, the tools, git as `git/...` and name spaces.
- The file guard blocks the system's directories (`/bin`, `/dev`, `/mnt`,
  `/srv`, `/proc`, `/adm`, ...) and `#` device names
  (`internal/filesystem/guard_paths_plan9.go`). The command classifier knows
  `fshalt`, `disk/*` and `auth/*` (`internal/tools/bashclassifier_plan9.go`).
- `internal/ninep` is a small 9P2000 server. A Tflush cancels the read it
  flushes, and the answer is not sent.
- 9fans-go is `github.com/fhs/9fans-go`, the fork acme-lsp uses. Its acme
  package opens `/mnt/acme` on Plan 9, while 9fans.net/go's dials
  plan9port's name space. Its 9P client exists only off Plan 9, so
  `internal/ninep`'s tests run on the host.
- Go's `syscall.ELOOP` for plan9 comes from 9space's Go (patch 0018).
- `internal/lru` replaces hashicorp/golang-lru (MPL-2.0): 9space's CD
  carries MPL code only in the browser.
- `app.LoadRuntime`, `app.StartMCP` and `app.SyncMCPSkills` are the REPL's
  code, moved out of the Bubble Tea packages, so that keenfs and the REPL
  share them.

## Build

```sh
scripts/9space-build.sh                 # out/amd64/keenfs, out/amd64/Keen
objtype=arm64 scripts/9space-build.sh
```

The script writes `go.work`, which adds `MCP_DIR`, and builds with 9space's
Go (`GO_DIR`). The tests run on Linux:
`go test ./internal/ninep ./internal/app ./internal/cli/...`.

`scripts/cd-files.sh DEST OBJTYPE` builds the programs and puts them, an
example configuration (`plan9/configs.example.json`), keen's licence and the
licences of Go and of the linked modules into a staged root: the tree's
`stage-dist.sh` with `KEEN=1`, `dist/bin/mkcd -keen`.

The wiki's page Developing (`dist/wiki/Developing.md`) describes the setup
on 9space.
