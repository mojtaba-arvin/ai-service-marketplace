# Professional Mobile App

Flutter client for the professional workspace.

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
flutter run --dart-define=API_BASE_URL=https://your-marketplace-host
```

HTTPS is required outside loopback test hosts. No production API URL, credentials, or secrets are embedded in the application.

## Current API boundaries

- The qualification API accepts a category, service-area codes, an initial availability range, and an IANA market timezone. The app does not infer geography or invent server state.
- The current public API does not expose a list/edit endpoint for individual availability windows. The profile screen states this limitation instead of pretending availability can be edited.
- Offer expiry, assignment concurrency, role/tenant authorization and order transitions are decided by the server. Client-side expiry is informational only.
- No professional work is queued offline in this app. PRO-003 owns encrypted offline command capture/replay and its server revalidation; this client does not duplicate that mechanism.
- Push/realtime delivery is not yet wired to an approved adapter. Foreground polling every 60 seconds and manual refresh provide the retry fallback; background push and native runner acceptance remain follow-up work.

## Verification

```sh
flutter pub get --enforce-lockfile
dart format --output=none --set-exit-if-changed .
flutter analyze --fatal-infos
flutter test --reporter expanded
```
