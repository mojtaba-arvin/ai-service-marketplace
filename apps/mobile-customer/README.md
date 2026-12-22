# Customer Mobile App

Flutter customer application for service discovery, scheduled orders, and server-authoritative order history.

## Toolchain and platform requirements

- Flutter: 3.50.0 (the repository's pinned mobile CI toolchain)
- Dart: the SDK bundled with Flutter 3.50.0
- Android app minimum: API 24 (Flutter 3.50.0 default; the secure-store plugin itself supports API 23+)
- iOS app minimum: 15.0 (Flutter 3.50.0 runner default; the secure-store plugin itself supports iOS 13+)
- The application has no external Dart package dependencies; its encrypted storage adapter is a local federated plugin.

## Configure

The API origin is intentionally not hard-coded. Supply the deployment's HTTPS API origin at build/run time:

```sh
cd apps/mobile-customer
flutter pub get --enforce-lockfile
flutter analyze --fatal-infos
flutter test --reporter expanded
```

Android and iOS runner projects are checked in. Pass the deployment's HTTPS API origin with `--dart-define=API_BASE_URL=https://your-marketplace-api.example`; the runner projects contain no production URL or credentials.

Local HTTP is accepted only for loopback tests. Production endpoints must use HTTPS. The server remains the source of truth for identity, market visibility, questionnaire validation, price snapshots, scheduling, idempotency, and order state.

## Native runners and build

- Android application ID: `com.mojtaba.marketplace.customer`
- iOS bundle identifier: `com.mojtaba.marketplace.customer`
- Runner configuration follows the Flutter 3.50.0 templates; generated plugin registration wires the local secure-store plugin after `flutter pub get`.
- Android debug APK: `flutter build apk --debug --dart-define=API_BASE_URL=https://your-marketplace-api.example`
- iOS Simulator (macOS/Xcode, no signing): `flutter build ios --simulator --no-codesign --dart-define=API_BASE_URL=https://your-marketplace-api.example`

See [shared runner setup and toolchain details](../../docs/mobile-platform-runners.md). Exact-head Android/iOS artifact CI is tracked in #919; these build commands are documented, not claimed as already passing.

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

- Verify Android debug APK and iOS Simulator artifacts in exact-head CI #919, then complete real-device secure-storage, lifecycle, and replay tests. Runner projects are now present; native artifact/device acceptance is not yet claimed.
- Add server-backed region/city/area selectors and saved-address snapshot selection/display.
- Complete cancellation and quote/variation approval flows.
- Complete accessibility review and widget coverage for loading, empty, expired-session, validation, network and conflict states.
- Verify that all order creation fields and response shapes remain aligned with the live OpenAPI contract.

Queued submissions are not confirmed orders. They appear separately from server-confirmed history and are removed only after the server confirms the same idempotency key. A stale or invalid queued request remains visible for user review.
