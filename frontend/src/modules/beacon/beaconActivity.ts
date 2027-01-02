import { useSyncExternalStore } from 'react';

const ACTIVE_WINDOW_MS = 10 * 60 * 1000;

let minuteTickNow = Date.now();
const minuteListeners = new Set<() => void>();
let minuteTimer = 0;

function subscribeMinuteTick(cb: () => void): () => void {
  minuteListeners.add(cb);
  if (!minuteTimer) {
    minuteTimer = window.setInterval(() => {
      minuteTickNow = Date.now();
      for (const fn of minuteListeners) fn();
    }, 60_000);
  }
  return () => {
    minuteListeners.delete(cb);
    if (minuteListeners.size === 0 && minuteTimer) {
      window.clearInterval(minuteTimer);
      minuteTimer = 0;
    }
  };
}

export function useMinuteNow(floorMs: number): number {
  const tick = useSyncExternalStore(subscribeMinuteTick, () => minuteTickNow, () => minuteTickNow);
  return Math.max(floorMs, tick);
}

export function isHostActive(lastSeenAt: number | null, nowMs: number): boolean {
  return typeof lastSeenAt === 'number' && nowMs - lastSeenAt <= ACTIVE_WINDOW_MS;
}
