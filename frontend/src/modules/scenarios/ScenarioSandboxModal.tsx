import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { CheckCircle2, ChevronDown, ChevronRight, Play, RotateCcw, Slash, Star, Timer } from 'lucide-react';
import { getErrorMessage } from '@/api/client';
import { renderScenarioSandbox } from '@/api/content';
import type { SandboxRequest, SandboxResult } from '@/api/generated';
import { Alert, Badge, Button, Input, Modal, Segmented, Select, Skeleton, Tooltip, type AlertTone } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { ACTION_KEY, labelOf, normPath } from './scenarioFlowUtils';
import { ViewportSegmented } from './scenarioUi';

interface PendingFeedback {
  message: string; feedbackMode: string; errorSelector?: string; clearFields?: string[]; focusField?: string;
}
interface SandboxTrackProbe {
  tracked: boolean; eventType: string; linkKind: string; label: string; href: string; goal: boolean; reason: string; internalPath?: string;
}

const asMsgStr = (v: unknown, fallback = ''): string => (typeof v === 'string' ? v : fallback);
function asStringMap(v: unknown): Record<string, string> {
  if (!v || typeof v !== 'object' || Array.isArray(v)) return {};
  const out: Record<string, string> = {};
  for (const [k, val] of Object.entries(v as Record<string, unknown>)) {
    if (typeof k === 'string') out[k] = typeof val === 'string' ? val : typeof val === 'number' || typeof val === 'boolean' ? String(val) : '';
  }
  return out;
}

const carrySession = (res: SandboxResult | null): Partial<SandboxRequest> =>
  res ? { variables: res.variables ?? {}, session_state: res.session_state, submitted_pages: res.submitted_pages, visited_pages: res.visited_pages } : {};
const targetSig = (email: string, org: string, tags: string, device: string, pub: boolean) =>
  `${email}|${org}|${tags}|${device}|${pub ? 'published' : 'draft'}`;

export function ScenarioSandboxModal({
  open, onOpenChange, scenarioId, scenarioName, hasPublishedSnapshot = false,
}: { open: boolean; onOpenChange: (open: boolean) => void; scenarioId: string; scenarioName: string; hasPublishedSnapshot?: boolean }) {
  const { t } = useT();
  const iframeRef = useRef<HTMLIFrameElement | null>(null);
  const pendingFeedbackRef = useRef<PendingFeedback | null>(null);
  const lastTargetRef = useRef(targetSig('alice@example.com', 'Engineering', '', 'desktop', false));
  const stepSeqRef = useRef(0);

  const [viewport, setViewport] = useState<'desktop' | 'mobile'>('desktop');
  const [sample, setSample] = useState({ email: 'alice@example.com', org: 'Engineering', tags: '' });
  const [sourceMode, setSourceMode] = useState<'draft' | 'published'>('draft');
  const [traceOpen, setTraceOpen] = useState(true);
  const [result, setResult] = useState<SandboxResult | null>(null);
  const [frameNonce, setFrameNonce] = useState(0);
  const [trackProbe, setTrackProbe] = useState<SandboxTrackProbe | null>(null);
  const debSample = useDebouncedValue(`${sample.email}\0${sample.org}\0${sample.tags}`, 400);

  const postFeedback = useCallback((fb: PendingFeedback | null) => {
    if (!fb || !iframeRef.current?.contentWindow) return;
    iframeRef.current.contentWindow.postMessage({
      type: 'pg-sandbox-feedback', message: fb.message, feedbackMode: fb.feedbackMode,
      errorSelector: fb.errorSelector ?? '', clearFields: fb.clearFields ?? [], focusField: fb.focusField ?? '',
    }, '*');
  }, []);

  const { mutate: mutateStep, reset: resetStep, isPending, isError, error } = useMutation({
    mutationFn: async (vars: { req: SandboxRequest; seq: number }) => ({
      res: await renderScenarioSandbox(scenarioId, vars.req),
      seq: vars.seq,
    }),
    onSuccess: ({ res, seq }) => {
      if (seq !== stepSeqRef.current) return;
      setResult(res);
      if ((res.action_type === 'feedback' || res.action_type === 'alert') && (res.action_message || res.clear_fields?.length || res.focus_field)) {
        const fb: PendingFeedback = { message: res.action_message ?? '', feedbackMode: res.feedback_mode || (res.action_type === 'alert' ? 'alert' : 'inline'), errorSelector: res.error_selector, clearFields: res.clear_fields, focusField: res.focus_field };
        pendingFeedbackRef.current = fb;
        postFeedback(fb);
      } else pendingFeedbackRef.current = null;
    },
  });

  const runStep = useCallback(
    (req: SandboxRequest, options?: { remountFrame?: boolean }) => {
      const email = (req.sample_email ?? sample.email).trim() || 'alice@example.com';
      const org = (req.sample_org_path ?? sample.org).trim() || 'Engineering';
      const tags = (req.sample_tags ?? sample.tags).trim();
      const device = req.device_type ?? viewport;
      const pub = req.use_published ?? (hasPublishedSnapshot && sourceMode === 'published');
      lastTargetRef.current = targetSig(email, org, tags, device, pub);
      if (options?.remountFrame) { pendingFeedbackRef.current = null; setFrameNonce(n => n + 1); }
      const seq = ++stepSeqRef.current;
      mutateStep({
        seq,
        req: { sample_email: email, sample_name: 'Alice Zhang', sample_org_path: org, sample_tags: tags || undefined, device_type: device, use_published: pub || undefined, ...req },
      });
    },
    [mutateStep, sample, viewport, hasPublishedSnapshot, sourceMode],
  );

  useEffect(() => {
    if (!open) { stepSeqRef.current += 1; setResult(null); setTrackProbe(null); pendingFeedbackRef.current = null; resetStep(); return; }
    setTrackProbe(null);
    runStep({}, { remountFrame: true });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, scenarioId, sourceMode, mutateStep, resetStep]);

  useEffect(() => {
    if (!open || !result?.page_id) return;
    const [e = '', o = '', tg = ''] = debSample.split('\0');
    const email = e.trim() || 'alice@example.com';
    const org = o.trim() || 'Engineering';
    const tags = tg.trim();
    const pub = hasPublishedSnapshot && sourceMode === 'published';
    if (targetSig(email, org, tags, viewport, pub) === lastTargetRef.current) return;
    runStep({ page_id: result.page_id, ...carrySession(result), sample_email: email, sample_org_path: org, sample_tags: tags || undefined, device_type: viewport, use_published: pub || undefined });
  }, [open, debSample, viewport, hasPublishedSnapshot, sourceMode, result, runStep]);

  useEffect(() => {
    if (!open) return;
    const onMessage = (ev: MessageEvent<unknown>) => {
      if (!iframeRef.current || ev.source !== iframeRef.current.contentWindow || !ev.data || typeof ev.data !== 'object') return;
      const msg = ev.data as Record<string, unknown>;
      if (msg.type === 'pg-sandbox-submit') {
        setTrackProbe(null);
        runStep({ page_id: result?.page_id, ...carrySession(result), trigger_type: 'form_submit', form_data: asStringMap(msg.formData), form_id: asMsgStr(msg.formId) || undefined });
      } else if (msg.type === 'pg-sandbox-click') {
        setTrackProbe(null);
        runStep({ page_id: result?.page_id, ...carrySession(result), trigger_type: 'button_click', click_path: asMsgStr(msg.path), button_action: asMsgStr(msg.action) || undefined });
      } else if (msg.type === 'pg-sandbox-track') {
        setTrackProbe({ tracked: Boolean(msg.tracked), eventType: asMsgStr(msg.eventType, 'page_link_clicked'), linkKind: asMsgStr(msg.linkKind, 'external'), label: asMsgStr(msg.label), href: asMsgStr(msg.href), goal: Boolean(msg.goal), reason: asMsgStr(msg.reason), internalPath: asMsgStr(msg.internalPath) });
      }
    };
    window.addEventListener('message', onMessage);
    return () => window.removeEventListener('message', onMessage);
  }, [open, result, runStep]);

  const varEntries = Object.entries(result?.variables ?? {});
  const flowVarEntries = Object.entries(result?.flow_vars ?? {});
  const traceSteps = result?.trace ?? [];
  const hasAutoTimer = Boolean(result && ((result.current_triggers ?? []).includes('auto_timer') || result.page_type === 'delay'));

  const actionBanner = useMemo<{ tone: AlertTone; text: string } | null>(() => {
    if (!result) return null;
    switch (result.action_type) {
      case 'alert': return result.action_message ? { tone: 'warning', text: t('scenarios.sandbox.alert', { msg: result.action_message }) } : null;
      case 'feedback': return result.action_message ? { tone: 'warning', text: t('scenarios.sandbox.feedback', { mode: result.feedback_mode || 'inline', msg: result.action_message }) } : null;
      case 'none':
        return result.transition_count === 0
          ? { tone: result.trigger_type === 'form_submit' ? 'info' : 'warning', text: t(result.trigger_type === 'form_submit' ? 'scenarios.sandbox.noTransitionsFormSubmit' : 'scenarios.sandbox.noTransitionsGeneric') }
          : { tone: 'warning', text: t('scenarios.sandbox.noConditionMatched', { count: result.transition_count }) };
      case 'webhook': return { tone: 'info', text: t('scenarios.sandbox.webhookSimulated') };
      case 'page_not_found': return { tone: 'danger', text: t('scenarios.sandbox.pageNotFound', { path: result.action_message || '' }) };
      case 'end_flow': return { tone: 'success', text: t('scenarios.sandbox.ended') };
      default: return result.action_message ? { tone: 'info', text: result.action_message } : null;
    }
  }, [result, t]);

  const matchedInternalPage = trackProbe?.internalPath
    ? (result?.pages ?? []).find(p => normPath(p.path).toLowerCase() === normPath(trackProbe.internalPath!).toLowerCase())
    : undefined;
  const timerBtn = (
    <Button size="xs" variant="secondary" disabled={!result?.page_id || !hasAutoTimer || isPending} onClick={() => runStep({ page_id: result?.page_id, ...carrySession(result), trigger_type: 'auto_timer' })}>
      <Timer className="h-3 w-3" />{t('scenarios.sandbox.triggerTimer')}
    </Button>
  );

  const renderVarList = (entries: Array<[string, string]>, prefix = '', brand = false) => (
    <div className="space-y-1.5">
      {entries.map(([k, v]) => (
        <div key={k} className={cn('rounded-md border px-2 py-1.5 font-mono text-[11px]', brand ? 'border-brand-border/60 bg-brand-soft/30' : 'border-border bg-surface')}>
          <div className={brand ? 'text-brand-ink' : 'text-ink-muted'}>{prefix}{k}</div>
          <div className="mt-0.5 break-all text-ink">{v || '""'}</div>
        </div>
      ))}
    </div>
  );

  return (
    <Modal
      open={open}
      onOpenChange={onOpenChange}
      title={`${t('scenarios.sandbox.title')} · ${scenarioName}`}
      description={t('scenarios.sandbox.desc')}
      size="2xl"
      expandable
      footer={
        <>
          <Button size="sm" variant="secondary" loading={isPending} onClick={() => runStep({}, { remountFrame: true })}><RotateCcw className="h-3.5 w-3.5" />{t('scenarios.sandbox.reset')}</Button>
          <Button variant="primary" size="sm" onClick={() => onOpenChange(false)}>{t('common.close')}</Button>
        </>
      }
    >
      <div className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-surface-muted/35 p-2.5">
          <div className="flex flex-wrap items-center gap-2">
            {result && (result.pages?.length ?? 0) > 0 && (
              <Select size="sm" value={result.page_id} onValueChange={pid => runStep({ page_id: pid, ...carrySession(result) }, { remountFrame: true })} className="w-52 bg-surface" options={result.pages.map(p => ({ value: p.id, label: `${p.is_entry ? '★ ' : ''}${p.title || p.path} (${p.path})` }))} />
            )}
            <Input value={sample.email} onChange={e => setSample(s => ({ ...s, email: e.target.value }))} placeholder={t('scenarios.sandbox.sampleEmail')} className="h-8 w-44 bg-surface font-mono text-xs" />
            <Input value={sample.org} onChange={e => setSample(s => ({ ...s, org: e.target.value }))} placeholder={t('scenarios.sandbox.sampleOrg')} className="h-8 w-32 bg-surface text-xs" />
            <Input value={sample.tags} onChange={e => setSample(s => ({ ...s, tags: e.target.value }))} placeholder={t('scenarios.sandbox.sampleTags')} className="h-8 w-28 bg-surface text-xs" />
            {hasAutoTimer ? timerBtn : <Tooltip content={t('scenarios.sandbox.triggerTimerDisabled')} side="bottom"><span className="inline-flex">{timerBtn}</span></Tooltip>}
          </div>
          <div className="flex items-center gap-2">
            {hasPublishedSnapshot && <Segmented<'draft' | 'published'> size="sm" value={sourceMode} onChange={setSourceMode} options={[{ value: 'draft', label: t('scenarios.sandbox.useDraft') }, { value: 'published', label: t('scenarios.sandbox.usePublished') }]} />}
            <ViewportSegmented value={viewport} onChange={setViewport} />
          </div>
        </div>

        {isError && <Alert tone="danger" title={t('common.opFailed')}>{getErrorMessage(error)}</Alert>}

        {result && (
          <div className="flex flex-wrap items-center gap-2 text-xs">
            <Badge size="sm" tone="brand">{t('scenarios.sandbox.currentPage')}: {result.page_title || result.page_path} ({result.page_path})</Badge>
            {(result.page_submit_count ?? 0) > 0 && <Badge size="sm" tone="warning">{t('scenarios.sandbox.attemptBadge', { count: result.page_submit_count })}</Badge>}
            {result.page_load_redirected && <Badge size="sm" tone="info">{t('scenarios.sandbox.pageLoadRedirected')}</Badge>}
            {result.transition_count === 0 && <Badge size="sm" tone="neutral">{t('scenarios.sandbox.noTransitionsBadge')}</Badge>}
            {result.matched_transition && <Badge size="sm" tone="info"><Play className="h-3 w-3" />{t('scenarios.sandbox.matchedTransition')}: {result.action_type ? labelOf(t, ACTION_KEY, result.action_type) : t('scenarios.actionType.navigate')}</Badge>}
            {result.ended && <Badge size="sm" tone="success">{t('scenarios.sandbox.ended')}</Badge>}
          </div>
        )}

        {result?.redirect_url && <Alert tone="info"><span className="font-mono text-xs break-all">{t('scenarios.sandbox.redirected', { url: result.redirect_url })}</span></Alert>}
        {actionBanner && <Alert tone={actionBanner.tone}>{actionBanner.text}</Alert>}

        {trackProbe && (
          <div className={cn('flex flex-wrap items-center justify-between gap-2 rounded-xl border px-3.5 py-2 text-xs', trackProbe.tracked ? 'border-success-border bg-success-soft/60 text-success-ink' : 'border-border bg-surface-muted/50 text-ink-secondary')}>
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              {trackProbe.tracked ? <CheckCircle2 className="h-4 w-4 shrink-0 text-success" /> : <Slash className="h-4 w-4 shrink-0 text-ink-muted" />}
              <Badge size="sm" tone={trackProbe.tracked ? 'success' : 'neutral'}>{t(trackProbe.tracked ? 'scenarios.sandbox.trackProbeTracked' : 'scenarios.sandbox.trackProbeIgnored')}</Badge>
              <code className="rounded bg-surface px-1.5 py-0.5 font-mono text-[11px] text-ink">{trackProbe.eventType}</code>
              {trackProbe.label && <span className="font-medium text-ink">{trackProbe.label}</span>}
              {trackProbe.goal && <Badge size="sm" tone="warning"><Star className="h-3 w-3 fill-current" />{t('scenarios.tracking.goalBadge')}</Badge>}
              {trackProbe.href && <span className="truncate font-mono text-[11px] text-ink-muted">→ {trackProbe.href}</span>}
              {!trackProbe.tracked && trackProbe.reason && <span className="text-[11px] text-ink-muted">({trackProbe.reason})</span>}
            </div>
            {matchedInternalPage && <Button size="xs" variant="secondary" onClick={() => { setTrackProbe(null); runStep({ page_id: matchedInternalPage.id, ...carrySession(result) }); }}>{t('scenarios.sandbox.jumpInternalPage')}</Button>}
          </div>
        )}

        <div className="grid gap-3 lg:grid-cols-[minmax(0,1fr)_280px]">
          <div className="flex justify-center rounded-xl border border-border bg-surface-muted/45 p-3">
            {isPending && !result ? <Skeleton className="h-[520px] w-full rounded-lg" /> : (
              <iframe
                key={`${result?.page_id ?? 'empty'}-${frameNonce}`}
                ref={iframeRef}
                title="Scenario interactive sandbox"
                sandbox="allow-scripts allow-forms"
                srcDoc={result?.html ?? ''}
                onLoad={() => { if (pendingFeedbackRef.current) postFeedback(pendingFeedbackRef.current); }}
                className={cn('h-[min(62vh,580px)] min-h-[460px] w-full rounded-lg border border-border-strong bg-white shadow-xs transition-[max-width] duration-200 group-data-[expanded=true]/modal:h-[calc(94vh-280px)]', viewport === 'mobile' && 'max-w-[390px]')}
              />
            )}
          </div>
          <div className="flex max-h-[580px] flex-col gap-3 overflow-y-auto overscroll-contain rounded-xl border border-border bg-surface-muted/30 p-3 text-xs">
            <div>
              <div className="mb-1.5 font-semibold text-ink">{t('scenarios.sandbox.vars')}</div>
              {varEntries.length === 0 ? <div className="text-[11px] text-ink-muted">{t('common.empty')}</div> : renderVarList(varEntries)}
            </div>
            {flowVarEntries.length > 0 && (
              <div className="border-t border-border pt-2.5">
                <div className="mb-1.5 font-semibold text-ink">{t('scenarios.sandbox.flowVars')}</div>
                {renderVarList(flowVarEntries, '$var.', true)}
              </div>
            )}
            {traceSteps.length > 0 && (
              <div className="border-t border-border pt-2.5">
                <button type="button" aria-expanded={traceOpen} onClick={() => setTraceOpen(v => !v)} className="mb-1.5 flex w-full items-center justify-between font-semibold text-ink hover:text-brand-ink">
                  <span>{t('scenarios.sandbox.traceTitle', { count: traceSteps.length })}</span>
                  {traceOpen ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
                </button>
                {traceOpen && (
                  <div className="space-y-1.5">
                    {traceSteps.map((step, idx) => (
                      <div key={`${step.kind}-${step.id ?? idx}-${idx}`} className="rounded-md border border-border bg-surface px-2 py-1.5 text-[11px]">
                        <div className="flex items-center justify-between gap-1.5">
                          <span className="truncate font-mono font-medium text-ink">{step.action || step.kind}</span>
                          <Badge size="sm" tone={step.matched ? 'success' : 'neutral'}>{t(step.matched ? 'scenarios.sandbox.matchedBadge' : 'scenarios.sandbox.skippedBadge')}</Badge>
                        </div>
                        <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-[10px] text-ink-muted">
                          {step.trigger && <span>{step.trigger}</span>}
                          {typeof step.priority === 'number' && <span>P{step.priority}</span>}
                          {step.reason && <span className="truncate">{step.reason}</span>}
                        </div>
                        {step.detail && <div className="mt-0.5 break-all font-mono text-[10px] text-ink-secondary">{step.detail}</div>}
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )}
          </div>
        </div>
      </div>
    </Modal>
  );
}
