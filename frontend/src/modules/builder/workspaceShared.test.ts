import { describe, expect, it } from 'vitest';
import {
  browserFileToWorkspaceFile, buildWorkspaceTree, canonicalStringify, collectWorkspaceFolders,
  decodeBase64Bytes, insertSnippetIntoSource, normalizeBehaviorConfigClient,
  validateBehaviorWorkspaceClient, validateWorkspaceFilesClient, validateWorkspacePathClient,
} from './workspaceShared';
import type { BehaviorProfileConfig, WorkspaceFile } from '@/api/builder';

function toB64(bytes: number[]): string {
  return btoa(String.fromCharCode(...bytes));
}

describe('workspaceShared', () => {
  it('builds a nested directory tree with directories first and stable file indices', () => {
    const files: WorkspaceFile[] = [
      { path: 'src/calc.cpp', content: 'int f(){return 1;}' },
      { path: 'include/sub/a.h', content: '#pragma once' },
      { path: 'include/util.h', content: '#pragma once' },
      { path: 'resources/decoy.pdf', content_base64: toB64([1, 2, 3]) },
      { path: 'root.txt', content: 'hi' },
    ];
    const tree = buildWorkspaceTree(files);
    expect(tree.map(n => `${n.kind}:${n.name}`)).toEqual([
      'dir:include', 'dir:resources', 'dir:src', 'file:root.txt',
    ]);
    const includeDir = tree[0]!;
    expect(includeDir.kind).toBe('dir');
    if (includeDir.kind === 'dir') {
      expect(includeDir.children.map(c => c.name)).toEqual(['sub', 'util.h']);
      const sub = includeDir.children[0]!;
      if (sub.kind === 'dir') {
        expect(sub.path).toBe('include/sub');
        expect(sub.children[0]).toMatchObject({ kind: 'file', name: 'a.h', index: 1 });
      }
    }
    expect(collectWorkspaceFolders(files).sort()).toEqual(['include', 'include/sub', 'resources', 'src']);
  });

  it('validates workspace paths and file set conflicts', () => {
    expect(validateWorkspacePathClient('include/a/b.h')).toBeNull();
    expect(validateWorkspacePathClient('resources/decoy.pdf')).toBeNull();
    for (const bad of ['../a.h', 'a//b.h', 'C:/x.h', 'a\\b.h', 'CON', 'nul.txt', 'agent_runtime.h', 'agent.cpp', '/abs.h', 'a/./b.h']) {
      expect(validateWorkspacePathClient(bad), bad).not.toBeNull();
    }

    expect(validateWorkspaceFilesClient([
      { path: 'A.h', content: '1' }, { path: 'a.h', content: '2' },
    ])).toContain('Duplicate');
    expect(validateWorkspaceFilesClient([
      { path: 'inc', content: '1' }, { path: 'inc/a.h', content: '2' },
    ])).toContain('parent folder');
    expect(validateWorkspaceFilesClient([
      { path: 'bin.pdf', content_base64: toB64([0, 255, 16]) },
    ])).toBeNull();
  });

  it('decodes base64 with padding and line breaks', () => {
    const raw = new Uint8Array([0, 1, 2, 253, 254, 255, 37, 80, 68, 70]);
    const b64 = toB64(Array.from(raw));
    const wrapped = b64.slice(0, 6) + '\n' + b64.slice(6);
    expect(Array.from(decodeBase64Bytes(wrapped))).toEqual(Array.from(raw));
  });

  it('validates compile options allowlist rules', () => {
    const wrap = (compile: BehaviorProfileConfig['compile']) =>
      validateBehaviorWorkspaceClient({ schema_version: 1, custom_source: 'int main(){}', compile });
    expect(wrap({ std: 'c++20', defines: ['FOO=1'], libraries: ['crypt32'] })).toBeNull();
    expect(wrap({ flags_preset: ['-fplugin=/tmp/x.so'] })).not.toBeNull();
    expect(wrap({ defines: ['FOO=1 -specs=x'] })).not.toBeNull();
    expect(wrap({ defines: ['FOO=1', 'FOO=2'] })).not.toBeNull();
    expect(wrap({ libraries: ['-lfoo'] })).not.toBeNull();
    expect(wrap({ include_dirs: ['resources'] })).not.toBeNull();
  });

  it('normalizes behavior config without losing files/compile and canonicalizes JSON keys', () => {
    const norm = normalizeBehaviorConfigClient({
      schema_version: 1,
      custom_source: 'int main(){return 0;}',
      compile: { std: 'c++20', flags_preset: ['fno-rtti', 'fno-rtti'] },
      files: [{ path: 'include\\a.h', content: '#pragma once', size: 10, sha256: 'deadbeef' }],
    });
    expect(norm.compile).toEqual({ std: 'c++20', optimization: 'O2', subsystem: 'windows', flags_preset: ['fno-rtti'] });
    expect(norm.files).toEqual([{ path: 'include/a.h', content: '#pragma once' }]);
    expect(canonicalStringify({ b: 1, a: { d: 2, c: 3 } })).toBe(canonicalStringify({ a: { c: 3, d: 2 }, b: 1 }));
  });

  it('inserts include snippets into include block and runtime snippets inside main()', () => {
    const src = '#include "agent_runtime.h"\n\nint main() {\n    return 0;\n}\n';
    const withInclude = insertSnippetIntoSource(src, '#include "include/a.h"');
    expect(withInclude.indexOf('#include "include/a.h"')).toBeGreaterThan(withInclude.indexOf('agent_runtime.h'));
    expect(withInclude.indexOf('#include "include/a.h"')).toBeLessThan(withInclude.indexOf('int main()'));

    const withCall = insertSnippetIntoSource(src, 'agentws::exists("resources/a.pdf");');
    expect(withCall.indexOf('agentws::exists')).toBeGreaterThan(withCall.indexOf('int main()'));
    expect(withCall.indexOf('agentws::exists')).toBeLessThan(withCall.indexOf('return 0;'));
  });

  it('converts binary File uploads to base64 content_base64 and text headers to content', async () => {
    const pdfFile = new File([new Uint8Array([0x25, 0x50, 0, 0xff])], 'notice.pdf', { type: 'application/pdf' });
    const pdfWs = await browserFileToWorkspaceFile(pdfFile, 'resources/notice.pdf');
    expect(pdfWs.path).toBe('resources/notice.pdf');
    expect(pdfWs.content_base64).toBeTruthy();
    expect(Array.from(decodeBase64Bytes(pdfWs.content_base64!))).toEqual([0x25, 0x50, 0, 0xff]);

    const hFile = new File(['#pragma once\n'], 'util.h', { type: 'text/plain' });
    const hWs = await browserFileToWorkspaceFile(hFile, 'include/util.h');
    expect(hWs).toEqual({ path: 'include/util.h', content: '#pragma once\n' });
  });
});
