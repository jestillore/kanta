import { describe, expect, it } from "vitest";
import type { Lyrics } from "./api";
import { lineText, lyricPosition } from "./lyrics";

const lyrics: Lyrics = {
  source: "kar",
  durationMs: 10000,
  lines: [
    { s: [{ t: 1000, text: "Twin" }, { t: 1500, text: "kle " }, { t: 2000, text: "star" }] },
    { s: [{ t: 4000, text: "How " }, { t: 4500, text: "I" }] },
  ],
};

describe("lyricPosition", () => {
  it.each([
    // [time, line, progress]
    [0, 0, [0, 0, 0]],
    [1250, 0, [0.5, 0, 0]],
    [1750, 0, [1, 0.5, 0]],
    [2300, 0, [1, 1, 0.5]],
    [3800, 1, [0, 0]], // next line shows a little before it starts
    [4250, 1, [0.5, 0]],
    [9000, 1, [1, 1]],
  ])("at %i ms is on line %i with fill %j", (time, line, progress) => {
    const pos = lyricPosition(lyrics, time);
    expect(pos.line).toBe(line);
    expect(pos.progress.map((p) => Math.round(p * 100) / 100)).toEqual(progress);
  });

  it("handles a song without lines", () => {
    expect(lyricPosition({ ...lyrics, lines: [] }, 500)).toEqual({ line: 0, progress: [], gapMs: 0, inBreak: false, upcoming: 0 });
  });

  it("joins syllables into line text", () => {
    expect(lineText(lyrics.lines[0])).toBe("Twinkle star");
    expect(lineText(undefined)).toBe("");
  });
});

describe("lyricPosition during an instrumental break", () => {
  const withSolo: Lyrics = {
    source: "kar",
    durationMs: 40000,
    lines: [
      { s: [{ t: 1000, text: "verse " }, { t: 1500, text: "one" }] },
      { s: [{ t: 25000, text: "verse " }, { t: 25500, text: "two" }] },
    ],
  };

  it("reports the time until the next line once the current one is sung", () => {
    const pos = lyricPosition(withSolo, 10000);
    expect(pos.gapMs).toBe(15000);
  });

  it("reports the time until the first line before singing starts", () => {
    expect(lyricPosition(withSolo, 0).gapMs).toBe(1000);
  });

  it("reports no gap while a line is being sung", () => {
    expect(lyricPosition(withSolo, 1200).gapMs).toBe(0);
    expect(lyricPosition(withSolo, 1200).inBreak).toBe(false);
  });

  it("marks long pauses as breaks and short ones not", () => {
    expect(lyricPosition(withSolo, 10000)).toMatchObject({ inBreak: true, line: 0, upcoming: 1 });
    // The first fixture has a 1.4 s pause between its lines: not a break.
    expect(lyricPosition(lyrics, 3000)).toMatchObject({ inBreak: false, gapMs: 1000 });
  });
});
