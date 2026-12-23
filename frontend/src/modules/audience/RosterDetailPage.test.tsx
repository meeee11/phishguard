import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { zhCN } from '@/i18n/zh-CN';
import { renderWithProviders } from '@/test/renderWithProviders';
import { RosterDetailPage } from './RosterDetailPage';

const mockAudApi = vi.hoisted(() => ({
  getRoster: vi.fn(),
  listRosterVersionMembers: vi.fn(),
  getRosterVersion: vi.fn(),
  getRosterVersionUsage: vi.fn(),
  listOrgUnits: vi.fn(),
  listPeople: vi.fn(),
  getPerson: vi.fn(),
  diffRosterVersions: vi.fn(),
  createRosterVersion: vi.fn(),
  publishRosterVersion: vi.fn(),
  deleteRosterVersion: vi.fn(),
  addRosterVersionMembers: vi.fn(),
  removeRosterVersionMember: vi.fn(),
  batchRemoveRosterVersionMembers: vi.fn(),
  listOrgUnitMembers: vi.fn(),
  downloadRosterVersionCsv: vi.fn(),
}));

vi.mock('@/api/audience', () => mockAudApi);

const draftVer = {
  id: 'ver-2', roster_id: 'ros-1', version_no: 2, status: 'draft', editable: true,
  note: '2026 Q4 增量名单', member_count: 1, created_at: 1700002000000,
};
const publishedVer = {
  id: 'ver-1', roster_id: 'ros-1', version_no: 1, status: 'published', editable: false,
  note: '初版', member_count: 1, created_at: 1700001000000,
};

const aliceMember = {
  person_id: 'p-1', display_name: 'Alice', address_id: 'a-1', address: 'alice@example.com', status: 'active',
};
const bobPerson = {
  id: 'p-2', display_name: 'Bob', primary_address: 'bob@example.com', org_path: '研发部',
  status: 'active', address_count: 1, addresses: [{ id: 'a-2', address: 'bob@example.com', is_primary: true }],
};
const alicePerson = {
  id: 'p-1', display_name: 'Alice', primary_address: 'alice@example.com', org_path: '安全部',
  status: 'active', address_count: 1, addresses: [{ id: 'a-1', address: 'alice@example.com', is_primary: true }],
};

describe('RosterDetailPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockAudApi.getRoster.mockResolvedValue({
      roster: { id: 'ros-1', name: '全员演练名单', notes: '核心演练受众', created_at: 1700000000000, updated_at: 1700002000000 },
      versions: [draftVer, publishedVer],
    });
    mockAudApi.listRosterVersionMembers.mockResolvedValue({
      data: [aliceMember], total: 1, page: 1, page_size: 25,
    });
    mockAudApi.getRosterVersion.mockResolvedValue({ version: draftVer, members: [aliceMember] });
    mockAudApi.getRosterVersionUsage.mockResolvedValue({ campaigns: [] });
    mockAudApi.listOrgUnits.mockResolvedValue({ units: [] });
    mockAudApi.listPeople.mockResolvedValue({ data: [alicePerson, bobPerson], total: 2, page: 1, page_size: 10 });
    mockAudApi.publishRosterVersion.mockResolvedValue({ ...draftVer, status: 'published', editable: false });
    mockAudApi.addRosterVersionMembers.mockResolvedValue({ added: 1 });
    mockAudApi.removeRosterVersionMember.mockResolvedValue({ deleted: true });
  });

  it('lists versions and members, adds a member, removes a member, and publishes a draft version', async () => {
    const user = userEvent.setup();
    renderWithProviders(<RosterDetailPage />, { initialEntries: ['/targets/rosters/ros-1'], routePath: '/targets/rosters/:id' });

    expect(await screen.findByText('全员演练名单')).toBeInTheDocument();
    expect(screen.getByText('v2')).toBeInTheDocument();
    expect(screen.getByText('v1')).toBeInTheDocument();
    expect(await screen.findByText('alice@example.com')).toBeInTheDocument();

    // Open Add Members modal, pick Bob, submit
    await user.click(screen.getByRole('button', { name: zhCN['roster.detail.addMembers'] }));
    const dialog = await screen.findByRole('dialog');
    expect(await within(dialog).findByText('bob@example.com')).toBeInTheDocument();
    const bobRow = within(dialog).getByText('bob@example.com').closest('tr')!;
    await user.click(within(bobRow).getByRole('checkbox'));
    await user.click(within(dialog).getByRole('button', { name: zhCN['roster.detail.addSelected'].replace('{count}', '1') }));
    await waitFor(() => {
      expect(mockAudApi.addRosterVersionMembers).toHaveBeenCalledWith('ver-2', ['p-2']);
    });

    // Remove Alice with confirmation
    const aliceRow = screen.getByText('alice@example.com').closest('tr')!;
    await user.click(within(aliceRow).getByRole('button', { name: zhCN['common.delete'] }));
    expect(await screen.findByText(zhCN['roster.detail.removeMemberConfirmTitle'])).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: zhCN['common.delete'] }));
    await waitFor(() => {
      expect(mockAudApi.removeRosterVersionMember).toHaveBeenCalledWith('ver-2', 'p-1');
    });

    // Publish draft v2 with confirmation
    await user.click(screen.getByRole('button', { name: zhCN['roster.detail.publishLock'] }));
    expect(await screen.findByText(zhCN['roster.detail.publishConfirmTitle'])).toBeInTheDocument();
    const publishBtns = screen.getAllByRole('button', { name: zhCN['roster.detail.publishLock'] });
    await user.click(publishBtns[publishBtns.length - 1]!);
    await waitFor(() => {
      expect(mockAudApi.publishRosterVersion).toHaveBeenCalledWith('ver-2');
    });
  }, 15_000);
});
