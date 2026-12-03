import 'package:flutter/widgets.dart';
import 'package:sailry_mobile/assembly/pages.dart';
import 'package:sailry_mobile/features/conversations/tasks_page.dart';
import 'package:sailry_mobile/features/resources/contributions.dart';
import 'package:sailry_mobile/features/resources/hosts_page.dart';
import 'package:sailry_mobile/features/resources/ports_contribution.dart';
import 'package:sailry_mobile/features/resources/projects_page.dart';
import 'package:sailry_mobile/features/terminal/project_resource.dart';
import 'package:sailry_mobile/features/updates/service.dart';
import 'package:sailry_mobile/shell/assembly.dart';

import '../features/bots/bot_conversation.dart';
import '../features/bots/bots_page.dart';
import '../features/bots/contact_sessions.dart';
import '../features/conversations/live/draft_workspace.dart';
import '../features/conversations/live/mode_picker.dart';
import '../features/resources/files/contribution.dart';
import '../features/resources/git/contribution.dart';
import '../features/resources/task_reports.dart';
import 'demo.dart';

export '../features/bots/contact_sessions.dart'
    show isBotOrGroupSession, isHiddenCodeSession, isHiddenFromChatTab;

const codeReleaseRepository = 'sailry/sailry-code';
const codeMobileTagPrefix = 'mobile-v';
const botsRoute = 'bots';

final botsPage = MobilePage(
  id: botsRoute,
  icon: 'bot',
  label: 'Bots',
  build: (_) => const BotsPage(),
);

final codeTasksPage = MobilePage(
  id: chatRoute,
  icon: 'chat',
  label: 'chat',
  build: (page) {
    final browse = page.arguments as TaskBrowse?;
    return TasksPage(
      key: page.launchKey,
      initialFilter: browse?.filter ?? 'all',
      sessionsOnly: browse?.sessionsOnly ?? false,
      titleKey: 'chat',
      showHostStatus: false,
    );
  },
);

final codeHostsPage = MobilePage(
  id: hostsRoute,
  icon: 'server',
  label: 'hosts',
  build: (page) => HostsPage(
    onBrowseTasks: page.hasPage(chatRoute)
        ? (browse) => page.openTab(chatRoute, arguments: browse)
        : null,
    projectList: (host) => ProjectsPage(host: host),
  ),
);

final codePages = List<MobilePage>.unmodifiable([
  botsPage,
  codeTasksPage,
  codeHostsPage,
  settingsPage,
]);

final codeAssembly = MobileAssembly(
  displayName: 'Sailry Code',
  createDemo: CodeDemoConnection.new,
  legacyBotPortraits: const {'ow-sailry': 'ow-bear-red-panda'},
  pages: codePages,
  defaultRoute: botsRoute,
  resources: const [
    gitResource,
    filesResource,
    terminalResource,
    portsResource,
    taskReportLinks,
  ],
  draftWorkspace: (workspace) =>
      DraftWorkspace(key: ObjectKey(workspace.host), workspace: workspace),
  conversationConfiguration: (configuration) => ModePicker(
    key: ObjectKey(configuration.host),
    configuration: configuration,
  ),
  conversationSettings: buildBotConversationSettings,
  conversationActions: buildBotConversationActions,
  groupChatAssociation: (team) {
    final id = team['id'];
    if (id is! String || id.isEmpty) {
      return null;
    }
    return {
      'namespace': 'sailry-code',
      'kind': 'squad_desk',
      'id': id,
      'directory': 'team',
    };
  },
  hideSession: isHiddenFromChatTab,
  createUpdates: () => AppUpdates(
    repository: codeReleaseRepository,
    tagPrefix: codeMobileTagPrefix,
    requireBuildNumber: true,
    maxPages: 10,
  ),
);
