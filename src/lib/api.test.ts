import { describe, expect, it } from "vitest";
import { codeFromScan, normalizeCode } from "./api";

describe("normalizeCode", () => {
  it.each([
    ["k2m-9p4", "K2M9P4"],
    [" ab cd ef ", "ABCDEF"],
    ["a0b1cd", "AOBICD"], // look-alikes map to the letters codes use
  ])("%s becomes %s", (input, want) => {
    expect(normalizeCode(input)).toBe(want);
  });
});

describe("codeFromScan", () => {
  it.each([
    ["http://192.168.1.20:8080/join/K2M9P4", "K2M9P4"],
    ["https://karaoke.example/join/k2m9p4?x=1", "K2M9P4"],
    ["K2M9P4", "K2M9P4"],
    ["https://example.com/menu", null],
    ["hello world", null],
  ])("%s gives %s", (text, want) => {
    expect(codeFromScan(text)).toBe(want);
  });
});
