import { lazy, Suspense, useCallback, useMemo, useState, type ComponentType } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { Building2, FolderTree, ListChecks, Plus, Upload, Users } from 'lucide-react';
import { listOrgUnits } from '@/api/audience';
import { getErrorMessage } from '@/api/client';
import type { OrgUnitResponse, PersonResponse, RosterResponse } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Button, PageContainer, PageHeader, PageTabs, Skeleton, StatCard } from '@/design-system';
import { useT } from '@/i18n';
import { formatNumber } from '@/lib/format';
import { parseEndOfDayMs, sortOrgUnitsHierarchy } from './audienceUtils';

const loadOrgTreeTab = () => import('./OrgTreeTab');
const loadPeopleTab = () => import('./PeopleTab');
const loadRostersTab = () => import('./RostersTab');
const loadPersonModals = () => import('./PersonModals');
const lazyMod = <P,>(load: () => Promise<ComponentType<P>>) => lazy(() => load().then(c => ({ default: c })));

const OrgTreeTab = lazyMod(() => loadOrgTreeTab().then(m => m.OrgTreeTab));
const OrgUnitFormModal = lazyMod(() => loadOrgTreeTab().then(m => m.OrgUnitFormModal));
const MoveOrgUnitModal = lazyMod(() => loadOrgTreeTab().then(m => m.MoveOrgUnitModal));
const PeopleTab = lazyMod(() => loadPeopleTab().then(m => m.PeopleTab));
const PersonFormModal = lazyMod(() => loadPersonModals().then(m => m.PersonFormModal));
const CsvImportModal = lazyMod(() => loadPersonModals().then(m => m.CsvImportModal));
const PersonRiskSheet = lazyMod(() => loadPersonModals().then(m => m.PersonRiskSheet));
const RostersTab = lazyMod(() => loadRostersTab().then(m => m.RostersTab));
const RosterFormModal = lazyMod(() => loadRostersTab().then(m => m.RosterFormModal));

type AudienceTab = 'org' | 'people' | 'rosters';

export function AudiencePage({ defaultTab = 'org' }: { defaultTab?: AudienceTab }) {
  const { t } = useT();
  const [searchParams, setSearchParams] = useSearchParams();
  const rawTab = searchParams.get('tab') ?? '';
  const tab = (['org', 'people', 'rosters'].includes(rawTab) ? rawTab : defaultTab) as AudienceTab;

  const setTab = (next: string) => {
    const sp = new URLSearchParams(searchParams);
    sp.set('tab', next);
    setSearchParams(sp, { replace: true });
  };

  const [orgAsOfDate, setOrgAsOfDate] = useState('');
  const [orgModal, setOrgModal] = useState<{ open: boolean; editing: OrgUnitResponse | null; parentId: string }>({
    open: false, editing: null, parentId: '',
  });
  const [movingUnit, setMovingUnit] = useState<OrgUnitResponse | null>(null);
  const [peopleTotal, setPeopleTotal] = useState<number | undefined>(undefined);
  const [personModal, setPersonModal] = useState<{ open: boolean; editing: PersonResponse | null }>({ open: false, editing: null });
  const [csvOpen, setCsvOpen] = useState(false);
  const [riskPerson, setRiskPerson] = useState<PersonResponse | null>(null);
  const [rosterModal, setRosterModal] = useState<{ open: boolean; editing: RosterResponse | null }>({ open: false, editing: null });

  const orgAsOfMs = useMemo(() => parseEndOfDayMs(orgAsOfDate), [orgAsOfDate]);
  const orgQuery = useQuery({
    queryKey: queryKeys.orgUnits.withStats(orgAsOfMs),
    queryFn: () => listOrgUnits(true, orgAsOfMs),
    placeholderData: prev => prev,
  });

  const stats = orgQuery.data?.stats;
  const orderedUnits = useMemo(() => sortOrgUnitsHierarchy(orgQuery.data?.units ?? []), [orgQuery.data?.units]);

  const openCreateUnit = useCallback((parent?: OrgUnitResponse) => setOrgModal({ open: true, editing: null, parentId: parent?.id ?? '' }), []);
  const openEditUnit = useCallback((unit: OrgUnitResponse) => setOrgModal({ open: true, editing: unit, parentId: unit.parent_id }), []);
  const openPersonModal = useCallback((p?: PersonResponse) => setPersonModal({ open: true, editing: p ?? null }), []);
  const openRosterModal = useCallback((r?: RosterResponse) => setRosterModal({ open: true, editing: r ?? null }), []);

  const statCards = stats && [
    { label: t('audience.stat.units'), value: formatNumber(stats.units), sub: t('audience.stat.unitsSub', { companies: stats.companies, departments: stats.departments }), icon: <Building2 className="h-4 w-4" />, tone: 'brand' as const },
    { label: t('audience.stat.people'), value: formatNumber(stats.people_assigned), sub: t('audience.stat.peopleSub', { count: stats.new_people_month }), icon: <Users className="h-4 w-4" />, tone: 'info' as const },
    { label: t('audience.stat.rosters'), value: formatNumber(stats.rosters), sub: t('audience.stat.rostersSub', { count: stats.new_rosters_month }), icon: <ListChecks className="h-4 w-4" />, tone: 'warning' as const },
    { label: t('audience.stat.newUnits'), value: formatNumber(stats.new_units_month), sub: t('audience.stat.newUnitsSub'), icon: <FolderTree className="h-4 w-4" />, tone: 'success' as const },
  ];

  return (
    <PageContainer>
      <PageHeader
        title={t('audience.title')}
        description={t('audience.subtitle')}
        actions={
          tab === 'org' ? (
            <Button variant="primary" size="sm" onClick={() => openCreateUnit()}><Plus className="h-3.5 w-3.5" />{t('audience.org.newUnit')}</Button>
          ) : tab === 'people' ? (
            <>
              <Button variant="secondary" size="sm" onClick={() => setCsvOpen(true)}><Upload className="h-3.5 w-3.5" />{t('audience.people.importCsv')}</Button>
              <Button variant="primary" size="sm" onClick={() => openPersonModal()}><Plus className="h-3.5 w-3.5" />{t('audience.people.new')}</Button>
            </>
          ) : (
            <Button variant="primary" size="sm" onClick={() => openRosterModal()}><Plus className="h-3.5 w-3.5" />{t('audience.rosters.new')}</Button>
          )
        }
      />

      {orgQuery.isError && (
        <Alert tone="danger" className="mb-6" title={t('common.loadFailed')} action={<Button size="xs" variant="secondary" onClick={() => void orgQuery.refetch()}>{t('common.retry')}</Button>}>
          {getErrorMessage(orgQuery.error)}
        </Alert>
      )}

      {orgQuery.isLoading ? (
        <div className="animate-delayed-reveal mb-6 grid gap-4 @xl/page:grid-cols-2 @4xl/page:grid-cols-4">
          {Array.from({ length: 4 }, (_, i) => <Skeleton key={i} className="h-[98px] rounded-xl" />)}
        </div>
      ) : statCards ? (
        <div className="mb-6 grid gap-4 @xl/page:grid-cols-2 @4xl/page:grid-cols-4">
          {statCards.map(card => <StatCard key={card.label} {...card} />)}
        </div>
      ) : null}

      <PageTabs
        value={tab}
        onValueChange={setTab}
        className="mb-6"
        items={[
          { value: 'org', label: t('audience.tab.org'), count: stats?.units, onPrefetch: () => { void loadOrgTreeTab(); } },
          { value: 'people', label: t('audience.tab.people'), count: peopleTotal, onPrefetch: () => { void loadPeopleTab(); } },
          { value: 'rosters', label: t('audience.tab.rosters'), count: stats?.rosters, onPrefetch: () => { void loadRostersTab(); } },
        ]}
      />

      <Suspense fallback={<Skeleton className="animate-delayed-reveal h-64 w-full rounded-xl" />}>
        {tab === 'org' && (
          <OrgTreeTab
            orderedUnits={orderedUnits} asOfDate={orgAsOfDate} onAsOfDateChange={setOrgAsOfDate}
            onCreateUnit={openCreateUnit} onEditUnit={openEditUnit} onMoveUnit={setMovingUnit}
          />
        )}
        {tab === 'people' && (
          <PeopleTab
            initialQuery={searchParams.get('q')} orderedUnits={orderedUnits}
            onEditPerson={openPersonModal} onInspectRisk={setRiskPerson} onTotalChange={setPeopleTotal}
          />
        )}
        {tab === 'rosters' && <RostersTab onEditRoster={openRosterModal} />}
      </Suspense>

      <Suspense fallback={null}>
        {orgModal.open && (
          <OrgUnitFormModal
            open={orgModal.open} onOpenChange={open => setOrgModal(s => ({ ...s, open }))}
            editingUnit={orgModal.editing} initialParentId={orgModal.parentId} orderedUnits={orderedUnits}
          />
        )}
        {movingUnit !== null && <MoveOrgUnitModal movingUnit={movingUnit} onClose={() => setMovingUnit(null)} orderedUnits={orderedUnits} />}
        {personModal.open && (
          <PersonFormModal
            open={personModal.open} onOpenChange={open => setPersonModal(s => ({ ...s, open }))}
            editingPerson={personModal.editing} orderedUnits={orderedUnits}
          />
        )}
        {csvOpen && <CsvImportModal open={csvOpen} onOpenChange={setCsvOpen} />}
        {rosterModal.open && (
          <RosterFormModal
            open={rosterModal.open}
            onOpenChange={open => setRosterModal(s => ({ open, editing: open ? s.editing : null }))}
            editingRoster={rosterModal.editing} orderedUnits={orderedUnits}
          />
        )}
        {riskPerson !== null && <PersonRiskSheet person={riskPerson} onClose={() => setRiskPerson(null)} orderedUnits={orderedUnits} />}
      </Suspense>
    </PageContainer>
  );
}
