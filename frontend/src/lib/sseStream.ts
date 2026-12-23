import { ApiError, notifyUnauthorized, parseErrorEnvelope, resolveErrorMessage } from '@/api/client';
import { getActiveLocale } from '@/i18n';
import { withAdminApiPath } from '@/lib/adminPath';

interface SseLineResult {
  done?: boolean;
  chunk?: string;
}

function parseAiSseDataLine(rawLine: string): SseLineResult {
  const line = rawLine.trimEnd();
  if (!line.startsWith('data: ')) return {};
  const payload = line.slice(6);
  if (payload === '[DONE]') return { done: true };
  try {
    const parsed = JSON.parse(payload) as { c?: string; error?: string };
    if (parsed.error) throw new Error(parsed.error);
    if (typeof parsed.c === 'string' && parsed.c.length > 0) return { chunk: parsed.c };
    return {};
  } catch (err) {
    if (err instanceof SyntaxError) return {};
    throw err;
  }
}

/**
 * Streams chunked AI text from a JSON-encoded SSE endpoint (`data: {"c":"..."}` / `data: [DONE]`).
 * Handles 401 session expiration, RFC 7807 error envelopes, AbortSignal cancellation,
 * UTF-8 boundary buffering, and guaranteed reader lock release.
 */
export async function* streamAiSseChunks(
  endpointPath: string,
  method: string,
  body: unknown,
  signal?: AbortSignal,
): AsyncGenerator<string> {
  const res = await fetch(withAdminApiPath(endpointPath), {
    method,
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', 'Accept-Language': getActiveLocale() },
    body: JSON.stringify(body),
    signal,
  });
  if (!res.ok) {
    const envelope = await parseErrorEnvelope(res);
    if (res.status === 401) notifyUnauthorized();
    throw new ApiError(res.status, resolveErrorMessage(res.status, envelope), envelope);
  }
  const reader = res.body?.getReader();
  if (!reader) return;
  const onAbort = () => { void reader.cancel().catch(() => {}); };
  signal?.addEventListener('abort', onAbort, { once: true });
  const decoder = new TextDecoder();
  let buffer = '';
  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done || signal?.aborted) break;
      buffer += decoder.decode(value, { stream: true });
      const lines = buffer.split('\n');
      buffer = lines.pop() ?? '';
      for (const rawLine of lines) {
        const resLine = parseAiSseDataLine(rawLine);
        if (resLine.done) return;
        if (resLine.chunk) yield resLine.chunk;
      }
    }
    if (!signal?.aborted) {
      buffer += decoder.decode();
      if (buffer) {
        for (const rawLine of buffer.split('\n')) {
          const resLine = parseAiSseDataLine(rawLine);
          if (resLine.done) return;
          if (resLine.chunk) yield resLine.chunk;
        }
      }
    }
  } finally {
    signal?.removeEventListener('abort', onAbort);
    reader.releaseLock();
  }
}

/**
 * Coalesces high-frequency text stream chunks into fixed-interval batches so editors
 * and React trees do not re-render on every single token.
 */
export async function consumeThrottledStream(
  stream: AsyncIterable<string>,
  opts: { intervalMs?: number; isActive: () => boolean; onFlush: (accumulated: string) => void },
): Promise<string> {
  const intervalMs = opts.intervalMs ?? 80;
  let acc = '';
  let lastFlush = 0;
  let flushTimer: ReturnType<typeof setTimeout> | null = null;
  const flushNow = () => {
    if (flushTimer !== null) { clearTimeout(flushTimer); flushTimer = null; }
    if (!opts.isActive()) return;
    lastFlush = performance.now();
    opts.onFlush(acc);
  };
  try {
    for await (const chunk of stream) {
      if (!opts.isActive()) break;
      acc += chunk;
      const elapsed = performance.now() - lastFlush;
      if (elapsed >= intervalMs) flushNow();
      else if (flushTimer === null) flushTimer = setTimeout(flushNow, intervalMs - elapsed);
    }
  } finally {
    if (flushTimer !== null) { clearTimeout(flushTimer); flushTimer = null; }
  }
  return acc;
}
