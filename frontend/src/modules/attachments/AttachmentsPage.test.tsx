import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';
import { renderWithProviders } from '@/test/renderWithProviders';
import { AttachmentsPage } from './AttachmentsPage';

const mockApi = vi.hoisted(() => ({
  listAttachments: vi.fn(),
  uploadAttachment: vi.fn(),
  deleteAttachment: vi.fn(),
  batchDeleteAttachments: vi.fn(),
  downloadAttachmentFile: vi.fn(),
  fetchAttachmentBlob: vi.fn(),
}));
const mockToast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() }));

vi.mock('@/api/content', async importOriginal => {
  const actual = await importOriginal<typeof import('@/api/content')>();
  return { ...actual, ...mockApi };
});
vi.mock('sonner', () => ({ toast: mockToast }));

const PDF_ITEM = {
  id: 'att-pdf-1',
  name: 'VPN_Guide.pdf',
  content_type: 'application/pdf',
  size_bytes: 40960,
  sha256: '11223344556677889900aabbccddeeff',
  created_at: 1700000000000,
};

const IMG_ITEM = {
  id: 'att-img-1',
  name: 'corp-logo.png',
  content_type: 'image/png',
  size_bytes: 8192,
  sha256: 'abcdef1234567890abcdef1234567890',
  created_at: 1700000001000,
};

describe('AttachmentsPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    window.localStorage.clear();
    mockApi.listAttachments.mockResolvedValue({
      data: [PDF_ITEM, IMG_ITEM],
      total: 2,
      page: 1,
      page_size: 20,
    });
    mockApi.downloadAttachmentFile.mockResolvedValue(undefined);
    mockApi.fetchAttachmentBlob.mockResolvedValue(new Blob(['%PDF-1.7'], { type: 'application/pdf' }));
    if (typeof URL.createObjectURL !== 'function') {
      Object.defineProperty(URL, 'createObjectURL', { writable: true, value: vi.fn(() => 'blob:mock-url') });
    } else {
      vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:mock-url');
    }
    if (typeof URL.revokeObjectURL !== 'function') {
      Object.defineProperty(URL, 'revokeObjectURL', { writable: true, value: vi.fn() });
    } else {
      vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
    }
  });

  it('lists static attachments, previews a PDF, and triggers download', async () => {
    renderWithProviders(<AttachmentsPage />, { initialEntries: ['/attachments'] });

    expect(await screen.findByText('VPN_Guide.pdf')).toBeInTheDocument();
    expect(screen.getByText('corp-logo.png')).toBeInTheDocument();
    expect(screen.getByText('PDF')).toBeInTheDocument();
    expect(screen.getByText('PNG')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '新建追踪文档' })).not.toBeInTheDocument();

    const previewButtons = screen.getAllByRole('button', { name: '预览' });
    fireEvent.click(previewButtons[0]!);
    await waitFor(() => expect(mockApi.fetchAttachmentBlob).toHaveBeenCalledWith('att-pdf-1'));

    // Next/prev navigation inside preview modal moves to the image attachment
    fireEvent.click(await screen.findByRole('button', { name: '下一个' }));
    await waitFor(() => expect(mockApi.fetchAttachmentBlob).toHaveBeenCalledWith('att-img-1'));

    fireEvent.click(screen.getAllByRole('button', { name: '关闭' })[0]!);

    // Category filter narrows list to images only
    fireEvent.click(screen.getByRole('radio', { name: '图片' }));
    expect(screen.queryByText('VPN_Guide.pdf')).not.toBeInTheDocument();
    expect(screen.getByText('corp-logo.png')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('radio', { name: '全部' }));

    const downloadButtons = screen.getAllByRole('button', { name: '下载' });
    fireEvent.click(downloadButtons[0]!);
    expect(mockApi.downloadAttachmentFile).toHaveBeenCalledWith('att-pdf-1', 'VPN_Guide.pdf');
  });
});
