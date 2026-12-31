import { cn } from "@/lib/utils";

/**
 * The wordmark is lyric text mid-wipe: "Kan" already sung in marigold,
 * "ta" still waiting. It is the one decorative flourish in the app.
 */
export function Wordmark({ className }: { className?: string }) {
  return (
    <span className={cn("font-display font-extrabold tracking-tight leading-none", className)}>
      <span className="lyric-syllable" style={{ "--p": 1 } as React.CSSProperties}>
        Kan
      </span>
      <span className="lyric-syllable" style={{ "--p": 0.35 } as React.CSSProperties}>
        ta
      </span>
    </span>
  );
}
