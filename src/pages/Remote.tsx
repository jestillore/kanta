import { ArrowUpToLine, Pause, Play, Plus, Search, SkipForward, Trash2 } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router";
import { toast } from "sonner";
import { ConnectionBadge } from "@/components/ConnectionBadge";
import { Wordmark } from "@/components/Wordmark";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { api, ApiError, normalizeCode, type Entry, type SessionState, type Song } from "@/lib/api";
import { myEntries, playerToken, rememberEntry, setSingerName, singerName } from "@/lib/identity";
import { useLiveSession } from "@/lib/live";
import { cn } from "@/lib/utils";

const message = (e: unknown) => (e instanceof ApiError ? e.message : e instanceof Error ? e.message : String(e));

export function formatDuration(ms: number) {
  const total = Math.round(ms / 1000);
  return `${Math.floor(total / 60)}:${String(total % 60).padStart(2, "0")}`;
}

export default function Remote() {
  const { t } = useTranslation();
  const code = normalizeCode(useParams().code ?? "");
  const { state, connection, notFound, apply } = useLiveSession(code);
  const [name, setName] = useState(singerName());
  const [askName, setAskName] = useState(false);
  const pendingSong = useRef<Song | null>(null);
  const [mine, setMine] = useState(() => myEntries(code));
  const isPlayer = !!playerToken(code);

  const add = async (song: Song, singer = name) => {
    if (!singer) {
      pendingSong.current = song;
      setAskName(true);
      return;
    }
    try {
      const res = await api.addToQueue(code, song.id, singer);
      rememberEntry(code, res.entryId);
      setMine(myEntries(code));
      apply(res.state);
      toast.success(t("remote.added", { title: song.title, singer }));
    } catch (e) {
      toast.error(t("remote.addFailed", { message: message(e) }));
    }
  };

  const remove = async (entry: Entry) => {
    try {
      apply(await api.remove(code, entry.id));
      toast(t("remote.removed", { title: entry.song.title }));
    } catch (e) {
      toast.error(t("remote.removeFailed", { message: message(e) }));
    }
  };

  const playNext = async (entry: Entry) => {
    try {
      apply(await api.move(code, entry.id, 0));
    } catch (e) {
      toast.error(message(e));
    }
  };

  if (notFound) {
    return (
      <main className="mx-auto flex min-h-dvh max-w-xl flex-col justify-center gap-4 px-6">
        <p className="text-xl">{t("remote.ended")}</p>
        <Button asChild size="lg" className="self-start">
          <Link to="/">{t("remote.home")}</Link>
        </Button>
      </main>
    );
  }

  const queueCount = state?.queue.length ?? 0;

  return (
    <main className="mx-auto flex min-h-dvh max-w-xl flex-col px-4 pb-10 pt-4">
      <header className="flex items-center justify-between gap-3">
        <Link to="/" className="rounded-md" aria-label={t("remote.home")}>
          <Wordmark className="text-3xl" />
        </Link>
        <div className="flex flex-col items-end">
          <span className="font-display text-lg font-bold tracking-[0.15em] text-teal">{t("remote.session", { code })}</span>
          <ConnectionBadge connection={connection} className="text-xs" />
        </div>
      </header>

      <NowPlaying state={state} code={code} onState={apply} />

      <div className="mt-4 flex items-center justify-between text-sm text-haze">
        <span>{name ? t("remote.singingAs", { name }) : ""}</span>
        <Button variant="link" size="sm" className="text-teal" onClick={() => setAskName(true)}>
          {name ? t("remote.changeName") : t("remote.setName")}
        </Button>
      </div>

      <Tabs defaultValue="search" className="mt-2">
        <TabsList className="grid h-12 w-full grid-cols-2">
          <TabsTrigger value="search" className="text-base">
            {t("remote.tabSearch")}
          </TabsTrigger>
          <TabsTrigger value="queue" className="text-base">
            {queueCount > 0 ? t("remote.queueTab", { count: queueCount }) : t("remote.tabQueue")}
          </TabsTrigger>
        </TabsList>
        <TabsContent value="search" className="mt-4">
          <SongSearch onAdd={add} />
        </TabsContent>
        <TabsContent value="queue" className="mt-4">
          <Queue state={state} mine={mine} isPlayer={isPlayer} onRemove={remove} onPlayNext={playNext} />
        </TabsContent>
      </Tabs>

      <NameDialog
        open={askName}
        initial={name}
        onSave={(n) => {
          setSingerName(n);
          setName(n);
          setAskName(false);
          const song = pendingSong.current;
          pendingSong.current = null;
          if (song) add(song, n);
        }}
        onOpenChange={(o) => {
          setAskName(o);
          if (!o) pendingSong.current = null;
        }}
      />
    </main>
  );
}

/** The song playing now, with pause and skip for everyone in the session. */
function NowPlaying({ state, code, onState }: { state: SessionState | null; code: string; onState: (s: SessionState) => void }) {
  const { t } = useTranslation();
  const np = state?.nowPlaying;
  const paused = !!state?.paused;
  const [busy, setBusy] = useState(false);
  const run = async (action: () => Promise<SessionState>, done?: string) => {
    setBusy(true);
    try {
      onState(await action());
      if (done) toast(done);
    } catch (e) {
      toast.error(message(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <section aria-label={t("remote.nowPlaying")} className="mt-5 rounded-2xl bg-curtain p-4">
      {np ? (
        <>
          <p className={cn("text-sm", paused ? "font-bold text-marigold" : "text-haze")}>{paused ? t("player.paused") : t("remote.nowPlaying")}</p>
          <p className="mt-1 truncate font-display text-xl font-bold">{np.song.title}</p>
          <p className="truncate text-haze">
            {np.song.artist && `${t("player.by", { artist: np.song.artist })}, `}
            <span className="text-teal">{t("player.sungBy", { singer: np.singer })}</span>
          </p>
          <div className="mt-4 grid grid-cols-2 gap-3">
            <Button variant="secondary" size="lg" className="h-12 text-base" disabled={busy} onClick={() => run(() => api.setPaused(code, np.id, !paused))}>
              {paused ? <Play aria-hidden /> : <Pause aria-hidden />}
              {paused ? t("player.resume") : t("player.pause")}
            </Button>
            <Button
              variant="secondary"
              size="lg"
              className="h-12 text-base"
              disabled={busy}
              onClick={() => run(() => api.skip(code, np.id), t("player.skipped", { title: np.song.title }))}
            >
              <SkipForward aria-hidden />
              {t("player.skip")}
            </Button>
          </div>
        </>
      ) : (
        <p className="text-haze">{t("remote.nothingPlaying")}</p>
      )}
    </section>
  );
}

function SongSearch({ onAdd }: { onAdd: (song: Song) => void }) {
  const { t } = useTranslation();
  const [q, setQ] = useState("");
  const [songs, setSongs] = useState<Song[]>([]);
  const [more, setMore] = useState(false);
  const [loading, setLoading] = useState(false);
  const [searched, setSearched] = useState("");

  // Search as you type, debounced; a newer query cancels the older request.
  useEffect(() => {
    const query = q.trim();
    const ctrl = new AbortController();
    const timer = setTimeout(async () => {
      setLoading(true);
      try {
        const res = await api.search(query, 0, ctrl.signal);
        setSongs(res.songs);
        setMore(res.more);
        setSearched(query);
      } catch {
        // Aborted or failed: keep the previous results.
      } finally {
        if (!ctrl.signal.aborted) setLoading(false);
      }
    }, 250);
    return () => {
      clearTimeout(timer);
      ctrl.abort();
    };
  }, [q]);

  const loadMore = async () => {
    setLoading(true);
    try {
      const res = await api.search(searched, songs.length);
      setSongs((s) => [...s, ...res.songs]);
      setMore(res.more);
    } finally {
      setLoading(false);
    }
  };

  return (
    <div>
      <Label htmlFor="song-search" className="sr-only">
        {t("remote.searchLabel")}
      </Label>
      <div className="relative">
        <Search aria-hidden className="pointer-events-none absolute left-3 top-1/2 size-5 -translate-y-1/2 text-haze" />
        <Input
          id="song-search"
          type="search"
          value={q}
          onChange={(e) => setQ(e.target.value)}
          placeholder={t("remote.searchPlaceholder")}
          autoComplete="off"
          enterKeyHint="search"
          className="h-12 pl-10 text-base"
        />
      </div>

      <p className="sr-only" role="status">
        {loading ? t("remote.searching") : ""}
      </p>
      {!loading && searched && songs.length === 0 && <p className="mt-6 text-haze">{t("remote.noResults", { q: searched })}</p>}
      {!searched && songs.length === 0 && !loading && <p className="mt-6 text-haze">{t("remote.browseHint")}</p>}

      <ul className={cn("mt-3 divide-y divide-border", loading && "opacity-70")}>
        {songs.map((song) => (
          <li key={song.id} className="flex items-center gap-3 py-3">
            <div className="min-w-0 flex-1">
              <p className="truncate font-bold">{song.title}</p>
              <p className="truncate text-sm text-haze">
                {song.artist || "\u00a0"}
                {song.durationMs > 0 && <span className="ml-2 tabular-nums">{formatDuration(song.durationMs)}</span>}
              </p>
            </div>
            <Button size="icon-touch" onClick={() => onAdd(song)} aria-label={t("remote.add", { title: song.title })}>
              <Plus aria-hidden />
            </Button>
          </li>
        ))}
      </ul>
      {more && (
        <Button variant="secondary" className="mt-3 w-full" onClick={loadMore} disabled={loading}>
          {t("remote.loadMore")}
        </Button>
      )}
    </div>
  );
}

function Queue({
  state,
  mine,
  isPlayer,
  onRemove,
  onPlayNext,
}: {
  state: SessionState | null;
  mine: Set<number>;
  isPlayer: boolean;
  onRemove: (e: Entry) => void;
  onPlayNext: (e: Entry) => void;
}) {
  const { t } = useTranslation();
  const queue = useMemo(() => state?.queue ?? [], [state]);
  if (queue.length === 0) return <p className="text-haze">{t("remote.queueEmpty")}</p>;
  return (
    <ol className="divide-y divide-border">
      {queue.map((entry, i) => {
        const yours = mine.has(entry.id);
        return (
          <li key={entry.id} className="flex items-center gap-3 py-3">
            <span className="w-6 shrink-0 text-right tabular-nums text-haze">{i + 1}</span>
            <div className="min-w-0 flex-1">
              <p className="truncate font-bold">{entry.song.title}</p>
              <p className="truncate text-sm">
                <span className={yours ? "text-teal" : "text-haze"}>{entry.singer}</span>
                {yours && <span className="ml-2 rounded bg-teal/15 px-1.5 py-0.5 text-xs text-teal">{t("remote.yours")}</span>}
              </p>
            </div>
            {isPlayer && i > 0 && (
              <Button variant="ghost" size="icon-touch" onClick={() => onPlayNext(entry)} aria-label={t("remote.moveNext", { title: entry.song.title })}>
                <ArrowUpToLine aria-hidden />
              </Button>
            )}
            {(yours || isPlayer) && (
              <Button variant="ghost" size="icon-touch" onClick={() => onRemove(entry)} aria-label={t("remote.remove", { title: entry.song.title })}>
                <Trash2 aria-hidden />
              </Button>
            )}
          </li>
        );
      })}
    </ol>
  );
}

function NameDialog({ open, initial, onSave, onOpenChange }: { open: boolean; initial: string; onSave: (name: string) => void; onOpenChange: (o: boolean) => void }) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        {/* Mounted only while open, so each opening starts from the saved name. */}
        <NameForm initial={initial} onSave={onSave} />
      </DialogContent>
    </Dialog>
  );
}

function NameForm({ initial, onSave }: { initial: string; onSave: (name: string) => void }) {
  const { t } = useTranslation();
  const [value, setValue] = useState(initial);
  const trimmed = value.trim();
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (trimmed) onSave(trimmed);
      }}
    >
      <DialogHeader>
        <DialogTitle>{t("remote.nameTitle")}</DialogTitle>
        <DialogDescription>{t("remote.nameHint")}</DialogDescription>
      </DialogHeader>
      <Label htmlFor="singer" className="mt-4 block">
        {t("remote.nameLabel")}
      </Label>
      <Input
        id="singer"
        value={value}
        onChange={(e) => setValue(e.target.value)}
        placeholder={t("remote.namePlaceholder")}
        maxLength={40}
        autoComplete="nickname"
        className="mt-2 h-12 text-base"
      />
      <DialogFooter className="mt-4">
        <Button type="submit" size="lg" disabled={!trimmed}>
          {t("remote.nameSave")}
        </Button>
      </DialogFooter>
    </form>
  );
}
