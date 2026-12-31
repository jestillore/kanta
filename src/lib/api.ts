import { clientId, playerToken } from "./identity";

export type Song = {
  id: number;
  title: string;
  artist: string;
  genre?: string;
  durationMs: number;
};

export type Entry = {
  id: number;
  song: Pick<Song, "id" | "title" | "artist" | "durationMs">;
  singer: string;
};

export type SessionState = {
  code: string;
  version: number;
  nowPlaying: Entry | null;
  queue: Entry[];
  /** True while the song playing now is paused; anyone in the session can pause it. */
  paused: boolean;
};

export type Created = { code: string; playerToken: string; joinUrl: string };

export type SearchResult = { songs: Song[]; more: boolean };

export type Syllable = { t: number; text: string };
export type LyricLine = { verse?: boolean; s: Syllable[] };
export type Lyrics = {
  title?: string;
  artist?: string;
  source: string;
  durationMs: number;
  lines: LyricLine[];
};

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

async function request<T>(method: string, path: string, opts: { body?: unknown; code?: string; signal?: AbortSignal } = {}): Promise<T> {
  const headers: Record<string, string> = { "X-Client-Id": clientId() };
  if (opts.body !== undefined) headers["Content-Type"] = "application/json";
  if (opts.code) {
    const token = playerToken(opts.code);
    if (token) headers["X-Player-Token"] = token;
  }
  const res = await fetch(path, {
    method,
    headers,
    body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
    signal: opts.signal,
  });
  if (!res.ok) {
    let message = res.statusText;
    try {
      message = (await res.json()).error ?? message;
    } catch {
      // Not JSON: keep the status text.
    }
    throw new ApiError(res.status, message);
  }
  if (res.status === 204) return undefined as T;
  return res.json() as Promise<T>;
}

const enc = encodeURIComponent;

export const api = {
  createSession: () => request<Created>("POST", "/api/sessions"),
  session: (code: string, signal?: AbortSignal) => request<SessionState>("GET", `/api/sessions/${enc(code)}`, { signal }),
  poll: (code: string, since: number, signal?: AbortSignal) =>
    request<SessionState>("GET", `/api/sessions/${enc(code)}/poll?since=${since}`, { signal }),
  /** The join URL when this browser is the session's player, otherwise null. */
  player: async (code: string) => {
    try {
      const res = await request<{ joinUrl: string }>("GET", `/api/sessions/${enc(code)}/player`, { code });
      return res.joinUrl;
    } catch (e) {
      if (e instanceof ApiError && e.status === 403) return null;
      throw e;
    }
  },
  search: (q: string, offset = 0, signal?: AbortSignal) =>
    request<SearchResult>("GET", `/api/songs?q=${enc(q)}&offset=${offset}`, { signal }),
  addToQueue: (code: string, songId: number, singer: string) =>
    request<{ state: SessionState; entryId: number }>("POST", `/api/sessions/${enc(code)}/queue`, { body: { songId, singer }, code }),
  remove: (code: string, entryId: number) => request<SessionState>("DELETE", `/api/sessions/${enc(code)}/queue/${entryId}`, { code }),
  move: (code: string, entryId: number, index: number) =>
    request<SessionState>("POST", `/api/sessions/${enc(code)}/queue/${entryId}/move`, { body: { index }, code }),
  /** Skips the song playing now; anyone in the session can. */
  skip: (code: string, entryId: number) => request<SessionState>("POST", `/api/sessions/${enc(code)}/queue/${entryId}/skip`, { code }),
  setPaused: (code: string, entryId: number, paused: boolean) =>
    request<SessionState>("POST", `/api/sessions/${enc(code)}/queue/${entryId}/pause`, { body: { paused }, code }),
  finish: (code: string, entryId: number, skipped: boolean) =>
    request<SessionState>("POST", `/api/sessions/${enc(code)}/queue/${entryId}/finish`, { body: { skipped }, code }),
  midi: async (songId: number) => {
    const res = await fetch(`/api/songs/${songId}/midi`);
    if (!res.ok) throw new ApiError(res.status, "song file missing");
    return res.arrayBuffer();
  },
  lyrics: (songId: number) => request<Lyrics>("GET", `/api/songs/${songId}/lyrics`),
};

/** Turns a typed or scanned code into the canonical form the server uses. */
export function normalizeCode(input: string): string {
  return input
    .toUpperCase()
    .replace(/[\s-]/g, "")
    .replace(/0/g, "O")
    .replace(/1/g, "I");
}

/** Pulls a session code out of a scanned join URL, or a bare code. */
export function codeFromScan(text: string): string | null {
  const match = text.match(/\/join\/([A-Za-z0-9-]{6,8})/);
  const code = normalizeCode(match ? match[1] : text.trim());
  return /^[A-Z2-9]{6}$/.test(code) ? code : null;
}
