import { useId } from 'react';
import { Plus, Trash2 } from 'lucide-react';
import { Button, Checkbox, Field, Input, Select } from '@/design-system';
import type { ConditionNode } from '@/api/builder';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';

interface ConditionEditorProps {
  value?: ConditionNode;
  onChange: (next: ConditionNode | undefined) => void;
  depth?: number;
  fieldSuggestions?: string[];
}

type RhsKind = 'string' | 'number' | 'boolean' | 'field';

const CONDITION_OPS = ['and', 'or', 'not', 'eq', 'neq', 'contains', 'regex', 'gt', 'gte', 'lt', 'lte', 'exists'] as const;
const LOGIC_OPS = new Set(['and', 'or', 'not']);
const NUMERIC_OPS = new Set(['gt', 'gte', 'lt', 'lte']);
const STRING_OPS = new Set(['contains', 'regex']);
const CASE_INSENSITIVE_OPS = new Set(['eq', 'neq', 'contains']);
const BOOL_FIELDS = new Set(['env.has_desktop', 'env.is_admin']);
const NUMERIC_FIELDS = new Set(['os.major', 'os.minor', 'os.build', 'os.uptime']);

const BUILTIN_FIELD_SUGGESTIONS = [
  'env.has_desktop',
  'env.is_admin',
  'os.major',
  'os.minor',
  'os.build',
  'os.uptime',
];

function defaultNode(): ConditionNode {
  return { op: 'eq', lhs: { field: 'env.has_desktop' }, rhs: true };
}

function isFieldRef(v: unknown): v is { field: string } {
  return Boolean(v && typeof v === 'object' && !Array.isArray(v) && typeof (v as { field?: unknown }).field === 'string');
}

function detectRhsKind(rhs: unknown, op: string): RhsKind {
  if (isFieldRef(rhs)) return 'field';
  if (typeof rhs === 'boolean') return 'boolean';
  if (typeof rhs === 'number') return 'number';
  if (NUMERIC_OPS.has(op)) return 'number';
  return 'string';
}

function allowedRhsKinds(op: string): RhsKind[] {
  if (NUMERIC_OPS.has(op)) return ['number', 'field'];
  if (STRING_OPS.has(op)) return ['string', 'field'];
  return ['string', 'number', 'boolean', 'field'];
}

function coerceRhs(rhs: unknown, target: RhsKind): unknown {
  if (target === 'field') {
    if (isFieldRef(rhs)) return rhs;
    return { field: typeof rhs === 'string' ? rhs : '' };
  }
  if (target === 'boolean') {
    if (typeof rhs === 'boolean') return rhs;
    if (typeof rhs === 'string') return rhs.trim().toLowerCase() !== 'false';
    return Boolean(rhs);
  }
  if (target === 'number') {
    if (typeof rhs === 'number' && Number.isFinite(rhs)) return rhs;
    const n = Number(typeof rhs === 'string' ? rhs.trim() : rhs);
    return Number.isFinite(n) ? n : 0;
  }
  if (typeof rhs === 'string') return rhs;
  if (typeof rhs === 'number' || typeof rhs === 'boolean') return String(rhs);
  if (isFieldRef(rhs)) return rhs.field;
  return '';
}

export function ConditionEditor({ value, onChange, depth = 0, fieldSuggestions }: ConditionEditorProps) {
  const { t } = useT();
  const listId = useId();
  const suggestions = fieldSuggestions && fieldSuggestions.length > 0 ? fieldSuggestions : BUILTIN_FIELD_SUGGESTIONS;

  if (!value) {
    return (
      <Button size="xs" variant="secondary" onClick={() => onChange(defaultNode())}>
        <Plus className="h-3 w-3" />
        {t('builder.v4.addCondition')}
      </Button>
    );
  }
  const update = (patch: Partial<ConditionNode>) => onChange({ ...value, ...patch });
  const isLogic = LOGIC_OPS.has(value.op);
  const nodes = value.nodes ?? [];
  const setNodes = (next: ConditionNode[]) => update({ nodes: next });

  const rhsKind = detectRhsKind(value.rhs, value.op);
  const rhsKinds = allowedRhsKinds(value.op);
  const showCaseInsensitive = CASE_INSENSITIVE_OPS.has(value.op) && (rhsKind === 'string' || rhsKind === 'field');

  return (
    <div className={cn('space-y-2 rounded-xl border border-border bg-surface-muted/25 p-2.5', depth > 0 && 'ml-3')}>
      <datalist id={listId}>
        {suggestions.map(f => <option key={f} value={f} />)}
      </datalist>
      <div className="flex flex-wrap items-end gap-2">
        <Field label={t('builder.v4.operator')} className="w-32">
          <Select
            size="sm"
            ariaLabel={t('builder.v4.operator')}
            value={value.op}
            onValueChange={op => {
              if (LOGIC_OPS.has(op)) {
                update({ op, lhs: undefined, rhs: undefined, case_insensitive: undefined, nodes: value.nodes?.length ? value.nodes : [defaultNode()] });
              } else if (op === 'exists') {
                update({ op, lhs: value.lhs ?? { field: '' }, rhs: undefined, case_insensitive: undefined, nodes: undefined });
              } else {
                const nextKinds = allowedRhsKinds(op);
                const curKind = detectRhsKind(value.rhs, value.op);
                const nextKind = nextKinds.includes(curKind) ? curKind : nextKinds[0]!;
                update({
                  op,
                  nodes: undefined,
                  lhs: value.lhs ?? { field: '' },
                  rhs: coerceRhs(value.rhs, nextKind),
                  case_insensitive: CASE_INSENSITIVE_OPS.has(op) ? value.case_insensitive : undefined,
                });
              }
            }}
            options={CONDITION_OPS.map(op => ({ value: op, label: op }))}
          />
        </Field>
        {!isLogic && (
          <>
            <Field label={t('builder.v4.lhsField')} className="min-w-44 flex-1">
              <Input
                list={listId}
                value={value.lhs?.field ?? ''}
                placeholder="id.hostname / env.has_desktop"
                onChange={e => {
                  const field = e.target.value;
                  const patch: Partial<ConditionNode> = { lhs: { ...(value.lhs ?? {}), field, literal: undefined } };
                  if (value.op === 'eq' || value.op === 'neq') {
                    if (BOOL_FIELDS.has(field) && typeof value.rhs !== 'boolean' && !isFieldRef(value.rhs)) {
                      patch.rhs = coerceRhs(value.rhs === '' ? true : value.rhs, 'boolean');
                      patch.case_insensitive = undefined;
                    } else if (NUMERIC_FIELDS.has(field) && typeof value.rhs !== 'number' && !isFieldRef(value.rhs)) {
                      patch.rhs = coerceRhs(value.rhs, 'number');
                      patch.case_insensitive = undefined;
                    }
                  }
                  update(patch);
                }}
              />
            </Field>
            {value.op !== 'exists' && (
              <>
                <Field label={t('builder.v4.rhsType')} className="w-28">
                  <Select
                    size="sm"
                    ariaLabel={t('builder.v4.rhsType')}
                    value={rhsKind}
                    onValueChange={nextKind => {
                      const k = nextKind as RhsKind;
                      update({
                        rhs: coerceRhs(value.rhs, k),
                        case_insensitive: (k === 'string' || k === 'field') && CASE_INSENSITIVE_OPS.has(value.op) ? value.case_insensitive : undefined,
                      });
                    }}
                    options={rhsKinds.map(k => ({ value: k, label: t(`builder.v4.rhsType.${k}`) }))}
                  />
                </Field>
                <Field label={t('builder.v4.rhsValue')} className="min-w-36 flex-1">
                  {rhsKind === 'boolean' ? (
                    <Select
                      size="sm"
                      ariaLabel={t('builder.v4.rhsValue')}
                      value={value.rhs ? 'true' : 'false'}
                      onValueChange={v => update({ rhs: v === 'true' })}
                      options={[
                        { value: 'true', label: t('builder.v4.boolTrue') },
                        { value: 'false', label: t('builder.v4.boolFalse') },
                      ]}
                    />
                  ) : rhsKind === 'number' ? (
                    <Input
                      type="number"
                      aria-label={t('builder.v4.rhsValue')}
                      value={typeof value.rhs === 'number' && Number.isFinite(value.rhs) ? String(value.rhs) : '0'}
                      onChange={e => {
                        const raw = e.target.value;
                        const n = Number(raw);
                        update({ rhs: raw === '' || !Number.isFinite(n) ? 0 : n });
                      }}
                    />
                  ) : rhsKind === 'field' ? (
                    <Input
                      list={listId}
                      aria-label={t('builder.v4.rhsValue')}
                      placeholder="id.domain"
                      value={isFieldRef(value.rhs) ? value.rhs.field : ''}
                      onChange={e => update({ rhs: { field: e.target.value } })}
                    />
                  ) : (
                    <Input
                      aria-label={t('builder.v4.rhsValue')}
                      value={typeof value.rhs === 'string' ? value.rhs : ''}
                      onChange={e => update({ rhs: e.target.value })}
                    />
                  )}
                </Field>
              </>
            )}
          </>
        )}
        <Button
          size="iconSm"
          variant="ghost"
          title={t('common.delete')}
          aria-label={t('common.delete')}
          onClick={() => onChange(undefined)}
        >
          <Trash2 className="h-3.5 w-3.5" />
        </Button>
      </div>
      {showCaseInsensitive && (
        <label className="inline-flex items-center gap-2 text-xs text-ink-secondary">
          <Checkbox
            checked={Boolean(value.case_insensitive)}
            onCheckedChange={checked => update({ case_insensitive: checked ? true : undefined })}
          />
          {t('builder.v4.caseInsensitive')}
        </label>
      )}
      {isLogic && (
        <div className="space-y-2">
          {value.op === 'not' && nodes.length > 1 && (
            <Button size="xs" variant="secondary" onClick={() => setNodes(nodes.slice(0, 1))}>
              {t('builder.v4.keepFirstChild')}
            </Button>
          )}
          {nodes.map((child, idx) => (
            <ConditionEditor
              key={idx}
              depth={depth + 1}
              value={child}
              fieldSuggestions={suggestions}
              onChange={next => {
                const copy = [...nodes];
                if (next) copy[idx] = next;
                else copy.splice(idx, 1);
                setNodes(copy);
              }}
            />
          ))}
          {value.op !== 'not' && (
            <Button size="xs" variant="secondary" onClick={() => setNodes([...nodes, defaultNode()])}>
              <Plus className="h-3 w-3" />
              {t('builder.v4.addCondition')}
            </Button>
          )}
        </div>
      )}
    </div>
  );
}
