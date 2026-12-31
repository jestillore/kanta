import { describe, expect, it } from "vitest";
import { randomScore } from "./score";

describe("randomScore", () => {
  it("covers 85 to 100, both included", () => {
    expect(randomScore(() => 0)).toBe(85);
    expect(randomScore(() => 0.9999999)).toBe(100);
    for (let i = 0; i < 1000; i++) {
      const s = randomScore();
      expect(Number.isInteger(s) && s >= 85 && s <= 100).toBe(true);
    }
  });
});
