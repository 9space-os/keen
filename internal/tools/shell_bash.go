//go:build !plan9

package tools

import (
	"context"
	"os/exec"
)

// The shell tool on Unix: bash.

const BashToolName = "bash"

const shellCommandDescription = "The bash command to execute. Quote paths with spaces. Prefer simple single commands over long chains."

// runShellCommand runs command in bash; err is set only when it could not
// run or was stopped (ctx), not for an exit status.
func runShellCommand(ctx context.Context, command string) (stdout, stderr []byte, exitCode int, err error) {
	cmd := exec.CommandContext(ctx, "bash", "-c", command)
	stdout, err = cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, 0, ctx.Err()
		}
		if exitErr, ok := err.(*exec.ExitError); ok {
			return stdout, exitErr.Stderr, exitErr.ExitCode(), nil
		}
		return nil, nil, 0, err
	}
	return stdout, nil, 0, nil
}

const shellToolDescription = `Execute bash commands in the terminal. Use this through the tool API whenever you say you will run, execute, test, build, install, or invoke a shell command. Do not merely describe command execution in assistant text.

This is a fallback tool — prefer
dedicated tools when they exist:
- read_file for reading files
- write_file for creating files
- edit_file for modifying files
- glob for finding files by name
- grep for searching file contents

Do not use bash for reading files, file search, or content search when read_file,
glob, or grep can do it. For read-only investigation, prefer dedicated tools
because their output is structured for later reasoning.

Use this for: running tests, installing dependencies, git operations, build commands,
and other shell-native tasks not covered by dedicated tools.

IMPORTANT:
- Set isDangerous=true only for commands that are destructive or irreversible, or could expose secrets. This always prompts for user permission.
- Dangerous commands include:
  - permanently deleting files or directories, or overwriting data that cannot be recovered
  - irreversibly discarding repository history or changes (for example, git reset --hard or force push)
  - modifying system files or configuration in a way that cannot be readily reversed
  - killing processes when doing so could cause data loss
  - printing or otherwise exposing environment variables, credentials, tokens, private keys, or other secret material
- Leave isDangerous=false for recoverable commands, including normal project-local edits and repository operations such as git add or git commit, as well as linting, tests, builds, running the project, and installing dependencies.
- When uncertain whether an action is destructive, irreversible, or exposes secrets, set isDangerous=true.
- Commands time out after 300 seconds.
- Quote paths that may contain spaces.
- Prefer single commands over long chains. For independent commands, use parallel
  tool calls instead of chaining with &&.

Large output handling:
- Large stdout is truncated in the tool result and saved to stdout_file.
- Stderr is returned only when the command exits non-zero; large captured stderr may be saved to stderr_file.
- If truncated is true, do not rerun the same broad command just to see more output.
- Inspect any saved stdout_file/stderr_file with read_file offset/limit or grep for targeted follow-up.
- Prefer narrowing the original command or searching the captured file before reading many chunks.`
