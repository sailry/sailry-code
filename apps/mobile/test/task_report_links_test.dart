import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sailry_code_mobile/assembly/code.dart';
import 'package:sailry_mobile/features/conversations/live/create.dart';
import 'package:sailry_mobile/features/conversations/live/links.dart';
import 'package:sailry_mobile/features/conversations/live/page.dart';
import 'package:sailry_mobile/features/resources/contributions.dart';
import 'package:sailry_mobile/l10n/strings.dart';
import 'package:sailry_mobile/runtime/session.dart';

const _process = '63ab79ec-2085-4260-9318-4e6a01e25961';
final _node = List<int>.filled(32, 7);
final _nodeId = List.filled(32, '07').join();

Future<void> _app(
  WidgetTester tester,
  AppSession session,
  HostConnection origin,
  String uri, {
  List<ProjectResourceFeature>? resources,
}) async {
  await tester.pumpWidget(
    SessionScope(
      session: session,
      child: ProjectResourcesScope(
        features: resources ?? codeAssembly.resources,
        child: MaterialApp(
          home: Builder(
            builder: (context) => Scaffold(
              body: TextButton(
                onPressed: () => ConversationLinks(
                  origin,
                  'branch',
                ).openUri(context, Uri.parse(uri)),
                child: const Text('Open report link'),
              ),
            ),
          ),
        ),
      ),
    ),
  );
  await tester.tap(find.text('Open report link'));
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 550));
}

void main() {
  for (final testCase in [
    'report',
    'process',
    'deleted',
    'removed',
    'offline',
  ]) {
    testWidgets('a signed Code $testCase link follows its original desktop', (
      tester,
    ) async {
      final reads = <Map<String, dynamic>>[];
      final desktop = HostConnection.test(
        id: 'desktop-a',
        label: 'A',
        command: (kind, data) async {
          expect(kind, 'call_native_module');
          expect(data!['action'], 'task_report');
          expect(data['read_only'], true);
          final key = data['input'] as Map<String, dynamic>;
          reads.add(key);
          return {
            'kind': 'native_module_result',
            'data': {
              'output': {
                'id': 17,
                'title': 'Release checks',
                'status': 'done',
                'delivery': 'Eight checks passed',
                'acceptance_criteria': ['Exercise cold restart'],
                'project': 'project',
                'worktree': 'branch',
                'session': _process,
                'execution_node': _node,
              },
            },
          };
        },
      );
      final otherDesktop = HostConnection.test(
        id: 'desktop-b',
        label: 'B',
        command: (_, _) async => fail('Queried another desktop'),
      );
      final transcriptReads = <String>[];
      final executor = HostConnection.test(
        id: 'desktop-a/$_nodeId',
        label: 'Worker',
        connected: testCase != 'offline' && testCase != 'report',
        snapshot: {
          'sessions': [
            if (testCase == 'process')
              {
                'id': _process,
                'title': 'Execution',
                'revision': 1,
                'worktree': 'branch',
                'config': <String, dynamic>{},
              },
          ],
          'projects': [
            {'id': 'project', 'name': 'Project'},
          ],
          'worktrees': [
            {'id': 'branch', 'project': 'project'},
          ],
        },
        command: (kind, data) async {
          expect(kind, 'read_session');
          transcriptReads.add(data!['session'] as String);
          throw const CommandFailure('not_found');
        },
      );
      final owner = AppSession.test(
        hosts: [otherDesktop, desktop, if (testCase != 'removed') executor],
      );
      final origin = testCase == 'report' ? executor : desktop;
      await _app(
        tester,
        owner,
        origin,
        testCase == 'report'
            ? 'sailry-task://17'
            : 'sailry-session://$_process',
      );
      expect(reads, [
        testCase == 'report' ? {'item': 17} : {'session': _process},
      ]);
      switch (testCase) {
        case 'report':
          expect(find.text('• Exercise cold restart'), findsOneWidget);
          expect(find.text('#17 Release checks'), findsOneWidget);
          expect(
            find.text('Eight checks passed', findRichText: true),
            findsOneWidget,
          );
          await tester.tap(find.byTooltip(tr('chat')));
          await tester.pump(const Duration(milliseconds: 300));
          expect(find.text(tr('executorOffline')), findsOneWidget);
          expect(find.text('#17 Release checks'), findsOneWidget);
        case 'process':
          final page = tester.widget<LiveConversationPage>(
            find.byType(LiveConversationPage),
          );
          expect(page.host, same(executor));
          expect(page.sessionId, _process);
        case 'deleted':
          final draft = tester.widget<NewConversationPage>(
            find.byType(NewConversationPage),
          );
          expect(
            (draft.host, draft.initialProject, draft.initialWorktree),
            (executor, 'project', 'branch'),
          );
          expect(transcriptReads, [_process]);
        case 'removed':
          expect(find.text(tr('hostRemoved')), findsOneWidget);
        case 'offline':
          expect(find.text(tr('executorOffline')), findsOneWidget);
      }
      expect(tester.takeException(), isNull);
      await tester.pump(const Duration(seconds: 3));
      await tester.pumpWidget(const SizedBox.shrink());
      await owner.close();
      owner.dispose();
      if (testCase == 'removed') executor.dispose();
    });
  }

  testWidgets('invalid report link does not query the desktop', (tester) async {
    final host = HostConnection.test(
      id: 'desktop',
      label: 'A',
      command: (_, _) async => fail('Unexpected report lookup'),
    );
    final owner = AppSession.test(hosts: [host]);
    for (final uri in [
      'sailry-task://0',
      'sailry-task://other@17',
      'sailry-task://17/else',
      'sailry-session://wrong',
    ]) {
      await _app(tester, owner, host, uri);
      expect(find.text(tr('fileLinkUnavailable')), findsOneWidget);
      await tester.pump(const Duration(seconds: 3));
    }
    await tester.pumpWidget(const SizedBox.shrink());
    await owner.close();
    owner.dispose();
  });

  for (final target in [
    'task',
    'session',
    'source',
    'gone',
    'closed approval',
    'denied',
  ]) {
    testWidgets('historical feedback opens its surviving $target destination', (
      tester,
    ) async {
      final calls = <(String, Map<String, dynamic>)>[];
      final opens = <Uri>[];
      const source = 'https://example.org/issues/42';
      final desktop = HostConnection.test(
        id: 'desktop',
        label: 'Desktop',
        snapshot: {
          'sessions': [
            {'id': _process, 'revision': 1, 'config': {}},
          ],
        },
        command: (_, data) async {
          final action = data!['action'] as String;
          final input = data['input'] as Map<String, dynamic>;
          calls.add((action, input));
          expect(data['read_only'], true);
          Map<String, dynamic> output;
          if (action == 'inbox_detail') {
            expect(input, {'id': 7});
            if (target == 'denied') {
              throw const CommandFailure(
                'permission_denied',
                detail: 'Inbox access denied',
              );
            }
            if (target == 'gone') throw const CommandFailure('not_found');
            output = {
              if (target == 'task') 'inbox': {'id': 7, 'item': 17},
              if (target == 'source')
                'triage': {
                  'id': 7,
                  'status': 'dismissed',
                  'ref': {'url': source},
                },
              if (target == 'session' || target == 'closed approval')
                'inbox': {
                  'id': 7,
                  'kind': 'approval',
                  'state': target == 'session' ? 'open' : 'closed',
                  'session': _process,
                },
            };
          } else {
            expect(action, 'task_report');
            if (target == 'session') throw const CommandFailure('not_found');
            output = {'id': 17, 'title': 'Resolved feedback', 'status': 'done'};
          }
          return {
            'kind': 'native_module_result',
            'data': {'output': output},
          };
        },
      );
      final executor = HostConnection.test(
        id: 'desktop/worker',
        label: 'Worker',
        command: (_, _) async => fail('Queried the executor'),
      );
      final other = HostConnection.test(
        id: 'other',
        label: 'Other',
        command: (_, _) async => fail('Queried another desktop'),
      );
      final owner = AppSession.test(hosts: [other, desktop, executor]);
      await _app(
        tester,
        owner,
        executor,
        'sailry-inbox://#I-7',
        resources: [
          ...codeAssembly.resources,
          ProjectResourceFeature(
            links: [
              ProjectLinkContribution.scheme('https', (_, link) async {
                expect(link.host, same(desktop));
                opens.add(link.uri!);
              }),
            ],
          ),
        ],
      );
      expect(calls.map((call) => call.$1), [
        'inbox_detail',
        if (target == 'task' || target == 'session') 'task_report',
      ]);
      switch (target) {
        case 'task':
          expect(find.text('#17 Resolved feedback'), findsOneWidget);
          expect(calls.last.$2, {'item': 17});
        case 'session':
          final page = tester.widget<LiveConversationPage>(
            find.byType(LiveConversationPage),
          );
          expect(page.host, same(desktop));
          expect(calls.last.$2, {'session': _process});
        case 'denied':
          expect(find.text('Inbox access denied'), findsOneWidget);
          expect(opens, isEmpty);
        case 'source':
          expect(opens, [Uri.parse(source)]);
        default:
          expect(find.text(tr('noResults')), findsOneWidget);
      }
      await tester.pump(const Duration(seconds: 3));
      await tester.pumpWidget(const SizedBox.shrink());
      await owner.close();
      owner.dispose();
    });
  }
}
