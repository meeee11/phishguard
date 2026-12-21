const SENSITIVE_FIELD_RE = /(pass|pwd|mima|secret|token|otp|pin|cvv|cvc|totp|mfa|credential|code|auth|key|card|ssn|密码|口令|验证码|动态码|银行卡|身份证|密钥|令牌)/i;
const REDACTED_PW_RE = /^\[REDACTED:len=(\d+)\]$/;

export function isSensitiveFormField(key: string): boolean {
  return SENSITIVE_FIELD_RE.test(key);
}

export function parseRedactedPasswordLen(value: string | undefined): number | null {
  if (!value) return null;
  const m = REDACTED_PW_RE.exec(value.trim());
  return m ? Number(m[1]) : null;
}

export function maskSensitiveValue(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(maskSensitiveValue);
  if (!value || typeof value !== 'object') return value;
  const src = value as Record<string, unknown>;
  const isSensitiveDiffEntry = typeof src.field === 'string' && isSensitiveFormField(src.field);
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(src)) {
    const isDiffSensitiveVal = isSensitiveDiffEntry && (k === 'before' || k === 'after');
    if ((isSensitiveFormField(k) || isDiffSensitiveVal) && v !== null && v !== undefined && v !== '') {
      out[k] = typeof v === 'string' && parseRedactedPasswordLen(v) !== null ? v : '••••••••';
    } else if (v && typeof v === 'object') {
      out[k] = maskSensitiveValue(v);
    } else {
      out[k] = v;
    }
  }
  return out;
}
