import 'package:flutter/material.dart';
import 'package:sailry_mobile/content/links.dart';
import 'package:sailry_mobile/content/markdown.dart';
import 'package:sailry_mobile/features/conversations/live/linked_page.dart';
import 'package:sailry_mobile/features/conversations/live/links.dart';
import 'package:sailry_mobile/features/resources/contributions.dart';
import 'package:sailry_mobile/l10n/strings.dart';
import 'package:sailry_mobile/runtime/json.dart';
import 'package:sailry_mobile/runtime/session.dart';
import 'package:sailry_mobile/ui/kit.dart';
import 'package:sailry_mobile/ui/toast.dart';

import '../bots/assistant_board.dart';
import '../bots/contact_sessions.dart';
import '../bots/bots_l10n.dart';

const taskReportLinks = ProjectResourceFeature(
  links: [
    ProjectLinkContribution.scheme(
      'sailry-bot',
      _openBot,
      normalize: _legacyBotLink,
      allowOfflineOrigin: true,
    ),
    ProjectLinkContribution.scheme(
      'sailry-inbox',
      _openFeedback,
      allowOfflineOrigin: true,
    ),
    ProjectLinkContribution.scheme(
      'sailry-task',
      _openTask,
      allowOfflineOrigin: true,
    ),
    ProjectLinkContribution.scheme(
      'sailry-session',
      _openProcess,
      allowOfflineOrigin: true,
    ),
  ],
);

final _uuid = RegExp(r'^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$');
final _number = RegExp(r'^[1-9][0-9]{0,18}$');

bool _validId(String? value) =>
    value != null &&
    value != '00000000-0000-0000-0000-000000000000' &&
    _uuid.hasMatch(value);

final _oldBotAddress = RegExp(
  r'^sailry-bot://(role|team):([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})$',
  caseSensitive: false,
);

Uri? _legacyBotLink(String source) {
  final match = _oldBotAddress.firstMatch(source);
  return match == null
      ? null
      : Uri(
          scheme: 'sailry-bot',
          host: match[1]!,
          pathSegments: [match[2]!.toLowerCase()],
        );
}

String? _identifier(Uri? uri, {String? prefix}) {
  if (uri == null || uri.authority != uri.host || uri.hasQuery) return null;
  final String value;
  if (uri.host.isNotEmpty && uri.path.isEmpty && !uri.hasFragment) {
    value = uri.host;
  } else if (uri.host.isEmpty && uri.path.isEmpty && uri.hasFragment) {
    value = uri.fragment;
  } else if (!uri.hasAuthority && !uri.hasFragment) {
    value = uri.path;
  } else {
    return null;
  }
  final id = value.toLowerCase();
  return prefix != null && id.startsWith(prefix)
      ? id.substring(prefix.length)
      : id;
}

HostConnection? _desktop(BuildContext context, ProjectResourceLink link) {
  final directory = AppSession.of(context);
  final desktop = directory.host(link.host.entryId);
  if (desktop == null ||
      directory.isRemovingHost(desktop) ||
      !identical(directory.host(link.host.id), link.host) ||
      directory.isRemovingHost(link.host)) {
    showToast(context, context.tr('hostRemoved'));
    return null;
  }
  if (!desktop.connected) {
    showToast(context, context.tr('desktopOffline'));
    return null;
  }
  return desktop;
}

Future<void> _openBot(BuildContext context, ProjectResourceLink link) async {
  final uri = link.uri!;
  String? kind;
  String? id;
  if (!uri.hasQuery &&
      !uri.hasFragment &&
      uri.authority == uri.host &&
      const {'role', 'team'}.contains(uri.host) &&
      uri.pathSegments.length == 1) {
    kind = uri.host;
    id = uri.pathSegments.single.toLowerCase();
  } else {
    id = _identifier(uri);
    if (id != null && (id.startsWith('role:') || id.startsWith('team:'))) {
      kind = id.substring(0, 4);
      id = id.substring(5);
    }
  }
  final assistant = kind == null && (id == 'sailry' || id == 'bot');
  if (!assistant && !_validId(id)) {
    showToast(context, context.tr('fileLinkUnavailable'));
    return;
  }
  final desktop = _desktop(context, link);
  if (desktop == null) return;
  await openContactById(context, desktop, id!, directory: kind);
}

Future<void> _openFeedback(
  BuildContext context,
  ProjectResourceLink link,
) async {
  final token = _identifier(link.uri, prefix: 'i-');
  final id = token != null && _number.hasMatch(token)
      ? int.tryParse(token)
      : null;
  if (id == null) {
    showToast(context, context.tr('fileLinkUnavailable'));
    return;
  }
  final desktop = _desktop(context, link);
  if (desktop == null) return;
  final Map<String, dynamic> detail;
  try {
    detail = await readAssistantData(desktop, 'inbox_detail', {'id': id});
  } on CommandFailure catch (error) {
    if (context.mounted && identical(_desktop(context, link), desktop)) {
      showToast(
        context,
        error.code == 'not_found'
            ? context.tr('noResults')
            : assistantFailureText(error, context.tr),
      );
    }
    return;
  }
  if (!context.mounted || !identical(_desktop(context, link), desktop)) return;
  final inbox = detail['inbox'] is Map ? object(detail['inbox']) : null;
  final triage = detail['triage'] is Map ? object(detail['triage']) : null;
  final item =
      inbox?['item'] ??
      (triage?['status'] == 'dismissed' ? null : triage?['card_id']);
  if (item is int && item > 0) {
    final report = await readTaskReport(desktop, {'item': item});
    if (!context.mounted || !identical(_desktop(context, link), desktop)) {
      return;
    }
    if (report != null) {
      await pushPage<void>(context, _TaskReportPage(desktop, report));
      return;
    }
  }
  if (inbox?['session'] case final String session
      when session.isNotEmpty &&
          (inbox?['kind'] != 'approval' || inbox?['state'] == 'open')) {
    // An inbox session without a task belongs to the board's desktop.
    await _openSessionID(context, link, desktop, session, defaultHost: desktop);
    return;
  }
  if (triage != null) {
    final external = parseContentLink(text(object(triage['ref'])['url']));
    if (external != null && isWebContentLink(external)) {
      await ConversationLinks(desktop, '').openUri(context, external);
      return;
    }
  }
  if (context.mounted) showToast(context, context.tr('noResults'));
}

Future<void> _openTask(BuildContext context, ProjectResourceLink link) async {
  final id = _identifier(link.uri, prefix: 't-');
  final item = id != null && _number.hasMatch(id) ? int.tryParse(id) : null;
  if (item == null && !_validId(id)) {
    showToast(context, context.tr('fileLinkUnavailable'));
    return;
  }
  final desktop = _desktop(context, link);
  if (desktop == null) return;
  final report = await readTaskReport(
    desktop,
    item != null ? {'item': item} : {'work': id},
  );
  if (!context.mounted || !identical(_desktop(context, link), desktop)) return;
  if (report == null) {
    if (item == null) {
      await _openSessionID(context, link, desktop, id!);
    } else {
      showToast(context, context.tr('noResults'));
    }
    return;
  }
  await pushPage<void>(context, _TaskReportPage(desktop, report));
}

Future<void> _openProcess(
  BuildContext context,
  ProjectResourceLink link,
) async {
  final uri = link.uri!;
  final id =
      uri.hasAuthority && uri.authority == uri.host && uri.host.isNotEmpty
      ? uri.host.toLowerCase()
      : _identifier(uri);
  if (!_validId(id)) {
    showToast(context, context.tr('fileLinkUnavailable'));
    return;
  }
  final desktop = _desktop(context, link);
  if (desktop != null) await _openSessionID(context, link, desktop, id!);
}

Future<void> _openSessionID(
  BuildContext context,
  ProjectResourceLink link,
  HostConnection desktop,
  String id, {
  HostConnection? defaultHost,
}) async {
  final report = await readTaskReport(desktop, {'session': id});
  if (!context.mounted || !identical(_desktop(context, link), desktop)) return;
  if (report != null) {
    await openReportSession(context, desktop, report);
  } else {
    final host = defaultHost ?? link.host;
    final worktree = identical(host, link.host) ? link.worktree : null;
    final tree = objects(
      host.snapshot['worktrees'],
    ).where((t) => t['id'] == worktree).firstOrNull;
    await openLinkedConversation(
      context,
      host,
      id,
      project: tree?['project'] as String?,
      worktree: worktree,
    );
  }
}

HostConnection? reportExecutor(
  AppSession directory,
  HostConnection desktop,
  Map<String, dynamic> report,
) {
  final raw = report['execution_node'];
  if (raw == null) return desktop;
  final node = nodeIdHex(raw);
  if (node == null) return null;
  return node == desktop.nodeId
      ? desktop
      : directory.host('${desktop.id}/$node');
}

ConversationLinks taskReportConversationLinks(
  AppSession? directory,
  HostConnection desktop,
  Map<String, dynamic>? report,
) {
  final executor = directory == null || report == null
      ? null
      : reportExecutor(directory, desktop, report);
  return ConversationLinks(
    executor ?? desktop,
    executor == null ? '' : text(report?['worktree']),
  );
}

Future<void> openReportSession(
  BuildContext context,
  HostConnection desktop,
  Map<String, dynamic> report,
) async {
  final directory = AppSession.of(context);
  final host = reportExecutor(directory, desktop, report);
  if (host == null) {
    showToast(context, context.tr('hostRemoved'));
    return;
  }
  await openLinkedConversation(
    context,
    host,
    report['session'] as String?,
    project: report['project'] as String?,
    worktree: report['worktree'] as String?,
  );
}

class _TaskReportPage extends StatelessWidget {
  _TaskReportPage(this.desktop, this.report)
    : access = assistantAccess(desktop);
  final HostConnection desktop;
  final Map<String, dynamic> report;
  final Object? access;

  @override
  Widget build(BuildContext context) {
    final directory = AppSession.of(context);
    final removed =
        access == null ||
        access != assistantAccess(desktop) ||
        !identical(directory.host(desktop.id), desktop) ||
        directory.isRemovingHost(desktop);
    if (removed || !desktop.connected) {
      return PageFrame(
        title: context.tr('tasks'),
        failure: FailureState(
          message: context.tr(removed ? 'hostRemoved' : 'desktopOffline'),
        ),
      );
    }
    final links = taskReportConversationLinks(directory, desktop, report);
    final sections = objects(report['sections']);
    final summary = taskReportSummary(report);
    final check = object(report['acceptance']);
    final checkLabel = BotsL10n.of(
      context,
    ).deliveryCheckStatus(text(check['state']));
    final status = switch (report['status']) {
      'todo' => 'waiting',
      'in_progress' => 'running',
      'in_review' => 'review',
      'done' => 'completed',
      'failed' => 'conversationFailedStatus',
      'cancelled' => 'backgroundCancelled',
      _ => null,
    };
    return PageFrame(
      title: '#${report['id']} ${text(report['title'])}',
      subtitle: status == null ? null : Text(context.tr(status)),
      actions: [
        if (text(report['session']).isNotEmpty)
          RoundButton(
            icon: 'chat',
            tooltip: context.tr('chat'),
            onPressed: () => openReportSession(context, desktop, report),
          ),
      ],
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        spacing: 12,
        children: [
          if (checkLabel != null) Text(checkLabel),
          if ((check['state'] == 'failed' || check['state'] == 'blocked') &&
              text(check['detail']).isNotEmpty &&
              check['detail'] != report['owner_ask'])
            Text(text(check['detail'])),
          if (text(report['owner_ask']).isNotEmpty)
            Text(text(report['owner_ask'])),
          if (text(report['failure']).isNotEmpty) Text(text(report['failure'])),
          if (report['acceptance_criteria'] case final List criteria
              when criteria.whereType<String>().any(
                (v) => v.trim().isNotEmpty,
              )) ...[
            Text(BotsL10n.of(context).acceptanceCriteriaHeading),
            for (final line in criteria.whereType<String>())
              if (line.trim().isNotEmpty) Text('• $line'),
          ],
          if (text(report['pending_delivery']).trim().isNotEmpty) ...[
            Text(BotsL10n.of(context).pendingDelivery),
            MarkdownContent(
              text(report['pending_delivery']),
              onOpenLink: links.openUri,
            ),
          ],
          if (sections.isEmpty && summary != null)
            MarkdownContent(summary, onOpenLink: links.openUri),
          for (final section in sections) ...[
            if (text(section['title']).isNotEmpty)
              Text(
                text(section['title']),
                style: Theme.of(context).textTheme.titleMedium,
              ),
            MarkdownContent(
              text(section['content']),
              onOpenLink: links.openUri,
            ),
          ],
        ],
      ),
    );
  }
}
