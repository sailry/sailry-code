import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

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

String _taskReportCacheKey(HostConnection desktop, int id) =>
    '${desktop.cacheScope}detail/assistant_task_report/$id';

final Expando<List<Map<String, dynamic>>> _boardItemsCache = Expando();
final Expando<String> _boardVersionCache = Expando();
final Expando<Future<Map<String, dynamic>>> _inflightBoards = Expando();
final Expando<Map<int, Map<String, dynamic>>> _taskReportsCache = Expando();

const _maxCachedTaskReports = 32;

Map<int, Map<String, dynamic>> _taskReportsFor(HostConnection desktop) =>
    _taskReportsCache[desktop] ??= <int, Map<String, dynamic>>{};

void _putTaskReport(
  HostConnection desktop,
  int id,
  Map<String, dynamic> report,
) {
  final cache = _taskReportsFor(desktop);
  cache.remove(id);
  cache[id] = report;
  while (cache.length > _maxCachedTaskReports) {
    cache.remove(cache.keys.first);
  }
}

List<Map<String, dynamic>>? _hydrateBoardCache(
  HostConnection desktop,
  Map<String, dynamic>? stored,
) {
  if (stored == null || stored['items'] is! List) return null;
  final items = objects(stored['items']);
  _boardItemsCache[desktop] = items;
  final version = text(stored['version']);
  if (version.isNotEmpty) {
    _boardVersionCache[desktop] = version;
  }
  return items;
}

void _storeBoardCache(
  HostConnection desktop,
  List<Map<String, dynamic>> items,
  String version,
) {
  _boardItemsCache[desktop] = items;
  _boardVersionCache[desktop] = version.isEmpty ? null : version;
  final entry = <String, dynamic>{
    if (version.isNotEmpty) 'version': version,
    'items': items,
  };
  desktop.cache?.put(_boardCacheKey(desktop), entry, raw: jsonEncode(entry));
}

/// Returns the most recently fetched board items for [desktop], if cached.
List<Map<String, dynamic>>? cachedAssistantBoardItems(HostConnection desktop) {
  final mem = _boardItemsCache[desktop];
  if (mem != null) return mem;
  final stored = desktop.cache?.peek<Map<String, dynamic>>(
    _boardCacheKey(desktop),
  );
  return _hydrateBoardCache(desktop, stored);
}

/// Restores cached board items for [desktop] from memory or persisted [QueryCache].
Future<List<Map<String, dynamic>>?> restoreAssistantBoardItems(
  HostConnection desktop,
) async {
  final immediate = cachedAssistantBoardItems(desktop);
  if (immediate != null) return immediate;
  final stored = await desktop.cache?.read(_boardCacheKey(desktop), jsonObject);
  final current = _boardItemsCache[desktop];
  if (current != null) return current;
  return _hydrateBoardCache(desktop, stored);
}

/// Clears cached board items for [desktop] after a mutation (e.g. accept/return).
void invalidateAssistantBoardCache(HostConnection desktop) {
  _boardItemsCache[desktop] = null;
  _boardVersionCache[desktop] = null;
  unawaited(desktop.cache?.removeScope(_boardCacheKey(desktop)));
}

Map<String, dynamic>? _hydrateTaskReportCache(
  HostConnection desktop,
  int id,
  Map<String, dynamic>? stored,
) {
  if (stored == null || stored['id'] != id) return null;
  _putTaskReport(desktop, id, stored);
  return stored;
}

/// Returns the most recently fetched task report for [desktop] and [id], if cached.
Map<String, dynamic>? cachedTaskReport(HostConnection desktop, int id) {
  if (id <= 0) return null;
  final reports = _taskReportsCache[desktop];
  final mem = reports?.remove(id);
  if (mem != null) {
    reports![id] = mem;
    return mem;
  }
  final stored = desktop.cache?.peek<Map<String, dynamic>>(
    _taskReportCacheKey(desktop, id),
  );
  return _hydrateTaskReportCache(desktop, id, stored);
}

/// Restores a cached task report for [desktop] and [id] from memory or disk.
Future<Map<String, dynamic>?> restoreTaskReport(
  HostConnection desktop,
  int id,
) async {
  if (id <= 0) return null;
  final immediate = cachedTaskReport(desktop, id);
  if (immediate != null) return immediate;
  final stored = await desktop.cache?.read(
    _taskReportCacheKey(desktop, id),
    jsonObject,
  );
  final current = _taskReportsCache[desktop]?[id];
  if (current != null) return current;
  return _hydrateTaskReportCache(desktop, id, stored);
}

/// Clears a cached task report for [desktop] and [id] after a mutation or denial.
void invalidateTaskReportCache(HostConnection desktop, int id) {
  if (id <= 0) return;
  _taskReportsCache[desktop]?.remove(id);
  unawaited(desktop.cache?.removeScope(_taskReportCacheKey(desktop, id)));
}

Future<Map<String, dynamic>> readAssistantBoard(HostConnection desktop) {
  final existing = _inflightBoards[desktop];
  if (existing != null) return existing;
  final future = _readAssistantBoardUncached(desktop);
  _inflightBoards[desktop] = future;
  return future.whenComplete(() {
    if (identical(_inflightBoards[desktop], future)) {
      _inflightBoards[desktop] = null;
    }
  });
}

Future<Map<String, dynamic>> _readAssistantBoardUncached(
  HostConnection desktop,
) async {
  if (_boardItemsCache[desktop] == null && desktop.cache != null) {
    await restoreAssistantBoardItems(desktop);
  }
  for (var attempt = 0; ; attempt++) {
    final bytes = BytesBuilder(copy: false);
    String? snapshot;
    int? total;
    int? pageSize;
    try {
      while (true) {
        final cachedItems = _boardItemsCache[desktop];
        final cachedVersion = cachedItems != null
            ? _boardVersionCache[desktop]
            : null;
        final page = await readAssistantData(desktop, 'command_center_list', {
          'summary_only': true,
          if (snapshot == null &&
              cachedVersion != null &&
              cachedVersion.isNotEmpty)
            'since_version': cachedVersion,
          'snapshot': ?snapshot,
          if (snapshot != null) 'offset': bytes.length,
        });
        if (snapshot == null &&
            page['unchanged'] == true &&
            cachedItems != null) {
          final version = text(page['version'], cachedVersion ?? '');
          if (version.isNotEmpty) {
            _boardVersionCache[desktop] = version;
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
            _storeBoardCache(
              desktop,
              objects(page['items']),
              text(page['version']),
            );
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
          final board = jsonDecode(utf8.decode(bytes.takeBytes()));
          if (board is Map<String, dynamic> && board['items'] is List) {
            _storeBoardCache(
              desktop,
              objects(board['items']),
              text(board['version']),
            );
            return board;
          }
          throw const CommandFailure('outcome_unknown');
        }
      }
    } on FormatException {
      throw const CommandFailure('outcome_unknown');
    } on CommandFailure catch (error) {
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
  try {
    final report = await readAssistantData(desktop, 'task_report', key);
    final id = report['id'];
    if (id is! int ||
        id <= 0 ||
        key['item'] != null && id != key['item'] ||
        key['session'] != null && report['session'] != key['session']) {
      throw const CommandFailure('outcome_unknown');
    }
    _putTaskReport(desktop, id, report);
    desktop.cache?.put(
      _taskReportCacheKey(desktop, id),
      report,
      raw: jsonEncode(report),
    );
    return report;
  } on CommandFailure catch (error) {
    final itemId = key['item'];
    if (error.code == 'not_found') {
      if (itemId is int && itemId > 0) {
        invalidateTaskReportCache(desktop, itemId);
      }
      return null;
    }
    if (error.code == 'permission_denied' && itemId is int && itemId > 0) {
      invalidateTaskReportCache(desktop, itemId);
    }
    rethrow;
  }
}
