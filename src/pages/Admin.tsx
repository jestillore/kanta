import { LogOut, Pencil, Search, Trash2, Upload as UploadIcon } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { toast } from "sonner";
import { Wordmark } from "@/components/Wordmark";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { api, ApiError, type Song } from "@/lib/api";
import { adminApi, type AdminStatus } from "@/lib/admin";
import { cn } from "@/lib/utils";

const isUnauthorized = (e: unknown) => e instanceof ApiError && e.status === 401;
const errorText = (e: unknown) => (e instanceof Error ? e.message : String(e));
const MIDI_FILE = /\.(mid|midi|kar)$/i;

export default function Admin() {
  const { t } = useTranslation();
  const [status, setStatus] = useState<AdminStatus | "checking" | "error">("checking");
  // Counts finished uploads, so the song list reloads to show them.
  const [added, setAdded] = useState(0);

  const check = useCallback(() => {
    adminApi.status().then(setStatus, () => setStatus("error"));
  }, []);
  useEffect(check, [check]);

  return (
    <main className="mx-auto min-h-dvh max-w-4xl px-6 py-8 sm:py-12">
      <header className="flex items-center justify-between gap-4">
        <Link to="/" aria-label={t("admin.home")}>
          <Wordmark className="text-4xl" />
        </Link>
        {status === "signedIn" && (
          <Button
            variant="ghost"
            onClick={async () => {
              await adminApi.logout().catch(() => {});
              setStatus("signedOut");
            }}
          >
            <LogOut aria-hidden />
            {t("admin.signOut")}
          </Button>
        )}
      </header>
      <h1 className="mt-8 font-display text-4xl font-bold">{t("admin.title")}</h1>

      {status === "checking" && <p className="mt-6 text-haze" aria-busy>{t("admin.checking")}</p>}
      {status === "error" && (
        <div className="mt-6">
          <p role="alert" className="text-destructive">{t("admin.unreachable")}</p>
          <Button variant="secondary" className="mt-3" onClick={check}>{t("admin.retry")}</Button>
        </div>
      )}
      {status === "off" && <p className="mt-6 max-w-[60ch] text-haze">{t("admin.off")}</p>}
      {status === "signedOut" && <SignIn onSignedIn={() => setStatus("signedIn")} />}
      {status === "signedIn" && (
        <>
          <Uploads onSignedOut={() => setStatus("signedOut")} onAdded={() => setAdded((n) => n + 1)} />
          <Catalog onSignedOut={() => setStatus("signedOut")} refresh={added} />
        </>
      )}
    </main>
  );
}

function SignIn({ onSignedIn }: { onSignedIn: () => void }) {
  const { t } = useTranslation();
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  return (
    <form
      className="mt-6 max-w-sm"
      onSubmit={async (e) => {
        e.preventDefault();
        setBusy(true);
        setError(null);
        try {
          await adminApi.login(password);
          onSignedIn();
        } catch (err) {
          setError(isUnauthorized(err) ? t("admin.wrongPassword") : t("admin.unreachable"));
          setBusy(false);
        }
      }}
    >
      <Label htmlFor="admin-password">{t("admin.password")}</Label>
      <Input
        id="admin-password"
        type="password"
        autoComplete="current-password"
        value={password}
        onChange={(e) => setPassword(e.target.value)}
        aria-invalid={!!error}
        aria-describedby={error ? "admin-password-error" : undefined}
        className="mt-2 h-12 text-base"
      />
      {error && (
        <p id="admin-password-error" role="alert" className="mt-2 text-destructive">
          {error}
        </p>
      )}
      <Button type="submit" size="lg" className="mt-4 h-12 px-6 text-base" disabled={busy || !password}>
        {busy ? t("admin.signingIn") : t("admin.signIn")}
      </Button>
    </form>
  );
}

type UploadItem = {
  key: number;
  name: string;
  file: File;
  state: "waiting" | "uploading" | "added" | "existed" | "failed";
  song?: Song;
  error?: string;
};

/** Picking or dropping MIDI files uploads them one at a time, each listed with how it went. */
function Uploads({ onSignedOut, onAdded }: { onSignedOut: () => void; onAdded: () => void }) {
  const { t } = useTranslation();
  const [items, setItems] = useState<UploadItem[]>([]);
  const [dragging, setDragging] = useState(false);
  const nextKey = useRef(0);
  const dropZone = useRef<HTMLLabelElement>(null);

  const add = useCallback(
    (files: FileList | null) => {
      if (!files) return;
      const picked = [...files].map((file) => {
        const ok = MIDI_FILE.test(file.name);
        return {
          key: nextKey.current++,
          name: file.name,
          file,
          state: ok ? "waiting" : "failed",
          error: ok ? undefined : t("admin.notMidi"),
        } satisfies UploadItem;
      });
      setItems((list) => [...picked, ...list]);
    },
    [t],
  );

  // Dropping files is a mouse shortcut; the file picker is the way in for everyone.
  useEffect(() => {
    const el = dropZone.current;
    if (!el) return;
    const over = (e: DragEvent) => {
      e.preventDefault();
      setDragging(true);
    };
    const leave = () => setDragging(false);
    const drop = (e: DragEvent) => {
      e.preventDefault();
      setDragging(false);
      add(e.dataTransfer?.files ?? null);
    };
    el.addEventListener("dragover", over);
    el.addEventListener("dragleave", leave);
    el.addEventListener("drop", drop);
    return () => {
      el.removeEventListener("dragover", over);
      el.removeEventListener("dragleave", leave);
      el.removeEventListener("drop", drop);
    };
  }, [add]);

  // One upload at a time: the oldest waiting file goes once nothing is uploading.
  // started guards against React running the effect twice in development.
  const started = useRef(new Set<number>());
  const busy = items.some((it) => it.state === "uploading");
  const next = items.filter((it) => it.state === "waiting").reduce<UploadItem | undefined>((a, b) => (a && a.key < b.key ? a : b), undefined);
  useEffect(() => {
    if (busy || !next || started.current.has(next.key)) return;
    started.current.add(next.key);
    const set = (change: Partial<UploadItem>) => setItems((list) => list.map((it) => (it.key === next.key ? { ...it, ...change } : it)));
    set({ state: "uploading" });
    adminApi.upload(next.file).then(
      (res) => {
        set({ state: res.existed ? "existed" : "added", song: res.song });
        if (!res.existed) onAdded();
      },
      (err) => {
        if (isUnauthorized(err)) onSignedOut();
        set({ state: "failed", error: errorText(err) });
      },
    );
  }, [busy, next, onSignedOut, onAdded]);

  const waiting = items.filter((it) => it.state === "waiting" || it.state === "uploading").length;

  return (
    <section aria-labelledby="upload-title" className="mt-8">
      <h2 id="upload-title" className="font-display text-2xl font-bold">
        {t("admin.uploadTitle")}
      </h2>
      <label
        ref={dropZone}
        htmlFor="midi-files"
        className={cn(
          "mt-4 flex cursor-pointer flex-col items-center gap-2 rounded-2xl border-2 border-dashed border-curtain-2 px-6 py-10 text-center transition-colors",
          "hover:border-marigold/60 has-focus-visible:ring-3 has-focus-visible:ring-ring",
          dragging && "border-marigold bg-curtain",
        )}
      >
        <UploadIcon aria-hidden className="size-8 text-marigold" />
        <span className="font-bold">{t("admin.dropFiles")}</span>
        <span className="text-sm text-haze">{t("admin.dropHint")}</span>
        <input
          id="midi-files"
          type="file"
          multiple
          accept=".mid,.midi,.kar,audio/midi"
          className="sr-only"
          onChange={(e) => {
            add(e.target.files);
            e.target.value = "";
          }}
        />
      </label>

      <p role="status" className="sr-only">
        {waiting > 0 ? t("admin.uploading", { count: waiting }) : ""}
      </p>
      {items.length > 0 && (
        <ul className="mt-4 divide-y divide-border">
          {items.map((it) =>
            it.song ? (
              <SongRow
                key={it.key}
                song={it.song}
                note={it.state === "existed" ? t("admin.existed", { file: it.name }) : t("admin.added", { file: it.name })}
                onChange={(song) => setItems((list) => list.map((x) => (x.song?.id === song.id ? { ...x, song } : x)))}
                onRemoved={() => setItems((list) => list.filter((x) => x.song?.id !== it.song?.id))}
                onSignedOut={onSignedOut}
              />
            ) : (
              <li key={it.key} className="flex items-baseline justify-between gap-4 py-3">
                <span className="min-w-0 truncate">{it.name}</span>
                <span className={cn("shrink-0 text-sm", it.state === "failed" ? "text-destructive" : "text-haze")}>
                  {it.state === "failed" ? it.error : it.state === "uploading" ? t("admin.uploadingOne") : t("admin.waiting")}
                </span>
              </li>
            ),
          )}
        </ul>
      )}
    </section>
  );
}

/** Search the catalog to fix a song's details or delete it. */
function Catalog({ onSignedOut, refresh }: { onSignedOut: () => void; refresh: number }) {
  const { t } = useTranslation();
  const [q, setQ] = useState("");
  const [songs, setSongs] = useState<Song[]>([]);
  const [more, setMore] = useState(false);
  const [loading, setLoading] = useState(false);
  const [searched, setSearched] = useState<string | null>(null);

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
  }, [q, refresh]);

  const loadMore = async () => {
    setLoading(true);
    try {
      const res = await api.search(searched ?? "", songs.length);
      setSongs((s) => [...s, ...res.songs]);
      setMore(res.more);
    } catch (e) {
      toast.error(errorText(e));
    } finally {
      setLoading(false);
    }
  };

  return (
    <section aria-labelledby="catalog-title" className="mt-12">
      <h2 id="catalog-title" className="font-display text-2xl font-bold">
        {t("admin.catalogTitle")}
      </h2>
      <Label htmlFor="admin-search" className="sr-only">
        {t("remote.searchLabel")}
      </Label>
      <div className="relative mt-4">
        <Search aria-hidden className="pointer-events-none absolute left-3 top-1/2 size-5 -translate-y-1/2 text-haze" />
        <Input
          id="admin-search"
          type="search"
          value={q}
          onChange={(e) => setQ(e.target.value)}
          placeholder={t("remote.searchPlaceholder")}
          autoComplete="off"
          className="h-12 pl-10 text-base"
        />
      </div>
      <p className="sr-only" role="status">
        {loading ? t("remote.searching") : ""}
      </p>
      {!loading && searched && songs.length === 0 && <p className="mt-6 text-haze">{t("remote.noResults", { q: searched })}</p>}
      <ul className={cn("mt-3 divide-y divide-border", loading && "opacity-70")}>
        {songs.map((song) => (
          <SongRow
            key={song.id}
            song={song}
            onChange={(s) => setSongs((list) => list.map((x) => (x.id === s.id ? s : x)))}
            onRemoved={() => setSongs((list) => list.filter((x) => x.id !== song.id))}
            onSignedOut={onSignedOut}
          />
        ))}
      </ul>
      {more && (
        <Button variant="secondary" className="mt-3 w-full" onClick={loadMore} disabled={loading}>
          {t("remote.loadMore")}
        </Button>
      )}
    </section>
  );
}

function SongRow({
  song,
  note,
  onChange,
  onRemoved,
  onSignedOut,
}: {
  song: Song;
  note?: string;
  onChange: (song: Song) => void;
  onRemoved: () => void;
  onSignedOut: () => void;
}) {
  const { t } = useTranslation();
  const [editing, setEditing] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const fail = (e: unknown) => {
    if (isUnauthorized(e)) onSignedOut();
    else toast.error(errorText(e));
  };

  if (editing) {
    return (
      <li className="py-3">
        <EditForm
          song={song}
          onCancel={() => setEditing(false)}
          onSaved={(s) => {
            onChange(s);
            setEditing(false);
            toast.success(t("admin.saved", { title: s.title }));
          }}
          onError={fail}
        />
      </li>
    );
  }

  return (
    <li className="flex items-center gap-3 py-3">
      <div className="min-w-0 flex-1">
        <p className="truncate font-bold">{song.title}</p>
        <p className="truncate text-sm text-haze">
          {song.artist || t("admin.noArtist")}
          {song.genre && <span className="ml-3 rounded bg-curtain px-1.5 py-0.5 text-xs">{song.genre}</span>}
        </p>
        {note && <p className="truncate text-sm text-teal">{note}</p>}
      </div>
      <Button variant="secondary" size="icon-lg" onClick={() => setEditing(true)} aria-label={t("admin.edit", { title: song.title })}>
        <Pencil aria-hidden />
      </Button>
      <Button variant="destructive" size="icon-lg" onClick={() => setDeleting(true)} aria-label={t("admin.delete", { title: song.title })}>
        <Trash2 aria-hidden />
      </Button>
      <Dialog open={deleting} onOpenChange={setDeleting}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("admin.deleteTitle", { title: song.title })}</DialogTitle>
            <DialogDescription>{t("admin.deleteHint")}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <DialogClose asChild>
              <Button variant="secondary">{t("admin.cancel")}</Button>
            </DialogClose>
            <Button
              variant="destructive"
              onClick={async () => {
                try {
                  await adminApi.remove(song.id);
                  setDeleting(false);
                  onRemoved();
                  toast.success(t("admin.deleted", { title: song.title }));
                } catch (e) {
                  setDeleting(false);
                  fail(e);
                }
              }}
            >
              {t("admin.deleteConfirm")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </li>
  );
}

function EditForm({
  song,
  onCancel,
  onSaved,
  onError,
}: {
  song: Song;
  onCancel: () => void;
  onSaved: (song: Song) => void;
  onError: (e: unknown) => void;
}) {
  const { t } = useTranslation();
  const [title, setTitle] = useState(song.title);
  const [artist, setArtist] = useState(song.artist);
  const [genre, setGenre] = useState(song.genre ?? "");
  const [busy, setBusy] = useState(false);
  const id = `song-${song.id}`;
  // The form replaces the row the Edit button was in, so focus moves to its first field.
  const titleInput = useRef<HTMLInputElement>(null);
  useEffect(() => titleInput.current?.focus(), []);

  return (
    <form
      aria-label={t("admin.editing", { title: song.title })}
      className="grid gap-3 sm:grid-cols-[2fr_2fr_1fr]"
      onSubmit={async (e) => {
        e.preventDefault();
        setBusy(true);
        try {
          onSaved(await adminApi.update(song.id, { title, artist, genre }));
        } catch (err) {
          onError(err);
          setBusy(false);
        }
      }}
    >
      <div>
        <Label htmlFor={`${id}-title`}>{t("admin.songTitle")}</Label>
        <Input id={`${id}-title`} value={title} onChange={(e) => setTitle(e.target.value)} required maxLength={255} className="mt-1 h-10" ref={titleInput} />
      </div>
      <div>
        <Label htmlFor={`${id}-artist`}>{t("admin.artist")}</Label>
        <Input id={`${id}-artist`} value={artist} onChange={(e) => setArtist(e.target.value)} maxLength={255} className="mt-1 h-10" />
      </div>
      <div>
        <Label htmlFor={`${id}-genre`}>{t("admin.genre")}</Label>
        <Input id={`${id}-genre`} value={genre} onChange={(e) => setGenre(e.target.value)} maxLength={64} className="mt-1 h-10" />
      </div>
      <div className="flex gap-2 sm:col-span-3">
        <Button type="submit" disabled={busy || !title.trim()}>
          {t("admin.save")}
        </Button>
        <Button type="button" variant="secondary" onClick={onCancel}>
          {t("admin.cancel")}
        </Button>
      </div>
    </form>
  );
}
