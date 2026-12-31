import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import type { LyricLine, Lyrics } from "@/lib/api";
import { lyricPosition, type LyricPosition } from "@/lib/lyrics";
import { cn } from "@/lib/utils";

const reducedMotion = () => typeof matchMedia !== "undefined" && matchMedia("(prefers-reduced-motion: reduce)").matches;

/**
 * Three lines on stage: the one just sung, the one being sung (filling
 * marigold syllable by syllable) and the next one to read ahead. During the
 * intro and long instrumental breaks, a dot countdown takes the middle.
 */
export function LyricsStage({ lyrics, timeMs }: { lyrics: Lyrics; timeMs: () => number }) {
  const { t } = useTranslation();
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

  const lines = lyrics.lines;
  const intro = pos.inBreak && pos.upcoming === 0;
  const prev = pos.inBreak ? (intro ? undefined : lines[pos.line]) : pos.line > 0 ? lines[pos.line - 1] : undefined;
  const current = lines[pos.line];

  return (
    <div className="flex w-full flex-col items-center gap-[2.5vh] text-center" aria-live="off">
      <Line line={prev} className="text-[3.2vw] text-haze/70" sung />
      {pos.inBreak ? (
        <Countdown ms={pos.gapMs} label={t("player.instrumental")} />
      ) : (
        <p className="font-display text-[5.2vw] font-extrabold leading-tight tracking-tight">
          {current?.s.map((s, i) => (
            <span key={i} className="lyric-syllable whitespace-pre" style={{ "--p": pos.progress[i] ?? 0 } as React.CSSProperties}>
              {s.text}
            </span>
          ))}
        </p>
      )}
      <Line line={lines[pos.upcoming]} className="text-[3.6vw] text-spot/80" />
    </div>
  );
}

function Line({ line, className, sung }: { line?: LyricLine; className?: string; sung?: boolean }) {
  return (
    <p className={cn("min-h-[1.3em] font-display font-bold leading-tight tracking-tight", sung && "opacity-60", className)}>
      {line?.s.map((s) => s.text).join("") ?? ""}
    </p>
  );
}

function Countdown({ ms, label }: { ms: number; label: string }) {
  // Four dots; one goes out each second in the last four before singing resumes.
  const dots = Math.min(4, Math.max(0, Math.ceil(ms / 1000)));
  return (
    <p className="flex min-h-[1.3em] items-center gap-[1.5vw] font-display text-[5.2vw] font-extrabold" aria-label={label}>
      {Array.from({ length: 4 }, (_, i) => (
        <span key={i} aria-hidden className={cn("inline-block size-[1.6vw] rounded-full transition-colors", i < dots ? "bg-marigold" : "bg-curtain-2")} />
      ))}
    </p>
  );
}
