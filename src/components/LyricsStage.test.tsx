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
    render(<LyricsStage lyrics={lyrics} timeMs={() => 1000} style="rolling" />);
    const syllable = screen.getByText("heart");
    expect(syllable.className).toContain("whitespace-pre-wrap");
    expect(syllable.closest("p")?.className).toMatch(/\bwrap-break-word\b/);
  });

  // Lines slide up a slot when the song moves on, which needs each line to
  // stay the same element as it goes from "next" to "now" to "just sung".
  it("keeps a line's element as it moves up a slot", async () => {
    let now = 1000;
    render(<LyricsStage lyrics={lyrics} timeMs={() => now} style="rolling" />);
    const row = screen.getByText("Love of my life").closest("[data-row]");
    expect(row).toHaveAttribute("data-slot", "next");

    now = 5100;
    await act(() => new Promise((r) => setTimeout(r, 50)));
    expect(screen.getByText("Love of my life").closest("[data-row]")).toBe(row);
    expect(row).toHaveAttribute("data-slot", "current");
    expect(screen.getByText("Can't you see").closest("[data-row]")).toHaveAttribute("data-slot", "next");
  });

  describe("two lines", () => {
    const four: Lyrics = { ...lyrics, lines: [...lyrics.lines, { s: [{ t: 9000, text: "Bring it back" }] }] };
    const place = (text: string) => screen.getByText(text).closest("[data-row]")?.getAttribute("data-place");
    const wait = () => act(() => new Promise((r) => setTimeout(r, 50)));

    it("shows the sung line and the next one at the same size", () => {
      render(<LyricsStage lyrics={four} timeMs={() => 1000} style="twoLine" />);
      expect(place("heart")).toBe("top");
      expect(place("Love of my life")).toBe("bottom");
      const rows = document.querySelectorAll("[data-row]");
      expect(rows).toHaveLength(2);
      expect(rows[0].className).toBe(rows[1].className);
    });

    // Once singing moves to the bottom line, the top one makes way for the
    // line after it, and the bottom line stays where it is.
    it("replaces the line that was just sung, keeping the other in place", async () => {
      let now = 1000;
      render(<LyricsStage lyrics={four} timeMs={() => now} style="twoLine" />);
      const bottom = screen.getByText("Love of my life").closest("[data-row]");

      now = 5100;
      await wait();
      expect(screen.queryByText("heart")).toBeNull();
      expect(place("Can't you see")).toBe("top");
      expect(screen.getByText("Love of my life").closest("[data-row]")).toBe(bottom);

      now = 7100;
      await wait();
      expect(place("Can't you see")).toBe("top");
      expect(place("Bring it back")).toBe("bottom");
    });

    it("fills only the line being sung", async () => {
      render(<LyricsStage lyrics={four} timeMs={() => 2000} style="twoLine" />);
      await wait();
      expect(screen.getByText("You've").style.getPropertyValue("--p")).toBe("1");
      expect(screen.getByText("Love of my life").style.getPropertyValue("--p")).toBe("0");
    });
  });
});
