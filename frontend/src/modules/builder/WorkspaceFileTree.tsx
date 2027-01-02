import type { ReactNode, RefObject } from 'react';
import {
  ChevronDown, ChevronRight, ChevronsDownUp, ChevronsUpDown, Cog, FileArchive,
  FileCode2, FileText, Folder, FolderOpen, Package, Pin, Plus, X,
} from 'lucide-react';
import { Button, Input } from '@/design-system';
import type { WorkspaceFile } from '@/api/builder';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import {
  workspaceFileSize,
  type WorkspaceRole, type WorkspaceTreeNode,
} from './workspaceShared';

function formatShortBytes(n: number): string {
  if (n < 1024) return `${n}B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(n < 10 * 1024 ? 1 : 0)}KB`;
  return `${(n / (1024 * 1024)).toFixed(1)}MB`;
}

export function WorkspaceRoleIcon({ role, small = false }: { role: WorkspaceRole; small?: boolean }) {
  const cls = cn('shrink-0', small ? 'h-3 w-3' : 'h-3.5 w-3.5');
  switch (role) {
    case 'header': return <FileCode2 className={cn(cls, 'text-brand')} />;
    case 'source': return <FileCode2 className={cn(cls, 'text-info-ink')} />;
    case 'archive': return <FileArchive className={cn(cls, 'text-ink-muted')} />;
    case 'rc': return <Cog className={cn(cls, 'text-ink-muted')} />;
    case 'resource': return <Package className={cn(cls, 'text-warning-ink')} />;
    default: return <FileText className={cn(cls, 'text-ink-muted')} />;
  }
}

interface WorkspaceFileTreeProps {
  files: WorkspaceFile[];
  tree: WorkspaceTreeNode[];
  expanded: Set<string>;
  filter: string;
  isMainActive: boolean;
  currentActiveKey: string;
  newOpen: boolean;
  newPath: string;
  newError: string;
  newPathInputRef: RefObject<HTMLInputElement | null>;
  onFilterChange: (value: string) => void;
  onExpandAll: () => void;
  onCollapseAll: () => void;
  onSelectMain: () => void;
  onToggleFolder: (path: string) => void;
  onOpenTab: (path: string) => void;
  onOpenNewFileForm: (prefixDir?: string) => void;
  onCloseNewFileForm: () => void;
  onApplyPrefix: (prefix: 'include' | 'src' | 'resources') => void;
  onNewPathChange: (value: string) => void;
  onCommitNewFile: () => void;
}

export function WorkspaceFileTree({
  files, tree, expanded, filter, isMainActive, currentActiveKey,
  newOpen, newPath, newError, newPathInputRef,
  onFilterChange, onExpandAll, onCollapseAll, onSelectMain,
  onToggleFolder, onOpenTab, onOpenNewFileForm, onCloseNewFileForm,
  onApplyPrefix, onNewPathChange, onCommitNewFile,
}: WorkspaceFileTreeProps) {
  const { t } = useT();

  const renderTreeNode = (node: WorkspaceTreeNode, depth: number): ReactNode => {
    const padLeft = { paddingLeft: `${depth * 14 + 8}px` };
    if (node.kind === 'dir') {
      const isOpen = filter.trim() ? true : expanded.has(node.path);
      return (
        <div key={`dir:${node.path}`}>
          <div className="group flex items-center gap-1 rounded-md pr-1.5 text-xs hover:bg-surface-hover/70" style={padLeft}>
            <button
              type="button"
              onClick={() => onToggleFolder(node.path)}
              className="flex min-w-0 flex-1 items-center gap-1.5 py-1.5 text-left text-ink"
              aria-expanded={isOpen}
            >
              {isOpen ? <ChevronDown className="h-3.5 w-3.5 shrink-0 text-ink-muted" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0 text-ink-muted" />}
              {isOpen ? <FolderOpen className="h-3.5 w-3.5 shrink-0 text-brand" /> : <Folder className="h-3.5 w-3.5 shrink-0 text-brand" />}
              <span className="truncate font-medium">{node.name}</span>
              <span className="ml-auto text-[10px] text-ink-muted">{node.children.length}</span>
            </button>
            <button
              type="button"
              title={t('builder.ws.newFileInFolder')}
              aria-label={`${t('builder.ws.newFileInFolder')}: ${node.path}`}
              onClick={() => onOpenNewFileForm(node.path)}
              className="rounded p-0.5 text-ink-muted hover:bg-surface-muted hover:text-brand"
            >
              <Plus className="h-3 w-3" />
            </button>
          </div>
          {isOpen && node.children.map(child => renderTreeNode(child, depth + 1))}
        </div>
      );
    }
    const active = node.path === currentActiveKey;
    const size = workspaceFileSize(files[node.index]!);
    return (
      <div
        key={`file:${node.index}`}
        className={cn(
          'group flex items-center rounded-md pr-1.5 text-xs transition-colors',
          active ? 'bg-brand-soft/45 text-brand-ink' : 'text-ink hover:bg-surface-hover/70',
        )}
        style={padLeft}
      >
        <button
          type="button"
          onClick={() => onOpenTab(node.path)}
          className="flex min-w-0 flex-1 items-center gap-1.5 py-1.5 text-left"
          title={node.path}
        >
          <WorkspaceRoleIcon role={node.role} />
          <span className={cn('truncate font-mono text-[11px]', active && 'font-semibold')}>{node.name}</span>
          <span className="ml-auto shrink-0 pl-1 text-[10px] text-ink-muted">{formatShortBytes(size)}</span>
        </button>
      </div>
    );
  };

  return (
    <div className="flex flex-col border-b border-border bg-surface-muted/15 lg:border-b-0 lg:border-r">
      <div className="flex items-center justify-between gap-1.5 border-b border-border px-2.5 py-1.5">
        <span className="text-[11px] font-medium text-ink-secondary">{t('builder.ws.treeTitle')}</span>
        <span className="flex items-center gap-0.5">
          <button
            type="button"
            title={t('builder.ws.expandAll')}
            aria-label={t('builder.ws.expandAll')}
            onClick={onExpandAll}
            className="rounded p-0.5 text-ink-muted hover:bg-surface-muted hover:text-ink"
          >
            <ChevronsUpDown className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            title={t('builder.ws.collapseAll')}
            aria-label={t('builder.ws.collapseAll')}
            onClick={onCollapseAll}
            className="rounded p-0.5 text-ink-muted hover:bg-surface-muted hover:text-ink"
          >
            <ChevronsDownUp className="h-3.5 w-3.5" />
          </button>
        </span>
      </div>
      <div className="border-b border-border/70 px-2.5 py-1.5">
        <Input
          value={filter}
          aria-label={t('builder.ide.treeFilterLabel')}
          placeholder={t('builder.ide.treeFilterPh')}
          className="h-7 text-xs"
          onChange={e => onFilterChange(e.target.value)}
        />
      </div>

      <div className="h-[520px] overflow-y-auto py-1.5">
        <div
          className={cn(
            'mx-1 flex items-center rounded-md px-1.5 text-xs',
            isMainActive ? 'bg-brand-soft/50 text-brand-ink' : 'text-ink hover:bg-surface-hover/70',
          )}
        >
          <button
            type="button"
            onClick={onSelectMain}
            title={t('builder.ide.mainTitleTip')}
            className="flex min-w-0 flex-1 items-center gap-1.5 py-1.5 text-left"
          >
            <Pin className="h-3 w-3 shrink-0 text-brand" />
            <FileCode2 className="h-3.5 w-3.5 shrink-0 text-brand" />
            <span className="font-mono font-semibold">main.cpp</span>
            <span className="ml-auto rounded bg-brand-soft px-1.5 py-0.5 text-[10px] font-medium text-brand-ink">
              {t('builder.ide.mainBadge')}
            </span>
          </button>
        </div>

        {files.length > 0 && <div className="mx-2.5 my-1 border-t border-border/70" />}

        {newOpen && (
          <div className="mx-2 mb-2 space-y-1.5 rounded-lg border border-brand-border/60 bg-surface p-2">
            <div className="flex items-center justify-between gap-1">
              <span className="text-[11px] font-semibold text-ink">{t('builder.ws.newFileTitle')}</span>
              <button type="button" onClick={onCloseNewFileForm} className="text-ink-muted hover:text-ink" aria-label={t('common.cancel')}>
                <X className="h-3 w-3" />
              </button>
            </div>
            <div className="flex flex-wrap gap-1">
              <Button size="xs" variant="ghost" className="h-5 px-1 text-[10px]" onClick={() => onApplyPrefix('include')}>include/</Button>
              <Button size="xs" variant="ghost" className="h-5 px-1 text-[10px]" onClick={() => onApplyPrefix('src')}>src/</Button>
              <Button size="xs" variant="ghost" className="h-5 px-1 text-[10px]" onClick={() => onApplyPrefix('resources')}>resources/</Button>
            </div>
            <Input
              ref={newPathInputRef}
              value={newPath}
              aria-label={t('builder.ws.newFilePath')}
              className="h-7 font-mono text-[11px]"
              onChange={e => onNewPathChange(e.target.value)}
              onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); onCommitNewFile(); } }}
            />
            {newError && <p className="text-[10px] leading-snug text-danger-ink">{newError}</p>}
            <div className="flex items-center gap-1.5">
              <Button size="xs" variant="primary" className="h-6 text-[11px]" onClick={onCommitNewFile}>{t('common.confirm')}</Button>
              <Button size="xs" variant="ghost" className="h-6 text-[11px]" onClick={onCloseNewFileForm}>{t('common.cancel')}</Button>
            </div>
          </div>
        )}

        {tree.length === 0 ? (
          <p className="px-3 py-4 text-center text-[11px] text-ink-muted">
            {filter.trim() ? t('builder.ide.noMatch') : t('builder.ws.emptyTree')}
          </p>
        ) : (
          tree.map(n => renderTreeNode(n, 0))
        )}
      </div>

      <div className="border-t border-border px-2.5 py-1.5 text-[10px] leading-snug text-ink-muted">
        {t('builder.ws.resFolderRule')}
      </div>
    </div>
  );
}
