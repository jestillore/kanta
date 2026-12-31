import { ApiError, type Song } from "./api";

export type Upload = { song: Song; existed: boolean };
export type Metadata = { title: string; artist: string; genre: string };

/** The admin API refuses changes without this header, which other sites can't send. */
const ADMIN_HEADER = { "X-Kanta-Admin": "1" };

async function call<T>(method: string, path: string, body?: BodyInit, json = false): Promise<T> {
  const headers: Record<string, string> = { ...ADMIN_HEADER };
  if (json) headers["Content-Type"] = "application/json";
  const res = await fetch(`/api/admin${path}`, { method, headers, body, credentials: "same-origin" });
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

export type AdminStatus = "signedIn" | "signedOut" | "off";

export const adminApi = {
  /** Whether this browser is signed in, or the admin panel is off (no password set on the server). */
  status: async (): Promise<AdminStatus> => {
    try {
      await call("GET", "/me");
      return "signedIn";
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) return "signedOut";
      if (e instanceof ApiError && e.status === 404) return "off";
      throw e;
    }
  },
  login: (password: string) => call<void>("POST", "/login", JSON.stringify({ password }), true),
  logout: () => call<void>("POST", "/logout"),
  upload: (file: File) => {
    const form = new FormData();
    form.append("file", file);
    return call<Upload>("POST", "/songs", form);
  },
  update: (id: number, m: Metadata) => call<Song>("PATCH", `/songs/${id}`, JSON.stringify(m), true),
  remove: (id: number) => call<void>("DELETE", `/songs/${id}`),
};
