import 'dart:convert';

import 'package:sailry_bridge/api/topic.dart';
import 'package:sailry_mobile/demo/connection.dart';
import 'package:sailry_mobile/runtime/json.dart';
import 'package:sailry_mobile/runtime/session.dart';

/// In-memory examples for the Code contact directory and task review commands.
class CodeDemoConnection extends DemoConnection {
  CodeDemoConnection({required super.translate}) {
    final roles = <Map<String, dynamic>>[
      {
        'id': 'demo-role-general',
        'revision': 1,
        'key': 'general-assistant',
        'name': '通用助手',
        'appearance': {'icon': 'ow-bear-panda', 'color': 'blue'},
        'description': '日常问答、资料整理、任务拆解与群组统筹',
        'read_only': false,
        'model': {'provider': 'openai', 'model': 'gpt-6.1-sol', 'effort': null},
        'skills': <String>[],
        'instructions': '清晰简洁回复，遇到复杂工程任务主动拆解并协调群组成员。',
      },
      {
        'id': 'demo-role-fullstack',
        'revision': 1,
        'key': 'fullstack-engineer',
        'name': '全栈工程师',
        'appearance': {'icon': 'ow-fox-orange', 'color': 'orange'},
        'description': '编写与重构代码、实现功能需求并完成定向单测',
        'read_only': false,
        'model': {
          'provider': 'anthropic',
          'model': 'claude-sonnet-4-5',
          'effort': null,
        },
        'skills': <String>[],
        'instructions': '优先保证代码清晰可维护，改动后务必补齐并运行相关测试。',
      },
      {
        'id': 'demo-role-reviewer',
        'revision': 1,
        'key': 'code-reviewer',
        'name': '代码审查官',
        'appearance': {'icon': 'ow-dog-husky', 'color': 'indigo'},
        'description': '审查代码正确性、安全隐患与边界条件',
        'read_only': true,
        'model': {
          'provider': 'deepseek',
          'model': 'deepseek-reasoner',
          'effort': null,
        },
        'skills': <String>[],
        'instructions': '仅做只读审查，优先指出高风险安全缺陷与逻辑漏洞。',
      },
    ];
    seedDirectory(
      roles: roles,
      teams: [
        {
          'id': 'demo-team-dev',
          'revision': 1,
          'key': 'dev-squad',
          'name': '开发群组',
          'appearance': {'icon': 'profile', 'color': 'blue'},
          'description': '通用助手统筹，全栈工程师与代码审查官协同交付',
          'instructions': '先评估改动影响面，再分工实现与只读复审。',
          'members': [
            'demo-role-general',
            'demo-role-fullstack',
            'demo-role-reviewer',
          ],
          'lead': 'demo-role-general',
          'member_models': <String, dynamic>{},
        },
      ],
    );

    final squad = addDemoSession(
      id: 'demo-squad-dev',
      project: null,
      worktree: 'demo-workspace',
      title: '开发群组',
      association: {
        'namespace': 'sailry-code',
        'kind': 'squad_desk',
        'id': 'demo-team-dev',
        'directory': 'team',
      },
      roles: {
        'execution': 'team',
        'team': {'id': 'demo-team-dev', 'revision': 1},
        'profiles': List<Map<String, dynamic>>.from(roles),
        'models': <String, dynamic>{},
      },
    );
    addDemoTurn(
      squad,
      '帮我复审下 lumen-web 的登录表单无障碍和权限边界',
      '已安排开发群组完成只读复审：[任务 #T-17](sailry-task://17) 发现一处低风险焦点管理建议，已提交交付报告等待你的验收。',
    );
    setDemoLane('demo-squad-dev', 'waiting');

    final fullstack = addDemoSession(
      id: 'demo-bot-fullstack',
      project: null,
      worktree: 'demo-workspace',
      title: '全栈工程师',
      association: {
        'namespace': 'sailry-code',
        'kind': 'bot_desk',
        'id': 'demo-role-fullstack',
        'directory': 'role',
      },
      roles: {
        'execution': 'team',
        'team': null,
        'profiles': [roles[1]],
        'models': <String, dynamic>{},
      },
    );
    addDemoTurn(
      fullstack,
      '把移动端 Bots 列表对齐到会话样式，并加上左滑操作',
      '已完成列表样式复用和左滑菜单适配，正在整理回归测试结果。',
    );
    setDemoLane('demo-bot-fullstack', 'running');

    final general = addDemoSession(
      id: 'demo-bot-general',
      project: null,
      worktree: 'demo-workspace',
      title: '通用助手',
      association: {
        'namespace': 'sailry-code',
        'kind': 'bot_desk',
        'id': 'demo-role-general',
        'directory': 'role',
      },
      roles: {
        'execution': 'team',
        'team': null,
        'profiles': [roles[0]],
        'models': <String, dynamic>{},
      },
    );
    addDemoTurn(
      general,
      '今天有哪些需要我验收的事项？',
      '目前有 1 项待验收任务 #T-17，点击顶部提醒即可直接查看并确认。',
    );
    object(general['activity'])['attention'] = {'unread': true};

    final reviewer = addDemoSession(
      id: 'demo-bot-reviewer',
      project: null,
      worktree: 'demo-workspace',
      title: '代码审查官',
      association: {
        'namespace': 'sailry-code',
        'kind': 'bot_desk',
        'id': 'demo-role-reviewer',
        'directory': 'role',
      },
      roles: {
        'execution': 'team',
        'team': null,
        'profiles': [roles[2]],
        'models': <String, dynamic>{},
      },
    );
    addDemoTurn(reviewer, '检查下最近的提交有没有阻断性风险', '已完成 #T-15 安全基线审查，未发现阻断性安全漏洞。');

    _boardItems.addAll([
      {
        'id': 17,
        'revision': 2,
        'title': 'lumen-web 登录表单无障碍与权限复审',
        'status': 'in_review',
        'owner': 'team:demo-team-dev',
        'team': 'demo-team-dev',
        'project': 'demo-lumen',
        'origin_session': 'demo-squad-dev',
        'owner_ask': '请确认登录表单的键盘焦点方案。',
        'owner_action': 'confirm',
        'delivery':
            '已完成 `src/pages/Login.tsx` 与 `src/styles/login.css` 只读复审，未发现阻断性权限绕过；建议补充键盘焦点可见态。',
        'work': {'session': 'demo-login', 'worktree': 'demo-lumen-main'},
      },
      {
        'id': 16,
        'revision': 1,
        'title': '移动端 Bot-First 导航与聊天化改造',
        'status': 'in_progress',
        'owner': 'role:demo-role-fullstack',
        'project': 'demo-lumen',
        'origin_session': 'demo-bot-fullstack',
        'progress': '已完成 4-Tab 架构、折叠模型选择器与左滑菜单，正在执行回归测试。',
        'work': {'session': 'demo-notes', 'worktree': 'demo-notes-main'},
      },
      {
        'id': 15,
        'revision': 3,
        'title': '安全基线与只读代码审查',
        'status': 'done',
        'owner': 'role:demo-role-reviewer',
        'project': 'demo-notes',
        'origin_session': 'demo-bot-reviewer',
        'delivery': '所有权限边界检查通过，无阻断性安全风险。',
        'work': {'session': 'demo-notes', 'worktree': 'demo-notes-main'},
      },
    ]);
    _terminalText = '${translate('demoTerminalWelcome')}\r\n';
  }

  final _boardItems = <Map<String, dynamic>>[];
  bool _staged = false;
  bool _committed = false;
  String _branch = 'feature/sign-in';
  String _terminalText = '';
  String _terminalCwd = '';
  final _terminalInput = <int>[];
  final _terminalHistory = <String>[];
  int _terminalHistoryIndex = 0;
  final _terminalViewport = <String, int>{'columns': 80, 'rows': 24};
  Map<String, dynamic> _terminalAppearance = {};
  int _terminalRevision = 1;
  bool _terminalRunning = true;

  Map<String, dynamic> get _terminal => {
    'id': 'demo-terminal',
    'worktree': 'demo-lumen-main',
    'title': 'zsh',
    'access': 'unrestricted',
    'status': {'kind': _terminalRunning ? 'running' : 'closed'},
    'owner': DemoConnection.controllerId,
    'revision': _terminalRevision,
  };

  String get _terminalScreen {
    final input = String.fromCharCodes(_terminalInput);
    return '\x1b[2J\x1b[H${_terminalText}alex@MacBook-Pro lumen-web % $input';
  }

  @override
  void augmentDemoSnapshot(Map<String, dynamic> snapshot) {
    snapshot['terminals'] = [if (_terminalRunning) _terminal];
  }

  @override
  Future<TopicUpdates> watchTopic({
    required String topic,
    Object? data,
  }) async {
    if (topic != 'terminal') {
      return super.watchTopic(topic: topic, data: data);
    }
    return watchDemoTopic(
      () => {
        'connected': _terminalRunning,
        'reset': true,
        'updates': [
          {
            'kind': 'terminal_snapshot',
            'data': {
              'node': DemoConnection.hostId,
              'info': _terminal,
              'sequence': _terminalRevision,
              'screen': {
                ..._terminalAppearance,
                'vt': {
                  'viewport': _terminalViewport,
                  'bytes': utf8.encode(_terminalScreen),
                },
              },
            },
          },
        ],
      },
    );
  }

  @override
  Map<String, dynamic> callDemoModule(
    String module,
    String action,
    Map<String, dynamic> input,
  ) {
    if (module == 'git') {
      return _callDemoGit(action, input);
    }
    if (module == 'worktrees') {
      return _callDemoWorktrees(action);
    }
    if (module == 'terminal') {
      return _callDemoTerminal(action, input);
    }
    if (module != 'tasks') {
      return super.callDemoModule(module, action, input);
    }
    switch (action) {
      case 'command_center_list':
        return {'items': List<Map<String, dynamic>>.from(_boardItems)};
      case 'task_report':
        final id = number(input['item']).toInt();
        final sessionKey = text(input['session']).trim();
        final workKey = text(input['work']).trim();
        final found = _boardItems.where((it) {
          if (id > 0 && number(it['id']).toInt() == id) return true;
          final work = object(it['work']);
          if (sessionKey.isNotEmpty && text(work['session']) == sessionKey) {
            return true;
          }
          if (workKey.isNotEmpty && text(work['id']) == workKey) {
            return true;
          }
          return false;
        }).firstOrNull;
        if (found == null) throw const CommandFailure('not_found');
        final work = object(found['work']);
        return {
          'id': found['id'],
          'revision': found['revision'],
          'title': found['title'],
          'status': found['status'],
          'owner': found['owner'],
          'project': found['project'],
          'session': work['session'],
          'worktree': work['worktree'],
          'needs_owner_review': found['status'] == 'in_review',
          if (found['owner_action'] != null)
            'owner_action': found['owner_action'],
          'owner_ask': found['owner_ask'] ?? '',
          'delivery': found['delivery'] ?? '',
          'progress': found['progress'] ?? '',
          'sections': [
            {
              'title': '审查结论与交付摘要',
              'content': text(
                found['delivery'],
                text(found['progress'], '正在推进中。'),
              ),
            },
          ],
        };
      case 'card_accept':
      case 'card_return':
        final id = number(input['item']).toInt();
        final item = _boardItems.firstWhere((item) => item['id'] == id);
        if (item['status'] != 'in_review' ||
            input['revision'] != item['revision']) {
          throw StateError('Task review has changed');
        }
        final rework = action == 'card_return';
        if (rework && text(input['note']).trim().isEmpty) {
          throw StateError('Revision note is required');
        }
        item['status'] = rework ? 'in_progress' : 'done';
        item['owner_ask'] = '';
        item.remove('owner_action');
        item['revision'] = number(item['revision']).toInt() + 1;
        setDemoLane(text(item['origin_session']), rework ? 'running' : 'idle');
        return item;
      default:
        throw UnsupportedError('Unsupported demo assistant action');
    }
  }

  Map<String, dynamic> _callDemoGit(
    String action,
    Map<String, dynamic> data,
  ) {
    switch (action) {
      case 'inspect_git':
        return {
          'kind': 'ready',
          'branch': _branch,
          'head': 'a12b34c56d78e90f',
          'index_revision': 'demo-1',
          'entries': [
            if (!_committed)
              {
                'path': 'src/styles/login.css',
                if (_staged) 'staged': 'modified' else 'unstaged': 'modified',
                'diff': {'additions': 2, 'deletions': 2},
                '${_staged ? 'staged' : 'unstaged'}_diff': {
                  'additions': 2,
                  'deletions': 2,
                },
              },
          ],
        };
      case 'list_git_branches':
        return {
          'current': _branch,
          'entries': [
            {'name': _branch, 'current': true, 'remote': false},
            {'name': 'main', 'current': _branch == 'main', 'remote': false},
          ],
          'sync': {
            'upstream': 'origin/$_branch',
            'ahead': _committed ? 2 : 1,
            'behind': 0,
          },
        };
      case 'read_git_diff':
        return {
          'path': 'src/styles/login.css',
          'text':
              '@@ -1,4 +1,4 @@\n .login-form {\n-  gap: 12px;\n+  gap: 20px;\n }\n-  height: 36px;\n+  min-height: 44px;\n',
          'additions': 2,
          'deletions': 2,
          'format': 'unified',
        };
      case 'read_git_log':
        return {
          'entries': [
            {
              'id': 'a12b34c56d78e90f',
              'message': translate('demoConversationTitle'),
              'author': 'Alex Rivera',
              'timestamp': DateTime.now().millisecondsSinceEpoch ~/ 1000 - 3600,
              'references': ['heads/$_branch'],
            },
          ],
        };
      case 'update_git_index':
        _staged = data['operation'] == 'stage';
        return <String, dynamic>{};
      case 'create_git_commit':
        _committed = true;
        return <String, dynamic>{};
      case 'switch_git_branch':
        _branch = text(data['name'], 'main');
        return <String, dynamic>{};
      default:
        throw UnsupportedError('Unsupported demo git action: $action');
    }
  }

  Map<String, dynamic> _callDemoWorktrees(String action) {
    if (action == 'list_worktrees') {
      return {
        'entries': [
          {
            'path': demoProjectPath,
            'branch': _branch,
            'head': 'a12b34c56d78e90f',
            'main': true,
          },
        ],
      };
    }
    throw UnsupportedError('Unsupported demo worktrees action: $action');
  }

  Map<String, dynamic> _callDemoTerminal(
    String action,
    Map<String, dynamic> data,
  ) {
    switch (action) {
      case 'read_terminal_settings':
        return {
          'revision': 0,
          'shell': '',
          'shell_arguments': <String>[],
          'environment': <String, String>{},
        };
      case 'open_terminal':
      case 'create_terminal':
        if (!_terminalRunning) {
          if (action == 'open_terminal') {
            throw StateError('Demo terminal has ended');
          }
          _terminalRunning = true;
          _terminalRevision++;
          _terminalText = '${translate('demoTerminalWelcome')}\r\n';
          _terminalInput.clear();
          publishDemoUpdate();
        }
        _resizeTerminal(data['viewport']);
        _terminalAppearance = object(data['appearance']);
        return _terminal;
      case 'close_terminal':
      case 'close_ssh_terminal':
        if (!_terminalRunning || data['terminal'] != _terminal['id']) {
          throw StateError('Demo terminal has ended');
        }
        _terminalRunning = false;
        _terminalRevision++;
        publishDemoUpdate();
        return _terminal;
      case 'claim_terminal':
        if (data['expected_revision'] != _terminalRevision) {
          throw StateError('Demo terminal ownership changed');
        }
        _terminalRevision++;
        publishDemoUpdate();
        return _terminal;
      case 'resize_terminal':
        _resizeTerminal(data['viewport']);
        publishDemoUpdate();
        return <String, dynamic>{};
      case 'set_terminal_appearance':
        _terminalAppearance = object(data['appearance']);
        return <String, dynamic>{};
      case 'input_terminal':
        for (final item in objects(data['inputs'])) {
          final inserted =
              text(object(item['text'])['text']) +
              text(object(item['paste'])['text']);
          final runes = inserted.runes.toList();
          for (var i = 0; i < runes.length; i++) {
            final code = runes[i];
            if (code == 13) {
              if (i + 1 < runes.length && runes[i + 1] == 10) i++;
              _submitTerminalLine();
            } else if (code == 10) {
              _submitTerminalLine();
            } else if (code == 8 || code == 127) {
              if (_terminalInput.isNotEmpty) _terminalInput.removeLast();
            } else if (code >= 32) {
              _terminalInput.add(code);
            }
          }
          final event = object(object(item['key'])['event']);
          final key = text(event['key']);
          final keyAction = text(event['action'], 'press');
          if (keyAction == 'release') continue;
          if (key == 'enter') {
            _submitTerminalLine();
          } else if (key == 'backspace' && _terminalInput.isNotEmpty) {
            _terminalInput.removeLast();
          } else if (key == 'arrow_up' && _terminalHistory.isNotEmpty) {
            if (_terminalHistoryIndex > 0) _terminalHistoryIndex--;
            _terminalInput
              ..clear()
              ..addAll(_terminalHistory[_terminalHistoryIndex].runes);
          } else if (key == 'arrow_down' && _terminalHistory.isNotEmpty) {
            if (_terminalHistoryIndex < _terminalHistory.length - 1) {
              _terminalHistoryIndex++;
              _terminalInput
                ..clear()
                ..addAll(_terminalHistory[_terminalHistoryIndex].runes);
            } else {
              _terminalHistoryIndex = _terminalHistory.length;
              _terminalInput.clear();
            }
          }
        }
        publishDemoUpdate();
        return <String, dynamic>{};
      default:
        throw UnsupportedError('Unsupported demo terminal action: $action');
    }
  }

  void _resizeTerminal(Object? value) {
    final viewport = object(value);
    if (viewport.isEmpty) return;
    _terminalViewport['columns'] = number(
      viewport['columns'],
      _terminalViewport['columns']!,
    ).toInt().clamp(1, 500);
    _terminalViewport['rows'] = number(
      viewport['rows'],
      _terminalViewport['rows']!,
    ).toInt().clamp(1, 200);
  }

  void _submitTerminalLine() {
    final line = String.fromCharCodes(_terminalInput).trim();
    _terminalInput.clear();
    _terminalText += 'alex@MacBook-Pro lumen-web % $line\r\n';
    if (line.isEmpty) return;
    _terminalHistory.add(line);
    _terminalHistoryIndex = _terminalHistory.length;
    if (line == 'clear') {
      _terminalText = '';
      return;
    }
    if (line == 'pwd') {
      final path = _terminalCwd.isEmpty
          ? demoProjectPath
          : '$demoProjectPath/$_terminalCwd';
      _terminalText += '$path\r\n';
      return;
    }
    if (line.startsWith('cd ')) {
      final target = line.substring(3).trim();
      if (target.isEmpty || target == '~' || target == demoProjectPath) {
        _terminalCwd = '';
      } else if (target == '..') {
        final idx = _terminalCwd.lastIndexOf('/');
        _terminalCwd = idx == -1 ? '' : _terminalCwd.substring(0, idx);
      } else {
        final next = _terminalCwd.isEmpty ? target : '$_terminalCwd/$target';
        _terminalCwd = next.replaceAll(RegExp(r'^/+|/+$'), '');
      }
      return;
    }
    if (line.startsWith('echo ')) {
      var body = line.substring(5).trim();
      if (body.length >= 2 &&
          ((body.startsWith('"') && body.endsWith('"')) ||
              (body.startsWith("'") && body.endsWith("'")))) {
        body = body.substring(1, body.length - 1);
      }
      _terminalText += '$body\r\n';
      return;
    }
    if (line == 'ls') {
      final prefix = _terminalCwd.isEmpty ? '' : '$_terminalCwd/';
      final entries = <String>{};
      for (final file in demoFiles.keys) {
        if (!file.startsWith(prefix)) continue;
        final rest = file.substring(prefix.length);
        final slash = rest.indexOf('/');
        entries.add(slash == -1 ? rest : rest.substring(0, slash));
      }
      final sorted = entries.toList()..sort();
      _terminalText += '${sorted.join('  ')}\r\n';
      return;
    }
    if (line.startsWith('cat ')) {
      final rel = line.substring(4).trim();
      final key = _terminalCwd.isEmpty ? rel : '$_terminalCwd/$rel';
      final content = demoFiles[key] ?? demoFiles[rel];
      if (content != null) {
        _terminalText += '${content.replaceAll('\n', '\r\n')}\r\n';
      } else {
        _terminalText += 'cat: $rel: No such file or directory\r\n';
      }
      return;
    }
    if (line == 'git status --short' || line == 'git status') {
      if (!_committed) {
        final code = _staged ? 'M ' : ' M';
        _terminalText += '$code src/styles/login.css\r\n';
      }
      return;
    }
    _terminalText += 'demo: $line\r\n';
  }
}
