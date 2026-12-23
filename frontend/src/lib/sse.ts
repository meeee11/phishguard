import { useCallback, useEffect, useEffectEvent, useRef, useState } from 'react';
import { notifyUnauthorized } from '@/api/client';
import { ENDPOINTS } from '@/api/endpoints';
import type { SSEEventType, SSETopic } from '@/api/generated';
import { withAdminApiPath } from './adminPath';

export type SSETopicParam = SSETopic | `campaign:${string}` | `site:${string}`;
export const campaignTopic = (id: string): `campaign:${string}` => `campaign:${id}`;
export const siteTopic = (id: string): `site:${string}` => `site:${id}`;

export interface StreamEvent {
  topic: SSETopicParam; type: SSEEventType; campaign_id?: string; site_id?: string; at?: string; seq?: number;
}

const MAX_TOPICS = 10;
const COALESCE_MS = 25;

interface Subscriber {
  topics: Set<SSETopicParam>;
  onEvent: (event: StreamEvent) => void;
  onReconnect: () => void;
  onStatus: (connected: boolean) => void;
}

class SSEHub {
  private subscribers = new Set<Subscriber>();
  private source: EventSource | null = null;
  private activeTopicsKey = '';
  private connected = false;
  private hadDisconnect = false;
  private retryDelay = 1000;
  private retryTimer = 0;
  private syncTimer = 0;
  private consecutiveClosedErrors = 0;
  private authCheckInFlight = false;
  private authCheckAbort: AbortController | null = null;

  subscribe(sub: Subscriber): () => void {
    this.subscribers.add(sub);
    sub.onStatus(this.connected);
    this.scheduleSync();
    return () => {
      this.subscribers.delete(sub);
      if (this.subscribers.size === 0) this.teardown();
      else this.scheduleSync();
    };
  }

  private desiredTopicsKey(): string {
    const union = new Set<SSETopicParam>();
    for (const sub of this.subscribers) {
      for (const topic of sub.topics) {
        union.add(topic);
        if (union.size >= MAX_TOPICS) return [...union].sort().join(',');
      }
    }
    return [...union].sort().join(',');
  }

  private scheduleSync(): void {
    if (this.syncTimer) return;
    this.syncTimer = window.setTimeout(() => { this.syncTimer = 0; this.syncConnection(); }, COALESCE_MS);
  }

  private setConnected(next: boolean): void {
    if (this.connected === next) return;
    this.connected = next;
    for (const sub of this.subscribers) sub.onStatus(next);
  }

  private closeSource(): void {
    window.clearTimeout(this.retryTimer);
    this.retryTimer = 0;
    if (!this.source) return;
    this.source.onopen = this.source.onmessage = this.source.onerror = null;
    this.source.close();
    this.source = null;
  }

  private teardown(): void {
    window.clearTimeout(this.syncTimer);
    this.syncTimer = 0;
    this.authCheckAbort?.abort();
    this.authCheckAbort = null;
    this.authCheckInFlight = false;
    this.closeSource();
    this.activeTopicsKey = '';
    this.hadDisconnect = false;
    this.consecutiveClosedErrors = 0;
    this.retryDelay = 1000;
    this.setConnected(false);
  }

  private syncConnection(): void {
    if (typeof EventSource === 'undefined') return;
    const desired = this.desiredTopicsKey();
    if (!desired) { this.teardown(); return; }
    if (desired === this.activeTopicsKey && (this.source || this.retryTimer || this.authCheckInFlight)) return;
    this.activeTopicsKey = desired;
    this.closeSource();
    this.setConnected(false);
    this.retryDelay = 1000;
    this.consecutiveClosedErrors = 0;
    this.openSource(desired);
  }

  private probeAuthAndScheduleRetry(topicsKey: string, delay: number): void {
    if (this.consecutiveClosedErrors >= 2 && !this.authCheckInFlight && typeof fetch === 'function') {
      this.authCheckInFlight = true;
      const ctrl = typeof AbortController !== 'undefined' ? new AbortController() : null;
      this.authCheckAbort = ctrl;
      void fetch(withAdminApiPath(ENDPOINTS.authMe.path), { credentials: 'same-origin', signal: ctrl?.signal })
        .then(res => {
          if (this.authCheckAbort !== ctrl || this.subscribers.size === 0) return;
          this.authCheckAbort = null;
          this.authCheckInFlight = false;
          if (res.status === 401) {
            this.teardown();
            notifyUnauthorized();
            return;
          }
          if (this.activeTopicsKey === topicsKey && this.subscribers.size > 0 && !this.source && !this.retryTimer) {
            this.retryTimer = window.setTimeout(() => {
              this.retryTimer = 0;
              if (this.activeTopicsKey === topicsKey && this.subscribers.size > 0) this.openSource(topicsKey);
            }, delay);
          }
        })
        .catch(() => {
          if (this.authCheckAbort !== ctrl) return;
          this.authCheckAbort = null;
          this.authCheckInFlight = false;
          if (this.activeTopicsKey === topicsKey && this.subscribers.size > 0 && !this.source && !this.retryTimer) {
            this.retryTimer = window.setTimeout(() => {
              this.retryTimer = 0;
              if (this.activeTopicsKey === topicsKey && this.subscribers.size > 0) this.openSource(topicsKey);
            }, delay);
          }
        });
      return;
    }
    this.retryTimer = window.setTimeout(() => {
      this.retryTimer = 0;
      if (this.activeTopicsKey === topicsKey && this.subscribers.size > 0) this.openSource(topicsKey);
    }, delay);
  }

  private openSource(topicsKey: string): void {
    if (!topicsKey || this.subscribers.size === 0) return;
    const current = new EventSource(`${withAdminApiPath(ENDPOINTS.eventsStream.path)}?topics=${encodeURIComponent(topicsKey)}`);
    this.source = current;

    current.onopen = () => {
      if (this.source !== current) return;
      const recovering = this.hadDisconnect;
      this.hadDisconnect = false;
      this.consecutiveClosedErrors = 0;
      this.retryDelay = 1000;
      this.setConnected(true);
      if (recovering) for (const sub of this.subscribers) sub.onReconnect();
    };

    current.onmessage = (message: MessageEvent<string>) => {
      if (this.source !== current) return;
      try {
        const parsed = JSON.parse(message.data) as StreamEvent;
        for (const sub of this.subscribers) if (sub.topics.has(parsed.topic)) sub.onEvent(parsed);
      } catch { /* malformed frame */ }
    };

    current.onerror = () => {
      if (this.source !== current) return;
      this.hadDisconnect = true;
      this.setConnected(false);
      if (current.readyState !== EventSource.CLOSED) return;
      current.onopen = current.onmessage = current.onerror = null;
      current.close();
      this.source = null;
      this.consecutiveClosedErrors += 1;
      const delay = this.retryDelay;
      this.retryDelay = Math.min(this.retryDelay * 2, 30_000);
      this.probeAuthAndScheduleRetry(topicsKey, delay);
    };
  }
}

const sseHub = new SSEHub();

function useEventStream({ topics, enabled = true, onReconnect, onEvent }: {
  topics: readonly SSETopicParam[]; enabled?: boolean; onReconnect?: () => void; onEvent: (event: StreamEvent) => void;
}): boolean {
  const [connected, setConnected] = useState(false);
  const topicsKey = [...new Set(topics)].sort().join(',');
  const onEventStable = useEffectEvent(onEvent);
  const onReconnectStable = useEffectEvent(() => onReconnect?.());

  useEffect(() => {
    if (!enabled || !topicsKey) { setConnected(false); return; }
    return sseHub.subscribe({
      topics: new Set(topicsKey.split(',') as SSETopicParam[]),
      onEvent: ev => onEventStable(ev),
      onReconnect: () => onReconnectStable(),
      onStatus: setConnected,
    });
  }, [enabled, topicsKey]);

  return connected;
}

interface LiveInvalidationOptions {
  topics: readonly SSETopicParam[];
  refresh: (events?: readonly StreamEvent[]) => void;
  enabled?: boolean;
  debounceMs?: number;
  pollIntervalMs?: number;
  pollEnabled?: boolean;
}

const MAX_BUFFERED_SSE_EVENTS = 128;

export function useLiveInvalidation({
  topics, refresh, enabled = true, debounceMs = 900, pollIntervalMs, pollEnabled = true,
}: LiveInvalidationOptions): boolean {
  const timerRef = useRef(0);
  const pendingEventsRef = useRef<StreamEvent[]>([]);
  const pendingHiddenRef = useRef(false);
  const refreshRef = useRef(refresh);
  useEffect(() => { refreshRef.current = refresh; }, [refresh]);

  const flushPending = useCallback(() => {
    window.clearTimeout(timerRef.current);
    timerRef.current = 0;
    pendingHiddenRef.current = false;
    const batch = pendingEventsRef.current;
    pendingEventsRef.current = [];
    refreshRef.current(batch.length > 0 ? batch : undefined);
  }, []);

  const scheduleRefresh = useCallback((event: StreamEvent) => {
    if (pendingEventsRef.current.length < MAX_BUFFERED_SSE_EVENTS) {
      pendingEventsRef.current.push(event);
    }
    // Defer invalidation bursts while tab is hidden; flush once when user returns.
    if (typeof document !== 'undefined' && document.hidden) {
      pendingHiddenRef.current = true;
      return;
    }
    if (timerRef.current) return;
    timerRef.current = window.setTimeout(() => {
      timerRef.current = 0;
      const batch = pendingEventsRef.current;
      pendingEventsRef.current = [];
      refreshRef.current(batch);
    }, debounceMs);
  }, [debounceMs]);

  const onReconnect = useCallback(() => {
    if (typeof document !== 'undefined' && document.hidden) {
      pendingHiddenRef.current = true;
      return;
    }
    window.clearTimeout(timerRef.current);
    timerRef.current = 0;
    pendingEventsRef.current = [];
    refreshRef.current(undefined);
  }, []);

  const connected = useEventStream({ topics, enabled, onReconnect, onEvent: scheduleRefresh });
  const topicsKey = [...new Set(topics)].sort().join(',');

  useEffect(() => () => {
    window.clearTimeout(timerRef.current);
    timerRef.current = 0;
    pendingEventsRef.current = [];
    pendingHiddenRef.current = false;
  }, [enabled, topicsKey]);

  useEffect(() => {
    if (!enabled || typeof document === 'undefined') return;
    const onVisibility = () => {
      if (!document.hidden && pendingHiddenRef.current) flushPending();
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => document.removeEventListener('visibilitychange', onVisibility);
  }, [enabled, flushPending]);

  useEffect(() => {
    if (!enabled || !pollEnabled || connected || pollIntervalMs == null) return;
    const id = window.setInterval(() => {
      if (document.visibilityState !== 'hidden') refreshRef.current(undefined);
    }, pollIntervalMs);
    return () => window.clearInterval(id);
  }, [enabled, pollEnabled, connected, pollIntervalMs]);

  return connected;
}
