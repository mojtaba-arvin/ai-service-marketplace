# OpenAI-compatible AI intake model adapter

This package implements the optional OpenAI-compatible Chat Completions transport for the existing AI intake Model interface. It does not choose a vendor, endpoint, model, or account and is disabled until a trusted application configuration explicitly constructs it.

## Configuration and safety

- Supply the complete Chat Completions endpoint and model name from trusted server configuration. The endpoint is never accepted from a customer request and its path must end in /chat/completions.
- HTTPS is required for remote endpoints. Plain HTTP is accepted only for loopback development/test endpoints when explicitly enabled.
- Authentication mode is mandatory: choose bearer (which requires a non-empty API key) or none (which rejects any API key). Credentials are sent only in the Authorization header; URL credentials, query strings and fragments are rejected.
- Redirects are not followed, so a bearer token cannot be forwarded to another host.
- The request uses strict JSON Schema output named ai_intake_suggestion_v1, matching the fields and bounds in the existing suggestion.schema.json. There is no JSON-object or text fallback.
- The request explicitly sets stream=false, n=1, temperature=0, top_p=1 and a bounded max_tokens value. Request/response sizes, model-content size and execution time are bounded. The adapter makes one attempt by default; it does not retry potentially billable inference calls.
- The existing aiintake.Service performs mandatory redaction before invoking the Model. An integration test proves that only the redacted value reaches the provider. Keep provider calls behind that service boundary; do not pass customer-controlled raw text directly to this package.
- The response must contain exactly one assistant choice with finish_reason=stop and valid JSON content no larger than 16 KiB. Provider errors and response bodies are not copied into returned errors. Credentials, prompts and raw responses must not be logged.
- Provider JSON is returned to aiintake.Service for its existing strict schema and business validation. Model output remains advisory and cannot set prices, approve safety/identity decisions, submit orders or mutate marketplace state.

## Local verification

From apps/api, run go test ./internal/aiintakeproviders/openaicompat ./internal/aiintake ./internal/adapters and go test -race ./.... Tests use httptest and deterministic local responses; they require no live credentials, paid inference, or external network access.

This package does not provide API route/OpenAPI registration, web UI, image ingestion/redaction, catalog/policy citations, bounded follow-up interaction, or a deterministic estimate draft. Those remain separate AI-001 implementation gaps and shared route registration must be coordinated through issue #232.
