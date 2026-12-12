import 'dart:async';

import 'package:flutter/material.dart';
import 'package:sailry_mobile/features/conversations/live/group_editor_sheet.dart';
import 'package:sailry_mobile/features/conversations/live/model_controls.dart';
import 'package:sailry_mobile/features/conversations/live/presentation.dart'
    show failureLabel;
import 'package:sailry_mobile/features/conversations/live/role_editor_sheet.dart';
import 'package:sailry_mobile/features/conversations/live/task.dart'
    show cleanPreviewMarkdown;
import 'package:sailry_mobile/features/conversations/live/team.dart';
import 'package:sailry_mobile/l10n/strings.dart';
import 'package:sailry_mobile/runtime/json.dart';
import 'package:sailry_mobile/runtime/session.dart';
import 'package:sailry_mobile/ui/identity_avatar.dart';
import 'package:sailry_mobile/ui/kit.dart';
import 'package:sailry_mobile/ui/list_group.dart';
import 'package:sailry_mobile/ui/theme.dart';
import 'package:sailry_mobile/ui/toast.dart';

import 'assistant_board.dart';
import 'bots_l10n.dart';
import 'contact_sessions.dart';
import 'task_detail_page.dart';

export 'contact_sessions.dart' show isBotOrGroupSession;

({
  bool isGroup,
  bool isAssistant,
  String name,
  String? contactKey,
  Map<String, dynamic>? role,
  Map<String, dynamic>? team,
  List<Map<String, dynamic>> members,
})
_resolveSessionContact(HostConnection? desktop, Map<String, dynamic> session) {
  final assoc = object(session['association']);
  final kind = text(assoc['kind']);
  final assocId = text(assoc['id']);
  final roles = objects(desktop?.snapshot['roles']);
  final teams = objects(desktop?.snapshot['teams']);
  final roleById = {for (final r in roles) text(r['id']): r};
  final sRoles = object(session['roles']);

  final teamId = kind == squadDeskAssociationKind
      ? assocId
      : text(object(sRoles['team'])['id']);
  if (teamId.isNotEmpty) {
    final team = teams.where((t) => text(t['id']) == teamId).firstOrNull;
    final memberIds = (team?['members'] as List? ?? const [])
        .whereType<String>()
        .toList();
    final members = memberIds.isNotEmpty
        ? [for (final id in memberIds) ?roleById[id]]
        : objects(sRoles['profiles']);
    return (
      isGroup: true,
      isAssistant: false,
      name: text(team?['name'], text(object(session['activity'])['title'])),
      contactKey: 'team:$teamId',
      role: null,
      team: team,
      members: members,
    );
  }

  final roleId = kind == botDeskAssociationKind
      ? assocId
      : (objects(sRoles['profiles']).length == 1
            ? text(objects(sRoles['profiles']).first['id'])
            : '');
  if (roleId.isNotEmpty) {
    final role = roles.where((r) => text(r['id']) == roleId).firstOrNull;
    return (
      isGroup: false,
      isAssistant: false,
      name: text(role?['name'], text(object(session['activity'])['title'])),
      contactKey: 'role:$roleId',
      role: role,
      team: null,
      members: const [],
    );
  }

  return (
    isGroup: false,
    isAssistant: true,
    name: text(object(session['activity'])['title'], 'Sailry'),
    contactKey: 'sailry',
    role: null,
    team: null,
    members: const [],
  );
}

HostConnection? _desktopFor(BuildContext context, HostConnection host) {
  final directory = context
      .getInheritedWidgetOfExactType<SessionScope>()
      ?.notifier;
  if (directory == null) return host.routed ? null : host;
  final desktop = directory.host(host.entryId);
  return desktop != null && !directory.isRemovingHost(desktop) ? desktop : null;
}

/// Top-right conversation actions for Bot / Group chats (replaces project
/// resources folder button with a Bot Tasks & Contact sheet trigger).
List<Widget> buildBotConversationActions(
  BuildContext context,
  HostConnection host,
  Map<String, dynamic> session,
) {
  if (!isBotOrGroupSession(session)) return const [];
  final desktop = _desktopFor(context, host);
  final l10n = BotsL10n.of(context);
  final actionStyle = IconButton.styleFrom(
    fixedSize: const Size.square(40),
    minimumSize: const Size.square(40),
    padding: EdgeInsets.zero,
    tapTargetSize: MaterialTapTargetSize.shrinkWrap,
  );
  return [
    IconButton(
      key: const ValueKey('bot-conversation-tasks'),
      style: actionStyle,
      icon: const AppIcon('task', size: 18),
      tooltip: l10n.tasksAndDetails,
      onPressed: desktop == null
          ? null
          : () => showAppSheet<void>(
              context,
              l10n.tasksAndDetails,
              child: taskSheetContent(
                desktop,
                _BotTasksSheet(host: desktop, session: session),
              ),
            ),
    ),
  ];
}

/// Desktop-aligned settings sheet for Bot DMs and Group chats (no project,
/// worktree, or code/plan mode pickers).
Widget? buildBotConversationSettings(
  BuildContext context,
  HostConnection host,
  Map<String, dynamic> session,
) {
  if (!isBotOrGroupSession(session)) return null;
  return _BotConversationSettingsSheet(host: host, session: session);
}

class _BotConversationSettingsSheet extends StatefulWidget {
  const _BotConversationSettingsSheet({
    required this.host,
    required this.session,
  });

  final HostConnection host;
  final Map<String, dynamic> session;

  @override
  State<_BotConversationSettingsSheet> createState() =>
      _BotConversationSettingsSheetState();
}

class _BotConversationSettingsSheetState
    extends State<_BotConversationSettingsSheet> {
  late Map<String, dynamic> _session = widget.session;
  bool _saving = false;

  @override
  void initState() {
    super.initState();
    widget.host.addListener(_syncFromHost);
  }

  @override
  void didUpdateWidget(covariant _BotConversationSettingsSheet oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (!identical(oldWidget.host, widget.host)) {
      oldWidget.host.removeListener(_syncFromHost);
      widget.host.addListener(_syncFromHost);
    }
  }

  @override
  void dispose() {
    widget.host.removeListener(_syncFromHost);
    super.dispose();
  }

  void _syncFromHost() {
    if (!mounted) return;
    final id = text(_session['id']);
    final latest = objects(
      widget.host.snapshot['sessions'],
    ).where((s) => text(s['id']) == id).firstOrNull;
    if (latest != null &&
        number(latest['revision']) >= number(_session['revision'])) {
      setState(() => _session = latest);
    }
  }

  List<Map<String, dynamic>> get _providers => widget.host.executableProviders
      .where((p) => objects(p['models']).isNotEmpty)
      .toList();

  Future<void> _saveConfig(Map<String, dynamic> changes) async {
    if (_saving || !widget.host.connected) return;
    // A model picker can outlive the configuration it opened with. Merge only
    // the chosen fields into the same snapshot that supplies the revision.
    final current = _session;
    setState(() => _saving = true);
    try {
      final response = await widget.host.command('set_session_config', {
        'session': current['id'],
        'expected_revision': current['revision'],
        'config': {...object(current['config']), ...changes},
      });
      _acceptSession(response);
    } catch (error) {
      if (mounted) {
        showToast(context, failureLabel(error, translate: context.tr));
      }
    } finally {
      if (mounted) setState(() => _saving = false);
    }
  }

  void _acceptSession(Map<String, dynamic> response) {
    final updated = object(response['data']);
    if (mounted &&
        updated['id'] == _session['id'] &&
        number(updated['revision']) >= number(_session['revision'])) {
      setState(() => _session = updated);
    }
  }

  Future<void> _saveMemberModel(
    String roleId,
    Map<String, dynamic>? model,
  ) async {
    if (_saving || !widget.host.connected) return;
    setState(() => _saving = true);
    try {
      final response = await widget.host.command(
        'set_session_member_model',
        memberCommand(
          text(_session['id']),
          number(_session['revision']).toInt(),
          roleId,
          model,
        ),
      );
      _acceptSession(response);
    } catch (error) {
      if (mounted) {
        showToast(context, failureLabel(error, translate: context.tr));
      }
    } finally {
      if (mounted) setState(() => _saving = false);
    }
  }

  String _modelDisplayLabel(
    BuildContext context,
    Map<String, dynamic>? model,
    String fallback,
  ) {
    final pid = text(model?['provider']);
    final mid = text(model?['model']);
    if (pid.isEmpty || mid.isEmpty) return fallback;
    final provider = _providers.where((p) => p['id'] == pid).firstOrNull;
    final def = objects(
      provider?['models'],
    ).where((m) => m['id'] == mid).firstOrNull;
    return text(def?['display_name'], mid);
  }

  Map<String, dynamic>? _modelDefinition(Map<String, dynamic>? selection) {
    final pid = text(selection?['provider']);
    final mid = text(selection?['model']);
    if (pid.isEmpty || mid.isEmpty) return null;
    final provider = _providers.where((p) => p['id'] == pid).firstOrNull;
    return objects(
      provider?['models'],
    ).where((m) => m['id'] == mid).firstOrNull;
  }

  Future<void> _pickModel({
    required Map<String, dynamic> current,
    String? inheritLabel,
    required Future<void> Function(Map<String, dynamic>? chosen) onChosen,
  }) async {
    final choice = await showAppSheet<Map<String, dynamic>>(
      context,
      context.tr('modelPicker'),
      scroll: false,
      child: ModelChoices(
        providers: _providers,
        selection: current,
        inheritLabel: inheritLabel,
        onApply: (updated) {
          if (!mounted) return;
          unawaited(onChosen(updated));
        },
      ),
    );
    if (choice == null || !mounted) return;
    if (text(choice['model']).isEmpty) {
      await onChosen(null);
    } else {
      await onChosen(choice);
    }
  }

  @override
  Widget build(BuildContext context) {
    final l10n = BotsL10n.of(context);
    final colors = Theme.of(context).colorScheme;
    final desktop = _desktopFor(context, widget.host);
    final contact = _resolveSessionContact(desktop, _session);
    final config = object(_session['config']);
    final kind = object(_session['association'])['kind'];
    final configurable =
        kind == botDeskAssociationKind || kind == squadDeskAssociationKind;
    final teamState = SessionTeam(
      _session,
      objects(widget.host.snapshot['teams']),
      catalog: objects(widget.host.snapshot['roles']),
      providers: _providers,
    );

    final canEditProfile =
        desktop != null &&
        desktop.connected &&
        (contact.role != null || contact.team != null);

    Future<void> openProfileEditor() async {
      if (desktop == null) return;
      final host = desktop;
      final providers = host.executableProviders
          .where((provider) => objects(provider['models']).isNotEmpty)
          .toList();
      if (contact.role != null) {
        await showAppSheet<bool>(
          context,
          l10n.configureBot,
          child: RoleEditorSheet(
            providers: providers,
            initial: contact.role,
            onSave: (payload, rev) =>
                host.command('put_role', putRoleCommand(payload, rev)),
            onDelete: (id, rev) =>
                host.command('remove_role', removeRoleCommand(id, rev)),
          ),
        );
      } else if (contact.team != null) {
        await showAppSheet<bool>(
          context,
          context.tr('groupChatEdit'),
          child: GroupEditorSheet(
            roles: objects(host.snapshot['roles']),
            providers: providers,
            initial: contact.team,
            onSave: (payload, rev) =>
                host.command('put_team', putTeamCommand(payload, rev)),
            onDelete: (id, rev) =>
                host.command('remove_team', removeTeamCommand(id, rev)),
          ),
        );
      }
    }

    final botSpeedOpts = modelSpeedOptions(_modelDefinition(config));
    final botActiveSpeed = text(object(config['features'])['speed']);

    return FormBody(
      key: const ValueKey('bot-conversation-settings'),
      children: [
        // Contact profile header — tappable directly to edit without redundant text label
        Surface(
          key: const ValueKey('bot-settings-edit-profile'),
          onTap: canEditProfile && !_saving ? openProfileEditor : null,
          child: Row(
            children: [
              if (contact.isGroup)
                SquadAvatar(
                  id: text(contact.team?['id']),
                  members: contact.members,
                  size: 42,
                  ringColor: colors.surfaceContainerLow,
                )
              else
                IdentityAvatar(
                  identity: contact.isAssistant
                      ? const {
                          'id': 'sailry',
                          'appearance': {'icon': 'ow-sailry'},
                        }
                      : contact.role,
                  fallback: 'bot',
                  size: 42,
                ),
              const SizedBox(width: 12),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      contact.name,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: TypeScale.body,
                        fontWeight: FontWeight.w600,
                        color: colors.onSurface,
                      ),
                    ),
                    const SizedBox(height: 2),
                    Text(
                      contact.isGroup
                          ? l10n.groupSummary(contact.members.length)
                          : l10n.botConversation,
                      style: TextStyle(
                        fontSize: TypeScale.caption,
                        color: colors.onSurfaceVariant,
                      ),
                    ),
                  ],
                ),
              ),
              if (canEditProfile)
                AppIcon('chevron', size: 16, color: colors.onSurfaceVariant),
            ],
          ),
        ),

        // Model selection: per-member models for Groups, single Bot model for Bot DM
        if (contact.isGroup && contact.members.isNotEmpty)
          ListGroup(
            title: l10n.memberModels,
            children: [
              for (final member in contact.members)
                Builder(
                  builder: (context) {
                    final roleId = text(member['id']);
                    final current = teamState.model(member);
                    final memberSpeed = text(
                      object(current?['features'])['speed'],
                    );
                    return ListGroupRow(
                      key: ValueKey('bot-settings-member-$roleId'),
                      leading: IdentityAvatar(
                        identity: member,
                        fallback: 'bot',
                        size: 32,
                      ),
                      title: text(member['name']),
                      subtitle: _modelDisplayLabel(
                        context,
                        current,
                        context.tr('groupChatInheritBotModel'),
                      ),
                      trailing: Row(
                        mainAxisSize: MainAxisSize.min,
                        spacing: 6,
                        children: [
                          if (memberSpeed.isNotEmpty && memberSpeed != 'off')
                            SpeedBoltIcon(speed: memberSpeed, size: 14),
                          AppIcon(
                            'chevron',
                            size: 14,
                            color: colors.onSurfaceVariant,
                          ),
                        ],
                      ),
                      onTap: _saving
                          ? null
                          : () => _pickModel(
                              current: current ?? const {},
                              inheritLabel: context.tr(
                                'groupChatInheritBotModel',
                              ),
                              onChosen: (chosen) {
                                if (chosen == null) {
                                  return _saveMemberModel(roleId, null);
                                }
                                final features = object(chosen['features']);
                                return _saveMemberModel(roleId, {
                                  'provider': chosen['provider'],
                                  'model': chosen['model'],
                                  'effort': chosen['effort'],
                                  if (features.isNotEmpty) 'features': features,
                                });
                              },
                            ),
                    );
                  },
                ),
            ],
          )
        else if (_providers.isNotEmpty)
          ListGroup(
            title: l10n.currentModel,
            children: [
              ListGroupRow(
                key: const ValueKey('bot-settings-model'),
                title: _modelDisplayLabel(
                  context,
                  config,
                  context.tr('conversationNoModel'),
                ),
                trailing: Row(
                  mainAxisSize: MainAxisSize.min,
                  spacing: 6,
                  children: [
                    if (botSpeedOpts.isNotEmpty)
                      SpeedBoltButton(
                        key: const ValueKey('bot-settings-speed'),
                        options: botSpeedOpts,
                        activeSpeed: botActiveSpeed,
                        enabled: !_saving && widget.host.connected,
                        onCycle: (nextSpeed) {
                          final next = Map<String, dynamic>.from(
                            object(object(_session['config'])['features']),
                          );
                          if (nextSpeed.isEmpty) {
                            next.remove('speed');
                          } else {
                            next['speed'] = nextSpeed;
                          }
                          unawaited(_saveConfig({'features': next}));
                        },
                      ),
                    AppIcon(
                      'chevron',
                      size: 14,
                      color: colors.onSurfaceVariant,
                    ),
                  ],
                ),
                onTap: _saving
                    ? null
                    : () => _pickModel(
                        current: config,
                        onChosen: (chosen) async {
                          if (chosen == null) return;
                          await _saveConfig({
                            'provider': chosen['provider'],
                            'credential': chosen['credential'],
                            'model': chosen['model'],
                            'effort': chosen['effort'] ?? 'default',
                            'features': object(chosen['features']),
                          });
                        },
                      ),
              ),
            ],
          ),

        // Restricted discussions are fixed to Ask. A desk can still carry
        // that value until its owner explicitly chooses Smart or Full.
        ListGroup(
          key: const ValueKey('bot-settings-permission'),
          title: context.tr('conversationPermission'),
          children: [
            if (!configurable || config['permission'] == 'ask')
              ListGroupRow(
                key: const ValueKey('bot-settings-permission-ask'),
                title: context.tr('conversationAsk'),
                subtitle: context.tr('conversationAskDescription'),
                selected: config['permission'] == 'ask',
              ),
            if (configurable) ...[
              ListGroupRow(
                key: const ValueKey('bot-settings-permission-smart'),
                title: l10n.smartPermissions,
                subtitle: l10n.smartPermissionsSubtitle,
                selected: config['permission'] == 'smart',
                onTap: _saving || !widget.host.connected
                    ? null
                    : () => _saveConfig({'permission': 'smart'}),
              ),
              ListGroupRow(
                key: const ValueKey('bot-settings-permission-full'),
                title: context.tr('conversationFull'),
                subtitle: context.tr('conversationFullDescription'),
                color: SailryTheme.statusColor(context, StatusTone.warning),
                selected: config['permission'] == 'full',
                onTap: _saving || !widget.host.connected
                    ? null
                    : () => _saveConfig({'permission': 'full'}),
              ),
            ],
          ],
        ),
      ],
    );
  }
}

class _BotTasksSheet extends StatefulWidget {
  const _BotTasksSheet({required this.host, required this.session});

  final HostConnection host;
  final Map<String, dynamic> session;

  @override
  State<_BotTasksSheet> createState() => _BotTasksSheetState();
}

class _BotTasksSheetState extends State<_BotTasksSheet> {
  List<Map<String, dynamic>> _items = const [];
  bool _loading = true;
  bool _loadedLive = false;
  Object? _error;
  String? _statusFilter;
  bool _showCancelled = false;

  @override
  void initState() {
    super.initState();
    final cached = cachedAssistantBoardItems(widget.host);
    if (cached != null) {
      _items = _filterAndSort(cached);
      _loading = false;
    } else if (widget.host.cache != null) {
      unawaited(_restore());
    }
    if (widget.host.connected) {
      unawaited(_load());
    } else if (cached == null && widget.host.cache == null) {
      _loading = false;
    }
  }

  Future<void> _restore() async {
    final restored = await restoreAssistantBoardItems(widget.host);
    if (!mounted || _loadedLive) return;
    setState(() {
      if (restored != null) {
        _items = _filterAndSort(restored);
        if (_items.isNotEmpty) _error = null;
      }
      if (!widget.host.connected || restored != null) {
        _loading = false;
      }
    });
  }

  List<Map<String, dynamic>> _filterAndSort(List<Map<String, dynamic>> all) {
    final contact = _resolveSessionContact(widget.host, widget.session);
    final sessionId = text(widget.session['id']);
    final matched = all.where((item) {
      if (contact.isAssistant) return true;
      if (sessionId.isNotEmpty &&
          [
            item['session'],
            item['assignment'],
            item['origin_session'],
            object(item['work'])['session'],
          ].contains(sessionId)) {
        return true;
      }
      if (contact.contactKey != null &&
          [
            item['target'],
            item['owner'],
            item['work_executor'],
            item['source_group'],
            item['assignee'],
          ].contains(contact.contactKey)) {
        return true;
      }
      return contact.team != null && item['team'] == contact.team!['id'];
    }).toList();
    int rank(String status) => switch (status) {
      'in_review' => 0,
      'in_progress' => 1,
      'todo' => 2,
      'failed' => 3,
      'done' => 4,
      'cancelled' => 5,
      _ => 6,
    };
    matched.sort((a, b) {
      final order = (taskInReviewQueue(a) ? 0 : rank(text(a['status'])))
          .compareTo(taskInReviewQueue(b) ? 0 : rank(text(b['status'])));
      if (order != 0) return order;
      return number(b['id']).compareTo(number(a['id']));
    });
    return matched;
  }

  Future<void> _load() async {
    final List<Map<String, dynamic>> all;
    try {
      all = await loadAssistantBoardItems(widget.host);
    } catch (error) {
      if (mounted) {
        setState(() {
          _loading = false;
          if (_items.isEmpty) _error = error;
        });
      }
      return;
    }
    if (!mounted) return;
    _loadedLive = true;
    setState(() {
      _items = _filterAndSort(all);
      _error = null;
      _loading = false;
    });
  }

  @override
  Widget build(BuildContext context) {
    final l10n = BotsL10n.of(context);
    final colors = Theme.of(context).colorScheme;
    final reviewCount = _items.where(taskInReviewQueue).length;
    final runningCount = _items
        .where((i) => i['status'] == 'in_progress')
        .length;
    final doneCount = _items.where((i) => i['status'] == 'done').length;
    final cancelledCount = _items
        .where((i) => i['status'] == 'cancelled')
        .length;
    final activeItems = _items
        .where((i) => i['status'] != 'cancelled')
        .toList();
    final visible = _statusFilter != null
        ? _items
              .where(
                (i) => _statusFilter == 'in_review'
                    ? taskInReviewQueue(i)
                    : i['status'] == _statusFilter,
              )
              .toList()
        : (_showCancelled || activeItems.isEmpty ? _items : activeItems);

    Widget statTile(String statusKey, String label, int value, Color tone) {
      final selected = _statusFilter == statusKey;
      return Expanded(
        child: Material(
          color: selected
              ? colors.primary.withValues(alpha: .16)
              : colors.surfaceContainerHigh,
          borderRadius: BorderRadius.circular(12),
          clipBehavior: Clip.antiAlias,
          child: InkWell(
            onTap: () => setState(() {
              _statusFilter = selected ? null : statusKey;
            }),
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 10),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    '$value',
                    style: TextStyle(
                      fontSize: TypeScale.heading,
                      fontWeight: FontWeight.w600,
                      color: tone,
                      fontFeatures: const [FontFeature.tabularFigures()],
                    ),
                  ),
                  const SizedBox(height: 2),
                  Text(
                    label,
                    style: TextStyle(
                      fontSize: TypeScale.caption,
                      color: selected
                          ? colors.primary
                          : colors.onSurfaceVariant,
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      );
    }

    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          spacing: 8,
          children: [
            statTile(
              'in_review',
              l10n.statReview,
              reviewCount,
              reviewCount > 0
                  ? SailryTheme.statusColor(context, StatusTone.warning)
                  : colors.onSurface,
            ),
            statTile(
              'in_progress',
              l10n.statRunning,
              runningCount,
              runningCount > 0
                  ? SailryTheme.statusColor(context, StatusTone.running)
                  : colors.onSurface,
            ),
            statTile('done', l10n.statDone, doneCount, colors.onSurface),
          ],
        ),
        const SizedBox(height: 12),
        if (_loading)
          const Padding(
            padding: EdgeInsets.symmetric(vertical: 24),
            child: Center(child: CircularProgressIndicator.adaptive()),
          )
        else if (_error case final error?)
          Text(assistantFailureText(error, context.tr))
        else if (visible.isEmpty)
          Padding(
            padding: const EdgeInsets.symmetric(vertical: 20),
            child: Center(
              child: Text(
                l10n.noLinkedTasks,
                style: TextStyle(
                  fontSize: TypeScale.secondary,
                  color: colors.onSurfaceVariant,
                ),
              ),
            ),
          )
        else ...[
          for (final item in visible)
            Builder(
              builder: (context) {
                final id = number(item['id']).toInt();
                final status = text(item['status'], 'todo');
                final tone = taskStatusTone(status);
                final badgeColor = tone == null
                    ? colors.onSurfaceVariant
                    : SailryTheme.statusColor(context, tone);
                final preview = cleanPreviewMarkdown(
                  text(item['delivery'], text(item['progress'])),
                );
                return InkWell(
                  key: ValueKey('bot-task-item-$id'),
                  borderRadius: BorderRadius.circular(12),
                  onTap: () {
                    final host = widget.host;
                    Navigator.pop(context);
                    pushPage(
                      context,
                      BotTaskDetailPage(
                        host: host,
                        itemId: id,
                        initialItem: item,
                      ),
                    );
                  },
                  child: Padding(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 6,
                      vertical: 10,
                    ),
                    child: Row(
                      children: [
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text(
                                '#T-$id ${text(item['title'])}',
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: TextStyle(
                                  fontSize: TypeScale.body,
                                  fontWeight: FontWeight.w500,
                                  color: status == 'cancelled'
                                      ? colors.onSurfaceVariant
                                      : colors.onSurface,
                                ),
                              ),
                              if (preview.isNotEmpty) ...[
                                const SizedBox(height: 2),
                                Text(
                                  preview,
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: TextStyle(
                                    fontSize: TypeScale.caption,
                                    color: colors.onSurfaceVariant,
                                  ),
                                ),
                              ],
                            ],
                          ),
                        ),
                        const SizedBox(width: 8),
                        Container(
                          padding: const EdgeInsets.symmetric(
                            horizontal: 8,
                            vertical: 3,
                          ),
                          decoration: BoxDecoration(
                            color: badgeColor.withValues(alpha: .15),
                            borderRadius: BorderRadius.circular(99),
                          ),
                          child: Text(
                            taskStatusLabel(status, l10n: l10n),
                            style: TextStyle(
                              fontSize: TypeScale.caption,
                              fontWeight: FontWeight.w600,
                              color: badgeColor,
                            ),
                          ),
                        ),
                      ],
                    ),
                  ),
                );
              },
            ),
          if (_statusFilter == null &&
              cancelledCount > 0 &&
              activeItems.isNotEmpty)
            Align(
              alignment: Alignment.center,
              child: TextButton(
                onPressed: () =>
                    setState(() => _showCancelled = !_showCancelled),
                child: Text(
                  _showCancelled
                      ? l10n.hideCancelledTasks
                      : l10n.showCancelledTasks(cancelledCount),
                  style: TextStyle(
                    fontSize: TypeScale.caption,
                    color: colors.onSurfaceVariant,
                  ),
                ),
              ),
            ),
        ],
      ],
    );
  }
}
