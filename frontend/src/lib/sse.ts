import { useCallback, useEffect, useEffectEvent, useRef, useState } from 'react';
import { notifyUnauthorized } from '@/api/client';
import { ENDPOINTS } from '@/api/endpoints';
import type { SSEEventType, SSETopic } from '@/api/generated';
import { getAdminPath, withAdminApiPath } from './adminPath';

export type SSETopicParam = SSETopic | `campaign:${string}` | `site:${string}`;
export const campaignTopic = (id: string): `campaign:${string}` => `campaign:${id}`;
export const siteTopic = (id: string): `site:${string}` => `site:${id}`;

export interface StreamEvent {
  topic: SSETopicParam; type: SSEEventType; campaign_id?: string; site_id?: string; at?: string; seq?: number;
}

const MAX_TOPICS = 10;
const COALESCE_MS = 25;
const LEADER_LEASE_MS = 6000;
const LEADER_HEARTBEAT_MS = 2000;
const FOLLOWER_PING_MS = 2500;
const FOLLOWER_TTL_MS = 8500;

interface Subscriber {
  topics: Set<SSETopicParam>;
  onEvent: (event: StreamEvent) => void;
  onReconnect: () => void;
  onStatus: (connected: boolean) => void;
}

type BusMessage =
  | { kind: 'hb'; from: string; connected: boolean }
  | { kind: 'topics'; from: string; topics: SSETopicParam[] }
  | { kind: 'bye'; from: string }
  | { kind: 'resign'; from: string }
  | { kind: 'event'; from: string; ev: StreamEvent }
  | { kind: 'status'; from: string; connected: boolean }
  | { kind: 'reconnect'; from: string }
  | { kind: 'nudge'; from: string }
  | { kind: 'unauthorized'; from: string };

interface LeaseRecord { id: string; ts: number }

class SSEHub {
  private readonly tabId = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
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

  // Cross-tab leader election: all tabs in the same origin share 1 single EventSource
  // over BroadcastChannel + localStorage lease (works over plain HTTP LAN IPs & HTTPS).
  private bus: BroadcastChannel | null = null;
  private busKey = '';
  private role: 'idle' | 'leader' | 'follower' = 'idle';
  private leaderHbTimer = 0;
  private followerPingTimer = 0;
  private followerWatchdogTimer = 0;
  private followerTopics = new Map<string, { topics: SSETopicParam[]; ts: number }>();
  private unloadBound = false;
  private networkBound = false;

  private readonly handleOnline = () => {
    if (this.subscribers.size > 0 && !this.connected) this.reconnectNow();
  };

  private readonly handleVisibility = () => {
    if (document.visibilityState === 'visible' && this.subscribers.size > 0 && !this.connected && this.retryTimer) {
      this.reconnectNow();
    }
  };

  private readonly handleUnload = () => {
    if (this.role === 'leader') {
      this.clearOwnLease();
      this.postBus({ kind: 'resign', from: this.tabId });
    } else if (this.role === 'follower') {
      this.postBus({ kind: 'bye', from: this.tabId });
    }
  };

  subscribe(sub: Subscriber): () => void {
    this.subscribers.add(sub);
    if (!this.networkBound) {
      this.networkBound = true;
      window.addEventListener('online', this.handleOnline);
      document.addEventListener('visibilitychange', this.handleVisibility);
    }
    sub.onStatus(this.connected);
    this.scheduleSync();
    return () => {
      this.subscribers.delete(sub);
      if (this.subscribers.size === 0) this.teardown();
      else this.scheduleSync();
    };
  }

  reconnectNow(): void {
    if (typeof EventSource === 'undefined' || this.subscribers.size === 0) return;
    if (this.role === 'follower') {
      this.postBus({ kind: 'nudge', from: this.tabId });
      return;
    }
    const desired = this.desiredTopicsKey();
    if (!desired) return;
    this.activeTopicsKey = desired;
    this.authCheckAbort?.abort();
    this.authCheckAbort = null;
    this.authCheckInFlight = false;
    this.closeSource();
    this.retryDelay = 1000;
    this.consecutiveClosedErrors = 0;
    this.openSource(desired);
  }

  private scopeSuffix(): string {
    return getAdminPath() || 'root';
  }

  private leaseStorageKey(): string {
    return `pg:sse-leader:${this.scopeSuffix()}`;
  }

  private readLease(): LeaseRecord | null {
    try {
      const raw = window.localStorage.getItem(this.leaseStorageKey());
      if (!raw) return null;
      const parsed = JSON.parse(raw) as Partial<LeaseRecord>;
      return typeof parsed.id === 'string' && typeof parsed.ts === 'number'
        ? { id: parsed.id, ts: parsed.ts }
        : null;
    } catch {
      return null;
    }
  }

  private writeOwnLease(): void {
    try {
      window.localStorage.setItem(this.leaseStorageKey(), JSON.stringify({ id: this.tabId, ts: Date.now() }));
    } catch { /* storage unavailable or quota */ }
  }

  private clearOwnLease(): void {
    try {
      const cur = this.readLease();
      if (cur?.id === this.tabId) window.localStorage.removeItem(this.leaseStorageKey());
    } catch { /* ignore */ }
  }

  private localTopicsList(): SSETopicParam[] {
    const union = new Set<SSETopicParam>();
    for (const sub of this.subscribers) {
      for (const topic of sub.topics) {
        union.add(topic);
        if (union.size >= MAX_TOPICS) return [...union].sort();
      }
    }
    return [...union].sort();
  }

  private desiredTopicsKey(): string {
    const union = new Set<SSETopicParam>();
    for (const sub of this.subscribers) {
      for (const topic of sub.topics) {
        union.add(topic);
        if (union.size >= MAX_TOPICS) return [...union].sort().join(',');
      }
    }
    if (this.role === 'leader') {
      const cutoff = Date.now() - FOLLOWER_TTL_MS;
      for (const [fid, entry] of this.followerTopics) {
        if (entry.ts < cutoff) {
          this.followerTopics.delete(fid);
          continue;
        }
        for (const topic of entry.topics) {
          union.add(topic);
          if (union.size >= MAX_TOPICS) return [...union].sort().join(',');
        }
      }
    }
    return [...union].sort().join(',');
  }

  private ensureBus(): boolean {
    if (typeof BroadcastChannel === 'undefined') return false;
    const key = `pg:sse-bus:${this.scopeSuffix()}`;
    if (this.bus && this.busKey === key) return true;
    this.closeBus();
    try {
      const ch = new BroadcastChannel(key);
      ch.onmessage = (e: MessageEvent<BusMessage>) => { this.onBusMessage(e.data); };
      this.bus = ch;
      this.busKey = key;
      if (!this.unloadBound) {
        this.unloadBound = true;
        window.addEventListener('pagehide', this.handleUnload);
      }
      return true;
    } catch {
      return false;
    }
  }

  private closeBus(): void {
    if (this.unloadBound) {
      this.unloadBound = false;
      window.removeEventListener('pagehide', this.handleUnload);
    }
    if (this.bus) {
      this.bus.onmessage = null;
      this.bus.close();
      this.bus = null;
      this.busKey = '';
    }
  }

  private postBus(msg: BusMessage): void {
    try { this.bus?.postMessage(msg); } catch { /* channel closed */ }
  }

  private clearRoleTimers(): void {
    window.clearInterval(this.leaderHbTimer);
    window.clearInterval(this.followerPingTimer);
    window.clearTimeout(this.followerWatchdogTimer);
    this.leaderHbTimer = 0;
    this.followerPingTimer = 0;
    this.followerWatchdogTimer = 0;
  }

  private resetFollowerWatchdog(): void {
    window.clearTimeout(this.followerWatchdogTimer);
    this.followerWatchdogTimer = window.setTimeout(() => {
      this.followerWatchdogTimer = 0;
      if (this.role !== 'follower' || this.subscribers.size === 0) return;
      const lease = this.readLease();
      if (!lease || Date.now() - lease.ts > LEADER_LEASE_MS) {
        this.becomeLeader();
        this.syncLeaderSource();
      } else {
        this.resetFollowerWatchdog();
      }
    }, LEADER_LEASE_MS);
  }

  private becomeLeader(): void {
    if (this.role === 'leader') return;
    this.clearRoleTimers();
    this.role = 'leader';
    this.writeOwnLease();
    this.postBus({ kind: 'hb', from: this.tabId, connected: this.connected });
    if (this.bus) {
      this.leaderHbTimer = window.setInterval(() => {
        if (this.role !== 'leader' || this.subscribers.size === 0) return;
        this.writeOwnLease();
        this.postBus({ kind: 'hb', from: this.tabId, connected: this.connected });
        const before = this.followerTopics.size;
        const cutoff = Date.now() - FOLLOWER_TTL_MS;
        for (const [fid, entry] of this.followerTopics) {
          if (entry.ts < cutoff) this.followerTopics.delete(fid);
        }
        if (this.followerTopics.size !== before) this.scheduleSync();
      }, LEADER_HEARTBEAT_MS);
    }
  }

  private becomeFollower(): void {
    if (this.role === 'leader') this.clearOwnLease();
    this.clearRoleTimers();
    this.authCheckAbort?.abort();
    this.authCheckAbort = null;
    this.authCheckInFlight = false;
    this.closeSource();
    this.activeTopicsKey = '';
    this.followerTopics.clear();
    this.role = 'follower';
    this.sendFollowerTopics();
    this.resetFollowerWatchdog();
    this.followerPingTimer = window.setInterval(() => {
      if (this.role === 'follower' && this.subscribers.size > 0) this.sendFollowerTopics();
    }, FOLLOWER_PING_MS);
  }

  private sendFollowerTopics(): void {
    this.postBus({ kind: 'topics', from: this.tabId, topics: this.localTopicsList() });
  }

  private onBusMessage(msg: BusMessage): void {
    if (!msg || msg.from === this.tabId || this.subscribers.size === 0) return;
    switch (msg.kind) {
      case 'hb':
        if (this.role === 'leader') {
          // Deterministic split-brain tie-break: lexicographically smaller tabId stays leader.
          if (msg.from < this.tabId) this.becomeFollower();
        } else if (this.role === 'follower') {
          this.resetFollowerWatchdog();
          this.setConnected(msg.connected);
        }
        break;
      case 'topics':
        if (this.role === 'leader') {
          this.followerTopics.set(msg.from, { topics: msg.topics, ts: Date.now() });
          this.postBus({ kind: 'status', from: this.tabId, connected: this.connected });
          this.scheduleSync();
        }
        break;
      case 'bye':
        if (this.role === 'leader' && this.followerTopics.delete(msg.from)) {
          this.scheduleSync();
        }
        break;
      case 'resign':
        if (this.role === 'follower') {
          this.becomeLeader();
          this.syncLeaderSource();
        }
        break;
      case 'event':
        if (this.role === 'follower') {
          this.resetFollowerWatchdog();
          this.deliverEvent(msg.ev);
        }
        break;
      case 'status':
        if (this.role === 'follower') {
          this.resetFollowerWatchdog();
          this.setConnected(msg.connected);
        }
        break;
      case 'reconnect':
        if (this.role === 'follower') {
          this.resetFollowerWatchdog();
          for (const sub of this.subscribers) sub.onReconnect();
        }
        break;
      case 'nudge':
        if (this.role === 'leader' && !this.connected) {
          this.reconnectNow();
        }
        break;
      case 'unauthorized':
        if (this.role === 'follower') {
          this.teardown();
          notifyUnauthorized();
        }
        break;
    }
  }

  private deliverEvent(ev: StreamEvent): void {
    for (const sub of this.subscribers) if (sub.topics.has(ev.topic)) sub.onEvent(ev);
  }

  private scheduleSync(): void {
    if (this.syncTimer) return;
    this.syncTimer = window.setTimeout(() => { this.syncTimer = 0; this.syncConnection(); }, COALESCE_MS);
  }

  private setConnected(next: boolean): void {
    if (this.connected === next) return;
    this.connected = next;
    for (const sub of this.subscribers) sub.onStatus(next);
    if (this.role === 'leader') this.postBus({ kind: 'status', from: this.tabId, connected: next });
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
    if (this.networkBound) {
      this.networkBound = false;
      window.removeEventListener('online', this.handleOnline);
      document.removeEventListener('visibilitychange', this.handleVisibility);
    }
    if (this.role === 'leader') {
      this.clearOwnLease();
      this.postBus({ kind: 'resign', from: this.tabId });
    } else if (this.role === 'follower') {
      this.postBus({ kind: 'bye', from: this.tabId });
    }
    this.clearRoleTimers();
    this.closeBus();
    this.role = 'idle';
    this.followerTopics.clear();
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
    if (this.subscribers.size === 0) { this.teardown(); return; }
    const hasBus = this.ensureBus();
    if (!hasBus) {
      this.role = 'leader';
      this.syncLeaderSource();
      return;
    }
    if (this.role === 'idle') {
      const lease = this.readLease();
      if (lease && lease.id !== this.tabId && Date.now() - lease.ts <= LEADER_LEASE_MS) {
        this.becomeFollower();
        return;
      }
      this.becomeLeader();
    }
    if (this.role === 'follower') {
      this.sendFollowerTopics();
      return;
    }
    this.syncLeaderSource();
  }

  private syncLeaderSource(): void {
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
    if (this.consecutiveClosedErrors >= 2 && !this.authCheckInFlight) {
      this.authCheckInFlight = true;
      const ctrl = new AbortController();
      this.authCheckAbort = ctrl;
      void fetch(withAdminApiPath(ENDPOINTS.authMe.path), { credentials: 'same-origin', signal: ctrl.signal })
        .then(res => {
          if (this.authCheckAbort !== ctrl || this.subscribers.size === 0 || this.role !== 'leader') return;
          this.authCheckAbort = null;
          this.authCheckInFlight = false;
          if (res.status === 401) {
            this.postBus({ kind: 'unauthorized', from: this.tabId });
            this.teardown();
            notifyUnauthorized();
            return;
          }
          if (this.activeTopicsKey === topicsKey && this.subscribers.size > 0 && !this.source && !this.retryTimer) {
            this.retryTimer = window.setTimeout(() => {
              this.retryTimer = 0;
              if (this.role === 'leader' && this.activeTopicsKey === topicsKey && this.subscribers.size > 0) this.openSource(topicsKey);
            }, delay);
          }
        })
        .catch(() => {
          if (this.authCheckAbort !== ctrl) return;
          this.authCheckAbort = null;
          this.authCheckInFlight = false;
          if (this.role === 'leader' && this.activeTopicsKey === topicsKey && this.subscribers.size > 0 && !this.source && !this.retryTimer) {
            this.retryTimer = window.setTimeout(() => {
              this.retryTimer = 0;
              if (this.role === 'leader' && this.activeTopicsKey === topicsKey && this.subscribers.size > 0) this.openSource(topicsKey);
            }, delay);
          }
        });
      return;
    }
    this.retryTimer = window.setTimeout(() => {
      this.retryTimer = 0;
      if (this.role === 'leader' && this.activeTopicsKey === topicsKey && this.subscribers.size > 0) this.openSource(topicsKey);
    }, delay);
  }

  private openSource(topicsKey: string): void {
    if (!topicsKey || this.subscribers.size === 0 || this.role !== 'leader') return;
    const current = new EventSource(`${withAdminApiPath(ENDPOINTS.eventsStream.path)}?topics=${encodeURIComponent(topicsKey)}`);
    this.source = current;

    current.onopen = () => {
      if (this.source !== current) return;
      const recovering = this.hadDisconnect;
      this.hadDisconnect = false;
      this.consecutiveClosedErrors = 0;
      this.retryDelay = 1000;
      this.setConnected(true);
      if (recovering) {
        this.postBus({ kind: 'reconnect', from: this.tabId });
        for (const sub of this.subscribers) sub.onReconnect();
      }
    };

    current.onmessage = (message: MessageEvent<string>) => {
      if (this.source !== current) return;
      try {
        const parsed = JSON.parse(message.data) as StreamEvent;
        this.deliverEvent(parsed);
        this.postBus({ kind: 'event', from: this.tabId, ev: parsed });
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

export function reconnectSseNow(): void {
  sseHub.reconnectNow();
}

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
    if (document.hidden) {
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
    if (document.hidden) {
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
    if (!enabled) return;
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
