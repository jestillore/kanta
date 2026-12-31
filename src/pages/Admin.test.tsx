import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@/i18n";
import Admin from "./Admin";

type Handler = (req: { method: string; path: string; headers: Headers; body: BodyInit | null | undefined }) => Response | Promise<Response>;

const json = (status: number, body?: unknown) =>
  new Response(body === undefined ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

let handler: Handler;
const calls: { method: string; path: string; headers: Headers; body: BodyInit | null | undefined }[] = [];

beforeEach(() => {
  calls.length = 0;
  vi.stubGlobal("fetch", async (input: string, init: RequestInit = {}) => {
    const req = { method: init.method ?? "GET", path: input, headers: new Headers(init.headers), body: init.body };
    calls.push(req);
    return handler(req);
  });
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const renderAdmin = () =>
  render(
    <MemoryRouter>
      <Admin />
    </MemoryRouter>,
  );

const song = (id: number, title: string) => ({ id, title, artist: "", durationMs: 1000 });

describe("Admin", () => {
  it("says how to turn the panel on when the server has no password", async () => {
    handler = () => json(404, { error: "not found" });
    renderAdmin();
    expect(await screen.findByText(/set KANTA_ADMIN_PASSWORD/)).toBeInTheDocument();
  });

  it("signs in with the password", async () => {
    let signedIn = false;
    handler = async ({ method, path, body }) => {
      if (path === "/api/admin/me") return signedIn ? json(204) : json(401, { error: "sign in first" });
      if (path === "/api/admin/login") {
        signedIn = JSON.parse(String(body)).password === "right one";
        return signedIn ? json(204) : json(401, { error: "wrong password" });
      }
      if (method === "GET" && path.startsWith("/api/songs")) return json(200, { songs: [], more: false });
      return json(404);
    };
    renderAdmin();
    const field = await screen.findByLabelText("Admin password");

    fireEvent.change(field, { target: { value: "wrong" } });
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("That password isn't right.");

    fireEvent.change(field, { target: { value: "right one" } });
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("heading", { name: "Add songs" })).toBeInTheDocument();
    // Every admin call carries the header that tells the server it came from this page.
    for (const c of calls.filter((c) => c.path.startsWith("/api/admin"))) {
      expect(c.headers.get("X-Kanta-Admin")).toBe("1");
    }
  });

  // Files go up one at a time, so a big batch doesn't swamp the server, and
  // each one says how it went.
  it("uploads picked files one at a time and lists the result of each", async () => {
    let inFlight = 0;
    let most = 0;
    const answers: Record<string, Response> = {};
    handler = async ({ method, path, body }) => {
      if (path === "/api/admin/me") return json(204);
      if (method === "GET" && path.startsWith("/api/songs")) return json(200, { songs: [], more: false });
      if (path === "/api/admin/songs") {
        inFlight++;
        most = Math.max(most, inFlight);
        await new Promise((r) => setTimeout(r, 10));
        inFlight--;
        const name = ((body as FormData).get("file") as File).name;
        return answers[name];
      }
      return json(404);
    };
    answers["a.kar"] = json(201, { song: song(1, "Song A"), existed: false });
    answers["b.mid"] = json(400, { error: "This MIDI file has no timed lyrics, so it can't be sung." });
    answers["c.mid"] = json(200, { song: song(3, "Song C"), existed: true });

    renderAdmin();
    const input = await screen.findByLabelText(/choose files/);
    const files = ["a.kar", "b.mid", "c.mid", "notes.txt"].map((n) => new File(["x"], n));
    await act(async () => {
      fireEvent.change(input, { target: { files } });
    });

    await waitFor(() => expect(screen.getByText("Already in the catalog (c.mid)")).toBeInTheDocument(), { timeout: 2000 });
    expect(screen.getByText("Added from a.kar")).toBeInTheDocument();
    expect(screen.getByText("Song A")).toBeInTheDocument();
    expect(screen.getByText(/no timed lyrics/)).toBeInTheDocument();
    expect(screen.getByText("Not a .mid, .midi or .kar file")).toBeInTheDocument();
    expect(most).toBe(1);
    // In the order they were picked.
    const order = calls.filter((c) => c.path === "/api/admin/songs").map((c) => ((c.body as FormData).get("file") as File).name);
    expect(order).toEqual(["a.kar", "b.mid", "c.mid"]);
  });
});

describe("Admin uploads list", () => {
  // The same file uploaded twice shows twice; deleting the song removes both.
  it("drops every row of a song once it's deleted", async () => {
    handler = async ({ method, path }) => {
      if (path === "/api/admin/me") return json(204);
      if (method === "GET" && path.startsWith("/api/songs")) return json(200, { songs: [], more: false });
      if (path === "/api/admin/songs") return json(201, { song: song(1, "Song A"), existed: false });
      if (method === "DELETE" && path === "/api/admin/songs/1") return json(204);
      return json(404);
    };
    renderAdmin();
    const input = await screen.findByLabelText(/choose files/);
    await act(async () => {
      fireEvent.change(input, { target: { files: [new File(["x"], "a.kar"), new File(["x"], "copy.kar")] } });
    });
    await waitFor(() => expect(screen.getAllByText("Song A")).toHaveLength(2));

    fireEvent.click(screen.getAllByRole("button", { name: "Delete Song A" })[0]);
    fireEvent.click(await screen.findByRole("button", { name: "Delete song" }));
    await waitFor(() => expect(screen.queryByText("Song A")).toBeNull());
  });
});
