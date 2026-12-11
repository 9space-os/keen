package tools

import (
	"context"

	"9front-mcp/rcexec"
)

// The shell tool on Plan 9: rc, run by 9front-mcp's rcexec (tools/mcp) in a
// note group and a name space of its own, so that a timeout kills all it
// started and its binds do not reach keen.

const BashToolName = "rc"

const shellCommandDescription = "The rc(1) command line to execute. Quote with '...' only ('' inside is a quote). Prefer simple single commands over long chains."

// runShellCommand runs command in rc. Plan 9 programs write stdout and
// stderr to one window as they come, so both come back as stdout, in order;
// a failed command's exit string ($status) is the stderr, exit code 1.
func runShellCommand(ctx context.Context, command string) (stdout, stderr []byte, exitCode int, err error) {
	r, err := rcexec.Run(ctx, rcexec.Cmd{Script: command})
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, 0, ctx.Err()
		}
		return nil, nil, 0, err
	}
	if r.Status != "" {
		return []byte(r.Output), []byte("status: " + r.Status + "\n"), 1, nil
	}
	return []byte(r.Output), nil, 0, nil
}

const shellToolDescription = `Execute a command line in rc(1), the shell of this Plan 9 (9front) system. Use this through the tool API whenever you say you will run, execute, test, build, or invoke a command. Do not merely describe command execution in assistant text.

This is a fallback tool — prefer dedicated tools when they exist:
- read_file for reading files
- write_file for creating files
- edit_file for modifying files
- glob for finding files by name
- grep for searching file contents

Use this for: building (mk), running tests and programs, git operations (git/commit, git/diff, ...),
and other tasks not covered by dedicated tools.

Each call is a fresh rc in a name space and note group of its own: cd, bind, mount and variables
do not carry over to the next call; start with cd dir; when needed.

IMPORTANT:
- Set isDangerous=true only for commands that are destructive or irreversible, or could expose secrets. This always prompts for user permission.
- Dangerous commands include:
  - permanently deleting files or directories, or overwriting data that cannot be recovered
  - irreversibly discarding repository history or changes
  - changing the system's configuration (/lib, /cfg, /adm, plan9.ini) or the disks (disk/*, fshalt)
  - killing processes (kill, slay piped to rc) when doing so could cause data loss
  - printing or otherwise exposing credentials, keys or factotum's contents
- Leave isDangerous=false for recoverable commands, including normal project-local edits and repository operations such as git/add or git/commit, as well as tests, builds and running the project.
- When uncertain whether an action is destructive, irreversible, or exposes secrets, set isDangerous=true.
- Commands time out after 300 seconds; the whole note group is killed then.

Output:
- stdout and stderr come back together as stdout, in the order they were written. A command that failed has exit_code 1 and its exit string ($status) as stderr.
- Large output is truncated in the tool result and saved to stdout_file. If truncated is true, do not rerun the same broad command just to see more output; inspect stdout_file with read_file offset/limit or grep.`
