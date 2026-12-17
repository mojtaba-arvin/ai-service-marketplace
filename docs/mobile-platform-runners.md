# Mobile platform runners

Both Flutter applications now contain Android and iOS runner projects generated from the official Flutter 3.50.0 application templates.

## Application identifiers

| App | Android application ID | iOS bundle identifier |
|---|---|---|
| Customer | `com.mojtaba.marketplace.customer` | `com.mojtaba.marketplace.customer` |
| Professional | `com.mojtaba.marketplace.professional` | `com.mojtaba.marketplace.professional` |

These identifiers are stable development identifiers. They do not configure signing, provisioning profiles, store listings, or distribution credentials.

## Toolchain

- Flutter: 3.50.0 (repository-pinned toolchain)
- Android Gradle Plugin: 9.3.1
- Gradle wrapper distribution: 9.5.0
- Kotlin Gradle plugin: 2.4.20
- Android compile SDK, target SDK, and NDK: Flutter 3.50.0 template defaults; minimum SDK: 24
- iOS deployment target: 15.0 (Flutter 3.50.0 template default)
- iOS dependency integration: CocoaPods

The Android Gradle and Kotlin configuration follows the Flutter 3.50.0 Kotlin DSL template. The wrapper distribution is downloaded by the standard Gradle wrapper; no Gradle distribution is committed.

## Plugin registration and secure storage

Each app declares its local `marketplace_secure_store` package in `pubspec.yaml`. Running `flutter pub get` generates the platform plugin registrants from the package's Flutter plugin metadata.

- Android uses Flutter's generated plugin registration with the standard `FlutterActivity` embedding.
- iOS calls `GeneratedPluginRegistrant.register(with: engineBridge.pluginRegistry)` from the standard Flutter AppDelegate.
- The iOS Podfile installs Flutter and local plugin pods. Run `flutter pub get` before running CocoaPods manually.
- `local.properties`, `Generated.xcconfig`, plugin registrants, CocoaPods output, and build products are generated locally and are not committed as machine-specific state.

Do not add API credentials, signing keys, provisioning profiles, or production endpoints to either runner.

## Local verification

Run the following from each app directory:

```sh
flutter --version
flutter pub get --enforce-lockfile
flutter analyze --fatal-infos
flutter test --reporter expanded
```

Build an unsigned Android debug APK:

```sh
flutter build apk --debug --dart-define=API_BASE_URL=https://your-marketplace-api.example
```

Build an iOS Simulator app without code signing (macOS with Xcode and CocoaPods required):

```sh
flutter build ios --simulator --no-codesign --dart-define=API_BASE_URL=https://your-marketplace-api.example
```

Repeat the commands in both `apps/mobile-customer` and `apps/mobile-pro`. Use a real HTTPS API origin for integration runs; no deployment URL is embedded in the apps. Loopback HTTP is only for local tests.

## Smoke-test coverage

The existing device-independent Flutter tests remain the first smoke-test layer:

- Customer OTP request and verification entry: `test/customer_workflow_test.dart`.
- Professional app session restoration and sign-in entry: `test/professional_app_test.dart`.
- Encrypted queue behavior and secure-store boundaries: `test/offline_queue_test.dart`, `test/secure_session_store_test.dart`, and `test/professional_offline_queue_test.dart`.

These tests use fakes/in-memory stores where appropriate; they do not claim a physical device launch or a real Keychain/Android Keystore operation. Platform build artifacts and exact-PR-head Android/iOS build verification are tracked separately in Issue #919. Device lifecycle, signing, publishing, and production deployment are out of scope.
