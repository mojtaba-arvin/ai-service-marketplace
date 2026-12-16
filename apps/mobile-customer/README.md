# Customer Mobile App

Flutter customer application for service discovery, scheduled orders, and server-authoritative order history.

## Toolchain

- Flutter: 3.50.0 (the repository's pinned mobile CI toolchain)
- Dart: the SDK bundled with Flutter 3.50.0
- No external Dart packages are required by the current client slice.

## Configure and run

The API origin is intentionally not hard-coded. Supply the deployment's HTTPS API origin at build/run time:

```sh
cd apps/mobile-customer
flutter pub get --enforce-lockfile
flutter run --dart-define=API_BASE_URL=https://your-marketplace-api.example
```

Local HTTP is accepted only for loopback tests. Production endpoints must use HTTPS. The server remains the source of truth for identity, market visibility, questionnaire validation, price snapshots, scheduling, idempotency, and order state.

## Implemented client surface

- OTP request and verification, authenticated identity lookup, refresh and revoke.
- Visible catalog and published questionnaire lookup.
- Scheduled-order creation with a cryptographically random idempotency key.
- Customer order history and server-owned timeline display.
- Typed HTTP errors for expiry, conflicts, rate limits, invalid responses and network failures.
- A bounded offline mutation queue contract with stable idempotency keys and sensitive-field rejection.

## Offline storage boundary

MethodChannelSecureQueueStore intentionally has no plaintext fallback. Its native handler must encrypt queue data using Android Keystore-backed AES-GCM and iOS Keychain-backed key material before offline mutation replay is enabled in a production build. The current Dart queue tests use an in-memory fake only; they do not prove native encryption or production offline replay. The app's session store is memory-only in this first client slice. Native secure session/queue storage, complete recursive questionnaire rendering (including conditional visibility and arrays), and device-level verification remain open acceptance work.

Offline order mutations are never considered committed when queued. The server must confirm the same idempotency key after reconnect; a 409 remains a visible conflict and is not rewritten automatically.

## Tests

```sh
flutter analyze
flutter test
```
