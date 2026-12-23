package openaicompat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/aiintake"
)

func testInput() aiintake.ModelInput {
	return aiintake.ModelInput{
		Market: "OM", Locale: "en-OM", Text: "redacted customer text",
		AllowedCategories: []aiintake.Category{{ID: "cleaning", Label: "Cleaning"}, {ID: "ac-repair", Label: "AC repair"}},
	}
}

func TestModelFormattingRedactsCredentials(t *testing.T) {
	model, _ := testModel(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("formatting must not call the provider")
	}), nil)

	for _, formatted := range []string{
		fmt.Sprintf("%v", model),
		fmt.Sprintf("%+v", model),
		fmt.Sprintf("%#v", model),
	} {
		if strings.Contains(formatted, "test-secret") {
			t.Fatalf("model formatting exposed the API key: %s", formatted)
		}
		if !strings.Contains(formatted, "credentials redacted") {
			t.Fatalf("model formatting did not use the redacted description: %s", formatted)
		}
	}
}

func testModel(t *testing.T, handler http.Handler, mutate func(*Config)) (*Model, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	config := Config{
		Endpoint: server.URL + "/v1/chat/completions", AuthMode: AuthModeBearer,
		APIKey: "test-secret", Model: "test-model", Timeout: time.Second,
		AllowInsecureLoopback: true,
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
			"message":       map[string]any{"role": "assistant", "content": content},
		}},
	})
}

func TestRequestSchemaMatchesOwnedSuggestionSchema(t *testing.T) {
	source, err := os.ReadFile("../../aiintake/suggestion.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var owned map[string]any
	if err := json.Unmarshal(source, &owned); err != nil {
		t.Fatal(err)
	}
	var adapter map[string]any
	if err := json.Unmarshal([]byte(suggestionSchema), &adapter); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"type", "additionalProperties", "required", "properties"} {
		if !reflect.DeepEqual(owned[key], adapter[key]) {
			t.Errorf("adapter schema field %q drifted from the #89-owned schema", key)
		}
	}
}

func TestGenerateSendsStrictSchemaRequest(t *testing.T) {
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-secret" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q", got)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
			return
		}
		if strings.Contains(string(body), "test-secret") {
			t.Error("API key must appear only in the Authorization header, never in the JSON body")
		}
		var payload chatRequest
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		var rawPayload map[string]json.RawMessage
		if err := json.Unmarshal(body, &rawPayload); err != nil {
			t.Errorf("decode raw request: %v", err)
			return
		}
		if _, ok := rawPayload["stream"]; !ok {
			t.Error("stream=false must be explicit in the provider request")
		}
		var stream bool
		if err := json.Unmarshal(rawPayload["stream"], &stream); err != nil || stream {
			t.Errorf("stream must be explicitly false: %v", err)
		}
		if payload.Model != "test-model" || payload.Temperature != 0 || payload.TopP != 1 ||
			payload.MaxTokens != defaultMaxOutputTokens || payload.N != 1 || payload.Stream {
			t.Errorf("unexpected inference bounds: %+v", payload)
		}
		if payload.ResponseFormat.Type != "json_schema" ||
			payload.ResponseFormat.JSONSchema.Name != "ai_intake_suggestion_v1" ||
			!payload.ResponseFormat.JSONSchema.Strict ||
			string(payload.ResponseFormat.JSONSchema.Schema) != suggestionSchema {
			t.Errorf("strict suggestion schema was not sent: %+v", payload.ResponseFormat)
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

func TestGenerateUsesExplicitNoAuthMode(t *testing.T) {
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("no-auth mode unexpectedly sent Authorization: %q", got)
		}
		writeChatResponse(w, suggestionJSON(), "stop")
	}), func(config *Config) {
		config.AuthMode = AuthModeNone
		config.APIKey = ""
	})
	if _, err := model.Generate(context.Background(), testInput()); err != nil {
		t.Fatal(err)
	}
}

func TestNewRequiresExplicitAuthMode(t *testing.T) {
	cases := []struct {
		name    string
		mode    AuthMode
		apiKey  string
	}{
		{name: "missing mode", mode: "", apiKey: ""},
		{name: "bearer without key", mode: AuthModeBearer, apiKey: ""},
		{name: "none with key", mode: AuthModeNone, apiKey: "test-secret"},
		{name: "unknown mode", mode: AuthMode("api-key"), apiKey: "test-secret"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := New(Config{
				Endpoint: "https://provider.example/v1/chat/completions",
				AuthMode: tc.mode, APIKey: tc.apiKey, Model: "test-model", Timeout: time.Second,
			})
			if !errors.Is(err, ErrInvalidConfiguration) {
				t.Fatalf("expected ErrInvalidConfiguration, got %v", err)
			}
		})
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
	var calls int32
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&calls, 1)
		http.Error(w, "temporary provider failure", http.StatusBadGateway)
	}), nil)
	_, err := model.Generate(context.Background(), testInput())
	if !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("expected ErrProviderUnavailable, got %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("billable model call retried %d times", got)
	}
}

func TestGenerateRejectsMalformedProviderReplies(t *testing.T) {
	cases := []struct {
		name string
		body any
	}{
		{name: "no choices", body: map[string]any{"choices": []any{}}},
		{name: "multiple choices", body: map[string]any{"choices": []any{
			map[string]any{"finish_reason": "stop", "message": map[string]any{"role": "assistant", "content": suggestionJSON()}},
			map[string]any{"finish_reason": "stop", "message": map[string]any{"role": "assistant", "content": suggestionJSON()}},
		}}},
		{name: "missing role", body: map[string]any{"choices": []any{
			map[string]any{"finish_reason": "stop", "message": map[string]any{"content": suggestionJSON()}},
		}}},
		{name: "wrong role", body: map[string]any{"choices": []any{
			map[string]any{"finish_reason": "stop", "message": map[string]any{"role": "user", "content": suggestionJSON()}},
		}}},
		{name: "missing finish reason", body: map[string]any{"choices": []any{
			map[string]any{"message": map[string]any{"role": "assistant", "content": suggestionJSON()}},
		}}},
		{name: "non-stop finish reason", body: map[string]any{"choices": []any{
			map[string]any{"finish_reason": "length", "message": map[string]any{"role": "assistant", "content": suggestionJSON()}},
		}}},
		{name: "non-json content", body: map[string]any{"choices": []any{
			map[string]any{"finish_reason": "stop", "message": map[string]any{"role": "assistant", "content": "not-json"}},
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

func TestGenerateEnforcesModelContentLimit(t *testing.T) {
	content := "{\"category_id\":\"ac-repair\",\"summary\":\"" +
		strings.Repeat("x", int(maxModelContentBytes)+1) +
		"\",\"required_details\":[],\"confidence\":0.8}"
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeChatResponse(w, content, "stop")
	}), nil)
	if _, err := model.Generate(context.Background(), testInput()); !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("expected ErrResponseTooLarge for oversized content, got %v", err)
	}
}

func TestGenerateEnforcesRequestSize(t *testing.T) {
	var calls int32
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&calls, 1)
		writeChatResponse(w, suggestionJSON(), "stop")
	}), func(config *Config) { config.MaxRequestBytes = 128 })
	if _, err := model.Generate(context.Background(), testInput()); !errors.Is(err, ErrRequestTooLarge) {
		t.Fatalf("expected ErrRequestTooLarge, got %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("provider called for oversized request: %d", got)
	}
}

func TestGenerateHonorsCallerCancellationInFlight(t *testing.T) {
	entered := make(chan struct{}, 1)
	var calls int32
	model, _ := testModel(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// Consume the request body before waiting. On HTTP/1.1 this lets the
		// server observe the client-side cancellation while the handler is active.
		_, _ = io.Copy(io.Discard, r.Body)
		atomic.AddInt32(&calls, 1)
		select {
		case entered <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}), nil)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := model.Generate(ctx, testInput())
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		cancel()
		t.Fatal("provider did not receive request")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context cancellation, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("in-flight provider request did not stop after cancellation")
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("request was retried after cancellation: %d calls", got)
	}
}

func TestGenerateHonorsTimeout(t *testing.T) {
	model, _ := testModel(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}), func(config *Config) { config.Timeout = 10 * time.Millisecond })
	_, err := model.Generate(context.Background(), testInput())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded, got %v", err)
	}
}

func TestGenerateDoesNotFollowRedirects(t *testing.T) {
	var secondCalls int32
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&secondCalls, 1)
		writeChatResponse(w, suggestionJSON(), "stop")
	}))
	defer second.Close()

	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, second.URL+"/v1/chat/completions", http.StatusFound)
	}), nil)
	if _, err := model.Generate(context.Background(), testInput()); !errors.Is(err, ErrProviderRejected) {
		t.Fatalf("expected redirect rejection, got %v", err)
	}
	if got := atomic.LoadInt32(&secondCalls); got != 0 {
		t.Fatalf("redirect target received the request: %d", got)
	}
}

func TestNewRejectsUnsafeEndpoints(t *testing.T) {
	base := Config{AuthMode: AuthModeNone, Model: "test-model", Timeout: time.Second}
	cases := []struct {
		name     string
		endpoint string
	}{
		{name: "remote http", endpoint: "http://example.com/v1/chat/completions"},
		{name: "userinfo", endpoint: "https://user:pass@example.com/v1/chat/completions"},
		{name: "query string", endpoint: "https://example.com/v1/chat/completions?key=secret"},
		{name: "fragment", endpoint: "https://example.com/v1/chat/completions#fragment"},
		{name: "wrong path", endpoint: "https://example.com/v1/completions"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			config := base
			config.Endpoint = tc.endpoint
			if _, err := New(config); !errors.Is(err, ErrInvalidConfiguration) {
				t.Fatalf("expected ErrInvalidConfiguration, got %v", err)
			}
		})
	}
}

func TestNewRejectsInvalidOutputTokenLimit(t *testing.T) {
	config := Config{
		Endpoint: "https://example.com/v1/chat/completions",
		AuthMode: AuthModeNone, Model: "test-model", Timeout: time.Second,
		MaxOutputTokens: maxOutputTokens + 1,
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
	config := Config{
		Endpoint: server.URL + "/v1/chat/completions", AuthMode: AuthModeNone,
		Model: "test-model", Timeout: time.Second,
	}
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

func TestModelFormattingRedactsCredentials(t *testing.T) {
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeChatResponse(w, suggestionJSON(), "stop")
	}), nil)
	for _, format := range []string{"%+v", "%#v"} {
		formatted := fmt.Sprintf(format, model)
		if strings.Contains(formatted, "test-secret") {
			t.Fatalf("model formatting leaked credentials: %s", formatted)
		}
	}
}
