import { describe, expect, it } from 'vitest';
import { formatDwellMs, normalizeMailboxInput } from './format';

describe('normalizeMailboxInput', () => {
  it('normalizes plain and RFC 5322 display-name addresses', () => {
    expect(normalizeMailboxInput('  Alice@Example.COM ')).toBe('alice@example.com');
    expect(normalizeMailboxInput('Alice Chen <Alice@Example.COM>')).toBe('alice@example.com');
    expect(normalizeMailboxInput('"Bob, Ops" < bob@corp.test >')).toBe('bob@corp.test');
  });
});

describe('formatDwellMs', () => {
  it('formats zero/empty, sub-second, seconds, minutes, and hours across locales', () => {
    expect(formatDwellMs(0)).toBe('—');
    expect(formatDwellMs(-5)).toBe('—');
    expect(formatDwellMs(450, 'zh-CN')).toBe('<1 秒');
    expect(formatDwellMs(450, 'en-US')).toBe('<1s');
    expect(formatDwellMs(12_400, 'zh-CN')).toBe('12 秒');
    expect(formatDwellMs(12_400, 'en-US')).toBe('12s');
    expect(formatDwellMs(95_000, 'zh-CN')).toBe('1 分 35 秒');
    expect(formatDwellMs(95_000, 'en-US')).toBe('1m 35s');
    expect(formatDwellMs(120_000, 'zh-CN')).toBe('2 分');
    expect(formatDwellMs(3_720_000, 'en-US')).toBe('1h 2m');
  });
});
