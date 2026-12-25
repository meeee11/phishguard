import { useEffect, useRef, useState } from 'react';
import { Textarea } from '@/design-system';
import { useT } from '@/i18n';
import { prettyJson } from './builderShared';

interface JsonTextareaProps {
  value: unknown;
  onChange: (value: unknown) => void;
  onValidityChange?: (valid: boolean) => void;
  rows?: number;
  className?: string;
  ariaLabel?: string;
}

type JsonKind = 'object' | 'array' | 'any';

function placeholderFor(kind: JsonKind): string {
  if (kind === 'array') return '[]';
  if (kind === 'object') return '{}';
  return 'null';
}

export function JsonTextarea({ value, onChange, onValidityChange, rows = 3, className, ariaLabel }: JsonTextareaProps) {
  const { t } = useT();
  const kind: JsonKind = Array.isArray(value) ? 'array' : value && typeof value === 'object' ? 'object' : 'any';
  const [text, setText] = useState(() => prettyJson(value ?? (kind === 'array' ? [] : {})));
  const [error, setError] = useState('');
  const validCbRef = useRef(onValidityChange);
  useEffect(() => {
    validCbRef.current = onValidityChange;
  }, [onValidityChange]);

  useEffect(() => {
    let parsed: unknown;
    try { parsed = JSON.parse(text); } catch { parsed = undefined; }
    if (String(JSON.stringify(parsed)) !== String(JSON.stringify(value))) {
      setText(prettyJson(value ?? (kind === 'array' ? [] : {})));
      setError('');
      validCbRef.current?.(true);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [value]);

  useEffect(() => () => { validCbRef.current?.(true); }, []);

  return (
    <div className={className}>
      <Textarea
        rows={rows}
        aria-label={ariaLabel}
        hasError={Boolean(error)}
        value={text}
        placeholder={placeholderFor(kind)}
        onChange={e => {
          const next = e.target.value;
          setText(next);
          if (!next.trim()) {
            setError('');
            validCbRef.current?.(true);
            onChange(kind === 'array' ? [] : {});
            return;
          }
          try {
            const parsed = JSON.parse(next) as unknown;
            setError('');
            validCbRef.current?.(true);
            onChange(parsed);
          } catch {
            setError(t('builder.v4.jsonSyntaxError'));
            validCbRef.current?.(false);
          }
        }}
      />
      {error && <span className="mt-1 block text-[11px] text-danger-ink">{error}</span>}
    </div>
  );
}
