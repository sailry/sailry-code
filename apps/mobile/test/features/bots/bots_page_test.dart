import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sailry_bridge/api/connection.dart';
import 'package:sailry_code_mobile/assembly/code.dart';
import 'package:sailry_code_mobile/features/bots/assistant_board.dart';
import 'package:sailry_code_mobile/features/bots/bots_l10n.dart';
import 'package:sailry_code_mobile/features/bots/bots_page.dart';
import 'package:sailry_code_mobile/features/bots/task_detail_page.dart';
import 'package:sailry_mobile/app.dart';
import 'package:sailry_mobile/runtime/json.dart';
import 'package:sailry_mobile/runtime/query_cache.dart';
import 'package:sailry_mobile/runtime/session.dart';
import 'package:sailry_mobile/ui/package_assets.dart';

class _DiskBackedQueryCache extends QueryCache {
  _DiskBackedQueryCache([Map<String, String>? backing])
    : disk = backing ?? <String, String>{};

  final Map<String, String> disk;

  @override
  void put(String key, Object value, {String? raw, int? size}) {
    super.put(key, value, raw: raw, size: size);
    if (raw != null) disk[key] = raw;
  }

  @override
  Future<T?> read<T extends Object>(
    String key,
    T Function(String raw) decode,
  ) async {
    final mem = peek<T>(key);
    if (mem != null) return mem;
    final raw = disk[key];
    if (raw == null) return null;
    final decoded = decode(raw);
    super.put(key, decoded, size: raw.length);
    return decoded;
  }

  @override
  Future<void> removeScope(String prefix) async {
    disk.removeWhere((key, _) => key.startsWith(prefix));
    await super.removeScope(prefix);
  }
}

Map<String, dynamic> _moduleResult(Map<String, dynamic> output) => {
  'kind': 'native_module_result',
  'data': {'output': output},
};

class _Revoked extends Fake implements Connection {
  final updates = _RevokedUpdates();
  @override
  Future<Updates> watch() async => updates;
  @override
  Future<void> close() async {}
  @override
  void dispose() {}
}

class _RevokedUpdates extends Fake implements Updates {
  bool first = true;
  final stopped = Completer<String>();
  @override
  Future<String> next() {
    if (first) {
      first = false;
      return Future.value(
        '{"connected":false,"error":{"code":"permission_denied"}}',
      );
    }
    return stopped.future;
  }

  @override
  Future<void> close() async {
    if (!stopped.isCompleted) stopped.complete('{}');
  }

  @override
  void dispose() {}
}

void main() {
  test('a delayed board cannot overwrite a post-review refresh', () async {
    final delayed = Completer<Map<String, dynamic>>();
    final started = Completer<void>();
    final cache = _DiskBackedQueryCache();
    var calls = 0;
    final host = HostConnection.test(
      id: 'desktop',
      label: 'Desktop',
      command: (_, _) async {
        if (++calls == 1) {
          started.complete();
          return delayed.future;
        }
        return _moduleResult({'items': [], 'version': 'new'});
      },
    )..cache = cache;
    addTearDown(host.dispose);
    addTearDown(cache.close);
    final before = loadAssistantBoardItems(host);
    await started.future;
    invalidateAssistantBoardCache(host);
    expect(await loadAssistantBoardItems(host), isEmpty);
    delayed.complete(
      _moduleResult({
        'version': 'old',
        'items': [
          {'id': 1, 'status': 'in_review'},
        ],
      }),
    );
    await expectLater(before, throwsA(isA<CommandFailure>()));
    expect(calls, 2);
    expect(cachedAssistantBoardItems(host), isEmpty);
    expect(cache.disk.values.single, contains('"version":"new"'));
  });

  test('invalidating task 1 preserves 10 and 11 across restart', () async {
    final cache = _DiskBackedQueryCache();
    final host = HostConnection.test(
      id: 'desktop',
      label: 'Desktop',
      command: (_, raw) async => _moduleResult({'id': raw!['input']['item']}),
    )..cache = cache;
    for (final id in [1, 10, 11]) {
      await readTaskReport(host, {'item': id});
    }
    invalidateTaskReportCache(host, 1);
    expect(cachedTaskReport(host, 1), isNull);
    expect(cachedTaskReport(host, 10), isNotNull);
    expect(cache.disk.length, 2);
    host.dispose();
    await cache.close();
    final cold = HostConnection.test(
      id: 'desktop',
      label: 'Desktop',
      connected: false,
    )..cache = _DiskBackedQueryCache(cache.disk);
    addTearDown(cold.dispose);
    addTearDown(cold.cache!.close);
    expect(await restoreTaskReport(cold, 1), isNull);
    for (final id in [10, 11]) {
      expect((await restoreTaskReport(cold, id))?['id'], id);
    }
  });

  testWidgets(
    'revocation retires reports and pending requests, unlike a network outage',
    (tester) async {
      final cache = _DiskBackedQueryCache();
      final delayed = Completer<Map<String, dynamic>>();
      final host = HostConnection.test(
        id: 'desktop',
        label: 'Desktop',
        snapshot: {'sessions': []},
        connection: _Revoked(),
        command: (_, raw) async {
          if (raw!['action'] == 'command_center_list') {
            return _moduleResult({
              'items': [
                {'id': 7, 'title': 'Private task'},
              ],
            });
          }
          if (raw['input']['item'] == 8) return delayed.future;
          return _moduleResult({'id': 7, 'title': 'Private task'});
        },
      )..cache = cache;
      final session = AppSession.test(hosts: [host]);
      await loadAssistantBoardItems(host);
      await tester.pumpWidget(
        SessionScope(
          session: session,
          child: MaterialApp(home: BotTaskDetailPage(host: host, itemId: 7)),
        ),
      );
      await tester.pumpAndSettle();
      final pending = readTaskReport(host, {'item': 8});
      host.connected = false;
      host.notifyListeners();
      await tester.pumpAndSettle();
      expect(find.text('Private task'), findsOneWidget);
      expect(cachedTaskReport(host, 7), isNotNull);
      final watch = host.watch();
      await tester.pumpAndSettle();
      expect(find.text('Private task'), findsNothing);
      expect(cachedTaskReport(host, 7), isNull);
      expect(cachedAssistantBoardItems(host), isNull);
      expect(cache.disk, isEmpty);
      host.error = null;
      host.connected = true;
      host.notifyListeners();
      delayed.complete(_moduleResult({'id': 8, 'title': 'Older request'}));
      await expectLater(pending, throwsA(isA<CommandFailure>()));
      expect(cachedTaskReport(host, 8), isNull);
      expect(cache.disk.keys.where((key) => key.endsWith('/8/')), isEmpty);
      await tester.pumpWidget(const SizedBox.shrink());
      await session.close();
      await watch;
      session.dispose();
      await cache.close();
    },
  );

  test('Code demo reviews use the displayed task revision', () async {
    final session = AppSession.test(createDemo: codeAssembly.createDemo);
    addTearDown(() async {
      await session.close();
      session.dispose();
    });
    final desktop = await session.pairPin('888888');
    Future<Map<String, dynamic>> action(
      String name,
      Map<String, dynamic> input,
    ) async {
      final result = await desktop.command('call_native_module', {
        'module': 'tasks',
        'scope': 'profile',
        'action': name,
        'input': input,
      });
      return object(object(result['data'])['output']);
    }

    final report = await action('task_report', {'item': 17});
    expect(report['owner_action'], 'confirm');
    expect(report['needs_owner_review'], isTrue);
    final decision = {'item': 17, 'revision': report['revision']};
    await action('card_return', {
      ...decision,
      'note': 'Revise the focus order.',
    });
    await expectLater(
      action('card_accept', decision),
      throwsA(isA<CommandFailure>()),
    );
    final returned = await action('task_report', {'item': 17});
    expect(returned['status'], 'in_progress');
    expect(returned['needs_owner_review'], isFalse);
    expect(returned['revision'], (report['revision'] as int) + 1);
  });

  testWidgets(
    'Bots page renders demo Bots/Groups, 5 tabs, pending task detail, and Bot settings',
    (tester) async {
      Future<void> settle() async {
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 350));
      }

      final session = AppSession.test(
        createDemo: codeAssembly.createDemo,
        initialize: () async => fail('Demo opened the native Client'),
      );
      await session.pairPin('888888');
      final assets = PackageAssetBundle('sailry_mobile');

      await tester.pumpWidget(
        SailryApp(assembly: codeAssembly, assets: assets, session: session),
      );
      await settle();

      // Default tab is Bots with 4 tabs: Bots, 会话, 设备, 设置.
      expect(find.byKey(const ValueKey('tab-bots')), findsOneWidget);
      expect(find.byKey(const ValueKey('tab-chat')), findsOneWidget);
      expect(find.byKey(const ValueKey('tab-hosts')), findsOneWidget);
      expect(find.byKey(const ValueKey('tab-settings')), findsOneWidget);
      expect(find.byKey(const ValueKey('tab-projects')), findsNothing);

      // Inline search box sits above the 5 tabs (全部 / 待处理 / 未读 / 群组 / Bots).
      final searchFinder = find.byKey(const ValueKey('bots-search-input'));
      final tabFinder = find.byKey(const ValueKey('bots-filter-all'));
      expect(searchFinder, findsOneWidget);
      expect(tabFinder, findsOneWidget);
      expect(find.byKey(const ValueKey('bots-filter-pending')), findsOneWidget);
      expect(find.byKey(const ValueKey('bots-filter-unread')), findsOneWidget);
      expect(find.byKey(const ValueKey('bots-filter-groups')), findsOneWidget);
      expect(find.byKey(const ValueKey('bots-filter-bots')), findsOneWidget);
      expect(find.byKey(const ValueKey('host-status-bar')), findsNothing);
      expect(
        tester.getTopLeft(searchFinder).dy,
        lessThan(tester.getTopLeft(tabFinder).dy),
      );

      // Demo mode populates 开发群组, 全栈工程师, 通用助手, 代码审查官 + pending strip.
      expect(find.text('开发群组'), findsOneWidget);
      expect(find.text('全栈工程师'), findsOneWidget);
      expect(find.byKey(const ValueKey('bots-pending-strip')), findsOneWidget);

      // Typing a query filters the list and shows clear button.
      await tester.enterText(searchFinder, 'nonexistent-bot-xyz');
      await settle();
      expect(find.byKey(const ValueKey('bots-search-clear')), findsOneWidget);
      await tester.tap(find.byKey(const ValueKey('bots-search-clear')));
      await settle();

      // Tapping pending strip opens pending sheet with #T-17 -> opens Task Detail.
      await tester.tap(find.byKey(const ValueKey('bots-pending-strip')));
      await settle();
      expect(find.byKey(const ValueKey('pending-task-17')), findsOneWidget);
      await tester.tap(find.byKey(const ValueKey('pending-task-17')));
      await settle();
      expect(find.byKey(const ValueKey('task-detail-accept')), findsOneWidget);
      expect(find.byKey(const ValueKey('task-detail-return')), findsOneWidget);

      // Return to Bots page and open 开发群组 conversation.
      Navigator.of(
        tester.element(find.byKey(const ValueKey('task-detail-accept'))),
      ).pop();
      await tester.pump(const Duration(milliseconds: 500));
      await settle();
      await tester.tap(find.text('开发群组').first);
      await settle();

      // Bot conversation has top-right Tasks button and Bot-specific settings
      // that show the demo's current Ask setting and supported desk choices.
      expect(
        find.byKey(const ValueKey('bot-conversation-tasks')),
        findsOneWidget,
      );
      await tester.tap(find.byKey(const ValueKey('conversation-settings')));
      await settle();
      expect(
        find.byKey(const ValueKey('bot-conversation-settings')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('bot-settings-permission')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('bot-settings-permission-smart')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('bot-settings-permission-full')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('bot-settings-permission-ask')),
        findsOneWidget,
      );

      await tester.pumpWidget(const SizedBox.shrink());
      await session.close();
      session.dispose();
    },
  );

  testWidgets(
    'persisted board SWR restores offline and handles unchanged version on reconnect',
    (tester) async {
      final disk = <String, String>{};
      final firstCache = _DiskBackedQueryCache(disk);
      final seededHost = HostConnection.test(
        id: 'desktop',
        label: 'Desktop',
        command: (_, raw) async {
          expect(raw!['action'], 'command_center_list');
          expect(raw['input'], {'summary_only': true});
          return _moduleResult({
            'version': 'ver-abc-1',
            'items': [
              {
                'id': 42,
                'revision': 3,
                'title': 'Ship SWR cache',
                'status': 'in_review',
                'delivery': 'Ready for approval',
              },
            ],
          });
        },
      )..cache = firstCache;
      final seeded = await loadAssistantBoardItems(seededHost);
      expect(seeded, hasLength(1));
      expect(
        disk['${seededHost.cacheScope}metadata/assistant_board_v1'],
        isNotNull,
      );
      seededHost.dispose();
      await firstCache.close();

      // Simulate cold launch with a fresh HostConnection + empty memory cache,
      // initially offline while disk still holds the persisted board.
      final calls = <Map<String, dynamic>>[];
      final coldCache = _DiskBackedQueryCache(disk);
      final coldHost = HostConnection.test(
        id: 'desktop',
        label: 'Desktop',
        connected: false,
        command: (_, raw) async {
          expect(raw!['action'], 'command_center_list');
          final input = Map<String, dynamic>.from(
            raw['input'] as Map<String, dynamic>,
          );
          calls.add(input);
          if (input['since_version'] == 'ver-abc-1') {
            return _moduleResult({'unchanged': true, 'version': 'ver-abc-1'});
          }
          return _moduleResult({
            'version': 'ver-abc-2',
            'items': [
              {
                'id': 42,
                'revision': 4,
                'title': 'Updated title',
                'status': 'in_review',
              },
            ],
          });
        },
      )..cache = coldCache;

      final session = AppSession.test(hosts: [coldHost]);
      await tester.pumpWidget(
        SessionScope(
          session: session,
          child: DefaultAssetBundle(
            bundle: PackageAssetBundle('sailry_mobile'),
            child: const MaterialApp(home: BotsPage()),
          ),
        ),
      );
      await tester.pump();
      await tester.pump();

      // Offline cold launch renders persisted reminder immediately with zero RPCs.
      expect(calls, isEmpty);
      expect(find.byKey(const ValueKey('bots-pending-strip')), findsOneWidget);
      expect(find.textContaining('#T-42 Ship SWR cache'), findsOneWidget);

      // Reconnecting must NOT wipe cached items and negotiates since_version.
      coldHost.connected = true;
      session.notifyListeners();
      await tester.pump();
      expect(find.textContaining('#T-42 Ship SWR cache'), findsOneWidget);
      await tester.pump();
      expect(calls, [
        {'summary_only': true, 'since_version': 'ver-abc-1'},
      ]);
      expect(find.textContaining('#T-42 Ship SWR cache'), findsOneWidget);

      // Invalidating board cache drops persisted version so next read fetches fresh.
      invalidateAssistantBoardCache(coldHost);
      final refreshed = await loadAssistantBoardItems(coldHost);
      expect(calls.last, {'summary_only': true});
      expect(refreshed.single['title'], 'Updated title');

      await tester.pumpWidget(const SizedBox.shrink());
      await session.close();
      session.dispose();
      await coldCache.close();
    },
  );

  testWidgets(
    'cached task_report restores offline and survives transient refresh errors',
    (tester) async {
      final disk = <String, String>{};
      final firstCache = _DiskBackedQueryCache(disk);
      final seededHost = HostConnection.test(
        id: 'desktop',
        label: 'Desktop',
        command: (_, raw) async {
          expect(raw!['action'], 'task_report');
          return _moduleResult({
            'id': 42,
            'revision': 5,
            'title': 'Verify SWR detail',
            'status': 'in_review',
            'needs_owner_review': true,
            'owner_action': 'confirm',
            'delivery': 'Cached delivery body',
          });
        },
      )..cache = firstCache;

      final liveReport = await readTaskReport(seededHost, {'item': 42});
      expect(liveReport?['delivery'], 'Cached delivery body');
      expect(
        disk['${seededHost.cacheScope}detail/assistant_task_report/42/'],
        isNotNull,
      );
      seededHost.dispose();
      await firstCache.close();

      // 1. Offline cold launch renders cached report without desktopOffline error,
      // and keeps review buttons hidden while offline.
      final offlineCache = _DiskBackedQueryCache(disk);
      var requests = 0;
      final offlineHost = HostConnection.test(
        id: 'desktop',
        label: 'Desktop',
        connected: false,
        command: (_, _) async {
          requests++;
          return _moduleResult({
            ...liveReport!,
            'title': 'Updated on desktop',
            'revision': 6,
          });
        },
      )..cache = offlineCache;
      final offlineSession = AppSession.test(hosts: [offlineHost]);

      await tester.pumpWidget(
        SessionScope(
          session: offlineSession,
          child: DefaultAssetBundle(
            bundle: PackageAssetBundle('sailry_mobile'),
            child: MaterialApp(
              home: BotTaskDetailPage(host: offlineHost, itemId: 42),
            ),
          ),
        ),
      );
      await tester.pump();
      await tester.pump();

      expect(find.text('Verify SWR detail'), findsOneWidget);
      expect(
        find.text('Cached delivery body', findRichText: true),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('task-detail-accept')), findsNothing);
      expect(requests, 0);
      offlineHost.connected = true;
      offlineHost.notifyListeners();
      await tester.pumpAndSettle();
      expect(requests, 1);
      expect(find.text('Updated on desktop'), findsOneWidget);
      expect(find.byKey(const ValueKey('task-detail-accept')), findsOneWidget);

      await tester.pumpWidget(const SizedBox.shrink());
      await offlineSession.close();
      offlineSession.dispose();
      await offlineCache.close();

      // 2. Transient refresh failure preserves cached report instead of wiping it.
      final flakyCache = _DiskBackedQueryCache(disk);
      final flakyHost = HostConnection.test(
        id: 'desktop',
        label: 'Desktop',
        command: (_, _) async => throw const CommandFailure('unavailable'),
      )..cache = flakyCache;
      final flakySession = AppSession.test(hosts: [flakyHost]);

      await tester.pumpWidget(
        SessionScope(
          session: flakySession,
          child: DefaultAssetBundle(
            bundle: PackageAssetBundle('sailry_mobile'),
            child: MaterialApp(
              home: BotTaskDetailPage(host: flakyHost, itemId: 42),
            ),
          ),
        ),
      );
      await tester.pump();
      await tester.pump();

      expect(find.text('Updated on desktop'), findsOneWidget);
      expect(
        find.text('Cached delivery body', findRichText: true),
        findsOneWidget,
      );

      await tester.pumpWidget(const SizedBox.shrink());
      await flakySession.close();
      flakySession.dispose();
      await flakyCache.close();
    },
  );

  testWidgets(
    'BotsPage freezes host updates while covered by a pushed route and resumes once uncovered',
    (tester) async {
      final requests = <Map<String, dynamic>>[];
      final host = HostConnection.test(
        id: 'desktop',
        label: 'Desktop',
        snapshot: {
          'roles': [
            {'id': 'bot-1', 'name': 'Alpha Bot'},
          ],
          'teams': const [],
          'sessions': const [],
        },
        command: (_, raw) async {
          if (raw?['action'] == 'command_center_list') {
            requests.add(raw!['input'] as Map<String, dynamic>);
            if (requests.length == 1) {
              return _moduleResult({'version': 'v1', 'items': const []});
            }
            return _moduleResult({
              'version': 'v2',
              'items': [
                {'id': 7, 'title': 'Desktop delivery', 'status': 'in_review'},
              ],
            });
          }
          return {'data': {}};
        },
      );
      final session = AppSession.test(hosts: [host]);
      final navigator = GlobalKey<NavigatorState>();
      await tester.pumpWidget(
        SessionScope(
          session: session,
          child: DefaultAssetBundle(
            bundle: PackageAssetBundle('sailry_mobile'),
            child: MaterialApp(navigatorKey: navigator, home: const BotsPage()),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('Alpha Bot'), findsOneWidget);

      // Push an opaque route over BotsPage (simulating entering a conversation).
      unawaited(
        navigator.currentState!.push<void>(
          MaterialPageRoute<void>(
            builder: (_) => const Scaffold(body: Text('Chat')),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('Chat'), findsOneWidget);

      // Update host roles while BotsPage is covered: offstage BotsPage keeps
      // its cached tree until the covering route finishes popping.
      host.snapshot = {
        'roles': [
          {'id': 'bot-1', 'name': 'Renamed Bot'},
        ],
        'teams': const [],
        'sessions': const [],
      };
      host.notifyListeners();
      await tester.pump();
      expect(find.text('Renamed Bot', skipOffstage: false), findsNothing);
      expect(find.text('Alpha Bot', skipOffstage: false), findsOneWidget);
      expect(requests, hasLength(1));

      // Returning to BotsPage refreshes it once the pop transition completes.
      navigator.currentState!.pop();
      await tester.pumpAndSettle();
      expect(find.text('Renamed Bot'), findsOneWidget);
      expect(requests, hasLength(2));
      expect(requests.last['since_version'], 'v1');
      expect(find.textContaining('Desktop delivery'), findsOneWidget);

      await tester.pumpWidget(const SizedBox.shrink());
      await session.close();
      session.dispose();
    },
  );

  test(
    'task report in-memory cache evicts oldest entries past its LRU bound',
    () async {
      final host = HostConnection.test(
        id: 'desktop',
        label: 'Desktop',
        command: (_, raw) async {
          final id = raw!['input']['item'] as int;
          return _moduleResult({
            'id': id,
            'title': 'Task $id',
            'status': 'done',
          });
        },
      );
      for (var id = 1; id <= 40; id++) {
        await readTaskReport(host, {'item': id});
      }
      expect(cachedTaskReport(host, 1), isNull);
      expect(cachedTaskReport(host, 8), isNull);
      expect(cachedTaskReport(host, 9)?['title'], 'Task 9');
      expect(cachedTaskReport(host, 40)?['title'], 'Task 40');
      host.dispose();
    },
  );

  test(
    'BotsL10n resolves Simplified, Traditional, and default English copy',
    () {
      final zh = BotsL10n.fromLocale(const Locale('zh'));
      final zhHansTw = BotsL10n.fromLocale(
        const Locale.fromSubtags(
          languageCode: 'zh',
          scriptCode: 'Hans',
          countryCode: 'TW',
        ),
      );
      final zhHant = BotsL10n.fromLocale(
        const Locale.fromSubtags(languageCode: 'zh', scriptCode: 'Hant'),
      );
      final zhTw = BotsL10n.fromLocale(const Locale('zh', 'TW'));
      final zhHk = BotsL10n.fromLocale(const Locale('zh', 'HK'));
      final en = BotsL10n.fromLocale(const Locale('en'));

      expect(zh.locale, BotsLocale.zhHans);
      expect(zhHansTw.locale, BotsLocale.zhHans);
      expect(zhHant.locale, BotsLocale.zhHant);
      expect(zhTw.locale, BotsLocale.zhHant);
      expect(zhHk.locale, BotsLocale.zhHant);
      expect(en.locale, BotsLocale.en);

      expect(zh.configureBot, '配置助手');
      expect(zh.configureGroup, '配置群组');
      expect(zh.memberCount(3), '3 位成员');
      expect(zh.generalAssistantSubtitle, '统筹任务与群组协作');

      expect(zhHant.configureBot, '設定助手');
      expect(zhHant.configureGroup, '設定群組');
      expect(zhHant.memberCount(3), '3 位成員');
      expect(zhHant.generalAssistantSubtitle, '統籌任務與群組協作');

      expect(en.configureBot, 'Configure Bot');
      expect(en.configureGroup, 'Configure group');
      expect(en.memberCount(3), '3 members');
      expect(en.generalAssistantSubtitle, 'Tasks and group coordination');
      expect(en.emptyBotsOrGroups, 'No Bots or groups yet, tap + to create');
    },
  );
}
