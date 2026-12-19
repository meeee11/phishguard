import { apiBatchIds, apiById, apiDelById, apiIdBody, apiRequest, apiWithBody, downloadEndpointFile, fileFormData } from './client';
import type {
  AssignMembershipRequest, BatchResultResponse, CreateOrgUnitRequest, CreatePersonRequest,
  CreateRosterRequest, CreateRosterVersionRequest, ImportPeopleResponse, MembershipResponse,
  OrgDeletionImpact, OrgRiskTrendPoint, OrgStats, OrgUnitResponse, PaginatedResponse,
  PersonFormSubmissionsResponse, PersonResolveResponse, PersonResponse, PersonRiskProfile,
  PersonRosterRefResponse, RosterDiffResponse, RosterMemberRequest, RosterMemberResponse,
  RosterResponse, RosterVersionDetail, RosterVersionResponse, RosterVersionUsageResponse,
  UpdateOrgUnitRequest, UpdatePersonRequest, UpdateRosterRequest,
} from './generated';

export interface PeopleFilterQuery {
  q?: string; org_unit_id?: string; include_descendants?: boolean; roster_version_id?: string;
  tag?: string; status?: string; unplaced?: boolean; sort_by?: string; sort_dir?: 'asc' | 'desc';
}
export interface ImportSkippedRow { line: number; email?: string; reason: string }
export interface ImportPeopleCsvResponse extends ImportPeopleResponse { skipped: ImportSkippedRow[] }
export interface PersonDetailResponse { person: PersonResponse; memberships: MembershipResponse[] }

const peopleQuery = (f: PeopleFilterQuery) => ({
  q: f.q, org_unit_id: f.org_unit_id, include_descendants: f.include_descendants ? '1' : undefined,
  roster_version_id: f.roster_version_id, tag: f.tag, status: f.status, unplaced: f.unplaced ? '1' : undefined,
});

export const listOrgUnits = (includeStats = true, asOf?: number) =>
  apiRequest<{ units: OrgUnitResponse[]; stats?: OrgStats }>('orgUnitsList', { query: { stats: includeStats ? '1' : undefined, as_of: asOf || undefined } });
export const getOrgUnitRiskTrend = (id: string, limit = 12) =>
  apiRequest<{ points: OrgRiskTrendPoint[] }>('orgUnitsRiskTrend', { params: { id }, query: { limit } });
export const getOrgUnit = apiById<OrgUnitResponse>('orgUnitsGet');
export const createOrgUnit = apiWithBody<OrgUnitResponse, Partial<CreateOrgUnitRequest> & { name: string }>('orgUnitsCreate');
export const updateOrgUnit = apiIdBody<OrgUnitResponse, Partial<UpdateOrgUnitRequest>>('orgUnitsUpdate');
export const moveOrgUnit = (id: string, parentId: string) =>
  apiRequest<OrgUnitResponse>('orgUnitsMove', { params: { id }, body: { parent_id: parentId } });
export const deleteOrgUnit = (id: string, purgeHistory = false) =>
  apiRequest<void>('orgUnitsDelete', { params: { id }, query: purgeHistory ? { purge_history: '1' } : undefined, responseType: 'void' });
export const getOrgUnitDeletionImpact = apiById<OrgDeletionImpact>('orgUnitsDeletionImpact');
export const listOrgUnitMembers = (id: string, page = 1, pageSize = 20, q = '', includeDescendants = true) =>
  apiRequest<PaginatedResponse<PersonResponse>>('orgUnitsMembers', {
    params: { id }, query: { page, page_size: pageSize, q, include_descendants: includeDescendants ? '1' : '0' },
  });
export const listOrgUnitMemberships = (
  id: string,
  opts: { q?: string; includeDescendants?: boolean; includeEnded?: boolean; asOf?: number; page?: number; pageSize?: number } = {},
) => apiRequest<PaginatedResponse<MembershipResponse>>('orgUnitsMembershipsList', {
  params: { id },
  query: {
    page: opts.page ?? 1, page_size: opts.pageSize ?? 20, q: opts.q,
    include_descendants: opts.includeDescendants ? '1' : '0',
    include_ended: opts.includeEnded ? '1' : '0', as_of: opts.asOf || undefined,
  },
});
export const batchEndOrgUnitMemberships = (id: string, ids: string[]) =>
  apiRequest<BatchResultResponse>('orgUnitsMembershipsBatchEnd', { params: { id }, body: { ids } });
export const assignOrgUnitMembership = (id: string, body: Partial<AssignMembershipRequest> & { person_id: string }) =>
  apiRequest<MembershipResponse>('orgUnitsMembershipsAssign', { params: { id }, body: { ...body, org_unit_id: id } });
export const endOrgUnitMembership = (id: string, mid: string) =>
  apiRequest<void>('orgUnitsMembershipEnd', { params: { id, mid }, responseType: 'void' });
export const promoteOrgUnitMembership = (id: string, mid: string) =>
  apiRequest<void>('orgUnitsMembershipPromote', { params: { id, mid }, responseType: 'void' });

export const listPeople = (page = 1, pageSize = 20, filter: PeopleFilterQuery = {}) =>
  apiRequest<PaginatedResponse<PersonResponse>>('personsList', {
    query: { page, page_size: pageSize, ...peopleQuery(filter), sort_by: filter.sort_by, sort_dir: filter.sort_dir },
  });
export const batchDeletePeople = apiBatchIds<BatchResultResponse>('personsBatchDelete');
export const resolvePeopleByAddresses = (addresses: string[]) =>
  apiRequest<PersonResolveResponse>('personsResolve', { body: { addresses } });
export const getPerson = apiById<PersonDetailResponse>('personsGet');
export const createPerson = apiWithBody<PersonDetailResponse, Partial<CreatePersonRequest>>('personsCreate');
export const updatePerson = apiIdBody<PersonDetailResponse, Partial<UpdatePersonRequest>>('personsUpdate');
export const deletePerson = apiDelById('personsDelete');
export const listPeopleFacets = (filter: PeopleFilterQuery = {}) =>
  apiRequest<{ tags: string[]; unplaced: number }>('personsFacets', {
    query: {
      q: filter.q, org_unit_id: filter.org_unit_id,
      include_descendants: filter.include_descendants === false ? '0' : undefined,
      roster_version_id: filter.roster_version_id, status: filter.status, unplaced: filter.unplaced ? '1' : undefined,
    },
  });
export const getPersonRisk = apiById<PersonRiskProfile>('personsRisk');
export const listPersonSubmissions = (id: string, page = 1, pageSize = 10) =>
  apiRequest<PersonFormSubmissionsResponse>('personsSubmissions', { params: { id }, query: { page, page_size: pageSize } });
export const listPersonRosters = apiById<{ rosters: PersonRosterRefResponse[] }>('personsRosters');
export const listPersonMemberships = (id: string, includeEnded = true) =>
  apiRequest<{ memberships: MembershipResponse[] }>('personsMembershipsList', { params: { id }, query: includeEnded ? { include_ended: '1' } : undefined });
export const assignPersonMembership = (id: string, body: Partial<AssignMembershipRequest> & { org_unit_id: string }) =>
  apiRequest<MembershipResponse>('personsMembershipsAssign', { params: { id }, body: { ...body, person_id: id } });
export function importPeopleCsv(
  file: File,
  opts: { rosterName?: string; rosterId?: string; note?: string; placementMode?: 'move' | 'add'; commandId?: string } = {},
) {
  const formData = fileFormData(file);
  if (opts.rosterName) formData.append('roster_name', opts.rosterName);
  if (opts.rosterId) formData.append('roster_id', opts.rosterId);
  if (opts.note) formData.append('note', opts.note);
  if (opts.placementMode) formData.append('placement_mode', opts.placementMode);
  return apiRequest<ImportPeopleCsvResponse>('personsImportCsv', { formData, query: opts.commandId ? { command_id: opts.commandId } : undefined });
}

export const listRosters = (page = 1, pageSize = 20, q = '', orgUnitId = '') =>
  apiRequest<PaginatedResponse<RosterResponse>>('rostersList', { query: { page, page_size: pageSize, q, org_unit_id: orgUnitId } });
export const getRoster = apiById<{ roster: RosterResponse; versions: RosterVersionResponse[] }>('rostersGet');
export const createRoster = apiWithBody<RosterResponse, CreateRosterRequest>('rostersCreate');
export const updateRoster = apiIdBody<RosterResponse, UpdateRosterRequest>('rostersUpdate');
export const deleteRoster = apiDelById('rostersDelete');
export const batchDeleteRosters = apiBatchIds<BatchResultResponse>('rostersBatchDelete');
export const createRosterVersion = apiIdBody<RosterVersionResponse, CreateRosterVersionRequest>('rosterVersionsCreate');
export const getRosterVersion = (vid: string) => apiRequest<RosterVersionDetail>('rosterVersionGet', { params: { vid } });
export const listRosterVersionMembers = (vid: string, page = 1, pageSize = 25, q = '') =>
  apiRequest<PaginatedResponse<RosterMemberResponse>>('rosterVersionMembersList', { params: { vid }, query: { page, page_size: pageSize, q } });
export const getRosterVersionUsage = (vid: string) => apiRequest<RosterVersionUsageResponse>('rosterVersionUsage', { params: { vid } });
export const publishRosterVersion = (vid: string) => apiRequest<RosterVersionResponse>('rosterVersionPublish', { params: { vid } });
export const deleteRosterVersion = (vid: string) => apiRequest<void>('rosterVersionDelete', { params: { vid }, responseType: 'void' });
export const addRosterVersionMembers = (vid: string, personIds: string[], members?: RosterMemberRequest[]) =>
  apiRequest<{ added: number }>('rosterVersionAddMembers', { params: { vid }, body: members?.length ? { members } : { person_ids: personIds } });
export const batchRemoveRosterVersionMembers = (vid: string, personIds: string[]) =>
  apiRequest<BatchResultResponse>('rosterVersionBatchRemoveMembers', { params: { vid }, body: { person_ids: personIds } });
export const removeRosterVersionMember = (vid: string, pid: string) =>
  apiRequest<void>('rosterVersionRemoveMember', { params: { vid, pid }, responseType: 'void' });
export const diffRosterVersions = (fromVid: string, toVid: string) =>
  apiRequest<RosterDiffResponse>('rosterVersionsDiff', { query: { from: fromVid, to: toVid } });
export const downloadPeopleCsv = (filter: PeopleFilterQuery = {}) =>
  downloadEndpointFile('personsExport', { query: peopleQuery(filter), fallbackFilename: 'people.csv' });
export const downloadRosterVersionCsv = (vid: string) =>
  downloadEndpointFile('rosterVersionExport', { params: { vid }, fallbackFilename: `roster-${vid}.csv` });
