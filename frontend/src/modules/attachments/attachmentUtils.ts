import type { Attachment } from '@/api/generated';

const TEXT_PREVIEW_EXT_RE = /\.(txt|json|csv|xml|html?|md|log|ya?ml|ini|conf)$/i;
const TEXT_PREVIEW_MIME_RE = /^(text\/|application\/(json|xml|xhtml\+xml|csv|javascript|x-yaml|yaml))/i;

export const isPdfAttachment = (a: Attachment): boolean =>
  (a.content_type ?? '').toLowerCase().includes('pdf') || a.name.toLowerCase().endsWith('.pdf');

export const isImageAttachment = (a: Attachment): boolean =>
  (a.content_type ?? '').toLowerCase().startsWith('image/');

export const isTextPreviewableAttachment = (a: Attachment): boolean =>
  !isImageAttachment(a) &&
  !isPdfAttachment(a) &&
  (TEXT_PREVIEW_MIME_RE.test(a.content_type ?? '') || TEXT_PREVIEW_EXT_RE.test(a.name));

export const isPreviewableAttachment = (a: Attachment): boolean =>
  isImageAttachment(a) || isPdfAttachment(a) || isTextPreviewableAttachment(a);
