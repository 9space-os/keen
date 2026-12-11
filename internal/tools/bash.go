package tools

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/mochow13/keen-code/internal/filesystem"
)

const (
	bashTimeout             = 300 * time.Second
	maxInlineOutputSize     = 64 * 1024
	outputPreviewHeadSize   = 32 * 1024
	outputPreviewTailSize   = 16 * 1024
	truncatedOutputFileMode = 0600
)

type BashTool struct {
	guard               *filesystem.Guard
	permissionRequester PermissionRequester
}

func NewBashTool(guard *filesystem.Guard, permissionRequester PermissionRequester) *BashTool {
	return &BashTool{
		guard:               guard,
		permissionRequester: permissionRequester,
	}
}

func (t *BashTool) Name() string {
	return BashToolName
}

func (t *BashTool) Description() string {
	return shellToolDescription
}

func (t *BashTool) InputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"command": map[string]any{
				"type":        "string",
				"description": shellCommandDescription,
			},
			"isDangerous": map[string]any{
				"type":        "boolean",
				"description": "Whether the command requires user permission for destructive, irreversible, or secret-exposing actions.",
			},
			"summary": map[string]any{
				"type":        "string",
				"description": "A brief 5-10 word description of what the command does",
			},
		},
		"required":             []string{"command"},
		"additionalProperties": false,
	}
}

func (t *BashTool) ValidateInput(_ context.Context, input any) error {
	params, ok := input.(map[string]any)
	if !ok {
		return fmt.Errorf("invalid input: expected map[string]any, got %T", input)
	}
	command, ok := params["command"].(string)
	if !ok || command == "" {
		if _, exists := params["command"]; !exists {
			return missingRequiredParameter(BashToolName, "command", `{"command":"<shell command>"}`, "Provide the exact command to execute; include isDangerous when it may modify files or system state")
		}
		return fmt.Errorf("invalid input: command must be a non-empty string")
	}
	return nil
}

func (t *BashTool) Execute(ctx context.Context, input any) (any, error) {
	params := input.(map[string]any)
	command := params["command"].(string)

	isDangerous := false
	if isDangerousValue, exists := params["isDangerous"]; exists {
		if isDangerousBool, ok := isDangerousValue.(bool); ok {
			isDangerous = isDangerousBool
		}
	}

	summary := ""
	if summaryValue, exists := params["summary"]; exists {
		if summaryStr, ok := summaryValue.(string); ok {
			summary = summaryStr
		}
	}

	permission := t.guard.CheckPath(".", "read")

	switch permission {
	case filesystem.PermissionDenied:
		return nil, fmt.Errorf("permission denied by policy")
	case filesystem.PermissionPending:
		if t.permissionRequester == nil {
			return nil, fmt.Errorf("permission denied: user approval required but not available")
		}
		resolvedPath, _ := t.guard.ResolvePath(".")
		allowed, err := t.permissionRequester.RequestPermission(ctx, t.Name(), ".", resolvedPath, false)
		if err != nil {
			return nil, fmt.Errorf("permission request failed: %w", err)
		}
		if !allowed {
			return nil, fmt.Errorf("permission denied by user: bash execution rejected")
		}
	}

	if isDangerous || IsDangerousCommand(command) {
		if t.permissionRequester == nil {
			return nil, fmt.Errorf("permission denied: user approval required for dangerous command but not available")
		}
		allowed, err := t.permissionRequester.RequestPermission(ctx, t.Name(), command, "", true)
		if err != nil {
			return nil, fmt.Errorf("permission request failed: %w", err)
		}
		if !allowed {
			return nil, fmt.Errorf("permission denied by user: dangerous command execution rejected")
		}
	}

	return t.executeCommand(ctx, command, summary)
}

func (t *BashTool) executeCommand(ctx context.Context, command, summary string) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, bashTimeout)
	defer cancel()

	stdout, stderr, exitCode, err := runShellCommand(ctx, command)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("command timed out after %v", bashTimeout)
		}
		return nil, fmt.Errorf("command execution failed: %w", err)
	}

	stdoutResult, err := summarizeCommandOutput("stdout", stdout)
	if err != nil {
		return nil, err
	}
	stderrResult, err := summarizeCommandOutput("stderr", stderr)
	if err != nil {
		return nil, err
	}

	result := map[string]any{
		"exit_code": exitCode,
		"stdout":    stdoutResult.content,
		"truncated": stdoutResult.truncated || stderrResult.truncated,
	}
	if stderrResult.content != "" {
		result["stderr"] = stderrResult.content
	}
	if stdoutResult.file != "" {
		result["stdout_file"] = stdoutResult.file
	}
	if stderrResult.file != "" {
		result["stderr_file"] = stderrResult.file
	}

	return result, nil
}

type commandOutputSummary struct {
	content   string
	file      string
	truncated bool
}

func summarizeCommandOutput(stream string, data []byte) (commandOutputSummary, error) {
	if len(data) <= maxInlineOutputSize {
		return commandOutputSummary{content: string(data)}, nil
	}

	file, err := writeCommandOutputFile(stream, data)
	if err != nil {
		return commandOutputSummary{}, err
	}

	headSize := min(outputPreviewHeadSize, len(data))
	tailSize := min(outputPreviewTailSize, len(data)-headSize)
	tailStart := len(data) - tailSize
	omitted := len(data) - headSize - tailSize

	content := fmt.Sprintf(
		"%s\n\n... (%d bytes omitted; full %s saved to %s) ...\n\n%s",
		string(data[:headSize]),
		omitted,
		stream,
		file,
		string(data[tailStart:]),
	)

	return commandOutputSummary{
		content:   content,
		file:      file,
		truncated: true,
	}, nil
}

func writeCommandOutputFile(stream string, data []byte) (string, error) {
	dir, err := filesystem.KeenBashOutputDir()
	if err != nil {
		return "", fmt.Errorf("failed to resolve bash output directory: %w", err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", fmt.Errorf("failed to create bash output directory %q: %w", dir, err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return "", fmt.Errorf("failed to secure bash output directory %q: %w", dir, err)
	}

	file, err := os.CreateTemp(dir, "keen-bash-*"+"."+stream)
	if err != nil {
		return "", fmt.Errorf("failed to create %s output file: %w", stream, err)
	}
	path := file.Name()
	defer file.Close()

	if err := file.Chmod(truncatedOutputFileMode); err != nil {
		return "", fmt.Errorf("failed to secure %s output file %q: %w", stream, path, err)
	}
	if _, err := file.Write(data); err != nil {
		return "", fmt.Errorf("failed to write %s output file %q: %w", stream, path, err)
	}
	return path, nil
}
