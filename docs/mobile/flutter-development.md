# Flutter mobile development and CI

The customer and professional Flutter clients are independently owned by Issues #338 and #339. The repository-level Flutter verification contract is owned by Issue #886.

## Toolchain

- Flutter stable: **3.50.0** (pinned in `.github/workflows/ci.yml`).
- Dependency resolution must use the committed `pubspec.lock`.
- Do not use live identity, payment, geocoding or notification credentials in CI.

## Required local checks

Run these commands from the changed app directory:

```sh
flutter pub get --enforce-lockfile
dart format --output=none --set-exit-if-changed .
flutter analyze --fatal-infos
flutter test --reporter expanded
```

The CI workflow runs the same checks for app-source/configuration changes under `apps/mobile-customer/**` and `apps/mobile-pro/**`. README-only edits do not invoke the Flutter SDK. If an app source path changes before its Flutter project and lockfile exist, the corresponding job fails instead of silently skipping validation.

The lane is device-independent: it validates Dart formatting, static analysis and tests without Android/iOS signing, emulators, app-store credentials or live external services.
