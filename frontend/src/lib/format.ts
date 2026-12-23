import type { MillisTime } from '@/api/generated';

export type TimeLike = MillisTime | string | Date | undefined;
const UTC8_OFFSET_MS = 8 * 60 * 60 * 1000;
const pad2 = (n: number) => String(n).padStart(2, '0');

export function toDate(value: TimeLike): Date | null {
  if (value == null || value === '') return null;
  if (value instanceof Date) return Number.isNaN(value.getTime()) ? null : value;
  if (typeof value === 'number' && (!Number.isFinite(value) || value <= 0)) return null;
  const d = new Date(value);
  return Number.isNaN(d.getTime()) ? null : d;
}

export function getUtc8Parts(d: Date) {
  const s = new Date(d.getTime() + UTC8_OFFSET_MS);
  return {
    year: s.getUTCFullYear(), month: s.getUTCMonth() + 1, day: s.getUTCDate(),
    hours: s.getUTCHours(), minutes: s.getUTCMinutes(), seconds: s.getUTCSeconds(),
  };
}

export function formatDateTime(value: TimeLike, includeSeconds = false): string {
  const d = toDate(value);
  if (!d) return '—';
  const p = getUtc8Parts(d);
  const time = includeSeconds ? `${pad2(p.hours)}:${pad2(p.minutes)}:${pad2(p.seconds)}` : `${pad2(p.hours)}:${pad2(p.minutes)}`;
  return `${p.year}/${pad2(p.month)}/${pad2(p.day)} ${time}`;
}

export function formatShortTime(value: TimeLike): string {
  const d = toDate(value);
  if (!d) return '—';
  const p = getUtc8Parts(d);
  return `${pad2(p.hours)}:${pad2(p.minutes)}:${pad2(p.seconds)}`;
}

export function formatDate(value: TimeLike): string {
  const d = toDate(value);
  if (!d) return '—';
  const p = getUtc8Parts(d);
  return `${p.year}/${pad2(p.month)}/${pad2(p.day)}`;
}

export function formatShortDate(value: TimeLike): string {
  const d = toDate(value);
  if (!d) return '—';
  const p = getUtc8Parts(d);
  return `${pad2(p.month)}.${pad2(p.day)}`;
}

export function formatClockHM(value: TimeLike): string {
  const d = toDate(value);
  if (!d) return '—';
  const p = getUtc8Parts(d);
  return `${pad2(p.hours)}:${pad2(p.minutes)}`;
}

export function formatUtc8Clock(value: TimeLike): { dateStr: string; timeStr: string } {
  const d = toDate(value);
  if (!d) return { dateStr: '0000-00-00', timeStr: '00:00:00' };
  const p = getUtc8Parts(d);
  return {
    dateStr: `${p.year}-${pad2(p.month)}-${pad2(p.day)}`,
    timeStr: `${pad2(p.hours)}:${pad2(p.minutes)}:${pad2(p.seconds)}`,
  };
}

export function formatDateInput(value: TimeLike): string {
  const d = toDate(value);
  if (!d) return '';
  const p = getUtc8Parts(d);
  return `${p.year}-${pad2(p.month)}-${pad2(p.day)}`;
}

export function formatBytes(bytes: number | null | undefined): string {
  if (bytes == null || !Number.isFinite(bytes) || bytes < 0) return '—';
  if (bytes === 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let idx = 0;
  let val = bytes;
  while (val >= 1024 && idx < units.length - 1) { val /= 1024; idx++; }
  return `${val >= 100 || idx === 0 ? Math.round(val) : val.toFixed(1)} ${units[idx]}`;
}

export function formatPercent(numerator: number, denominator: number, digits = 0): string {
  if (!Number.isFinite(numerator) || !Number.isFinite(denominator) || denominator <= 0) return '0%';
  const pct = (numerator / denominator) * 100;
  return `${digits > 0 ? pct.toFixed(digits) : Math.round(pct)}%`;
}

export function formatDurationSeconds(seconds: number | null | undefined, locale: 'zh-CN' | 'en-US' = 'zh-CN'): string {
  if (seconds == null || !Number.isFinite(seconds) || seconds < 0) return '—';
  const s = Math.floor(seconds);
  const d = Math.floor(s / 86400), h = Math.floor((s % 86400) / 3600), m = Math.floor((s % 3600) / 60), rem = s % 60;
  if (locale === 'en-US') return d > 0 ? `${d}d ${h}h` : h > 0 ? `${h}h ${m}m` : m > 0 ? `${m}m` : `${rem}s`;
  return d > 0 ? `${d} 天 ${h} 小时` : h > 0 ? `${h} 小时 ${m} 分钟` : m > 0 ? `${m} 分钟` : `${rem} 秒`;
}

export function formatDwellMs(ms: number | null | undefined, locale: 'zh-CN' | 'en-US' = 'zh-CN'): string {
  if (ms == null || !Number.isFinite(ms) || ms <= 0) return '—';
  if (ms < 1000) return locale === 'en-US' ? '<1s' : '<1 秒';
  const totalSec = Math.round(ms / 1000);
  const h = Math.floor(totalSec / 3600);
  const m = Math.floor((totalSec % 3600) / 60);
  const s = totalSec % 60;
  if (locale === 'en-US') {
    if (h > 0) return m > 0 ? `${h}h ${m}m` : `${h}h`;
    if (m > 0) return s > 0 ? `${m}m ${s}s` : `${m}m`;
    return `${s}s`;
  }
  if (h > 0) return m > 0 ? `${h} 小时 ${m} 分` : `${h} 小时`;
  if (m > 0) return s > 0 ? `${m} 分 ${s} 秒` : `${m} 分`;
  return `${s} 秒`;
}

const NUMBER_FORMATTER = new Intl.NumberFormat();
const RELATIVE_TIME_FORMATTERS: Record<'zh-CN' | 'en-US', Intl.RelativeTimeFormat> = {
  'zh-CN': new Intl.RelativeTimeFormat('zh-CN', { numeric: 'auto' }),
  'en-US': new Intl.RelativeTimeFormat('en-US', { numeric: 'auto' }),
};

export const formatNumber = (n: number | null | undefined): string =>
  n == null || !Number.isFinite(n) ? '0' : NUMBER_FORMATTER.format(n);

export function safeHttpUrl(raw: string | null | undefined): string {
  const trimmed = (raw ?? '').trim();
  if (!trimmed) return '';
  try {
    const parsed = new URL(trimmed);
    return parsed.protocol === 'http:' || parsed.protocol === 'https:' ? parsed.href : '';
  } catch {
    return '';
  }
}

export function formatRelativeTime(value: TimeLike, locale: 'zh-CN' | 'en-US' = 'zh-CN', now = Date.now()): string {
  const d = toDate(value);
  if (!d) return '—';
  const diffMs = d.getTime() - now;
  const absMin = Math.abs(diffMs) / 60_000;
  const rtf = RELATIVE_TIME_FORMATTERS[locale];
  if (absMin < 60) return rtf.format(Math.round(diffMs / 60_000), 'minute');
  if (absMin < 1440) return rtf.format(Math.round(diffMs / 3_600_000), 'hour');
  if (absMin < 10_080) return rtf.format(Math.round(diffMs / 86_400_000), 'day');
  return formatDateTime(d);
}

const BARE_WALL_CLOCK_RE = /^(\d{4}-\d{2}-\d{2})[T ](\d{2}:\d{2})(?::(\d{2}))?$/;

export function toRFC3339(localDatetime: string): string {
  const trimmed = localDatetime.trim();
  if (!trimmed) return '';
  const bare = trimmed.match(BARE_WALL_CLOCK_RE);
  if (bare) {
    const candidate = `${bare[1]}T${bare[2]}:${bare[3] ?? '00'}+08:00`;
    return Number.isNaN(Date.parse(candidate)) ? localDatetime : candidate;
  }
  const d = new Date(trimmed);
  if (Number.isNaN(d.getTime())) return localDatetime;
  const p = getUtc8Parts(d);
  return `${p.year}-${pad2(p.month)}-${pad2(p.day)}T${pad2(p.hours)}:${pad2(p.minutes)}:${pad2(p.seconds)}+08:00`;
}

export function toDatetimeLocalValue(value: TimeLike): string {
  const d = toDate(value);
  if (!d) return '';
  const p = getUtc8Parts(d);
  return `${p.year}-${pad2(p.month)}-${pad2(p.day)}T${pad2(p.hours)}:${pad2(p.minutes)}`;
}

export function normalizeMailboxInput(raw: string): string {
  const trimmed = raw.trim();
  const lt = trimmed.lastIndexOf('<');
  const gt = trimmed.lastIndexOf('>');
  if (lt >= 0 && gt > lt) {
    const inner = trimmed.slice(lt + 1, gt).trim();
    if (inner) return inner.toLowerCase();
  }
  return trimmed.toLowerCase();
}

export function splitTokenList(raw: string, sep: RegExp = /[\r\n,;]+/): string[] {
  return raw.split(sep).map(s => s.trim()).filter(Boolean);
}
