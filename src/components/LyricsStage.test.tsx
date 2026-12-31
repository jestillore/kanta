import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import "@/i18n";
import type { Lyrics } from "@/lib/api";
import { LyricsStage } from "./LyricsStage";

const words = ["You've ", "bro", "ken ", "my ", "heart ", "and ", "now ", "you ", "leave ", "me"];
const lyrics: Lyrics = {
  source: "lyric",
  durationMs: 10_000,
  lines: [
    { s: words.map((text, i) => ({ t: i * 300, text })) },
    { s: [{ t: 5000, text: "Love of my life" }] },
    { s: [{ t: 7000, text: "Can't you see" }] },
  ],
};

afterEach(cleanup);

describe("LyricsStage", () => {
  // jsdom has no layout, so this checks the cause: the sung line is made of
  // one span per syllable, and `white-space: pre` on them keeps the spaces but
  // also forbids breaking there, so a long line ran off both sides of the screen.
  it("lets a long sung line wrap at its spaces", () => {
    render(<LyricsStage lyrics={lyrics} timeMs={() => 1000} />);
    const syllable = screen.getByText("heart");
    expect(syllable.className).toContain("whitespace-pre-wrap");
    expect(syllable.closest("p")?.className).toMatch(/\bwrap-break-word\b/);
  });

  // Lines slide up a slot when the song moves on, which needs each line to
  // stay the same element as it goes from "next" to "now" to "just sung".
  it("keeps a line's element as it moves up a slot", async () => {
    let now = 1000;
    render(<LyricsStage lyrics={lyrics} timeMs={() => now} />);
    const row = screen.getByText("Love of my life").closest("[data-row]");
    expect(row).toHaveAttribute("data-slot", "next");

    now = 5100;
    await act(() => new Promise((r) => setTimeout(r, 50)));
    expect(screen.getByText("Love of my life").closest("[data-row]")).toBe(row);
    expect(row).toHaveAttribute("data-slot", "current");
    expect(screen.getByText("Can't you see").closest("[data-row]")).toHaveAttribute("data-slot", "next");
  });
});
