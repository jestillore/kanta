import { Maximize, Minimize, Pause, Play, SkipForward } from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router";
import { toast } from "sonner";
import { ConnectionBadge } from "@/components/ConnectionBadge";
import { LyricsStage } from "@/components/LyricsStage";
import { Wordmark } from "@/components/Wordmark";
import { Button } from "@/components/ui/button";
import { api, ApiError, normalizeCode, type Entry, type Lyrics } from "@/lib/api";
import { lyricsStyle, scoring, setLyricsStyle, setScoring, type LyricsStyle } from "@/lib/identity";
import { useLiveSession } from "@/lib/live";
import { retryWhile } from "@/lib/retry";
import { randomScore } from "@/lib/score";
import { EngineError, KaraokeEngine } from "@/lib/synth";
import { cn } from "@/lib/utils";

/** How long the "get ready" card shows before a song starts. */
const INTRO_MS = 4500;
/** How long a singer's score shows before the next song. */
const SCORE_MS = 6000;
/** How long the score takes to count up. */
const COUNT_UP_MS = 1500;

type Phase =
  | { kind: "idle" }
  | { kind: "intro"; entry: Entry }
  | { kind: "singing"; entry: Entry; lyrics: Lyrics }
  | { kind: "score"; entry: Entry; value: number };

/** The score of an entry sung to its end. */
type Score = { entryId: number; value: number };

/** Lyrics of the entry whose song has started; set only once audio plays. */
type Singing = { entryId: number; lyrics: Lyrics };

const engine = new KaraokeEngine();

/**
 * After a mouse or touch click (detail > 0), drops focus from the button so
 * the keyboard shortcuts work afterwards. Keyboard users keep focus where
 * they put it.
 */
const blurIfPointer = (e: React.MouseEvent<HTMLButtonElement>) => {
  if (e.detail > 0) e.currentTarget.blur();
};

/** 4xx answers are final; anything else (network, 5xx) is worth retrying. */
const isClientError = (err: unknown) => err instanceof ApiError && err.status >= 400 && err.status < 500;

function SessionEnded() {
  const { t } = useTranslation();
  return (
    <main className="mx-auto flex min-h-dvh max-w-xl flex-col justify-center gap-4 px-6">
      <p className="text-xl">{t("remote.ended")}</p>
      <Button asChild size="lg" className="self-start">
        <Link to="/">{t("remote.home")}</Link>
      </Button>
    </main>
  );
}

export default function Player() {
  const { t } = useTranslation();
  const code = normalizeCode(useParams().code ?? "");
  // undefined while checking; null when this browser isn't the player.
  const [joinUrl, setJoinUrl] = useState<string | null | undefined>(undefined);
  const [ended, setEnded] = useState(false);
  const [reconnecting, setReconnecting] = useState(false);

  useEffect(() => {
    let stopped = false;
    let lastErr: unknown;
    // A network error or server restart is retried; only a 404 means the session is gone.
    retryWhile(
      () => api.player(code),
      (err) => !stopped && !isClientError(err),
      {
        onFail: (_, err) => {
          lastErr = err;
          if (!isClientError(err)) setReconnecting(true);
        },
      },
    ).then((url) => {
      if (stopped) return;
      if (url !== undefined) setJoinUrl(url);
      else if (lastErr instanceof ApiError && lastErr.status === 404) setEnded(true);
      else setJoinUrl(null);
    });
    return () => {
      stopped = true;
    };
  }, [code]);

  if (ended) return <SessionEnded />;
  if (joinUrl === undefined) {
    return (
      <main className="flex min-h-dvh items-center justify-center px-6" aria-busy>
        {reconnecting && (
          <p role="status" className="text-xl text-haze">
            {t("player.reconnecting")}
          </p>
        )}
      </main>
    );
  }
  if (joinUrl === null) {
    return (
      <main className="mx-auto flex min-h-dvh max-w-xl flex-col justify-center gap-4 px-6">
        <h1 className="font-display text-3xl font-bold">{t("player.notPlayer", { code })}</h1>
        <p className="text-haze">{t("player.notPlayerHint")}</p>
        <Button asChild size="lg" className="self-start">
          <Link to={`/join/${code}`}>{t("player.openRemote")}</Link>
        </Button>
      </main>
    );
  }
  return <Stage code={code} joinUrl={joinUrl} />;
}

function Stage({ code, joinUrl }: { code: string; joinUrl: string }) {
  const { t } = useTranslation();
  const { state, connection, notFound, apply } = useLiveSession(code);
  const [ready, setReady] = useState(engine.ready);
  const [starting, setStarting] = useState<string | null>(null);
  const [startError, setStartError] = useState<string | null>(null);
  const [singing, setSinging] = useState<Singing | null>(null);
  const [fullscreen, setFullscreen] = useState(!!document.fullscreenElement);
  const [style, setStyle] = useState<LyricsStyle>(lyricsStyle);
  const [scoresOn, setScoresOn] = useState(scoring);
  const [score, setScore] = useState<Score | null>(null);
  // Read when a song ends, from the playback callback set up when it started.
  const scoresOnRef = useRef(scoresOn);
  const finishing = useRef<number | null>(null);
  const nowPlayingId = useRef<number | undefined>(undefined);

  const start = async () => {
    setStartError(null);
    try {
      await engine.start((step) => setStarting(step));
      setReady(true);
    } catch (e) {
      if (e instanceof EngineError && e.kind === "insecure") setStartError(t("player.insecure"));
      else if (e instanceof EngineError && e.kind === "soundfont") setStartError(t("player.noSoundfont"));
      else setStartError(t("player.audioFailed", { message: e instanceof Error ? e.message : String(e) }));
    } finally {
      setStarting(null);
    }
  };

  const finish = useCallback(
    (entry: Entry, skipped: boolean) => {
      // One finish per entry, even if the song-end event and a skip race.
      if (finishing.current === entry.id) return;
      finishing.current = entry.id;
      // Retry through Wi-Fi blips and server restarts for as long as the
      // server still has this entry playing; otherwise the night stalls.
      retryWhile(
        () => api.finish(code, entry.id, skipped),
        (err) => nowPlayingId.current === entry.id && !(err instanceof ApiError && err.status >= 400 && err.status < 500),
        {
          onFail: (attempt) => {
            if (attempt === 1) toast.error(t("player.finishRetry"));
          },
        },
      ).then((st) => {
        if (st) apply(st);
        else if (nowPlayingId.current === entry.id) finishing.current = null;
      });
    },
    [code, apply, t],
  );

  useEffect(() => {
    scoresOnRef.current = scoresOn;
  }, [scoresOn]);

  // A song sung to its end shows its score first, when scores are on.
  const songEnded = useCallback(
    (entry: Entry) => {
      if (scoresOnRef.current) setScore({ entryId: entry.id, value: randomScore() });
      else finish(entry, false);
    },
    [finish],
  );

  const current = state?.nowPlaying ?? null;
  const currentId = current?.id;
  // The phase follows the server: what plays is whatever it says is playing.
  const phase = useMemo<Phase>(
    () =>
      !ready || !current
        ? { kind: "idle" }
        : score?.entryId === current.id
          ? { kind: "score", entry: current, value: score.value }
          : singing?.entryId === current.id
          ? { kind: "singing", entry: current, lyrics: singing.lyrics }
          : { kind: "intro", entry: current },
    [ready, current, singing, score],
  );
  // Paused is session state: a phone or this screen can pause, and everyone sees it.
  const paused = !!state?.paused && !!current;
  const singingNow = phase.kind === "singing";
  useEffect(() => {
    if (singingNow) engine.setPaused(paused);
  }, [singingNow, paused, currentId]);

  useEffect(() => {
    nowPlayingId.current = currentId;
  }, [currentId]);

  // Play whatever the server says is playing.
  useEffect(() => {
    if (!ready) return;
    if (!current) {
      engine.stop();
      return;
    }
    let cancelled = false;
    const entry = current;
    const giveUp = () => {
      toast.error(t("player.songFailed", { title: entry.song.title }));
      finish(entry, true);
    };
    (async () => {
      // Network errors and restarts are retried while this entry is current;
      // only a missing file (4xx) skips the song.
      const [files] = await Promise.all([
        retryWhile(() => Promise.all([api.midi(entry.song.id), api.lyrics(entry.song.id)]), (err) => !cancelled && !isClientError(err)),
        new Promise((r) => setTimeout(r, INTRO_MS)),
      ]);
      // Skipped during the intro, or replaced: don't start it.
      if (cancelled || finishing.current === entry.id) return;
      if (!files) return giveUp();
      try {
        await engine.play(files[0], entry.song.title, () => songEnded(entry));
        setSinging({ entryId: entry.id, lyrics: files[1] });
      } catch {
        if (!cancelled) giveUp();
      }
    })();
    return () => {
      cancelled = true;
      // Leaving the page, or the server moved on: this song stops.
      engine.stop();
    };
    // Only a different entry restarts playback; queue changes don't.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [currentId, ready]);

  // The score shows for a while, then the night moves on.
  const scoredEntry = phase.kind === "score" ? phase.entry : null;
  useEffect(() => {
    if (!scoredEntry) return;
    const timer = setTimeout(() => finish(scoredEntry, false), SCORE_MS);
    return () => clearTimeout(timer);
  }, [scoredEntry, finish]);

  const skip = useCallback(() => {
    if (!current) return;
    if (scoredEntry?.id === current.id) {
      // Sung to the end already: skipping the score isn't skipping the song.
      finish(current, false);
      return;
    }
    engine.stop();
    toast(t("player.skipped", { title: current.song.title }));
    finish(current, true);
  }, [current, scoredEntry, finish, t]);

  const togglePause = useCallback(() => {
    if (phase.kind !== "singing") return;
    api.setPaused(code, phase.entry.id, !paused).then(apply, (e) => toast.error(e instanceof Error ? e.message : String(e)));
  }, [phase, paused, code, apply]);

  const toggleFullscreen = useCallback(() => {
    if (document.fullscreenElement) document.exitFullscreen();
    else document.documentElement.requestFullscreen?.();
  }, []);

  useEffect(() => {
    const onChange = () => setFullscreen(!!document.fullscreenElement);
    document.addEventListener("fullscreenchange", onChange);
    return () => document.removeEventListener("fullscreenchange", onChange);
  }, []);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.target instanceof HTMLElement && e.target.closest("button, input, a")) return;
      if (e.key === "f" || e.key === "F") toggleFullscreen();
      else if (e.key === " ") {
        e.preventDefault();
        togglePause();
      } else if (e.key === "n" || e.key === "N") skip();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [toggleFullscreen, togglePause, skip]);

  const timeMs = useCallback(() => engine.timeMs, []);

  useEffect(() => {
    if (notFound) engine.stop();
  }, [notFound]);

  if (notFound) return <SessionEnded />;

  const joinHost = joinUrl.replace(/^https?:\/\//, "").replace(/\/join\/.*$/, "");
  const queue = state?.queue ?? [];

  return (
    <main className="relative flex h-dvh flex-col overflow-hidden px-[3vw] py-[3vh]">
      <header className="flex items-start justify-between gap-6">
        <div className="min-w-0">
          {phase.kind !== "idle" ? (
            <>
              <p className="truncate font-display text-[2vw] font-bold leading-tight">{phase.entry.song.title}</p>
              <p className="truncate text-[1.4vw] text-haze">
                {phase.entry.song.artist ? `${t("player.by", { artist: phase.entry.song.artist })}, ` : ""}
                <span className="text-teal">{t("player.sungBy", { singer: phase.entry.singer })}</span>
              </p>
            </>
          ) : (
            <Wordmark className="text-[3vw]" />
          )}
        </div>
        <ConnectionBadge connection={connection} className="shrink-0" />
      </header>

      <section className="relative flex flex-1 items-center justify-center" aria-label={t("player.nowPlaying") ?? undefined}>
        <p role="status" className={cn("absolute top-[2vh] rounded-full bg-marigold px-[1.6vw] py-[0.6vh] font-display text-[1.6vw] font-bold text-velvet", !(paused && singingNow) && "sr-only")}>
          {paused && singingNow ? t("player.paused") : ""}
        </p>
        {!ready ? (
          <StartCard
            starting={starting}
            error={startError}
            onStart={start}
            style={style}
            onStyle={(s) => {
              setStyle(s);
              setLyricsStyle(s);
            }}
            scores={scoresOn}
            onScores={(on) => {
              setScoresOn(on);
              setScoring(on);
            }}
            joinUrl={joinUrl}
            joinHost={joinHost}
            code={code}
          />
        ) : phase.kind === "idle" ? (
          <JoinCard joinUrl={joinUrl} joinHost={joinHost} code={code} big />
        ) : phase.kind === "intro" ? (
          <div className="text-center">
            <p className="text-[1.8vw] text-haze">{t("player.nextSinger")}</p>
            <p className="mt-[1vh] font-display text-[7vw] font-extrabold leading-none tracking-tight text-teal">
              {t("player.getReady", { singer: phase.entry.singer })}
            </p>
            <p className="mt-[3vh] font-display text-[3vw] font-bold">{phase.entry.song.title}</p>
            {phase.entry.song.artist && <p className="text-[1.8vw] text-haze">{t("player.by", { artist: phase.entry.song.artist })}</p>}
          </div>
        ) : phase.kind === "score" ? (
          <ScoreCard singer={phase.entry.singer} value={phase.value} />
        ) : (
          <LyricsStage lyrics={phase.lyrics} timeMs={timeMs} style={style} />
        )}
      </section>

      <footer className="flex items-end justify-between gap-6">
        <div className="min-w-0 text-[1.4vw]">
          {ready && phase.kind !== "idle" && (
            <>
              {queue[0] ? (
                <p className="truncate">
                  <span className="text-haze">{t("player.upNext")}: </span>
                  <span className="font-bold">{queue[0].singer}</span>
                  <span className="text-haze"> – {queue[0].song.title}</span>
                </p>
              ) : (
                <p className="text-haze">{t("player.queueEmpty")}</p>
              )}
              {queue.length > 1 && <p className="text-haze">{t("player.queueCount", { count: queue.length - 1 })}</p>}
            </>
          )}
        </div>

        <div className="flex shrink-0 items-end gap-4">
          {ready && phase.kind !== "idle" && <JoinCard joinUrl={joinUrl} joinHost={joinHost} code={code} />}
          <div className="flex flex-col gap-2">
            {phase.kind === "singing" && (
              <Button variant="secondary" size="icon-touch" onClick={(e) => { togglePause(); blurIfPointer(e); }} aria-label={paused ? t("player.resume") : t("player.pause")}>
                {paused ? <Play aria-hidden /> : <Pause aria-hidden />}
              </Button>
            )}
            {phase.kind !== "idle" && (
              <Button variant="secondary" size="icon-touch" onClick={(e) => { skip(); blurIfPointer(e); }} aria-label={t("player.skip")}>
                <SkipForward aria-hidden />
              </Button>
            )}
            <Button
              variant="secondary"
              size="icon-touch"
              onClick={(e) => { toggleFullscreen(); blurIfPointer(e); }}
              aria-label={fullscreen ? t("player.exitFullscreen") : t("player.fullscreen")}
              title={t("player.shortcuts")}
            >
              {fullscreen ? <Minimize aria-hidden /> : <Maximize aria-hidden />}
            </Button>
          </div>
        </div>
      </footer>
    </main>
  );
}

function JoinCard({ joinUrl, joinHost, code, big }: { joinUrl: string; joinHost: string; code: string; big?: boolean }) {
  const { t } = useTranslation();
  if (!big) {
    return (
      <div className="flex items-center gap-3 rounded-xl bg-curtain p-2 pr-4">
        <QRCodeSVG value={joinUrl} size={256} marginSize={2} level="M" className="h-[9vh] w-auto rounded-md" title={t("player.scanToJoin")} />
        <p className="font-display text-[1.6vw] font-extrabold tracking-[0.15em] text-teal">{code}</p>
      </div>
    );
  }
  return (
    <div className="grid items-center gap-[4vw] md:grid-cols-[auto_1fr]">
      <QRCodeSVG value={joinUrl} size={512} marginSize={3} level="M" className="h-[42vh] w-auto rounded-2xl" title={t("player.scanToJoin")} />
      <div className="max-w-[34ch]">
        <h1 className="font-display text-[4vw] font-extrabold leading-none tracking-tight">{t("player.emptyTitle")}</h1>
        <p className="mt-[2vh] text-[1.6vw] text-haze">{t("player.emptyHint")}</p>
        <p className="mt-[3vh] text-[1.6vw]">
          {t("player.orGoTo")} <span className="font-bold">{joinHost}</span> {t("player.andEnter")}
        </p>
        <p className="font-display text-[5vw] font-extrabold tracking-[0.15em] text-teal">{code}</p>
      </div>
    </div>
  );
}

function StartCard({
  starting,
  error,
  onStart,
  style,
  onStyle,
  scores,
  onScores,
  joinUrl,
  joinHost,
  code,
}: {
  starting: string | null;
  error: string | null;
  onStart: () => void;
  style: LyricsStyle;
  onStyle: (style: LyricsStyle) => void;
  scores: boolean;
  onScores: (on: boolean) => void;
  joinUrl: string;
  joinHost: string;
  code: string;
}) {
  const { t } = useTranslation();
  return (
    <div className="grid w-full max-w-6xl items-center gap-[4vw] md:grid-cols-[1fr_auto]">
      <div>
        <h1 className="font-display text-[4vw] font-extrabold leading-none tracking-tight">{t("player.startTitle")}</h1>
        <p className="mt-[2vh] max-w-[40ch] text-[1.5vw] text-haze">{t("player.startHint")}</p>
        <fieldset className="mt-[4vh]">
          <legend className="text-[1.3vw] font-bold">{t("player.styleTitle")}</legend>
          <div className="mt-[1.2vh] grid max-w-[46vw] grid-cols-2 gap-[1vw]">
            {(["rolling", "twoLine"] as const).map((s) => (
              <label
                key={s}
                className="cursor-pointer rounded-xl border-2 border-curtain-2 p-[1vw] has-checked:border-marigold has-checked:bg-curtain has-focus-visible:ring-3 has-focus-visible:ring-ring"
              >
                <input type="radio" name="lyrics-style" value={s} checked={style === s} onChange={() => onStyle(s)} className="sr-only" />
                <span className="block font-display text-[1.4vw] font-bold">{t(`player.style.${s}`)}</span>
                <span className="mt-[0.4vh] block text-[1.1vw] text-haze">{t(`player.style.${s}Hint`)}</span>
              </label>
            ))}
          </div>
        </fieldset>
        <div className="mt-[2.5vh] max-w-[46vw]">
          <label htmlFor="scores-switch" className="flex w-fit cursor-pointer items-center gap-[1vw] rounded-xl p-[0.5vw] font-display text-[1.4vw] font-bold has-focus-visible:ring-3 has-focus-visible:ring-ring">
            <input
              id="scores-switch"
              type="checkbox"
              role="switch"
              checked={scores}
              onChange={(e) => onScores(e.target.checked)}
              aria-describedby="scores-hint"
              className="peer sr-only"
            />
            <span
              aria-hidden
              className="relative h-[1.6vw] w-[2.9vw] shrink-0 rounded-full bg-curtain-2 transition-colors peer-checked:bg-marigold after:absolute after:top-[0.2vw] after:left-[0.2vw] after:size-[1.2vw] after:rounded-full after:bg-spot after:transition-transform peer-checked:after:translate-x-[1.3vw]"
            />
            {t("player.scores")}
          </label>
          <p id="scores-hint" className="pl-[4.4vw] text-[1.1vw] text-haze">
            {t("player.scoresHint")}
          </p>
        </div>
        <Button size="lg" className={cn("mt-[4vh] h-auto px-[2.5vw] py-[1.6vh] text-[1.6vw] font-bold")} onClick={onStart} disabled={!!starting}>
          <Play aria-hidden className="size-[1.6vw]!" />
          {starting === "worklet" ? t("player.loadingWorklet") : starting === "soundfont" ? t("player.loadingSoundfont") : t("player.startButton")}
        </Button>
        {error && (
          <p role="alert" className="mt-[2vh] max-w-[50ch] text-[1.3vw] text-destructive">
            {error}
          </p>
        )}
      </div>
      <div className="text-center">
        <QRCodeSVG value={joinUrl} size={320} marginSize={3} level="M" className="h-[30vh] w-auto rounded-2xl" title={t("player.scanToJoin")} />
        <p className="mt-2 text-[1.2vw] text-haze">{joinHost}</p>
        <p className="font-display text-[3vw] font-extrabold tracking-[0.15em] text-teal">{code}</p>
      </div>
    </div>
  );
}

/**
 * The singer's score after a song: the number counts up from 0, then a word
 * of praise to match appears. Scores are random, from 85 to 100.
 */
function ScoreCard({ singer, value }: { singer: string; value: number }) {
  const { t } = useTranslation();
  const [shown, setShown] = useState(() => (matchMedia?.("(prefers-reduced-motion: reduce)").matches ? value : 0));
  useEffect(() => {
    const start = Date.now();
    const timer = setInterval(() => {
      const p = Math.min(1, (Date.now() - start) / COUNT_UP_MS);
      // Fast at first, slowing down on the last numbers.
      setShown((n) => Math.max(n, Math.round(value * (1 - (1 - p) ** 3))));
      if (p >= 1) clearInterval(timer);
    }, 30);
    return () => clearInterval(timer);
  }, [value]);
  const praise = value >= 95 ? t("player.praiseTop") : value >= 90 ? t("player.praiseHigh") : t("player.praise");

  return (
    <div className="text-center">
      <p className="sr-only" role="status">
        {t("player.scored", { singer, score: value })}
      </p>
      <div aria-hidden>
        <p className="text-[2.2vw] text-haze">{t("player.scoreFor", { singer })}</p>
        <p data-testid="score" className="font-display text-[16vw] leading-none font-extrabold tracking-tight text-marigold tabular-nums">
          {shown}
        </p>
        <p className={cn("mt-[2vh] font-display text-[4vw] font-bold text-teal transition-opacity duration-500", shown < value && "opacity-0")}>{praise}</p>
      </div>
    </div>
  );
}
