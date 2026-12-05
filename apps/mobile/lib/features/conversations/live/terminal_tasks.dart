import 'package:flutter/material.dart';

import 'package:sailry_mobile/l10n/strings.dart';
import 'package:sailry_mobile/runtime/json.dart';
import 'package:sailry_mobile/runtime/session.dart';
import 'package:sailry_mobile/ui/kit.dart';
import 'package:sailry_mobile/features/conversations/task_row.dart';
import 'package:sailry_mobile/ui/theme.dart';
import 'package:sailry_code_mobile/features/terminal/records.dart';
import 'package:sailry_code_mobile/features/terminal/terminal_page.dart';

export '../../terminal/records.dart';

class TerminalTask extends StatelessWidget {
  const TerminalTask({
    super.key,
    required this.host,
    required this.terminal,
    this.divider = true,
  });
  final HostConnection host;
  final Map<String, dynamic> terminal;
  final bool divider;

  @override
  Widget build(BuildContext context) {
    final tree = objects(
      host.snapshot['worktrees'],
    ).where((tree) => tree['id'] == terminal['worktree']).firstOrNull;
    final project = objects(
      host.snapshot['projects'],
    ).where((project) => project['id'] == tree?['project']).firstOrNull;
    final status = terminalStatus(terminal);
    final kind = object(terminal['status'])['kind'];
    final failed =
        kind == 'failed' || kind == 'exited' && status != 'completed';
    // Terminals carry no Node timestamp or unread state; only live and
    // failed processes get a dot.
    final tone = !host.connected
        ? null
        : status == 'running'
        ? StatusTone.running
        : failed
        ? StatusTone.danger
        : null;
    return TaskRow(
      key: ValueKey('terminal-task-${terminal['id']}'),
      icon: const AppIcon('terminal', size: 26),
      title: terminalTitle(terminal, translate: context.tr),
      preview: text(project?['name'], context.tr('terminal')),
      status: context.tr(failed ? 'conversationFailedStatus' : 'running'),
      tone: tone,
      divider: divider,
      onTap: () => pushPage(
        context,
        TerminalPage(
          hostId: host.id,
          terminalId: text(terminal['id']),
          worktreeId: terminal['worktree'] as String?,
          title: terminalTitle(terminal, translate: context.tr),
        ),
      ),
    );
  }
}
