import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { zhCN } from '@/i18n/zh-CN';
import { renderWithProviders } from '@/test/renderWithProviders';
import { RosterDetailPage } from './RosterDetailPage';

const mockAudApi = vi.hoisted(() => ({
  getRoster: vi.fn(),
  listRosterMembers: vi.fn(),
  getRosterUsage: vi.fn(),
  listOrgUnits: vi.fn(),
  listPeople: vi.fn(),
  getPerson: vi.fn(),
  addRosterMembers: vi.fn(),
  removeRosterMember: vi.fn(),
  batchRemoveRosterMembers: vi.fn(),
  listOrgUnitMembers: vi.fn(),
  downloadRosterCsv: vi.fn(),
}));

vi.mock('@/api/audience', () => mockAudApi);

const rosterData = {
  id: 'ros-1', org_unit_id: '', org_unit_name: '', name: '全员演练名单',
  notes: '核心演练受众', member_count: 1, usage_count: 0,
  created_at: 1700000000000, updated_at: 1700002000000,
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
    mockAudApi.getRoster.mockResolvedValue(rosterData);
    mockAudApi.listRosterMembers.mockResolvedValue({
      data: [aliceMember], total: 1, page: 1, page_size: 25,
    });
    mockAudApi.getRosterUsage.mockResolvedValue({ roster: rosterData, campaigns: [] });
    mockAudApi.listOrgUnits.mockResolvedValue({ units: [] });
    mockAudApi.listPeople.mockResolvedValue({ data: [alicePerson, bobPerson], total: 2, page: 1, page_size: 10 });
    mockAudApi.addRosterMembers.mockResolvedValue({ added: 1 });
    mockAudApi.removeRosterMember.mockResolvedValue(undefined);
  });

  it('lists roster members, adds a member, and removes a member', async () => {
    const user = userEvent.setup();
    renderWithProviders(<RosterDetailPage />, { initialEntries: ['/rosters/ros-1'], routePath: '/rosters/:id' });

    expect(await screen.findByText('全员演练名单')).toBeInTheDocument();
    expect(await screen.findByText('alice@example.com')).toBeInTheDocument();

    // Open Add Members modal, pick Bob, submit
    await user.click(screen.getByRole('button', { name: zhCN['roster.detail.addMembers'] }));
    const dialog = await screen.findByRole('dialog');
    expect(await within(dialog).findByText('bob@example.com')).toBeInTheDocument();
    const bobRow = within(dialog).getByText('bob@example.com').closest('tr')!;
    await user.click(within(bobRow).getByRole('checkbox'));
    await user.click(within(dialog).getByRole('button', { name: zhCN['roster.detail.addSelected'].replace('{count}', '1') }));
    await waitFor(() => {
      expect(mockAudApi.addRosterMembers).toHaveBeenCalledWith('ros-1', ['p-2']);
    });

    // Remove Alice with confirmation
    const aliceRow = screen.getByText('alice@example.com').closest('tr')!;
    await user.click(within(aliceRow).getByRole('button', { name: zhCN['common.delete'] }));
    expect(await screen.findByText(zhCN['roster.detail.removeMemberConfirmTitle'])).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: zhCN['common.delete'] }));
    await waitFor(() => {
      expect(mockAudApi.removeRosterMember).toHaveBeenCalledWith('ros-1', 'p-1');
    });
  }, 15_000);
});
