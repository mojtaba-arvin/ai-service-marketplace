# Customer Mobile App

Flutter customer application for service discovery, scheduled orders, and server-authoritative order history.

## Toolchain and platform requirements

- Flutter: 3.50.0 (the repository's pinned mobile CI toolchain)
- Dart: the SDK bundled with Flutter 3.50.0
- Android: API 23 or newer for Android Keystore AES-GCM
- iOS: 13.0 or newer for CryptoKit and device-only Keychain storage
- The application has no external Dart package dependencies; its encrypted storage adapter is a local federated plugin.

## Configure

The API origin is intentionally not hard-coded. Supply the deployment's HTTPS API origin at build/run time:

```sh
cd apps/mobile-customer
flutter pub get --enforce-lockfile
flutter analyze --fatal-infos
flutter test --reporter expanded
```

The Android/iOS runner projects are not checked in yet, so `flutter run` and native app builds are not available from this package at this stage. The pinned Flutter CI lane provides device-independent validation. When runner projects are added, pass the deployment's HTTPS API origin with `--dart-define=API_BASE_URL=https://your-marketplace-api.example`.

Local HTTP is accepted only for loopback tests. Production endpoints must use HTTPS. The server remains the source of truth for identity, market visibility, questionnaire validation, price snapshots, scheduling, idempotency, and order state.

## Implemented client surface

- OTP request and verification, authenticated identity lookup, automatic refresh-on-401, and session revocation.
- Session tokens encrypted through Android Keystore AES-256-GCM or iOS CryptoKit AES-GCM with device-only Keychain key material.
- Visible catalog and published questionnaire lookup, including nested objects, scalar/object arrays, enum and scalar bounds, conditional visibility/requiredness, and hidden-answer pruning.
- Scheduled-order creation with a stable per-draft idempotency key.
- Customer order history and server-owned timeline display, including immutable price-version and published form-version context.
- A bounded encrypted offline order queue; network/timeout failures preserve the original idempotency key, and the same request is replayed on app resume or order-history refresh.
- Server revalidation failures (403/404/409/422) remain visible as conflicts and are never silently rewritten. Users can explicitly discard a conflicted local draft.
- Sensitive credentials, payment values, contact phone values, and evidence/file fields are rejected from offline queue payloads.

## Remaining acceptance work

- Generate and verify the Android/iOS runner projects and complete real-device build, storage, lifecycle, and replay tests. Native plugin source is present, but device builds have not yet been claimed as passing.
- Complete recursive questionnaire rendering, including nested objects, arrays, conditional visibility, and conditional required rules.
- Add server-backed region/city/area selectors and saved-address snapshot selection/display.
- Complete cancellation and quote/variation approval flows, plus full expiry, conflict, validation, empty-state, and accessibility coverage.
- Verify that all order creation fields and response shapes remain aligned with the live OpenAPI contract.

Queued submissions are not confirmed orders. They appear separately from server-confirmed history and are removed only after the server confirms the same idempotency key. A stale or invalid queued request remains visible for user review.
