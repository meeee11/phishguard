import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import {
  AlertTriangle, CheckCircle2, ChevronDown, ChevronRight, MousePointerClick, Pause,
  Play, RotateCcw, Slash, Square, Star, Timer,
} from 'lucide-react';
import { getErrorMessage } from '@/api/client';
import { renderScenarioSandbox } from '@/api/content';
import type { SandboxRequest, SandboxResult } from '@/api/generated';
import { Alert, Badge, Button, Input, Modal, Segmented, Select, Skeleton, Tooltip, type AlertTone } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { ACTION_KEY, TRIGGER_KEY, labelOf, normPath } from './scenarioFlowUtils';
import { ViewportSegmented } from './scenarioUi';

interface PendingFeedback {
  message: string; feedbackMode: string; errorSelector?: string; clearFields?: string[]; focusField?: string;
}
interface SandboxTrackProbe {
  tracked: boolean; eventType: string; linkKind: string; label: string; href: string; goal: boolean; reason: string; internalPath?: string;
}
interface SandboxStepLogEntry {
  stepNo: number;
  pagePath: string;
  pageTitle: string;
  triggerLabel: string;
  actionType: string;
  actionMessage?: string;
  redirectUrl?: string;
  matchedTransition?: string;
  trace: NonNullable<SandboxResult['trace']>;
  probes: SandboxTrackProbe[];
}
type PlayStatus = 'idle' | 'playing' | 'paused' | 'completed' | 'blocked';
type PlaySpeed = '0.75' | '1' | '2';

const MAX_AUTOPLAY_STEPS = 12;
const MAX_SAME_PAGE_ATTEMPTS = 3;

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
  const [result, setResult] = useState<SandboxResult | null>(null);
  const [stepLog, setStepLog] = useState<SandboxStepLogEntry[]>([]);
  const [openSteps, setOpenSteps] = useState<Record<number, boolean>>({});
  const [frameNonce, setFrameNonce] = useState(0);
  const [trackProbe, setTrackProbe] = useState<SandboxTrackProbe | null>(null);
  const debSample = useDebouncedValue(`${sample.email}\0${sample.org}\0${sample.tags}`, 400);

  // Playback Director state & refs
  const [playStatus, setPlayStatus] = useState<PlayStatus>('idle');
  const [playSpeed, setPlaySpeed] = useState<PlaySpeed>('1');
  const [playCaption, setPlayCaption] = useState('');
  const playStatusRef = useRef<PlayStatus>('idle');
  const playSpeedRef = useRef<number>(1);
  const playRunIdRef = useRef(0);
  const playTimerRef = useRef<number | null>(null);
  const playStepCountRef = useRef(0);
  const seenExtraBranchRef = useRef(false);
  const cursorPosRef = useRef<{ x: number; y: number }>({ x: 76, y: 76 });
  const samePageAttemptsRef = useRef<{ pageId: string; count: number }>({ pageId: '', count: 0 });
  const prevPageKeyRef = useRef('');
  const prevHtmlRef = useRef('');
  const pendingAutoplayResRef = useRef<{ res: SandboxResult; retry: boolean } | null>(null);
  const runStepRef = useRef<(req: SandboxRequest, options?: { remountFrame?: boolean }) => void>(() => {});
  const sampleRef = useRef(sample);
  useEffect(() => {
    sampleRef.current = sample;
  }, [sample]);
  useEffect(() => {
    playSpeedRef.current = Number(playSpeed) || 1;
  }, [playSpeed]);

  const clearPlayTimer = useCallback(() => {
    if (playTimerRef.current !== null) {
      window.clearTimeout(playTimerRef.current);
      playTimerRef.current = null;
    }
  }, []);

  const cancelIframeActor = useCallback(() => {
    iframeRef.current?.contentWindow?.postMessage({ type: 'pg-sandbox-play-cancel' }, '*');
  }, []);

  const haltPlayback = useCallback((nextStatus: PlayStatus, caption = '') => {
    playRunIdRef.current += 1;
    clearPlayTimer();
    pendingAutoplayResRef.current = null;
    cancelIframeActor();
    playStatusRef.current = nextStatus;
    setPlayStatus(nextStatus);
    setPlayCaption(caption);
  }, [clearPlayTimer, cancelIframeActor]);

  const postFeedback = useCallback((fb: PendingFeedback | null) => {
    if (!fb || !iframeRef.current?.contentWindow) return;
    iframeRef.current.contentWindow.postMessage({
      type: 'pg-sandbox-feedback', message: fb.message, feedbackMode: fb.feedbackMode,
      errorSelector: fb.errorSelector ?? '', clearFields: fb.clearFields ?? [], focusField: fb.focusField ?? '',
    }, '*');
  }, []);

  const dispatchAutoplayForResult = useCallback((res: SandboxResult, retryAfterFeedback: boolean, initialDelayMs?: number) => {
    if (playStatusRef.current !== 'playing') return;
    const pageLabel = res.page_path || res.page_title || '/';

    if (res.action_type === 'page_not_found') {
      haltPlayback('blocked', t('scenarios.sandbox.autoplayBlockedNotFound', { page: pageLabel, target: res.action_message || '' }));
      return;
    }
    if (res.action_type === 'none' && res.trigger_type) {
      haltPlayback('blocked', t('scenarios.sandbox.autoplayBlockedNoMatch', { page: pageLabel }));
      return;
    }
    const hint = res.autoplay_hint;
    if ((hint?.other_branches ?? 0) > 0) seenExtraBranchRef.current = true;

    if (res.ended || Boolean(res.redirect_url) || !hint || hint.action === 'end') {
      const steps = playStepCountRef.current;
      haltPlayback(
        'completed',
        t(seenExtraBranchRef.current ? 'scenarios.sandbox.autoplayCompletedBranchHint' : 'scenarios.sandbox.autoplayCompleted', { steps }),
      );
      return;
    }
    if (playStepCountRef.current >= MAX_AUTOPLAY_STEPS) {
      haltPlayback('blocked', t('scenarios.sandbox.autoplayBlockedMaxSteps', { max: MAX_AUTOPLAY_STEPS }));
      return;
    }
    if (samePageAttemptsRef.current.pageId === res.page_id) {
      if (samePageAttemptsRef.current.count >= MAX_SAME_PAGE_ATTEMPTS) {
        haltPlayback('blocked', t('scenarios.sandbox.autoplayBlockedLoop', { page: pageLabel }));
        return;
      }
    } else {
      samePageAttemptsRef.current = { pageId: res.page_id, count: 0 };
    }

    const nextStepNo = playStepCountRef.current + 1;
    const speed = playSpeedRef.current;
    const runId = ++playRunIdRef.current;
    clearPlayTimer();

    if (hint.action === 'auto_timer') {
      setPlayCaption(t('scenarios.sandbox.autoplayStepTimer', { step: nextStepNo, page: pageLabel }));
      const waitMs = Math.round((hint.delay_ms || 1000) / speed);
      playTimerRef.current = window.setTimeout(() => {
        if (playStatusRef.current !== 'playing' || playRunIdRef.current !== runId) return;
        playStepCountRef.current += 1;
        samePageAttemptsRef.current.count += 1;
        runStepRef.current({ page_id: res.page_id, ...carrySession(res), trigger_type: 'auto_timer' });
      }, Math.max(120, waitMs));
      return;
    }

    const waitMs = initialDelayMs ?? Math.round((retryAfterFeedback ? 1150 : 280) / speed);
    if (retryAfterFeedback) {
      setPlayCaption(t('scenarios.sandbox.autoplayStepRetry', { step: nextStepNo, page: pageLabel }));
    } else if (hint.action === 'button_click') {
      setPlayCaption(t('scenarios.sandbox.autoplayStepClick', { step: nextStepNo, page: pageLabel }));
    } else {
      setPlayCaption(t('scenarios.sandbox.autoplayStepForm', { step: nextStepNo, page: pageLabel }));
    }

    playTimerRef.current = window.setTimeout(() => {
      if (playStatusRef.current !== 'playing' || playRunIdRef.current !== runId) return;
      const win = iframeRef.current?.contentWindow;
      if (!win) return;
      samePageAttemptsRef.current.count += 1;
      if (retryAfterFeedback) {
        setPlayCaption(t('scenarios.sandbox.autoplayStepForm', { step: nextStepNo, page: pageLabel }));
      }
      win.postMessage({
        type: 'pg-sandbox-play-step',
        runId,
        speed,
        action: hint.action,
        formId: hint.form_id || '',
        buttonPath: hint.button_path || '',
        buttonAction: hint.button_action || '',
        fieldHints: hint.field_hints ?? {},
        onlyEmpty: retryAfterFeedback,
        focusField: res.focus_field || '',
        sample: {
          email: sampleRef.current.email.trim() || 'alice@example.com',
          name: 'Alice Zhang',
          org: sampleRef.current.org.trim() || 'Engineering',
        },
        startCursor: cursorPosRef.current,
        labels: {
          typing: t('scenarios.sandbox.autoplayTyping'),
          clicking: t('scenarios.sandbox.autoplayClicking'),
          submitting: t('scenarios.sandbox.autoplaySubmitting'),
        },
      }, '*');
    }, Math.max(40, waitMs));
  }, [clearPlayTimer, haltPlayback, t]);

  const { mutate: mutateStep, reset: resetStep, isPending, isError, error } = useMutation({
    mutationFn: async (vars: { req: SandboxRequest; seq: number; forceRemount: boolean; recordHistory: boolean }) => ({
      res: await renderScenarioSandbox(scenarioId, vars.req),
      seq: vars.seq,
      forceRemount: vars.forceRemount,
      recordHistory: vars.recordHistory,
    }),
    onSuccess: ({ res, seq, forceRemount, recordHistory }) => {
      if (seq !== stepSeqRef.current) return;
      const prevKey = prevPageKeyRef.current;
      const nextKey = `${res.page_id}:${forceRemount ? 'remount' : 'stay'}`;
      const nextHtml = res.html ?? '';
      const htmlChanged = nextHtml !== prevHtmlRef.current;
      const frameWillReload = forceRemount || !prevKey || !prevKey.startsWith(`${res.page_id}:`) || htmlChanged;
      prevPageKeyRef.current = nextKey;
      prevHtmlRef.current = nextHtml;

      if (forceRemount) setFrameNonce(n => n + 1);
      setResult(res);
      if (recordHistory) {
        setStepLog(prev => {
          const stepNo = prev.length + 1;
          const triggerLabel = res.trigger_type
            ? labelOf(t, TRIGGER_KEY, res.trigger_type)
            : res.page_load_redirected
              ? labelOf(t, TRIGGER_KEY, 'page_load')
              : prev.length === 0
                ? t('scenarios.sandbox.initialLoad')
                : t('scenarios.sandbox.manualJump');
          const nextEntry: SandboxStepLogEntry = {
            stepNo,
            pagePath: res.page_path || '/',
            pageTitle: res.page_title || res.page_path || '/',
            triggerLabel,
            actionType: res.action_type || '',
            actionMessage: res.action_message,
            redirectUrl: res.redirect_url,
            matchedTransition: res.matched_transition,
            trace: res.trace ?? [],
            probes: [],
          };
          setOpenSteps({ [stepNo]: true });
          return [...prev, nextEntry];
        });
      }
      const isFeedback = res.action_type === 'feedback'
        && Boolean(res.action_message || res.clear_fields?.length || res.focus_field);
      if (isFeedback) {
        const fb: PendingFeedback = { message: res.action_message ?? '', feedbackMode: res.feedback_mode || 'inline', errorSelector: res.error_selector, clearFields: res.clear_fields, focusField: res.focus_field };
        pendingFeedbackRef.current = fb;
        if (!frameWillReload) postFeedback(fb);
      } else pendingFeedbackRef.current = null;

      if (playStatusRef.current === 'playing') {
        if (frameWillReload) {
          pendingAutoplayResRef.current = { res, retry: isFeedback };
        } else {
          dispatchAutoplayForResult(res, isFeedback);
        }
      }
    },
    onError: () => {
      if (playStatusRef.current === 'playing') {
        haltPlayback('blocked', '');
      }
    },
  });

  const runStep = useCallback(
    (req: SandboxRequest, options?: { remountFrame?: boolean; recordHistory?: boolean }) => {
      const email = (req.sample_email ?? sample.email).trim() || 'alice@example.com';
      const org = (req.sample_org_path ?? sample.org).trim() || 'Engineering';
      const tags = (req.sample_tags ?? sample.tags).trim();
      const device = req.device_type ?? viewport;
      const pub = req.use_published ?? (hasPublishedSnapshot && sourceMode === 'published');
      lastTargetRef.current = targetSig(email, org, tags, device, pub);
      if (options?.remountFrame) { pendingFeedbackRef.current = null; }
      const seq = ++stepSeqRef.current;
      mutateStep({
        seq,
        forceRemount: Boolean(options?.remountFrame),
        recordHistory: options?.recordHistory ?? true,
        req: { sample_email: email, sample_name: 'Alice Zhang', sample_org_path: org, sample_tags: tags || undefined, device_type: device, use_published: pub || undefined, ...req },
      });
    },
    [mutateStep, sample, viewport, hasPublishedSnapshot, sourceMode],
  );
  useEffect(() => {
    runStepRef.current = runStep;
  }, [runStep]);

  const startAutoplay = useCallback((fromStart = false) => {
    clearPlayTimer();
    cancelIframeActor();
    setTrackProbe(null);
    playStatusRef.current = 'playing';
    setPlayStatus('playing');

    const shouldReset = fromStart
      || !result
      || result.ended
      || Boolean(result.redirect_url)
      || result.autoplay_hint?.action === 'end';

    if (shouldReset) {
      playStepCountRef.current = 0;
      seenExtraBranchRef.current = false;
      samePageAttemptsRef.current = { pageId: '', count: 0 };
      cursorPosRef.current = { x: 76, y: 76 };
      prevPageKeyRef.current = '';
      setStepLog([]);
      setOpenSteps({});
      setPlayCaption(t('scenarios.sandbox.autoplayStart'));
      runStep({}, { remountFrame: true });
      return;
    }
    if (playStatus === 'blocked') {
      playStepCountRef.current = 0;
      seenExtraBranchRef.current = false;
      samePageAttemptsRef.current = { pageId: result.page_id, count: 0 };
    }
    dispatchAutoplayForResult(result, false, 120);
  }, [clearPlayTimer, cancelIframeActor, result, playStatus, runStep, dispatchAutoplayForResult, t]);

  useEffect(() => {
    if (!open) {
      stepSeqRef.current += 1;
      haltPlayback('idle', '');
      prevPageKeyRef.current = '';
      setResult(null);
      setStepLog([]);
      setOpenSteps({});
      setTrackProbe(null);
      pendingFeedbackRef.current = null;
      resetStep();
      return;
    }
    haltPlayback('idle', '');
    prevPageKeyRef.current = '';
    setStepLog([]);
    setOpenSteps({});
    setTrackProbe(null);
    runStep({}, { remountFrame: true });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, scenarioId, sourceMode, mutateStep, resetStep]);

  useEffect(() => () => { clearPlayTimer(); }, [clearPlayTimer]);

  useEffect(() => {
    if (!open || !result?.page_id) return;
    const [e = '', o = '', tg = ''] = debSample.split('\0');
    const email = e.trim() || 'alice@example.com';
    const org = o.trim() || 'Engineering';
    const tags = tg.trim();
    const pub = hasPublishedSnapshot && sourceMode === 'published';
    if (targetSig(email, org, tags, viewport, pub) === lastTargetRef.current) return;
    if (playStatusRef.current === 'playing') haltPlayback('paused', t('scenarios.sandbox.autoplayPaused'));
    runStep({ page_id: result.page_id, ...carrySession(result), sample_email: email, sample_org_path: org, sample_tags: tags || undefined, device_type: viewport, use_published: pub || undefined }, { recordHistory: false });
  }, [open, debSample, viewport, hasPublishedSnapshot, sourceMode, result, runStep, haltPlayback, t]);

  useEffect(() => {
    if (!open) return;
    const onMessage = (ev: MessageEvent<unknown>) => {
      if (!iframeRef.current || ev.source !== iframeRef.current.contentWindow || !ev.data || typeof ev.data !== 'object') return;
      const msg = ev.data as Record<string, unknown>;
      if (msg.type === 'pg-sandbox-cursor') {
        if (typeof msg.x === 'number' && typeof msg.y === 'number') {
          cursorPosRef.current = { x: msg.x, y: msg.y };
        }
      } else if (msg.type === 'pg-sandbox-play-interrupted') {
        if (playStatusRef.current === 'playing') {
          haltPlayback('paused', t('scenarios.sandbox.autoplayInterrupted'));
        }
      } else if (msg.type === 'pg-sandbox-play-error') {
        if (playStatusRef.current === 'playing') {
          const pageLabel = result?.page_path || result?.page_title || '/';
          const key = msg.reason === 'no_button' ? 'scenarios.sandbox.autoplayBlockedNoButton' : 'scenarios.sandbox.autoplayBlockedNoForm';
          haltPlayback('blocked', t(key, { page: pageLabel }));
        }
      } else if (msg.type === 'pg-sandbox-submit') {
        setTrackProbe(null);
        if (playStatusRef.current === 'playing') playStepCountRef.current += 1;
        runStep({ page_id: result?.page_id, ...carrySession(result), trigger_type: 'form_submit', form_data: asStringMap(msg.formData), form_id: asMsgStr(msg.formId) || undefined });
      } else if (msg.type === 'pg-sandbox-click') {
        setTrackProbe(null);
        if (playStatusRef.current === 'playing') playStepCountRef.current += 1;
        runStep({ page_id: result?.page_id, ...carrySession(result), trigger_type: 'button_click', click_path: asMsgStr(msg.path), button_action: asMsgStr(msg.action) || undefined });
      } else if (msg.type === 'pg-sandbox-track') {
        const probe: SandboxTrackProbe = { tracked: Boolean(msg.tracked), eventType: asMsgStr(msg.eventType, 'page_link_clicked'), linkKind: asMsgStr(msg.linkKind, 'external'), label: asMsgStr(msg.label), href: asMsgStr(msg.href), goal: Boolean(msg.goal), reason: asMsgStr(msg.reason), internalPath: asMsgStr(msg.internalPath) };
        setTrackProbe(probe);
        setStepLog(prev => {
          if (prev.length === 0) return prev;
          const next = [...prev];
          const last = next[next.length - 1]!;
          next[next.length - 1] = { ...last, probes: [...last.probes, probe] };
          return next;
        });
      }
    };
    window.addEventListener('message', onMessage);
    return () => window.removeEventListener('message', onMessage);
  }, [open, result, runStep, haltPlayback, t]);

  const varEntries = Object.entries(result?.variables ?? {});
  const flowVarEntries = Object.entries(result?.flow_vars ?? {});
  const hasAutoTimer = Boolean(result && ((result.current_triggers ?? []).includes('auto_timer') || result.page_type === 'delay'));

  const actionBanner = useMemo<{ tone: AlertTone; text: string } | null>(() => {
    if (!result) return null;
    switch (result.action_type) {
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
    <Button
      size="xs"
      variant="secondary"
      disabled={!result?.page_id || !hasAutoTimer || isPending || playStatus === 'playing'}
      onClick={() => runStep({ page_id: result?.page_id, ...carrySession(result), trigger_type: 'auto_timer' })}
    >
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
          <Button
            size="sm"
            variant="secondary"
            loading={isPending && playStatus !== 'playing'}
            onClick={() => {
              playStepCountRef.current = 0;
              seenExtraBranchRef.current = false;
              samePageAttemptsRef.current = { pageId: '', count: 0 };
              prevPageKeyRef.current = '';
              prevHtmlRef.current = '';
              setStepLog([]);
              setOpenSteps({});
              setTrackProbe(null);
              haltPlayback('idle', '');
              runStep({}, { remountFrame: true });
            }}
          >
            <RotateCcw className="h-3.5 w-3.5" />{t('scenarios.sandbox.reset')}
          </Button>
          <Button variant="primary" size="sm" onClick={() => onOpenChange(false)}>{t('common.close')}</Button>
        </>
      }
    >
      <div className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-surface-muted/35 p-2.5">
          <div className="flex flex-wrap items-center gap-2">
            {/* Auto-play director controls */}
            <div className="flex items-center gap-1.5 rounded-lg border border-brand-border/60 bg-surface px-1.5 py-1 shadow-2xs">
              {playStatus === 'playing' ? (
                <Button size="xs" variant="secondary" onClick={() => haltPlayback('paused', t('scenarios.sandbox.autoplayPaused'))}>
                  <Pause className="size-3" />{t('scenarios.sandbox.autoplayPause')}
                </Button>
              ) : (
                <Button
                  size="xs"
                  variant="primary"
                  disabled={!result?.page_id || isPending}
                  onClick={() => startAutoplay(playStatus === 'completed')}
                >
                  <Play className="size-3 fill-current" />
                  {playStatus === 'paused'
                    ? t('scenarios.sandbox.autoplayResume')
                    : playStatus === 'completed'
                      ? t('scenarios.sandbox.autoplayReplay')
                      : t('scenarios.sandbox.autoplayStart')}
                </Button>
              )}
              {(playStatus === 'playing' || playStatus === 'paused') && (
                <Button
                  size="iconSm"
                  variant="ghost"
                  onClick={() => haltPlayback('idle', '')}
                  title={t('scenarios.sandbox.autoplayStop')}
                  aria-label={t('scenarios.sandbox.autoplayStop')}
                >
                  <Square className="size-3 fill-current" />
                </Button>
              )}
              <Segmented<PlaySpeed>
                ariaLabel={t('scenarios.sandbox.autoplaySpeed')}
                size="sm"
                value={playSpeed}
                onChange={next => {
                  playSpeedRef.current = Number(next) || 1;
                  setPlaySpeed(next);
                }}
                options={[
                  { value: '0.75', label: '0.75×' },
                  { value: '1', label: '1×' },
                  { value: '2', label: '2×' },
                ]}
              />
            </div>

            {result && (result.pages?.length ?? 0) > 0 && (
              <Select
                size="sm"
                value={result.page_id}
                onValueChange={pid => {
                  if (playStatusRef.current === 'playing') haltPlayback('paused', t('scenarios.sandbox.autoplayPaused'));
                  runStep({ page_id: pid, ...carrySession(result) }, { remountFrame: true });
                }}
                className="w-48 bg-surface"
                options={result.pages.map(p => ({ value: p.id, label: `${p.is_entry ? '★ ' : ''}${p.title || p.path} (${p.path})` }))}
              />
            )}
            <Tooltip content={t('scenarios.sandbox.sampleEmail')} side="bottom">
              <label className="inline-flex items-center gap-1 text-[11px] font-medium text-ink-muted">
                <span>{t('scenarios.sandbox.sampleEmailLabel')}</span>
                <Input aria-label={t('scenarios.sandbox.sampleEmail')} value={sample.email} onChange={e => setSample(s => ({ ...s, email: e.target.value }))} placeholder={t('scenarios.sandbox.sampleEmail')} className="h-8 w-40 bg-surface font-mono text-xs" />
              </label>
            </Tooltip>
            <Tooltip content={t('scenarios.sandbox.sampleOrg')} side="bottom">
              <label className="inline-flex items-center gap-1 text-[11px] font-medium text-ink-muted">
                <span>{t('scenarios.sandbox.sampleOrgLabel')}</span>
                <Input aria-label={t('scenarios.sandbox.sampleOrg')} value={sample.org} onChange={e => setSample(s => ({ ...s, org: e.target.value }))} placeholder={t('scenarios.sandbox.sampleOrg')} className="h-8 w-28 bg-surface text-xs" />
              </label>
            </Tooltip>
            <Tooltip content={t('scenarios.sandbox.sampleTags')} side="bottom">
              <label className="inline-flex items-center gap-1 text-[11px] font-medium text-ink-muted">
                <span>{t('scenarios.sandbox.sampleTagsLabel')}</span>
                <Input aria-label={t('scenarios.sandbox.sampleTags')} value={sample.tags} onChange={e => setSample(s => ({ ...s, tags: e.target.value }))} placeholder={t('scenarios.sandbox.sampleTags')} className="h-8 w-24 bg-surface text-xs" />
              </label>
            </Tooltip>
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
          <div className="relative flex justify-center rounded-xl border border-border bg-surface-muted/45 p-3">
            {!result && !isError ? <Skeleton className="h-[520px] w-full rounded-lg" /> : (
              <iframe
                key={`${result?.page_id ?? 'empty'}-${frameNonce}`}
                ref={iframeRef}
                title={t('scenarios.sandbox.frameTitle')}
                sandbox="allow-scripts allow-forms"
                referrerPolicy="no-referrer"
                srcDoc={result?.html ?? ''}
                onLoad={() => {
                  if (pendingFeedbackRef.current) postFeedback(pendingFeedbackRef.current);
                  const queued = pendingAutoplayResRef.current;
                  if (queued && playStatusRef.current === 'playing') {
                    pendingAutoplayResRef.current = null;
                    dispatchAutoplayForResult(queued.res, queued.retry);
                  }
                }}
                className={cn('h-[min(56vh,520px)] min-h-[420px] w-full rounded-lg border border-border-strong bg-white shadow-xs transition-[max-width] duration-200 group-data-[expanded=true]/modal:h-[calc(94dvh-280px)]', viewport === 'mobile' && 'max-w-[390px]')}
              />
            )}

            {/* Floating live narration subtitle pill during / after auto-play */}
            {playCaption && playStatus !== 'idle' && (
              <div
                role="status"
                aria-live="polite"
                className={cn(
                  'pointer-events-none absolute top-5 left-1/2 z-10 flex max-w-[calc(100%-2rem)] -translate-x-1/2 items-center gap-2 rounded-full border px-3.5 py-1.5 text-xs font-medium shadow-lg backdrop-blur-md',
                  playStatus === 'completed'
                    ? 'border-success-border bg-success-soft/95 text-success-ink'
                    : playStatus === 'blocked'
                      ? 'border-warning-border bg-warning-soft/95 text-warning-ink'
                      : 'border-border-strong bg-surface/95 text-ink',
                )}
              >
                {playStatus === 'completed' ? (
                  <CheckCircle2 className="size-3.5 shrink-0 text-success" aria-hidden />
                ) : playStatus === 'blocked' ? (
                  <AlertTriangle className="size-3.5 shrink-0 text-warning" aria-hidden />
                ) : (
                  <MousePointerClick className={cn('size-3.5 shrink-0 text-brand', playStatus === 'playing' && 'animate-pulse')} aria-hidden />
                )}
                <span className="truncate">{playCaption}</span>
              </div>
            )}
          </div>
          <div className="flex max-h-[580px] flex-col gap-3 overflow-y-auto overscroll-contain rounded-xl border border-border bg-surface-muted/30 p-3 text-xs group-data-[expanded=true]/modal:max-h-[calc(94dvh-280px)]">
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
            {stepLog.length > 0 && (
              <div className="border-t border-border pt-2.5">
                <div className="mb-1.5 font-semibold text-ink">{t('scenarios.sandbox.historyTitle', { count: stepLog.length })}</div>
                <div className="space-y-1.5">
                  {[...stepLog].reverse().map(entry => {
                    const isOpen = Boolean(openSteps[entry.stepNo]);
                    const actionLabel = entry.actionType && entry.actionType !== 'none'
                      ? labelOf(t, ACTION_KEY, entry.actionType)
                      : '';
                    return (
                      <div key={entry.stepNo} className="overflow-hidden rounded-lg border border-border bg-surface">
                        <button
                          type="button"
                          aria-expanded={isOpen}
                          onClick={() => setOpenSteps(prev => ({ ...prev, [entry.stepNo]: !prev[entry.stepNo] }))}
                          className="flex w-full items-center justify-between gap-1.5 px-2 py-1.5 text-left hover:bg-surface-hover/55"
                        >
                          <div className="min-w-0 flex-1">
                            <div className="flex flex-wrap items-center gap-1">
                              <span className="font-mono text-[10px] font-semibold text-brand-ink">{t('scenarios.sandbox.stepLabel', { step: entry.stepNo })}</span>
                              <span className="truncate font-mono text-[11px] font-medium text-ink" title={entry.pagePath}>{entry.pagePath}</span>
                              {actionLabel && (
                                <Badge size="sm" tone={entry.actionType === 'feedback' ? 'warning' : entry.actionType === 'page_not_found' ? 'danger' : 'info'}>
                                  {actionLabel}
                                </Badge>
                              )}
                            </div>
                            <div className="mt-0.5 truncate text-[10px] text-ink-muted">{entry.triggerLabel}</div>
                          </div>
                          {isOpen ? <ChevronDown className="h-3.5 w-3.5 shrink-0 text-ink-muted" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0 text-ink-muted" />}
                        </button>
                        {isOpen && (
                          <div className="space-y-1.5 border-t border-border/70 bg-surface-muted/20 px-2 py-1.5 text-[11px]">
                            {entry.actionMessage && (
                              <div className="rounded border border-border bg-surface px-2 py-1 text-[10px] text-ink-secondary">{entry.actionMessage}</div>
                            )}
                            {entry.redirectUrl && (
                              <div className="truncate rounded border border-info-border bg-info-soft/40 px-2 py-1 font-mono text-[10px] text-info-ink" title={entry.redirectUrl}>→ {entry.redirectUrl}</div>
                            )}
                            {entry.probes.length > 0 && (
                              <div className="space-y-1">
                                {entry.probes.map((probe, pi) => (
                                  <div key={pi} className="rounded border border-border bg-surface px-2 py-1 text-[10px]">
                                    <div className="flex flex-wrap items-center gap-1">
                                      <Badge size="sm" tone={probe.tracked ? 'success' : 'neutral'}>{t(probe.tracked ? 'scenarios.sandbox.trackProbeTracked' : 'scenarios.sandbox.trackProbeIgnored')}</Badge>
                                      <span className="truncate font-medium text-ink">{probe.label || probe.eventType}</span>
                                      {probe.goal && <Star className="h-2.5 w-2.5 fill-warning text-warning" aria-hidden />}
                                    </div>
                                    {probe.href && <div className="mt-0.5 truncate font-mono text-ink-muted">{probe.href}</div>}
                                  </div>
                                ))}
                              </div>
                            )}
                            {entry.trace.length > 0 && (
                              <div className="space-y-1">
                                <div className="text-[10px] font-medium text-ink-muted">{t('scenarios.sandbox.traceTitle', { count: entry.trace.length })}</div>
                                {entry.trace.map((step, idx) => (
                                  <div key={`${step.kind}-${step.id ?? idx}-${idx}`} className="rounded-md border border-border bg-surface px-2 py-1 text-[10px]">
                                    <div className="flex items-center justify-between gap-1.5">
                                      <span className="truncate font-mono font-medium text-ink">{step.action || step.kind}</span>
                                      <Badge size="sm" tone={step.matched ? 'success' : 'neutral'}>{t(step.matched ? 'scenarios.sandbox.matchedBadge' : 'scenarios.sandbox.skippedBadge')}</Badge>
                                    </div>
                                    <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-ink-muted">
                                      {step.trigger && <span>{step.trigger}</span>}
                                      {typeof step.priority === 'number' && <span>P{step.priority}</span>}
                                      {step.reason && <span className="truncate">{step.reason}</span>}
                                    </div>
                                    {step.detail && <div className="mt-0.5 break-all font-mono text-ink-secondary">{step.detail}</div>}
                                  </div>
                                ))}
                              </div>
                            )}
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              </div>
            )}
          </div>
        </div>
      </div>
    </Modal>
  );
}
