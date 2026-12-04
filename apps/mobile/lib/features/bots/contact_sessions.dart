import 'package:flutter/widgets.dart';
import 'package:sailry_mobile/features/conversations/live/create.dart';
import 'package:sailry_mobile/features/conversations/live/linked_page.dart';
import 'package:sailry_mobile/features/conversations/live/presentation.dart';
import 'package:sailry_mobile/features/conversations/live/recency.dart';
import 'package:sailry_mobile/l10n/strings.dart';
import 'package:sailry_mobile/runtime/json.dart';
import 'package:sailry_mobile/runtime/session.dart';
import 'package:sailry_mobile/ui/kit.dart';
import 'package:sailry_mobile/ui/toast.dart';

import 'bots_l10n.dart';

const assistantNamespace = 'sailry-code';
const botDeskAssociationKind = 'bot_desk';
const squadDeskAssociationKind = 'squad_desk';

bool isHiddenCodeSession(Map<String, dynamic> session) {
  final association = object(session['association']);
  if (association['namespace'] == assistantNamespace &&
      const {
        'owner_pre_review',
        'owner_approval',
      }.contains(association['kind'])) {
    return true;
  }
  final silent =
      session['silent'] == true || object(session['config'])['silent'] == true;
  if (!silent) return false;
  // Project task sessions created by Bot/Board dispatch set `config.silent` to
  // suppress duplicate OS notifications while staying visible in both Desktop
  // and Mobile project session lists.
  return session['project'] == null || association.isNotEmpty;
}

/// Identifies a Sailry Code Bot DM, Group chat, or default Sailry assistant
/// desk session (as opposed to a project session or temporary chat).
/// Matches Desktop's `isSailryGroupChat` / `deskRecipient`: temporary chats
/// created without a project have no Sailry Code desk association and stay
/// visible in the main "会话" tab.
bool isBotOrGroupSession(Map<String, dynamic> session) {
  if (session['project'] != null || !ordinarySession(session)) return false;
  final assoc = object(session['association']);
  if (assoc['namespace'] != assistantNamespace) return false;
  final kind = text(assoc['kind']);
  return kind == botDeskAssociationKind ||
      kind == squadDeskAssociationKind ||
      kind == 'group_chat' ||
      kind == 'assistant' ||
      kind == 'bot';
}

/// Filters sessions hidden from the main "会话" tab (internal silent/review
/// sessions plus Bot/Group desk sessions that live on the Bots tab).
bool isHiddenFromChatTab(Map<String, dynamic> session) =>
    isHiddenCodeSession(session) || isBotOrGroupSession(session);

List<Map<String, dynamic>> _teamMembersFor(
  HostConnection host,
  Map<String, dynamic> team,
) {
  final byId = {
    for (final role in objects(host.snapshot['roles'])) text(role['id']): role,
  };
  final raw = team['members'];
  if (raw is! List) return const [];
  return [for (final id in raw) ?byId[text(id)]];
}

/// Resolves a task owner/assignee string (`role:<id>`, `team:<id>`, `self`,
/// `sailry`) into a human-readable display name, avatar identity, and members.
({
  String name,
  Map<String, dynamic>? identity,
  bool isGroup,
  List<Map<String, dynamic>> members,
})
resolveContactOwner(
  HostConnection host,
  String rawOwner, {
  required BotsL10n l10n,
}) {
  final trimmed = rawOwner.trim();
  if (trimmed.isEmpty || trimmed == 'self' || trimmed == 'sailry') {
    return (
      name: 'Sailry',
      identity: const {
        'id': 'sailry',
        'appearance': {'icon': 'ow-sailry'},
      },
      isGroup: false,
      members: const [],
    );
  }
  if (trimmed.startsWith('role:')) {
    final id = trimmed.substring(5);
    final role = objects(
      host.snapshot['roles'],
    ).where((r) => text(r['id']) == id).firstOrNull;
    if (role != null) {
      return (
        name: text(role['name'], 'Bot'),
        identity: role,
        isGroup: false,
        members: const [],
      );
    }
    return (
      name: l10n.removedBot,
      identity: null,
      isGroup: false,
      members: const [],
    );
  }
  if (trimmed.startsWith('team:')) {
    final id = trimmed.substring(5);
    final team = objects(
      host.snapshot['teams'],
    ).where((t) => text(t['id']) == id).firstOrNull;
    if (team != null) {
      return (
        name: text(team['name'], l10n.groupFallbackName),
        identity: team,
        isGroup: true,
        members: _teamMembersFor(host, team),
      );
    }
    return (
      name: l10n.removedGroup,
      identity: null,
      isGroup: true,
      members: const [],
    );
  }
  final role = objects(
    host.snapshot['roles'],
  ).where((r) => text(r['id']) == trimmed).firstOrNull;
  if (role != null) {
    return (
      name: text(role['name'], 'Bot'),
      identity: role,
      isGroup: false,
      members: const [],
    );
  }
  final team = objects(
    host.snapshot['teams'],
  ).where((t) => text(t['id']) == trimmed).firstOrNull;
  if (team != null) {
    return (
      name: text(team['name'], l10n.groupFallbackName),
      identity: team,
      isGroup: true,
      members: _teamMembersFor(host, team),
    );
  }
  return (name: trimmed, identity: null, isGroup: false, members: const []);
}

Map<String, dynamic> _association(String directory, String id) => {
  'namespace': assistantNamespace,
  'kind': switch (directory) {
    'role' => botDeskAssociationKind,
    'team' => squadDeskAssociationKind,
    _ => 'group_chat',
  },
  'id': id,
  if (directory.isNotEmpty) 'directory': directory,
};

Map<String, Map<String, dynamic>> contactSessions(HostConnection host) {
  final matches = <String, Map<String, dynamic>>{};
  final desks = <String>{};
  for (final session in objects(host.snapshot['sessions'])) {
    if (session['project'] != null ||
        session['archived'] == true ||
        !ordinarySession(session) ||
        isHiddenCodeSession(session)) {
      continue;
    }
    final association = object(session['association']);
    String? key;
    final canonical = association.isNotEmpty;
    if (canonical) {
      if (association['namespace'] != assistantNamespace) continue;
      final id = text(association['id']);
      if (id.isEmpty) continue;
      key = switch (association['kind']) {
        botDeskAssociationKind => 'role:$id',
        squadDeskAssociationKind => 'team:$id',
        'group_chat' || 'assistant' when id == 'sailry' => 'sailry',
        _ => null,
      };
    } else {
      final roster = object(session['roles']);
      if (roster['team'] != null) {
        final id = text(object(roster['team'])['id']);
        if (id.isNotEmpty) key = 'team:$id';
      } else if (roster['execution'] != 'model') {
        final id = text(objects(roster['profiles']).singleOrNull?['id']);
        if (id.isNotEmpty) key = 'role:$id';
      }
    }
    if (key == null || !canonical && desks.contains(key)) continue;
    final existing = matches[key];
    if (existing != null && (!canonical || desks.contains(key))) {
      final time = runTime(session);
      final previous = runTime(existing);
      if (time == null || previous != null && !time.isAfter(previous)) {
        continue;
      }
    }
    matches[key] = session;
    if (canonical) desks.add(key);
  }
  return matches;
}

Future<void> openContactById(
  BuildContext context,
  HostConnection desktop,
  String id, {
  String? directory,
}) async {
  final sessions = contactSessions(desktop);
  if (directory == null && (id == 'sailry' || id == 'bot')) {
    return openBotConversation(context, desktop, session: sessions['sailry']);
  }
  for (final kind in [
    if (directory != null) directory else ...['role', 'team'],
  ]) {
    final contact = objects(
      desktop.snapshot[kind == 'role' ? 'roles' : 'teams'],
    ).where((entry) => entry['id'] == id).firstOrNull;
    if (contact == null) continue;
    return openBotConversation(
      context,
      desktop,
      role: kind == 'role' ? contact : null,
      team: kind == 'team' ? contact : null,
      session: sessions['$kind:$id'],
    );
  }
  showToast(context, context.tr('noResults'));
}

Future<void> openBotConversation(
  BuildContext context,
  HostConnection host, {
  Map<String, dynamic>? role,
  Map<String, dynamic>? team,
  Map<String, dynamic>? session,
}) async {
  // Ignore duplicate taps once this route is already covered by a pushed route.
  if (ModalRoute.of(context)?.isCurrent == false) return;
  final draft = NewConversationPage(
    host: host,
    initialRole: role,
    initialTeam: team,
    initialAssociation: role != null
        ? _association('role', text(role['id']))
        : team != null
        ? _association('team', text(team['id']))
        : _association('', 'sailry'),
  );
  if (session != null && session['state'] != 'removed') {
    await pushPage<void>(
      context,
      LinkedConversationPage(host: host, session: session, draft: draft),
    );
  } else if (host.connected) {
    await pushPage<void>(context, draft);
  } else {
    showToast(context, context.tr('desktopOffline'));
  }
}
