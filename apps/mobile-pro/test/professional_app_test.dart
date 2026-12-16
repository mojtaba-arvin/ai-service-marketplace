import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_pro/src/api/marketplace_api.dart';
import 'package:marketplace_pro/src/app/professional_app.dart';
import 'package:marketplace_pro/src/auth/auth_repository.dart';
import 'package:marketplace_pro/src/catalog/catalog_repository.dart';
import 'package:marketplace_pro/src/professional/professional_repository.dart';

void main() {
  testWidgets('shows OTP sign-in before exposing professional workspace', (tester) async {
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:8080/'),
    );
    final sessions = MemorySessionStore();
    await tester.pumpWidget(
      ProfessionalApp(
        auth: AuthRepository(api: api, sessions: sessions),
        catalog: CatalogRepository(api: api),
        professionals: ProfessionalRepository(api: api),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('Professional sign in'), findsOneWidget);
    expect(find.text('Phone number'), findsOneWidget);
    expect(find.text('Request verification code'), findsOneWidget);
    expect(find.text('Accept'), findsNothing);
    api.close(force: true);
  });
}
