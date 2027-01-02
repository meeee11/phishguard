// Keep classification aligned with backend/internal/redact/redact.go so normal fields
// like "shipping_address", "postcode", "author", or "keyboard" are not false-positived.
const SENSITIVE_SUBSTRING_TOKENS = [
  'password', 'passwd', 'pwd', 'passphrase', 'passcode', 'passkey', 'secret',
  'totp', 'credential', 'private_key', 'access_key', 'api_key', 'apikey',
  'session_id', 'cookie', 'token', 'mima',
  'userpass', 'user_pass', 'user-pass', 'loginpass', 'login_pass', 'login-pass',
  'newpass', 'new_pass', 'new-pass', 'oldpass', 'old_pass', 'old-pass',
  'confirmpass', 'confirm_pass', 'confirm-pass', 'repass', 'upass',
  'pass1', 'pass2', 'login_pw', 'login-pw', 'user_pw', 'user-pw', 'upw',
  'pin_code', 'pincode',
  '密码', '口令', '验证码', '动态码', '银行卡', '身份证', '密钥', '令牌',
] as const;

const SENSITIVE_WORD_TOKENS = new Set(['pass', 'pw', 'otp', 'mfa', 'pin', 'cvv', 'cvc', 'ssn']);
const KNOWN_EXPR_NAMESPACES = ['$input.', '$var.', '$flow.', '$target.', '$campaign.', '$env.', '$check.'];
const REDACTED_PW_RE = /^\[REDACTED:len=(\d+)\]$/;

export function isSensitiveFormField(key: string): boolean {
  let s = key.trim().toLowerCase();
  for (const ns of KNOWN_EXPR_NAMESPACES) {
    if (s.startsWith(ns)) {
      s = s.slice(ns.length);
      break;
    }
  }
  if (!s) return false;
  const segs = s.includes('.') ? [s, ...s.split('.').map(p => p.trim()).filter(Boolean)] : [s];
  for (const seg of segs) {
    if (SENSITIVE_SUBSTRING_TOKENS.some(tok => seg.includes(tok))) return true;
    const words = seg.split(/[^a-z0-9]+/);
    if (words.some(w => SENSITIVE_WORD_TOKENS.has(w))) return true;
  }
  return false;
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
