/**
 * Calls fn until it succeeds, waiting baseMs, 2×, 4×… (up to maxMs) between
 * tries, as long as shouldRetry() holds. Returns fn's result, or undefined
 * when it gave up because shouldRetry() turned false.
 */
export async function retryWhile<T>(
  fn: () => Promise<T>,
  shouldRetry: (err?: unknown) => boolean,
  { baseMs = 1000, maxMs = 15000, onFail }: { baseMs?: number; maxMs?: number; onFail?: (attempt: number, err: unknown) => void } = {},
): Promise<T | undefined> {
  let delay = baseMs;
  for (let attempt = 1; ; attempt++) {
    try {
      return await fn();
    } catch (err) {
      onFail?.(attempt, err);
      if (!shouldRetry(err)) return undefined;
      await new Promise((r) => setTimeout(r, delay));
      if (!shouldRetry()) return undefined;
      delay = Math.min(delay * 2, maxMs);
    }
  }
}
