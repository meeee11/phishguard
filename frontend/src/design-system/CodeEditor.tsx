import { forwardRef, lazy, Suspense } from 'react';
import type { CodeEditorHandle, CodeEditorProps } from './CodeEditorInner';
import { Skeleton } from './Feedback';

const LazyCodeEditor = lazy(() => import('./CodeEditorInner'));
export type { CodeEditorHandle, CodeEditorProps, CodeLanguage } from './CodeEditorInner';

export const CodeEditor = forwardRef<CodeEditorHandle, CodeEditorProps>(function CodeEditor(props, ref) {
  return (
    <Suspense
      fallback={
        <div style={{ height: props.height ?? '380px' }} className="flex flex-col gap-2 rounded-lg border border-border-strong bg-surface p-4">
          <Skeleton className="h-4 w-1/3" /><Skeleton className="h-4 w-2/3" /><Skeleton className="h-4 w-1/2" />
        </div>
      }
    >
      <LazyCodeEditor ref={ref} {...props} />
    </Suspense>
  );
});
