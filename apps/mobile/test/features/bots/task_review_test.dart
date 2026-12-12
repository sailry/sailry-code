import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sailry_code_mobile/features/bots/assistant_board.dart';
import 'package:sailry_code_mobile/features/bots/bot_conversation.dart';
import 'package:sailry_code_mobile/features/bots/bots_page.dart';
import 'package:sailry_code_mobile/features/bots/task_detail_page.dart';
import 'package:sailry_mobile/features/conversations/live/create.dart';
import 'package:sailry_mobile/l10n/strings.dart';
import 'package:sailry_mobile/runtime/session.dart';
import 'package:sailry_mobile/ui/package_assets.dart';

Map<String, dynamic> _result(Map<String, dynamic> output) => {
  'kind': 'native_module_result',
  'data': {'output': output},
};

const _role = '322cc39a-a870-4f7a-820d-e46dbd97b1c7';
const _item = {
  'id': 17,
  'revision': 8,
  'title': 'Delivery',
  'status': 'in_review',
  'needs_owner_review': true,
  'owner': 'role:$_role',
};

Future<void> _show(WidgetTester tester, AppSession owner, Widget page) async {
  await tester.pumpWidget(
    SessionScope(
      session: owner,
      child: DefaultAssetBundle(
        bundle: PackageAssetBundle('sailry_mobile'),
        child: MaterialApp(home: page),
      ),
    ),
  );
  await tester.pump();
}

Future<void> _close(WidgetTester tester, AppSession owner) async {
  await tester.pump(const Duration(seconds: 3));
  await tester.pumpWidget(const SizedBox.shrink());
  await owner.close();
  owner.dispose();
}

void main() {
  test('a blank delivery leaves the progress visible in the report', () {
    expect(
      taskReportSummary({
        'delivery': '  \n',
        'progress': 'Build passed',
        'description': 'Original request',
      }),
      'Build passed',
    );
  });

  test(
    'a changed paged board restarts at zero and returns every item',
    () async {
      final oldSnapshot = '1'.padLeft(64, '0');
      final newSnapshot = '2'.padLeft(64, '0');
      final board = {
        'items': [
          for (var id = 0; id < 40; id++) {'id': id, 'title': '待完成 $id'},
        ],
        'triage': [
          {'id': 7, 'card_id': 39},
        ],
      };
      final data = utf8.encode(jsonEncode(board));
      final calls = <Map<String, dynamic>>[];
      final host = HostConnection.test(
        id: 'desktop',
        label: 'Desktop',
        command: (kind, raw) async {
          expect(kind, 'call_native_module');
          expect(raw!['action'], 'command_center_list');
          expect(raw['read_only'], true);
          final input = raw['input'] as Map<String, dynamic>;
          calls.add(input);
          if (calls.length == 2) {
            expect(input, {
              'summary_only': true,
              'snapshot': oldSnapshot,
              'offset': 257,
            });
            throw const CommandFailure('revision_conflict');
          }
          final offset = input['offset'] as int? ?? 0;
          final end = (offset + 257).clamp(0, data.length);
          if (offset > 0) expect(input['snapshot'], newSnapshot);
          return _result({
            'snapshot': calls.length == 1 ? oldSnapshot : newSnapshot,
            if (offset > 0) 'offset': offset,
            'total': data.length,
            'chunk': base64Encode(data.sublist(offset, end)),
          });
        },
      );
      addTearDown(host.dispose);
      expect(await readAssistantBoard(host), board);
      expect(calls[0], {'summary_only': true});
      expect(calls[2], {'summary_only': true});
      expect(calls.last['offset'], greaterThan(257));
    },
  );

  test('a missing or inconsistent page cannot become an empty board', () async {
    for (final bad in ['offset', 'snapshot', 'chunk']) {
      var count = 0;
      final snapshot = '1'.padLeft(64, '0');
      final host = HostConnection.test(
        id: 'desktop',
        label: 'Desktop',
        command: (_, _) async {
          count++;
          return _result({
            'snapshot': count == 2 && bad == 'snapshot'
                ? '2'.padLeft(64, '0')
                : snapshot,
            'offset': count == 1
                ? 0
                : bad == 'offset'
                ? 2
                : 1,
            'total': 3,
            'chunk': count == 2 && bad == 'chunk' ? '' : base64Encode([1]),
          });
        },
      );
      addTearDown(host.dispose);
      await expectLater(
        readAssistantBoard(host),
        throwsA(isA<CommandFailure>()),
      );
      expect(count, 2);
    }
  });

  testWidgets(
    'a board failure leaves the contact and its actual error visible',
    (tester) async {
      final host = HostConnection.test(
        id: 'desktop',
        label: 'Desktop',
        snapshot: {
          'roles': [
            {'id': _role, 'name': 'Visible contact'},
          ],
        },
        command: (_, _) async => throw const CommandFailure(
          'unavailable',
          detail: 'Board storage unavailable',
        ),
      );
      final owner = AppSession.test(hosts: [host]);
      await _show(tester, owner, const BotsPage());
      expect(find.text('Board storage unavailable'), findsOneWidget);
      expect(find.text('Visible contact'), findsOneWidget);
      await _close(tester, owner);
    },
  );

  testWidgets(
    'a routed group shows all its desktop tasks and no other contact’s tasks',
    (tester) async {
      const group = {'id': 'g', 'name': 'Group'};
      const conversation = {
        'id': 'origin',
        'association': {
          'namespace': 'sailry-code',
          'kind': 'squad_desk',
          'id': 'g',
        },
        'roles': {'team': group},
      };
      final desktop = HostConnection.test(
        id: 'desktop',
        label: 'Desktop',
        snapshot: {
          'teams': [group],
        },
        command: (_, data) async {
          expect(data!['action'], 'command_center_list');
          return _result({
            'items': [
              for (var i = 1; i <= 12; i++)
                {'id': i, 'session': 'origin', 'title': 'Item $i'},
              {
                'id': 13,
                'source_group': 'team:g',
                'title': 'Dispatched by group',
              },
              {
                'id': 14,
                'target': 'team:g',
                'title': 'Assigned to group',
                'status': 'done',
                'needs_owner_review': true,
              },
              {'id': 15, 'target': 'team:other', 'title': 'Unrelated task'},
            ],
          });
        },
      );
      final worker = HostConnection.test(
        id: 'desktop/worker',
        label: 'Worker',
        command: (_, _) async => fail('Queried the executor'),
      );
      final owner = AppSession.test(hosts: [desktop, worker]);
      await _show(
        tester,
        owner,
        Builder(
          builder: (context) => Scaffold(
            appBar: AppBar(
              actions: buildBotConversationActions(
                context,
                worker,
                conversation,
              ),
            ),
          ),
        ),
      );
      await tester.tap(find.byKey(const ValueKey('bot-conversation-tasks')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      expect(find.byKey(const ValueKey('bot-task-item-13')), findsOneWidget);
      expect(find.byKey(const ValueKey('bot-task-item-14')), findsOneWidget);
      expect(find.byKey(const ValueKey('bot-task-item-15')), findsNothing);
      await tester.tap(find.text('Review'));
      await tester.pump();
      expect(find.byKey(const ValueKey('bot-task-item-14')), findsOneWidget);
      expect(find.byKey(const ValueKey('bot-task-item-13')), findsNothing);
      await _close(tester, owner);
    },
  );

  testWidgets('a legacy report cannot clear checks on the same revision', (
    tester,
  ) async {
    final host = HostConnection.test(
      id: 'desktop',
      label: 'Desktop',
      command: (_, _) async => _result({..._item, 'owner_action': 'confirm'}),
    );
    final owner = AppSession.test(hosts: [host]);
    await _show(
      tester,
      owner,
      BotTaskDetailPage(
        host: host,
        itemId: 17,
        initialItem: {
          ..._item,
          'acceptance': {'state': 'running', 'can_recheck': true},
        },
      ),
    );
    expect(find.text('Running delivery checks'), findsOneWidget);
    expect(find.byKey(const ValueKey('task-detail-accept')), findsNothing);
    expect(find.byKey(const ValueKey('task-detail-recheck')), findsNothing);
    await _close(tester, owner);
  });

  testWidgets('an unchanged pending check reuses only the same permissions', (
    tester,
  ) async {
    var reads = 0;
    final host = HostConnection.test(
      id: 'desktop',
      label: 'Desktop',
      command: (_, _) async => _result({
        ..._item,
        'acceptance': {'state': 'pending', 'can_recheck': ++reads <= 2},
      }),
    );
    final owner = AppSession.test(hosts: [host]);
    await _show(tester, owner, BotTaskDetailPage(host: host, itemId: 17));
    const retry = ValueKey('task-detail-recheck');
    final first = cachedTaskReport(host, 17);
    expect(first, isNotNull);
    await tester.pump(const Duration(seconds: 3));
    expect(reads, 2);
    expect(cachedTaskReport(host, 17), same(first));
    expect(find.byKey(retry), findsOneWidget);
    await tester.pump(const Duration(seconds: 3));
    await tester.pump();
    expect(reads, 3);
    expect(find.byKey(retry), findsNothing);
    await tester.pumpWidget(const SizedBox.shrink());
    await tester.pump(const Duration(seconds: 6));
    expect(reads, 3);
    await owner.close();
    owner.dispose();
  });

  testWidgets(
    'a retry runs the live delivery checks and refreshes until passed',
    (tester) async {
      final calls = <String>[];
      Object? retryInput;
      var mutations = 0;
      final host = HostConnection.test(
        id: 'desktop',
        label: 'Desktop',
        command: (_, data) async {
          final action = data!['action'] as String;
          calls.add(action);
          if (action == 'card_recheck') {
            retryInput = data['input'];
            return _result({'id': 17, 'revision': 9});
          }
          final state = switch (calls.length) {
            1 => 'failed',
            3 => 'running',
            _ => 'passed',
          };
          return _result({
            ..._item,
            'owner': 'self',
            'revision': state == 'failed'
                ? 8
                : state == 'running'
                ? 9
                : 10,
            'owner_action': 'confirm',
            'acceptance': {
              'state': state,
              if (state == 'failed') ...{
                'can_recheck': true,
                'detail': 'Check 2 failed',
              },
            },
          });
        },
      );
      final owner = AppSession.test(hosts: [host]);
      await _show(
        tester,
        owner,
        BotTaskDetailPage(host: host, itemId: 17, onMutated: () => mutations++),
      );
      const accept = ValueKey('task-detail-accept');
      const retry = ValueKey('task-detail-recheck');
      expect(find.byKey(accept), findsNothing);
      expect(find.text('Check 2 failed'), findsOneWidget);
      await tester.tap(find.byKey(retry));
      await tester.pump();
      expect(calls, ['task_report', 'card_recheck', 'task_report']);
      expect(retryInput, {'item': 17, 'revision': 8});
      expect(mutations, 1);
      expect(find.byKey(accept), findsNothing);
      expect(find.byKey(retry), findsNothing);
      expect(find.text('Running delivery checks'), findsOneWidget);
      tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
      await tester.pump(const Duration(seconds: 6));
      expect(calls.length, 3);
      tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
      await tester.pump(const Duration(seconds: 3));
      await tester.pump();
      expect(find.text('Delivery checks passed'), findsOneWidget);
      expect(find.byKey(accept), findsOneWidget);
      await tester.pump(const Duration(seconds: 6));
      expect(calls, [
        'task_report',
        'card_recheck',
        'task_report',
        'task_report',
      ]);
      await _close(tester, owner);
    },
  );

  for (final (action, button, command) in [
    ('confirm', 'accept', 'card_accept'),
    ('merge', 'accept', 'task_merge_worktree'),
    ('confirm', 'return', 'card_return'),
  ]) {
    testWidgets('$action $button uses the loaded report revision', (
      tester,
    ) async {
      final calls = <String>[];
      var done = false;
      final host = HostConnection.test(
        id: 'desktop',
        label: 'Desktop',
        command: (_, data) async {
          final request = data!['action'] as String;
          calls.add(request);
          if (request == 'task_report') {
            expect(data['read_only'], true);
            expect(data['input'], {'item': 17});
            return _result({
              ..._item,
              'owner_action': action,
              if (done) ...{'status': 'done', 'revision': 9},
            });
          }
          expect(request, command);
          expect(data['input'], {
            'item': 17,
            'revision': 8,
            if (command == 'card_return') 'note': 'Add coverage',
          });
          done = true;
          return _result(
            command == 'task_merge_worktree'
                ? {
                    'merged': true,
                    'worktree_removed': false,
                    'item': {'id': 17, 'revision': 9},
                  }
                : {'id': 17, 'revision': 9},
          );
        },
      );
      final owner = AppSession.test(hosts: [host]);
      await _show(
        tester,
        owner,
        BotTaskDetailPage(
          host: host,
          itemId: 17,
          initialItem: {..._item, 'revision': 1},
        ),
      );
      expect(calls, ['task_report']);
      await tester.tap(find.byKey(ValueKey('task-detail-$button')));
      await tester.pump();
      if (button == 'return') {
        await tester.pump(const Duration(milliseconds: 350));
        await tester.enterText(
          find.byKey(const ValueKey('task-return-note-input')),
          ' Add coverage ',
        );
        await tester.tap(find.byKey(const ValueKey('task-return-submit')));
      }
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 350));
      expect(calls, ['task_report', command, 'task_report']);
      expect(find.byKey(const ValueKey('task-detail-accept')), findsNothing);
      if (action == 'merge') {
        expect(find.text('Merged and kept the worktree'), findsOneWidget);
      }
      await _close(tester, owner);
    });
  }

  for (final dismiss in [false, true]) {
    testWidgets(
      'late delivery ${dismiss ? 'dismiss' : 'accept'} never reopens the finished task',
      (tester) async {
        final calls = <String>[];
        var pending = true;
        final host = HostConnection.test(
          id: 'desktop',
          label: 'Desktop',
          command: (_, data) async {
            final action = data!['action'] as String;
            calls.add(action);
            if (action == 'task_report') {
              return _result({
                ..._item,
                // A stale instruction from the original delivery.
                'owner_action': 'merge',
                'status': 'done',
                'acceptance_criteria': ['Verify redelivery'],
                if (pending) 'pending_delivery': 'New result awaiting review',
              });
            }
            expect(
              action,
              dismiss ? 'card_dismiss_late_delivery' : 'card_accept',
            );
            expect(data['input'], {'item': 17, 'revision': 8});
            pending = false;
            return _result({'id': 17, 'status': 'done', 'revision': 9});
          },
        );
        final owner = AppSession.test(hosts: [host]);
        await _show(
          tester,
          owner,
          BotTaskDetailPage(
            host: host,
            itemId: 17,
            initialItem: {
              ..._item,
              'revision': 1,
              'acceptance_criteria': ['Wrong cached criterion'],
            },
          ),
        );
        expect(find.text('Verify redelivery'), findsOneWidget);
        expect(find.text('Wrong cached criterion'), findsNothing);
        expect(find.byKey(const ValueKey('task-detail-return')), findsNothing);
        await tester.tap(
          find.byKey(
            ValueKey(dismiss ? 'task-detail-dismiss' : 'task-detail-accept'),
          ),
        );
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 350));
        expect(calls, [
          'task_report',
          dismiss ? 'card_dismiss_late_delivery' : 'card_accept',
          'task_report',
        ]);
        expect(find.byKey(const ValueKey('task-detail-accept')), findsNothing);
        expect(find.byKey(const ValueKey('task-detail-dismiss')), findsNothing);
        await _close(tester, owner);
      },
    );
  }
  testWidgets(
    'a rejected merge shows the error and reloads without accepting',
    (tester) async {
      final calls = <String>[];
      final host = HostConnection.test(
        id: 'desktop',
        label: 'Desktop',
        command: (_, raw) async {
          final action = raw!['action'] as String;
          calls.add(action);
          if (action == 'task_report') {
            return _result({
              ..._item,
              'owner_action': 'merge',
              if (calls.length > 1) 'revision': 9,
            });
          }
          expect(raw['input'], {'item': 17, 'revision': 8});
          throw const CommandFailure(
            'revision_conflict',
            detail: 'The delivery has changed',
          );
        },
      );
      final owner = AppSession.test(hosts: [host]);
      await _show(tester, owner, BotTaskDetailPage(host: host, itemId: 17));
      await tester.tap(find.byKey(const ValueKey('task-detail-accept')));
      await tester.pump();
      expect(calls, ['task_report', 'task_merge_worktree', 'task_report']);
      expect(find.text('The delivery has changed'), findsOneWidget);
      await _close(tester, owner);
    },
  );

  testWidgets('reply opens the owning contact without accepting the task', (
    tester,
  ) async {
    final calls = <String>[];
    final host = HostConnection.test(
      id: 'desktop',
      label: 'Desktop',
      snapshot: {
        'roles': [
          {'id': _role, 'name': 'Owner'},
        ],
      },
      command: (_, data) async {
        calls.add(data!['action'] as String);
        return _result({..._item, 'owner_action': 'reply'});
      },
    );
    final owner = AppSession.test(hosts: [host]);
    await _show(tester, owner, BotTaskDetailPage(host: host, itemId: 17));
    expect(find.byKey(const ValueKey('task-detail-return')), findsNothing);
    expect(find.byKey(const ValueKey('task-detail-accept')), findsNothing);
    await tester.tap(find.byKey(const ValueKey('task-detail-reply')));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));
    final draft = tester.widget<NewConversationPage>(
      find.byType(NewConversationPage),
    );
    expect(draft.initialRole?['id'], _role);
    expect(draft.host, same(host));
    expect(calls, ['task_report']);
    await _close(tester, owner);
  });

  for (final (description, override) in <(String, Map<String, dynamic>)>[
    ('pre-review', {'needs_owner_review': false}),
    ('unknown action', {'owner_action': 'other'}),
    ('missing revision', {'revision': null}),
    (
      'read-only failed check',
      {
        'acceptance': {'state': 'failed'},
      },
    ),
    (
      'pending check',
      {
        'acceptance': {'state': 'pending'},
      },
    ),
    (
      'blocked merge',
      {
        'owner_action': 'merge',
        'acceptance': {'state': 'blocked'},
      },
    ),
  ]) {
    testWidgets('an in-review $description has no mutation controls', (
      tester,
    ) async {
      final host = HostConnection.test(
        id: 'desktop',
        label: 'Desktop',
        command: (_, data) async {
          expect(data!['action'], 'task_report');
          return _result({..._item, 'owner_action': 'confirm', ...override});
        },
      );
      final owner = AppSession.test(hosts: [host]);
      await _show(tester, owner, BotTaskDetailPage(host: host, itemId: 17));
      expect(find.byKey(const ValueKey('task-detail-accept')), findsNothing);
      expect(find.byKey(const ValueKey('task-detail-return')), findsNothing);
      expect(find.byKey(const ValueKey('task-detail-recheck')), findsNothing);
      await _close(tester, owner);
    });
  }

  testWidgets('a denied report hides stale data and shows its failure', (
    tester,
  ) async {
    final host = HostConnection.test(
      id: 'desktop',
      label: 'Desktop',
      command: (_, _) async {
        throw const CommandFailure('permission_denied');
      },
    );
    final owner = AppSession.test(hosts: [host]);
    await _show(
      tester,
      owner,
      BotTaskDetailPage(
        host: host,
        itemId: 17,
        initialItem: {..._item, 'delivery': 'stale'},
      ),
    );
    expect(find.text(tr('failureDenied')), findsOneWidget);
    expect(find.text('stale', findRichText: true), findsNothing);
    expect(find.byKey(const ValueKey('task-detail-accept')), findsNothing);
    await _close(tester, owner);
  });
}
