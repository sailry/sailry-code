import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:sailry_bridge/bridge.dart' show BridgeFailure;
import 'package:sailry_mobile/l10n/strings.dart';
import 'package:sailry_mobile/runtime/json.dart';
import 'package:sailry_mobile/runtime/notices.dart';
import 'package:sailry_mobile/runtime/query_cache.dart' show jsonObject;
import 'package:sailry_mobile/runtime/session.dart';

String assistantFailureText(Object error, Translator translate) {
  if (error is CommandFailure && error.detail.trim().isNotEmpty) {
    return error.detail.trim();
  }
  return failureText(error, translate: translate);
}

final _snapshotId = RegExp(r'^[a-f0-9]{64}$');

Future<Map<String, dynamic>> readAssistantData(
  HostConnection desktop,
  String action,
  Map<String, dynamic> input,
) async {
  final result = await desktop.command('call_native_module', {
    'module': 'tasks',
    'scope': 'profile',
    'read_only': true,
    'action': action,
    'input': input,
  });
  final output = object(result['data'])['output'];
  if (result['kind'] != 'native_module_result' || output is! Map) {
    throw const CommandFailure('outcome_unknown');
  }
  return object(output);
}

String _boardCacheKey(HostConnection desktop) =>
    '${desktop.cacheScope}metadata/assistant_board_v1';

// Scope deletion matches prefixes. Delimit the ID so 1 cannot match 10.
String _taskReportCacheKey(HostConnection desktop, int id) =>
    '${desktop.cacheScope}detail/assistant_task_report/$id/';

final _caches = Expando<_AssistantCache>();
_AssistantCache _cache(HostConnection host) =>
    _caches[host] ??= _AssistantCache(host);

/// Retained by pages that display a snapshot beyond a host notification.
/// A normal disconnect keeps the same access. Revocation retires it forever.
Object? assistantAccess(HostConnection host) => _cache(host).access;

bool taskAccessEnded(Object? code) => const {
  'permission_denied',
  'not_found',
  'expired',
  'removed',
}.contains(code);

class _AssistantCache {
  _AssistantCache(this.host) {
    // The cache and listener share the host's lifetime.
    host.addListener(_hostChanged);
    _hostChanged();
  }

  final HostConnection host;
  Object? access = Object();
  _Board board = _Board();
  final reports = <int, Map<String, dynamic>>{};

  void _hostChanged() {
    if (host.connected) {
      access ??= Object();
      return;
    }
    final code = switch (host.error) {
      BridgeFailure failure => failure.code,
      CommandFailure failure => failure.code,
      final fault => object(fault)['code'],
    };
    if (access != null && taskAccessEnded(code)) {
      access = null;
      board = _Board();
      reports.clear();
    }
  }

  void putReport(int id, Map<String, dynamic> report) {
    reports.remove(id);
    reports[id] = report;
    if (reports.length > 32) reports.remove(reports.keys.first);
  }
}

// A mutation replaces the board, retiring both the cached version and any
// request (including a paged read) started against that version.
class _Board {
  List<Map<String, dynamic>>? items;
  String? version;
  Future<Map<String, dynamic>>? pending;

  List<Map<String, dynamic>>? hydrate(Map<String, dynamic>? stored) {
    if (stored == null || stored['items'] is! List) return null;
    version = text(stored['version']);
    return items = objects(stored['items']);
  }

  void store(
    HostConnection desktop,
    List<Map<String, dynamic>> values,
    String stamp,
  ) {
    items = values;
    version = stamp;
    final entry = <String, dynamic>{
      if (stamp.isNotEmpty) 'version': stamp,
      'items': values,
    };
    desktop.cache?.put(_boardCacheKey(desktop), entry, raw: jsonEncode(entry));
  }
}

List<Map<String, dynamic>>? cachedAssistantBoardItems(HostConnection desktop) {
  final cache = _cache(desktop);
  if (cache.access == null) return null;
  final board = cache.board;
  return board.items ??
      board.hydrate(
        desktop.cache?.peek<Map<String, dynamic>>(_boardCacheKey(desktop)),
      );
}

Future<List<Map<String, dynamic>>?> restoreAssistantBoardItems(
  HostConnection desktop,
) async {
  final cache = _cache(desktop);
  if (cache.access == null) return null;
  final board = cache.board;
  final immediate = cachedAssistantBoardItems(desktop);
  if (immediate != null) return immediate;
  final stored = await desktop.cache?.read(_boardCacheKey(desktop), jsonObject);
  if (!identical(board, cache.board)) return null;
  return board.items ?? board.hydrate(stored);
}

void invalidateAssistantBoardCache(HostConnection desktop) {
  _cache(desktop).board = _Board();
  unawaited(desktop.cache?.removeScope(_boardCacheKey(desktop)));
}

Map<String, dynamic>? cachedTaskReport(HostConnection desktop, int id) {
  final cache = _cache(desktop);
  if (id <= 0 || cache.access == null) return null;
  final report =
      cache.reports.remove(id) ??
      desktop.cache?.peek<Map<String, dynamic>>(
        _taskReportCacheKey(desktop, id),
      );
  if (report == null || report['id'] != id) return null;
  cache.putReport(id, report);
  return report;
}

Future<Map<String, dynamic>?> restoreTaskReport(
  HostConnection desktop,
  int id,
) async {
  final cache = _cache(desktop);
  final access = cache.access;
  if (id <= 0 || access == null) return null;
  final immediate = cachedTaskReport(desktop, id);
  if (immediate != null) return immediate;
  final stored = await desktop.cache?.read(
    _taskReportCacheKey(desktop, id),
    jsonObject,
  );
  if (access != cache.access) return null;
  final current = cache.reports[id];
  if (current != null) return current;
  if (stored == null || stored['id'] != id) return null;
  cache.putReport(id, stored);
  return stored;
}

void invalidateTaskReportCache(HostConnection desktop, int id) {
  if (id <= 0) return;
  _cache(desktop).reports.remove(id);
  unawaited(desktop.cache?.removeScope(_taskReportCacheKey(desktop, id)));
}

Future<Map<String, dynamic>> readAssistantBoard(HostConnection desktop) async {
  final cache = _cache(desktop);
  if (cache.access == null) throw const CommandFailure('permission_denied');
  final board = cache.board;
  return board.pending ??= _readAssistantBoardUncached(
    desktop,
    board,
  ).whenComplete(() => board.pending = null);
}

Future<Map<String, dynamic>> _readAssistantBoardUncached(
  HostConnection desktop,
  _Board board,
) async {
  void requireCurrent() {
    if (_cache(desktop).board != board) throw const CommandFailure('cancelled');
  }

  if (board.items == null && desktop.cache != null) {
    await restoreAssistantBoardItems(desktop);
    requireCurrent();
  }
  for (var attempt = 0; ; attempt++) {
    final bytes = BytesBuilder(copy: false);
    String? snapshot;
    int? total;
    int? pageSize;
    try {
      while (true) {
        final cachedItems = board.items;
        final cachedVersion = cachedItems != null ? board.version : null;
        final page = await readAssistantData(desktop, 'command_center_list', {
          'summary_only': true,
          if (snapshot == null &&
              cachedVersion != null &&
              cachedVersion.isNotEmpty)
            'since_version': cachedVersion,
          'snapshot': ?snapshot,
          if (snapshot != null) 'offset': bytes.length,
        });
        requireCurrent();
        if (snapshot == null &&
            page['unchanged'] == true &&
            cachedItems != null) {
          final version = text(page['version'], cachedVersion ?? '');
          if (version.isNotEmpty) {
            board.version = version;
          }
          return {
            'unchanged': true,
            if (version.isNotEmpty) 'version': version,
            'items': cachedItems,
          };
        }
        if (snapshot == null &&
            !page.containsKey('snapshot') &&
            !page.containsKey('chunk')) {
          if (page['items'] is List) {
            board.store(desktop, objects(page['items']), text(page['version']));
            return page;
          }
          throw const CommandFailure('outcome_unknown');
        }
        final identifier = page['snapshot'];
        final length = page['total'];
        if (identifier is! String ||
            !_snapshotId.hasMatch(identifier) ||
            snapshot != null && identifier != snapshot ||
            (page['offset'] ?? 0) != bytes.length ||
            length is! int ||
            length <= bytes.length ||
            total != null && length != total ||
            page['chunk'] is! String) {
          throw const CommandFailure('outcome_unknown');
        }
        snapshot = identifier;
        total = length;
        final part = base64Decode(page['chunk'] as String);
        pageSize ??= part.length;
        final remaining = total - bytes.length;
        if (part.isEmpty || part.length != remaining.clamp(0, pageSize)) {
          throw const CommandFailure('outcome_unknown');
        }
        bytes.add(part);
        if (bytes.length == total) {
          final decoded = jsonDecode(utf8.decode(bytes.takeBytes()));
          if (decoded is Map<String, dynamic> && decoded['items'] is List) {
            board.store(
              desktop,
              objects(decoded['items']),
              text(decoded['version']),
            );
            return decoded;
          }
          throw const CommandFailure('outcome_unknown');
        }
      }
    } on FormatException {
      throw const CommandFailure('outcome_unknown');
    } on CommandFailure catch (error) {
      requireCurrent();
      if (error.code != 'revision_conflict' || bytes.isEmpty || attempt >= 3) {
        rethrow;
      }
    }
  }
}

Future<List<Map<String, dynamic>>> loadAssistantBoardItems(
  HostConnection desktop,
) async => objects((await readAssistantBoard(desktop))['items']);

// Review is a queue, not a task status: a manually completed task can
// receive another delivery without becoming active again.
bool taskInReviewQueue(Map<String, dynamic> item) =>
    item['status'] == 'in_review' ||
    item['status'] == 'done' &&
        (item['needs_owner_review'] == true ||
            text(item['pending_delivery']).trim().isNotEmpty);

String? taskReportSummary(Map<String, dynamic> report) => [
  report['delivery'],
  report['progress'],
  report['description'],
].whereType<String>().where((value) => value.trim().isNotEmpty).firstOrNull;

Future<Map<String, dynamic>?> readTaskReport(
  HostConnection desktop,
  Map<String, dynamic> key,
) async {
  final cache = _cache(desktop);
  final access = cache.access;
  if (access == null) throw const CommandFailure('permission_denied');
  try {
    final report = await readAssistantData(desktop, 'task_report', key);
    if (access != cache.access) throw const CommandFailure('cancelled');
    final id = report['id'];
    if (id is! int ||
        id <= 0 ||
        key['item'] != null && id != key['item'] ||
        key['session'] != null && report['session'] != key['session']) {
      throw const CommandFailure('outcome_unknown');
    }
    // During a long check the same report can arrive many times. Compare
    // the full projection as permissions or project rules can change even
    // when the card revision stays the same.
    final previous = cache.reports[id];
    String? raw;
    if (previous != null &&
        previous['revision'] == report['revision'] &&
        const {
          'pending',
          'running',
        }.contains(object(report['acceptance'])['state'])) {
      raw = jsonEncode(report);
      if (raw == jsonEncode(previous)) return previous;
    }
    cache.putReport(id, report);
    desktop.cache?.put(
      _taskReportCacheKey(desktop, id),
      report,
      raw: raw ?? jsonEncode(report),
    );
    return report;
  } on CommandFailure catch (error) {
    if (access != cache.access) throw const CommandFailure('cancelled');
    final itemId = key['item'];
    if (taskAccessEnded(error.code) && itemId is int && itemId > 0) {
      invalidateTaskReportCache(desktop, itemId);
    }
    if (error.code == 'not_found') return null;
    rethrow;
  }
}
