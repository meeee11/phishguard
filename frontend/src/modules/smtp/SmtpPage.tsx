import { lazy, Suspense, useCallback, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { CheckCircle2, Layers, Mail, Plus, Send } from 'lucide-react';
import type { SMTPAccountResponse, SmtpPool } from '@/api/generated';
import { getSmtpStats, listSmtpPools } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import { Button, PageContainer, PageHeader, PageTabs, Skeleton, StatCard, type StatCardProps } from '@/design-system';
import { useT } from '@/i18n';
import { formatNumber } from '@/lib/format';
import { useLiveInvalidation } from '@/lib/sse';
import { SmtpAccountsTab, SmtpPoolsTab } from './SmtpTabs';

const SmtpAccountModal = lazy(() => import('./SmtpAccountModal').then(m => ({ default: m.SmtpAccountModal })));
const SmtpPoolModal = lazy(() => import('./SmtpPoolAndDiagModals').then(m => ({ default: m.SmtpPoolModal })));
const SmtpTestModal = lazy(() => import('./SmtpPoolAndDiagModals').then(m => ({ default: m.SmtpTestModal })));
const SmtpDnsCheckModal = lazy(() => import('./SmtpPoolAndDiagModals').then(m => ({ default: m.SmtpDnsCheckModal })));
const SmtpPoolTestModal = lazy(() => import('./SmtpPoolAndDiagModals').then(m => ({ default: m.SmtpPoolTestModal })));

type ModalState =
  | null
  | { kind: 'acct'; edit: SMTPAccountResponse | null; clone: SMTPAccountResponse | null }
  | { kind: 'pool'; edit: SmtpPool | null }
  | { kind: 'test' | 'dns'; target: SMTPAccountResponse }
  | { kind: 'poolTest'; target: SmtpPool };

export function SmtpPage() {
  const { t } = useT();
  const qc = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();
  const [modal, setModal] = useState<ModalState>(null);

  const tab = searchParams.get('tab') === 'pools' ? 'pools' : 'accounts';
  const setTab = (next: string) => {
    const sp = new URLSearchParams(searchParams);
    sp.set('tab', next);
    sp.delete('q');
    setSearchParams(sp, { replace: true });
  };

  useLiveInvalidation({
    topics: ['dashboard'], debounceMs: 1200,
    refresh: events => {
      if (!events?.length || events.some(e => e.type === 'campaign.progress')) {
        void qc.invalidateQueries({ queryKey: queryKeys.smtp.stats });
        void qc.invalidateQueries({ queryKey: queryKeys.smtp.accountsAll });
      }
    },
  });

  const statsQuery = useQuery({ queryKey: queryKeys.smtp.stats, queryFn: getSmtpStats });
  const poolsQuery = useQuery({ queryKey: queryKeys.smtp.pools, queryFn: listSmtpPools });

  const openAcct = useCallback((acct?: SMTPAccountResponse) => setModal({ kind: 'acct', edit: acct ?? null, clone: null }), []);
  const openClone = useCallback((acct: SMTPAccountResponse) => setModal({ kind: 'acct', edit: null, clone: acct }), []);
  const openTest = useCallback((target: SMTPAccountResponse) => setModal({ kind: 'test', target }), []);
  const openDns = useCallback((target: SMTPAccountResponse) => setModal({ kind: 'dns', target }), []);
  const openPool = useCallback((pool?: SmtpPool) => setModal({ kind: 'pool', edit: pool ?? null }), []);
  const openPoolTest = useCallback((target: SmtpPool) => setModal({ kind: 'poolTest', target }), []);
  const closeModal = () => setModal(null);

  const stats = statsQuery.data;
  const statCards: StatCardProps[] = stats
    ? [
        { label: t('smtp.stat.accounts'), value: formatNumber(stats.accounts), sub: t('smtp.stat.healthySub', { count: stats.healthy }), icon: <Mail className="h-4 w-4" />, tone: 'brand' },
        { label: t('smtp.stat.sentTotal'), value: formatNumber(stats.sent_total), sub: t('smtp.stat.sentMonthSub', { count: stats.sent_month }), icon: <Send className="h-4 w-4" />, tone: 'info' },
        { label: t('smtp.stat.healthRate'), value: stats.accounts > 0 ? `${Math.round((stats.healthy / stats.accounts) * 100)}%` : '—', sub: t('smtp.stat.healthRateSub'), icon: <CheckCircle2 className="h-4 w-4" />, tone: 'success' },
        { label: t('smtp.stat.pools'), value: poolsQuery.data ? formatNumber(poolsQuery.data.length) : '—', sub: t('smtp.stat.poolsSub'), icon: <Layers className="h-4 w-4" />, tone: 'warning' },
      ]
    : [];

  return (
    <PageContainer>
      <PageHeader
        title={t('smtp.title')} description={t('smtp.subtitle')}
        actions={
          <Button variant="primary" size="sm" onClick={() => (tab === 'accounts' ? openAcct() : openPool())}>
            <Plus className="h-3.5 w-3.5" />{t(tab === 'accounts' ? 'smtp.newAccount' : 'smtp.newPool')}
          </Button>
        }
      />
      {(statsQuery.isLoading || statCards.length > 0) && (
        <div className={statsQuery.isLoading ? 'animate-delayed-reveal mb-6 grid gap-4 @xl/page:grid-cols-2 @4xl/page:grid-cols-4' : 'mb-6 grid gap-4 @xl/page:grid-cols-2 @4xl/page:grid-cols-4'}>
          {statsQuery.isLoading
            ? Array.from({ length: 4 }, (_, i) => <Skeleton key={i} className="h-[98px] rounded-xl" />)
            : statCards.map(c => <StatCard key={c.label} {...c} />)}
        </div>
      )}
      <PageTabs
        value={tab} onValueChange={setTab} className="mb-6"
        items={[
          { value: 'accounts', label: t('smtp.tab.accounts'), count: stats?.accounts },
          { value: 'pools', label: t('smtp.tab.pools'), count: poolsQuery.data?.length },
        ]}
      />
      {tab === 'accounts' ? (
        <SmtpAccountsTab initialQuery={searchParams.get('q')} onCreate={() => openAcct()} onEdit={openAcct} onClone={openClone} onTest={openTest} onCheckDns={openDns} />
      ) : (
        <SmtpPoolsTab
          initialQuery={searchParams.get('q')} pools={poolsQuery.data ?? []} loading={poolsQuery.isLoading} fetching={poolsQuery.isFetching}
          error={poolsQuery.error} onRetry={() => void poolsQuery.refetch()} onCreate={() => openPool()} onEdit={openPool} onProbePool={openPoolTest}
        />
      )}
      <Suspense fallback={null}>
        {modal?.kind === 'acct' && (
          <SmtpAccountModal
            open
            onOpenChange={o => !o && closeModal()}
            editingAccount={modal.edit}
            cloneSource={modal.clone}
            onSavedAndTest={saved => setModal({ kind: 'test', target: saved })}
          />
        )}
        {modal?.kind === 'pool' && <SmtpPoolModal open onOpenChange={o => !o && closeModal()} editingPool={modal.edit} />}
        {modal?.kind === 'test' && <SmtpTestModal target={modal.target} onClose={closeModal} />}
        {modal?.kind === 'dns' && <SmtpDnsCheckModal account={modal.target} onClose={closeModal} />}
        {modal?.kind === 'poolTest' && <SmtpPoolTestModal pool={modal.target} onClose={closeModal} />}
      </Suspense>
    </PageContainer>
  );
}
