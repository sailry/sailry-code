import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sailry_code_mobile/assembly/code.dart';
import 'package:sailry_code_mobile/features/resources/files/contribution.dart';
import 'package:sailry_code_mobile/features/resources/git/contribution.dart';
import 'package:sailry_code_mobile/features/resources/task_reports.dart';
import 'package:sailry_mobile/app.dart';
import 'package:sailry_mobile/assembly/pages.dart';
import 'package:sailry_mobile/features/conversations/live/draft_settings.dart';
import 'package:sailry_mobile/features/conversations/live/team.dart';
import 'package:sailry_mobile/features/resources/ports_contribution.dart';
import 'package:sailry_code_mobile/features/terminal/project_resource.dart';
import 'package:sailry_mobile/l10n/strings.dart';
import 'package:sailry_mobile/runtime/json.dart';
import 'package:sailry_mobile/runtime/session.dart';
import 'package:sailry_mobile/shell/assembly.dart';
import 'package:sailry_mobile/ui/identity_avatar.dart';
import 'package:sailry_mobile/ui/package_assets.dart';

void main() {
  test('Code keeps its root routes and project resources in order', () {
    expect(codeAssembly.displayName, 'Sailry Code');
    expect(codeAssembly.defaultRoute, botsRoute);
    expect(codeAssembly.pages.map((page) => page.id), [
      botsRoute,
      chatRoute,
      hostsRoute,
      settingsRoute,
    ]);
    expect(codeAssembly.resources, [
      gitResource,
      filesResource,
      terminalResource,
      portsResource,
      taskReportLinks,
    ]);
  });

  test(
    'isHiddenCodeSession filters internal pre-review and silent sessions',
    () {
      expect(
        isHiddenCodeSession({
          'association': {
            'namespace': 'sailry-code',
            'kind': 'owner_pre_review',
            'id': 'team:1',
          },
        }),
        isTrue,
      );
      expect(
        isHiddenCodeSession({
          'association': {
            'namespace': 'sailry-code',
            'kind': 'owner_approval',
            'id': 'team:1',
          },
        }),
        isTrue,
      );
      expect(isHiddenCodeSession({'silent': true}), isTrue);
      expect(
        isHiddenCodeSession({
          'project': 'project-1',
          'config': {'silent': true},
        }),
        isFalse,
      );
      expect(
        isHiddenFromChatTab({
          'project': 'project-1',
          'config': {'silent': true},
        }),
        isFalse,
      );
      expect(
        isHiddenCodeSession({
          'project': 'project-1',
          'association': {
            'namespace': 'sailry-code',
            'kind': 'bot_desk',
            'id': 'role-1',
          },
          'config': {'silent': true},
        }),
        isTrue,
      );
      expect(
        isHiddenCodeSession({
          'association': {
            'namespace': 'sailry-code',
            'kind': 'squad_desk',
            'id': 'team-1',
          },
        }),
        isFalse,
      );
    },
  );

  test('groupChatAssociation maps coordinator-less and led groups alike', () {
    final associate = codeAssembly.groupChatAssociation!;
    expect(associate(const {'id': 'team-1'}), {
      'namespace': 'sailry-code',
      'kind': 'squad_desk',
      'id': 'team-1',
      'directory': 'team',
    });
    expect(associate(const {'id': 'team-2', 'lead': ''}), {
      'namespace': 'sailry-code',
      'kind': 'squad_desk',
      'id': 'team-2',
      'directory': 'team',
    });
    expect(associate(const {'id': 'team-3', 'lead': 'role-1'}), {
      'namespace': 'sailry-code',
      'kind': 'squad_desk',
      'id': 'team-3',
      'directory': 'team',
    });
    expect(associate(const {'id': ''}), isNull);
    expect(associate(const {}), isNull);
  });

  testWidgets(
    'a saved Sailry portrait loads its original card from the Harness package',
    (tester) async {
      final assets = PackageAssetBundle('sailry_mobile');
      final session = AppSession.test(
        initialize: () async => fail('Opened native Client'),
      );
      final assembly = MobileAssembly(
        defaultRoute: chatRoute,
        legacyBotPortraits: codeAssembly.legacyBotPortraits,
        pages: [
          MobilePage(
            id: chatRoute,
            icon: 'chat',
            label: 'chat',
            build: (_) => const IdentityAvatar(
              fallback: 'bot',
              identity: {
                'id': 'saved-role',
                'appearance': {'icon': 'ow-sailry'},
              },
            ),
          ),
        ],
      );
      await tester.pumpWidget(
        SailryApp(assembly: assembly, assets: assets, session: session),
      );
      await tester.pumpAndSettle();
      final avatar = find.byType(IdentityAvatar);
      final image = tester.widget<Image>(
        find.descendant(of: avatar, matching: find.byType(Image)),
      );
      final portrait = image.image as ExactAssetImage;
      const card = 'assets/icons/ow-bear-red-panda.png';
      expect(portrait.assetName, card);
      expect(portrait.bundle, same(assets));
      final packaged = await rootBundle.load('packages/sailry_mobile/$card');
      final rendered = await portrait.bundle!.load(card);
      expect(
        Uint8List.sublistView(rendered),
        orderedEquals(Uint8List.sublistView(packaged)),
      );
      expect((rendered.getUint32(16), rendered.getUint32(20)), (512, 512));
      expect(tester.takeException(), isNull);
      await tester.pumpWidget(const SizedBox.shrink());
      await session.close();
      session.dispose();
    },
  );

  testWidgets('Code owns developer choices in the unchanged common draft', (
    tester,
  ) async {
    final session = AppSession.test(
      initialize: () async => fail('Demo opened the native Client'),
    );
    await session.pairPin('888888');
    final host = session.selectedHost!;
    final projects = objects(host.snapshot['projects']);
    final project = projects.first;
    final worktrees = objects(
      host.snapshot['worktrees'],
    ).where((worktree) => worktree['project'] == project['id']).toList();
    Map<String, dynamic>? changed;
    final assembly = MobileAssembly(
      defaultRoute: chatRoute,
      resources: codeAssembly.resources,
      draftWorkspace: codeAssembly.draftWorkspace,
      conversationConfiguration: codeAssembly.conversationConfiguration,
      pages: [
        MobilePage(
          id: chatRoute,
          icon: 'chat',
          label: 'chat',
          build: (_) => SingleChildScrollView(
            child: DraftSettings(
              host: host,
              projects: projects,
              worktrees: worktrees,
              project: project,
              worktree: worktrees.first,
              providers: const [],
              config: const {'mode': 'code', 'permission': 'ask'},
              team: TeamChoices(
                listenable: session,
                read: () => const SessionTeam({}, []),
                onTeam: (_) async {},
                onMember: (_, _) async {},
              ),
              onProject: (_) {},
              onWorktree: (_) {},
              onConfig: (config) => changed = config,
            ),
          ),
        ),
      ],
    );
    await tester.pumpWidget(
      SailryApp(
        assembly: assembly,
        session: session,
        assets: PackageAssetBundle('sailry_mobile'),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('draft-project')), findsOneWidget);
    expect(find.byKey(const ValueKey('draft-worktree')), findsOneWidget);
    expect(
      find.byKey(const ValueKey('configuration-permission')),
      findsOneWidget,
    );
    final mode = find.byKey(const ValueKey('configuration-mode'));
    expect(mode, findsOneWidget);
    final label = tester.element(mode).tr('conversationPlan');
    await tester.ensureVisible(mode);
    await tester.tap(mode);
    await tester.pumpAndSettle();
    await tester.tap(find.text(label));
    await tester.pumpAndSettle();
    expect(changed, {'mode': 'plan', 'permission': 'ask'});
    expect(tester.takeException(), isNull);
    await tester.pumpWidget(const SizedBox.shrink());
    await session.close();
    session.dispose();
  });
}
