package providerconfig

type Provider string

type ClientConfig struct {
	Provider            Provider
	APIKey              string
	APIKeyHelper        string
	Model               string
	ThinkingEffort      string
	BaseURL             string
	MaxRetries          int
	ContextWindowTokens int
	// DetectContextWindow queries the server (llama.cpp /props) for its
	// context window before each turn, overriding ContextWindowTokens.
	DetectContextWindow bool
	Headers             map[string]string
}
