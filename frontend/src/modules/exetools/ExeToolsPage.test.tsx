import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderWithProviders } from '@/test/renderWithProviders';
import { ExeToolsPage } from './ExeToolsPage';

vi.mock('@/design-system/CodeEditorInner', () => ({ default: () => <textarea aria-label="cpp-editor-stub" onChange={() => undefined} /> }));
vi.mock('@/api/exetools', () => ({
  checkMingw: vi.fn(), listCodeTemplates: vi.fn(), getCodeTemplate: vi.fn(), createCodeTemplate: vi.fn(),
  updateCodeTemplate: vi.fn(), deleteCodeTemplate: vi.fn(), generateCode: vi.fn(), getDefaultTemplate: vi.fn(),
  listPostProcessSteps: vi.fn(), listProfiles: vi.fn(), createProfile: vi.fn(), updateProfile: vi.fn(),
  deleteProfile: vi.fn(), listBuildAudits: vi.fn(), generateExe: vi.fn(), checkConnectivity: vi.fn(),
  stripStepKeys: vi.fn((steps: unknown[]) => steps), buildCompileFormData: vi.fn(() => new FormData()),
}));
vi.mock('@/api/beacon', () => ({ listListeners: vi.fn(), revokeBeaconPayload: vi.fn() }));
vi.mock('@/api/content', () => ({ listAttachments: vi.fn() }));
vi.mock('@/api/system', () => ({ listLlmConfigs: vi.fn() }));
vi.mock('@/api/client', async importOriginal => ({ ...(await importOriginal<typeof import('@/api/client')>()), triggerBlobDownload: vi.fn() }));

import { checkMingw, generateExe, getCodeTemplate, listBuildAudits, listCodeTemplates, listPostProcessSteps, listProfiles, updateCodeTemplate } from '@/api/exetools';
import { listListeners } from '@/api/beacon';
import { triggerBlobDownload } from '@/api/client';
import { listAttachments } from '@/api/content';
import { listLlmConfigs } from '@/api/system';

const TEMPLATE = {
  id: 'tpl-1', name: 'default-beacon', description: 'desc',
  code: 'int main() { connect("{{SERVER_IP}}", {{SERVER_PORT}}, "{{PAYLOAD_ID}}", "{{TARGET_LABEL}}"); }',
  server_ip: '10.0.0.8', server_port: 8443, output_name: '', post_process: '[]', post_process_profile_id: '',
  created_at: 1_700_000_000_000, updated_at: 1_700_000_000_000,
};
const TEMPLATE_2 = { ...TEMPLATE, id: 'tpl-2', name: 'hardened-beacon', server_ip: '10.0.0.9' };
const EMPTY_PAGE = { data: [], total: 0, page: 1, page_size: 20 };

describe('ExeToolsPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(checkMingw).mockResolvedValue({ ok: true, error: '', compiler: 'x86_64-w64-mingw32-g++' });
    vi.mocked(listCodeTemplates).mockResolvedValue({ data: [TEMPLATE, TEMPLATE_2], total: 2, page: 1, page_size: 50 });
    vi.mocked(getCodeTemplate).mockImplementation(id => Promise.resolve(id === 'tpl-2' ? TEMPLATE_2 : TEMPLATE));
    vi.mocked(listPostProcessSteps).mockResolvedValue({ steps: [] });
    [listProfiles, listBuildAudits, listListeners, listAttachments, listLlmConfigs].forEach(fn => vi.mocked(fn).mockResolvedValue(EMPTY_PAGE));
  });
  afterEach(() => vi.restoreAllMocks());

  it('renders workbench, edits TCP port as numeric text, and replays cached build blob', async () => {
    const user = userEvent.setup();
    const blob = new Blob(['MZ'], { type: 'application/octet-stream' });
    vi.mocked(updateCodeTemplate).mockResolvedValue({ ...TEMPLATE, server_port: 9090 });
    vi.mocked(generateExe).mockResolvedValue({ blob, filename: 'beacon.exe' });
    renderWithProviders(<ExeToolsPage />, { routePath: '/exetools', initialEntries: ['/exetools'] });
    expect(await screen.findByText('MinGW 就绪')).toBeInTheDocument();
    expect(await screen.findByDisplayValue('10.0.0.8')).toBeInTheDocument();
    const port = await screen.findByDisplayValue<HTMLInputElement>('8443');
    expect(port.type).toBe('text');
    expect(port.inputMode).toBe('numeric');
    await user.clear(port);
    expect(port.value).toBe('');
    await user.type(port, '9090abc');
    expect(port.value).toBe('9090');
    await user.click(screen.getAllByRole('button', { name: '编译并下载' })[0]!);
    await waitFor(() => expect(generateExe).toHaveBeenCalledTimes(1));
    await user.click(await screen.findByRole('button', { name: '下载上次产物' }));
    expect(generateExe).toHaveBeenCalledTimes(1);
    expect(triggerBlobDownload).toHaveBeenCalledTimes(2);
  });

  it('switches tabs with dirty-state guard and forwards history filters', async () => {
    const user = userEvent.setup();
    renderWithProviders(<ExeToolsPage />, { routePath: '/exetools', initialEntries: ['/exetools?tab=templates&template=tpl-2'] });
    await user.type(await screen.findByDisplayValue('hardened-beacon'), '-v2');
    await user.click(screen.getByRole('tab', { name: /PE 工具箱/ }));
    await user.click(await screen.findByRole('button', { name: '放弃修改并切换' }));
    expect(await screen.findByRole('tab', { name: /PE 工具箱/, selected: true })).toBeInTheDocument();
    await user.click(screen.getByRole('tab', { name: /编译历史/ }));
    await user.click(await screen.findByRole('radio', { name: /失败/ }));
    await waitFor(() => expect(listBuildAudits).toHaveBeenCalledWith(1, 20, '', 'failure', ''));
  });
});
