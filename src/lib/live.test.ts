import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { SessionState } from "./api";
import { useLiveSession } from "./live";

const state = (version: number): SessionState => ({ code: "K2M9P4", version, nowPlaying: null, queue: [], paused: false });

/** A WebSocket stand-in the test drives by hand. */
class FakeSocket {
  static all: FakeSocket[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: string }) => void) | null = null;
  onclose: ((ev: { code: number }) => void) | null = null;
  closed = false;
  constructor(public url: string) {
    FakeSocket.all.push(this);
  }
  open() {
    this.onopen?.();
  }
  send(s: SessionState) {
    this.onmessage?.({ data: JSON.stringify({ type: "state", state: s }) });
  }
  close() {
    if (this.closed) return;
    this.closed = true;
    this.onclose?.({ code: 1006 });
  }
}

const makeSocket = (url: string) => new FakeSocket(url) as unknown as WebSocket;

/** Serves GET /api/sessions/:code and the long-poll from a list of versions. */
function mockFetch(pollVersions: number[]) {
  const calls: string[] = [];
  const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
    calls.push(url);
    if (url.includes("/poll")) {
      const v = pollVersions.shift();
      if (v === undefined) {
        // Hang like a real long-poll until aborted.
        await new Promise((_, reject) => init?.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError"))));
      }
      return new Response(JSON.stringify(state(v!)), { status: 200 });
    }
    return new Response(JSON.stringify(state(0)), { status: 200 });
  });
  vi.stubGlobal("fetch", fetchMock);
  return calls;
}

describe("useLiveSession", () => {
  beforeEach(() => {
    FakeSocket.all = [];
  });
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it("uses the WebSocket when it opens and keeps the newest version", async () => {
    const calls = mockFetch([]);
    const { result } = renderHook(() => useLiveSession("K2M9P4", { makeSocket }));
    await waitFor(() => expect(result.current.state?.version).toBe(0));

    act(() => FakeSocket.all[0].open());
    expect(result.current.connection).toBe("live");
    act(() => FakeSocket.all[0].send(state(3)));
    expect(result.current.state?.version).toBe(3);
    // An older message (e.g. from a mutation response race) doesn't go back in time.
    act(() => result.current.apply(state(2)));
    expect(result.current.state?.version).toBe(3);
    expect(calls.some((c) => c.includes("/poll"))).toBe(false);
  });

  it("falls back to long-polling when the WebSocket can't open", async () => {
    const calls = mockFetch([5]);
    const { result } = renderHook(() => useLiveSession("K2M9P4", { makeSocket, openTimeoutMs: 20, retryWsMs: 60000 }));

    // The socket never opens; after the timeout it closes and polling starts.
    await waitFor(() => expect(result.current.connection).toBe("polling"));
    await waitFor(() => expect(result.current.state?.version).toBe(5));
    expect(calls.some((c) => c.includes("/poll?since=0"))).toBe(true);
  });

  it("stops polling once a retried WebSocket opens", async () => {
    mockFetch([1]);
    const { result } = renderHook(() => useLiveSession("K2M9P4", { makeSocket, openTimeoutMs: 20, retryWsMs: 50 }));
    await waitFor(() => expect(result.current.connection).toBe("polling"));

    await waitFor(() => expect(FakeSocket.all.length).toBeGreaterThan(1));
    act(() => FakeSocket.all[FakeSocket.all.length - 1].open());
    expect(result.current.connection).toBe("live");
  });

  it("doesn't leave a second socket open when the page becomes visible during a reconnect", async () => {
    mockFetch([]);
    renderHook(() => useLiveSession("K2M9P4", { makeSocket }));
    act(() => FakeSocket.all[0].open());
    // The connection drops; a reconnect is scheduled one second later.
    act(() => {
      FakeSocket.all[0].closed = true;
      FakeSocket.all[0].onclose?.({ code: 1006 });
    });
    // The phone comes back to the foreground inside that second.
    Object.defineProperty(document, "visibilityState", { value: "visible", configurable: true });
    act(() => {
      document.dispatchEvent(new Event("visibilitychange"));
    });
    await new Promise((r) => setTimeout(r, 1300));
    const open = FakeSocket.all.filter((s) => !s.closed);
    expect(open).toHaveLength(1);
  });

  it("reports a session that doesn't exist", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response(JSON.stringify({ error: "session not found" }), { status: 404 })),
    );
    const { result } = renderHook(() => useLiveSession("ZZZZZZ", { makeSocket }));
    await waitFor(() => expect(result.current.notFound).toBe(true));
  });
});
