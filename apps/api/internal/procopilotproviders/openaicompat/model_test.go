package openaicompat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/procopilot"
)

func testInput() procopilot.ModelInput {
	return procopilot.ModelInput{
		Market: "OM", Locale: "en-OM", ServiceCode: "ac-repair",
		Description: "redacted customer description",
		EquipmentContext: "split AC unit",
		Evidence: []procopilot.Evidence{{ID: "manual-ac-01", Source: "manufacturer-manual-v1", Text: "Inspect the condensate drain."}},
	}
}

func testModel(t *testing.T, handler http.Handler, mutate func(*Config)) (*Model, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	config := Config{
		Endpoint: server.URL + "/v1/chat/completions", APIKey: "test-secret",
		AuthMode: AuthBearer, Model: "test-model", Timeout: time.Second, AllowInsecureLoopback: true,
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
	return `{"diagnosis_summary":"Possible blocked condensate drain; confirm before repair.","safety_warnings":["Isolate electrical power before opening the unit."],"steps":["Inspect the drain line for visible blockage.","Check the condensate tray for overflow."],"checklist":["Confirm power isolation","Inspect drain line","Photograph existing damage"],"quote_scope_draft":"Inspect and clear the condensate drain; replacement parts require customer approval.","confidence":0.82,"citations":[{"id":"manual-ac-01"}]}`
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

func TestGenerateSendsStrictSchemaAndOnlyRedactedInput(t *testing.T) {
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
		if strings.Contains(string(body), "test-secret") || strings.Contains(string(body), "raw private phone") {
			t.Error("request body leaked a credential or raw customer text")
		}
		var payload chatRequest
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		if payload.Model != "test-model" || payload.Temperature != 0 || payload.TopP != 1 ||
			payload.MaxTokens != defaultMaxOutputTokens || payload.N != 1 || payload.Stream {
			t.Errorf("unexpected request configuration: %+v", payload)
		}
		if payload.ResponseFormat.Type != "json_schema" || payload.ResponseFormat.JSONSchema.Name != "professional_copilot_suggestion_v1" ||
			!payload.ResponseFormat.JSONSchema.Strict {
			t.Errorf("request must use strict JSON Schema mode: %+v", payload.ResponseFormat)
		}
		var schema struct {
			Type                 string                     `json:"type"`
			AdditionalProperties bool                       `json:"additionalProperties"`
			Required             []string                   `json:"required"`
			Properties           map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(payload.ResponseFormat.JSONSchema.Schema, &schema); err != nil {
			t.Errorf("decode response schema: %v", err)
			return
		}
		if schema.Type != "object" || schema.AdditionalProperties || len(schema.Required) != 7 || len(schema.Properties) != 7 {
			t.Errorf("response schema does not match the Pro Copilot contract: %+v", schema)
		}
		if len(payload.Messages) != 2 || payload.Messages[0].Role != "system" || payload.Messages[1].Role != "user" {
			t.Fatalf("unexpected messages: %+v", payload.Messages)
		}
		var prompt userPrompt
		if err := json.Unmarshal([]byte(payload.Messages[1].Content), &prompt); err != nil {
			t.Errorf("decode user prompt: %v", err)
			return
		}
		if prompt.Market != "OM" || prompt.Locale != "en-OM" || prompt.ServiceCode != "ac-repair" ||
			prompt.RedactedDescription != "redacted customer description" || prompt.RedactedEquipmentContext != "split AC unit" {
			t.Errorf("unexpected prompt: %+v", prompt)
		}
		if len(prompt.Evidence) != 1 || prompt.Evidence[0].ID != "manual-ac-01" ||
			prompt.Evidence[0].Source != "manufacturer-manual-v1" || prompt.Evidence[0].RedactedText != "Inspect the condensate drain." {
			t.Errorf("unexpected evidence prompt: %+v", prompt.Evidence)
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

func TestGenerateSupportsExplicitNoAuthMode(t *testing.T) {
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("unexpected Authorization header for AuthNone: %q", got)
		}
		writeChatResponse(w, suggestionJSON(), "stop")
	}), func(config *Config) {
		config.AuthMode = AuthNone
		config.APIKey = ""
	})
	if _, err := model.Generate(context.Background(), testInput()); err != nil {
		t.Fatal(err)
	}
}

func TestNewRequiresExplicitAuthConfiguration(t *testing.T) {
	config := Config{Endpoint: "https://provider.example/v1/chat/completions", Model: "test-model", Timeout: time.Second}
	if _, err := New(config); !errors.Is(err, ErrInvalidConfiguration) {
		t.Fatalf("missing explicit auth mode must fail closed, got %v", err)
	}
	config.AuthMode = AuthBearer
	if _, err := New(config); !errors.Is(err, ErrInvalidConfiguration) {
		t.Fatalf("bearer mode without a key must fail closed, got %v", err)
	}
	config.AuthMode = AuthNone
	config.APIKey = "unexpected"
	if _, err := New(config); !errors.Is(err, ErrInvalidConfiguration) {
		t.Fatalf("no-auth mode with a key must fail closed, got %v", err)
	}
}

func TestGenerateSanitizesProviderErrors(t *testing.T) {
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "provider echoed test-secret and raw private phone", http.StatusUnauthorized)
	}), nil)
	_, err := model.Generate(context.Background(), testInput())
	if !errors.Is(err, ErrProviderRejected) {
		t.Fatalf("expected ErrProviderRejected, got %v", err)
	}
	if strings.Contains(err.Error(), "test-secret") || strings.Contains(err.Error(), "raw private phone") {
		t.Fatalf("provider response leaked into error: %v", err)
	}
}

func TestGenerateDoesNotRetryBillableCalls(t *testing.T) {
	var calls atomic.Int32
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "temporary provider failure", http.StatusBadGateway)
	}), nil)
	_, err := model.Generate(context.Background(), testInput())
	if !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("expected ErrProviderUnavailable, got %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("billable model call retried %d times", got)
	}
}

func TestGenerateRejectsMalformedProviderReplies(t *testing.T) {
	validChoice := func(role, finishReason, content string) map[string]any {
		return map[string]any{"finish_reason": finishReason, "message": map[string]any{"role": role, "content": content}}
	}
	cases := []struct {
		name string
		body any
	}{
		{name: "no choices", body: map[string]any{"choices": []any{}}},
		{name: "multiple choices", body: map[string]any{"choices": []any{validChoice("assistant", "stop", suggestionJSON()), validChoice("assistant", "stop", suggestionJSON())}}},
		{name: "truncated output", body: map[string]any{"choices": []any{validChoice("assistant", "length", suggestionJSON())}}},
		{name: "wrong role", body: map[string]any{"choices": []any{validChoice("user", "stop", suggestionJSON())}}},
		{name: "missing role", body: map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]any{"content": suggestionJSON()}}}}},
		{name: "missing finish reason", body: map[string]any{"choices": []any{validChoice("assistant", "", suggestionJSON())}}},
		{name: "non-json content", body: map[string]any{"choices": []any{validChoice("assistant", "stop", "not-json")}}},
		{name: "empty content", body: map[string]any{"choices": []any{validChoice("assistant", "stop", "  ")}}},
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

func TestGenerateEnforcesRequestAndResponseLimits(t *testing.T) {
	t.Run("request", func(t *testing.T) {
		var calls atomic.Int32
		model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			writeChatResponse(w, suggestionJSON(), "stop")
		}), func(config *Config) { config.MaxRequestBytes = 128 })
		if _, err := model.Generate(context.Background(), testInput()); !errors.Is(err, ErrRequestTooLarge) {
			t.Fatalf("expected ErrRequestTooLarge, got %v", err)
		}
		if calls.Load() != 0 {
			t.Fatal("provider called for oversized request")
		}
	})
	t.Run("response envelope", func(t *testing.T) {
		model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(strings.Repeat("x", 512)))
		}), func(config *Config) { config.MaxResponseBytes = 128 })
		if _, err := model.Generate(context.Background(), testInput()); !errors.Is(err, ErrResponseTooLarge) {
			t.Fatalf("expected ErrResponseTooLarge, got %v", err)
		}
	})
	t.Run("model content", func(t *testing.T) {
		content := `{"diagnosis_summary":"` + strings.Repeat("x", int(maxModelContentBytes)+1) + `"}`
		model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeChatResponse(w, content, "stop")
		}), nil)
		if _, err := model.Generate(context.Background(), testInput()); !errors.Is(err, ErrResponseTooLarge) {
			t.Fatalf("expected ErrResponseTooLarge, got %v", err)
		}
	})
}

func TestGenerateHonorsTimeoutAndCallerCancellation(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		model, _ := testModel(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			// Drain the request before waiting so the HTTP/1.1 server observes
			// cancellation while this handler is active.
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		}), func(config *Config) { config.Timeout = 10 * time.Millisecond })
		_, err := model.Generate(context.Background(), testInput())
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected deadline exceeded, got %v", err)
		}
	})
	t.Run("caller cancellation", func(t *testing.T) {
		started := make(chan struct{})
		model, _ := testModel(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			close(started)
			<-r.Context().Done()
		}), nil)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := model.Generate(ctx, testInput())
			done <- err
		}()
		<-started
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("expected caller cancellation, got %v", err)
		}
	})
}

func TestGenerateDoesNotFollowRedirects(t *testing.T) {
	var secondCalls atomic.Int32
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		secondCalls.Add(1)
		writeChatResponse(w, suggestionJSON(), "stop")
	}))
	defer second.Close()
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, second.URL+"/v1/chat/completions", http.StatusFound)
	}), nil)
	if _, err := model.Generate(context.Background(), testInput()); !errors.Is(err, ErrProviderRejected) {
		t.Fatalf("expected redirect rejection, got %v", err)
	}
	if secondCalls.Load() != 0 {
		t.Fatal("redirect target received the request")
	}
}

func TestNewRejectsUnsafeEndpoints(t *testing.T) {
	base := Config{Model: "test-model", AuthMode: AuthBearer, APIKey: "test-secret", Timeout: time.Second}
	cases := []struct {
		name string
		endpoint string
		want error
	}{
		{name: "remote http", endpoint: "http://example.com/v1/chat/completions", want: ErrInsecureEndpoint},
		{name: "userinfo", endpoint: "https://user:pass@example.com/v1/chat/completions", want: ErrInvalidConfiguration},
		{name: "query string", endpoint: "https://example.com/v1/chat/completions?key=secret", want: ErrInvalidConfiguration},
		{name: "fragment", endpoint: "https://example.com/v1/chat/completions#fragment", want: ErrInvalidConfiguration},
		{name: "wrong path", endpoint: "https://example.com/v1", want: ErrInvalidConfiguration},
		{name: "key whitespace", endpoint: "https://example.com/v1/chat/completions", want: ErrInvalidConfiguration},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			config := base
			config.Endpoint = tc.endpoint
			if tc.name == "key whitespace" {
				config.APIKey = " test-secret "
			}
			if _, err := New(config); !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
		})
	}
}

func TestGenerateRejectsInvalidInput(t *testing.T) {
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeChatResponse(w, suggestionJSON(), "stop")
	}), nil)
	cases := []struct {
		name string
		mutate func(*procopilot.ModelInput)
	}{
		{name: "empty description", mutate: func(input *procopilot.ModelInput) { input.Description = " " }},
		{name: "oversized description", mutate: func(input *procopilot.ModelInput) { input.Description = strings.Repeat("x", 8001) }},
		{name: "empty evidence", mutate: func(input *procopilot.ModelInput) { input.Evidence = nil }},
		{name: "duplicate evidence IDs", mutate: func(input *procopilot.ModelInput) {
			input.Evidence = []procopilot.Evidence{{ID: "same", Source: "manual", Text: "One"}, {ID: "same", Source: "manual", Text: "Two"}}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := testInput()
			tc.mutate(&input)
			if _, err := model.Generate(context.Background(), input); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("expected ErrInvalidInput, got %v", err)
			}
		})
	}
}

type fixedRedactor string

func (r fixedRedactor) Redact(_ context.Context, value string) (string, error) {
	return strings.ReplaceAll(value, "+968 9000 0000", "[REDACTED_PHONE]"), nil
}

type fixedKnowledge []procopilot.Evidence

func (k fixedKnowledge) Search(context.Context, string, string, string, string) ([]procopilot.Evidence, error) {
	return []procopilot.Evidence(k), nil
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
		if strings.Contains(prompt.RedactedDescription, "+968 9000 0000") ||
			strings.Contains(prompt.Evidence[0].RedactedText, "+968 9000 0000") {
			t.Error("raw private phone reached the provider")
		}
		writeChatResponse(w, suggestionJSON(), "stop")
	}), nil)

	service := procopilot.Service{
		Knowledge: fixedKnowledge{{ID: "manual-ac-01", Source: "manufacturer-manual-v1", Text: "Drain inspection; call +968 9000 0000."}},
		Redactor: fixedRedactor(""),
		Model: model,
		Timeout: time.Second,
	}
	if _, err := service.Suggest(context.Background(), procopilot.Request{
		Market: "OM", Locale: "en-OM", ServiceCode: "ac-repair",
		Description: "AC leaking; call +968 9000 0000",
	}); err != nil {
		t.Fatal(err)
	}
}

func TestModelFormattingRedactsCredentials(t *testing.T) {
	var calls atomic.Int32
	model, _ := testModel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		writeChatResponse(w, suggestionJSON(), "stop")
	}), nil)
	for _, format := range []string{"%v", "%+v", "%#v"} {
		formatted := fmt.Sprintf(format, model)
		if strings.Contains(formatted, "test-secret") {
			t.Fatalf("model formatting leaked credentials: %s", formatted)
		}
		if !strings.Contains(formatted, "credentials redacted") {
			t.Fatalf("model formatting did not use the redacted description: %s", formatted)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("formatting unexpectedly called the provider")
	}
}
