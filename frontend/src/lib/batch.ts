interface BatchResult { succeeded: number; failed: number; firstError: unknown }

export async function runBatchAction<T>(
  items: readonly T[],
  fn: (item: T, index: number) => Promise<unknown>,
  onProgress?: (done: number, total: number, item: T) => void,
): Promise<BatchResult> {
  let succeeded = 0, failed = 0;
  let firstError: unknown = null;
  for (let i = 0; i < items.length; i++) {
    const item = items[i]!;
    onProgress?.(i, items.length, item);
    try { await fn(item, i); succeeded++; } catch (err) { failed++; if (firstError === null) firstError = err; }
    onProgress?.(i + 1, items.length, item);
  }
  return { succeeded, failed, firstError };
}
