import { createElement, Fragment } from 'react';
import { act, render } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SSE_EVENT_TYPES, SSE_TOPICS } from '@/api/generated';
import { campaignTopic, siteTopic, useLiveInvalidation } from './sse';

type SSETopicParam = Parameters<typeof useLiveInvalidation>[0]['topics'][number];

class FakeEventSource {
  static instances: FakeEventSource[] = [];
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 2;
  readonly url: string;
  readyState = FakeEventSource.CONNECTING;
  onopen: ((ev: Event) => void) | null = null;
  onmessage: ((ev: MessageEvent<string>) => void) | null = null;
  onerror: ((ev: Event) => void) | null = null;
  closed = false;

  constructor(url: string) { this.url = url; FakeEventSource.instances.push(this); }
  emitOpen() { this.readyState = FakeEventSource.OPEN; this.onopen?.(new Event('open')); }
  emitMessage(data: unknown) { this.onmessage?.(new MessageEvent('message', { data: JSON.stringify(data) })); }
  emitDrop() { this.readyState = FakeEventSource.CLOSED; this.onerror?.(new Event('error')); }
  close() { this.closed = true; this.readyState = FakeEventSource.CLOSED; }
}

function SubscriberProbe({ topics, onRefresh, debounceMs = 50 }: { topics: readonly SSETopicParam[]; onRefresh: () => void; debounceMs?: number }) {
  useLiveInvalidation({ topics, refresh: onRefresh, debounceMs });
  return null;
}

describe('SSE topic contract helpers & multiplexed hub', () => {
  beforeEach(() => { vi.useFakeTimers(); FakeEventSource.instances = []; vi.stubGlobal('EventSource', FakeEventSource); });
  afterEach(() => { vi.unstubAllGlobals(); vi.useRealTimers(); });

  it('builds scoped topics and exposes Go-generated SSE constants', () => {
    expect(campaignTopic('cmp-123')).toBe('campaign:cmp-123');
    expect(siteTopic('site-456')).toBe('site:site-456');
    expect(SSE_TOPICS).toEqual(expect.arrayContaining(['dashboard', 'notifications']));
    expect(SSE_EVENT_TYPES).toEqual(expect.arrayContaining(['campaign.status', 'site.visit', 'site.status', 'notification.new']));
  });

  it('multiplexes multiple hooks onto one EventSource, skips mount-time refresh, and refreshes on reconnect', () => {
    const refreshNotif = vi.fn();
    const refreshDash = vi.fn();
    const { unmount } = render(createElement(Fragment, null,
      createElement(SubscriberProbe, { topics: ['notifications'], onRefresh: refreshNotif }),
      createElement(SubscriberProbe, { topics: ['dashboard'], onRefresh: refreshDash }),
    ));

    act(() => { vi.advanceTimersByTime(30); });
    expect(FakeEventSource.instances).toHaveLength(1);
    expect(FakeEventSource.instances[0]!.url).toContain('topics=dashboard%2Cnotifications');

    act(() => { FakeEventSource.instances[0]!.emitOpen(); vi.advanceTimersByTime(100); });
    expect(refreshNotif).not.toHaveBeenCalled();
    expect(refreshDash).not.toHaveBeenCalled();

    act(() => { FakeEventSource.instances[0]!.emitMessage({ topic: 'dashboard', type: 'campaign.status' }); vi.advanceTimersByTime(60); });
    expect(refreshDash).toHaveBeenCalledTimes(1);
    expect(refreshNotif).not.toHaveBeenCalled();

    act(() => { FakeEventSource.instances[0]!.emitDrop(); vi.advanceTimersByTime(1000); });
    expect(FakeEventSource.instances).toHaveLength(2);
    act(() => { FakeEventSource.instances[1]!.emitOpen(); });
    expect(refreshDash).toHaveBeenCalledTimes(2);
    expect(refreshNotif).toHaveBeenCalledTimes(1);

    unmount();
    expect(FakeEventSource.instances[1]!.closed).toBe(true);
  });
});
