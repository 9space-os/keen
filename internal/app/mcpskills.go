package app

import (
	"context"
	"log/slog"

	"github.com/mochow13/keen-code/internal/agentcore"
	keenmcp "github.com/mochow13/keen-code/internal/mcp"
	"github.com/mochow13/keen-code/internal/mcpskills"
)

// SyncMCPSkills makes the skill of each connected MCP server (its tools, as
// mcpskills writes them), disables those of failed servers, removes those of
// servers no longer configured, and reloads core's skills when that changed
// any. Moved here from the REPL so that keenfs does the same.
func SyncMCPSkills(core agentcore.AgentCore, rt keenmcp.Runtime, statuses []keenmcp.ServerStatus) {
	configured := map[string]bool{}
	reloadSkills := false
	for _, status := range statuses {
		configured[status.Name] = true
		if status.State == keenmcp.StateConnected {
			if RefreshMCPSkill(rt, status.Name, status.Description) {
				reloadSkills = true
			}
			continue
		}
		if IsMCPFailureState(status.State) {
			_ = core.SetSkillStatus(mcpskills.SkillName(status.Name), agentcore.SkillStatusDisabled)
			reloadSkills = true
		}
	}
	if removeUnconfiguredMCPSkillStatuses(core, configured) {
		reloadSkills = true
	}
	if reloadSkills {
		core.ReloadSkills()
	}
}

// IsMCPFailureState: the server is disconnected or its authentication failed or is missing.
func IsMCPFailureState(state keenmcp.ServerState) bool {
	return state == keenmcp.StateDisconnected || state == keenmcp.StateAuthRequired || state == keenmcp.StateAuthFailed
}

func removeUnconfiguredMCPSkillStatuses(core agentcore.AgentCore, configured map[string]bool) bool {
	changed := false
	for name := range core.GetSkillsConfig().IsEnabled {
		if !mcpskills.IsSkillName(name) {
			continue
		}
		server := mcpskills.ServerName(name)
		if configured[server] {
			continue
		}
		_ = core.RemoveSkillStatus(name)
		_ = mcpskills.Remove(server)
		changed = true
	}
	return changed
}

// RefreshMCPSkill writes the skill of the MCP server from its tools.
func RefreshMCPSkill(rt keenmcp.Runtime, server, description string) bool {
	if rt == nil {
		return false
	}
	tools, err := rt.ListTools(context.Background(), server)
	if err != nil {
		slog.Default().Debug("mcpskills list tools failed", "server", server, "error", err)
		return false
	}
	if err := mcpskills.Generate(server, description, tools); err != nil {
		slog.Default().Debug("mcpskills generate failed", "server", server, "error", err)
		return false
	}
	return true
}
