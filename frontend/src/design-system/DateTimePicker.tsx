import { useEffect, useMemo, useRef, useState } from 'react';
import * as PopoverPrimitive from '@radix-ui/react-popover';
import { Calendar, ChevronLeft, ChevronRight, Clock, X } from 'lucide-react';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { getUtc8Parts } from '@/lib/format';
import { useFieldContext } from './fieldContext';

const pad2 = (n: number) => String(n).padStart(2, '0');
const formatDateValue = (y: number, m: number, d: number) => `${y}-${pad2(m + 1)}-${pad2(d)}`;
const formatDateTimeValue = (y: number, m: number, d: number, h: number, min: number) =>
  `${formatDateValue(y, m, d)}T${pad2(h)}:${pad2(min)}`;

interface ParsedDate { year: number; month: number; day: number; hours: number; minutes: number }
interface CalendarCell { year: number; month: number; day: number; inCurrentMonth: boolean }

function parseValue(raw: string): ParsedDate | null {
  const m = raw.match(/^(\d{4})-(\d{2})-(\d{2})(?:[T ](\d{2}):(\d{2}))?/);
  if (!m) return null;
  const year = Number(m[1]), month = Number(m[2]) - 1, day = Number(m[3]);
  if (month < 0 || month > 11 || day < 1 || day > 31) return null;
  return { year, month, day, hours: m[4] !== undefined ? Number(m[4]) : 9, minutes: m[5] !== undefined ? Number(m[5]) : 0 };
}

function buildMonthGrid(year: number, month: number): CalendarCell[] {
  const startOffset = (new Date(Date.UTC(year, month, 1)).getUTCDay() + 6) % 7;
  const daysInMonth = new Date(Date.UTC(year, month + 1, 0)).getUTCDate();
  const prevMonthDays = new Date(Date.UTC(year, month, 0)).getUTCDate();
  const cells: CalendarCell[] = [];
  for (let i = startOffset - 1; i >= 0; i--) {
    const d = new Date(Date.UTC(year, month - 1, prevMonthDays - i));
    cells.push({ year: d.getUTCFullYear(), month: d.getUTCMonth(), day: d.getUTCDate(), inCurrentMonth: false });
  }
  for (let day = 1; day <= daysInMonth; day++) cells.push({ year, month, day, inCurrentMonth: true });
  while (cells.length < 42) {
    const d = new Date(Date.UTC(year, month + 1, cells.length - (startOffset + daysInMonth) + 1));
    cells.push({ year: d.getUTCFullYear(), month: d.getUTCMonth(), day: d.getUTCDate(), inCurrentMonth: false });
  }
  return cells;
}

const WEEKDAYS_ZH = ['一', '二', '三', '四', '五', '六', '日'];
const WEEKDAYS_EN = ['Mo', 'Tu', 'We', 'Th', 'Fr', 'Sa', 'Su'];
const PRESET_BTN = 'rounded-md border border-border bg-surface-muted/60 px-2 py-1 text-[11px] font-medium text-ink-secondary transition-colors hover:border-brand-border hover:bg-brand-soft hover:text-brand-ink';

interface BasePickerProps {
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  locale?: string;
  disabled?: boolean;
  hasError?: boolean;
  clearable?: boolean;
  size?: 'sm' | 'md';
  className?: string;
  ariaLabel?: string;
}

export type DatePickerProps = BasePickerProps;
export type DateTimePickerProps = BasePickerProps;

function PickerTrigger({
  displayText, placeholder, clearLabel, disabled, showClear, size, resolvedError, ariaLabel, className, onClear,
}: {
  displayText: string; placeholder: string; clearLabel: string; disabled: boolean; showClear: boolean;
  size: 'sm' | 'md'; resolvedError: boolean; ariaLabel?: string; className?: string; onClear: () => void;
}) {
  const field = useFieldContext();
  return (
    <div className={cn('relative flex w-full items-center', className)}>
      <PopoverPrimitive.Trigger asChild>
        <button
          id={field?.id} type="button" aria-label={ariaLabel ?? placeholder}
          aria-invalid={resolvedError ? true : undefined} aria-describedby={field?.describedBy} disabled={disabled}
          className={cn(
            'flex w-full items-center justify-between gap-2 rounded-lg border border-border-strong bg-surface text-left text-ink shadow-xs transition-colors',
            'focus:border-brand focus:outline-none focus:ring-2 focus:ring-brand/15 disabled:cursor-not-allowed disabled:opacity-55',
            size === 'sm' ? 'h-8 px-2.5 text-xs' : 'h-9 px-3 text-sm',
            showClear && 'pr-8',
            resolvedError && 'border-danger focus:border-danger focus:ring-danger/15',
          )}
        >
          <span className="flex min-w-0 items-center gap-1.5">
            <Calendar className="h-3.5 w-3.5 shrink-0 text-ink-muted" aria-hidden />
            <span className={cn('truncate tnum', !displayText && 'text-ink-placeholder')}>{displayText || placeholder}</span>
          </span>
        </button>
      </PopoverPrimitive.Trigger>
      {showClear && (
        <div className="pointer-events-none absolute right-2 flex items-center">
          <button
            type="button" title={clearLabel} aria-label={clearLabel}
            onClick={e => { e.stopPropagation(); onClear(); }}
            className="hit-target pointer-events-auto rounded p-0.5 text-ink-muted transition-colors hover:bg-surface-hover hover:text-ink focus-visible:outline-2 focus-visible:outline-brand"
          >
            <X className="h-3 w-3" />
          </button>
        </div>
      )}
    </div>
  );
}

function MonthCalendar({
  open, viewYear, viewMonth, isEn, parsed, today, onShiftMonth, onSelectDay, compactHeader = false,
}: {
  open: boolean; viewYear: number; viewMonth: number; isEn: boolean; parsed: ParsedDate | null;
  today: { year: number; month: number; day: number }; onShiftMonth: (delta: number) => void;
  onSelectDay: (cell: CalendarCell) => void; compactHeader?: boolean;
}) {
  const { t } = useT();
  const cells = useMemo(() => (open ? buildMonthGrid(viewYear, viewMonth) : []), [open, viewYear, viewMonth]);
  const monthLabel = isEn
    ? new Date(Date.UTC(viewYear, viewMonth, 1)).toLocaleDateString('en-US', { year: 'numeric', month: 'short', timeZone: 'UTC' })
    : `${viewYear} 年 ${viewMonth + 1} 月`;

  return (
    <>
      <div className={cn('flex items-center justify-between', compactHeader ? 'mb-2' : 'mb-2.5')}>
        <button type="button" onClick={() => onShiftMonth(-1)} title={t('picker.prevMonth')} aria-label={t('picker.prevMonth')} className="flex h-7 w-7 items-center justify-center rounded-md text-ink-secondary transition-colors hover:bg-surface-hover hover:text-ink">
          <ChevronLeft className="h-4 w-4" />
        </button>
        <span className="text-xs font-semibold text-ink tnum">{monthLabel}</span>
        <button type="button" onClick={() => onShiftMonth(1)} title={t('picker.nextMonth')} aria-label={t('picker.nextMonth')} className="flex h-7 w-7 items-center justify-center rounded-md text-ink-secondary transition-colors hover:bg-surface-hover hover:text-ink">
          <ChevronRight className="h-4 w-4" />
        </button>
      </div>
      <div className="mb-1 grid grid-cols-7 gap-0.5 text-center text-[11px] font-medium text-ink-muted">
        {(isEn ? WEEKDAYS_EN : WEEKDAYS_ZH).map(w => <div key={w} className="py-1">{w}</div>)}
      </div>
      <div className="grid grid-cols-7 gap-0.5">
        {cells.map(cell => {
          const isSelected = parsed !== null && parsed.year === cell.year && parsed.month === cell.month && parsed.day === cell.day;
          const isToday = today.year === cell.year && today.month - 1 === cell.month && today.day === cell.day;
          return (
            <button
              key={`${cell.year}-${cell.month}-${cell.day}`} type="button"
              aria-pressed={isSelected} aria-current={isToday ? 'date' : undefined}
              onClick={() => onSelectDay(cell)}
              className={cn(
                'flex h-8 w-8 items-center justify-center rounded-lg text-xs transition-colors tnum',
                isSelected ? 'bg-brand font-semibold text-on-brand shadow-xs' : cell.inCurrentMonth ? 'text-ink hover:bg-surface-hover' : 'text-ink-placeholder hover:bg-surface-hover',
                !isSelected && isToday && 'ring-1 ring-brand/50 font-semibold text-brand-ink',
              )}
            >
              {cell.day}
            </button>
          );
        })}
      </div>
    </>
  );
}

function TimeDigitInput({
  value, max, ariaLabel, onCommit, onEnterDone,
}: { value: number; max: number; ariaLabel: string; onCommit: (next: number) => void; onEnterDone: () => void }) {
  const [draft, setDraft] = useState(() => pad2(value));
  const focusedRef = useRef(false);
  useEffect(() => {
    if (!focusedRef.current) setDraft(pad2(value));
  }, [value]);

  const commitDraft = () => {
    const num = draft === '' ? value : Math.max(0, Math.min(max, Number(draft)));
    setDraft(pad2(num));
    onCommit(num);
  };

  return (
    <input
      type="text" inputMode="numeric" maxLength={2} aria-label={ariaLabel} value={draft}
      onFocus={e => { focusedRef.current = true; e.currentTarget.select(); }}
      onKeyDown={e => {
        if (e.key === 'ArrowUp' || e.key === 'ArrowDown') {
          e.preventDefault();
          const mod = max + 1;
          const next = (value + (e.key === 'ArrowUp' ? 1 : max)) % mod;
          setDraft(pad2(next));
          onCommit(next);
        } else if (e.key === 'Enter') {
          e.preventDefault();
          focusedRef.current = false;
          commitDraft();
          onEnterDone();
        }
      }}
      onChange={e => {
        const digits = e.target.value.replace(/\D/g, '').slice(0, 2);
        setDraft(digits);
        if (digits !== '') {
          const num = Number(digits);
          if (num >= 0 && num <= max) onCommit(num);
        }
      }}
      onBlur={() => { focusedRef.current = false; commitDraft(); }}
      className="h-7 w-12 rounded-md border border-border-strong bg-surface-muted/50 text-center font-mono text-xs text-ink tnum focus:border-brand focus:outline-none"
    />
  );
}

function useCalendarState(value: string) {
  const parsed = useMemo(() => parseValue(value), [value]);
  const today = useMemo(() => getUtc8Parts(new Date()), []);
  const [open, setOpen] = useState(false);
  const [viewYear, setViewYear] = useState(() => parsed?.year ?? today.year);
  const [viewMonth, setViewMonth] = useState(() => parsed?.month ?? today.month - 1);

  const handleOpenChange = (next: boolean) => {
    if (next) {
      const p = parseValue(value), now = getUtc8Parts(new Date());
      setViewYear(p?.year ?? now.year);
      setViewMonth(p?.month ?? now.month - 1);
    }
    setOpen(next);
  };
  const shiftMonth = (delta: number) => {
    const next = new Date(Date.UTC(viewYear, viewMonth + delta, 1));
    setViewYear(next.getUTCFullYear());
    setViewMonth(next.getUTCMonth());
  };
  return { parsed, today, open, setOpen, viewYear, viewMonth, setViewYear, setViewMonth, handleOpenChange, shiftMonth };
}

export function DatePicker({
  value, onChange, placeholder, locale, disabled = false, hasError, clearable = true, size = 'md', className, ariaLabel,
}: DatePickerProps) {
  const { locale: activeLocale, t } = useT();
  const field = useFieldContext();
  const cal = useCalendarState(value);
  const isEn = (locale ?? activeLocale).startsWith('en');
  const displayText = cal.parsed ? formatDateValue(cal.parsed.year, cal.parsed.month, cal.parsed.day) : '';

  return (
    <PopoverPrimitive.Root open={cal.open} onOpenChange={cal.handleOpenChange}>
      <PickerTrigger
        displayText={displayText} placeholder={placeholder || t('picker.selectDate')} clearLabel={t('picker.clearDate')}
        disabled={disabled} showClear={clearable && Boolean(value) && !disabled} size={size}
        resolvedError={hasError ?? field?.hasError ?? false} ariaLabel={ariaLabel} className={className} onClear={() => onChange('')}
      />
      {cal.open && (
        <PopoverPrimitive.Portal>
          <PopoverPrimitive.Content align="start" sideOffset={4} collisionPadding={12} className="animate-pop-in z-[60] w-[268px] max-w-[calc(100vw-1.5rem)] rounded-xl border border-border-strong bg-surface p-3 shadow-popover">
            <MonthCalendar
              open={cal.open} viewYear={cal.viewYear} viewMonth={cal.viewMonth} isEn={isEn}
              parsed={cal.parsed} today={cal.today} onShiftMonth={cal.shiftMonth}
              onSelectDay={cell => { onChange(formatDateValue(cell.year, cell.month, cell.day)); cal.setOpen(false); }}
            />
            <div className="mt-2.5 flex items-center justify-between border-t border-border pt-2">
              <button
                type="button"
                onClick={() => { const now = getUtc8Parts(new Date()); onChange(formatDateValue(now.year, now.month - 1, now.day)); cal.setOpen(false); }}
                className="rounded-md px-2 py-1 text-[11px] font-medium text-brand-ink transition-colors hover:bg-brand-soft"
              >
                {t('picker.today')}
              </button>
              {clearable && value && (
                <button type="button" onClick={() => { onChange(''); cal.setOpen(false); }} className="rounded-md px-2 py-1 text-[11px] font-medium text-ink-muted transition-colors hover:bg-surface-hover hover:text-ink">
                  {t('picker.clear')}
                </button>
              )}
            </div>
          </PopoverPrimitive.Content>
        </PopoverPrimitive.Portal>
      )}
    </PopoverPrimitive.Root>
  );
}

export function DateTimePicker({
  value, onChange, placeholder, locale, disabled = false, hasError, clearable = true, size = 'md', className, ariaLabel,
}: DateTimePickerProps) {
  const { locale: activeLocale, t } = useT();
  const field = useFieldContext();
  const cal = useCalendarState(value);
  const isEn = (locale ?? activeLocale).startsWith('en');
  const currentHours = cal.parsed?.hours ?? 9;
  const currentMinutes = cal.parsed?.minutes ?? 0;

  const commitDate = (d: Date) => {
    const p = getUtc8Parts(d);
    onChange(formatDateTimeValue(p.year, p.month - 1, p.day, p.hours, p.minutes));
    cal.setViewYear(p.year);
    cal.setViewMonth(p.month - 1);
  };
  const updateTime = (hours: number, minutes: number) => {
    const h = Math.max(0, Math.min(23, Number.isNaN(hours) ? 0 : hours));
    const m = Math.max(0, Math.min(59, Number.isNaN(minutes) ? 0 : minutes));
    const base = cal.parsed ?? { year: cal.today.year, month: cal.today.month - 1, day: cal.today.day };
    onChange(formatDateTimeValue(base.year, base.month, base.day, h, m));
  };

  const displayText = cal.parsed
    ? `${formatDateValue(cal.parsed.year, cal.parsed.month, cal.parsed.day)} ${pad2(cal.parsed.hours)}:${pad2(cal.parsed.minutes)}`
    : '';

  return (
    <PopoverPrimitive.Root open={cal.open} onOpenChange={cal.handleOpenChange}>
      <PickerTrigger
        displayText={displayText} placeholder={placeholder || t('picker.selectDateTime')} clearLabel={t('picker.clearDateTime')}
        disabled={disabled} showClear={clearable && Boolean(value) && !disabled} size={size}
        resolvedError={hasError ?? field?.hasError ?? false} ariaLabel={ariaLabel} className={className} onClear={() => onChange('')}
      />
      {cal.open && (
        <PopoverPrimitive.Portal>
          <PopoverPrimitive.Content align="start" sideOffset={4} collisionPadding={12} className="animate-pop-in z-[60] w-[292px] max-w-[calc(100vw-1.5rem)] rounded-xl border border-border-strong bg-surface p-3 shadow-popover">
            <div className="mb-3 flex flex-wrap gap-1.5 border-b border-border pb-2.5">
              <button type="button" onClick={() => commitDate(new Date(Date.now() + 30 * 60_000))} className={PRESET_BTN}>{t('picker.plus30m')}</button>
              <button type="button" onClick={() => commitDate(new Date(Date.now() + 60 * 60_000))} className={PRESET_BTN}>{t('picker.plus1h')}</button>
              <button
                type="button" className={PRESET_BTN}
                onClick={() => {
                  const tm = getUtc8Parts(new Date(Date.now() + 86_400_000));
                  onChange(formatDateTimeValue(tm.year, tm.month - 1, tm.day, 9, 0));
                  cal.setViewYear(tm.year);
                  cal.setViewMonth(tm.month - 1);
                }}
              >
                {t('picker.tomorrow9')}
              </button>
            </div>
            <MonthCalendar
              open={cal.open} viewYear={cal.viewYear} viewMonth={cal.viewMonth} isEn={isEn}
              parsed={cal.parsed} today={cal.today} onShiftMonth={cal.shiftMonth} compactHeader
              onSelectDay={cell => onChange(formatDateTimeValue(cell.year, cell.month, cell.day, currentHours, currentMinutes))}
            />
            <div className="mt-3 flex items-center justify-between gap-2 border-t border-border pt-2.5">
              <div className="flex items-center gap-1.5 text-xs text-ink-secondary">
                <Clock className="h-3.5 w-3.5 text-ink-muted" aria-hidden /><span>{t('picker.time')}</span>
              </div>
              <div className="flex items-center gap-1">
                <TimeDigitInput value={currentHours} max={23} ariaLabel={t('picker.hours')} onCommit={h => updateTime(h, currentMinutes)} onEnterDone={() => cal.setOpen(false)} />
                <span className="font-mono text-xs text-ink-muted">:</span>
                <TimeDigitInput value={currentMinutes} max={59} ariaLabel={t('picker.minutes')} onCommit={m => updateTime(currentHours, m)} onEnterDone={() => cal.setOpen(false)} />
                <button type="button" onClick={() => cal.setOpen(false)} className="ml-1 rounded-md bg-brand px-2.5 py-1 text-[11px] font-medium text-on-brand transition-colors hover:bg-brand-hover">
                  {t('picker.done')}
                </button>
              </div>
            </div>
          </PopoverPrimitive.Content>
        </PopoverPrimitive.Portal>
      )}
    </PopoverPrimitive.Root>
  );
}
