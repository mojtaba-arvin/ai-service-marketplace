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

See [shared runner setup and toolchain details](../../docs/mobile-platform-runners.md). Exact-head Android debug APK and unsigned iOS Simulator builds passed in PRs #978, #983 and #1178. PR #1178 also ran the customer app on an Android emulator and iOS Simulator to exercise the real Keystore/Keychain secure-storage plugin and offline-queue persistence.

## Implemented client surface

- OTP request and verification, authenticated identity lookup, automatic refresh-on-401, and session revocation.
- Session tokens encrypted through Android Keystore AES-256-GCM or iOS CryptoKit AES-GCM with device-only Keychain key material.
- Visible catalog and published questionnaire lookup, including nested objects, scalar/object arrays, enum and scalar bounds, conditional visibility/requiredness, and hidden-answer pruning.
- Scheduled-order creation with a stable per-draft idempotency key.
- Customer order history and server-owned timeline display, including immutable price-version and published form-version context.
- A bounded encrypted offline order queue; network/timeout failures preserve the original idempotency key, and the same request is replayed on app resume or order-history refresh.
- Server revalidation failures (403/404/409/422) remain visible as conflicts and are never silently rewritten. Users can explicitly discard a conflicted local draft.
- Sensitive credentials, payment values, contact phone values, and evidence/file fields are rejected from offline queue payloads.

## Acceptance status and boundaries

The CLIENT-001 customer mobile software baseline is maintainer-accepted. Its implementation and verification are recorded in PRs #889, #978, #983 and #1178:

- Market-scoped region/city/area selectors use server-issued codes; saved-address management and order-composer integration use the opaque saved-address ID.
- Flutter customer tests, Android debug APK and unsigned iOS Simulator builds passed on the exact implementation PR heads.
- Android emulator and iOS Simulator lifecycle integration tests exercise the real native secure-storage plugin, session persistence and identity-bound offline-queue persistence.
- Offline submissions retain stable idempotency keys, are revalidated by the server, and remain visibly conflicted until user action; queued submissions are never represented as confirmed orders.
- Loading, empty, expired-session, validation, network and conflict states have dedicated widget/unit coverage (PR #916).

Physical-device smoke testing is optional release validation, not a software-acceptance prerequisite. Cancellation and quote/variation approval are separate workflow extensions and are not implied by CLIENT-001 acceptance.

Queued submissions are not confirmed orders. They appear separately from server-confirmed history and are removed only after the server confirms the same idempotency key. A stale or invalid queued request remains visible for user review.
