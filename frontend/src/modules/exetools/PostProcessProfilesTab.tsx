import { useEffect, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowRight, CheckCircle2, FileBox, Layers, Plus, RotateCcw, Save, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import {
  createProfile, deleteProfile, listProfiles, stripStepKeys, updateProfile,
  type PostProcessProfile, type StepConfig,
} from '@/api/exetools';
import { getErrorMessage } from '@/api/client';
import type { PaginatedResponse } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, EmptyState, Field, Input, Pagination, useConfirm } from '@/design-system';
import { useT } from '@/i18n';
import { formatDate } from '@/lib/format';
import { useSaveShortcut } from '@/lib/useSaveShortcut';
import { StepChainEditor } from './StepChainEditor';
import { DirtyBadge, SelectorRibbon } from './exetoolsUi';
import { parseSteps, stepLabel, useConfirmDiscard, useStepMetas } from './exetoolsUtils';

interface ProfileEditorState {
  profile: PostProcessProfile | null; isNew: boolean; name: string; steps: StepConfig[]; stepsDirty: boolean;
}
const EMPTY_EDITOR: ProfileEditorState = { profile: null, isNew: false, name: '', steps: [], stepsDirty: false };

export function PostProcessProfilesTab({ onDirtyChange }: { onDirtyChange: (dirty: boolean) => void }) {
  const { t, dynamicT } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const [searchParams, setSearchParams] = useSearchParams();
  const urlQ = (searchParams.get('q') ?? '').trim();

  const [page, setPage] = useState(1);
  const pageSize = 20;
  const [ed, setEd] = useState<ProfileEditorState>(EMPTY_EDITOR);
  const autoPickedRef = useRef(false);

  const dirty = ed.isNew || ed.stepsDirty || (!!ed.profile && ed.name !== ed.profile.name);
  useEffect(() => { onDirtyChange(dirty); }, [onDirtyChange, dirty]);

  const profilesQuery = useQuery({ queryKey: queryKeys.exetools.profiles(page, pageSize), queryFn: () => listProfiles(page, pageSize), placeholderData: prev => prev });
  const { metas } = useStepMetas();
  const allProfiles = profilesQuery.data?.data ?? [];
  const profiles = urlQ ? allProfiles.filter(p => p.name.toLowerCase().includes(urlQ.toLowerCase())) : allProfiles;

  const loadEditor = (profile: PostProcessProfile | null, isNew = false) =>
    setEd({ profile, isNew, name: profile?.name ?? '', steps: profile ? parseSteps(profile.config) : [], stepsDirty: false });

  useEffect(() => {
    if (autoPickedRef.current || ed.profile || ed.isNew || !profiles[0]) return;
    autoPickedRef.current = true;
    loadEditor(profiles[0]);
  }, [profiles, ed.profile, ed.isNew]);

  const invalidate = () => void qc.invalidateQueries({ queryKey: queryKeys.exetools.all });
  const saveMutation = useMutation({
    mutationFn: () => {
      const config = JSON.stringify(stripStepKeys(ed.steps));
      return ed.profile && !ed.isNew ? updateProfile(ed.profile.id, { name: ed.name.trim(), config }) : createProfile({ name: ed.name.trim(), config });
    },
    onSuccess: saved => { toast.success(ed.isNew ? t('exetools.pp.created') : t('exetools.pp.saved')); loadEditor(saved); invalidate(); },
    onError: err => toast.error(getErrorMessage(err, t('exetools.pp.saveFailed'))),
  });

  useSaveShortcut(Boolean(ed.profile || ed.isNew), () => { if (ed.name.trim() && !saveMutation.isPending) saveMutation.mutate(); }, { ignoreInDialog: true });

  const deleteMutation = useMutation({
    mutationFn: (id: string) => deleteProfile(id),
    onSuccess: (_res, id) => {
      toast.success(t('exetools.pp.deleted'));
      qc.setQueriesData<PaginatedResponse<PostProcessProfile>>({ queryKey: queryKeys.exetools.profilesAll }, old =>
        old && Array.isArray(old.data) ? { ...old, data: old.data.filter(item => item.id !== id), total: Math.max(0, (old.total ?? old.data.length) - 1) } : old,
      );
      if (ed.profile?.id === id) { autoPickedRef.current = false; setEd(EMPTY_EDITOR); }
      invalidate();
    },
    onError: err => toast.error(getErrorMessage(err, t('exetools.pp.deleteFailed'))),
  });

  const guardDiscard = useConfirmDiscard(dirty, 'pp');
  const openNew = async () => { if (await guardDiscard()) { autoPickedRef.current = true; loadEditor(null, true); } };
  const openEdit = async (profile: PostProcessProfile) => {
    if ((ed.profile && !ed.isNew && ed.profile.id === profile.id) || !(await guardDiscard())) return;
    autoPickedRef.current = true; loadEditor(profile);
  };
  const handleDelete = async (profile: PostProcessProfile) => {
    if (await confirm({ title: t('exetools.pp.deleteTitle'), description: t('exetools.pp.deleteMsg', { name: profile.name }), danger: true, confirmLabel: t('common.delete') })) {
      deleteMutation.mutate(profile.id);
    }
  };

  return (
    <div className="overflow-hidden rounded-xl border border-border bg-surface shadow-xs">
      <SelectorRibbon
        loading={profilesQuery.isLoading} errorText={profilesQuery.isError ? t('exetools.pp.loadFailed') : undefined}
        skeletonWidths={['w-36', 'w-28']} draftLabel={ed.isNew ? (ed.name.trim() || t('exetools.pp.newTitle')) : undefined}
        icon={active => <Layers className={`h-3.5 w-3.5 shrink-0 ${active ? 'text-brand-ink' : 'text-ink-muted'}`} />}
        items={profiles.map(profile => ({
          id: profile.id, label: profile.name, active: Boolean(ed.profile && !ed.isNew && ed.profile.id === profile.id),
          onSelect: () => void openEdit(profile),
          trailing: <span className="rounded bg-surface-muted px-1 py-0.5 font-mono text-[10px] text-ink-muted tnum">{parseSteps(profile.config).length}</span>,
        }))}
        createLabel={t('common.create')} onCreate={() => void openNew()}
        right={
          <div className="flex shrink-0 items-center gap-2">
            {urlQ && (
              <button
                type="button" title={t('common.resetFilters')}
                onClick={() => { const sp = new URLSearchParams(searchParams); sp.delete('q'); setSearchParams(sp, { replace: true }); }}
                className="truncate rounded-md bg-brand-soft px-2 py-0.5 text-[11px] font-medium text-brand-ink hover:opacity-80"
              >
                {urlQ} ×
              </button>
            )}
            <Badge size="sm" tone="neutral">{profilesQuery.data?.total ?? profiles.length}</Badge>
          </div>
        }
      />

      {profilesQuery.isError ? (
        <div className="p-4"><Alert tone="danger">{t('exetools.pp.loadFailed')}</Alert></div>
      ) : !ed.profile && !ed.isNew ? (
        <div className="py-12">
          {urlQ && profiles.length === 0 ? (
            <EmptyState
              icon={<Layers className="h-6 w-6" />}
              title={t('common.noResults')}
              action={
                <Button variant="secondary" size="sm" onClick={() => { const sp = new URLSearchParams(searchParams); sp.delete('q'); setSearchParams(sp, { replace: true }); }}>
                  {t('common.resetFilters')}
                </Button>
              }
            />
          ) : (
            <EmptyState
              icon={<Layers className="h-6 w-6" />}
              title={profiles.length === 0 ? t('exetools.pp.none') : t('exetools.pp.selectLeft')}
              description={profiles.length === 0 ? t('exetools.pp.noneDesc') : t('exetools.pp.selectLeftDesc')}
              action={<Button variant="primary" size="sm" onClick={() => void openNew()}><Plus className="h-3.5 w-3.5" />{t('common.create')}</Button>}
            />
          )}
        </div>
      ) : (
        <div>
          <div className="border-b border-border bg-[radial-gradient(var(--color-border)_1px,transparent_1px)] [background-size:16px_16px] px-5 py-4">
            <div className="flex flex-wrap items-center gap-2">
              <div className="inline-flex items-center gap-1.5 rounded-lg border border-border bg-surface px-3 py-1.5 text-xs font-medium text-ink-secondary shadow-xs">
                <FileBox className="h-3.5 w-3.5 text-ink-muted" /><span>{t('exetools.pp.flowInput')}</span>
              </div>
              {ed.steps.length === 0 ? (
                <>
                  <ArrowRight className="h-3.5 w-3.5 text-ink-placeholder" />
                  <span className="rounded-lg border border-dashed border-border bg-surface/80 px-3 py-1.5 text-xs text-ink-muted">{t('exetools.pp.flowDirect')}</span>
                </>
              ) : (
                ed.steps.map((step, i) => (
                  <div key={step._key ?? i} className="inline-flex items-center gap-2">
                    <ArrowRight className="h-3.5 w-3.5 text-brand-ink/70" />
                    <div className="inline-flex items-center gap-1.5 rounded-lg border border-brand/30 bg-surface px-2.5 py-1.5 text-xs font-medium text-ink shadow-xs">
                      <span className="flex h-4 w-4 items-center justify-center rounded bg-brand-soft font-mono text-[10px] font-bold text-brand-ink tnum">{i + 1}</span>
                      <span>{stepLabel(step.step, metas, dynamicT)}</span>
                    </div>
                  </div>
                ))
              )}
              <ArrowRight className="h-3.5 w-3.5 text-success-ink/70" />
              <div className="inline-flex items-center gap-1.5 rounded-lg border border-success/35 bg-success-soft/60 px-3 py-1.5 text-xs font-semibold text-success-ink shadow-xs">
                <CheckCircle2 className="h-3.5 w-3.5" /><span>{t('exetools.pp.flowOutput')}</span>
              </div>
            </div>
          </div>

          <div className="space-y-4 p-5">
            <div className="flex flex-wrap items-end gap-3 border-b border-border/70 pb-4">
              <Field label={t('exetools.pp.name')} required className="min-w-[240px] max-w-md flex-1">
                <Input
                  value={ed.name}
                  onChange={e => setEd(p => ({ ...p, name: e.target.value }))}
                  onKeyDown={e => { if (e.key === 'Enter' && ed.name.trim() && (dirty || ed.isNew) && !saveMutation.isPending) { e.preventDefault(); saveMutation.mutate(); } }}
                  placeholder={t('exetools.pp.namePh')} autoFocus={ed.isNew}
                />
              </Field>
              <div className="ml-auto flex flex-wrap items-center gap-2">
                {ed.profile && !ed.isNew && <span className="hidden text-[11px] text-ink-muted sm:inline">{t('exetools.pp.createdAt', { time: formatDate(ed.profile.created_at) })}</span>}
                <DirtyBadge dirty={dirty} />
                {dirty && ed.profile && !ed.isNew && (
                  <Button variant="secondary" size="sm" onClick={() => ed.profile && loadEditor(ed.profile)}>
                    <RotateCcw className="h-3.5 w-3.5" />{t('common.discard')}
                  </Button>
                )}
                {ed.profile && !ed.isNew && (
                  <Button variant="ghost" size="sm" disabled={deleteMutation.isPending && deleteMutation.variables === ed.profile.id} onClick={() => ed.profile && void handleDelete(ed.profile)} className="text-danger-ink hover:bg-danger-soft/50">
                    <Trash2 className="h-3.5 w-3.5" />{t('common.delete')}
                  </Button>
                )}
                <Button variant="primary" size="sm" disabled={!ed.name.trim() || (!dirty && !ed.isNew)} loading={saveMutation.isPending} onClick={() => saveMutation.mutate()}>
                  <Save className="h-3.5 w-3.5" />{t('common.save')}
                </Button>
              </div>
            </div>
            <StepChainEditor steps={ed.steps} onChange={next => setEd(p => ({ ...p, steps: next, stepsDirty: true }))} />
          </div>
        </div>
      )}

      {(profilesQuery.data?.total ?? 0) > pageSize && !urlQ && (
        <div className="border-t border-border px-4 py-2.5">
          <Pagination page={page} pageSize={pageSize} total={profilesQuery.data?.total ?? 0} onPageChange={setPage} />
        </div>
      )}
    </div>
  );
}
