import { useEffect, useState } from 'react';
import { Textarea } from '@/design-system';
import { prettyJson } from './builderShared';

interface JsonTextareaProps {
  value: unknown;
  onChange: (value: unknown) => void;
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

export function JsonTextarea({ value, onChange, rows = 3, className, ariaLabel }: JsonTextareaProps) {
  const kind: JsonKind = Array.isArray(value) ? 'array' : value && typeof value === 'object' ? 'object' : 'any';
  const [text, setText] = useState(() => prettyJson(value ?? (kind === 'array' ? [] : {})));
  const [error, setError] = useState('');

  useEffect(() => {
    let parsed: unknown;
    try { parsed = JSON.parse(text); } catch { parsed = undefined; }
    if (String(JSON.stringify(parsed)) !== String(JSON.stringify(value))) {
      setText(prettyJson(value ?? (kind === 'array' ? [] : {})));
      setError('');
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [value]);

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
            onChange(kind === 'array' ? [] : {});
            return;
          }
          try {
            const parsed = JSON.parse(next) as unknown;
            setError('');
            onChange(parsed);
          } catch {
            setError('JSON');
          }
        }}
      />
      {error && <span className="mt-1 block text-[11px] text-danger-ink">{error}</span>}
    </div>
  );
}
