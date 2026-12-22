import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { renderWithProviders } from '@/test/renderWithProviders';
import { AudiencePage } from './AudiencePage';

vi.mock('@/api/audience', () => ({
  listOrgUnits: vi.fn(), createOrgUnit: vi.fn(), updateOrgUnit: vi.fn(), moveOrgUnit: vi.fn(),
  deleteOrgUnit: vi.fn(), getOrgUnitDeletionImpact: vi.fn(), listPeople: vi.fn(), getPerson: vi.fn(),
  listPeopleFacets: vi.fn(), createPerson: vi.fn(), updatePerson: vi.fn(), deletePerson: vi.fn(),
  batchDeletePeople: vi.fn(), resolvePeopleByAddresses: vi.fn(), getPersonRisk: vi.fn(),
  listPersonSubmissions: vi.fn(), listPersonMemberships: vi.fn(), assignPersonMembership: vi.fn(),
  endOrgUnitMembership: vi.fn(), promoteOrgUnitMembership: vi.fn(), listPersonRosters: vi.fn(),
  importPeopleCsv: vi.fn(), downloadPeopleCsv: vi.fn(), listRosters: vi.fn(), getRoster: vi.fn(),
  createRoster: vi.fn(), updateRoster: vi.fn(), deleteRoster: vi.fn(), batchDeleteRosters: vi.fn(),
  addRosterVersionMembers: vi.fn(),
}));

import { listOrgUnits, listPeople, listPeopleFacets, listRosters, updateRoster } from '@/api/audience';

const TS = 1700000000000;
const ROSTER = {
  id: 'r-1', name: 'Q4 Core Targets', org_unit_id: 'u-root', org_unit_name: 'HQ',
  notes: 'Initial scope', latest_version_no: 2, version_count: 2, created_at: TS, updated_at: TS,
};

describe('AudiencePage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(listOrgUnits).mockResolvedValue({
      units: [
        { id: 'u-root', name: 'HQ', kind: 'company', parent_id: '', path: '/u-root', name_path: 'HQ', depth: 0, code: '', industry: '', notes: '', child_count: 1, member_count: 5, created_at: TS, updated_at: TS },
        { id: 'u-eng', name: 'Engineering', kind: 'department', parent_id: 'u-root', path: '/u-root/u-eng', name_path: 'HQ / Engineering', depth: 1, code: '', industry: '', notes: '', child_count: 0, member_count: 3, created_at: TS, updated_at: TS },
      ],
      stats: { units: 2, companies: 1, departments: 1, people_assigned: 5, rosters: 1, new_units_month: 2, new_people_month: 5, new_rosters_month: 1 },
    });
    vi.mocked(listPeople).mockResolvedValue({
      data: [{ id: 'p-1', display_name: 'Alice Chen', status: 'active', notes: '', addresses: [], address_count: 1, placement_count: 1, primary_address: 'alice@example.com', org_unit_id: 'u-eng', org_path: 'HQ / Engineering', tags: [], created_at: TS, updated_at: TS }],
      total: 1, page: 1, page_size: 20,
    });
    vi.mocked(listPeopleFacets).mockResolvedValue({ tags: [], unplaced: 0 });
    vi.mocked(listRosters).mockResolvedValue({ data: [ROSTER], total: 1, page: 1, page_size: 20 });
    vi.mocked(updateRoster).mockResolvedValue({ ...ROSTER, name: 'Q4 Updated' });
  });

  it('renders org tree, switches tabs, and triggers primary interactions', async () => {
    const user = userEvent.setup();
    renderWithProviders(<AudiencePage defaultTab="org" />, { initialEntries: ['/targets?tab=org'] });

    expect(await screen.findByText('Engineering')).toBeInTheDocument();
    const moveBtns = screen.getAllByTitle('移动节点');
    expect(moveBtns).toHaveLength(1);
    await user.click(moveBtns[0]!);
    expect(await screen.findByText('移动组织节点')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '取消' }));

    await user.click(screen.getByRole('tab', { name: /人员库/ }));
    expect(await screen.findByText('Alice Chen')).toBeInTheDocument();
    await user.click(screen.getByRole('combobox', { name: '全部状态' }));
    await user.click(await screen.findByRole('option', { name: '离职 / 停用' }));
    await waitFor(() => expect(listPeople).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({ status: 'disabled' })));

    await user.click(screen.getByRole('tab', { name: /名单版本/ }));
    expect(await screen.findByText('Q4 Core Targets')).toBeInTheDocument();
    await user.click(screen.getByTitle('编辑'));
    const input = await screen.findByDisplayValue('Q4 Core Targets');
    await user.clear(input);
    await user.type(input, 'Q4 Updated');
    await user.click(screen.getByRole('button', { name: '保存' }));
    await waitFor(() => expect(updateRoster).toHaveBeenCalledWith('r-1', { name: 'Q4 Updated', org_unit_id: 'u-root', notes: 'Initial scope' }));
  });
});
