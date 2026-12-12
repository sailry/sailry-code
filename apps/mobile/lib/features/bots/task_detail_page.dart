import 'dart:async';

import 'package:flutter/material.dart';
import 'package:sailry_mobile/content/markdown.dart';
import 'package:sailry_mobile/l10n/strings.dart';
import 'package:sailry_mobile/runtime/json.dart';
import 'package:sailry_mobile/runtime/session.dart';
import 'package:sailry_mobile/ui/identity_avatar.dart';
import 'package:sailry_mobile/ui/kit.dart';
import 'package:sailry_mobile/ui/theme.dart';
import 'package:sailry_mobile/ui/toast.dart';

import '../resources/task_reports.dart';
import 'assistant_board.dart';
import 'bots_l10n.dart';
import 'contact_sessions.dart';

String taskStatusLabel(String status, {required BotsL10n l10n}) =>
    l10n.taskStatusLabel(status);

StatusTone? taskStatusTone(String status) => switch (status) {
  'in_review' || 'todo' => StatusTone.warning,
  'in_progress' => StatusTone.running,
  'done' => StatusTone.success,
  'failed' => StatusTone.danger,
  _ => null,
};

/// A sheet captures a list of tasks when opened. Discard it permanently if
/// this authorization is revoked, even if the desktop reconnects later.
Widget taskSheetContent(HostConnection host, Widget child) {
  final access = assistantAccess(host);
  return ListenableBuilder(
    listenable: host,
    builder: (context, _) {
      final session = AppSession.maybeOf(context);
      final removed =
          session != null &&
          (session.host(host.id) != host || session.isRemovingHost(host));
      if (removed || access == null || access != assistantAccess(host)) {
        return Text(context.tr('hostRemoved'));
      }
      return child;
    },
  );
}

/// Unified mobile Task Detail page used by Bots pending reminders and Bot chat
/// task drawers. Supports viewing reports, opening the linked execution session,
/// and accepting or returning deliveries in `in_review`.
class BotTaskDetailPage extends StatefulWidget {
  const BotTaskDetailPage({
    super.key,
    required this.host,
    required this.itemId,
    this.initialItem,
    this.onMutated,
  });

  final HostConnection host;
  final int itemId;
  final Map<String, dynamic>? initialItem;
  final VoidCallback? onMutated;

  @override
  State<BotTaskDetailPage> createState() => _BotTaskDetailPageState();
}

class _BotTaskDetailPageState extends State<BotTaskDetailPage>
    with WidgetsBindingObserver {
  Map<String, dynamic>? _report;
  Timer? _checkRefresh;
  bool _visible = false;
  Object? _failure;
  int _reading = 0;
  bool _loading = true;
  bool _refreshing = false;
  bool _loadedLive = false;
  bool _acting = false;
  bool _online = false;
  Object? _access;
  Map<String, dynamic>? _initial;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _bind();
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final visible = ModalRoute.isCurrentOf(context) ?? true;
    if (_visible != visible) {
      _visible = visible;
      _scheduleCheckRefresh();
    }
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    _scheduleCheckRefresh();
  }

  // A report is a point-in-time read. Refresh only this open, active card
  // while its controller is checking the delivery, one read at a time.
  void _scheduleCheckRefresh() {
    _checkRefresh?.cancel();
    final lifecycle = WidgetsBinding.instance.lifecycleState;
    if (!_visible ||
        !_online ||
        !_loadedLive ||
        _acting ||
        _refreshing ||
        _report?['status'] != 'in_review' ||
        lifecycle != null && lifecycle != AppLifecycleState.resumed) {
      return;
    }
    final state = object(_report?['acceptance'])['state'];
    if (state == 'running' || state == 'pending') {
      _checkRefresh = Timer(const Duration(seconds: 3), _refresh);
    }
  }

  @override
  void didUpdateWidget(BotTaskDetailPage oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.host == widget.host && oldWidget.itemId == widget.itemId) {
      return;
    }
    _checkRefresh?.cancel();
    oldWidget.host.removeListener(_hostChanged);
    _reading++;
    _failure = null;
    _report = null;
    _loadedLive = false;
    _loading = true;
    _acting = false;
    _bind();
  }

  @override
  void dispose() {
    _checkRefresh?.cancel();
    WidgetsBinding.instance.removeObserver(this);
    widget.host.removeListener(_hostChanged);
    super.dispose();
  }

  void _bind() {
    _access = assistantAccess(widget.host);
    _initial = _access == null ? null : widget.initialItem;
    _online = widget.host.connected;
    widget.host.addListener(_hostChanged);
    if (_access == null) {
      _loading = false;
      return;
    }
    final cached = cachedTaskReport(widget.host, widget.itemId);
    if (cached != null) {
      _report = cached;
      _loading = false;
    } else if (widget.host.cache != null) {
      unawaited(_restoreCached());
    }
    if (widget.host.connected) {
      unawaited(_refresh());
    } else if (cached == null && widget.host.cache == null) {
      _loading = false;
    }
  }

  void _hostChanged() {
    final access = assistantAccess(widget.host);
    if (_online == widget.host.connected && _access == access) return;
    _checkRefresh?.cancel();
    setState(() {
      _online = widget.host.connected;
      _reading++;
      _loadedLive = false;
      _loading = false;
      if (_access != access) {
        _access = access;
        _acting = false;
        _initial = null;
        _report = null;
        _failure = null;
      }
    });
    if (_online) unawaited(_refresh());
  }

  bool _isAuthoritativeFailure(Object error) =>
      error is CommandFailure && taskAccessEnded(error.code);

  Future<void> _restoreCached() async {
    final owner = widget;
    final access = _access;
    final restored = await restoreTaskReport(widget.host, widget.itemId);
    if (!mounted ||
        owner.host != widget.host ||
        owner.itemId != widget.itemId ||
        access != _access ||
        _loadedLive ||
        (_failure != null && _isAuthoritativeFailure(_failure!))) {
      return;
    }
    setState(() {
      if (restored != null) {
        _report = restored;
        if (_failure != null && !_isAuthoritativeFailure(_failure!)) {
          _failure = null;
        }
      }
      if (!widget.host.connected || restored != null) {
        _loading = false;
      }
    });
  }

  Future<void> _refresh() async {
    _checkRefresh?.cancel();
    _refreshing = true;
    final request = ++_reading;
    if (_loading != (_report == null) && mounted) {
      setState(() => _loading = _report == null);
    }
    try {
      final report = await readTaskReport(widget.host, {'item': widget.itemId});
      if (report == null) throw const CommandFailure('not_found');
      if (mounted && request == _reading) {
        if (_loadedLive && identical(_report, report)) return;
        _loadedLive = true;
        setState(() {
          _report = report;
          _failure = null;
          _loading = false;
        });
      }
    } catch (error) {
      if (mounted && request == _reading) {
        final authoritativeFailure = _isAuthoritativeFailure(error);
        _loadedLive = false;
        setState(() {
          if (authoritativeFailure || _report == null) {
            _report = null;
            _failure = error;
          }
          _loading = false;
        });
      }
    } finally {
      if (mounted && request == _reading) {
        _refreshing = false;
        _scheduleCheckRefresh();
      }
    }
  }

  Future<void> _act(String action, int revision, {String? note}) async {
    if (_acting || !widget.host.connected) return;
    final owner = widget;
    final access = _access;
    bool current() =>
        owner.host == widget.host &&
        owner.itemId == widget.itemId &&
        access == _access;
    final l10n = BotsL10n.of(context);
    final tr = context.tr;
    _checkRefresh?.cancel();
    setState(() => _acting = true);
    try {
      final result = await widget.host.command('call_native_module', {
        'module': 'tasks',
        'scope': 'profile',
        'action': action,
        'input': {'item': widget.itemId, 'revision': revision, 'note': ?note},
      });
      final output = object(object(result['data'])['output']);
      final merge = action == 'task_merge_worktree';
      final updated = merge ? object(output['item']) : output;
      if (result['kind'] != 'native_module_result' ||
          updated['id'] != owner.itemId ||
          merge &&
              (output['merged'] != true ||
                  output['worktree_removed'] is! bool)) {
        throw const CommandFailure('outcome_unknown');
      }
      if (assistantAccess(owner.host) != access) return;
      invalidateAssistantBoardCache(owner.host);
      invalidateTaskReportCache(owner.host, owner.itemId);
      owner.onMutated?.call();
      if (action == 'card_recheck') return;
      if (mounted && current()) {
        final message = switch (action) {
          'task_merge_worktree' =>
            output['worktree_removed'] == true
                ? l10n.taskMergedToast
                : l10n.taskMergedWorktreeKeptToast,
          'card_return' => l10n.taskReturnedToast,
          'card_dismiss_late_delivery' => l10n.keepCompleted,
          _ => l10n.taskAcceptedToast,
        };
        showToast(context, message);
      }
    } catch (error) {
      if (mounted && current()) {
        showToast(context, assistantFailureText(error, tr));
      }
    } finally {
      if (mounted && current()) {
        await _refresh();
        if (mounted && current()) {
          setState(() => _acting = false);
          _scheduleCheckRefresh();
        }
      }
    }
  }

  Future<void> _returnForRework(int revision) async {
    final owner = widget;
    final access = _access;
    final l10n = BotsL10n.of(context);
    var draft = '';
    final note = await showAppSheet<String>(
      context,
      l10n.returnForRevisionTitle,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          TextField(
            key: const ValueKey('task-return-note-input'),
            onChanged: (value) => draft = value,
            minLines: 2,
            maxLines: 4,
            autofocus: true,
            decoration: InputDecoration(
              labelText: l10n.revisionNoteLabel,
              hintText: l10n.revisionNoteHint,
            ),
          ),
          const SizedBox(height: 14),
          FilledButton(
            key: const ValueKey('task-return-submit'),
            onPressed: () {
              final value = draft.trim();
              if (value.isNotEmpty) Navigator.pop(context, value);
            },
            child: Text(l10n.confirmReturnAction),
          ),
        ],
      ),
    );
    if (note != null &&
        note.isNotEmpty &&
        mounted &&
        widget.host == owner.host &&
        widget.itemId == owner.itemId &&
        access == _access) {
      await _act('card_return', revision, note: note);
    }
  }

  Future<void> _reply(String owner) async {
    if (owner.startsWith('role:') || owner.startsWith('team:')) {
      return openContactById(
        context,
        widget.host,
        owner.substring(5),
        directory: owner.substring(0, 4),
      );
    }
    await openContactById(
      context,
      widget.host,
      owner.isEmpty || owner == 'self' ? 'sailry' : owner,
    );
  }

  @override
  Widget build(BuildContext context) {
    final l10n = BotsL10n.of(context);
    final colors = Theme.of(context).colorScheme;
    final data =
        _report ??
        (_failure == null ? _initial : null) ??
        const <String, dynamic>{};
    final title = text(data['title'], l10n.taskDetailFallbackTitle);
    final status = text(data['status'], 'todo');
    final tone = taskStatusTone(status);
    final statusColor = tone == null
        ? colors.onSurfaceVariant
        : SailryTheme.statusColor(context, tone);
    final directory = AppSession.maybeOf(context);
    final removed =
        directory != null &&
        (!identical(directory.host(widget.host.id), widget.host) ||
            directory.isRemovingHost(widget.host));
    final sessionId = text(_report?['session']);
    final rawOwner = text(data['owner'], text(data['assignee']));
    final resolvedOwner = rawOwner.isEmpty
        ? null
        : resolveContactOwner(widget.host, rawOwner, l10n: l10n);
    final projectId = text(data['project']);
    final projectName = projectId.isEmpty
        ? ''
        : text(
            objects(
              widget.host.snapshot['projects'],
            ).where((p) => text(p['id']) == projectId).firstOrNull?['name'],
          );
    final links = taskReportConversationLinks(directory, widget.host, _report);
    final sections = objects(_report?['sections']);
    final description = text(
      _report?['description'],
      text(_initial?['description']),
    );
    final criteria = (data['acceptance_criteria'] as List? ?? const [])
        .whereType<String>()
        .where((v) => v.trim().isNotEmpty)
        .toList();
    final summary = taskReportSummary(data);
    final revision = _report?['revision'];
    final ownerAction = _report?['owner_action'];
    final merge = status == 'in_review' && ownerAction == 'merge';
    final pending = text(_report?['pending_delivery']).trim();
    final late = status == 'done' && pending.isNotEmpty;
    // Older reports omit acceptance. Keep matching board evidence, never
    // carry it forward to a different revision or grant an action from it.
    final useBoardCheck =
        !data.containsKey('acceptance') && _initial?['revision'] == revision;
    final check = object((useBoardCheck ? _initial : data)?['acceptance']);
    final checkState = text(check['state']);
    final checkLabel = l10n.deliveryCheckStatus(checkState);
    final canAct =
        !removed &&
        _loadedLive &&
        revision is int &&
        revision > 0 &&
        widget.host.connected;
    final canReview =
        canAct &&
        (status == 'in_review' || late) &&
        _report?['needs_owner_review'] == true &&
        (late ||
            ownerAction == 'reply' ||
            (merge || ownerAction == 'confirm') &&
                (checkState.isEmpty || checkState == 'passed'));
    final canRecheck =
        canAct &&
        status == 'in_review' &&
        const {'pending', 'failed', 'blocked'}.contains(checkState) &&
        object(_report?['acceptance'])['can_recheck'] == true;
    final failed = _failure;
    final offlineWithoutCache = !widget.host.connected && _report == null;

    return PageFrame(
      title: '#T-${widget.itemId}',
      loading: _loading,
      failure: removed || offlineWithoutCache || failed != null
          ? FailureState(
              message: removed
                  ? context.tr('hostRemoved')
                  : offlineWithoutCache
                  ? context.tr('desktopOffline')
                  : failed is CommandFailure && failed.code == 'not_found'
                  ? context.tr('noResults')
                  : assistantFailureText(failed!, context.tr),
            )
          : null,
      onRefresh: _refresh,
      actions: [
        if (!removed && widget.host.connected && sessionId.isNotEmpty)
          RoundButton(
            key: const ValueKey('task-detail-open-session'),
            icon: 'chat',
            tooltip: l10n.openExecutionSessionTooltip,
            onPressed: () => openReportSession(context, widget.host, _report!),
          ),
      ],
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        spacing: 12,
        children: [
          Surface(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              spacing: 10,
              children: [
                Row(
                  children: [
                    Container(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 10,
                        vertical: 4,
                      ),
                      decoration: BoxDecoration(
                        color: statusColor.withValues(alpha: .16),
                        borderRadius: BorderRadius.circular(99),
                      ),
                      child: Text(
                        taskStatusLabel(status, l10n: l10n),
                        style: TextStyle(
                          fontSize: TypeScale.caption,
                          fontWeight: FontWeight.w600,
                          color: statusColor,
                        ),
                      ),
                    ),
                    if (resolvedOwner != null) ...[
                      const SizedBox(width: 10),
                      Expanded(
                        child: Row(
                          mainAxisAlignment: MainAxisAlignment.end,
                          children: [
                            if (resolvedOwner.isGroup)
                              SquadAvatar(
                                id: text(resolvedOwner.identity?['id']),
                                members: resolvedOwner.members,
                                size: 18,
                                ringColor: colors.surfaceContainerLow,
                              )
                            else
                              IdentityAvatar(
                                identity: resolvedOwner.identity,
                                fallback: 'bot',
                                size: 18,
                              ),
                            const SizedBox(width: 6),
                            Flexible(
                              child: Text(
                                resolvedOwner.name,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: TextStyle(
                                  fontSize: TypeScale.caption,
                                  color: colors.onSurfaceVariant,
                                ),
                              ),
                            ),
                          ],
                        ),
                      ),
                    ],
                  ],
                ),
                Text(
                  title,
                  style: TextStyle(
                    fontSize: TypeScale.heading,
                    fontWeight: FontWeight.w600,
                    color: colors.onSurface,
                  ),
                ),
                if (projectName.isNotEmpty)
                  Row(
                    spacing: 6,
                    children: [
                      AppIcon(
                        'folder',
                        size: 13,
                        color: colors.onSurfaceVariant,
                      ),
                      Expanded(
                        child: Text(
                          projectName,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontSize: TypeScale.caption,
                            color: colors.onSurfaceVariant,
                          ),
                        ),
                      ),
                    ],
                  ),
                if (checkLabel != null) ...[
                  Wrap(
                    spacing: 10,
                    crossAxisAlignment: WrapCrossAlignment.center,
                    children: [
                      Text(checkLabel),
                      if (canRecheck)
                        OutlinedButton(
                          key: const ValueKey('task-detail-recheck'),
                          onPressed: _acting
                              ? null
                              : () => _act('card_recheck', revision),
                          child: Text(l10n.runDeliveryChecks),
                        ),
                    ],
                  ),
                  if ((checkState == 'failed' || checkState == 'blocked') &&
                      text(check['detail']).isNotEmpty &&
                      check['detail'] != data['owner_ask'])
                    Text(text(check['detail'])),
                ],
                if (canReview)
                  Row(
                    spacing: 10,
                    children: [
                      if (late || ownerAction != 'reply')
                        Expanded(
                          child: OutlinedButton(
                            key: ValueKey(
                              late
                                  ? 'task-detail-dismiss'
                                  : 'task-detail-return',
                            ),
                            onPressed: _acting
                                ? null
                                : late
                                ? () => _act(
                                    'card_dismiss_late_delivery',
                                    revision,
                                  )
                                : () => _returnForRework(revision),
                            child: Text(
                              late ? l10n.keepCompleted : l10n.returnAction,
                            ),
                          ),
                        ),
                      Expanded(
                        child: FilledButton(
                          key: ValueKey(
                            ownerAction == 'reply'
                                ? 'task-detail-reply'
                                : 'task-detail-accept',
                          ),
                          onPressed: _acting
                              ? null
                              : ownerAction == 'reply'
                              ? () => _reply(rawOwner)
                              : () => _act(
                                  merge ? 'task_merge_worktree' : 'card_accept',
                                  revision,
                                ),
                          child: Text(
                            ownerAction == 'reply'
                                ? context.tr('reply')
                                : merge
                                ? l10n.mergeAction
                                : l10n.acceptAction,
                          ),
                        ),
                      ),
                    ],
                  ),
              ],
            ),
          ),
          if (late)
            Surface(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(l10n.pendingDelivery),
                  MarkdownContent(pending, onOpenLink: links.openUri),
                ],
              ),
            ),
          if (text(data['owner_ask']).isNotEmpty)
            Surface(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                spacing: 6,
                children: [
                  Text(
                    l10n.needsYourDecision,
                    style: TextStyle(
                      fontSize: TypeScale.secondary,
                      fontWeight: FontWeight.w600,
                      color: SailryTheme.statusColor(
                        context,
                        StatusTone.warning,
                      ),
                    ),
                  ),
                  MarkdownContent(
                    text(data['owner_ask']),
                    onOpenLink: links.openUri,
                  ),
                ],
              ),
            ),
          if (text(data['failure']).isNotEmpty)
            Surface(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                spacing: 6,
                children: [
                  Text(
                    l10n.failureHeading,
                    style: TextStyle(
                      fontSize: TypeScale.secondary,
                      fontWeight: FontWeight.w600,
                      color: SailryTheme.statusColor(
                        context,
                        StatusTone.danger,
                      ),
                    ),
                  ),
                  Text(
                    text(data['failure']),
                    style: TextStyle(
                      color: SailryTheme.statusColor(
                        context,
                        StatusTone.danger,
                      ),
                    ),
                  ),
                ],
              ),
            ),
          if (description.isNotEmpty && description != summary)
            Surface(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                spacing: 6,
                children: [
                  Text(
                    l10n.descriptionHeading,
                    style: TextStyle(
                      fontSize: TypeScale.secondary,
                      fontWeight: FontWeight.w600,
                      color: colors.onSurfaceVariant,
                    ),
                  ),
                  MarkdownContent(description, onOpenLink: links.openUri),
                ],
              ),
            ),
          if (criteria.isNotEmpty)
            Surface(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                spacing: 6,
                children: [
                  Text(
                    l10n.acceptanceCriteriaHeading,
                    style: TextStyle(
                      fontSize: TypeScale.secondary,
                      fontWeight: FontWeight.w600,
                      color: colors.onSurfaceVariant,
                    ),
                  ),
                  for (final line in criteria)
                    Row(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      spacing: 6,
                      children: [
                        Text(
                          '•',
                          style: TextStyle(color: colors.onSurfaceVariant),
                        ),
                        Expanded(
                          child: Text(
                            line,
                            style: TextStyle(
                              fontSize: TypeScale.body,
                              color: colors.onSurface,
                            ),
                          ),
                        ),
                      ],
                    ),
                ],
              ),
            ),
          if (sections.isEmpty && summary != null)
            Surface(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                spacing: 6,
                children: [
                  Text(
                    l10n.deliverySummaryHeading,
                    style: TextStyle(
                      fontSize: TypeScale.secondary,
                      fontWeight: FontWeight.w600,
                      color: colors.onSurfaceVariant,
                    ),
                  ),
                  MarkdownContent(summary, onOpenLink: links.openUri),
                ],
              ),
            ),
          for (final section in sections)
            Surface(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                spacing: 8,
                children: [
                  if (text(section['title']).isNotEmpty)
                    Text(
                      text(section['title']),
                      style: TextStyle(
                        fontSize: TypeScale.secondary,
                        fontWeight: FontWeight.w600,
                        color: colors.onSurfaceVariant,
                      ),
                    ),
                  MarkdownContent(
                    text(section['content']),
                    onOpenLink: links.openUri,
                  ),
                ],
              ),
            ),
        ],
      ),
    );
  }
}
