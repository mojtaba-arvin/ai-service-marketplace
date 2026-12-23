package openaicompat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/aiintake"
)

func testInput() aiintake.ModelInput {
	return aiintake.ModelInput{
		Market: "OM", Locale: "en-OM", Text: "redacted customer text", TextRedacted: true,
		AllowedCategories: []aiintake.Category{{ID: "cleaning", Label: "Cleaning"}, {ID: "ac-repair", Label: "AC repair"}},
	}
}

func testModel(t *testing.T, handler http.Handler, mutate func(*Config)) (*Model, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	config := Config{
		Endpoint: server.URL + "/v1/chat/completions", APIKey: "test-secret",
		Model: "test-model", Timeout: time.Second, AllowInsecureLoopback: true,
	}
	if mutate != nil {
		mutate(&config)
	}
	model, err := New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return model, server
}

func suggestionJSON() string {
	value, err := json.Marshal(map[string]any{
		"category_id": "ac-repair", "summary": "Air conditioner is not cooling",
		"required_details": []string{"Unit model"}, "confidence": 0.8,
	})
	if err != nil {
		panic(err)
	}
	return string(value)
}

func writeChatResponse(w http.ResponseWriter, content, finishReason string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices": []any{map[string]any{
			"finish_reason": finishReason,
			"message":       map[string]any{"content": content},
		}},
	})
}

func TestGenerateSendsOnlyRedactedInputAndExtractsJSON(t *testing.T) {
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-secret" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q", got)
		}
		var payload chatRequest
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		if payload.Model != "test-model" || payload.Temperature != 0 || payload.ResponseFormat.Type != "json_object" || payload.MaxTokens != defaultMaxOutputTokens || payload.N != 1 {
			t.Errorf("unexpected request configuration: %+v", payload)
		}
		if len(payload.Messages) != 2 || payload.Messages[0].Role != "system" || payload.Messages[1].Role != "user" {
			t.Fatalf("unexpected messages: %+v", payload.Messages)
		}
		var prompt userPrompt
		if err := json.Unmarshal([]byte(payload.Messages[1].Content), &prompt); err != nil {
			t.Errorf("decode user prompt: %v", err)
			return
		}
		if prompt.Market != "OM" || prompt.Locale != "en-OM" || prompt.RequestText != "redacted customer text" {
			t.Errorf("unexpected prompt: %+v", prompt)
		}
		if strings.Contains(prompt.RequestText, "raw customer") {
			t.Error("provider received raw customer text")
		}
		if len(prompt.AllowedCategories) != 2 || prompt.AllowedCategories[0].ID != "cleaning" {
			t.Errorf("missing category allowlist: %+v", prompt.AllowedCategories)
		}
		var promptFields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(payload.Messages[1].Content), &promptFields); err != nil {
			t.Errorf("decode raw prompt fields: %v", err)
			return
		}
		var rawCategories []map[string]json.RawMessage
		if err := json.Unmarshal(promptFields["allowed_categories"], &rawCategories); err != nil || len(rawCategories) != 2 {
			t.Errorf("invalid raw category allowlist: %v", err)
			return
		}
		if _, ok := rawCategories[0]["id"]; !ok {
			t.Error("category identifiers must use the stable lower-case JSON field")
		}
		if _, ok := rawCategories[0]["ID"]; ok {
			t.Error("category allowlist must not expose Go field names")
		}
		writeChatResponse(w, suggestionJSON(), "stop")
	}), nil)

	got, err := model.Generate(context.Background(), testInput())
	if err != nil {
		t.Fatal(err)
	}
	if string(got.JSON) != suggestionJSON() || got.Name != "openai-compatible" || got.Version != "test-model" {
		t.Fatalf("unexpected model output: %+v", got)
	}
}

func TestGenerateRejectsInputWithoutRedactionMarker(t *testing.T) {
	calls := 0
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		writeChatResponse(w, suggestionJSON(), "stop")
	}), nil)
	input := testInput()
	input.TextRedacted = false
	if _, err := model.Generate(context.Background(), input); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
	if calls != 0 {
		t.Fatalf("provider was called for unredacted input: %d", calls)
	}
}

func TestGenerateSanitizesProviderErrors(t *testing.T) {
	const secret = "test-secret"
	const privateText = "redacted customer text"
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "provider echoed "+secret+" and "+privateText, http.StatusUnauthorized)
	}), nil)
	_, err := model.Generate(context.Background(), testInput())
	if !errors.Is(err, ErrProviderRejected) {
		t.Fatalf("expected ErrProviderRejected, got %v", err)
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), privateText) {
		t.Fatalf("provider response leaked into error: %v", err)
	}
}

func TestGenerateDoesNotRetryBillableCalls(t *testing.T) {
	calls := 0
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		http.Error(w, "temporary provider failure", http.StatusBadGateway)
	}), nil)
	_, err := model.Generate(context.Background(), testInput())
	if !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("expected ErrProviderUnavailable, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("billable model call retried %d times", calls)
	}
}

func TestGenerateRejectsMalformedProviderReplies(t *testing.T) {
	cases := []struct {
		name string
		body any
	}{
		{name: "no choices", body: map[string]any{"choices": []any{}}},
		{name: "multiple choices", body: map[string]any{"choices": []any{
			map[string]any{"finish_reason": "stop", "message": map[string]any{"content": suggestionJSON()}},
			map[string]any{"finish_reason": "stop", "message": map[string]any{"content": suggestionJSON()}},
		}}},
		{name: "truncated output", body: map[string]any{"choices": []any{
			map[string]any{"finish_reason": "length", "message": map[string]any{"content": suggestionJSON()}},
		}}},
		{name: "non-json content", body: map[string]any{"choices": []any{
			map[string]any{"finish_reason": "stop", "message": map[string]any{"content": "not-json"}},
		}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(tc.body)
			}), nil)
			if _, err := model.Generate(context.Background(), testInput()); !errors.Is(err, ErrInvalidProviderReply) {
				t.Fatalf("expected ErrInvalidProviderReply, got %v", err)
			}
		})
	}
}

func TestGenerateEnforcesResponseSize(t *testing.T) {
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(strings.Repeat("x", 512)))
	}), func(config *Config) { config.MaxResponseBytes = 128 })
	if _, err := model.Generate(context.Background(), testInput()); !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("expected ErrResponseTooLarge, got %v", err)
	}
}

func TestGenerateEnforcesRequestSize(t *testing.T) {
	calls := 0
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		writeChatResponse(w, suggestionJSON(), "stop")
	}), func(config *Config) { config.MaxRequestBytes = 128 })
	if _, err := model.Generate(context.Background(), testInput()); !errors.Is(err, ErrRequestTooLarge) {
		t.Fatalf("expected ErrRequestTooLarge, got %v", err)
	}
	if calls != 0 {
		t.Fatalf("provider called for oversized request: %d", calls)
	}
}

func TestGenerateHonorsCallerCancellation(t *testing.T) {
	calls := 0
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		writeChatResponse(w, suggestionJSON(), "stop")
	}), nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := model.Generate(ctx, testInput()); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation, got %v", err)
	}
	if calls != 0 {
		t.Fatalf("provider called after caller cancellation: %d", calls)
	}
}

func TestGenerateHonorsTimeout(t *testing.T) {
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}), func(config *Config) { config.Timeout = 10 * time.Millisecond })
	_, err := model.Generate(context.Background(), testInput())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded, got %v", err)
	}
}

func TestGenerateDoesNotFollowRedirects(t *testing.T) {
	secondCalls := 0
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		secondCalls++
		writeChatResponse(w, suggestionJSON(), "stop")
	}))
	defer second.Close()

	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, second.URL+"/v1/chat/completions", http.StatusFound)
	}), nil)
	if _, err := model.Generate(context.Background(), testInput()); !errors.Is(err, ErrProviderRejected) {
		t.Fatalf("expected redirect rejection, got %v", err)
	}
	if secondCalls != 0 {
		t.Fatalf("redirect target received the request: %d", secondCalls)
	}
}

func TestNewRejectsUnsafeEndpoints(t *testing.T) {
	base := Config{Model: "test-model", Timeout: time.Second}
	cases := []struct {
		name     string
		endpoint string
		apiKey   string
	}{
		{name: "remote http", endpoint: "http://example.com/v1/chat/completions"},
		{name: "userinfo", endpoint: "https://user:pass@example.com/v1/chat/completions"},
		{name: "query string", endpoint: "https://example.com/v1/chat/completions?key=secret"},
		{name: "fragment", endpoint: "https://example.com/v1/chat/completions#fragment"},
		{name: "key whitespace", endpoint: "https://example.com/v1/chat/completions", apiKey: " key "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			config := base
			config.Endpoint = tc.endpoint
			config.APIKey = tc.apiKey
			if _, err := New(config); !errors.Is(err, ErrInvalidConfiguration) {
				t.Fatalf("expected ErrInvalidConfiguration, got %v", err)
			}
		})
	}
}

func TestNewRejectsInvalidOutputTokenLimit(t *testing.T) {
	config := Config{
		Endpoint: "https://example.com/v1/chat/completions",
		Model: "test-model", Timeout: time.Second, MaxOutputTokens: maxOutputTokens + 1,
	}
	if _, err := New(config); !errors.Is(err, ErrInvalidConfiguration) {
		t.Fatalf("expected ErrInvalidConfiguration, got %v", err)
	}
}

func TestNewAllowsLoopbackHTTPOnlyWhenExplicit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeChatResponse(w, suggestionJSON(), "stop")
	}))
	defer server.Close()
	config := Config{Endpoint: server.URL + "/v1/chat/completions", Model: "test-model", Timeout: time.Second}
	if _, err := New(config); !errors.Is(err, ErrInvalidConfiguration) {
		t.Fatalf("loopback HTTP must be explicit, got %v", err)
	}
	config.AllowInsecureLoopback = true
	if _, err := New(config); err != nil {
		t.Fatalf("explicit loopback HTTP should be allowed for local development/tests: %v", err)
	}
}

type fixedRedactor string

func (r fixedRedactor) Redact(context.Context, string) (string, error) {
	return string(r), nil
}

type fixedCatalog []aiintake.Category

func (c fixedCatalog) EnabledCategories(context.Context, string, string) ([]aiintake.Category, error) {
	return []aiintake.Category(c), nil
}

func TestServiceRedactsBeforeProviderCall(t *testing.T) {
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload chatRequest
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		var prompt userPrompt
		if err := json.Unmarshal([]byte(payload.Messages[1].Content), &prompt); err != nil {
			t.Errorf("decode prompt: %v", err)
			return
		}
		if prompt.RequestText != "redacted text" || strings.Contains(prompt.RequestText, "raw private phone") {
			t.Errorf("provider did not receive only redacted text: %q", prompt.RequestText)
		}
		writeChatResponse(w, suggestionJSON(), "stop")
	}), nil)

	service := aiintake.Service{
		Catalog: fixedCatalog{{ID: "ac-repair", Label: "AC repair"}},
		Redactor: fixedRedactor("redacted text"),
		Model: model,
		Timeout: time.Second,
	}
	if _, err := service.Suggest(context.Background(), aiintake.Request{
		Market: "OM", Locale: "en-OM", Text: "raw private phone +968 9000 0000",
	}); err != nil {
		t.Fatal(err)
	}
}
