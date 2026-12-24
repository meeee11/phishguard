import { useState, type JSX } from 'react';
import { Plus, Trash2 } from 'lucide-react';
import { Button, Select } from '@/design-system';
import { useT } from '@/i18n';
import { splitTokenList } from '@/lib/format';

interface ExprRule {
  field?: string; op?: string; value?: string | number | string[]; field_b?: string;
  min?: string | number; max?: string | number; start?: string; end?: string; logic?: string; rules?: ExprRule[];
}

const VARS = [
  '$input.email', '$input.username', '$input.confirm_code',
  '$flow.page_submit_count', '$flow.total_submit_count', '$flow.visited_count', '$flow.elapsed_seconds',
  '$flow.current_page', '$flow.current_path', '$flow.last_trigger', '$flow.form_id', '$flow.button_action',
  '$target.email', '$target.display_name', '$target.org_path', '$target.tags', '$target.status',
  '$campaign.org_name', '$campaign.name', '$campaign.status',
  '$env.device_type', '$env.os', '$env.browser', '$env.lang', '$env.hour', '$env.ip', '$env.user_agent', '$env.referer',
  '$var.stage',
  '$check.ok', '$check.status', '$check.error', '$check.route',
] as const;

const OPERATORS: ReadonlyArray<readonly [string, string, string]> = [
  ['eq', '等于', 'equals'], ['neq', '不等于', 'not equals'], ['contains', '包含', 'contains'],
  ['not_contains', '不包含', 'not contains'], ['starts_with', '开头是', 'starts with'],
  ['ends_with', '结尾是', 'ends with'], ['is_empty', '为空', 'is empty'], ['is_not_empty', '非空', 'is not empty'],
  ['length_eq', '长度 =', 'length ='], ['length_gt', '长度 >', 'length >'], ['length_lt', '长度 <', 'length <'],
  ['length_gte', '长度 >=', 'length >='], ['length_lte', '长度 <=', 'length <='],
  ['gt', '大于', '>'], ['lt', '小于', '<'], ['gte', '大于等于', '>='], ['lte', '小于等于', '<='],
  ['between', '介于', 'between'], ['in', '属于列表', 'in list'], ['not_in', '不属于列表', 'not in list'],
  ['regex', '正则匹配', 'matches regex'], ['cross_eq', '等于字段', 'equals field'],
  ['cross_neq', '不等于字段', 'not equals field'], ['date_before', '早于日期', 'before date'],
  ['date_after', '晚于日期', 'after date'], ['date_between', '日期区间', 'between dates'],
];

const NO_VAL = new Set(['is_empty', 'is_not_empty']);
const CROSS = new Set(['cross_eq', 'cross_neq']);
const LIST = new Set(['in', 'not_in']);
const INP = 'h-8 min-w-0 flex-1 rounded-lg border border-border bg-surface px-2 font-mono text-xs text-ink outline-none placeholder:text-ink-placeholder focus:border-brand';

const parseNum = (raw: string): number | string => { const s = raw.trim(); if (!s) return ''; const n = Number(s); return Number.isFinite(n) ? n : s; };
const listStr = (v: ExprRule['value']) => (Array.isArray(v) ? v.join(', ') : typeof v === 'string' ? v : typeof v === 'number' ? String(v) : '');

function CsvListInput({ value, onCommit, placeholder, className }: {
  value: ExprRule['value']; onCommit: (items: string[]) => void; placeholder: string; className: string;
}) {
  const canonical = listStr(value);
  const [draft, setDraft] = useState<string | null>(null);
  return (
    <input
      value={draft ?? canonical}
      onFocus={() => setDraft(canonical)}
      onChange={e => {
        const next = e.target.value;
        setDraft(next);
        onCommit(splitTokenList(next, /[,，]/));
      }}
      onBlur={() => setDraft(null)}
      placeholder={placeholder}
      className={className}
    />
  );
}

function NumericDraftInput({ value, onCommit, placeholder, className }: {
  value: string | number | undefined; onCommit: (val: number | string) => void; placeholder: string; className: string;
}) {
  const canonical = value !== undefined ? String(value) : '';
  const [draft, setDraft] = useState<string | null>(null);
  return (
    <input
      type="text"
      inputMode="decimal"
      value={draft ?? canonical}
      onFocus={() => setDraft(canonical)}
      onChange={e => {
        const next = e.target.value;
        setDraft(next);
        const trimmed = next.trim();
        if (trimmed === '' || (!/[.,]$/.test(trimmed) && trimmed !== '-' && trimmed !== '+')) {
          onCommit(parseNum(next));
        }
      }}
      onBlur={() => {
        if (draft !== null) onCommit(parseNum(draft));
        setDraft(null);
      }}
      placeholder={placeholder}
      className={className}
    />
  );
}

function normalizeTree(rawJson: string): ExprRule {
  try {
    const p: unknown = JSON.parse(rawJson || '{}');
    if (!p || typeof p !== 'object' || Array.isArray(p)) return {};
    const o = p as ExprRule;
    return !o.logic && !Array.isArray(o.rules) && (o.field || o.op) ? { logic: 'and', rules: [o] } : o;
  } catch { return {}; }
}

function resetOperands(item: ExprRule, op: string) {
  delete item.value; delete item.field_b; delete item.min; delete item.max; delete item.start; delete item.end;
  if (CROSS.has(op)) item.field_b = '';
  else if (op === 'between') { item.min = ''; item.max = ''; }
  else if (op === 'date_between') { item.start = ''; item.end = ''; }
  else if (LIST.has(op)) item.value = [];
  else if (!NO_VAL.has(op)) item.value = '';
}

export function ConditionBuilder({ json, onChange, detectedFields }: { json: string; onChange: (nextJson: string) => void; detectedFields?: string[] }) {
  const { t, locale } = useT();
  const tree = normalizeTree(json);
  const allVars = Array.from(new Set([...(detectedFields ?? []).map(f => `$input.${f}`), ...VARS]));
  const opOptions = OPERATORS.map(([value, zh, en]) => ({ value, label: locale === 'en-US' ? en : zh }));

  const mutateAt = (indices: number[], fn: (target: ExprRule) => void) => {
    const next = normalizeTree(json);
    let cur: ExprRule | undefined = next;
    for (const i of indices) cur = cur?.rules?.[i];
    if (!cur) return;
    fn(cur);
    onChange(next.logic && Array.isArray(next.rules) && next.rules.length === 0 ? '{}' : JSON.stringify(next));
  };

  const renderOperand = (item: ExprRule, op: string, indices: number[], crossId: string) => {
    if (NO_VAL.has(op)) return null;
    if (op === 'between' || op === 'date_between') {
      const isDate = op === 'date_between';
      if (isDate) {
        return (
          <div className="flex min-w-0 flex-1 items-center gap-1">
            <input type="text" value={item.start ?? ''} onChange={e => mutateAt(indices, r => { r.start = e.target.value; })} placeholder={t('scenarios.condition.startDatePlaceholder')} className={INP} />
            <span className="text-xs text-ink-muted">~</span>
            <input type="text" value={item.end ?? ''} onChange={e => mutateAt(indices, r => { r.end = e.target.value; })} placeholder={t('scenarios.condition.endDatePlaceholder')} className={INP} />
          </div>
        );
      }
      return (
        <div className="flex min-w-0 flex-1 items-center gap-1">
          <NumericDraftInput value={item.min} onCommit={val => mutateAt(indices, r => { r.min = val; })} placeholder={t('scenarios.condition.minPlaceholder')} className={INP} />
          <span className="text-xs text-ink-muted">~</span>
          <NumericDraftInput value={item.max} onCommit={val => mutateAt(indices, r => { r.max = val; })} placeholder={t('scenarios.condition.maxPlaceholder')} className={INP} />
        </div>
      );
    }
    if (CROSS.has(op)) {
      return (
        <>
          <input value={item.field_b ?? ''} onChange={e => mutateAt(indices, r => { r.field_b = e.target.value; })} placeholder={t('scenarios.condition.compareFieldPlaceholder')} list={crossId} className={INP} />
          <datalist id={crossId}>{allVars.map(v => <option key={v} value={v} />)}</datalist>
        </>
      );
    }
    if (LIST.has(op)) {
      return <CsvListInput value={item.value} onCommit={items => mutateAt(indices, r => { r.value = items; })} placeholder={t('scenarios.condition.listPlaceholder')} className={INP} />;
    }
    return <input value={typeof item.value === 'string' || typeof item.value === 'number' ? String(item.value) : ''} onChange={e => mutateAt(indices, r => { r.value = e.target.value; })} placeholder={t('scenarios.condition.valuePlaceholder')} className={INP} />;
  };

  const renderGroup = (rule: ExprRule, depth: number, indices: number[]): JSX.Element => {
    if (!rule.logic || !Array.isArray(rule.rules)) return <></>;
    return (
      <div className="space-y-2 rounded-lg border border-border bg-surface-muted/35 p-2.5" style={{ marginLeft: depth > 0 ? Math.min(depth * 12, 36) : 0 }}>
        <div className="flex items-center justify-between gap-2">
          <Select size="sm" className="w-40" value={rule.logic} onValueChange={v => mutateAt(indices, g => { g.logic = v; })} options={[{ value: 'and', label: t('scenarios.condition.and') }, { value: 'or', label: t('scenarios.condition.or') }, { value: 'not', label: t('scenarios.condition.not') }]} />
          {depth === 0 && <Button type="button" size="xs" variant="ghost" className="text-ink-muted hover:text-danger-ink" onClick={() => onChange('{}')}>{t('scenarios.condition.clear')}</Button>}
        </div>
        <div className="space-y-1.5">
          {rule.rules.map((item, idx) => {
            const child = [...indices, idx];
            const slug = `root-${child.join('-')}`;
            if (item.logic && Array.isArray(item.rules)) {
              return (
                <div key={slug} className="space-y-1">
                  {renderGroup(item, depth + 1, child)}
                  <div className="flex justify-end">
                    <Button type="button" size="xs" variant="ghost" className="text-danger-ink" onClick={() => mutateAt(indices, g => { g.rules?.splice(idx, 1); })}><Trash2 className="h-3 w-3" />{t('scenarios.condition.removeGroup')}</Button>
                  </div>
                </div>
              );
            }
            const op = item.op ?? 'eq';
            return (
              <div key={slug} className="flex flex-wrap items-center gap-1.5 sm:flex-nowrap">
                <input value={item.field ?? ''} onChange={e => mutateAt(child, r => { r.field = e.target.value; })} placeholder={t('scenarios.condition.fieldPlaceholder')} list={`cond-fields-${slug}`} className="h-8 w-full rounded-lg border border-border bg-surface px-2 font-mono text-xs text-ink outline-none placeholder:text-ink-placeholder focus:border-brand sm:w-40 sm:shrink-0" />
                <datalist id={`cond-fields-${slug}`}>{allVars.map(v => <option key={v} value={v} />)}</datalist>
                <Select size="sm" className="w-32 shrink-0" value={op} onValueChange={v => mutateAt(child, r => { if ((r.op ?? 'eq') !== v) resetOperands(r, v); r.op = v; })} options={opOptions} />
                {renderOperand(item, op, child, `cond-cross-${slug}`)}
                <Button type="button" size="iconSm" variant="ghost" title={t('common.delete')} aria-label={t('common.delete')} onClick={() => mutateAt(indices, g => { g.rules?.splice(idx, 1); })}><Trash2 className="h-3.5 w-3.5 text-danger" /></Button>
              </div>
            );
          })}
        </div>
        <div className="flex flex-wrap gap-1.5 pt-0.5">
          <Button type="button" size="xs" variant="secondary" onClick={() => mutateAt(indices, g => { g.rules?.push({ field: '', op: 'eq', value: '' }); })}><Plus className="h-3 w-3" />{t('scenarios.condition.addRule')}</Button>
          {depth < 2 && <Button type="button" size="xs" variant="ghost" onClick={() => mutateAt(indices, g => { g.rules?.push({ logic: 'and', rules: [{ field: '', op: 'eq', value: '' }] }); })}><Plus className="h-3 w-3" />{t('scenarios.condition.addGroup')}</Button>}
        </div>
      </div>
    );
  };

  if (!tree.logic || !Array.isArray(tree.rules) || tree.rules.length === 0) {
    return (
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-dashed border-border bg-surface-muted/25 px-3 py-2.5 text-xs text-ink-muted">
        <span>{t('scenarios.condition.emptyHint')}</span>
        <Button type="button" size="xs" variant="secondary" onClick={() => onChange(JSON.stringify({ logic: 'and', rules: [{ field: '$input.email', op: 'is_not_empty' }] }))}><Plus className="h-3 w-3" />{t('scenarios.condition.addRule')}</Button>
      </div>
    );
  }
  return <div>{renderGroup(tree, 0, [])}</div>;
}
