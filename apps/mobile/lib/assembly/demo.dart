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
  }

  final _boardItems = <Map<String, dynamic>>[];

  @override
  Map<String, dynamic> callDemoModule(
    String module,
    String action,
    Map<String, dynamic> input,
  ) {
    if (module != 'assistant') {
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
}
