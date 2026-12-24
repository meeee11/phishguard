import { useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';
import { listOrgUnits } from '@/api/audience';
import { listEmailTemplates } from '@/api/content';
import { listSites, listSmtpAccounts, listSmtpPools } from '@/api/infra';
import { listRecipes } from '@/api/builder';
import { queryKeys } from '@/api/queryKeys';
import type { ComboboxOption } from '@/design-system';
import { useT } from '@/i18n';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { toOrgOptions } from '@/modules/audience/audienceUtils';
import { POOL_STRATEGY_KEY } from '@/modules/smtp/smtpUtils';

export function useCampaignResources(open: boolean, templateMode: 'all' | 'active') {
  const { t } = useT();
  const orgQuery = useQuery({ queryKey: queryKeys.orgUnits.picker, queryFn: () => listOrgUnits(false), enabled: open });
  const templatesQuery = useQuery({ queryKey: queryKeys.templates.picker(templateMode), queryFn: () => fetchAllPages((page, pageSize) => listEmailTemplates(page, pageSize, templateMode === 'active' ? { status: 'active' } : undefined)), enabled: open });
  const sitesQuery = useQuery({ queryKey: queryKeys.sites.picker, queryFn: () => fetchAllPages((page, pageSize) => listSites(page, pageSize)), enabled: open });
  const smtpQuery = useQuery({ queryKey: queryKeys.smtp.accountsPicker, queryFn: () => fetchAllPages((page, pageSize) => listSmtpAccounts(page, pageSize)), enabled: open });
  const poolsQuery = useQuery({ queryKey: queryKeys.smtp.poolsPicker, queryFn: listSmtpPools, enabled: open });
  const recipesQuery = useQuery({ queryKey: ['builder', 'recipes', 'picker'], queryFn: () => fetchAllPages((page, pageSize) => listRecipes(page, pageSize, '')), enabled: open });

  const orgOptions = useMemo<ComboboxOption[]>(() => toOrgOptions(orgQuery.data?.units ?? [], u => ({ badge: t('campaign.wizard.memberCount', { count: u.member_count }) })), [orgQuery.data?.units, t]);
  const templateOptions = useMemo<ComboboxOption[]>(() => (templatesQuery.data ?? []).map(tpl => ({ value: tpl.id, label: tpl.name, description: tpl.subject || undefined })), [templatesQuery.data]);
  const siteOptions = useMemo<ComboboxOption[]>(() => (sitesQuery.data ?? []).map(s => ({ value: s.id, label: s.name, badge: t(s.status === 'running' ? 'sites.running' : 'sites.stopped'), description: s.public_url || `${s.bind_addr}:${s.port}` })), [sitesQuery.data, t]);
  const smtpOptions = useMemo<ComboboxOption[]>(() => (smtpQuery.data ?? []).map(a => {
    const caps: string[] = [];
    if (a.daily_cap > 0) caps.push(t('smtp.dailyCapSuffix', { cap: a.daily_cap }));
    if (a.hourly_cap > 0) caps.push(t('smtp.hourlyCapSuffix', { cap: a.hourly_cap }));
    if (a.min_interval_sec > 0) caps.push(t('smtp.intervalSuffix', { sec: a.min_interval_sec }));
    const desc = caps.length > 0 ? `${a.from_address} · ${caps.join(' · ')}` : a.from_address;
    return { value: a.id, label: a.name, description: desc, badge: t(a.mode === 'direct_mx' ? 'smtp.mode.directMx' : 'smtp.mode.relay') };
  }), [smtpQuery.data, t]);
  const poolOptions = useMemo<ComboboxOption[]>(() => (poolsQuery.data ?? []).map(p => ({ value: p.id, label: p.name, description: t('campaign.wizard.poolDesc', { strategy: POOL_STRATEGY_KEY[p.strategy] ? t(POOL_STRATEGY_KEY[p.strategy]!) : p.strategy, count: p.members?.length ?? 0 }) })), [poolsQuery.data, t]);
  const recipeOptions = useMemo<ComboboxOption[]>(() => (recipesQuery.data ?? []).map(r => ({ value: r.id, label: r.name, description: `${r.arch} · ${r.output_name || 'agent.exe'}` })), [recipesQuery.data]);

  return { orgOptions, templateOptions, siteOptions, smtpOptions, poolOptions, recipeOptions, orgUnits: orgQuery.data?.units ?? [], smtpAccounts: smtpQuery.data ?? [], pools: poolsQuery.data ?? [], templates: templatesQuery.data ?? [], sites: sitesQuery.data ?? [], recipes: recipesQuery.data ?? [] };
}
