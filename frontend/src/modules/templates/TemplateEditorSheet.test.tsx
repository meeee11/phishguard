import { forwardRef, useImperativeHandle } from 'react';
import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { EmailTemplate } from '@/api/generated';
import { zhCN } from '@/i18n/zh-CN';
import { renderWithProviders } from '@/test/renderWithProviders';
import { TemplateEditorSheet } from './TemplateEditorSheet';

vi.mock('@/design-system/CodeEditorInner', () => ({
  default: forwardRef(function CodeEditorStub(
    { value, onChange }: { value: string; onChange: (v: string) => void },
    ref: React.Ref<{ insertAtCursor: (text: string) => void }>,
  ) {
    useImperativeHandle(ref, () => ({
      insertAtCursor: (text: string) => onChange(`${value}${text}`),
    }), [value, onChange]);
    return <textarea aria-label="html-code-editor" value={value} onChange={e => onChange(e.target.value)} />;
  }),
}));

const mockContentApi = vi.hoisted(() => ({
  createEmailTemplate: vi.fn(),
  updateEmailTemplate: vi.fn(),
  listAttachments: vi.fn(),
  spamCheckEmailTemplate: vi.fn(),
  fetchSampleQrBlob: vi.fn(),
}));
const mockSystemApi = vi.hoisted(() => ({
  listLlmConfigs: vi.fn(),
  generateLlmContentStream: vi.fn(),
}));

vi.mock('@/api/content', () => mockContentApi);
vi.mock('@/api/system', () => mockSystemApi);
vi.mock('./TemplateBlueprintsModal', () => ({ TemplateBlueprintsModal: () => null }));
vi.mock('./TemplateGuideModal', () => ({ TemplateGuideModal: () => null }));

const existingTpl: EmailTemplate = {
  id: 'tpl-1',
  name: '安全巡检通知',
  type: 'email',
  subject: '账号安全检查',
  html_body: '<p>你好 {{.DisplayName}}</p><a href="{{.ClickURL}}">确认</a>',
  text_body: '',
  notes: '初版备注',
  link_labels: '',
  status: 'active',
  attachment_ids: [],
  usage_count: 0,
  created_at: 1700000000000,
  updated_at: 1700000500000,
};

describe('TemplateEditorSheet', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockContentApi.listAttachments.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    mockSystemApi.listLlmConfigs.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    mockContentApi.createEmailTemplate.mockResolvedValue({ ...existingTpl, id: 'tpl-new' });
    mockContentApi.updateEmailTemplate.mockResolvedValue(existingTpl);
    mockContentApi.spamCheckEmailTemplate.mockResolvedValue({ score: 8, max_score: 100, level: 'low', issues: [] });
  });

  it('validates required fields, inserts subject/HTML variables, and creates a template', async () => {
    const user = userEvent.setup();
    const onOpenChange = vi.fn();

    renderWithProviders(<TemplateEditorSheet open onOpenChange={onOpenChange} editing={null} />);

    const saveBtn = screen.getByRole('button', { name: zhCN['common.save'] });
    expect(saveBtn).toBeDisabled();

    await user.type(screen.getByPlaceholderText(zhCN['templates.namePlaceholder']), '  VPN 升级提醒  ');
    await user.type(screen.getByPlaceholderText(zhCN['templates.subjectPlaceholder']), '重要通知 ');
    await user.click(screen.getByRole('button', { name: '+{{.DisplayName}}' }));
    expect(saveBtn).toBeEnabled();

    // Insert HTML variable tokens via CodeEditor ref — default HTML already uses {{.ClickURL}}, not broken {{.URL}}
    const editor = await screen.findByLabelText('html-code-editor');
    expect(editor).toBeInTheDocument();
    expect((editor as HTMLTextAreaElement).value).toContain('{{.ClickURL}}');
    expect((editor as HTMLTextAreaElement).value).not.toContain('{{.URL}}');
    await user.click(screen.getByRole('button', { name: '{{.AttachmentPassword}}' }));

    await user.click(saveBtn);
    await waitFor(() => {
      expect(mockContentApi.createEmailTemplate).toHaveBeenCalledTimes(1);
    });
    const createdPayload = mockContentApi.createEmailTemplate.mock.calls[0]?.[0] as {
      type: string; name: string; subject: string; html_body: string;
    };
    expect(createdPayload).toMatchObject({
      type: 'email',
      name: 'VPN 升级提醒',
      subject: '重要通知 {{.DisplayName}}',
    });
    expect(createdPayload.html_body).toContain('{{.ClickURL}}');
    expect(createdPayload.html_body).toContain('{{.AttachmentPassword}}');
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it('streams AI candidate without overwriting original HTML until accepted, and supports undo', async () => {
    const user = userEvent.setup();
    async function* fakeStream() {
      await Promise.resolve();
      yield '<p>AI 候选正文 <a href="{{.ClickURL}}">确认</a></p>';
    }
    mockSystemApi.generateLlmContentStream.mockReturnValue(fakeStream());

    renderWithProviders(<TemplateEditorSheet open onOpenChange={vi.fn()} editing={existingTpl} />);

    // AI Studio is collapsed by default
    expect(screen.queryByPlaceholderText(zhCN['templates.aiPromptPlaceholder'])).not.toBeInTheDocument();

    // Open AI Studio, enter prompt, and stream candidate
    await user.click(screen.getByRole('button', { name: zhCN['templates.ai.studioToggle'] }));
    await user.type(await screen.findByPlaceholderText(zhCN['templates.aiPromptPlaceholder']), '季度 VPN 安全通知');
    await user.click(screen.getByRole('button', { name: zhCN['templates.aiGenerate'] }));

    // Staged candidate banner appears and Save is disabled while staged
    expect(await screen.findByText(zhCN['templates.ai.stagedReadyBanner'])).toBeInTheDocument();
    expect(screen.getByRole('button', { name: zhCN['common.save'] })).toBeDisabled();

    // Accept candidate -> updates HTML editor and enables Undo
    await user.click(screen.getByRole('button', { name: zhCN['templates.ai.acceptCandidate'] }));
    const editor = await screen.findByLabelText('html-code-editor');
    expect(editor).toHaveValue('<p>AI 候选正文 <a href="{{.ClickURL}}">确认</a></p>');
    expect(screen.getByRole('button', { name: zhCN['common.save'] })).toBeEnabled();

    // Undo restores previous HTML
    await user.click(screen.getByRole('button', { name: zhCN['templates.aiUndo'] }));
    expect(editor).toHaveValue(existingTpl.html_body);
  });

  it('hydrates an existing template, extracts plain text, runs spam check, and updates with expected_revision', async () => {
    const user = userEvent.setup();
    const onOpenChange = vi.fn();

    renderWithProviders(<TemplateEditorSheet open onOpenChange={onOpenChange} editing={existingTpl} />);

    expect(screen.getByDisplayValue('安全巡检通知')).toBeInTheDocument();
    expect(screen.getByDisplayValue('账号安全检查')).toBeInTheDocument();

    // Run spam check panel and verify stale badge appears when template is subsequently edited
    await user.click(screen.getByRole('button', { name: zhCN['templates.spam.action'] }));
    expect(await screen.findByText(zhCN['templates.spam.clean'])).toBeInTheDocument();
    expect(screen.queryByText(zhCN['templates.spam.staleHint'])).not.toBeInTheDocument();

    // Switch to plain-text tab, extract text from HTML, and verify spam panel marks result stale + text variable insertion works
    await user.click(screen.getByRole('radio', { name: zhCN['templates.tab.text'] }));
    await user.click(screen.getByRole('button', { name: zhCN['templates.extractTextFromHtml'] }));
    expect(screen.getByPlaceholderText(zhCN['templates.textPlaceholder'])).toHaveValue('你好 {{.DisplayName}}\n确认');
    expect(screen.getByText(zhCN['templates.spam.staleHint'])).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: zhCN['common.save'] }));
    await waitFor(() => {
      expect(mockContentApi.updateEmailTemplate).toHaveBeenCalledWith(
        'tpl-1',
        expect.objectContaining({
          name: '安全巡检通知',
          text_body: '你好 {{.DisplayName}}\n确认',
          expected_revision: 1700000500000,
        }),
      );
    });
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });
});
