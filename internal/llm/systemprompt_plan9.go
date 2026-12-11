package llm

import "9front-mcp/plan9guide"

// platformPrompt: this is Plan 9, with 9front-mcp's guide (tools/mcp), which
// its instructions carry as well.
const platformPrompt = `

# Plan 9

This system is 9front (Plan 9), not Unix. The user reads your replies in acme or a text window, not an ANSI terminal.
` + plan9guide.Text + `
- The shell tool is rc: each call is a fresh rc in its own name space; cd at the start of the command line when needed.`
