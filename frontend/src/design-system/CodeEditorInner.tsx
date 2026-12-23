import { forwardRef, useEffect, useImperativeHandle, useRef } from 'react';
import { EditorState, Compartment, Transaction, type Extension } from '@codemirror/state';
import { EditorView, keymap, lineNumbers, highlightActiveLine, highlightActiveLineGutter, placeholder as cmPlaceholder } from '@codemirror/view';
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands';
import { bracketMatching, defaultHighlightStyle, foldGutter, foldKeymap, indentOnInput, syntaxHighlighting } from '@codemirror/language';
import { searchKeymap, highlightSelectionMatches } from '@codemirror/search';
import { closeBrackets, closeBracketsKeymap } from '@codemirror/autocomplete';
import { useAppearance } from '@/lib/appearance';
import { cn } from '@/lib/cn';

export type CodeLanguage = 'cpp' | 'html' | 'plain';
export interface CodeEditorHandle { insertAtCursor: (text: string) => void; focus: () => void }
export interface CodeEditorProps {
  value: string; onChange: (value: string) => void; language?: CodeLanguage;
  readOnly?: boolean; placeholder?: string; height?: string; className?: string;
}

const lightTheme = EditorView.theme({
  '&': { backgroundColor: '#ffffff', color: '#0f172a', fontSize: 'var(--editor-font-size, 13px)', fontFamily: 'var(--font-mono)' },
  '.cm-content': { caretColor: '#4f46e5', padding: '10px 0' },
  '.cm-gutters': { backgroundColor: '#f8fafc', color: '#94a3b8', borderRight: '1px solid rgba(15, 23, 42, 0.08)' },
  '.cm-activeLine': { backgroundColor: 'rgba(79, 70, 229, 0.045)' },
  '.cm-activeLineGutter': { backgroundColor: 'rgba(79, 70, 229, 0.08)', color: '#4f46e5' },
  '&.cm-focused': { outline: 'none' },
}, { dark: false });

const darkBaseTheme = EditorView.theme({
  '&': { backgroundColor: '#0d0d11', fontSize: 'var(--editor-font-size, 13px)', fontFamily: 'var(--font-mono)' },
  '.cm-content': { padding: '10px 0' },
  '.cm-gutters': { backgroundColor: '#121217', borderRight: '1px solid rgba(255, 255, 255, 0.08)' },
  '&.cm-focused': { outline: 'none' },
}, { dark: true });

let darkThemePromise: Promise<Extension> | null = null;
function loadDarkThemeExtension(): Promise<Extension> {
  darkThemePromise ??= import('@codemirror/theme-one-dark').then(m => [m.oneDark, darkBaseTheme]);
  return darkThemePromise;
}

async function loadLanguageExtension(language: CodeLanguage): Promise<Extension> {
  if (language === 'cpp') return (await import('@codemirror/lang-cpp')).cpp();
  if (language === 'html') return (await import('@codemirror/lang-html')).html();
  return [];
}

const CodeEditorInner = forwardRef<CodeEditorHandle, CodeEditorProps>(function CodeEditorInner(
  { value, onChange, language = 'plain', readOnly = false, placeholder, height = '380px', className },
  ref,
) {
  const { resolvedTheme } = useAppearance();
  const hostRef = useRef<HTMLDivElement | null>(null);
  const viewRef = useRef<EditorView | null>(null);
  const onChangeRef = useRef(onChange);
  const lastEmittedDocRef = useRef<string>(value);
  const compsRef = useRef<{ theme: Compartment; lang: Compartment; ro: Compartment; placeholder: Compartment } | null>(null);
  compsRef.current ??= { theme: new Compartment(), lang: new Compartment(), ro: new Compartment(), placeholder: new Compartment() };

  useImperativeHandle(ref, () => ({
    insertAtCursor(text: string) {
      const view = viewRef.current;
      if (!view || view.state.readOnly) return;
      const { from, to } = view.state.selection.main;
      view.dispatch({ changes: { from, to, insert: text }, selection: { anchor: from + text.length }, scrollIntoView: true });
      view.focus();
    },
    focus() { viewRef.current?.focus(); },
  }), []);

  useEffect(() => { onChangeRef.current = onChange; }, [onChange]);

  useEffect(() => {
    const host = hostRef.current;
    if (!host) return;
    const { theme: themeComp, lang: langComp, ro: roComp, placeholder: placeholderComp } = compsRef.current!;
    lastEmittedDocRef.current = value;
    const view = new EditorView({
      parent: host,
      state: EditorState.create({
        doc: value,
        extensions: [
          lineNumbers(), foldGutter(), highlightActiveLine(), highlightActiveLineGutter(),
          history(), indentOnInput(), bracketMatching(), closeBrackets(), highlightSelectionMatches(),
          syntaxHighlighting(defaultHighlightStyle, { fallback: true }),
          keymap.of([...closeBracketsKeymap, ...defaultKeymap, ...searchKeymap, ...historyKeymap, ...foldKeymap, indentWithTab]),
          placeholderComp.of(placeholder ? cmPlaceholder(placeholder) : []),
          langComp.of([]),
          themeComp.of(resolvedTheme === 'dark' ? darkBaseTheme : lightTheme),
          roComp.of(EditorState.readOnly.of(readOnly)),
          EditorView.updateListener.of(u => {
            if (u.docChanged) {
              const next = u.state.doc.toString();
              lastEmittedDocRef.current = next;
              onChangeRef.current(next);
            }
          }),
        ],
      }),
    });
    viewRef.current = view;
    return () => { view.destroy(); viewRef.current = null; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    const view = viewRef.current;
    if (!view || value === lastEmittedDocRef.current) return;
    const current = view.state.doc.toString();
    lastEmittedDocRef.current = value;
    if (value !== current) {
      view.dispatch({ changes: { from: 0, to: current.length, insert: value }, annotations: Transaction.addToHistory.of(false) });
    }
  }, [value]);

  useEffect(() => {
    let cancelled = false;
    if (resolvedTheme !== 'dark') {
      viewRef.current?.dispatch({ effects: compsRef.current!.theme.reconfigure(lightTheme) });
      return;
    }
    viewRef.current?.dispatch({ effects: compsRef.current!.theme.reconfigure(darkBaseTheme) });
    void loadDarkThemeExtension()
      .then(ext => { if (!cancelled) viewRef.current?.dispatch({ effects: compsRef.current!.theme.reconfigure(ext) }); })
      .catch(() => {});
    return () => { cancelled = true; };
  }, [resolvedTheme]);

  useEffect(() => {
    let cancelled = false;
    void loadLanguageExtension(language)
      .then(ext => { if (!cancelled) viewRef.current?.dispatch({ effects: compsRef.current!.lang.reconfigure(ext) }); })
      .catch(() => {});
    return () => { cancelled = true; };
  }, [language]);

  useEffect(() => {
    viewRef.current?.dispatch({ effects: compsRef.current!.ro.reconfigure(EditorState.readOnly.of(readOnly)) });
  }, [readOnly]);

  useEffect(() => {
    viewRef.current?.dispatch({ effects: compsRef.current!.placeholder.reconfigure(placeholder ? cmPlaceholder(placeholder) : []) });
  }, [placeholder]);

  return (
    <div
      ref={hostRef} style={{ height }}
      className={cn('w-full overflow-hidden rounded-lg border border-border-strong bg-surface [&_.cm-editor]:h-full [&_.cm-scroller]:overflow-auto [&_.cm-scroller]:overscroll-contain', className)}
    />
  );
});

export default CodeEditorInner;
