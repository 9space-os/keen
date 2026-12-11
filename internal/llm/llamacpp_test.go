package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/mochow13/keen-code/internal/config"
)

func TestLlamaCppPropsURL(t *testing.T) {
	tests := map[string]string{
		"http://localhost:8080/v1":        "http://localhost:8080/props",
		"http://localhost:8080/v1/":       "http://localhost:8080/props",
		"http://localhost:8080":           "http://localhost:8080/props",
		"https://host.test/llama/v1?x=1":  "https://host.test/llama/props",
		"http://127.0.0.1:8080/custom/v1": "http://127.0.0.1:8080/custom/props",
	}
	for in, want := range tests {
		got, err := llamaCppPropsURL(in)
		if err != nil {
			t.Fatalf("llamaCppPropsURL(%q) error: %v", in, err)
		}
		if got != want {
			t.Errorf("llamaCppPropsURL(%q) = %q, want %q", in, got, want)
		}
	}
	if _, err := llamaCppPropsURL("not a url"); err == nil {
		t.Fatal("expected error for invalid URL")
	}
}

func TestLlamaCppProbeReadsSlotContext(t *testing.T) {
	var auth atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/props" {
			http.NotFound(w, r)
			return
		}
		auth.Store(r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"default_generation_settings":{"n_ctx":131072},"total_slots":1}`))
	}))
	defer server.Close()

	probe := newLlamaCppProbe(server.URL+"/v1", "secret", nil)
	window, ok := probe.contextWindow(context.Background())
	if !ok || window != 131072 {
		t.Fatalf("contextWindow() = %d, %v; want 131072, true", window, ok)
	}
	if auth.Load() != "Bearer secret" {
		t.Fatalf("expected bearer auth, got %v", auth.Load())
	}
	if cached, ok := DetectedContextWindow(server.URL + "/v1"); !ok || cached != 131072 {
		t.Fatalf("DetectedContextWindow() = %d, %v; want 131072, true", cached, ok)
	}
}

func TestLlamaCppProbeRetriesWhileLoadingAndStopsForOtherServers(t *testing.T) {
	var calls atomic.Int32
	loading := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if loading {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	probe := newLlamaCppProbe(server.URL+"/v1", "", nil)
	if _, ok := probe.contextWindow(context.Background()); ok {
		t.Fatal("expected no window while loading")
	}
	loading = false
	if _, ok := probe.contextWindow(context.Background()); ok {
		t.Fatal("expected no window from non-llama.cpp server")
	}
	if _, ok := probe.contextWindow(context.Background()); ok {
		t.Fatal("expected probe to stay disabled")
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected 2 requests (retry after 503, none after 404), got %d", got)
	}
}

func TestNewClient_OpenAICompatibleDetectsContextWindowOnlyWithoutConfig(t *testing.T) {
	cfg := &config.ResolvedConfig{
		Provider: config.ProviderOpenAICompatible,
		Model:    "local",
		APIKey:   "unused",
		BaseURL:  "http://localhost:8080/v1",
	}
	client, err := NewClient(cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if client.(*OpenAICompatibleClient).contextWindowProbe == nil {
		t.Fatal("expected context window probe without configured window")
	}

	cfg.ContextWindow = 32768
	client, err = NewClient(cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if client.(*OpenAICompatibleClient).contextWindowProbe != nil {
		t.Fatal("expected configured window to disable probing")
	}
}
