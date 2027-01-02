import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { ReactNode } from 'react';
import { renderWithProviders } from '@/test/renderWithProviders';
import { BehaviorWorkspaceIde } from './BehaviorWorkspaceIde';
import type { BehaviorProfileConfig } from '@/api/builder';

vi.mock('@/design-system', async importOriginal => {
  const actual = await importOriginal<typeof import('@/design-system')>();
  return {
    ...actual,
    CodeEditor: (props: { value: string; onChange: (v: string) => void; 'aria-label'?: string }) => (
      <textarea
        aria-label={props['aria-label'] ?? 'mock-code-editor'}
        value={props.value}
        onChange={e => props.onChange(e.target.value)}
      />
    ),
    Select: (props: {
      value: string; onValueChange: (v: string) => void; ariaLabel?: string;
      options: Array<{ value: string; label: string }>;
    }) => (
      <select aria-label={props.ariaLabel} value={props.value} onChange={e => props.onValueChange(e.target.value)}>
        {props.options.map(o => <option key={o.value} value={o.value}>{o.label}</option>)}
      </select>
    ),
    Modal: ({ open, title, children, footer }: { open: boolean; title: ReactNode; children: ReactNode; footer?: ReactNode }) =>
      open ? <div role="dialog">{typeof title === 'string' ? <h2>{title}</h2> : title}{children}{footer}</div> : null,
  };
});

const initialCfg: BehaviorProfileConfig = {
  schema_version: 1,
  custom_source: '#include "agent_runtime.h"\nint main() { return 0; }\n',
  files: [
    { path: 'include/util.h', content: '#pragma once\nint util();\n' },
    { path: 'src/util.cpp', content: '#include "include/util.h"\nint util() { return 1; }\n' },
    { path: 'resources/decoy.pdf', content_base64: btoa('%PDF-demo') },
  ],
};

function renderIde(initial = initialCfg) {
  const changes: BehaviorProfileConfig[] = [];
  function Harness() {
    const [cfg, setCfg] = useState(initial);
    return (
      <BehaviorWorkspaceIde
        value={cfg}
        onChange={next => {
          changes.push(next);
          setCfg(next);
        }}
      />
    );
  }
  renderWithProviders(<Harness />);
  return changes;
}

describe('BehaviorWorkspaceIde unified IDE', () => {
  it('edits main.cpp and workspace files in one shared editor without losing content', async () => {
    renderIde();
    const mainEditor = screen.getByLabelText<HTMLTextAreaElement>('主行为源码编辑器');
    expect(mainEditor.value).toContain('agent_runtime.h');

    const editedMain = '#include "agent_runtime.h"\n#include "include/util.h"\nint main() { return util(); }\n';
    fireEvent.change(mainEditor, { target: { value: editedMain } });
    expect(screen.getByLabelText<HTMLTextAreaElement>('主行为源码编辑器').value).toBe(editedMain);

    await userEvent.setup().click(screen.getByRole('button', { name: /^util\.h/ }));
    const wsEditor = screen.getByLabelText<HTMLTextAreaElement>('工作区文件内容编辑器');
    expect(wsEditor.value).toContain('#pragma once');

    fireEvent.change(wsEditor, { target: { value: '#pragma once\nint util2();\n' } });

    await userEvent.setup().click(screen.getByRole('tab', { name: /main\.cpp/ }));
    expect(screen.getByLabelText<HTMLTextAreaElement>('主行为源码编辑器').value).toBe(editedMain);

    await userEvent.setup().click(screen.getByRole('button', { name: /^util\.h/ }));
    expect(screen.getByLabelText<HTMLTextAreaElement>('工作区文件内容编辑器').value).toBe('#pragma once\nint util2();\n');
  });

  it('inserts PDF drop-and-open code into main.cpp and auto-switches to main tab', async () => {
    renderIde();
    await userEvent.setup().click(screen.getByRole('button', { name: /^decoy\.pdf/ }));
    expect(screen.getByText(/内嵌进 EXE 的 RT_RCDATA/)).toBeInTheDocument();

    await userEvent.setup().click(screen.getByRole('button', { name: '插入 PDF 释放并打开' }));
    const mainEditor = screen.getByLabelText<HTMLTextAreaElement>('主行为源码编辑器');
    expect(mainEditor.value).toContain('#include "agent_pdf.h"');
    expect(mainEditor.value).toContain('agentpdf::open_workspace("resources/decoy.pdf");');
    expect(screen.getByRole('tab', { name: /main\.cpp/, selected: true })).toBeInTheDocument();
  });

  it('inserts header include into main and switches view to main editor', async () => {
    renderIde();
    await userEvent.setup().click(screen.getByRole('button', { name: /^util\.h/ }));
    await userEvent.setup().click(screen.getByRole('button', { name: '插入 #include 到 main' }));
    expect(screen.getByLabelText<HTMLTextAreaElement>('主行为源码编辑器').value).toContain('#include "include/util.h"');
  });

  it('filters tree, pins main.cpp and creates a new file opened in a tab', async () => {
    renderIde();
    const filterInput = screen.getByLabelText('筛选工作区文件');
    fireEvent.change(filterInput, { target: { value: 'decoy' } });
    expect(screen.getByRole('button', { name: /^decoy\.pdf/ })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^util\.h/ })).not.toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /main\.cpp/ })).toBeInTheDocument();

    fireEvent.change(filterInput, { target: { value: '' } });
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: '新建文件' }));
    const pathInput = screen.getByLabelText('新文件相对路径');
    fireEvent.change(pathInput, { target: { value: 'src/new_helper.cpp' } });
    await user.click(screen.getByRole('button', { name: '确认' }));

    expect(await screen.findByRole('tab', { name: /new_helper\.cpp/, selected: true })).toBeInTheDocument();
    expect(screen.getByLabelText('工作区文件内容编辑器')).toBeInTheDocument();
  });

  it('opens compile options modal and updates compile settings without cluttering main view', async () => {
    renderIde();
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: /编译参数/ }));
    const dialog = await screen.findByRole('dialog');
    const stdSelect = within(dialog).getByLabelText('C++ 标准');
    fireEvent.change(stdSelect, { target: { value: 'c++20' } });
    await waitFor(() => {
      expect(within(dialog).getByLabelText<HTMLSelectElement>('C++ 标准').value).toBe('c++20');
    });
    await user.click(within(dialog).getByRole('button', { name: '确认' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(screen.getByLabelText('主行为源码编辑器')).toBeInTheDocument();
  });
});
