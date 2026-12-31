import { describe, expect, it, vi } from "vitest";
import { retryWhile } from "./retry";

describe("retryWhile", () => {
  it("retries a failing call with growing delays until it succeeds", async () => {
    const fn = vi.fn().mockRejectedValueOnce(new Error("wifi")).mockRejectedValueOnce(new Error("wifi")).mockResolvedValue("ok");
    const onFail = vi.fn();
    const result = await retryWhile(fn, () => true, { baseMs: 5, onFail });
    expect(result).toBe("ok");
    expect(fn).toHaveBeenCalledTimes(3);
    expect(onFail).toHaveBeenCalledTimes(2);
  });

  it("stops retrying when the condition no longer holds", async () => {
    const fn = vi.fn().mockRejectedValue(new Error("down"));
    let still = true;
    const p = retryWhile(fn, () => still, { baseMs: 5 });
    setTimeout(() => (still = false), 12);
    await expect(p).resolves.toBeUndefined();
    expect(fn.mock.calls.length).toBeGreaterThanOrEqual(1);
  });
});
