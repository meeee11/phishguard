import { describe, expect, it } from 'vitest';
import {
  analyzePageQuality, applyQuickFixErrorSlot, applyQuickFixViewport, stripHtmlCodeFence,
} from './pageQuality';

describe('pageQuality', () => {
  it('strips markdown fences and prose around HTML documents', () => {
    const raw = 'Sure! Here is your page:\n```html\n<!DOCTYPE html><html><body>Hi</body></html>\n```\nEnjoy!';
    expect(stripHtmlCodeFence(raw)).toBe('<!DOCTYPE html><html><body>Hi</body></html>');
  });

  it('scores clean PHISHGUARD form pages at 100 and flags broken runtime contracts', () => {
    const clean = `<!DOCTYPE html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>{{.page.Title}}</title></head><body><form method="POST"><input name="email" value="{{.target.Email}}" /><div data-flow-error style="display:none"></div><button type="submit">Submit</button></form></body></html>`;
    const ok = analyzePageQuality({ pageType: 'form', htmlContent: clean, submitPolicy: 'allow_retry', hasInlineFeedback: true });
    expect(ok.score).toBe(100);
    expect(ok.issues).toHaveLength(0);

    const broken = `<!DOCTYPE html><html><head><script src="https://cdn.example/app.js"></script></head><body><p>Hi {{name}}</p><form action="https://remote.example/submit"><input type="text" /></form></body></html>`;
    const bad = analyzePageQuality({
      pageType: 'form', htmlContent: broken, submitPolicy: 'allow_retry', hasInlineFeedback: true, expectedActions: ['ack'],
    });
    const codes = bad.issues.map(i => i.code);
    expect(codes).toContain('missing_viewport');
    expect(codes).toContain('external_asset_dependency');
    expect(codes).toContain('unknown_template_var');
    expect(codes).toContain('form_external_action');
    expect(codes).toContain('form_input_missing_name');
    expect(codes).toContain('form_missing_submit_btn');
    expect(codes).toContain('retry_missing_error_slot');
    expect(codes).toContain('missing_action_trigger');
    expect(bad.score).toBeLessThan(40);
  });

  it('applies idempotent quick fixes for viewport and error slot', () => {
    const src = '<!DOCTYPE html><html><head><meta charset="utf-8"></head><body><form method="POST"><input name="email" /><button type="submit">Go</button></form></body></html>';
    const withVp = applyQuickFixViewport(src);
    expect(withVp).toContain('name="viewport"');
    expect(applyQuickFixViewport(withVp)).toBe(withVp);

    const withErr = applyQuickFixErrorSlot(withVp);
    expect(withErr).toContain('data-flow-error');
    expect(applyQuickFixErrorSlot(withErr)).toBe(withErr);

    const rep = analyzePageQuality({ pageType: 'form', htmlContent: withErr, submitPolicy: 'allow_retry', hasInlineFeedback: true });
    expect(rep.score).toBe(100);
  });

  it('flags truncated HTML documents and bogus {{.theme_css}} markers', () => {
    const rep = analyzePageQuality({
      pageType: 'static',
      htmlContent: '<!DOCTYPE html><html><head><meta name="viewport" content="width=device-width"><style>{{.theme_css}}</style></head><body><main>cut off',
    });
    const codes = rep.issues.map(i => i.code);
    expect(codes).toContain('truncated_html');
    expect(codes).toContain('unknown_template_var');
  });

  it('flags lightweight sloplint anti-patterns at info severity', () => {
    const slopStyle = `.bg{background:linear-gradient(90deg,purple,violet);filter:blur(32px)}.btn{transition:all .2s}`;
    const rep = analyzePageQuality({
      pageType: 'form',
      htmlContent: `<!DOCTYPE html><html><head><meta name="viewport" content="width=device-width"><style>${slopStyle}</style></head><body><h1>🛡️ Verify</h1><form method="POST"><input name="email" /><button type="submit">Go</button></form></body></html>`,
    });
    const codes = rep.issues.map(i => i.code);
    expect(codes).toContain('slop_transition_all');
    expect(codes).toContain('slop_emoji_ui');
    expect(codes).toContain('slop_gradient_blur');
    expect(codes).toContain('missing_focus_visible');
    expect(rep.errorCount).toBe(0);
    expect(rep.warningCount).toBe(0);
    expect(rep.infoCount).toBe(4);
  });
});
