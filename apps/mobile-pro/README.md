# Professional Mobile App

Flutter client for the professional workspace.

## Toolchain and platform requirements

- Flutter: 3.50.0 (repository-pinned mobile CI toolchain)
- Android app minimum: API 24 (Flutter 3.50.0 default; secure-store plugin supports API 23+)
- iOS app minimum: 15.0 (Flutter 3.50.0 runner default; secure-store plugin supports iOS 13+)
- Android application ID: `com.mojtaba.marketplace.professional`
- iOS bundle identifier: `com.mojtaba.marketplace.professional`

The native runner projects use Flutter's generated plugin registration for the local secure-store plugin. Run `flutter pub get --enforce-lockfile` before building. See [shared runner setup and toolchain details](../../docs/mobile-platform-runners.md).

## Implemented foundation

- OTP sign-in, session refresh/revocation, and encrypted native session storage (Android Keystore AES-GCM / iOS Keychain AES-GCM).
- Professional profile registration and initial qualification submission using the existing authenticated public API.
- Published service-category selection, service-area codes, and initial availability submission.
- Server-issued offer listing with accept/decline actions.
- Assigned-work listing with only the server-supported `accepted → in_progress → completed` actions.
- Explicit session, stale-offer, authorization, network, loading, and empty states; manual refresh is the safe delivery fallback.

## Configuration

Pass the self-hosted API origin at build/run time:

```sh
flutter pub get --enforce-lockfile
flutter analyze --fatal-infos
flutter test --reporter expanded
flutter run --dart-define=API_BASE_URL=https://your-marketplace-host
```

Build an unsigned Android debug APK:

```sh
flutter build apk --debug --dart-define=API_BASE_URL=https://your-marketplace-host
```

Build an iOS Simulator app on macOS with Xcode and CocoaPods (no code signing):

```sh
flutter build ios --simulator --no-codesign --dart-define=API_BASE_URL=https://your-marketplace-host
```

HTTPS is required outside loopback test hosts. No production API URL, credentials, or secrets are embedded in the application.

## Current API boundaries

- The qualification API accepts a category, service-area codes, an initial availability range, and an IANA market timezone. The app does not infer geography or invent server state.
- The current public API does not expose a list/edit endpoint for individual availability windows. The profile screen states this limitation instead of pretending availability can be edited.
- Offer expiry, assignment concurrency, role/tenant authorization and order transitions are decided by the server. Client-side expiry is informational only.
- The client captures only PRO-003-approved checklist updates, bounded notes, and `accepted → in_progress` status intents. It does not queue offer acceptance, completion approval, payments, refunds, disputes, evidence, or safety actions. The server revalidates session, tenant/role, assignment, offer expiry, order state, and dependencies on replay.
- The local command array uses the `POQ\x01` AES-256-GCM envelope, a fresh 12-byte nonce, the fixed protocol AAD, and a distinct Android Keystore/iOS Keychain key. The ciphertext envelope is stored in app-private preferences; its distinct key lives in Android Keystore/iOS Keychain. Queue metadata (identity binding, sequence/dependency cursors, assignment context and result state) is separately encrypted by the native secure-store plugin. The queue is bound to the authenticated identity; a different account cannot inspect or replay another identity's queued commands. Commands are bounded to 100 locally and 50 per sync batch; per-order sequence, dependency and idempotency keys are persisted. Partial `synced`/`conflict`/`rejected`/`pending` results remain visible in the Offline queue tab.
- Assignment/offer preconditions are persisted when an offer is accepted in this app. The current `GET /v1/professional/orders` projection omits `assignment_id` and `offer_id`, so pre-existing assignments from another device cannot yet be queued offline; the contract gap is recorded on #343 for coordination with #232.
- The current public API supports initial qualification and availability submission but does not expose list/update/deactivate endpoints for existing service areas or availability windows. This boundary is recorded on #9 and coordinated through #232.
- Push/realtime delivery is not yet wired to an approved adapter. Foreground polling every 60 seconds and manual refresh provide the retry fallback; background push remains follow-up work; native runner projects are now checked in, while exact-head Android/iOS artifact builds are tracked in #919.
- Android and iOS native POQ v1 golden-vector tests are included. The focused no-device Android/iOS codec test lane is implemented by `.github/workflows/native-secure-store-tests.yml` (#893/#899). Device-level Keychain/Keystore behavior and full app artifact builds remain unverified until #919 and device validation complete.

## Verification

```sh
flutter pub get --enforce-lockfile
dart format --output=none --set-exit-if-changed .
flutter analyze --fatal-infos
flutter test --reporter expanded
```
