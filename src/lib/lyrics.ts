import type { LyricLine, Lyrics } from "./api";

export type LyricPosition = {
  /** Index of the line being sung, or of the line last sung during a pause. */
  line: number;
  /** For each syllable of that line, how much is sung: 0..1. */
  progress: number[];
  /** Milliseconds until the next line starts, when nothing is being sung; else 0. */
  gapMs: number;
  /** True during the intro and during breaks long enough to show a countdown. */
  inBreak: boolean;
  /** Index of the line to read ahead: the next one to be sung. */
  upcoming: number;
};

/** Pauses longer than this between lines count as instrumental breaks. */
export const BREAK_MS = 4000;

/** How long a syllable takes to fill when it is the last one of its line. */
const LAST_SYLLABLE_MS = 600;
/** Show the next line this early, so singers can read ahead. */
const LEAD_MS = 250;

function lineStart(line: LyricLine): number {
  return line.s[0]?.t ?? 0;
}

/**
 * Finds the line and syllable fill for a playback time. Lines advance when
 * the next one is about to start; each syllable fills over the time until the
 * following syllable.
 */
export function lyricPosition(lyrics: Lyrics, timeMs: number): LyricPosition {
  const lines = lyrics.lines;
  if (lines.length === 0) return { line: 0, progress: [], gapMs: 0, inBreak: false, upcoming: 0 };

  // Binary search for the last line starting at or before time + lead.
  let lo = 0;
  let hi = lines.length - 1;
  let idx = 0;
  while (lo <= hi) {
    const mid = (lo + hi) >> 1;
    if (lineStart(lines[mid]) <= timeMs + LEAD_MS) {
      idx = mid;
      lo = mid + 1;
    } else {
      hi = mid - 1;
    }
  }

  const syl = lines[idx].s;
  const progress = syl.map((s, i) => {
    const end = i + 1 < syl.length ? syl[i + 1].t : s.t + LAST_SYLLABLE_MS;
    if (timeMs <= s.t) return 0;
    if (timeMs >= end) return 1;
    return (timeMs - s.t) / Math.max(end - s.t, 1);
  });

  const first = lineStart(lines[0]);
  if (timeMs + LEAD_MS < first) {
    // Before the first line: the song's intro.
    return { line: 0, progress, gapMs: first - timeMs, inBreak: true, upcoming: 0 };
  }
  const lineEnd = syl.length > 0 ? syl[syl.length - 1].t + LAST_SYLLABLE_MS : 0;
  const next = lines[idx + 1];
  if (next && timeMs >= lineEnd) {
    // Between lines: count down to the next one if the pause is long.
    const gapMs = Math.max(lineStart(next) - timeMs, 0);
    return { line: idx, progress, gapMs, inBreak: lineStart(next) - lineEnd > BREAK_MS, upcoming: idx + 1 };
  }
  return { line: idx, progress, gapMs: 0, inBreak: false, upcoming: idx + 1 };
}

/** Text of a line, with syllables joined. */
export function lineText(line: LyricLine | undefined): string {
  return line ? line.s.map((s) => s.text).join("") : "";
}
