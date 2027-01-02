import { useEffect, useMemo, useRef, useState } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { Send, Sparkles, Square, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import {
  executeCopilotAction, streamCopilotChat,
  type CopilotExecuteResult, type CopilotLlmMessage,
} from '@/api/system';
import { Button, Textarea } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { AiQuickPromptChips } from './AiStudio';
import { CopilotMessageCard } from './CopilotMessageCard';
import {
  getToolLabel, invalidateForCopilotTool,
  type PendingActionItem, type TimelineMessage,
} from './copilotToolLabels';
import { useGlobalAi } from './globalAiStore';

const CHAT_STARTERS: ReadonlyArray<TranslationKey> = [
  'ai.global.chat.starterPlan',
  'ai.global.chat.starterDeliverability',
  'ai.global.chat.starterDebrief',
  'ai.global.chat.starterFlow',
];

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
            {messages.map(msg => (
              <CopilotMessageCard
                key={msg.id}
                msg={msg}
                streaming={streaming}
                onNavigate={route => { void navigate(route); }}
                onActionDecision={(bubbleId, action, decision) => void handleActionDecision(bubbleId, action, decision)}
              />
            ))}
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
