import { useState, type ReactNode } from 'react';
import { History, PanelLeftClose, PanelLeftOpen, Plus, Save, Sparkles, Trash2 } from 'lucide-react';
import { Badge, Button, Card, CardContent, CardHeader, CardTitle } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';

interface BuilderRailLayoutProps {
  railTitle: ReactNode;
  onNew: () => void;
  railContent: ReactNode;
  railContentClassName?: string;
  mainTitle: ReactNode;
  mainTitleClassName?: string;
  mainBadges?: ReactNode;
  mainActions?: ReactNode;
  mainContentClassName?: string;
  children: ReactNode;
}

/**
 * Shared 272px collapsible left-rail + main editor card shell used by
 * BuilderPackagingTab, BuilderTransportTab, and BuilderHeadersTab.
 */
export function BuilderRailLayout({
  railTitle,
  onNew,
  railContent,
  railContentClassName,
  mainTitle,
  mainTitleClassName,
  mainBadges,
  mainActions,
  mainContentClassName,
  children,
}: BuilderRailLayoutProps) {
  const { t } = useT();
  const [railCollapsed, setRailCollapsed] = useState(false);

  return (
    <div className={cn('grid items-start gap-5', railCollapsed ? 'grid-cols-1' : 'lg:grid-cols-[272px_minmax(0,1fr)]')}>
      {!railCollapsed && (
        <Card className="lg:sticky lg:top-6">
          <CardHeader className="px-3.5 py-3">
            <CardTitle>{railTitle}</CardTitle>
            <div className="flex items-center gap-1">
              <Button size="xs" variant="secondary" onClick={onNew}>
                <Plus className="h-3 w-3" />
                {t('builder.profile.new')}
              </Button>
              <Button
                size="iconSm"
                variant="ghost"
                title={t('builder.sidebar.collapse')}
                aria-label={t('builder.sidebar.collapse')}
                onClick={() => setRailCollapsed(true)}
              >
                <PanelLeftClose className="h-3.5 w-3.5" />
              </Button>
            </div>
          </CardHeader>
          <CardContent className={cn('px-3 py-3', railContentClassName)}>
            {railContent}
          </CardContent>
        </Card>
      )}

      <Card>
        <CardHeader className="flex-wrap gap-2">
          <div className="flex flex-wrap items-center gap-2">
            {railCollapsed && (
              <Button
                size="iconSm"
                variant="ghost"
                title={t('builder.sidebar.expand')}
                aria-label={t('builder.sidebar.expand')}
                onClick={() => setRailCollapsed(false)}
              >
                <PanelLeftOpen className="h-3.5 w-3.5" />
              </Button>
            )}
            <CardTitle className={mainTitleClassName}>{mainTitle}</CardTitle>
            {mainBadges}
          </div>
          {mainActions && <div className="flex flex-wrap items-center gap-1.5">{mainActions}</div>}
        </CardHeader>
        <CardContent className={mainContentClassName}>
          {children}
        </CardContent>
      </Card>
    </div>
  );
}

export function BuilderRevisionBadges({ revision, dirty }: { revision: number; dirty: boolean }) {
  const { t } = useT();
  return (
    <>
      {revision ? (
        <Badge size="sm" tone="neutral">r{revision}</Badge>
      ) : (
        <Badge size="sm" tone="neutral">{t('builder.unsaved')}</Badge>
      )}
      {dirty && <Badge size="sm" tone="warning">{t('builder.dirtyBadge')}</Badge>}
    </>
  );
}

interface BuilderProfileToolbarActionsProps {
  hasId: boolean;
  deleting: boolean;
  saving: boolean;
  aiLabel: string;
  saveLabel: string;
  onOpenHistory: () => void;
  onOpenAi: () => void;
  onDelete: () => void;
  onSave: () => void;
}

export function BuilderProfileToolbarActions({
  hasId,
  deleting,
  saving,
  aiLabel,
  saveLabel,
  onOpenHistory,
  onOpenAi,
  onDelete,
  onSave,
}: BuilderProfileToolbarActionsProps) {
  const { t } = useT();
  return (
    <>
      <Button size="xs" variant="secondary" disabled={!hasId} onClick={onOpenHistory}>
        <History className="h-3 w-3" />
        {t('builder.revisionHistory')}
      </Button>
      <Button size="xs" variant="secondary" onClick={onOpenAi}>
        <Sparkles className="h-3 w-3" />
        {aiLabel}
      </Button>
      <Button
        size="iconSm"
        variant="ghost"
        disabled={!hasId || deleting}
        title={t('common.delete')}
        aria-label={t('common.delete')}
        onClick={onDelete}
      >
        <Trash2 className="h-3.5 w-3.5" />
      </Button>
      <Button size="xs" variant="primary" loading={saving} onClick={onSave}>
        <Save className="h-3 w-3" />
        {saveLabel}
      </Button>
    </>
  );
}
