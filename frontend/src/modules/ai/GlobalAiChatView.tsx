import { useEffect, useMemo, useRef, useState } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { useQueryClient, type QueryClient } from '@tanstack/react-query';
import {
  AlertTriangle, ArrowUpRight, Check, CheckCircle2, Info, Loader2, Send,
  ShieldAlert, ShieldCheck, Sparkles, Square, Trash2, Wrench, X, XCircle,
} from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { queryKeys } from '@/api/queryKeys';
import {
  executeCopilotAction, streamCopilotChat,
  type CopilotExecuteResult, type CopilotLlmMessage, type CopilotResourceLink,
} from '@/api/system';
import { Button, CopyButton, Textarea } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { AiQuickPromptChips } from './AiStudio';
import { useGlobalAi } from './globalAiStore';

interface ToolStepItem {
  toolCallId: string;
  tool: string;
  status: 'running' | 'ok' | 'error';
  summary?: string;
}

interface PendingActionItem {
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

interface TimelineMessage {
  id: number;
  role: 'user' | 'assistant';
  content: string;
  toolSteps?: ToolStepItem[];
  actions?: PendingActionItem[];
  blocked?: BlockedActionItem[];
  notice?: string;
}

const CHAT_STARTERS: ReadonlyArray<TranslationKey> = [
  'ai.global.chat.starterPlan',
  'ai.global.chat.starterDeliverability',
  'ai.global.chat.starterDebrief',
  'ai.global.chat.starterFlow',
];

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

function getToolLabel(tool: string, locale: string): string {
  const dict = locale.startsWith('en') ? TOOL_LABELS_EN : TOOL_LABELS_ZH;
  return dict[tool] ?? tool;
}

function formatArgPreviewValue(val: unknown): string {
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

function invalidateForCopilotTool(qc: QueryClient, tool: string) {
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

export function GlobalAiChatView({ noActiveModel = false }: { noActiveModel?: boolean }) {
  const { t, locale } = useT();
  const { pathname } = useLocation();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { llmPref } = useGlobalAi();

  const [messages, setMessages] = useState<TimelineMessage[]>([]);
  const [input, setInput] = useState('');
  const [streaming, setStreaming] = useState(false);

  const llmHistoryRef = useRef<CopilotLlmMessage[]>([]);
  const pendingByBubbleRef = useRef<Map<number, Set<string>>>(new Map());
  const abortRef = useRef<AbortController | null>(null);
  const seqRef = useRef(0);
  const listEndRef = useRef<HTMLDivElement>(null);

  useEffect(() => () => { abortRef.current?.abort(); }, []);
  useEffect(() => { listEndRef.current?.scrollIntoView({ block: 'end' }); }, [messages, streaming]);

  const hasUnresolvedActions = messages.some(
    m => m.actions?.some(a => a.status === 'pending' || a.status === 'executing'),
  );

  const stop = () => {
    abortRef.current?.abort();
    abortRef.current = null;
    setStreaming(false);
  };

  const clearChat = () => {
    stop();
    llmHistoryRef.current = [];
    pendingByBubbleRef.current.clear();
    setMessages([]);
  };

  const runAgentTurn = async (historyToSend: CopilotLlmMessage[]) => {
    const assistantId = ++seqRef.current;
    setMessages(curr => [
      ...curr,
      { id: assistantId, role: 'assistant', content: '', toolSteps: [], actions: [], blocked: [] },
    ]);

    abortRef.current?.abort();
    const ctrl = new AbortController();
    abortRef.current = ctrl;
    setStreaming(true);

    const patchBubble = (updater: (m: TimelineMessage) => TimelineMessage) => {
      setMessages(curr => curr.map(m => (m.id === assistantId ? updater(m) : m)));
    };

    try {
      for await (const evt of streamCopilotChat(
        {
          messages: historyToSend,
          current_path: pathname,
          config_id: llmPref.configId || undefined,
          model: llmPref.model.trim() || undefined,
          locale,
        },
        ctrl.signal,
      )) {
        if (abortRef.current !== ctrl || ctrl.signal.aborted) break;

        switch (evt.type) {
          case 'tool_start':
            patchBubble(m => ({
              ...m,
              toolSteps: [
                ...(m.toolSteps ?? []),
                { toolCallId: evt.tool_call_id, tool: evt.tool, status: 'running' },
              ],
            }));
            break;

          case 'tool_result':
            patchBubble(m => ({
              ...m,
              toolSteps: (m.toolSteps ?? []).map(step =>
                step.toolCallId === evt.tool_call_id
                  ? { ...step, status: evt.ok ? 'ok' : 'error', summary: evt.summary }
                  : step,
              ),
            }));
            break;

          case 'pending_action': {
            let set = pendingByBubbleRef.current.get(assistantId);
            if (!set) {
              set = new Set();
              pendingByBubbleRef.current.set(assistantId, set);
            }
            set.add(evt.action_id);
            patchBubble(m => ({
              ...m,
              actions: [
                ...(m.actions ?? []),
                {
                  actionId: evt.action_id,
                  toolCallId: evt.tool_call_id,
                  tool: evt.tool,
                  args: evt.args ?? {},
                  targetRoute: evt.target_route || '/dashboard',
                  status: 'pending',
                },
              ],
            }));
            break;
          }

          case 'blocked_action':
            patchBubble(m => ({
              ...m,
              blocked: [
                ...(m.blocked ?? []),
                {
                  toolCallId: evt.tool_call_id,
                  tool: evt.tool,
                  reason: evt.reason,
                  targetRoute: evt.target_route || '/dashboard',
                },
              ],
            }));
            break;

          case 'notice':
            patchBubble(m => ({
              ...m,
              notice: evt.code === 'tools_unsupported' ? t('ai.global.chat.toolsFallback') : evt.message,
            }));
            break;

          case 'assistant':
            patchBubble(m => ({ ...m, content: evt.content }));
            break;

          case 'history':
            llmHistoryRef.current = evt.messages;
            break;

          case 'error':
            toast.error(evt.error);
            break;
        }
      }
    } catch (err) {
      if ((err as { name?: string })?.name !== 'AbortError' && abortRef.current === ctrl) {
        toast.error(getErrorMessage(err));
        setMessages(curr =>
          curr.filter(
            m =>
              m.id !== assistantId ||
              m.content.trim().length > 0 ||
              (m.toolSteps?.length ?? 0) > 0 ||
              (m.actions?.length ?? 0) > 0 ||
              (m.blocked?.length ?? 0) > 0,
          ),
        );
      }
    } finally {
      if (abortRef.current === ctrl) {
        abortRef.current = null;
        setStreaming(false);
      }
    }
  };

  const sendMessage = async (raw?: string) => {
    const text = (raw ?? input).trim();
    if (!text || streaming || hasUnresolvedActions) return;

    const userBubble: TimelineMessage = { id: ++seqRef.current, role: 'user', content: text };
    setMessages(curr => [...curr, userBubble]);
    setInput('');

    const nextHistory: CopilotLlmMessage[] = [
      ...llmHistoryRef.current,
      { role: 'user', content: text },
    ];
    llmHistoryRef.current = nextHistory;
    await runAgentTurn(nextHistory);
  };

  const handleActionDecision = async (
    bubbleId: number,
    action: PendingActionItem,
    decision: 'approve' | 'reject',
  ) => {
    if (streaming || action.status !== 'pending') return;

    setMessages(curr =>
      curr.map(m =>
        m.id === bubbleId
          ? {
              ...m,
              actions: m.actions?.map(a =>
                a.actionId === action.actionId ? { ...a, status: 'executing' } : a,
              ),
            }
          : m,
      ),
    );

    try {
      const res: CopilotExecuteResult = await executeCopilotAction(action.actionId, decision);
      const nextStatus: PendingActionItem['status'] = res.rejected
        ? 'rejected'
        : res.ok
          ? 'executed'
          : 'failed';

      setMessages(curr =>
        curr.map(m =>
          m.id === bubbleId
            ? {
                ...m,
                actions: m.actions?.map(a =>
                  a.actionId === action.actionId
                    ? { ...a, status: nextStatus, resultText: res.result_text, resource: res.resource }
                    : a,
                ),
              }
            : m,
        ),
      );

      if (res.ok && !res.rejected) {
        invalidateForCopilotTool(qc, res.tool);
        toast.success(t('ai.global.chat.actionExecutedToast', { label: getToolLabel(res.tool, locale) }));
      } else if (!res.ok) {
        toast.error(res.result_text || t('ai.global.chat.executeFailed'));
      }

      // Append tool result into wire history and resume agent when all pending cards in this turn settle.
      llmHistoryRef.current = [
        ...llmHistoryRef.current,
        {
          role: 'tool',
          tool_call_id: res.tool_call_id || action.toolCallId,
          name: res.tool || action.tool,
          content: res.result_text,
        },
      ];
      const set = pendingByBubbleRef.current.get(bubbleId);
      set?.delete(action.actionId);
      if (!set || set.size === 0) {
        pendingByBubbleRef.current.delete(bubbleId);
        await runAgentTurn(llmHistoryRef.current);
      }
    } catch (err) {
      toast.error(getErrorMessage(err));
      setMessages(curr =>
        curr.map(m =>
          m.id === bubbleId
            ? {
                ...m,
                actions: m.actions?.map(a =>
                  a.actionId === action.actionId
                    ? { ...a, status: 'failed', resultText: getErrorMessage(err) }
                    : a,
                ),
              }
            : m,
        ),
      );
      const set = pendingByBubbleRef.current.get(bubbleId);
      set?.delete(action.actionId);
    }
  };

  const sendMessageRef = useRef(sendMessage);
  useEffect(() => { sendMessageRef.current = sendMessage; });
  const starterItems = useMemo(
    () => CHAT_STARTERS.map(key => {
      const label = t(key);
      return { id: key, label, onSelect: () => void sendMessageRef.current(label) };
    }),
    [t],
  );

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="min-h-0 flex-1 space-y-3 overflow-y-auto overscroll-contain p-4">
        {messages.length === 0 ? (
          <div className="space-y-4 py-2">
            <div className="rounded-xl border border-brand-border/50 bg-brand-soft/25 p-3.5 text-xs leading-relaxed text-ink-secondary">
              <div className="mb-1 flex items-center gap-1.5 font-semibold text-ink">
                <Sparkles className="h-3.5 w-3.5 text-brand" />
                <span>{t('ai.global.chat.welcomeTitle')}</span>
              </div>
              <p>{t('ai.global.chat.welcomeDesc')}</p>
            </div>
            <AiQuickPromptChips
              variant="pill"
              label={t('ai.global.chat.startersLabel')}
              items={starterItems}
              disabled={streaming || noActiveModel}
            />
          </div>
        ) : (
          <div className="space-y-3">
            {messages.map(msg => {
              const hasArtifacts =
                (msg.toolSteps?.length ?? 0) > 0 ||
                (msg.actions?.length ?? 0) > 0 ||
                (msg.blocked?.length ?? 0) > 0 ||
                Boolean(msg.notice);
              return (
                <div
                  key={msg.id}
                  className={cn(
                    'rounded-xl border px-3 py-2.5 text-xs leading-relaxed',
                    msg.role === 'user'
                      ? 'ml-6 border-brand-border/60 bg-brand-soft/35 text-ink'
                      : 'mr-2 space-y-2.5 border-border bg-surface-muted/35 text-ink',
                  )}
                >
                  <div className="flex items-center justify-between gap-2 text-[10px] font-medium text-ink-muted">
                    <span>{msg.role === 'user' ? t('ai.global.chat.you') : t('ai.global.title')}</span>
                    {msg.role === 'assistant' && msg.content && (
                      <CopyButton text={msg.content} className="h-5 w-5" />
                    )}
                  </div>

                  {msg.notice && (
                    <div className="flex items-start gap-2 rounded-lg border border-border bg-surface px-2.5 py-2 text-[11px] text-ink-secondary">
                      <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-brand" />
                      <span>{msg.notice}</span>
                    </div>
                  )}

                  {msg.toolSteps && msg.toolSteps.length > 0 && (
                    <div className="space-y-1">
                      {msg.toolSteps.map(step => (
                        <div
                          key={step.toolCallId}
                          className="flex items-center justify-between gap-2 rounded-lg border border-border/80 bg-surface px-2.5 py-1.5 text-[11px]"
                        >
                          <div className="flex min-w-0 items-center gap-1.5">
                            {step.status === 'running' ? (
                              <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-brand" />
                            ) : step.status === 'ok' ? (
                              <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-success" />
                            ) : (
                              <XCircle className="h-3.5 w-3.5 shrink-0 text-danger" />
                            )}
                            <span className="truncate font-medium text-ink">
                              {getToolLabel(step.tool, locale)}
                            </span>
                            <code className="hidden shrink-0 rounded bg-surface-muted px-1 py-0.5 font-mono text-[10px] text-ink-muted sm:inline">
                              {step.tool}
                            </code>
                          </div>
                          <span className="shrink-0 text-[10px] text-ink-muted">
                            {step.status === 'running'
                              ? t('ai.global.chat.toolRunning')
                              : step.status === 'ok'
                                ? t('ai.global.chat.toolDone')
                                : t('ai.global.chat.toolFailed')}
                          </span>
                        </div>
                      ))}
                    </div>
                  )}

                  {msg.blocked && msg.blocked.length > 0 && (
                    <div className="space-y-2">
                      {msg.blocked.map(blk => (
                        <div
                          key={blk.toolCallId}
                          className="space-y-1.5 rounded-xl border border-danger-border/70 bg-danger-soft/35 p-2.5 text-[11px]"
                        >
                          <div className="flex items-center gap-1.5 font-semibold text-danger-ink">
                            <ShieldAlert className="h-3.5 w-3.5 shrink-0" />
                            <span>{t('ai.global.chat.blockedTitle')}</span>
                            <code className="ml-auto rounded bg-surface/80 px-1 py-0.5 font-mono text-[10px] font-normal text-ink-secondary">
                              {blk.tool}
                            </code>
                          </div>
                          <p className="text-ink-secondary">{blk.reason}</p>
                          <Button
                            size="xs"
                            variant="secondary"
                            onClick={() => { void navigate(blk.targetRoute); }}
                          >
                            <ArrowUpRight className="h-3 w-3" />
                            {t('ai.global.chat.openConsole')}
                          </Button>
                        </div>
                      ))}
                    </div>
                  )}

                  {msg.actions && msg.actions.length > 0 && (
                    <div className="space-y-2">
                      {msg.actions.map(action => {
                        const entries = Object.entries(action.args).slice(0, 6);
                        const openRoute = action.resource?.route || action.targetRoute;
                        return (
                          <div
                            key={action.actionId}
                            className={cn(
                              'space-y-2 rounded-xl border p-3 text-[11px]',
                              action.status === 'executed'
                                ? 'border-success-border/70 bg-success-soft/25'
                                : action.status === 'failed'
                                  ? 'border-danger-border/70 bg-danger-soft/25'
                                  : action.status === 'rejected'
                                    ? 'border-border bg-surface-muted/40 opacity-80'
                                    : 'border-warning-border/80 bg-warning-soft/25',
                            )}
                          >
                            <div className="flex items-start justify-between gap-2">
                              <div className="min-w-0">
                                <div className="flex items-center gap-1.5 font-semibold text-ink">
                                  <ShieldCheck className="h-3.5 w-3.5 shrink-0 text-brand" />
                                  <span className="truncate">{getToolLabel(action.tool, locale)}</span>
                                </div>
                                <div className="mt-0.5 flex items-center gap-1.5 text-[10px] text-ink-muted">
                                  <Wrench className="h-2.5 w-2.5" />
                                  <code className="font-mono">{action.tool}</code>
                                </div>
                              </div>
                              <span
                                className={cn(
                                  'shrink-0 rounded-full px-2 py-0.5 text-[10px] font-medium',
                                  action.status === 'executed' && 'bg-success-soft text-success-ink',
                                  action.status === 'failed' && 'bg-danger-soft text-danger-ink',
                                  action.status === 'rejected' && 'bg-surface-muted text-ink-muted',
                                  (action.status === 'pending' || action.status === 'executing') &&
                                    'bg-warning-soft text-warning-ink',
                                )}
                              >
                                {action.status === 'executed'
                                  ? t('ai.global.chat.executed')
                                  : action.status === 'failed'
                                    ? t('ai.global.chat.executeFailed')
                                    : action.status === 'rejected'
                                      ? t('ai.global.chat.rejected')
                                      : action.status === 'executing'
                                        ? t('ai.global.chat.executing')
                                        : t('ai.global.chat.approvalBadge')}
                              </span>
                            </div>

                            {entries.length > 0 && (
                              <dl className="grid grid-cols-[auto_1fr] gap-x-2.5 gap-y-1 rounded-lg border border-border/70 bg-surface/85 px-2.5 py-2 text-[11px]">
                                {entries.map(([k, v]) => (
                                  <div key={k} className="contents">
                                    <dt className="font-mono text-[10px] text-ink-muted">{k}</dt>
                                    <dd className="min-w-0 truncate text-ink">
                                      {formatArgPreviewValue(v)}
                                    </dd>
                                  </div>
                                ))}
                              </dl>
                            )}

                            {Object.keys(action.args).length > 0 && (
                              <details className="text-[10px] text-ink-muted">
                                <summary className="cursor-pointer select-none hover:text-ink">
                                  {t('ai.global.chat.viewRawArgs')}
                                </summary>
                                <pre className="mt-1.5 max-h-40 overflow-auto rounded-lg border border-border bg-surface p-2 font-mono text-[10px] leading-relaxed text-ink">
                                  {JSON.stringify(action.args, null, 2)}
                                </pre>
                              </details>
                            )}

                            {action.status === 'failed' && action.resultText && (
                              <div className="flex items-start gap-1.5 rounded-lg bg-danger-soft/50 px-2 py-1.5 text-[11px] text-danger-ink">
                                <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                                <span className="[overflow-wrap:anywhere]">{action.resultText}</span>
                              </div>
                            )}

                            <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                              {action.status === 'pending' && (
                                <>
                                  <Button
                                    size="xs"
                                    variant="primary"
                                    disabled={streaming}
                                    onClick={() => void handleActionDecision(msg.id, action, 'approve')}
                                  >
                                    <Check className="h-3 w-3" />
                                    {t('ai.global.chat.approveRun')}
                                  </Button>
                                  <Button
                                    size="xs"
                                    variant="ghost"
                                    disabled={streaming}
                                    onClick={() => void handleActionDecision(msg.id, action, 'reject')}
                                  >
                                    <X className="h-3 w-3" />
                                    {t('ai.global.chat.reject')}
                                  </Button>
                                </>
                              )}
                              {action.status === 'executing' && (
                                <span className="inline-flex items-center gap-1.5 text-[11px] text-ink-muted">
                                  <Loader2 className="h-3.5 w-3.5 animate-spin text-brand" />
                                  {t('ai.global.chat.executing')}
                                </span>
                              )}
                              {action.status === 'executed' && openRoute && (
                                <Button
                                  size="xs"
                                  variant="secondary"
                                  onClick={() => { void navigate(openRoute); }}
                                >
                                  <ArrowUpRight className="h-3 w-3" />
                                  {t('ai.global.chat.viewResource')}
                                  {action.resource?.name ? ` · ${action.resource.name}` : ''}
                                </Button>
                              )}
                            </div>
                          </div>
                        );
                      })}
                    </div>
                  )}

                  {(msg.content || (!hasArtifacts && streaming)) && (
                    <div className="whitespace-pre-wrap [overflow-wrap:anywhere]">
                      {msg.content || (streaming ? t('ai.global.chat.thinking') : '')}
                    </div>
                  )}
                </div>
              );
            })}
            <div ref={listEndRef} />
          </div>
        )}
      </div>

      <div className="shrink-0 space-y-2 border-t border-border bg-surface-muted/30 p-3.5">
        {hasUnresolvedActions && (
          <div className="rounded-lg border border-warning-border/70 bg-warning-soft/30 px-2.5 py-1.5 text-[11px] text-warning-ink">
            {t('ai.global.chat.pendingGuardHint')}
          </div>
        )}
        <Textarea
          rows={2}
          value={input}
          disabled={streaming || hasUnresolvedActions || noActiveModel}
          onChange={e => setInput(e.target.value)}
          onKeyDown={e => {
            if (!e.shiftKey && e.key === 'Enter' && input.trim() && !streaming && !hasUnresolvedActions && !noActiveModel) {
              e.preventDefault();
              void sendMessage();
            }
          }}
          placeholder={t(noActiveModel ? 'ai.global.noModelPlaceholder' : 'ai.global.chat.placeholder')}
          className="bg-surface text-xs"
        />
        <div className="flex items-center justify-between gap-2">
          {messages.length > 0 ? (
            <Button size="xs" variant="ghost" disabled={streaming} onClick={clearChat}>
              <Trash2 className="h-3 w-3" />{t('ai.global.chat.clear')}
            </Button>
          ) : (
            <span className="text-[11px] text-ink-muted">{t('ai.global.chat.enterHint')}</span>
          )}
          {streaming ? (
            <Button size="sm" variant="dangerOutline" onClick={stop}>
              <Square className="h-3 w-3 fill-current" />{t('templates.aiStop')}
            </Button>
          ) : (
            <Button
              size="sm"
              variant="primary"
              disabled={!input.trim() || hasUnresolvedActions || noActiveModel}
              onClick={() => void sendMessage()}
            >
              <Send className="h-3.5 w-3.5" />{t('ai.global.chat.send')}
            </Button>
          )}
        </div>
      </div>
    </div>
  );
}
