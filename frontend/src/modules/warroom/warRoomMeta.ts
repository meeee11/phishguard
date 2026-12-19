import {
  CheckCircle2, Download, ExternalLink, KeyRound, MailOpen, MousePointerClick, QrCode, Terminal,
} from 'lucide-react';

export type FeedFilter = 'all' | 'submit' | 'click' | 'open';
export type EventLabelKey =
  | 'warRoom.eventPayload' | 'warRoom.eventSubmitted' | 'warRoom.eventDownloaded' | 'warRoom.eventQr'
  | 'warRoom.eventClicked' | 'warRoom.eventPageLink' | 'warRoom.eventCompleted' | 'warRoom.eventOpened';

export interface EventMeta {
  icon: typeof KeyRound;
  labelKey: EventLabelKey;
  bar: string;
  badge: string;
  severity: number;
  stage: string;
  group: Exclude<FeedFilter, 'all'>;
  critical?: boolean;
}

const ev = (
  icon: typeof KeyRound, labelKey: EventLabelKey, bar: string, badge: string,
  severity: number, stage: string, group: Exclude<FeedFilter, 'all'>, critical?: boolean,
): EventMeta => ({ icon, labelKey, bar, badge, severity, stage, group, critical });

const DEFAULT_META = ev(MailOpen, 'warRoom.eventOpened', 'bg-indigo-400', 'bg-indigo-500/15 text-indigo-200 border-indigo-500/35', 1, 'opened', 'open');

const META_BY_TYPE: Record<string, EventMeta> = {
  form_submitted: ev(KeyRound, 'warRoom.eventSubmitted', 'bg-rose-500', 'bg-rose-500/15 text-rose-200 border-rose-500/35', 4, 'submitted', 'submit', true),
  file_downloaded: ev(Download, 'warRoom.eventDownloaded', 'bg-orange-500', 'bg-orange-500/15 text-orange-200 border-orange-500/35', 3, 'downloaded', 'submit', true),
  payload_executed: ev(Terminal, 'warRoom.eventPayload', 'bg-fuchsia-500', 'bg-fuchsia-500/15 text-fuchsia-200 border-fuchsia-500/35', 5, 'payload', 'submit', true),
  qr_scanned: ev(QrCode, 'warRoom.eventQr', 'bg-amber-400', 'bg-amber-500/15 text-amber-200 border-amber-500/35', 2, 'clicked', 'click'),
  link_clicked: ev(MousePointerClick, 'warRoom.eventClicked', 'bg-amber-400', 'bg-amber-500/15 text-amber-200 border-amber-500/35', 2, 'clicked', 'click'),
  page_link_clicked: ev(ExternalLink, 'warRoom.eventPageLink', 'bg-sky-400', 'bg-sky-500/15 text-sky-200 border-sky-500/35', 2, 'clicked', 'click'),
  flow_completed: ev(CheckCircle2, 'warRoom.eventCompleted', 'bg-cyan-400', 'bg-cyan-500/15 text-cyan-200 border-cyan-500/35', 2, 'clicked', 'click'),
};

export const getEventMeta = (type: string): EventMeta => META_BY_TYPE[type] ?? DEFAULT_META;
export const getEventFilterGroup = (type: string): Exclude<FeedFilter, 'all'> | null =>
  type === 'email_opened' ? 'open' : (META_BY_TYPE[type]?.group ?? null);

export const STATUS_PILL_CLASSES: Record<string, string> = {
  running: 'border-emerald-400/45 bg-emerald-500/15 text-emerald-200',
  scheduled: 'border-sky-400/45 bg-sky-500/15 text-sky-200',
  paused: 'border-amber-400/45 bg-amber-500/15 text-amber-200',
  completed: 'border-indigo-400/45 bg-indigo-500/15 text-indigo-200',
};
export const DEFAULT_STATUS_PILL = 'border-slate-700 bg-slate-900/80 text-slate-300';

export const PULSE_SERIES_LEGEND = [
  { key: 'open', labelKey: 'warRoom.pulseLegendOpen', dot: 'bg-indigo-400' },
  { key: 'click', labelKey: 'warRoom.pulseLegendClick', dot: 'bg-amber-400' },
  { key: 'submit', labelKey: 'warRoom.pulseLegendSubmit', dot: 'bg-rose-400' },
] as const;

const UTC8_FMT = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai', year: 'numeric', month: '2-digit', day: '2-digit',
  hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false,
});

export function formatUtc8Clock(date: Date) {
  const m = Object.fromEntries(UTC8_FMT.formatToParts(date).map(p => [p.type, p.value]));
  return {
    dateStr: `${m.year ?? '0000'}-${m.month ?? '00'}-${m.day ?? '00'}`,
    timeStr: `${m.hour ?? '00'}:${m.minute ?? '00'}:${m.second ?? '00'}`,
  };
}

let sharedAudioCtx: AudioContext | null = null;

function getAudioContext(): AudioContext | null {
  if (sharedAudioCtx && sharedAudioCtx.state !== 'closed') {
    if (sharedAudioCtx.state === 'suspended') void sharedAudioCtx.resume().catch(() => {});
    return sharedAudioCtx;
  }
  const Ctor = window.AudioContext || (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
  if (!Ctor) return null;
  sharedAudioCtx = new Ctor();
  return sharedAudioCtx;
}

export function playTacticalChime() {
  try {
    const ctx = getAudioContext();
    if (!ctx) return;
    const now = ctx.currentTime;
    [587.33, 880].forEach((freq, i) => {
      const t0 = now + i * 0.09;
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      osc.type = 'sine';
      osc.frequency.setValueAtTime(freq, t0);
      gain.gain.setValueAtTime(0.001, t0);
      gain.gain.exponentialRampToValueAtTime(0.06, t0 + 0.02);
      gain.gain.exponentialRampToValueAtTime(0.0001, t0 + 0.28);
      osc.connect(gain);
      gain.connect(ctx.destination);
      osc.start(t0);
      osc.stop(t0 + 0.3);
    });
  } catch { /* ignore Web Audio errors */ }
}

/** Runs `cb` on an interval only while the page is visible, syncing once on tab return. */
export function startVisibleInterval(cb: () => void, ms: number): () => void {
  const id = window.setInterval(() => {
    if (!document.hidden) cb();
  }, ms);
  const onVis = () => {
    if (!document.hidden) cb();
  };
  document.addEventListener('visibilitychange', onVis);
  return () => {
    window.clearInterval(id);
    document.removeEventListener('visibilitychange', onVis);
  };
}

export function buildMonotonePath(coords: ReadonlyArray<{ x: number; y: number }>): string {
  const n = coords.length;
  if (n === 0) return '';
  const f = (v: number) => v.toFixed(1);
  if (n === 1) return `M ${f(coords[0]!.x)} ${f(coords[0]!.y)}`;
  if (n === 2) return `M ${f(coords[0]!.x)} ${f(coords[0]!.y)} L ${f(coords[1]!.x)} ${f(coords[1]!.y)}`;

  const dx = coords.slice(0, -1).map((p, i) => coords[i + 1]!.x - p.x);
  const sec = dx.map((h, i) => (h !== 0 ? (coords[i + 1]!.y - coords[i]!.y) / h : 0));
  const m = Array.from({ length: n }, (_, i) =>
    i === 0 ? sec[0]! : i === n - 1 ? sec[n - 2]! : sec[i - 1]! * sec[i]! <= 0 ? 0 : (sec[i - 1]! + sec[i]!) / 2,
  );
  for (let i = 0; i < n - 1; i++) {
    const s = sec[i]!;
    if (Math.abs(s) < 1e-9) { m[i] = m[i + 1] = 0; continue; }
    const a = m[i]! / s, b = m[i + 1]! / s, hyp = Math.hypot(a, b);
    if (hyp > 3) { const sc = 3 / hyp; m[i] = sc * a * s; m[i + 1] = sc * b * s; }
  }
  let d = `M ${f(coords[0]!.x)} ${f(coords[0]!.y)}`;
  for (let i = 0; i < n - 1; i++) {
    const p1 = coords[i]!, p2 = coords[i + 1]!, h = dx[i]!;
    d += ` C ${f(p1.x + h / 3)} ${f(p1.y + (m[i]! * h) / 3)}, ${f(p2.x - h / 3)} ${f(p2.y - (m[i + 1]! * h) / 3)}, ${f(p2.x)} ${f(p2.y)}`;
  }
  return d;
}

export const closeAreaPath = (linePath: string, coords: ReadonlyArray<{ x: number; y: number }>, baseline: string) =>
  !linePath || coords.length === 0 ? '' : `${linePath} L ${coords[coords.length - 1]!.x.toFixed(1)} ${baseline} L ${coords[0]!.x.toFixed(1)} ${baseline} Z`;
