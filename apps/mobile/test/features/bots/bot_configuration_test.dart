import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sailry_code_mobile/features/bots/bot_conversation.dart';
import 'package:sailry_mobile/runtime/session.dart';
import 'package:sailry_mobile/ui/list_group.dart';
import 'package:sailry_mobile/ui/package_assets.dart';

class _Settings {
  _Settings(String kind)
    : session = {
        'id': 'session',
        'revision': 1,
        'association': {
          'kind': kind,
          'id': kind == 'group_chat' ? 'sailry' : 'recipient',
          'namespace': 'sailry-code',
          if (kind != 'group_chat')
            'directory': kind == 'bot_desk' ? 'role' : 'team',
        },
        'config': {
          'permission': kind == 'group_chat' ? 'ask' : 'full',
          'provider': 'provider',
          'model': 'original',
          'effort': 'default',
        },
      };

  final Map<String, dynamic> session;
  final requests = <Map<String, dynamic>>[];
  late final host = HostConnection.test(
    id: 'desktop',
    label: 'Desktop',
    snapshot: {
      'sessions': [session],
      'providers': [
        {
          'id': 'provider',
          'enabled': true,
          'models': [
            {'id': 'original'},
            {'id': 'replacement'},
          ],
        },
      ],
    },
    command: (kind, data) async {
      expect(kind, 'set_session_config');
      requests.add(data!);
      return {
        'kind': 'session',
        'data': {
          ...session,
          'revision': (data['expected_revision'] as int) + 1,
          'config': data['config'],
        },
      };
    },
  );

  Future<void> show(WidgetTester tester) async {
    addTearDown(host.dispose);
    await tester.pumpWidget(
      DefaultAssetBundle(
        bundle: PackageAssetBundle('sailry_mobile'),
        child: MaterialApp(
          home: Scaffold(
            body: Builder(
              builder: (context) =>
                  buildBotConversationSettings(context, host, session)!,
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
  }
}

Finder _permission(String name) =>
    find.byKey(ValueKey('bot-settings-permission-$name'));

void main() {
  for (final kind in ['bot_desk', 'squad_desk']) {
    testWidgets('$kind sends Smart and shows the acknowledged permission', (
      tester,
    ) async {
      final settings = _Settings(kind);
      await settings.show(tester);
      expect(tester.widget<ListGroupRow>(_permission('full')).selected, isTrue);
      await tester.tap(_permission('smart'));
      await tester.pumpAndSettle();
      expect(settings.requests.single['config']['permission'], 'smart');
      expect(
        tester.widget<ListGroupRow>(_permission('smart')).selected,
        isTrue,
      );
      expect(
        tester.widget<ListGroupRow>(_permission('full')).selected,
        isFalse,
      );
    });
  }

  testWidgets('restricted discussions show only the fixed Ask permission', (
    tester,
  ) async {
    final settings = _Settings('group_chat');
    await settings.show(tester);
    final ask = tester.widget<ListGroupRow>(_permission('ask'));
    expect(ask.selected, isTrue);
    expect(ask.onTap, isNull);
    expect(_permission('smart'), findsNothing);
    expect(_permission('full'), findsNothing);
  });

  testWidgets(
    'model choice preserves permission and options changed on desktop',
    (tester) async {
      final settings = _Settings('bot_desk');
      await settings.show(tester);
      await tester.tap(find.byKey(const ValueKey('bot-settings-model')));
      await tester.pumpAndSettle();
      settings.host.snapshot['sessions'] = [
        {
          ...settings.session,
          'revision': 2,
          'config': {
            ...(settings.session['config'] as Map),
            'permission': 'smart',
            'options': {'changed': true},
          },
        },
      ];
      settings.host.notifyListeners();
      await tester.pumpAndSettle();
      await tester.tap(find.text('replacement').first);
      await tester.pumpAndSettle();
      final saved = settings.requests.single;
      expect(saved['expected_revision'], 2);
      expect(saved['config']['model'], 'replacement');
      expect(saved['config']['permission'], 'smart');
      expect(saved['config']['options'], {'changed': true});
    },
  );
}
