package app

import (
	"context"
	"fmt"
	"log/slog"

	keenauth "github.com/mochow13/keen-code/internal/auth"
	"github.com/mochow13/keen-code/internal/config"
	keenmcp "github.com/mochow13/keen-code/internal/mcp"
	"github.com/mochow13/keen-code/internal/providers"
)

// LoadRuntime loads the provider registry and the model configuration
// (configPath, or ~/.keen/configs.json when empty) and resolves the active
// provider and model. needsSetup is true when the provider still needs an
// OAuth login; an unconfigured provider gives an empty ResolvedConfig.
func LoadRuntime(configPath string) (*providers.Registry, *config.Loader, *config.GlobalConfig, *config.ResolvedConfig, bool, error) {
	registry, err := providers.Load()
	if err != nil {
		return nil, nil, nil, nil, false, fmt.Errorf("failed to load provider registry: %w", err)
	}
	loader := config.NewLoaderWithPath(configPath)
	globalCfg, err := loader.Load()
	if err != nil {
		return nil, nil, nil, nil, false, fmt.Errorf("failed to load config: %w", err)
	}

	if globalCfg.Router != nil && globalCfg.Router.Enabled && globalCfg.Router.Configured() {
		model := globalCfg.Router.Standard
		resolved, err := config.ResolveProvider(globalCfg, model.Provider, model.Model, model.ThinkingEffort)
		if err != nil {
			return nil, nil, nil, nil, false, err
		}
		return registry, loader, globalCfg, resolved, false, nil
	}
	if globalCfg.ActiveProvider == "" {
		return registry, loader, globalCfg, &config.ResolvedConfig{}, true, nil
	}

	_, ok := registry.GetProvider(globalCfg.ActiveProvider)
	if !ok {
		return nil, nil, nil, nil, false, fmt.Errorf("configured provider %q not found in registry", globalCfg.ActiveProvider)
	}
	providerCfg, ok := globalCfg.GetProviderConfig(globalCfg.ActiveProvider)
	if !ok {
		return nil, nil, nil, nil, false, fmt.Errorf("failed to get provider config for %q", globalCfg.ActiveProvider)
	}
	apiKey, err := config.ResolveProviderAPIKey(globalCfg.ActiveProvider, providerCfg)
	if err != nil {
		return nil, nil, nil, nil, false, err
	}
	activeModel := globalCfg.ActiveModel
	if activeModel == "" && len(providerCfg.Models) > 0 {
		activeModel = providerCfg.Models[0]
	}
	resolvedCfg := &config.ResolvedConfig{
		Provider:       globalCfg.ActiveProvider,
		Model:          activeModel,
		APIKey:         apiKey,
		APIKeyHelper:   providerCfg.APIKeyHelper,
		ThinkingEffort: globalCfg.ThinkingEffort,
		BaseURL:        providerCfg.BaseURL,
		AuthMode:       config.AuthModeForProvider(globalCfg.ActiveProvider),
		Headers:        providerCfg.Headers,
		ContextWindow:  providerCfg.ContextWindowFor(activeModel),
	}
	needsSetup := resolvedCfg.AuthMode == config.AuthModeOAuth && !keenauth.NewOAuthManager(nil).HasCredential(globalCfg.ActiveProvider)
	return registry, loader, globalCfg, resolvedCfg, needsSetup, nil
}

// StartMCP makes the MCP servers' runtime by newManager and starts it; the
// function it returns closes it. Moved here from the REPL's command so that
// keenfs starts MCP the same way.
func StartMCP(ctx context.Context, newManager func(...keenmcp.Option) (keenmcp.Runtime, error), opts ...keenmcp.Option) (keenmcp.Runtime, func(), error) {
	manager, err := newManager(opts...)
	if err != nil {
		return nil, func() {}, err
	}
	if err := manager.Start(ctx); err != nil {
		if closeErr := manager.Close(); closeErr != nil {
			slog.Warn("MCP shutdown failed after startup error", "error", closeErr)
		}
		return nil, func() {}, err
	}
	slog.Debug("MCP manager started")
	return manager, func() {
		if err := manager.Close(); err != nil {
			slog.Warn("MCP shutdown failed", "error", err)
		}
	}, nil
}
