// What this browser remembers between visits, in local storage.
// crypto.randomUUID only exists on secure origins, and phones often join over
// plain http on the LAN, so ids come from getRandomValues, which works everywhere.

const KEY_CLIENT = "kanta.clientId";
const KEY_SINGER = "kanta.singer";
const keyToken = (code: string) => `kanta.player.${code}`;
const keyMine = (code: string) => `kanta.mine.${code}`;

function randomId(): string {
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

function read(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

function write(key: string, value: string) {
  try {
    localStorage.setItem(key, value);
  } catch {
    // Private mode or storage full: the session still works until reload.
  }
}

let memoryClientId: string | null = null;

export function clientId(): string {
  let id = read(KEY_CLIENT) ?? memoryClientId;
  if (!id) {
    id = randomId();
    memoryClientId = id;
    write(KEY_CLIENT, id);
  }
  return id;
}

export function singerName(): string {
  return read(KEY_SINGER) ?? "";
}

export function setSingerName(name: string) {
  write(KEY_SINGER, name.trim());
}

export function playerToken(code: string): string | null {
  return read(keyToken(code));
}

export function setPlayerToken(code: string, token: string) {
  write(keyToken(code), token);
}

/** Entry ids this browser added, so the remote can mark and remove them. */
export function myEntries(code: string): Set<number> {
  try {
    return new Set(JSON.parse(read(keyMine(code)) ?? "[]") as number[]);
  } catch {
    return new Set();
  }
}

export function rememberEntry(code: string, id: number) {
  const ids = myEntries(code);
  ids.add(id);
  // Keep the list short; old entries are long gone from the queue.
  write(keyMine(code), JSON.stringify([...ids].slice(-100)));
}

/** How the player shows lyrics: two lines of one size (the default), or three rolling lines. */
export type LyricsStyle = "rolling" | "twoLine";
const KEY_LYRICS_STYLE = "kanta.lyricsStyle";
const KEY_SCORING = "kanta.scoring";

export function lyricsStyle(): LyricsStyle {
  return read(KEY_LYRICS_STYLE) === "rolling" ? "rolling" : "twoLine";
}

export function setLyricsStyle(style: LyricsStyle) {
  write(KEY_LYRICS_STYLE, style);
}

/** Whether the player shows a random score after each song. Off unless turned on. */
export function scoring(): boolean {
  return read(KEY_SCORING) === "on";
}

export function setScoring(on: boolean) {
  write(KEY_SCORING, on ? "on" : "off");
}
