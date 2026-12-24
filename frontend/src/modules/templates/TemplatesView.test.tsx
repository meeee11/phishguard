import { fireEvent, screen, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { DrillKit } from '@/api/kits';
import { KitCard } from '@/modules/kits/KitCard';
import { DEFAULT_KIT_ACCENT } from '@/modules/kits/kitMeta';
import { TemplatesPage } from './TemplatesPage';
import { renderWithProviders } from '@/test/renderWithProviders';

const mockApi = vi.hoisted(() => ({
  listEmailTemplates: vi.fn(),
  batchDeleteEmailTemplates: vi.fn(),
  updateEmailTemplate: vi.fn(),
  cloneEmailTemplate: vi.fn(),
  exportEmailTemplate: vi.fn(),
  importEmailTemplates: vi.fn(),
  deleteEmailTemplate: vi.fn(),
}));

vi.mock('@/api/content', () => mockApi);

const tplA = {
  id: 'tpl-1',
  name: '密码过期提醒',
  subject: 'Secret Subject A',
  status: 'active',
  type: 'credential',
  html_body: '<div><h1>请更新密码</h1><a href="{{.ClickURL}}">验证</a></div>',
  text_body: '',
  attachment_ids: [],
  usage_count: 2,
  updated_at: 1700000000000,
};
const tplB = {
  id: 'tpl-2',
  name: '考勤核对通知',
  subject: 'Secret Subject B',
  status: 'draft',
  type: 'link',
  html_body: '<div><h1>考勤确认</h1><p>内容 B</p></div>',
  text_body: '',
  attachment_ids: ['att-1'],
  usage_count: 0,
  updated_at: 1700001000000,
};

describe('TemplatesPage split live preview & gallery view', () => {
  beforeEach(() => {
    window.localStorage.clear();
    vi.clearAllMocks();
    mockApi.listEmailTemplates.mockResolvedValue({ data: [tplA, tplB], total: 2, page: 1, page_size: 20 });
  });

  it('renders sticky side live preview on load with visible subjects, supports masking, and toggles gallery view safely', async () => {
    renderWithProviders(<TemplatesPage />);

    // Default split view shows visible subjects, feature badges, and live side preview
    const aside = await screen.findByLabelText('实时预览');
    expect(aside).toHaveTextContent('预览 · 密码过期提醒');
    expect(aside).toHaveTextContent('Secret Subject A');
    expect(screen.getByText('追踪链接')).toBeInTheDocument();
    expect(screen.getByText('附件 1')).toBeInTheDocument();
    const sideFrame = within(aside).getByTitle('邮件内容预览');
    expect(sideFrame).toHaveAttribute('sandbox', '');
    expect(sideFrame.getAttribute('srcdoc')).toContain('请更新密码');

    // Clicking second row switches side preview immediately
    fireEvent.click(screen.getByText('考勤核对通知'));
    expect(aside).toHaveTextContent('预览 · 考勤核对通知');
    expect(within(aside).getByTitle('邮件内容预览').getAttribute('srcdoc')).toContain('考勤确认');

    // Collapsing preview exposes Usage column, and expanding restores split preview
    fireEvent.click(within(aside).getByRole('button', { name: '收起预览' }));
    expect(screen.queryByLabelText('实时预览')).toBeNull();
    expect(screen.getByText('2 场演练')).toBeInTheDocument();
    expect(window.localStorage.getItem('pg:templates:preview-open')).toBe('0');
    fireEvent.click(screen.getByRole('button', { name: '显示预览' }));
    expect(screen.getByLabelText('实时预览')).toBeInTheDocument();
    expect(window.localStorage.getItem('pg:templates:preview-open')).toBe('1');

    // Enabling privacy toggle hides subjects in both split view and gallery view
    fireEvent.click(screen.getByRole('button', { name: '隐藏列表主题' }));
    fireEvent.click(screen.getByRole('radio', { name: '画廊视图' }));
    expect(screen.queryByRole('table')).toBeNull();
    const cardFrameA = await screen.findByTitle('密码过期提醒 · 邮件内容预览');
    expect(cardFrameA).toHaveAttribute('sandbox', '');
    expect(cardFrameA.getAttribute('srcdoc')).toContain('请更新密码');
    expect(document.body.innerHTML).not.toContain('Secret Subject A');
    expect(window.localStorage.getItem('pg:templates:view')).toBe('gallery');
  });
});

describe('KitCard visual preview stage', () => {
  it('switches bundle preview between landing browser and email sheet frames', () => {
    const bundleKit: DrillKit = {
      id: 'kit-1',
      source: 'builtin',
      kind: 'bundle',
      name: 'SSO 密码验证演练',
      description: '包含邮件通知与统一登录验证页',
      category: 'workflow',
      channel: 'link',
      difficulty: 'medium',
      accent_color: DEFAULT_KIT_ACCENT,
      tags: [],
      highlights: [],
      has_email: true,
      has_scenario: true,
      page_count: 2,
      email: { subject: 'SSO 安全升级', html_body: '<p>请点击链接完成验证</p>', text_body: '' },
      scenario: {
        entry_page_path: '/sso-login',
        theme_css: 'body{font-family:sans-serif;}',
        pages: [
          { path: '/sso-login', title: 'SSO 登录', page_type: 'form', html_content: '<form><input name="u" /></form>', config_json: '{}', require_token: 1, sort_order: 0, transitions: [] },
        ],
      },
      created_at: 1700000000000,
      updated_at: 1700000000000,
    };

    const onPreview = vi.fn();
    renderWithProviders(
      <KitCard item={bundleKit} onPreview={onPreview} onClone={vi.fn()} onExport={vi.fn()} onEdit={vi.fn()} onDelete={vi.fn()} />,
    );

    // Defaults to landing page browser preview with entry path + page count pill
    expect(screen.getByText('/sso-login')).toBeInTheDocument();
    expect(screen.getByText('2 页')).toBeInTheDocument();
    const landingFrame = screen.getByTitle('SSO 密码验证演练 · 落地页');
    expect(landingFrame).toHaveAttribute('sandbox', '');
    expect(landingFrame.getAttribute('srcdoc')).toContain('<form>');

    // Clicking inline Email toggle flips the preview without opening modal
    fireEvent.click(screen.getByRole('button', { name: '邮件' }));
    expect(onPreview).not.toHaveBeenCalled();
    expect(screen.getByText('SSO 安全升级')).toBeInTheDocument();
    const emailFrame = screen.getByTitle('SSO 密码验证演练 · 邮件');
    expect(emailFrame.getAttribute('srcdoc')).toContain('请点击链接完成验证');
  });
});
