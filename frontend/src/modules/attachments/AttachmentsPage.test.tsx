import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';
import { renderWithProviders } from '@/test/renderWithProviders';
import { AttachmentsPage } from './AttachmentsPage';

const mockApi = vi.hoisted(() => ({
  listAttachments: vi.fn(),
  uploadAttachment: vi.fn(),
  createDynamicAttachment: vi.fn(),
  updateAttachment: vi.fn(),
  deleteAttachment: vi.fn(),
  batchDeleteAttachments: vi.fn(),
  downloadAttachmentFile: vi.fn(),
  fetchAttachmentBlob: vi.fn(),
  previewAttachmentBlob: vi.fn(),
}));
const mockToast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() }));

vi.mock('@/api/content', async importOriginal => {
  const actual = await importOriginal<typeof import('@/api/content')>();
  return { ...actual, ...mockApi };
});
vi.mock('sonner', () => ({ toast: mockToast }));

const PDF_ITEM = {
  id: 'att-pdf-1',
  name: '2026年度薪酬确认单.pdf',
  kind: 'pdf_doc',
  spec_json: JSON.stringify({ theme: 'finance_check', title: '薪酬核对', include_qr: true }),
  content_type: 'application/pdf',
  size_bytes: 0,
  sha256: '',
  created_at: 1700000000000,
};

const ICS_ITEM = {
  id: 'att-ics-1',
  name: '安全复核例会.ics',
  kind: 'ics_invite',
  spec_json: JSON.stringify({ summary: '全员安全复核例会', duration_min: 45, reminder_min: 15 }),
  content_type: 'text/calendar; charset=utf-8; method=REQUEST',
  size_bytes: 0,
  sha256: '',
  created_at: 1700000001000,
};

const DOCX_ITEM = {
  id: 'att-docx-1',
  name: '入职指引模板.docx',
  kind: 'docx_template',
  spec_json: JSON.stringify({ detected_vars: ['DisplayName', 'ClickURL'], has_click_link: true, has_qr_slot: true }),
  content_type: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
  size_bytes: 24576,
  sha256: 'abcdef1234567890abcdef',
  created_at: 1700000002000,
};

describe('AttachmentsPage dynamic tracked documents', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    window.localStorage.clear();
    mockApi.listAttachments.mockResolvedValue({
      data: [PDF_ITEM, ICS_ITEM, DOCX_ITEM],
      total: 3,
      page: 1,
      page_size: 20,
    });
    mockApi.createDynamicAttachment.mockResolvedValue(PDF_ITEM);
    mockApi.previewAttachmentBlob.mockResolvedValue({
      blob: {
        type: 'text/calendar',
        text: () => Promise.resolve(
          'BEGIN:VCALENDAR\r\nVERSION:2.0\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nSUMMARY:全员安全复核例会\r\nLOCATION:https://portal.example.com/r/sample\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n',
        ),
      } as unknown as Blob,
      filename: '安全复核例会.ics',
    });
  });

  it('displays dynamic badges/tags, creates a tracked PDF, and previews an ICS invite', async () => {
    renderWithProviders(<AttachmentsPage />, { initialEntries: ['/attachments'] });

    expect(await screen.findByText('2026年度薪酬确认单.pdf')).toBeInTheDocument();
    expect(screen.getByText('安全复核例会.ics')).toBeInTheDocument();
    expect(screen.getByText('入职指引模板.docx')).toBeInTheDocument();
    expect(screen.getByText('追踪 PDF')).toBeInTheDocument();
    expect(screen.getByText('日程邀请')).toBeInTheDocument();
    expect(screen.getByText('动态 DOCX')).toBeInTheDocument();
    expect(screen.getByText('矢量二维码')).toBeInTheDocument();
    expect(screen.getByText('二维码替换槽')).toBeInTheDocument();

    // Open New Tracked Doc modal and create a tracked PDF
    fireEvent.click(screen.getByRole('button', { name: '新建追踪文档' }));
    expect(await screen.findByText('新建追踪型动态附件')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '创建追踪文档' }));
    await waitFor(() => expect(mockApi.createDynamicAttachment).toHaveBeenCalledTimes(1));
    expect(mockApi.createDynamicAttachment.mock.calls[0]?.[0]).toMatchObject({
      kind: 'pdf_doc',
    });

    // Preview ICS invite (second preview button corresponds to ICS_ITEM)
    const previewButtons = screen.getAllByRole('button', { name: '预览' });
    fireEvent.click(previewButtons[1]!);
    expect(await screen.findByText(/BEGIN:VCALENDAR/)).toBeInTheDocument();
    expect(screen.getByText('https://portal.example.com/r/sample')).toBeInTheDocument();
  });
});
