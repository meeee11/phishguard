import type { QueryClient } from '@tanstack/react-query';
import { queryKeys } from '@/api/queryKeys';
import type { CopilotResourceLink } from '@/api/system';

interface ToolStepItem {
  toolCallId: string;
  tool: string;
  status: 'running' | 'ok' | 'error';
  summary?: string;
}

export interface PendingActionItem {
  actionId: string;
  toolCallId: string;
  tool: string;
  args: Record<string, unknown>;
  targetRoute: string;
  status: 'pending' | 'executing' | 'executed' | 'failed' | 'rejected';
  resultText?: string;
  resource?: CopilotResourceLink;
}

interface BlockedActionItem {
  toolCallId: string;
  tool: string;
  reason: string;
  targetRoute: string;
}

export interface TimelineMessage {
  id: number;
  role: 'user' | 'assistant';
  content: string;
  toolSteps?: ToolStepItem[];
  actions?: PendingActionItem[];
  blocked?: BlockedActionItem[];
  notice?: string;
}

const TOOL_LABELS_ZH: Record<string, string> = {
  drill_overview: '读取平台演练概况',
  global_search: '全局检索资源',
  campaigns_list: '查询演练活动列表',
  campaigns_get: '查看演练活动详情',
  campaign_summary: '汇总演练状态与就绪度',
  campaign_debrief: '生成演练复盘报告',
  campaigns_precheck: '运行发信前自检',
  campaigns_org_unit_stats: '统计部门命中率',
  campaigns_targets_list: '查询演练目标列表',
  templates_list: '查询邮件模板列表',
  templates_get: '读取邮件模板内容',
  templates_spam_check: '评估垃圾邮件风险',
  kits_list: '查询模板中心套件',
  scenarios_list: '查询落地页场景列表',
  scenarios_get: '读取场景详情',
  scenarios_blueprints: '查询内置场景蓝图',
  scenarios_validate: '校验场景流程图',
  sites_list: '查询落地站点列表',
  smtp_accounts_list: '查询发信 SMTP 账号',
  smtp_pools_list: '查询发信池配置',
  org_units_list: '查询组织架构树',
  persons_list: '查询目标人员目录',
  rosters_list: '查询演练名单列表',
  roster_members_list: '查询演练名单成员',
  templates_create: '新建邮件模板',
  templates_update: '更新邮件模板',
  templates_clone: '克隆邮件模板',
  kits_instantiate: '从模板中心实例化素材',
  kits_create: '保存自定义套件到模板中心',
  campaigns_create: '创建演练活动草稿',
  campaigns_update: '更新演练活动草稿',
  campaigns_clone: '克隆演练活动草稿',
  campaigns_targets_add: '为演练草稿添加目标',
  scenarios_create: '创建落地页场景',
  scenarios_create_from_blueprint: '从内置蓝图创建场景',
  scenarios_import: '导入完整场景流程',
  sites_create: '新建落地托管站点',
  sites_update: '更新落地站点配置',
  org_units_create: '新建组织部门',
  persons_create: '新增目标人员',
  audience_prepare_roster: '导入人员并生成演练名单',
};

const TOOL_LABELS_EN: Record<string, string> = {
  drill_overview: 'Inspect platform overview',
  global_search: 'Global resource search',
  campaigns_list: 'List campaigns',
  campaigns_get: 'Get campaign details',
  campaign_summary: 'Aggregate campaign summary',
  campaign_debrief: 'Generate campaign debrief',
  campaigns_precheck: 'Run send precheck',
  campaigns_org_unit_stats: 'Inspect org-unit stats',
  campaigns_targets_list: 'List campaign targets',
  templates_list: 'List email templates',
  templates_get: 'Read email template',
  templates_spam_check: 'Check spam risk',
  kits_list: 'List Template Hub kits',
  scenarios_list: 'List scenarios',
  scenarios_get: 'Read scenario details',
  scenarios_blueprints: 'List scenario blueprints',
  scenarios_validate: 'Validate scenario graph',
  sites_list: 'List landing sites',
  smtp_accounts_list: 'List SMTP accounts',
  smtp_pools_list: 'List SMTP sender pools',
  org_units_list: 'List organization tree',
  persons_list: 'List target people',
  rosters_list: 'List drill rosters',
  roster_members_list: 'List drill roster members',
  templates_create: 'Create Email Template',
  templates_update: 'Update Email Template',
  templates_clone: 'Clone Email Template',
  kits_instantiate: 'Instantiate Template Hub Kit',
  kits_create: 'Create Custom Template Hub Kit',
  campaigns_create: 'Create Draft Campaign',
  campaigns_update: 'Update Draft Campaign',
  campaigns_clone: 'Clone Draft Campaign',
  campaigns_targets_add: 'Add Targets to Draft Campaign',
  scenarios_create: 'Create Scenario',
  scenarios_create_from_blueprint: 'Create Scenario from Blueprint',
  scenarios_import: 'Import Full Scenario Flow',
  sites_create: 'Create Landing Site',
  sites_update: 'Update Landing Site',
  org_units_create: 'Create Organization Unit',
  persons_create: 'Create Target Person',
  audience_prepare_roster: 'Import People & Create Roster',
};

export function getToolLabel(tool: string, locale: string): string {
  const dict = locale.startsWith('en') ? TOOL_LABELS_EN : TOOL_LABELS_ZH;
  return dict[tool] ?? tool;
}

export function formatArgPreviewValue(val: unknown): string {
  if (val === null || val === undefined) return '—';
  if (typeof val === 'boolean') return val ? 'true' : 'false';
  if (typeof val === 'number') return String(val);
  if (typeof val === 'string') {
    const clean = val.replace(/\s+/g, ' ').trim();
    return clean.length > 96 ? `${clean.slice(0, 96)}…` : clean;
  }
  if (Array.isArray(val)) return `[${val.length}]`;
  try {
    const s = JSON.stringify(val);
    return s.length > 96 ? `${s.slice(0, 96)}…` : s;
  } catch {
    return '[object]';
  }
}

export function invalidateForCopilotTool(qc: QueryClient, tool: string) {
  const keys: ReadonlyArray<readonly unknown[]> = [queryKeys.dashboard.all];
  const extras: Array<readonly unknown[]> = [];
  if (tool.startsWith('templates_')) extras.push(queryKeys.templates.all);
  else if (tool.startsWith('kits_')) extras.push(queryKeys.kits.all, queryKeys.templates.all, queryKeys.scenarios.all);
  else if (tool.startsWith('campaigns_')) extras.push(queryKeys.campaigns.all);
  else if (tool.startsWith('scenarios_') || tool.startsWith('scenario_')) extras.push(queryKeys.scenarios.all);
  else if (tool.startsWith('sites_')) extras.push(queryKeys.sites.all);
  else if (tool.startsWith('org_units_')) extras.push(queryKeys.orgUnits.all);
  else if (tool.startsWith('persons_')) extras.push(queryKeys.people.all, queryKeys.orgUnits.all);
  else if (tool === 'audience_prepare_roster' || tool.startsWith('roster')) {
    extras.push(queryKeys.people.all, queryKeys.orgUnits.all, queryKeys.rosters.all);
  }
  for (const queryKey of [...keys, ...extras]) {
    void qc.invalidateQueries({ queryKey });
  }
}
