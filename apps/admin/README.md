# Operations Console

React + Vite + TypeScript internal console for support, trust, dispatch, finance, and marketplace operations. Enforce server-side RBAC and step-up confirmation for sensitive actions. The UI is not an authorization boundary.

## Feature flags

The `/feature-flags` page reads and writes the maintainer-approved boolean inventory through the authenticated platform operator API. It displays the effective value, platform/market/category target, source and version, and append-only audit history. Writes require the persisted platform `market:configure` grant, a reason, and the current expected version. The browser never supplies tenant or actor identity.

The page uses direct, uncached API reads. A version conflict refreshes the displayed state; it never retries by overwriting a newer version. Missing, unavailable, unauthorized, or failed responses are not interpreted as enabled.

## Local development

- Install dependencies: `npm ci`
- Start the console: `npm run dev`
- Build/type-check: `npm run build`

The Vite development server proxies `/v1` requests to `http://127.0.0.1:8080`. Run the API locally on that address/port and authenticate with a platform operator session that has the persisted `market:configure` grant.
