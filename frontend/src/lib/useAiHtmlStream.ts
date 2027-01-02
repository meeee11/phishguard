import { useEffect, useRef, useState } from 'react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { stripHtmlCodeFence } from './htmlUtils';
import { consumeThrottledStream } from './sseStream';

export interface StagedHtmlCandidate {
  html: string;
  stopped: boolean;
}

export interface UseAiHtmlStreamOptions {
  currentHtml: string;
  onApplyHtml: (nextHtml: string) => void;
  onCandidateChange?: (candidateHtml: string | null) => void;
  successToast: string;
  stoppedToast: string;
}

export function useAiHtmlStream({
  currentHtml,
  onApplyHtml,
  onCandidateChange,
  successToast,
  stoppedToast,
}: UseAiHtmlStreamOptions) {
  const [streaming, setStreaming] = useState(false);
  const [staged, setStaged] = useState<StagedHtmlCandidate | null>(null);
  const [prevHtml, setPrevHtml] = useState<string | null>(null);

  const abortRef = useRef<AbortController | null>(null);
  const accRef = useRef('');
  const onCandidateChangeRef = useRef(onCandidateChange);
  useEffect(() => { onCandidateChangeRef.current = onCandidateChange; }, [onCandidateChange]);

  useEffect(() => () => {
    abortRef.current?.abort();
    onCandidateChangeRef.current?.(null);
  }, []);

  const commitPartial = () => {
    const partial = stripHtmlCodeFence(accRef.current);
    if (partial.trim()) {
      setStaged({ html: partial, stopped: true });
      onCandidateChangeRef.current?.(partial);
    } else {
      setStaged(null);
      onCandidateChangeRef.current?.(null);
    }
  };

  const start = async (openStream: (signal: AbortSignal) => AsyncIterable<string>) => {
    if (streaming) return;
    abortRef.current?.abort();
    const ctrl = new AbortController();
    abortRef.current = ctrl;
    accRef.current = '';
    setStaged({ html: '', stopped: false });
    onCandidateChangeRef.current?.('');
    setStreaming(true);

    try {
      const acc = await consumeThrottledStream(openStream(ctrl.signal), {
        isActive: () => abortRef.current === ctrl && !ctrl.signal.aborted,
        onFlush: raw => {
          accRef.current = raw;
          const cleaned = stripHtmlCodeFence(raw);
          setStaged({ html: cleaned, stopped: false });
          onCandidateChangeRef.current?.(cleaned);
        },
      });
      if (abortRef.current === ctrl && !ctrl.signal.aborted) {
        const cleaned = stripHtmlCodeFence(acc);
        if (cleaned.trim()) {
          accRef.current = cleaned;
          setStaged({ html: cleaned, stopped: false });
          onCandidateChangeRef.current?.(cleaned);
          toast.success(successToast);
        } else {
          setStaged(null);
          onCandidateChangeRef.current?.(null);
        }
      }
    } catch (err) {
      if ((err as { name?: string })?.name !== 'AbortError' && abortRef.current === ctrl) {
        toast.error(getErrorMessage(err));
        commitPartial();
      }
    } finally {
      if (abortRef.current === ctrl) {
        abortRef.current = null;
        setStreaming(false);
      }
    }
  };

  const stop = () => {
    abortRef.current?.abort();
    abortRef.current = null;
    setStreaming(false);
    commitPartial();
    toast.info(stoppedToast);
  };

  const accept = () => {
    if (!staged) return;
    setPrevHtml(currentHtml);
    onApplyHtml(staged.html);
    accRef.current = '';
    setStaged(null);
    onCandidateChangeRef.current?.(null);
  };

  const discard = () => {
    accRef.current = '';
    setStaged(null);
    onCandidateChangeRef.current?.(null);
  };

  const undo = () => {
    if (prevHtml === null) return;
    onApplyHtml(prevHtml);
    setPrevHtml(null);
  };

  return { streaming, staged, prevHtml, start, stop, accept, discard, undo };
}
