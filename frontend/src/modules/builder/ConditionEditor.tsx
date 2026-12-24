import { Plus, Trash2 } from 'lucide-react';
import { Button, Field, Input, Select } from '@/design-system';
import type { ConditionNode } from '@/api/builder';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';

interface ConditionEditorProps {
  value?: ConditionNode;
  onChange: (next: ConditionNode | undefined) => void;
  depth?: number;
}

const CONDITION_OPS = ['and', 'or', 'not', 'eq', 'neq', 'contains', 'regex', 'gt', 'gte', 'lt', 'lte', 'exists'] as const;
const LOGIC_OPS = new Set(['and', 'or', 'not']);

function defaultNode(): ConditionNode {
  return { op: 'eq', lhs: { field: 'env.has_desktop' }, rhs: 'true' };
}

function rhsText(v: unknown): string {
  if (v === undefined || v === null) return '';
  if (typeof v === 'string') return v;
  if (typeof v === 'number' || typeof v === 'boolean') return String(v);
  try { return JSON.stringify(v); } catch { return ''; }
}

export function ConditionEditor({ value, onChange, depth = 0 }: ConditionEditorProps) {
  const { t } = useT();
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

  return (
    <div className={cn('space-y-2 rounded-xl border border-border bg-surface-muted/25 p-2.5', depth > 0 && 'ml-3')}>
      <div className="flex flex-wrap items-end gap-2">
        <Field label={t('builder.v4.operator')} className="w-36">
          <Select
            size="sm"
            ariaLabel={t('builder.v4.operator')}
            value={value.op}
            onValueChange={op => {
              if (LOGIC_OPS.has(op)) {
                update({ op, lhs: undefined, rhs: undefined, nodes: value.nodes?.length ? value.nodes : [defaultNode()] });
              } else if (op === 'exists') {
                update({ op, rhs: undefined, nodes: undefined });
              } else {
                update({ op, nodes: undefined, lhs: value.lhs ?? { field: '' }, rhs: value.rhs ?? '' });
              }
            }}
            options={CONDITION_OPS.map(op => ({ value: op, label: op }))}
          />
        </Field>
        {!isLogic && (
          <>
            <Field label={t('builder.v4.lhsField')} className="min-w-44 flex-1">
              <Input
                value={value.lhs?.field ?? ''}
                placeholder="id.hostname / env.has_desktop"
                onChange={e => update({ lhs: { ...(value.lhs ?? {}), field: e.target.value, literal: undefined } })}
              />
            </Field>
            {value.op !== 'exists' && (
              <Field label={t('builder.v4.rhsValue')} className="min-w-36 flex-1">
                <Input
                  value={rhsText(value.rhs)}
                  onChange={e => update({ rhs: e.target.value })}
                />
              </Field>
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
