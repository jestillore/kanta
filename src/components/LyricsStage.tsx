import { useEffect, useLayoutEffect, useRef, useState, type RefObject } from "react";
import { useTranslation } from "react-i18next";
import type { LyricLine, Lyrics } from "@/lib/api";
import type { LyricsStyle } from "@/lib/identity";
import { lyricPosition, type LyricPosition } from "@/lib/lyrics";
import { cn } from "@/lib/utils";

const reducedMotion = () => typeof matchMedia !== "undefined" && matchMedia("(prefers-reduced-motion: reduce)").matches;

/** How long a line takes to slide up a slot. */
const SLIDE_MS = 450;

type Slot = "prev" | "current" | "next";

/** Shows the lyrics in the style the host picked when starting the player. */
export function LyricsStage({ lyrics, timeMs, style = "twoLine" }: { lyrics: Lyrics; timeMs: () => number; style?: LyricsStyle }) {
  return style === "twoLine" ? <TwoLineStage lyrics={lyrics} timeMs={timeMs} /> : <RollingStage lyrics={lyrics} timeMs={timeMs} />;
}

/** Follows the song: the lyric position for the current playback time, every frame. */
function useLyricPosition(lyrics: Lyrics, timeMs: () => number): LyricPosition {
  const [pos, setPos] = useState<LyricPosition>(() => lyricPosition(lyrics, 0));
  useEffect(() => {
    let frame = 0;
    const snap = reducedMotion();
    const tick = () => {
      const next = lyricPosition(lyrics, timeMs());
      if (snap) next.progress = next.progress.map((p) => (p > 0 ? 1 : 0));
      setPos(next);
      frame = requestAnimationFrame(tick);
    };
    frame = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(frame);
  }, [lyrics, timeMs]);
  return pos;
}

/**
 * Three lines on stage: the one just sung, the one being sung (filling
 * marigold syllable by syllable) and the next one to read ahead. During the
 * intro and long instrumental breaks, a dot countdown takes the middle.
 *
 * When the song moves on, every line slides up a slot and grows or shrinks
 * into its new size, so singers can follow where the next line went.
 */
function RollingStage({ lyrics, timeMs }: { lyrics: Lyrics; timeMs: () => number }) {
  const { t } = useTranslation();
  const pos = useLyricPosition(lyrics, timeMs);
  const stage = useRef<HTMLDivElement>(null);

  const lines = lyrics.lines;
  const intro = pos.inBreak && pos.upcoming === 0;
  const prevIndex = pos.inBreak ? (intro ? -1 : pos.line) : pos.line - 1;
  const nextIndex = pos.upcoming < lines.length ? pos.upcoming : -1;
  // Rows are keyed by line number, so a line keeps its element as it moves
  // up; empty slots and the countdown get keys of their own.
  const prevKey = prevIndex >= 0 ? `line-${prevIndex}` : "empty-prev";
  const currentKey = pos.inBreak ? "countdown" : `line-${pos.line}`;
  const nextKey = nextIndex >= 0 ? `line-${nextIndex}` : "empty-next";
  useSlideUp(stage, `${prevKey} ${currentKey} ${nextKey}`);

  return (
    <div ref={stage} className="flex w-full flex-col items-center gap-[2.5vh] text-center" aria-live="off">
      <Row key={prevKey} rowKey={prevKey} slot="prev" line={lines[prevIndex]} />
      {pos.inBreak ? (
        <Countdown key="countdown" ms={pos.gapMs} label={t("player.instrumental")} />
      ) : (
        <Row key={currentKey} rowKey={currentKey} slot="current" line={lines[pos.line]} progress={pos.progress} />
      )}
      <Row key={nextKey} rowKey={nextKey} slot="next" line={lines[nextIndex]} />
    </div>
  );
}

/**
 * Two lines of the same size, as on a karaoke machine. Each line keeps its
 * place: even lines on top, odd lines below. While one line is sung, the
 * other place already shows the line after it, so once singing moves to the
 * bottom line, the top one makes way for the next, and the other way round.
 * During the intro and long breaks, the dots count down above the two lines
 * coming up.
 */
function TwoLineStage({ lyrics, timeMs }: { lyrics: Lyrics; timeMs: () => number }) {
  const { t } = useTranslation();
  const pos = useLyricPosition(lyrics, timeMs);
  const lines = lyrics.lines;
  // The line being sung, or in a break the one coming up, and the one after it.
  const at = pos.inBreak ? pos.upcoming : pos.line;
  const shown = [at, at + 1].sort((a, b) => (a % 2) - (b % 2));

  return (
    <div className="flex w-full flex-col items-center gap-[3vh] text-center" aria-live="off">
      <div className="flex min-h-[2.6vw] items-center" aria-hidden={!pos.inBreak}>
        {pos.inBreak && <Countdown ms={pos.gapMs} label={t("player.instrumental")} className="text-[2.6vw]" />}
      </div>
      {shown.map((i, place) => {
        const key = i < lines.length ? `line-${i}` : `empty-${place}`;
        const singing = !pos.inBreak && i === pos.line;
        return (
          <p
            key={key}
            data-row={key}
            data-place={place === 0 ? "top" : "bottom"}
            className="min-h-[1.3em] font-lyrics text-[4.6vw] leading-tight font-bold text-balance wrap-break-word animate-in duration-500 fade-in"
          >
            {lines[i]?.s.map((s, j) => (
              <span key={j} className="lyric-syllable whitespace-pre-wrap" style={{ "--p": singing ? (pos.progress[j] ?? 0) : 0 } as React.CSSProperties}>
                {s.text}
              </span>
            ))}
          </p>
        );
      })}
    </div>
  );
}

const slotStyle: Record<Slot, string> = {
  prev: "text-[3.2vw] font-bold text-haze/70 opacity-60",
  current: "text-[5.2vw] font-bold",
  next: "text-[3.6vw] font-bold text-spot/80",
};

/**
 * One lyric line in any slot. Each syllable is its own span, which the
 * current slot fills marigold. A long line wraps at its spaces, balanced so
 * both halves are about as long.
 */
function Row({ rowKey, slot, line, progress }: { rowKey: string; slot: Slot; line?: LyricLine; progress?: number[] }) {
  const filling = slot === "current";
  return (
    <p
      data-row={rowKey}
      data-slot={slot}
      className={cn(
        "min-h-[1.3em] origin-top font-lyrics leading-tight text-balance wrap-break-word",
        slotStyle[slot],
      )}
    >
      {line?.s.map((s, i) => (
        <span
          key={i}
          className={cn("whitespace-pre-wrap", filling && "lyric-syllable")}
          style={filling ? ({ "--p": progress?.[i] ?? 0 } as React.CSSProperties) : undefined}
        >
          {s.text}
        </span>
      ))}
    </p>
  );
}

function Countdown({ ms, label, className = "text-[5.2vw]" }: { ms: number; label: string; className?: string }) {
  // Four dots; one goes out each second in the last four before singing resumes.
  const dots = Math.min(4, Math.max(0, Math.ceil(ms / 1000)));
  return (
    <p data-row="countdown" className={cn("flex min-h-[1.3em] origin-top items-center gap-[0.3em] font-display font-extrabold", className)} aria-label={label}>
      {Array.from({ length: 4 }, (_, i) => (
        <span key={i} aria-hidden className={cn("inline-block size-[0.3em] rounded-full transition-colors", i < dots ? "bg-marigold" : "bg-curtain-2")} />
      ))}
    </p>
  );
}

/**
 * Slides the stage's rows to their new slots whenever the set of rows
 * changes (FLIP): each row is measured where it lands, moved back to where it
 * was with a transform, then let go to glide to its new place. A row that
 * wasn't on stage before rises in from below. The row that leaves the top
 * simply goes; it's the dimmest one, so the eye stays on the lines moving up.
 */
function useSlideUp(stage: RefObject<HTMLDivElement | null>, rows: string) {
  const last = useRef(new Map<string, { top: number; font: number }>());

  useLayoutEffect(() => {
    const box = stage.current;
    if (!box) return;
    const els = [...box.querySelectorAll<HTMLElement>(":scope > [data-row]")];
    for (const el of els) {
      el.style.transition = "";
      el.style.transform = "";
      el.style.opacity = "";
    }

    const animate = last.current.size > 0 && !reducedMotion();
    const placed = new Map<string, { top: number; font: number }>();
    for (const el of els) {
      const key = el.dataset.row ?? "";
      const now = { top: el.getBoundingClientRect().top, font: parseFloat(getComputedStyle(el).fontSize) || 1 };
      placed.set(key, now);
      if (!animate || key.startsWith("empty")) continue;
      const before = last.current.get(key);
      if (!before) {
        el.style.transform = "translateY(50%)";
        el.style.opacity = "0";
        continue;
      }
      const dy = before.top - now.top;
      const scale = before.font / now.font;
      if (Math.abs(dy) >= 0.5 || Math.abs(scale - 1) >= 0.01) {
        el.style.transform = `translateY(${dy}px) scale(${scale})`;
      }
    }
    last.current = placed;
    if (!animate) return;

    // Read layout once so the start positions apply before the transition does.
    void box.offsetHeight;
    for (const el of els) {
      el.style.transition = `transform ${SLIDE_MS}ms cubic-bezier(0.2, 0.7, 0.2, 1), opacity ${SLIDE_MS}ms ease-out`;
      el.style.transform = "";
      el.style.opacity = "";
    }
  }, [stage, rows]);
}
