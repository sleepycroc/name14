import 'package:flutter_test/flutter_test.dart';
import 'package:name14/main.dart';

void main() {
  testWidgets('app starts on its home screen', (tester) async {
    await tester.pumpWidget(const Name14App());

    expect(find.text('name14'), findsOneWidget);
  });
}
