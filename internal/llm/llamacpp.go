package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const llamaCppPropsTimeout = 2 * time.Second

// errNoContextWindow means the server answered but does not report a context
// size, i.e. it is not a llama.cpp server. Probing it again is pointless.
var errNoContextWindow = errors.New("server does not report a context window")

var detectedContextWindows sync.Map // base URL -> int

// DetectedContextWindow returns the context window last reported by the
// llama.cpp server at baseURL.
func DetectedContextWindow(baseURL string) (int, bool) {
	value, ok := detectedContextWindows.Load(baseURL)
	if !ok {
		return 0, false
	}
	return value.(int), true
}

type llamaCppProbe struct {
	baseURL    string
	apiKey     string
	headers    map[string]string
	httpClient *http.Client

	mu       sync.Mutex
	disabled bool
}

func newLlamaCppProbe(baseURL, apiKey string, headers map[string]string) *llamaCppProbe {
	return &llamaCppProbe{
		baseURL:    baseURL,
		apiKey:     apiKey,
		headers:    headers,
		httpClient: &http.Client{Timeout: llamaCppPropsTimeout},
	}
}

// contextWindow queries the server's per-slot context size. It returns false
// when the size is unknown; network errors are retried on the next call.
func (p *llamaCppProbe) contextWindow(ctx context.Context) (int, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.disabled {
		return 0, false
	}
	window, err := p.fetch(ctx)
	if err != nil {
		if errors.Is(err, errNoContextWindow) {
			p.disabled = true
		}
		return 0, false
	}
	detectedContextWindows.Store(p.baseURL, window)
	return window, true
}

func (p *llamaCppProbe) fetch(ctx context.Context) (int, error) {
	propsURL, err := llamaCppPropsURL(p.baseURL)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, llamaCppPropsTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, propsURL, nil)
	if err != nil {
		return 0, err
	}
	if p.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.apiKey)
	}
	for key, value := range p.headers {
		req.Header.Set(key, value)
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode >= 500 {
			return 0, fmt.Errorf("props request failed: %s", resp.Status)
		}
		return 0, errNoContextWindow
	}

	var props struct {
		NCtx                      int `json:"n_ctx"`
		DefaultGenerationSettings struct {
			NCtx int `json:"n_ctx"`
		} `json:"default_generation_settings"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&props); err != nil {
		return 0, errNoContextWindow
	}
	if props.DefaultGenerationSettings.NCtx > 0 {
		return props.DefaultGenerationSettings.NCtx, nil
	}
	if props.NCtx > 0 {
		return props.NCtx, nil
	}
	return 0, errNoContextWindow
}

// llamaCppPropsURL maps an OpenAI-compatible base URL such as
// http://host:8080/v1 to the llama-server endpoint http://host:8080/props.
func llamaCppPropsURL(baseURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return "", err
	}
	if u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("invalid base URL %q", baseURL)
	}
	path := strings.TrimSuffix(u.Path, "/")
	path = strings.TrimSuffix(path, "/v1")
	u.Path = path + "/props"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}
