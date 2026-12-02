# Align CI provider policy

Align is a required, trusted-base policy gate for pull requests. The workflow checks out the policy runner from the base revision and treats the proposed head as input data; it does not execute scripts from the pull request.

## Provider order

1. Gemini is attempted first using `GEMINI_API_KEY`.
2. Mistral is used only when the Gemini result is unknown or incomplete (exit status 2), using `MISTRAL_API_KEY`.
3. A confirmed conflict (exit status 1) is terminal and does not fall through to another provider.
4. Missing credentials fail closed. No Groq or OpenAI provider is configured.

The runner pins the Align CLI version and supplies the trusted base SHA so the decision is reproducible against the intended policy revision. The Align step runs inside the existing required `guard` job; a failed policy decision therefore fails that required check.

## Validation boundary

Offline tests validate decision routing and exit-code handling. A live pull-request run is required to verify that repository secrets, provider authentication, and the hosted Align CLI work together. Workflow logs must never expose credential values.

## Operational evidence

For each live validation, record the exact pull-request head SHA and the required `guard` run URL. A successful guard is not sufficient evidence of provider execution unless the run includes the `Set up Node for Align`, `Install pinned Align CLI`, `Prepare PR tree as untrusted data`, and `Run trusted Align policy check` steps. Keep provider outcomes and exit codes, but never record credential values.
