import 'dart:async';
import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sailry_bridge/api/connection.dart';
import 'package:sailry_bridge/api/conversation.dart';
import 'package:sailry_code_mobile/assembly/code.dart';
import 'package:sailry_code_mobile/features/bots/contact_sessions.dart';
import 'package:sailry_mobile/app.dart';
import 'package:sailry_mobile/content/markdown.dart';
import 'package:sailry_mobile/features/conversations/live/create.dart';
import 'package:sailry_mobile/features/conversations/live/links.dart';
import 'package:sailry_mobile/features/conversations/live/page.dart';
import 'package:sailry_mobile/features/resources/contributions.dart';
import 'package:sailry_mobile/features/settings/providers/provider_list.dart';
import 'package:sailry_mobile/l10n/strings.dart';
import 'package:sailry_mobile/runtime/session.dart';
import 'package:sailry_mobile/ui/package_assets.dart';

const _id = '322cc39a-a870-4f7a-820d-e46dbd97b1c7';
const _session = '71111111-1111-4111-8111-111111111111';
const _role = {'id': _id, 'name': 'Desktop contact', 'revision': 1};
const _team = {'id': _id, 'name': 'Desktop group', 'revision': 1};
const _desk = {
  'namespace': 'sailry-code',
  'kind': 'bot_desk',
  'id': _id,
  'directory': 'role',
};

class _Feed extends Fake implements ConversationUpdates {
  Completer<String>? _pending;

  @override
  Future<String> next() => (_pending = Completer<String>()).future;

  void emit(String value) {
    _pending!.complete(value);
    _pending = null;
  }

  @override
  Future<void> close() async {
    _pending?.completeError(StateError('closed'));
    _pending = null;
  }

  @override
  void dispose() {}
}

class _Connection extends Fake implements Connection {
  final feed = _Feed();
  final sessions = <String>[];

  @override
  Future<ConversationUpdates> watchConversation({
    required String session,
    bool referenceRows = false,
    bool recent = false,
  }) async {
    sessions.add(session);
    return feed;
  }

  @override
  Future<void> close() => feed.close();

  @override
  void dispose() {}
}

Future<void> _settle(WidgetTester tester) async {
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 550));
}

Future<void> _close(WidgetTester tester, AppSession app) async {
  await tester.pumpWidget(const SizedBox.shrink());
  await app.close();
  app.dispose();
}

void main() {
  test('canonical role and team desks outrank newer ordinary chats', () {
    Map<String, dynamic> entry(
      String id,
      int time,
      Map<String, dynamic> data,
    ) => {
      'id': id,
      'activity': {
        'run': {'started_ms': time},
      },
      ...data,
    };
    final host = HostConnection.test(
      id: 'desktop',
      label: 'Desktop',
      snapshot: {
        'sessions': [
          entry('older-role-desk', 1, {'association': _desk}),
          entry('team-desk', 1, {
            'association': {
              ..._desk,
              'kind': 'squad_desk',
              'directory': 'team',
            },
          }),
          entry('role-desk', 2, {'association': _desk}),
          entry('adhoc-role', 10, {
            'roles': {
              'profiles': [_role],
            },
          }),
          entry('adhoc-team', 11, {
            'roles': {'team': _team},
          }),
          entry('hidden', 12, {
            'association': _desk,
            'config': {'silent': true},
          }),
          entry('archived', 13, {'association': _desk, 'archived': true}),
          entry('project', 14, {'association': _desk, 'project': 'project'}),
          entry('other-association', 15, {
            'association': {
              'namespace': 'another-product',
              'kind': 'bot_desk',
              'id': _id,
            },
            'roles': {
              'profiles': [_role],
            },
          }),
        ],
      },
    );
    addTearDown(host.dispose);
    final matches = contactSessions(host);
    expect(matches['role:$_id']?['id'], 'role-desk');
    expect(matches['team:$_id']?['id'], 'team-desk');
  });

  testWidgets(
    'Bots, new conversations and settings stay on the paired desktop',
    (tester) async {
      final calls = <String>[];
      final desktop = HostConnection.test(
        id: 'entry',
        label: 'Paired desktop',
        snapshot: {
          'roles': [_role],
        },
        command: (kind, data) async {
          if (kind == 'list_providers') {
            calls.add(kind);
            return {'kind': 'providers', 'data': []};
          }
          calls.add(data!['action'] as String);
          return {
            'kind': 'native_module_result',
            'data': {
              'output': {'items': []},
            },
          };
        },
      );
      final worker = HostConnection.test(
        id: 'entry/worker',
        label: 'Executor',
        snapshot: {
          'projects': [
            {'id': 'p', 'name': 'Worker project'},
          ],
          'roles': [
            {..._role, 'name': 'Executor contact'},
          ],
        },
        command: (_, _) async => fail('Sent a desktop command to the executor'),
      );
      final app = AppSession.test(hosts: [desktop, worker]);
      await tester.pumpWidget(
        SailryApp(
          assembly: codeAssembly,
          assets: PackageAssetBundle('sailry_mobile'),
          session: app,
        ),
      );
      await _settle(tester);
      app.selectProject(worker.id, 'p');
      await _settle(tester);
      expect(find.text('Desktop contact'), findsOneWidget);
      expect(find.text('Executor contact'), findsNothing);
      expect(calls, ['command_center_list']);
      await tester.tap(find.text('Desktop contact'));
      await _settle(tester);
      var draft = tester.widget<NewConversationPage>(
        find.byType(NewConversationPage),
      );
      expect((draft.host, draft.initialProject), (desktop, null));
      expect(draft.initialRole, _role);
      Navigator.of(tester.element(find.byType(NewConversationPage))).pop();
      await _settle(tester);
      await tester.tap(find.byKey(const ValueKey('bots-create-button')));
      await _settle(tester);
      await tester.tap(find.byKey(const ValueKey('bots-create-chat')));
      await _settle(tester);
      draft = tester.widget<NewConversationPage>(
        find.byType(NewConversationPage),
      );
      expect(
        (draft.host, draft.initialProject, draft.initialWorktree),
        (desktop, null, null),
      );
      Navigator.of(tester.element(find.byType(NewConversationPage))).pop();
      await _settle(tester);
      await tester.tap(find.byKey(const ValueKey('tab-settings')));
      await _settle(tester);
      await tester.tap(find.byTooltip('${tr('selectHost')}: Paired desktop'));
      await _settle(tester);
      expect(find.text('Executor'), findsNothing);
      await tester.tap(find.text('Paired desktop').last);
      await _settle(tester);
      expect((app.selectedHost, app.selectedProjectId), (worker, 'p'));
      await tester.tap(find.text(tr('providers')));
      await _settle(tester);
      expect(
        tester.widget<ProvidersPage>(find.byType(ProvidersPage)).host,
        same(desktop),
      );
      expect(calls, [
        'command_center_list',
        'command_center_list', // Returned from the contact draft.
        'command_center_list', // Returned from the chat draft.
        'list_providers',
      ]);
      await _close(tester, app);
    },
  );

  for (final fault in ['removed', 'not_found', 'permission_denied']) {
    testWidgets('a cached contact handles $fault on its first observation', (
      tester,
    ) async {
      final connection = _Connection();
      final host = HostConnection.test(
        id: 'desktop',
        label: 'Desktop',
        connection: connection,
        snapshot: {
          'roles': [_role],
          'sessions': [
            {'id': _session, 'revision': 1, 'config': {}, 'association': _desk},
          ],
        },
        command: (_, _) async => throw const CommandFailure('not_found'),
      );
      final app = AppSession.test(hosts: [host]);
      await tester.pumpWidget(
        SailryApp(
          assembly: codeAssembly,
          assets: PackageAssetBundle('sailry_mobile'),
          session: app,
        ),
      );
      await _settle(tester);
      await tester.tap(find.text('Desktop contact'));
      await _settle(tester);
      expect(connection.sessions, [_session]);
      connection.feed.emit(
        jsonEncode({
          'connected': true,
          if (fault != 'not_found') 'removed': true,
          if (fault != 'removed') 'error': {'code': fault},
          'snapshot': {'page': <String, dynamic>{}},
        }),
      );
      await _settle(tester);
      if (fault == 'permission_denied') {
        expect(find.byType(NewConversationPage), findsNothing);
      } else {
        expect(find.byType(LiveConversationPage), findsNothing);
        final draft = tester.widget<NewConversationPage>(
          find.byType(NewConversationPage),
        );
        expect(draft.host, same(host));
        expect(draft.initialRole, _role);
        expect(draft.initialAssociation, _desk);
      }
      await _close(tester, app);
    });
  }

  for (final (uri, kind) in [
    ('sailry-bot://role/$_id', 'role'),
    ('sailry-bot://team/$_id', 'team'),
    ('sailry-bot://role:$_id', 'role'),
    ('sailry-bot://team:$_id', 'team'),
    ('sailry-bot:team:$_id', 'team'),
    ('sailry-bot://$_id', 'role'),
  ]) {
    testWidgets('Markdown contact $uri opens its original desktop', (
      tester,
    ) async {
      final other = HostConnection.test(id: 'other', label: 'Other');
      final desktop = HostConnection.test(
        id: 'origin',
        label: 'Desktop',
        snapshot: {
          'roles': [_role],
          'teams': [_team],
        },
      );
      final executor = HostConnection.test(
        id: 'origin/executor',
        label: 'Executor',
      );
      final app = AppSession.test(hosts: [other, desktop, executor]);
      await tester.pumpWidget(
        SessionScope(
          session: app,
          child: ProjectResourcesScope(
            features: codeAssembly.resources,
            child: DefaultAssetBundle(
              bundle: PackageAssetBundle('sailry_mobile'),
              child: MaterialApp(
                home: Scaffold(
                  body: MarkdownContent(
                    '[Open contact]($uri)',
                    onOpenLink: ConversationLinks(executor, '').openUri,
                  ),
                ),
              ),
            ),
          ),
        ),
      );
      await tester.tapOnText(find.textRange.ofSubstring('Open contact'));
      await _settle(tester);
      final draft = tester.widget<NewConversationPage>(
        find.byType(NewConversationPage),
      );
      expect(draft.host, same(desktop));
      expect(draft.initialAssociation?['directory'], kind);
      expect((draft.initialTeam ?? draft.initialRole)?['id'], _id);
      await _close(tester, app);
    });
  }
}
