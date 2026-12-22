import type { SiteEntryLinkConfig } from '@/api/generated';

export type EntryLinkSessionMode = 'url' | 'cookie';

export interface EntryLinkFormatRow {
  _key: number;
  name: string;
  template: string;
}

export interface EntryLinkDraft {
  enabled: boolean;
  session_mode: EntryLinkSessionMode;
  url_param: string;
  formats: EntryLinkFormatRow[];
}

export interface EntryLinkValidation {
  duplicateFormat: string;
  incompleteFormat: boolean;
}

let entryLinkSeq = 1;
const nextEntryLinkKey = () => (entryLinkSeq += 1);

export function extractEntryLinkDraft(cfg?: SiteEntryLinkConfig): EntryLinkDraft {
  return {
    enabled: Boolean(cfg?.enabled),
    session_mode: cfg?.session_mode === 'cookie' ? 'cookie' : 'url',
    url_param: cfg?.url_param || 't',
    formats: Object.entries(cfg?.formats ?? {}).map(([name, template]) => ({
      _key: nextEntryLinkKey(),
      name,
      template,
    })),
  };
}

export function buildEntryLinkPatch(draft: EntryLinkDraft): SiteEntryLinkConfig | undefined {
  if (!draft.enabled) return undefined;
  const formats: Record<string, string> = {};
  for (const row of draft.formats) {
    const name = row.name.trim();
    const template = row.template.trim();
    if (name && template) formats[name] = template;
  }
  return {
    enabled: true,
    session_mode: draft.session_mode,
    ...(draft.session_mode === 'url' ? { url_param: draft.url_param.trim() || 't' } : {}),
    formats,
  };
}

export function validateEntryLinkDraft(draft: EntryLinkDraft): EntryLinkValidation {
  if (!draft.enabled) return { duplicateFormat: '', incompleteFormat: false };
  const seen = new Set<string>();
  let duplicateFormat = '';
  let incompleteFormat = false;
  for (const row of draft.formats) {
    const name = row.name.trim();
    const template = row.template.trim();
    if ((name && !template) || (!name && template)) incompleteFormat = true;
    if (name) {
      if (seen.has(name) && !duplicateFormat) duplicateFormat = name;
      seen.add(name);
    }
  }
  return { duplicateFormat, incompleteFormat };
}

export function upsertEntryLinkFormat(
  draft: EntryLinkDraft,
  name = '',
  template = '',
): EntryLinkDraft {
  const trimmed = name.trim();
  if (trimmed) {
    const idx = draft.formats.findIndex(f => f.name.trim() === trimmed);
    if (idx >= 0) {
      return {
        ...draft,
        formats: draft.formats.map((f, i) => (i === idx ? { ...f, name: trimmed, template } : f)),
      };
    }
  }
  return {
    ...draft,
    formats: [...draft.formats, { _key: nextEntryLinkKey(), name, template }],
  };
}
