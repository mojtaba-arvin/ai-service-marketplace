# OpenAI-compatible Professional Copilot model adapter

This package implements an optional OpenAI-compatible Chat Completions transport for the existing `procopilot.Model` interface. It does not choose a vendor, endpoint, model, or account and is disabled until trusted server configuration explicitly constructs it.

## Configuration and safety

- Supply the complete Chat Completions endpoint and model name from trusted server configuration. The endpoint is never accepted from a customer request and must end in `/chat/completions`.
- HTTPS is required for remote endpoints. Plain HTTP is accepted only for loopback development/test endpoints when explicitly enabled.
- Authentication mode is mandatory: choose bearer (which requires a non-empty API key) or none (which rejects any API key). Credentials are sent only in the Authorization header; URL credentials, query strings and fragments are rejected.
- Redirects are not followed, and cookies are disabled, so credentials cannot be forwarded to another destination.
- The request uses strict JSON Schema output named `professional_copilot_suggestion_v1`, matching the current `procopilot.Service` model output contract. There is no JSON-object or text fallback.
- The request explicitly sets `stream=false`, `n=1`, `temperature=0`, `top_p=1` and a bounded `max_tokens` value. Request/response sizes, model-content size and execution time are bounded. The adapter makes one attempt and does not retry potentially billable inference calls.
- The existing `procopilot.Service` redacts the customer description, equipment context and retrieved evidence before invoking the Model. An integration test proves that only redacted values reach the provider. Keep provider calls behind that service boundary.
- The response must contain exactly one assistant choice with `finish_reason=stop` and valid JSON content no larger than 32 KiB. Provider errors and response bodies are not copied into returned errors. Credentials, prompts and raw responses must not be logged.
- Provider JSON is returned to `procopilot.Service` for authoritative schema, citation and business validation. Every accepted suggestion remains advisory and requires professional review.

## Local verification

From `apps/api`, run:

```sh
go test ./internal/procopilotproviders/openaicompat ./internal/procopilot ./internal/adapters
go test -race ./...
```

Tests use deterministic local `httptest` responses and fakes. They require no live credentials, paid inference, or external network access.

## Explicit non-goals

This package does not implement a production Knowledge corpus/retriever, Redactor, API route/OpenAPI registration, persistence, migrations, professional UI, provider credentials, live inference, quote approval, order mutation, or feature acceptance. Approved professional manuals/policies and the redaction policy must be handled separately. Shared API route allocation remains coordinated through issue #232.
