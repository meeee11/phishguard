import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Download, FileCode2, FilePlus2, FolderTree, FolderUp,
  Package, SlidersHorizontal, Sparkles, Trash2, Upload, X,
} from 'lucide-react';
import {
  Alert, Badge, Button, CodeEditor, CopyButton, Input, Modal, useConfirm,
} from '@/design-system';
import { getErrorMessage, triggerBlobDownload } from '@/api/client';
import type {
  BehaviorProfileConfig, CompileOptionsConfig, WorkspaceFile,
} from '@/api/builder';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { CompileOptionsForm } from './CompileOptionsPanel';
import { DEFAULT_CPP_SKELETON } from './builderShared';
import { WorkspaceFileTree, WorkspaceRoleIcon } from './WorkspaceFileTree';
import {
  MAIN_TAB_KEY, browserFileToWorkspaceFile, buildWorkspaceTree, collectWorkspaceFolders,
  decodeBase64Bytes, filterWorkspaceTree, insertSnippetIntoSource, isImageWorkspaceFile,
  isWorkspaceTextFile, validateWorkspaceFilesClient, validateWorkspacePathClient,
  workspaceFileSize, workspaceImageDataUrl, workspaceRole, workspaceSnippet,
  type WorkspaceRole,
} from './workspaceShared';

const EMPTY_WORKSPACE_FILES: WorkspaceFile[] = [];

interface BehaviorWorkspaceIdeProps {
  value: BehaviorProfileConfig;
  onChange: (next: BehaviorProfileConfig) => void;
  onOpenHeaders?: (headerName?: string, builtin?: boolean) => void;
}

function starterContentFor(path: string): string {
  switch (workspaceRole(path)) {
    case 'header': return '#pragma once\n\n';
    case 'source': return '// Workspace translation unit linked automatically\n';
    case 'rc': return '// Example: "MY_ICON" ICON "resources/app.ico"\n';
    default: return '';
  }
}

function activeEditorLanguage(path: string): 'cpp' | 'html' | 'plain' {
  if (path.toLowerCase().endsWith('.html')) return 'html';
  const role = workspaceRole(path);
  return role === 'header' || role === 'source' || role === 'rc' || role === 'include' ? 'cpp' : 'plain';
}

export function BehaviorWorkspaceIde({
  value, onChange, onOpenHeaders,
}: BehaviorWorkspaceIdeProps) {
  const { t } = useT();
  const { confirm } = useConfirm();
  const files = value.files ?? EMPTY_WORKSPACE_FILES;
  const customSource = value.custom_source ?? '';

  const [activeKey, setActiveKey] = useState<string>(MAIN_TAB_KEY);
  const [openPaths, setOpenPaths] = useState<string[]>([]);
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set(collectWorkspaceFolders(files)));
  const knownFoldersRef = useRef<Set<string>>(new Set(collectWorkspaceFolders(files)));
  const [filter, setFilter] = useState('');
  const [newOpen, setNewOpen] = useState(false);
  const [newPath, setNewPath] = useState('include/new_header.h');
  const [newError, setNewError] = useState('');
  const [uploadError, setUploadError] = useState('');
  const [reading, setReading] = useState(false);
  const [compileOpen, setCompileOpen] = useState(false);

  const fileInputRef = useRef<HTMLInputElement>(null);
  const dirInputRef = useRef<HTMLInputElement>(null);
  const replaceInputRef = useRef<HTMLInputElement>(null);
  const newPathInputRef = useRef<HTMLInputElement>(null);

  const folderPaths = useMemo(() => collectWorkspaceFolders(files), [files]);
  useEffect(() => {
    const prevKnown = knownFoldersRef.current;
    const fresh = folderPaths.filter(p => !prevKnown.has(p));
    if (fresh.length > 0) setExpanded(prev => new Set([...prev, ...folderPaths]));
    knownFoldersRef.current = new Set(folderPaths);
  }, [folderPaths]);

  const tree = useMemo(() => {
    const raw = buildWorkspaceTree(files);
    return filter.trim() ? filterWorkspaceTree(raw, filter) : raw;
  }, [files, filter]);

  const currentActiveKey = activeKey !== MAIN_TAB_KEY && files.some(f => f.path === activeKey)
    ? activeKey
    : MAIN_TAB_KEY;
  const visibleOpenPaths = useMemo(() => {
    const seen = new Set<string>();
    const out: string[] = [];
    for (const p of openPaths) {
      if (seen.has(p) || !files.some(f => f.path === p)) continue;
      seen.add(p);
      out.push(p);
    }
    return out;
  }, [openPaths, files]);

  const selectedIndex = currentActiveKey === MAIN_TAB_KEY ? -1 : files.findIndex(f => f.path === currentActiveKey);
  const selectedFile = selectedIndex >= 0 ? files[selectedIndex] : undefined;
  const isMainActive = currentActiveKey === MAIN_TAB_KEY;
  const selectedRole = selectedFile ? workspaceRole(selectedFile.path) : undefined;
  const isBinaryViewer = Boolean(selectedFile && (!isWorkspaceTextFile(selectedFile) || (selectedRole === 'resource' && !selectedFile.content && selectedFile.path.toLowerCase().endsWith('.pdf'))));

  const openWorkspaceTab = (path: string) => {
    setOpenPaths(prev => (prev.includes(path) ? prev : [...prev, path]));
    setActiveKey(path);
  };

  const closeWorkspaceTab = (path: string) => {
    const nextTabs = visibleOpenPaths.filter(p => p !== path);
    setOpenPaths(nextTabs);
    if (currentActiveKey === path) {
      setActiveKey(nextTabs.length ? nextTabs[nextTabs.length - 1]! : MAIN_TAB_KEY);
    }
  };

  const toggleFolder = (path: string) => {
    setExpanded(prev => {
      const next = new Set(prev);
      if (next.has(path)) next.delete(path);
      else next.add(path);
      return next;
    });
  };

  const openNewFileForm = (prefixDir?: string) => {
    const dir = prefixDir ? `${prefixDir}/` : '';
    const suggestion = dir.startsWith('resources/')
      ? `${dir}asset.pdf`
      : dir ? `${dir}new_file.h` : 'include/new_header.h';
    setNewPath(suggestion);
    setNewError('');
    setNewOpen(true);
    if (dir) setExpanded(prev => new Set([...prev, prefixDir!]));
    window.setTimeout(() => newPathInputRef.current?.focus(), 0);
  };

  const applyPrefixToNewPath = (prefix: 'include' | 'src' | 'resources') => {
    if (prefix === 'resources') setNewPath('resources/decoy.pdf');
    else if (prefix === 'src') setNewPath('src/helper.cpp');
    else setNewPath('include/new_header.h');
    newPathInputRef.current?.focus();
  };

  const commitNewFile = () => {
    const path = newPath.trim().replace(/\\/g, '/');
    const perr = validateWorkspacePathClient(path);
    if (perr) {
      setNewError(perr);
      return;
    }
    if (files.some(f => f.path.toLowerCase() === path.toLowerCase())) {
      setNewError(t('builder.ws.duplicatePath'));
      return;
    }
    const item: WorkspaceFile = { path };
    if (workspaceRole(path) !== 'resource') item.content = starterContentFor(path);
    const candidate = [...files, item];
    const ferr = validateWorkspaceFilesClient(candidate);
    if (ferr) {
      setNewError(ferr);
      return;
    }
    onChange({ ...value, files: candidate });
    setActiveKey(path);
    setOpenPaths(prev => (prev.includes(path) ? prev : [...prev, path]));
    setNewOpen(false);
    setNewError('');
  };

  const updateFileAt = (index: number, nextFile: WorkspaceFile) => {
    onChange({ ...value, files: files.map((f, i) => (i === index ? nextFile : f)) });
  };

  const renameFileAt = (index: number, nextRawPath: string) => {
    const target = files[index];
    if (!target) return;
    const oldPath = target.path;
    updateFileAt(index, { ...target, path: nextRawPath });
    setOpenPaths(prev => prev.map(p => (p === oldPath ? nextRawPath : p)));
    setActiveKey(prev => (prev === oldPath ? nextRawPath : prev));
  };

  const deleteFileByIndex = async (index: number) => {
    const target = files[index];
    if (!target) return;
    const ok = await confirm({
      title: t('builder.ws.deleteTitle'),
      description: target.path,
      confirmLabel: t('common.delete'),
      danger: true,
    });
    if (!ok) return;
    const deletedPath = target.path;
    const nextFiles = files.filter((_, i) => i !== index);
    const nextOpen = visibleOpenPaths.filter(p => p !== deletedPath);
    onChange({ ...value, files: nextFiles });
    setOpenPaths(nextOpen);
    if (currentActiveKey === deletedPath) {
      setActiveKey(nextOpen.length ? nextOpen[nextOpen.length - 1]! : MAIN_TAB_KEY);
    }
  };

  const handleUploadList = async (list: FileList | null) => {
    if (!list || list.length === 0) return;
    setUploadError('');
    setReading(true);
    try {
      const incoming: WorkspaceFile[] = [];
      for (const file of Array.from(list)) incoming.push(await browserFileToWorkspaceFile(file));
      const next = files.map(f => ({ ...f }));
      let firstNewIdx: number | undefined;
      for (const inc of incoming) {
        const cleanPath = inc.path.replace(/\\/g, '/').replace(/^\.\//, '');
        inc.path = cleanPath;
        const existingIdx = next.findIndex(f => f.path.toLowerCase() === cleanPath.toLowerCase());
        if (existingIdx >= 0) {
          next[existingIdx] = inc;
          firstNewIdx ??= existingIdx;
        } else {
          next.push(inc);
          firstNewIdx ??= next.length - 1;
        }
      }
      const err = validateWorkspaceFilesClient(next);
      if (err) {
        setUploadError(err);
        return;
      }
      onChange({ ...value, files: next });
      if (firstNewIdx !== undefined) openWorkspaceTab(next[firstNewIdx]!.path);
    } catch (e) {
      setUploadError(getErrorMessage(e));
    } finally {
      setReading(false);
      if (fileInputRef.current) fileInputRef.current.value = '';
      if (dirInputRef.current) dirInputRef.current.value = '';
    }
  };

  const handleReplaceContent = async (fileList: FileList | null) => {
    if (!fileList || fileList.length === 0 || selectedIndex < 0) return;
    const target = files[selectedIndex];
    if (!target) return;
    const incoming = await browserFileToWorkspaceFile(fileList[0]!, target.path);
    const updated: WorkspaceFile = { path: target.path };
    if (incoming.content_base64) updated.content_base64 = incoming.content_base64;
    else updated.content = incoming.content ?? '';
    updateFileAt(selectedIndex, updated);
    if (replaceInputRef.current) replaceInputRef.current.value = '';
  };

  const handleDownloadSelected = () => {
    if (!selectedFile) return;
    const bytes = selectedFile.content_base64
      ? decodeBase64Bytes(selectedFile.content_base64)
      : new TextEncoder().encode(selectedFile.content ?? '');
    const name = selectedFile.path.includes('/') ? selectedFile.path.slice(selectedFile.path.lastIndexOf('/') + 1) : selectedFile.path;
    triggerBlobDownload(new Blob([bytes.buffer as ArrayBuffer]), name || 'file');
  };

  const addStarterPair = () => {
    const additions: WorkspaceFile[] = [
      { path: 'include/ws_math.h', content: '#pragma once\nint ws_square(int x);\n' },
      { path: 'src/ws_math.cpp', content: '#include "include/ws_math.h"\nint ws_square(int x) { return x * x; }\n' },
    ].filter(s => !files.some(f => f.path.toLowerCase() === s.path.toLowerCase()));
    const next = [...files, ...additions];
    if (validateWorkspaceFilesClient(next)) return;
    onChange({ ...value, files: next });
    if (additions[0]) openWorkspaceTab(additions[0].path);
  };

  const insertIntoMain = (snippet: string, extraInclude?: string) => {
    let nextSrc = customSource;
    if (extraInclude && !nextSrc.includes(extraInclude)) {
      nextSrc = insertSnippetIntoSource(nextSrc, `#include "${extraInclude}"`);
    }
    nextSrc = insertSnippetIntoSource(nextSrc, snippet);
    onChange({ ...value, custom_source: nextSrc });
    setActiveKey(MAIN_TAB_KEY);
  };

  const roleLabel = (role: WorkspaceRole): string => t(`builder.ws.role.${role}`);
  const compileActiveCount = value.compile
    ? (value.compile.std ? 1 : 0) + (value.compile.optimization ? 1 : 0) + (value.compile.subsystem ? 1 : 0)
      + (value.compile.defines?.length ?? 0) + (value.compile.include_dirs?.length ?? 0)
      + (value.compile.libraries?.length ?? 0) + (value.compile.flags_preset?.length ?? 0)
    : 0;

  const tabLabel = (path: string): string => {
    const base = path.slice(path.lastIndexOf('/') + 1);
    const dupCount = visibleOpenPaths.filter(p => p.slice(p.lastIndexOf('/') + 1) === base).length;
    if (dupCount <= 1) return base;
    const parent = path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : '';
    return parent ? `${parent}/${base}` : base;
  };

  const selectedPathErr = selectedFile ? validateWorkspacePathClient(selectedFile.path) : null;
  const duplicateSelectedPath = selectedFile
    ? files.some((f, i) => i !== selectedIndex && f.path.toLowerCase() === selectedFile.path.toLowerCase())
    : false;
  const mainLines = customSource ? customSource.split(/\r?\n/).length : 0;

  return (
    <div className="overflow-hidden rounded-xl border border-border bg-surface shadow-xs">
      {/* IDE top command bar */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-surface-muted/30 px-3 py-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="inline-flex items-center gap-1.5 text-xs font-semibold text-ink">
            <FolderTree className="h-3.5 w-3.5 text-brand" aria-hidden />
            {t('builder.ws.title')}
          </span>
          <Badge size="sm" tone="neutral">{files.length + 1}</Badge>
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <Button size="xs" variant="secondary" onClick={() => openNewFileForm()}>
            <FilePlus2 className="h-3 w-3" />
            {t('builder.ws.newFile')}
          </Button>
          <Button size="xs" variant="secondary" loading={reading} onClick={() => fileInputRef.current?.click()}>
            <Upload className="h-3 w-3" />
            {t('builder.ws.uploadFiles')}
          </Button>
          <Button size="xs" variant="secondary" onClick={() => dirInputRef.current?.click()}>
            <FolderUp className="h-3 w-3" />
            {t('builder.ws.uploadDir')}
          </Button>
          <Button size="xs" variant="ghost" onClick={addStarterPair} title={t('builder.ws.addStarterTitle')}>
            <Sparkles className="h-3 w-3" />
            {t('builder.ws.addStarter')}
          </Button>
          <div className="mx-0.5 h-4 w-px bg-border" />
          <Button size="xs" variant="secondary" onClick={() => setCompileOpen(true)}>
            <SlidersHorizontal className="h-3 w-3" />
            {t('builder.ide.openCompileBtn')}
            <Badge size="sm" tone={compileActiveCount > 0 ? 'brand' : 'neutral'}>{compileActiveCount}</Badge>
          </Button>
        </div>
      </div>

      <input ref={fileInputRef} type="file" multiple className="hidden" onChange={e => void handleUploadList(e.target.files)} />
      <input
        ref={dirInputRef}
        type="file"
        multiple
        className="hidden"
        // @ts-expect-error React HTMLAttributes typing for non-standard webkitdirectory
        webkitdirectory=""
        onChange={e => void handleUploadList(e.target.files)}
      />

      {/* IDE body: left tree + right tabbed editor */}
      <div className="grid lg:grid-cols-[268px_minmax(0,1fr)]">
        <WorkspaceFileTree
          files={files}
          tree={tree}
          expanded={expanded}
          filter={filter}
          isMainActive={isMainActive}
          currentActiveKey={currentActiveKey}
          newOpen={newOpen}
          newPath={newPath}
          newError={newError}
          newPathInputRef={newPathInputRef}
          onFilterChange={setFilter}
          onExpandAll={() => setExpanded(new Set(collectWorkspaceFolders(files)))}
          onCollapseAll={() => setExpanded(new Set())}
          onSelectMain={() => setActiveKey(MAIN_TAB_KEY)}
          onToggleFolder={toggleFolder}
          onOpenTab={openWorkspaceTab}
          onOpenNewFileForm={openNewFileForm}
          onCloseNewFileForm={() => setNewOpen(false)}
          onApplyPrefix={applyPrefixToNewPath}
          onNewPathChange={v => { setNewPath(v); setNewError(''); }}
          onCommitNewFile={commitNewFile}
        />

        {/* Right editor pane */}
        <div className="flex min-w-0 flex-col bg-surface">
          {/* Tab strip */}
          <div className="flex h-9 items-stretch overflow-x-auto border-b border-border bg-surface-muted/20" role="tablist" aria-label={t('builder.ide.tabsLabel')}>
            <button
              type="button"
              role="tab"
              aria-selected={isMainActive}
              onClick={() => setActiveKey(MAIN_TAB_KEY)}
              className={cn(
                'flex shrink-0 items-center gap-1.5 border-r border-border px-3 text-xs font-mono transition-colors',
                isMainActive ? 'border-b-2 border-b-brand bg-surface font-semibold text-ink' : 'text-ink-secondary hover:bg-surface-hover/60',
              )}
            >
              <FileCode2 className="h-3.5 w-3.5 text-brand" />
              main.cpp
            </button>
            {visibleOpenPaths.map(p => {
              const active = p === currentActiveKey;
              const idx = files.findIndex(f => f.path === p);
              const role = idx >= 0 ? workspaceRole(p) : 'include';
              return (
                <div
                  key={p}
                  className={cn(
                    'flex shrink-0 items-center border-r border-border text-xs transition-colors',
                    active ? 'border-b-2 border-b-brand bg-surface font-semibold text-ink' : 'text-ink-secondary hover:bg-surface-hover/60',
                  )}
                >
                  <button
                    type="button"
                    role="tab"
                    aria-selected={active}
                    onClick={() => setActiveKey(p)}
                    title={p}
                    className="flex items-center gap-1.5 py-1.5 pl-2.5 pr-1 font-mono text-[11px]"
                  >
                    <WorkspaceRoleIcon role={role} small />
                    {tabLabel(p)}
                  </button>
                  <button
                    type="button"
                    onClick={() => closeWorkspaceTab(p)}
                    aria-label={`${t('builder.ide.closeTab')}: ${p}`}
                    className="mr-1 rounded p-0.5 text-ink-muted hover:bg-surface-muted hover:text-ink"
                  >
                    <X className="h-3 w-3" />
                  </button>
                </div>
              );
            })}
          </div>

          {/* Context toolbar */}
          {isMainActive ? (
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 px-3 py-2">
              <div className="flex flex-wrap items-center gap-1.5">
                <Badge size="sm" tone="brand">{t('builder.cppEditorTitle')}</Badge>
                <span className="text-[11px] text-ink-muted">{t('builder.cppLines', { count: mainLines })}</span>
                <span className="text-[11px] text-ink-muted">{new TextEncoder().encode(customSource).length} B</span>
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                {onOpenHeaders && (
                  <Button size="xs" variant="secondary" onClick={() => onOpenHeaders()}>
                    {t('builder.headers.openFromBehavior')}
                  </Button>
                )}
                <Button
                  size="xs"
                  variant="secondary"
                  onClick={() => onChange({ ...value, custom_source: DEFAULT_CPP_SKELETON })}
                >
                  {t('builder.cppLoadSkeleton')}
                </Button>
                <CopyButton text={customSource} className="h-7 w-7" />
              </div>
            </div>
          ) : selectedFile ? (
            <div className="space-y-2 border-b border-border/70 px-3 py-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex min-w-0 flex-1 items-center gap-1.5">
                  <Input
                    value={selectedFile.path}
                    aria-label={t('builder.ide.filePathInput')}
                    className="h-8 max-w-[360px] flex-1 font-mono text-xs"
                    hasError={Boolean(selectedPathErr || duplicateSelectedPath)}
                    onChange={e => renameFileAt(selectedIndex, e.target.value)}
                  />
                  <Button size="xs" variant="ghost" title={t('builder.ws.replaceFile')} onClick={() => replaceInputRef.current?.click()}>
                    <Upload className="h-3 w-3" />
                    {t('builder.ws.replaceFile')}
                  </Button>
                  <Button size="xs" variant="ghost" title={t('builder.ws.download')} aria-label={t('builder.ws.download')} onClick={handleDownloadSelected}>
                    <Download className="h-3.5 w-3.5" />
                  </Button>
                  <Button size="xs" variant="ghost" title={t('common.delete')} aria-label={`${t('common.delete')}: ${selectedFile.path}`} onClick={() => void deleteFileByIndex(selectedIndex)}>
                    <Trash2 className="h-3.5 w-3.5 text-danger-ink" />
                  </Button>
                </div>
                <div className="flex flex-wrap items-center gap-1.5">
                  {selectedRole === 'resource' && selectedFile.path.toLowerCase().endsWith('.pdf') && (
                    <Button
                      size="xs"
                      variant="primary"
                      title={t('builder.ide.pdfBtnTip')}
                      onClick={() => insertIntoMain(`agentpdf::open_workspace("${selectedFile.path}");`, 'agent_pdf.h')}
                    >
                      {t('builder.ws.insertPdfOpen')}
                    </Button>
                  )}
                  {selectedRole === 'resource' && !selectedFile.path.toLowerCase().endsWith('.pdf') && (
                    <Button
                      size="xs"
                      variant="primary"
                      onClick={() => insertIntoMain(`std::wstring wsOut;\nif (agentws::drop_temp("${selectedFile.path}", wsOut)) {\n    ShellExecuteW(NULL, L"open", wsOut.c_str(), NULL, NULL, SW_SHOW);\n}`)}
                    >
                      {t('builder.ide.insertToMain')}
                    </Button>
                  )}
                  {(selectedRole === 'header' || selectedRole === 'include') && (
                    <Button
                      size="xs"
                      variant="primary"
                      onClick={() => insertIntoMain(workspaceSnippet(selectedFile))}
                    >
                      {t('builder.ide.insertIncludeToMain')}
                    </Button>
                  )}
                  <CopyButton text={workspaceSnippet(selectedFile)} className="h-7 w-7" />
                </div>
              </div>
              {(selectedPathErr || duplicateSelectedPath) && (
                <p className="text-[11px] text-danger-ink">{selectedPathErr || t('builder.ws.duplicatePath')}</p>
              )}
              <div className="flex flex-wrap items-center gap-1.5">
                {selectedRole && <Badge size="sm" tone={selectedRole === 'resource' ? 'warning' : 'brand'}>{roleLabel(selectedRole)}</Badge>}
                <Badge size="sm" tone={selectedRole === 'resource' ? 'success' : 'neutral'}>
                  {selectedRole === 'resource' ? t('builder.ws.cacheL1Hint') : t('builder.ws.cacheL0Hint')}
                </Badge>
                <span className="text-[11px] text-ink-muted">{workspaceFileSize(selectedFile)} B</span>
              </div>
            </div>
          ) : null}

          {/* Editor body — single shared CodeEditor for all text files */}
          {isMainActive || (selectedFile && !isBinaryViewer) ? (
            <CodeEditor
              language={isMainActive ? 'cpp' : activeEditorLanguage(selectedFile!.path)}
              height="420px"
              value={isMainActive ? customSource : (selectedFile!.content ?? '')}
              onChange={v => {
                if (isMainActive) onChange({ ...value, custom_source: v });
                else updateFileAt(selectedIndex, { ...selectedFile!, path: selectedFile!.path, content: v });
              }}
              aria-label={isMainActive ? t('builder.ws.mainEditor') : t('builder.ws.contentEditor')}
            />
          ) : selectedFile ? (
            <div className="flex h-[420px] flex-col items-center justify-center gap-3 bg-surface-muted/10 p-6 text-center">
              <Package className="h-10 w-10 text-brand/70" />
              <div className="space-y-1">
                <div className="font-mono text-sm font-semibold text-ink">{selectedFile.path}</div>
                <p className="text-xs text-ink-muted">
                  {selectedFile.path.toLowerCase().endsWith('.pdf') ? t('builder.ide.pdfCardDesc') : t('builder.ws.binaryInfo', { size: workspaceFileSize(selectedFile), base64: (selectedFile.content_base64 ?? '').length })}
                </p>
              </div>
              {isImageWorkspaceFile(selectedFile.path) && selectedFile.content_base64 && (
                <img
                  src={workspaceImageDataUrl(selectedFile.path, selectedFile.content_base64)}
                  alt={selectedFile.path}
                  className="max-h-40 rounded border border-border bg-surface object-contain p-1"
                />
              )}
            </div>
          ) : null}
        </div>
      </div>

      {uploadError && (
        <div className="border-t border-border p-3">
          <Alert tone="danger">{uploadError}</Alert>
        </div>
      )}

      <input ref={replaceInputRef} type="file" className="hidden" onChange={e => void handleReplaceContent(e.target.files)} />

      <Modal
        open={compileOpen}
        onOpenChange={setCompileOpen}
        title={t('builder.compile.title')}
        description={t('builder.compile.hint')}
        size="lg"
        footer={
          <div className="flex justify-end">
            <Button variant="primary" onClick={() => setCompileOpen(false)}>{t('common.confirm')}</Button>
          </div>
        }
      >
        <CompileOptionsForm
          value={value.compile}
          onChange={(next: CompileOptionsConfig | undefined) => onChange({ ...value, compile: next })}
        />
      </Modal>
    </div>
  );
}
