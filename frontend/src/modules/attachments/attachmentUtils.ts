import type { Attachment } from '@/api/generated';

export const isPdfAttachment = (a: Attachment): boolean =>
  (a.content_type ?? '').toLowerCase().includes('pdf') || a.name.toLowerCase().endsWith('.pdf');
