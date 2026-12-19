import '@testing-library/jest-dom/vitest';
import { cleanup } from '@testing-library/react';
import { afterEach } from 'vitest';
import { primeLocaleDict } from '@/i18n';
import { zhCN } from '@/i18n/zh-CN';

primeLocaleDict('zh-CN', zhCN);
afterEach(() => { cleanup(); });

const noop = () => {};
if (typeof window !== 'undefined' && !window.matchMedia) {
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: (query: string) => ({
      matches: false, media: query, onchange: null,
      addListener: noop, removeListener: noop, addEventListener: noop, removeEventListener: noop, dispatchEvent: () => false,
    }),
  });
}
if (typeof window !== 'undefined' && !window.ResizeObserver) {
  window.ResizeObserver = class { observe = noop; unobserve = noop; disconnect = noop; };
}
if (typeof Element !== 'undefined') {
  const proto = Element.prototype as unknown as Record<string, unknown>;
  proto.scrollIntoView ??= noop;
  proto.hasPointerCapture ??= () => false;
  proto.setPointerCapture ??= noop;
  proto.releasePointerCapture ??= noop;
}
