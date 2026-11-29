# Operations Console

React + Vite + TypeScript internal console for support, trust, dispatch, finance, and marketplace operations.

## Local development

Run from this directory:

- `npm install`
- `npm run dev` (Vite binds to 127.0.0.1:5174)
- `npm run typecheck`
- `npm run build`

The initial shell owns client-side navigation only. Its route registry is in `src/app/routes.ts`; it is not an API router or an authorization boundary. Every protected operation must continue to enforce authentication, tenant isolation, persisted operator grants and domain policy on the server.

The Feature Flags screen deliberately displays an unavailable state and has no sample data or write controls until the ADMIN-002 server API, tenant-scoped persisted grant and migration are integrated. The Markets entry must consume the existing market configuration API; it must not create another market metadata or audit store.

The shared Go operator route registry and its single `mvp_http.go` hook are tracked separately in Issue #313 and remain subject to the shared integration allocation in Issue #232.
