import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { ConfirmProvider } from '@/design-system';
import { I18nProvider } from '@/i18n';
import { BuilderPayloadsTab } from './BuilderPayloadsTab';

const mocks = vi.hoisted(() => ({
  listIssuedPayloads: vi.fn(),
  getPayloadEvidence: vi.fn(),
  pinEvidence: vi.fn(),
  revokeBeaconPayload: vi.fn(),
}));

vi.mock('@/api/builder', async importOriginal => {
  const actual = await importOriginal<typeof import('@/api/builder')>();
  return { ...actual, listIssuedPayloads: mocks.listIssuedPayloads };
});

vi.mock('@/api/beacon', async importOriginal => {
  const actual = await importOriginal<typeof import('@/api/beacon')>();
  return {
    ...actual,
    getPayloadEvidence: mocks.getPayloadEvidence,
    pinEvidence: mocks.pinEvidence,
    revokeBeaconPayload: mocks.revokeBeaconPayload,
  };
});

describe('BuilderPayloadsTab', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mocks.listIssuedPayloads.mockResolvedValue({
      data: [{
        payload_id: 'fedcba9876543210fedcba9876543210',
        build_id: 'b1',
        recipe_id: 'rec-1',
        campaign_id: 'camp-1',
        target_id: 't-1',
        target_label: 'bob@corp.test',
        source: 'manual',
        key_id: 'k-active-1',
        output_kind: 'zip',
        artifact_filename: 'invoice.zip',
        artifact_sha256: 'abc123',
        artifact_password: 'S3cr3t-Zip#99',
        status: 'active',
        created_at: Date.now() - 60_000,
      }],
      total: 1,
      page: 1,
      page_size: 20,
    });
    mocks.getPayloadEvidence.mockResolvedValue({
      payload_id: 'fedcba9876543210fedcba9876543210',
      observations: [{
        id: 'obs-1', run_id: 'run-1', payload_id: 'fedcba9876543210fedcba9876543210', host_id: 'h-1',
        instance: 'os', module_type: 'system.os', schema_version: 4,
        data_json: '{"os_version":"Windows 11","os_build":"22631.3880"}',
        captured_at: Date.now(), created_at: Date.now(),
      }],
      evidence: [{
        id: 'ev-9', payload_id: 'fedcba9876543210fedcba9876543210', run_id: 'run-1', host_id: 'h-1',
        category: 'screenshots', name: 'desk.jpg', storage_name: 'desk.jpg',
        content_type: 'image/jpeg', size_bytes: 12345, sha256: 'deadbeef12345678',
        pinned: false, received_at: Date.now(), created_at: Date.now(),
      }],
      runs: [{
        id: 'run-1', payload_id: 'fedcba9876543210fedcba9876543210', listener_id: 'lis-1', host_id: 'h-1',
        session_id: 'sess-9988', source_ip: '198.51.100.7', client_version: 'v4',
        started_at: Date.now() - 20_000, received_at: Date.now(), created_at: Date.now(),
      }],
    });
    mocks.pinEvidence.mockResolvedValue({ id: 'ev-9', pinned: true });
    mocks.revokeBeaconPayload.mockResolvedValue({ status: 'revoked' });
  });

  it('opens payload telemetry drawer and displays observations, evidence, and runs', async () => {
    const user = userEvent.setup();
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <I18nProvider>
        <ConfirmProvider>
          <QueryClientProvider client={qc}>
            <BuilderPayloadsTab onError={vi.fn()} />
          </QueryClientProvider>
        </ConfirmProvider>
      </I18nProvider>,
    );

    expect(await screen.findByText('invoice.zip')).toBeInTheDocument();
    expect(screen.queryByText('S3cr3t-Zip#99')).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '显示密码' }));
    expect(screen.getByText('S3cr3t-Zip#99')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '隐藏密码' }));
    expect(screen.queryByText('S3cr3t-Zip#99')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '遥测' }));

    expect(mocks.getPayloadEvidence).toHaveBeenCalledWith('fedcba9876543210fedcba9876543210');
    expect(await screen.findByText('22631.3880')).toBeInTheDocument();
    // Telemetry Sheet header also allows revealing the ZIP password.
    const showBtns = screen.getAllByRole('button', { name: '显示密码' });
    await user.click(showBtns[showBtns.length - 1]!);
    expect(screen.getAllByText('S3cr3t-Zip#99').length).toBeGreaterThanOrEqual(1);

    await user.click(screen.getByRole('radio', { name: /截图/ }));
    expect(await screen.findByAltText('desk.jpg')).toBeInTheDocument();

    await user.click(screen.getByRole('radio', { name: /执行会话/ }));
    expect(await screen.findByText(/sess-9988/)).toBeInTheDocument();
    expect(screen.getByText('客户端 v4')).toBeInTheDocument();
  });
});
