import 'dart:async';

import 'package:flutter/material.dart';
import 'package:sailry_mobile/features/conversations/live/create.dart';
import 'package:sailry_mobile/features/conversations/live/group_editor_sheet.dart';
import 'package:sailry_mobile/features/conversations/live/presentation.dart';
import 'package:sailry_mobile/features/conversations/live/recency.dart';
import 'package:sailry_mobile/features/conversations/live/role_editor_sheet.dart';
import 'package:sailry_mobile/features/conversations/live/task.dart'
    show cleanPreviewMarkdown;
import 'package:sailry_mobile/features/conversations/live/team.dart';
import 'package:sailry_mobile/features/conversations/task_row.dart';
import 'package:sailry_mobile/features/resources/pair_form.dart';
import 'package:sailry_mobile/l10n/strings.dart';
import 'package:sailry_mobile/runtime/json.dart';
import 'package:sailry_mobile/runtime/session.dart';
import 'package:sailry_mobile/ui/identity_avatar.dart';
import 'package:sailry_mobile/ui/kit.dart';
import 'package:sailry_mobile/ui/swipe_action.dart';
import 'package:sailry_mobile/ui/theme.dart';
import 'package:sailry_mobile/ui/toast.dart';

import 'assistant_board.dart';
import 'bots_l10n.dart';
import 'contact_sessions.dart';
import 'task_detail_page.dart';

enum _BotFilter { all, pending, unread, groups, bots }

enum _ContactKind { group, bot, assistant }

class _BotContact {
  const _BotContact({
    required this.key,
    required this.kind,
    required this.name,
    required this.subtitle,
    required this.lane,
    required this.unread,
    required this.time,
    this.role,
    this.team,
    this.members = const [],
    this.session,
    this.preview,
  });

  final String key;
  final _ContactKind kind;
  final String name;
  final String subtitle;
  final String lane;
  final bool unread;
  final DateTime? time;
  final Map<String, dynamic>? role;
  final Map<String, dynamic>? team;
  final List<Map<String, dynamic>> members;
  final Map<String, dynamic>? session;
  final String? preview;
}

/// IM-first Bots & Groups inbox for Sailry Code Mobile.
class BotsPage extends StatefulWidget {
  const BotsPage({super.key});

  @override
  State<BotsPage> createState() => _BotsPageState();
}

class _BotsPageState extends State<BotsPage> {
  final _searchController = TextEditingController();
  _BotFilter _filter = _BotFilter.all;
  String _query = '';
  Timer? _clock;
  HostConnection? _boardHost;
  Object? _boardAccess;
  bool _boardOnline = false;
  int _boardHostEpoch = 0;
  int _boardRequest = 0;
  bool _boardLoadedLive = false;
  Object? _boardError;
  List<Map<String, dynamic>> _boardItems = const [];
  ModalRoute<dynamic>? _route;
  Animation<double>? _cover;
  bool _ticking = true;
  bool _wasActive = false;
  bool _dirty = true;
  Widget? _cachedPage;
  (Locale?, AppLocalizations?, ColorScheme)? _cachedAppearance;

  bool get _active =>
      _ticking && _route?.isCurrent != false && _cover?.isDismissed != false;

  static bool _jsonEqual(Object? a, Object? b) {
    if (identical(a, b) || a == b) return true;
    if (a is List && b is List) {
      if (a.length != b.length) return false;
      for (var i = 0; i < a.length; i++) {
        if (!_jsonEqual(a[i], b[i])) return false;
      }
      return true;
    }
    if (a is Map && b is Map) {
      if (a.length != b.length) return false;
      for (final entry in a.entries) {
        if (!b.containsKey(entry.key) ||
            !_jsonEqual(entry.value, b[entry.key])) {
          return false;
        }
      }
      return true;
    }
    return false;
  }

  bool _boardItemsEqual(
    List<Map<String, dynamic>> a,
    List<Map<String, dynamic>> b,
  ) => _jsonEqual(a, b);

  void _syncResumedBoard(HostConnection? host) {
    if (host == null) return;
    final cached = cachedAssistantBoardItems(host);
    if (cached != null && !_boardItemsEqual(_boardItems, cached)) {
      _boardItems = cached;
      _boardError = null;
      _dirty = true;
    }
    if (host.connected) {
      unawaited(_loadBoard(host));
    }
  }

  void _uncovered(AnimationStatus status) {
    final nowActive = _active;
    final resumed = !_wasActive && nowActive;
    _wasActive = nowActive;
    if (resumed) {
      _syncResumedBoard(_boardHost);
    }
    if (status.isDismissed && mounted && nowActive && _dirty) {
      setState(() {});
    }
  }

  void _markDirty() {
    _dirty = true;
    if (mounted && _active) setState(() {});
  }

  @override
  void initState() {
    super.initState();
    _clock = Timer.periodic(const Duration(minutes: 1), (_) {
      if (_active) _syncResumedBoard(_boardHost);
      _markDirty();
    });
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _dirty = true;
    _ticking = TickerMode.valuesOf(context).enabled;
    _route = ModalRoute.of(context);
    final cover = _route?.secondaryAnimation;
    if (!identical(cover, _cover)) {
      _cover?.removeStatusListener(_uncovered);
      _cover = cover;
      _cover?.addStatusListener(_uncovered);
    }
    final nowActive = _active;
    final resumed = !_wasActive && nowActive;
    _wasActive = nowActive;
    final host = AppSession.of(context).selectedDesktop;
    final online = host?.connected == true;
    final access = host == null ? null : assistantAccess(host);
    final hostChanged = !identical(host, _boardHost) || _boardAccess != access;
    if (hostChanged || online != _boardOnline) {
      _boardRequest++;
      _boardHost = host;
      _boardAccess = access;
      _boardOnline = online;
      _boardError = null;
      if (host == null || access == null) {
        _cachedPage = null;
        _boardHostEpoch++;
        _boardLoadedLive = false;
        _boardItems = const [];
      } else {
        if (hostChanged) {
          _boardHostEpoch++;
          _boardLoadedLive = false;
          final cached = cachedAssistantBoardItems(host);
          _boardItems = cached ?? const [];
          if (cached == null) {
            unawaited(_restoreBoard(host, _boardHostEpoch));
          }
        }
        if (online) {
          unawaited(_loadBoard(host));
        }
      }
    } else if (resumed) {
      _syncResumedBoard(host);
    }
  }

  Future<void> _restoreBoard(HostConnection host, int epoch) async {
    final items = await restoreAssistantBoardItems(host);
    if (!mounted ||
        items == null ||
        epoch != _boardHostEpoch ||
        _boardLoadedLive ||
        !identical(_boardHost, host)) {
      return;
    }
    if (!_boardItemsEqual(_boardItems, items) ||
        (_boardError != null && items.isNotEmpty)) {
      _boardItems = items;
      if (items.isNotEmpty) _boardError = null;
      _markDirty();
    }
  }

  Future<void> _loadBoard(HostConnection host) async {
    if (!mounted || host != _boardHost || !host.connected) return;
    final request = ++_boardRequest;
    try {
      final items = await loadAssistantBoardItems(host);
      if (mounted && request == _boardRequest && identical(_boardHost, host)) {
        _boardLoadedLive = true;
        if (_boardError != null || !_boardItemsEqual(_boardItems, items)) {
          _boardItems = items;
          _boardError = null;
          _markDirty();
        }
      }
    } catch (error) {
      if (mounted && request == _boardRequest && identical(_boardHost, host)) {
        if (_boardItems.isEmpty) {
          _boardError = error;
          _markDirty();
        }
      }
    }
  }

  @override
  void dispose() {
    _clock?.cancel();
    _cover?.removeStatusListener(_uncovered);
    _cover = null;
    _cachedPage = null;
    _searchController.dispose();
    super.dispose();
  }

  void _pair(AppSession session) => showAppSheet<void>(
    context,
    context.tr('pairTitle'),
    child: PairForm(session: session),
  );

  void _error(Object error) {
    if (!mounted) return;
    showToast(context, failureLabel(error, translate: context.tr));
  }

  List<Map<String, dynamic>> _providers(HostConnection host) => host
      .executableProviders
      .where((provider) => objects(provider['models']).isNotEmpty)
      .toList();

  Future<void> _openRoleEditor(
    HostConnection host, {
    Map<String, dynamic>? existing,
  }) async {
    final l10n = BotsL10n.of(context);
    final saved = await showAppSheet<bool>(
      context,
      existing == null ? l10n.newBot : l10n.configureBot,
      child: RoleEditorSheet(
        providers: _providers(host),
        initial: existing,
        onSave: (payload, expectedRevision) async {
          await host.command(
            'put_role',
            putRoleCommand(payload, expectedRevision),
          );
        },
        onDelete: existing == null
            ? null
            : (id, expectedRevision) async {
                await host.command(
                  'remove_role',
                  removeRoleCommand(id, expectedRevision),
                );
              },
      ),
    );
    if (saved == true && mounted) {
      unawaited(host.refresh());
    }
  }

  Future<void> _openGroupEditor(
    HostConnection host, {
    Map<String, dynamic>? existing,
  }) async {
    final roles = objects(host.snapshot['roles']);
    final saved = await showAppSheet<bool>(
      context,
      context.tr(existing == null ? 'groupChatNew' : 'groupChatEdit'),
      child: GroupEditorSheet(
        roles: roles,
        providers: _providers(host),
        initial: existing,
        onSave: (payload, expectedRevision) async {
          await host.command(
            'put_team',
            putTeamCommand(payload, expectedRevision),
          );
        },
        onDelete: existing == null
            ? null
            : (id, expectedRevision) async {
                await host.command(
                  'remove_team',
                  removeTeamCommand(id, expectedRevision),
                );
              },
      ),
    );
    if (saved == true && mounted) {
      unawaited(host.refresh());
    }
  }

  void _openCreateMenu(HostConnection? host) {
    if (host == null || !host.connected) {
      _error(context.tr('conversationNoHost'));
      return;
    }
    final l10n = BotsL10n.of(context);
    showAppSheet<void>(
      context,
      l10n.newSheetTitle,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          _ActionSheetTile(
            key: const ValueKey('bots-create-role'),
            icon: 'bot',
            title: l10n.newBot,
            subtitle: l10n.newBotSubtitle,
            onTap: () {
              Navigator.pop(context);
              unawaited(_openRoleEditor(host));
            },
          ),
          _ActionSheetTile(
            key: const ValueKey('bots-create-group'),
            icon: 'user',
            title: l10n.newGroup,
            subtitle: l10n.newGroupSubtitle,
            onTap: () {
              Navigator.pop(context);
              unawaited(_openGroupEditor(host));
            },
          ),
          _ActionSheetTile(
            key: const ValueKey('bots-create-chat'),
            icon: 'chat',
            title: context.tr('newConversation'),
            subtitle: l10n.newChatSubtitle,
            onTap: () {
              Navigator.pop(context);
              pushPage(context, NewConversationPage(host: host));
            },
          ),
        ],
      ),
    );
  }

  void _openContact(
    HostConnection host,
    _BotContact contact, {
    bool forceNew = false,
  }) => unawaited(
    openBotConversation(
      context,
      host,
      role: contact.role,
      team: contact.team,
      session: forceNew ? null : contact.session,
    ),
  );

  void _openContactCard(HostConnection host, _BotContact contact) {
    final l10n = BotsL10n.of(context);
    showAppSheet<void>(
      context,
      contact.name,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (contact.subtitle.isNotEmpty) ...[
            Text(
              contact.subtitle,
              style: TextStyle(
                fontSize: TypeScale.secondary,
                color: Theme.of(context).colorScheme.onSurfaceVariant,
              ),
            ),
            const SizedBox(height: 12),
          ],
          if (contact.kind == _ContactKind.group &&
              contact.members.isNotEmpty) ...[
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                for (final member in contact.members)
                  Chip(
                    avatar: IdentityAvatar(
                      identity: member,
                      fallback: 'bot',
                      size: 22,
                    ),
                    label: Text(text(member['name'])),
                    visualDensity: VisualDensity.compact,
                  ),
              ],
            ),
            const SizedBox(height: 12),
          ],
          _ActionSheetTile(
            icon: 'chat',
            title: l10n.openChat,
            onTap: () {
              Navigator.pop(context);
              _openContact(host, contact);
            },
          ),
          _ActionSheetTile(
            icon: 'plus',
            title: l10n.startFreshSession,
            onTap: () {
              Navigator.pop(context);
              _openContact(host, contact, forceNew: true);
            },
          ),
          if (contact.kind == _ContactKind.bot &&
              contact.role != null &&
              host.connected)
            _ActionSheetTile(
              key: ValueKey('bot-card-configure-${contact.key}'),
              icon: 'edit',
              title: l10n.configureBot,
              onTap: () {
                Navigator.pop(context);
                unawaited(_openRoleEditor(host, existing: contact.role));
              },
            ),
          if (contact.kind == _ContactKind.group &&
              contact.team != null &&
              host.connected)
            _ActionSheetTile(
              key: ValueKey('group-card-configure-${contact.key}'),
              icon: 'edit',
              title: l10n.configureGroup,
              onTap: () {
                Navigator.pop(context);
                unawaited(_openGroupEditor(host, existing: contact.team));
              },
            ),
        ],
      ),
    );
  }

  List<_BotContact> _buildContacts(HostConnection host, BuildContext context) {
    final l10n = BotsL10n.of(context);
    final roles = objects(host.snapshot['roles']);
    final teams = objects(host.snapshot['teams']);
    final sessions = contactSessions(host);
    final roleById = <String, Map<String, dynamic>>{
      for (final r in roles) text(r['id']): r,
    };

    String previewFor(Map<String, dynamic>? session, String fallback) {
      if (session != null) {
        final cached = host.preview(text(session['id']));
        if (cached != null) {
          final cleaned = cleanPreviewMarkdown(cached.text);
          if (cleaned.isNotEmpty) return cleaned;
        }
      }
      return fallback;
    }

    bool unreadFor(Map<String, dynamic>? session, String lane) {
      if (session == null) return false;
      if (lane == 'waiting') return true;
      return object(object(session['activity'])['attention'])['unread'] == true;
    }

    final contacts = <_BotContact>[];

    // 1. Teams (Groups)
    for (final team in teams) {
      final id = text(team['id']);
      if (id.isEmpty) continue;
      final session = sessions['team:$id'];
      final lane = session == null
          ? 'idle'
          : (host.sessionLanes[text(session['id'])] ?? 'idle');
      final memberIds = (team['members'] as List? ?? const [])
          .whereType<String>()
          .toList();
      final members = [for (final mid in memberIds) ?roleById[mid]];
      final fallbackSub = text(
        team['description'],
        l10n.memberCount(members.length),
      );
      contacts.add(
        _BotContact(
          key: 'team:$id',
          kind: _ContactKind.group,
          name: text(team['name'], context.tr('team')),
          subtitle: fallbackSub,
          lane: lane,
          unread: unreadFor(session, lane),
          time: session == null ? null : runTime(session),
          team: team,
          members: members,
          session: session,
          preview: previewFor(session, fallbackSub),
        ),
      );
    }

    // 2. Roles (Bots)
    for (final role in roles) {
      final id = text(role['id']);
      if (id.isEmpty) continue;
      final session = sessions['role:$id'];
      final lane = session == null
          ? 'idle'
          : (host.sessionLanes[text(session['id'])] ?? 'idle');
      final fallbackSub = text(role['description'], l10n.botDefaultSubtitle);
      contacts.add(
        _BotContact(
          key: 'role:$id',
          kind: _ContactKind.bot,
          name: text(role['name'], 'Bot'),
          subtitle: fallbackSub,
          lane: lane,
          unread: unreadFor(session, lane),
          time: session == null ? null : runTime(session),
          role: role,
          session: session,
          preview: previewFor(session, fallbackSub),
        ),
      );
    }

    // 3. Built-in Sailry assistant chat if present (or when no custom bots yet)
    final sailrySession = sessions['sailry'];
    if (sailrySession != null || contacts.isEmpty) {
      final lane = sailrySession == null
          ? 'idle'
          : (host.sessionLanes[text(sailrySession['id'])] ?? 'idle');
      final fallbackSub = l10n.generalAssistantSubtitle;
      contacts.add(
        _BotContact(
          key: 'assistant:sailry',
          kind: _ContactKind.assistant,
          name: l10n.generalAssistantName,
          subtitle: fallbackSub,
          lane: lane,
          unread: unreadFor(sailrySession, lane),
          time: sailrySession == null ? null : runTime(sailrySession),
          session: sailrySession,
          preview: previewFor(sailrySession, fallbackSub),
        ),
      );
    }

    // Sort like an IM inbox: waiting/running first when active, else most recent activity, then groups before bots.
    contacts.sort((a, b) {
      final tA = a.time?.millisecondsSinceEpoch ?? 0;
      final tB = b.time?.millisecondsSinceEpoch ?? 0;
      if (tA != tB) return tB.compareTo(tA);
      if (a.kind != b.kind) return a.kind.index.compareTo(b.kind.index);
      return a.name.toLowerCase().compareTo(b.name.toLowerCase());
    });

    return contacts;
  }

  List<_BotContact> _applyFilters(List<_BotContact> all) {
    final q = _query.trim().toLowerCase();
    return all.where((c) {
      final tabMatch = switch (_filter) {
        _BotFilter.all => true,
        _BotFilter.pending => c.lane == 'waiting',
        _BotFilter.unread => c.unread,
        _BotFilter.groups => c.kind == _ContactKind.group,
        _BotFilter.bots =>
          c.kind == _ContactKind.bot || c.kind == _ContactKind.assistant,
      };
      if (!tabMatch) return false;
      if (q.isEmpty) return true;
      return c.name.toLowerCase().contains(q) ||
          c.subtitle.toLowerCase().contains(q) ||
          (c.preview?.toLowerCase().contains(q) ?? false);
    }).toList();
  }

  void _openPendingSheet(
    HostConnection host,
    List<Map<String, dynamic>> reviewTasks,
    List<_BotContact> waiting,
  ) {
    if (reviewTasks.length == 1 && waiting.isEmpty) {
      final item = reviewTasks.first;
      pushPage(
        context,
        BotTaskDetailPage(
          host: host,
          itemId: number(item['id']).toInt(),
          initialItem: item,
          onMutated: () => unawaited(_loadBoard(host)),
        ),
      );
      return;
    }
    if (reviewTasks.isEmpty && waiting.length == 1) {
      _openContact(host, waiting.first);
      return;
    }
    final l10n = BotsL10n.of(context);
    final total = reviewTasks.length + waiting.length;
    showAppSheet<void>(
      context,
      l10n.needsAttentionCount(total),
      child: taskSheetContent(
        host,
        Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            for (final task in reviewTasks)
              _ActionSheetTile(
                key: ValueKey('pending-task-${task['id']}'),
                icon: 'task',
                title: '#T-${task['id']} ${text(task['title'])}',
                subtitle: taskStatusLabel(text(task['status']), l10n: l10n),
                onTap: () {
                  Navigator.pop(context);
                  pushPage(
                    context,
                    BotTaskDetailPage(
                      host: host,
                      itemId: number(task['id']).toInt(),
                      initialItem: task,
                      onMutated: () => unawaited(_loadBoard(host)),
                    ),
                  );
                },
              ),
            for (final item in waiting)
              _ActionSheetTile(
                icon: item.kind == _ContactKind.group ? 'user' : 'bot',
                title: item.name,
                subtitle: item.preview ?? item.subtitle,
                onTap: () {
                  Navigator.pop(context);
                  _openContact(host, item);
                },
              ),
          ],
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final session = AppSession.of(context);
    final appearance = (
      Localizations.maybeLocaleOf(context),
      Localizations.of<AppLocalizations>(context, AppLocalizations),
      Theme.of(context).colorScheme,
    );
    // Keep the covered inbox frozen through a pushed conversation's entrance
    // and return transitions so host read-ack/snapshot updates do not stall
    // the route animation underneath.
    if (_cachedPage != null &&
        (!_active || (!_dirty && _cachedAppearance == appearance))) {
      return _cachedPage!;
    }
    _dirty = !_active;
    _cachedAppearance = appearance;
    return _cachedPage = _buildPage(context, session);
  }

  Widget _buildPage(BuildContext context, AppSession session) {
    final host = session.selectedDesktop;
    final l10n = BotsL10n.of(context);
    final contacts = host == null
        ? const <_BotContact>[]
        : _buildContacts(host, context);
    final waiting = contacts.where((c) => c.lane == 'waiting').toList();
    final reviewTasks = _boardItems.where(taskInReviewQueue).toList();
    final pendingTotal = reviewTasks.length + waiting.length;
    final pendingSummary = [
      for (final t in reviewTasks.take(2)) '#T-${t['id']} ${text(t['title'])}',
      for (final c in waiting.take(2)) c.name,
    ].take(2).join(' · ');
    final filtered = _applyFilters(contacts);
    final now = DateTime.now();

    final controls = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _InlineSearchBar(
          controller: _searchController,
          hint: l10n.searchHint,
          query: _query,
          onChanged: (value) => setState(() {
            _query = value;
            _dirty = true;
          }),
          onClear: () {
            _searchController.clear();
            setState(() {
              _query = '';
              _dirty = true;
            });
          },
        ),
        const SizedBox(height: 10),
        _BotFilterStrip(
          selected: _filter,
          onSelected: (next) => setState(() {
            _filter = next;
            _dirty = true;
          }),
        ),
        if (_boardError case final error?)
          Text(assistantFailureText(error, context.tr)),
        if (host != null && pendingTotal > 0) ...[
          const SizedBox(height: 10),
          _PendingStrip(
            count: pendingTotal,
            summary: pendingSummary,
            onTap: () => _openPendingSheet(host, reviewTasks, waiting),
          ),
        ],
      ],
    );

    return PageFrame(
      title: 'Bots',
      loading: session.loading,
      onRefresh: host == null
          ? null
          : () async {
              await host.refresh();
              await _loadBoard(host);
            },
      failure: host == null && !session.loading
          ? HostState(
              added: false,
              action: FilledButton(
                onPressed: session.ready ? () => _pair(session) : null,
                child: Text(context.tr('pair')),
              ),
            )
          : null,
      actions: [
        if (host?.connected == true)
          RoundButton(
            key: const ValueKey('bots-create-button'),
            icon: 'plus',
            tooltip: l10n.newBotOrGroupTooltip,
            onPressed: () => _openCreateMenu(host),
          ),
      ],
      pinned: host == null ? null : controls,
      empty: host != null && filtered.isEmpty
          ? EmptyState(
              icon: 'bot',
              message: _query.trim().isNotEmpty
                  ? l10n.noMatchingBotsOrGroups
                  : l10n.emptyBotsOrGroups,
            )
          : null,
      sliver: host == null || filtered.isEmpty
          ? null
          : SliverList.builder(
              itemCount: filtered.length,
              itemBuilder: (context, index) {
                final item = filtered[index];
                return _BotChatRow(
                  key: ValueKey('bot-row-${item.key}'),
                  contact: item,
                  now: now,
                  canConfigure:
                      host.connected && item.kind != _ContactKind.assistant,
                  divider: index < filtered.length - 1,
                  onTap: () => _openContact(host, item),
                  onLongPress: () => _openContactCard(host, item),
                  onConfigure: () {
                    if (item.kind == _ContactKind.bot && item.role != null) {
                      unawaited(_openRoleEditor(host, existing: item.role));
                    } else if (item.kind == _ContactKind.group &&
                        item.team != null) {
                      unawaited(_openGroupEditor(host, existing: item.team));
                    }
                  },
                  onNewSession: () => _openContact(host, item, forceNew: true),
                );
              },
            ),
      child: const SizedBox.shrink(),
    );
  }
}

class _InlineSearchBar extends StatelessWidget {
  const _InlineSearchBar({
    required this.controller,
    required this.hint,
    required this.query,
    required this.onChanged,
    required this.onClear,
  });

  final TextEditingController controller;
  final String hint;
  final String query;
  final ValueChanged<String> onChanged;
  final VoidCallback onClear;

  @override
  Widget build(BuildContext context) {
    final colors = Theme.of(context).colorScheme;
    return Material(
      color: colors.surfaceContainerHigh,
      shape: const StadiumBorder(),
      clipBehavior: Clip.antiAlias,
      child: SizedBox(
        height: 42,
        child: Padding(
          padding: const EdgeInsets.fromLTRB(8, 0, 4, 0),
          child: Row(
            children: [
              Container(
                width: 26,
                height: 26,
                decoration: BoxDecoration(
                  color: colors.surface,
                  shape: BoxShape.circle,
                ),
                alignment: Alignment.center,
                child: AppIcon(
                  'search',
                  size: 15,
                  color: colors.onSurfaceVariant,
                ),
              ),
              const SizedBox(width: 10),
              Expanded(
                child: TextField(
                  key: const ValueKey('bots-search-input'),
                  controller: controller,
                  onChanged: onChanged,
                  style: TextStyle(
                    fontSize: TypeScale.body,
                    color: colors.onSurface,
                  ),
                  decoration: InputDecoration(
                    isCollapsed: true,
                    filled: false,
                    border: InputBorder.none,
                    enabledBorder: InputBorder.none,
                    focusedBorder: InputBorder.none,
                    contentPadding: EdgeInsets.zero,
                    hintText: hint,
                    hintStyle: TextStyle(
                      fontSize: TypeScale.body,
                      color: colors.onSurfaceVariant,
                    ),
                  ),
                ),
              ),
              if (query.isNotEmpty)
                IconButton(
                  key: const ValueKey('bots-search-clear'),
                  onPressed: onClear,
                  visualDensity: VisualDensity.compact,
                  icon: AppIcon(
                    'close',
                    size: 16,
                    color: colors.onSurfaceVariant,
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }
}

class _BotFilterStrip extends StatelessWidget {
  const _BotFilterStrip({required this.selected, required this.onSelected});

  final _BotFilter selected;
  final ValueChanged<_BotFilter> onSelected;

  @override
  Widget build(BuildContext context) {
    final colors = Theme.of(context).colorScheme;
    final brand = SailryTheme.brand(context);
    final l10n = BotsL10n.of(context);
    final tabs = [
      (_BotFilter.all, l10n.filterAll),
      (_BotFilter.pending, l10n.filterPending),
      (_BotFilter.unread, l10n.filterUnread),
      (_BotFilter.groups, l10n.filterGroups),
      (_BotFilter.bots, 'Bots'),
    ];
    return SizedBox(
      height: 48,
      width: double.infinity,
      child: Row(
        spacing: 4,
        children: [
          for (final (value, label) in tabs)
            Expanded(
              child: Semantics(
                selected: selected == value,
                child: TextButton(
                  key: ValueKey('bots-filter-${value.name}'),
                  style: TextButton.styleFrom(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 4,
                      vertical: 9,
                    ),
                    minimumSize: const Size(0, 36),
                    textStyle: const TextStyle(fontSize: TypeScale.secondary),
                    tapTargetSize: MaterialTapTargetSize.shrinkWrap,
                    backgroundColor: selected == value
                        ? brand.selection
                        : Colors.transparent,
                    foregroundColor: selected == value
                        ? brand.color
                        : colors.onSurfaceVariant,
                    shape: const StadiumBorder(),
                  ),
                  onPressed: () => onSelected(value),
                  child: Text(
                    label,
                    maxLines: 1,
                    softWrap: false,
                    overflow: TextOverflow.ellipsis,
                    textAlign: TextAlign.center,
                    style: TextStyle(
                      color: selected == value
                          ? brand.color
                          : colors.onSurfaceVariant,
                      fontWeight: selected == value ? FontWeight.w500 : null,
                    ),
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }
}

class _PendingStrip extends StatelessWidget {
  const _PendingStrip({
    required this.count,
    required this.summary,
    required this.onTap,
  });

  final int count;
  final String summary;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final warn = SailryTheme.statusColor(context, StatusTone.warning);
    final colors = Theme.of(context).colorScheme;
    final l10n = BotsL10n.of(context);
    return Material(
      color: warn.withValues(alpha: .13),
      borderRadius: BorderRadius.circular(12),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        key: const ValueKey('bots-pending-strip'),
        onTap: onTap,
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 9),
          child: Row(
            children: [
              Container(
                constraints: const BoxConstraints(minWidth: 20, minHeight: 20),
                padding: const EdgeInsets.symmetric(horizontal: 6),
                decoration: BoxDecoration(
                  color: warn,
                  borderRadius: BorderRadius.circular(99),
                ),
                alignment: Alignment.center,
                child: Text(
                  '$count',
                  style: TextStyle(
                    fontSize: TypeScale.caption,
                    fontWeight: FontWeight.w700,
                    color: colors.onPrimary,
                    fontFeatures: const [FontFeature.tabularFigures()],
                  ),
                ),
              ),
              const SizedBox(width: 9),
              Text(
                l10n.actionNeeded,
                style: TextStyle(
                  fontSize: TypeScale.secondary,
                  fontWeight: FontWeight.w600,
                  color: colors.onSurface,
                ),
              ),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  summary,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                    fontSize: TypeScale.caption,
                    color: colors.onSurfaceVariant,
                  ),
                ),
              ),
              AppIcon('chevron', size: 14, color: colors.onSurfaceVariant),
            ],
          ),
        ),
      ),
    );
  }
}

class _BotChatRow extends StatelessWidget {
  const _BotChatRow({
    super.key,
    required this.contact,
    required this.now,
    required this.canConfigure,
    required this.divider,
    required this.onTap,
    required this.onLongPress,
    required this.onConfigure,
    required this.onNewSession,
  });

  final _BotContact contact;
  final DateTime now;
  final bool canConfigure;
  final bool divider;
  final VoidCallback onTap;
  final VoidCallback onLongPress;
  final VoidCallback onConfigure;
  final VoidCallback onNewSession;

  @override
  Widget build(BuildContext context) {
    final colors = Theme.of(context).colorScheme;
    final l10n = BotsL10n.of(context);
    final tone = listTone(contact.lane);
    final timeStr = contact.time == null
        ? null
        : timeLabel(
            contact.time!,
            now,
            locale: dateLocale(Localizations.localeOf(context)),
            yesterday: context.tr('yesterday'),
          );

    return SwipeRow(
      slidableKey: ValueKey('bot-slidable-${contact.key}'),
      actions: [
        SwipeAction(
          onPressed: (_) => onNewSession(),
          color: colors.primaryContainer,
          foreground: colors.onPrimaryContainer,
          icon: Icons.add_comment_outlined,
          label: l10n.swipeNewSession,
        ),
        if (canConfigure)
          SwipeAction(
            onPressed: (_) => onConfigure(),
            color: colors.secondaryContainer,
            foreground: colors.onSecondaryContainer,
            icon: Icons.settings_outlined,
            label: l10n.swipeSettings,
          ),
      ],
      child: TaskRow(
        icon: _ContactAvatar(
          contact: contact,
          running: contact.lane == 'running',
        ),
        circularIcon: true,
        title: contact.name,
        preview: contact.preview ?? contact.subtitle,
        time: timeStr,
        status: laneLabel(contact.lane, translate: context.tr),
        tone: tone,
        dim: tone == null && !contact.unread,
        divider: divider,
        onTap: onTap,
        onLongPress: onLongPress,
      ),
    );
  }
}

class _ContactAvatar extends StatelessWidget {
  const _ContactAvatar({required this.contact, required this.running});

  final _BotContact contact;
  final bool running;

  @override
  Widget build(BuildContext context) {
    final runColor = SailryTheme.statusColor(context, StatusTone.running);

    Widget core;
    if (contact.kind == _ContactKind.group) {
      core = SquadAvatar(
        id: text(contact.team?['id']),
        members: contact.members,
        size: 46,
      );
    } else if (contact.kind == _ContactKind.assistant) {
      core = const IdentityAvatar(
        identity: {
          'id': 'sailry',
          'appearance': {'icon': 'ow-sailry'},
        },
        fallback: 'bot',
        size: 46,
      );
    } else {
      core = IdentityAvatar(identity: contact.role, fallback: 'bot', size: 46);
    }

    if (!running) return core;
    return Container(
      padding: const EdgeInsets.all(2),
      decoration: BoxDecoration(
        shape: BoxShape.circle,
        border: Border.all(color: runColor, width: 2),
      ),
      child: SizedBox.square(dimension: 42, child: FittedBox(child: core)),
    );
  }
}

class _ActionSheetTile extends StatelessWidget {
  const _ActionSheetTile({
    super.key,
    required this.icon,
    required this.title,
    this.subtitle,
    required this.onTap,
  });

  final String icon;
  final String title;
  final String? subtitle;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final colors = Theme.of(context).colorScheme;
    return InkWell(
      onTap: onTap,
      borderRadius: BorderRadius.circular(12),
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 10),
        child: Row(
          children: [
            Container(
              width: 36,
              height: 36,
              decoration: BoxDecoration(
                color: colors.surfaceContainerHigh,
                shape: BoxShape.circle,
              ),
              alignment: Alignment.center,
              child: AppIcon(icon, size: 18, color: colors.onSurface),
            ),
            const SizedBox(width: 12),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    title,
                    style: TextStyle(
                      fontSize: TypeScale.body,
                      fontWeight: FontWeight.w500,
                      color: colors.onSurface,
                    ),
                  ),
                  if (subtitle != null && subtitle!.isNotEmpty) ...[
                    const SizedBox(height: 2),
                    Text(
                      subtitle!,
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
            AppIcon('chevron', size: 15, color: colors.onSurfaceVariant),
          ],
        ),
      ),
    );
  }
}
