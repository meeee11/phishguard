export interface BatchResult { succeeded: number; failed: number; firstError: unknown }

export async function runBatchAction<T>(items: readonly T[], fn: (item: T) => Promise<unknown>): Promise<BatchResult> {
  let succeeded = 0, failed = 0;
  let firstError: unknown = null;
  for (const item of items) {
    try { await fn(item); succeeded++; } catch (err) { failed++; if (firstError === null) firstError = err; }
  }
  return { succeeded, failed, firstError };
}
