import { describe, expect, it } from 'vitest';
import { normalizeMailboxInput } from './format';

describe('normalizeMailboxInput', () => {
  it('normalizes plain and RFC 5322 display-name addresses', () => {
    expect(normalizeMailboxInput('  Alice@Example.COM ')).toBe('alice@example.com');
    expect(normalizeMailboxInput('Alice Chen <Alice@Example.COM>')).toBe('alice@example.com');
    expect(normalizeMailboxInput('"Bob, Ops" < bob@corp.test >')).toBe('bob@corp.test');
  });
});
