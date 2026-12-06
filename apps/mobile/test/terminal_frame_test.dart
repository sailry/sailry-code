import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sailry_bridge/api/topic.dart';
import 'package:sailry_code_mobile/assembly/demo.dart';
import 'package:sailry_code_mobile/features/terminal/grid.dart';
import 'package:sailry_code_mobile/features/terminal/terminal_page.dart';
import 'package:sailry_mobile/demo/connection.dart';
import 'package:sailry_mobile/l10n/strings.dart';
import 'package:sailry_mobile/runtime/session.dart';

class _FrameStreamDemoConnection extends CodeDemoConnection {
  _FrameStreamDemoConnection({required super.translate});

  Map<String, dynamic> _current = {
    'connected': true,
    'reset': true,
    'updates': [
      {
        'kind': 'terminal_snapshot',
        'data': {
          'node': DemoConnection.hostId,
          'info': _terminalInfo(),
          'sequence': 1,
          'screen': _vtScreen('first-line\r\n'),
        },
      },
    ],
  };

  void push(Map<String, dynamic> view) {
    _current = view;
    publishDemoUpdate();
  }

  @override
  Future<TopicUpdates> watchTopic({
    required String topic,
    Object? data,
  }) async {
    if (topic != 'terminal') {
      return super.watchTopic(topic: topic, data: data);
    }
    return watchDemoTopic(() => _current);
  }
}

Map<String, dynamic> _terminalInfo() => {
  'id': 'demo-terminal',
  'worktree': 'demo-lumen-main',
  'access': 'unrestricted',
  'revision': 1,
  'status': {'kind': 'running'},
};

Map<String, dynamic> _vtScreen(
  String text, {
  int columns = 80,
  int rows = 24,
}) => {
  'columns': columns,
  'scrollback': <dynamic>[],
  'rows': <dynamic>[],
  'cursor': null,
  'vt': {
    'viewport': {
      'columns': columns,
      'rows': rows,
      'pixel_width': 0,
      'pixel_height': 0,
    },
    'bytes': utf8.encode(text),
  },
};

Map<String, dynamic> _replaceFrame(
  int sequence,
  String text, {
  int columns = 80,
  int rows = 24,
}) => {
  'connected': true,
  'reset': false,
  'updates': [
    {
      'kind': 'terminal_frame',
      'data': {
        'node': DemoConnection.hostId,
        'info': _terminalInfo(),
        'sequence': sequence,
        // Real Harness TerminalScreenScreenUpdate wire encoding:
        // externally tagged {"replace": {"screen": ...}}.
        'screen': {
          'replace': {
            'screen': _vtScreen(text, columns: columns, rows: rows),
          },
        },
      },
    },
  ],
};

String _renderedText(WidgetTester tester) {
  final painters = tester
      .widgetList<CustomPaint>(find.byType(CustomPaint))
      .map((widget) => widget.painter)
      .whereType<TerminalGridPainter>();
  final lines = painters
      .map((painter) => terminalLines(painter.screen))
      .expand((v) => v);
  return lines
      .map(
        (row) => terminalSelection([row], (row: 0, column: 0), (
          row: 0,
          column: 499,
        )),
      )
      .map((line) => line.trim())
      .where((line) => line.isNotEmpty)
      .join('\n');
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  testWidgets(
    'terminal applies consecutive real-encoded incremental frames without resetting same-size viewport',
    (tester) async {
      late _FrameStreamDemoConnection conn;
      final session = AppSession.test(
        createDemo: ({required translate}) {
          conn = _FrameStreamDemoConnection(translate: translate);
          return conn;
        },
        initialize: () async => fail('Terminal opened native transport'),
      );
      final host = await session.pairPin('888888');
      await tester.pumpWidget(
        MaterialApp(
          localizationsDelegates: AppLocalizations.localizationsDelegates,
          supportedLocales: AppLocalizations.supportedLocales,
          home: SessionScope(
            session: session,
            child: TerminalPage(
              hostId: host.id,
              worktreeId: 'demo-lumen-main',
              title: 'zsh',
            ),
          ),
        ),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 200));
      expect(_renderedText(tester), contains('first-line'));

      // First incremental frame (same viewport 80x24) encoded as {"replace":{"screen":...}}.
      conn.push(_replaceFrame(2, 'second-line\r\n'));
      await tester.pump();
      final afterFirst = _renderedText(tester);
      expect(afterFirst, contains('first-line'));
      expect(afterFirst, contains('second-line'));

      // Second incremental frame (same viewport 80x24) must preserve all prior output too.
      conn.push(_replaceFrame(3, 'third-line\r\n'));
      await tester.pump();
      final afterSecond = _renderedText(tester);
      expect(afterSecond, contains('first-line'));
      expect(afterSecond, contains('second-line'));
      expect(afterSecond, contains('third-line'));

      // A resized frame (40x12) resets the emulator and shows its fresh content.
      conn.push(_replaceFrame(4, 'resized-line\r\n', columns: 40, rows: 12));
      await tester.pump();
      final afterResize = _renderedText(tester);
      expect(afterResize, contains('resized-line'));
      expect(afterResize, isNot(contains('first-line')));

      await tester.pumpWidget(const SizedBox.shrink());
      await session.close();
      session.dispose();
    },
  );
}
