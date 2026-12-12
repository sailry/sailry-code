import 'package:flutter/widgets.dart';

enum BotsLocale { en, zhHans, zhHant }

final class BotsL10n {
  const BotsL10n(this.locale);

  factory BotsL10n.fromLocale(Locale locale) {
    if (locale.languageCode == 'zh') {
      final traditional =
          locale.scriptCode == 'Hant' ||
          (locale.scriptCode != 'Hans' &&
              const [
                'TW',
                'HK',
                'MO',
              ].contains(locale.countryCode?.toUpperCase()));
      return BotsL10n(traditional ? BotsLocale.zhHant : BotsLocale.zhHans);
    }
    return const BotsL10n(BotsLocale.en);
  }

  static BotsL10n of(BuildContext context) => BotsL10n.fromLocale(
    Localizations.maybeLocaleOf(context) ?? const Locale('en'),
  );

  final BotsLocale locale;

  String _pick({
    required String en,
    required String zh,
    required String zhHant,
  }) => switch (locale) {
    BotsLocale.zhHans => zh,
    BotsLocale.zhHant => zhHant,
    BotsLocale.en => en,
  };

  // Bots inbox & creation
  String get newSheetTitle => _pick(en: 'New', zh: '新建', zhHant: '新增');
  String get newBot => _pick(en: 'New Bot', zh: '新建助手', zhHant: '新增助手');
  String get configureBot =>
      _pick(en: 'Configure Bot', zh: '配置助手', zhHant: '設定助手');
  String get newBotSubtitle => _pick(
    en: 'Configure portrait, role, model and instructions',
    zh: '配置专属头像、职责说明、默认模型与提示词',
    zhHant: '設定專屬頭像、職責說明、預設模型與提示詞',
  );
  String get newGroup => _pick(en: 'New group', zh: '新建群组', zhHant: '新增群組');
  String get configureGroup =>
      _pick(en: 'Configure group', zh: '配置群组', zhHant: '設定群組');
  String get newGroupSubtitle => _pick(
    en: 'Combine multiple Bots with a group lead',
    zh: '编排多个助手协作，指定组长与成员模型',
    zhHant: '編排多個助手協作，指定組長與成員模型',
  );
  String get newChatSubtitle => _pick(
    en: 'Start a new ad-hoc conversation',
    zh: '发起一条新的临时对话',
    zhHant: '發起一條新的臨時對話',
  );
  String get openChat => _pick(en: 'Open chat', zh: '打开对话', zhHant: '開啟對話');
  String get startFreshSession =>
      _pick(en: 'Start fresh session', zh: '开启新会话', zhHant: '開啟新對話');
  String memberCount(int count) =>
      _pick(en: '$count members', zh: '$count 位成员', zhHant: '$count 位成員');
  String get botDefaultSubtitle => _pick(
    en: 'Tap to chat, swipe left for actions',
    zh: '点此开始对话，左滑可新建或设置',
    zhHant: '點此開始對話，左滑可新增或設定',
  );
  String get generalAssistantName =>
      _pick(en: 'General Assistant', zh: '通用助手', zhHant: '通用助手');
  String get generalAssistantSubtitle => _pick(
    en: 'Tasks and group coordination',
    zh: '统筹任务与群组协作',
    zhHant: '統籌任務與群組協作',
  );
  String needsAttentionCount(int total) => _pick(
    en: 'Needs attention ($total)',
    zh: '待你处理 ($total)',
    zhHant: '待你處理 ($total)',
  );
  String get searchHint => _pick(
    en: 'Search Bots, groups or messages',
    zh: '搜索助手、群组或消息',
    zhHant: '搜尋助手、群組或訊息',
  );
  String get newBotOrGroupTooltip =>
      _pick(en: 'New Bot or group', zh: '新建助手或群组', zhHant: '新增助手或群組');
  String get noMatchingBotsOrGroups => _pick(
    en: 'No matching Bots or groups',
    zh: '没有匹配的助手或群组',
    zhHant: '沒有符合的助手或群組',
  );
  String get emptyBotsOrGroups => _pick(
    en: 'No Bots or groups yet, tap + to create',
    zh: '还没有助手或群组，点右上角 + 新建',
    zhHant: '還沒有助手或群組，點右上角 + 新增',
  );
  String get filterAll => _pick(en: 'All', zh: '全部', zhHant: '全部');
  String get filterPending => _pick(en: 'Pending', zh: '待处理', zhHant: '待處理');
  String get filterUnread => _pick(en: 'Unread', zh: '未读', zhHant: '未讀');
  String get filterGroups => _pick(en: 'Groups', zh: '群组', zhHant: '群組');
  String get actionNeeded =>
      _pick(en: 'Action needed', zh: '待你处理', zhHant: '待你處理');
  String get swipeNewSession => _pick(en: 'New', zh: '新会话', zhHant: '新對話');
  String get swipeSettings => _pick(en: 'Settings', zh: '设置', zhHant: '設定');

  // Contact resolution
  String get removedBot =>
      _pick(en: 'Removed Bot', zh: '已移除助手', zhHant: '已移除助手');
  String get groupFallbackName => _pick(en: 'Group', zh: '群组', zhHant: '群組');
  String get removedGroup =>
      _pick(en: 'Removed Group', zh: '已移除群组', zhHant: '已移除群組');

  // Bot conversation settings & tasks sheet
  String get tasksAndDetails =>
      _pick(en: 'Tasks & details', zh: '任务与详情', zhHant: '任務與詳情');
  String groupSummary(int count) => _pick(
    en: 'Group · $count members',
    zh: '群组 · $count 位成员',
    zhHant: '群組 · $count 位成員',
  );
  String get botConversation =>
      _pick(en: 'Bot conversation', zh: '助手专属会话', zhHant: '助手專屬對話');
  String get memberModels =>
      _pick(en: 'Member models', zh: '成员模型', zhHant: '成員模型');
  String get currentModel => _pick(en: 'Model', zh: '当前模型', zhHant: '目前模型');
  String get smartPermissions =>
      _pick(en: 'Smart permissions', zh: '智能权限', zhHant: '智慧權限');
  String get smartPermissionsSubtitle => _pick(
    en: 'Project auto-approved; owner approves the rest',
    zh: '自动审批项目权限，其余由负责人审批',
    zhHant: '自動審批專案權限，其餘由負責人審批',
  );
  String get statReview => _pick(en: 'Review', zh: '待验收', zhHant: '待驗收');
  String get statRunning => _pick(en: 'Running', zh: '进行中', zhHant: '進行中');
  String get statDone => _pick(en: 'Done', zh: '已完成', zhHant: '已完成');
  String get noLinkedTasks =>
      _pick(en: 'No linked tasks yet', zh: '暂无关联任务', zhHant: '暫無關聯任務');
  String get hideCancelledTasks =>
      _pick(en: 'Hide cancelled', zh: '隐藏已取消任务', zhHant: '隱藏已取消任務');
  String showCancelledTasks(int count) => _pick(
    en: 'Show cancelled ($count)',
    zh: '查看已取消任务 ($count)',
    zhHant: '查看已取消任務 ($count)',
  );

  // Task statuses & detail page
  String taskStatusLabel(String status) => switch (status) {
    'todo' => _pick(en: 'To Do', zh: '待处理', zhHant: '待處理'),
    'in_progress' => _pick(en: 'In Progress', zh: '进行中', zhHant: '進行中'),
    'in_review' => _pick(en: 'In Review', zh: '待验收', zhHant: '待驗收'),
    'done' => _pick(en: 'Done', zh: '已完成', zhHant: '已完成'),
    'failed' => _pick(en: 'Failed', zh: '失败', zhHant: '失敗'),
    'cancelled' => _pick(en: 'Cancelled', zh: '已取消', zhHant: '已取消'),
    _ => status,
  };
  String get pendingDelivery =>
      _pick(en: 'Delivery awaiting review', zh: '待审交付', zhHant: '待審交付');
  String? deliveryCheckStatus(String state) => switch (state) {
    'pending' => _pick(
      en: 'Delivery checks pending',
      zh: '等待交付检查',
      zhHant: '等待交付檢查',
    ),
    'running' => _pick(
      en: 'Running delivery checks',
      zh: '正在检查交付',
      zhHant: '正在檢查交付',
    ),
    'blocked' => _pick(
      en: 'Delivery checks required',
      zh: '交付需要重新检查',
      zhHant: '交付需要重新檢查',
    ),
    'failed' => _pick(
      en: 'Delivery checks failed',
      zh: '交付检查未通过',
      zhHant: '交付檢查未通過',
    ),
    'passed' => _pick(
      en: 'Delivery checks passed',
      zh: '交付检查已通过',
      zhHant: '交付檢查已通過',
    ),
    _ => null,
  };
  String get runDeliveryChecks =>
      _pick(en: 'Run checks', zh: '运行检查', zhHant: '執行檢查');
  String get keepCompleted =>
      _pick(en: 'Keep completed', zh: '保留完成状态', zhHant: '保留完成狀態');
  String get taskMergedToast =>
      _pick(en: 'Task merged', zh: '已合并', zhHant: '已合併');
  String get taskMergedWorktreeKeptToast => _pick(
    en: 'Merged and kept the worktree',
    zh: '已合并，工作树已保留',
    zhHant: '已合併，工作樹已保留',
  );
  String get taskReturnedToast =>
      _pick(en: 'Returned for revision', zh: '已退回修改', zhHant: '已退回修改');
  String get taskAcceptedToast =>
      _pick(en: 'Task accepted', zh: '已确认验收通过', zhHant: '已確認驗收通過');
  String get returnForRevisionTitle =>
      _pick(en: 'Return for revision', zh: '退回重做', zhHant: '退回重做');
  String get revisionNoteLabel =>
      _pick(en: 'Revision note', zh: '修改意见', zhHant: '修改意見');
  String get revisionNoteHint => _pick(
    en: 'Describe what needs changes',
    zh: '说明需要补充或修正的问题',
    zhHant: '說明需要補充或修正的問題',
  );
  String get confirmReturnAction =>
      _pick(en: 'Return task', zh: '确认退回', zhHant: '確認退回');
  String get taskDetailFallbackTitle =>
      _pick(en: 'Task detail', zh: '任务详情', zhHant: '任務詳情');
  String get openExecutionSessionTooltip =>
      _pick(en: 'Open execution session', zh: '打开执行会话', zhHant: '開啟執行對話');
  String get returnAction => _pick(en: 'Return', zh: '退回重做', zhHant: '退回重做');
  String get mergeAction => _pick(en: 'Merge', zh: '合并', zhHant: '合併');
  String get acceptAction => _pick(en: 'Accept', zh: '确认通过', zhHant: '確認通過');
  String get needsYourDecision =>
      _pick(en: 'Needs your decision', zh: '待你确认', zhHant: '待你確認');
  String get failureHeading => _pick(en: 'Failure', zh: '异常信息', zhHant: '異常資訊');
  String get descriptionHeading =>
      _pick(en: 'Description', zh: '任务说明', zhHant: '任務說明');
  String get acceptanceCriteriaHeading =>
      _pick(en: 'Acceptance criteria', zh: '验收标准', zhHant: '驗收標準');
  String get deliverySummaryHeading =>
      _pick(en: 'Delivery summary', zh: '交付摘要', zhHant: '交付摘要');
}
