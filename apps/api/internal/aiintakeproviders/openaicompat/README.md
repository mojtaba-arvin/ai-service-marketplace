# OpenAI-compatible AI intake model adapter

This package implements the optional OpenAI-compatible Chat Completions transport for the existing AI intake Model interface. It does not choose a vendor, endpoint, model, or account and is disabled until a trusted application configuration explicitly constructs it.

## Configuration and safety

- Supply the complete Chat Completions endpoint and model name from trusted server configuration. The endpoint is never accepted from a customer request.
- HTTPS is required for remote endpoints. Plain HTTP is accepted only for loopback development/test endpoints when explicitly enabled.
- The API key is optional for local compatible servers and, when present, is sent only as a bearer Authorization header. Never put credentials in the endpoint URL.
- Redirects are not followed, so a bearer token cannot be forwarded to another host.
- Request and response sizes, output tokens and execution time are bounded. The adapter requests one choice and makes one attempt by default; it does not retry potentially billable inference calls.
- The adapter rejects ModelInput values unless TextRedacted is true. The AI intake service sets that marker only after successful redaction. Only market, locale, enabled categories and redacted text are sent.
- Provider errors and response bodies are not copied into returned errors. Credentials, prompts and raw responses must not be logged.
- Provider JSON is returned to aiintake.Service for strict schema validation. Model output remains advisory and cannot set prices, approve safety/identity decisions, submit orders or mutate marketplace state.

## Local verification

Run go test ./internal/aiintakeproviders/openaicompat ./internal/aiintake ./internal/adapters from apps/api. Tests use httptest and deterministic local responses; they require no live credentials, paid inference, or external network access.

This package does not provide API route/OpenAPI registration, web UI, image ingestion/redaction, catalog/policy citations, bounded follow-up interaction, or a deterministic estimate draft. Those remain separate AI-001 implementation gaps and shared route registration must be coordinated through issue #232.
