import { useCallback, useRef, useState, type DragEvent } from 'react';

export interface UseFileDropOptions {
  disabled?: boolean;
  requireFiles?: boolean;
  onDropFiles: (files: FileList) => void;
}

export function useFileDrop<T extends HTMLElement = HTMLDivElement>({
  disabled = false,
  requireFiles = false,
  onDropFiles,
}: UseFileDropOptions) {
  const [dragActive, setDragActive] = useState(false);
  const depthRef = useRef(0);

  const accepts = (e: DragEvent<T>) =>
    !disabled && (!requireFiles || Array.from(e.dataTransfer?.types ?? []).includes('Files'));

  const reset = useCallback(() => {
    depthRef.current = 0;
    setDragActive(false);
  }, []);

  const dragProps = {
    onDragEnter: (e: DragEvent<T>) => {
      if (!accepts(e)) return;
      e.preventDefault();
      depthRef.current += 1;
      setDragActive(true);
    },
    onDragOver: (e: DragEvent<T>) => {
      if (!accepts(e)) return;
      e.preventDefault();
      if (!dragActive) setDragActive(true);
    },
    onDragLeave: (e: DragEvent<T>) => {
      e.preventDefault();
      depthRef.current = Math.max(0, depthRef.current - 1);
      if (depthRef.current === 0) setDragActive(false);
    },
    onDrop: (e: DragEvent<T>) => {
      e.preventDefault();
      depthRef.current = 0;
      setDragActive(false);
      if (disabled) return;
      const files = e.dataTransfer?.files;
      if (files && files.length > 0) onDropFiles(files);
    },
  };

  return { dragActive, dragProps, reset };
}
