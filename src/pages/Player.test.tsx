import { act, cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@/i18n";
import type { SessionState } from "@/lib/api";

// Fake synthesiser: records play and stop.
const engine = vi.hoisted(() => ({
  ready: true,
  start: vi.fn(async () => {}),
  play: vi.fn(async () => {}),
  stop: vi.fn(),
  setPaused: vi.fn(),
  paused: false,
  timeMs: 0,
  durationMs: 0,
}));
vi.mock("@/lib/synth", () => ({
  KaraokeEngine: vi.fn(function () {
    return engine;
  }),
  EngineError: class extends Error {},
}));
vi.mock("@/components/LyricsStage", () => ({ LyricsStage: () => <p>lyrics</p> }));

// Live session the test controls.
const live = vi.hoisted(() => ({ value: { state: null as SessionState | null, connection: "live", notFound: false, apply: vi.fn() } }));
vi.mock("@/lib/live", () => ({ useLiveSession: () => live.value }));

const api = vi.hoisted(() => ({
  setPaused: vi.fn(),
  player: vi.fn(),
  midi: vi.fn(),
  lyrics: vi.fn(),
  finish: vi.fn(),
}));
vi.mock("@/lib/api", async (importOriginal) => {
  const real = await importOriginal<typeof import("@/lib/api")>();
  return { ...real, api: { ...real.api, ...api } };
});

const { default: Player } = await import("./Player");
const { ApiError } = await import("@/lib/api");

const playing: SessionState = {
  code: "K2M9P4",
  version: 1,
  nowPlaying: { id: 7, singer: "Ann", song: { id: 3, title: "Row", artist: "", durationMs: 1000 } },
  queue: [],
  paused: false,
};
const lyrics = { source: "kar", durationMs: 1000, lines: [] };

/** Renders the player and lets its player check finish, as a browser would before time passes. */
async function renderPlayer() {
  const r = render(
    <MemoryRouter initialEntries={["/play/K2M9P4"]}>
      <Routes>
        <Route path="/play/:code" element={<Player />} />
      </Routes>
    </MemoryRouter>,
  );
  await act(() => vi.advanceTimersByTimeAsync(0));
  return r;
}

describe("Player", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    Object.values(engine).forEach((v) => typeof v === "function" && "mockClear" in v && v.mockClear());
    Object.values(api).forEach((f) => f.mockReset());
    api.player.mockResolvedValue("http://192.168.1.2:8080/join/K2M9P4");
    api.midi.mockResolvedValue(new ArrayBuffer(8));
    api.lyrics.mockResolvedValue(lyrics);
    api.finish.mockReturnValue(new Promise(() => {})); // never answers unless a test says so
    live.value = { state: playing, connection: "live", notFound: false, apply: vi.fn() };
  });
  afterEach(() => {
    cleanup();
    vi.useRealTimers();
  });

  it("stops the music when the player page goes away", async () => {
    const { unmount } = await renderPlayer();
    await act(() => vi.advanceTimersByTimeAsync(5000));
    expect(engine.play).toHaveBeenCalled();
    engine.stop.mockClear();
    unmount();
    expect(engine.stop).toHaveBeenCalled();
  });

  it("doesn't start a song that was skipped during its intro", async () => {
    await renderPlayer();
    await act(() => vi.advanceTimersByTimeAsync(2000));
    act(() => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "n" }));
    });
    expect(api.finish).toHaveBeenCalledWith("K2M9P4", 7, true);
    await act(() => vi.advanceTimersByTimeAsync(5000));
    expect(engine.play).not.toHaveBeenCalled();
  });

  it("retries a song whose files failed to load because of the network, instead of skipping it", async () => {
    api.midi.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    await renderPlayer();
    await act(() => vi.advanceTimersByTimeAsync(10000));
    expect(api.finish).not.toHaveBeenCalled();
    expect(engine.play).toHaveBeenCalled();
  });

  it("skips a song whose file is missing on the server", async () => {
    api.midi.mockRejectedValue(new ApiError(404, "song file missing"));
    await renderPlayer();
    await act(() => vi.advanceTimersByTimeAsync(5000));
    expect(api.finish).toHaveBeenCalledWith("K2M9P4", 7, true);
  });

  it("retries the player check after a network error instead of saying it isn't the player", async () => {
    api.player.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    await renderPlayer();
    await act(() => vi.advanceTimersByTimeAsync(3000));
    expect(screen.queryByText(/isn't the player/)).not.toBeInTheDocument();
    expect(api.player).toHaveBeenCalledTimes(2);
  });

  it("says it is reconnecting while the server can't be reached", async () => {
    api.player.mockRejectedValue(new TypeError("Failed to fetch"));
    await renderPlayer();
    expect(screen.getByRole("status")).toHaveTextContent(/Can't reach the server/);
  });

  it("shows that the session ended when the player check finds no session", async () => {
    api.player.mockRejectedValue(new ApiError(404, "session not found"));
    await renderPlayer();
    await act(() => vi.advanceTimersByTimeAsync(100));
    expect(screen.getByText(/session has ended/)).toBeInTheDocument();
  });

  it("stops the music when the session ends", async () => {
    const { rerender } = await renderPlayer();
    await act(() => vi.advanceTimersByTimeAsync(5000));
    engine.stop.mockClear();
    live.value = { ...live.value, notFound: true };
    rerender(
      <MemoryRouter initialEntries={["/play/K2M9P4"]}>
        <Routes>
          <Route path="/play/:code" element={<Player />} />
        </Routes>
      </MemoryRouter>,
    );
    expect(engine.stop).toHaveBeenCalled();
  });
});

describe("Player scores", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    Object.values(engine).forEach((v) => typeof v === "function" && "mockClear" in v && v.mockClear());
    Object.values(api).forEach((f) => f.mockReset());
    api.player.mockResolvedValue("http://192.168.1.2:8080/join/K2M9P4");
    api.midi.mockResolvedValue(new ArrayBuffer(8));
    api.lyrics.mockResolvedValue(lyrics);
    api.finish.mockReturnValue(new Promise(() => {}));
    live.value = { state: playing, connection: "live", notFound: false, apply: vi.fn() };
  });
  afterEach(() => {
    cleanup();
    vi.useRealTimers();
    localStorage.clear();
  });

  /** Plays the current song to its end, as the synthesiser reports it. */
  async function singToTheEnd() {
    await renderPlayer();
    await act(() => vi.advanceTimersByTimeAsync(5000));
    const onEnd = (engine.play.mock.calls[0] as unknown[])[2] as () => void;
    act(onEnd);
  }

  it("shows a score from 85 to 100 before the next song when scores are on", async () => {
    localStorage.setItem("kanta.scoring", "on");
    await singToTheEnd();
    expect(api.finish).not.toHaveBeenCalled();
    await act(() => vi.advanceTimersByTimeAsync(2000));
    const score = Number(screen.getByTestId("score").textContent);
    expect(score).toBeGreaterThanOrEqual(85);
    expect(score).toBeLessThanOrEqual(100);
    expect(screen.getByText(`Ann scored ${score}`)).toBeInTheDocument();

    await act(() => vi.advanceTimersByTimeAsync(5000));
    expect(api.finish).toHaveBeenCalledWith("K2M9P4", 7, false);
  });

  it("moves on at once when skipping the score", async () => {
    localStorage.setItem("kanta.scoring", "on");
    await singToTheEnd();
    act(() => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "n" }));
    });
    // The song was sung to the end, so it isn't reported as skipped.
    expect(api.finish).toHaveBeenCalledWith("K2M9P4", 7, false);
  });

  it("goes straight to the next song when scores are off", async () => {
    await singToTheEnd();
    expect(api.finish).toHaveBeenCalledWith("K2M9P4", 7, false);
    expect(screen.queryByTestId("score")).not.toBeInTheDocument();
  });
});

describe("Player pause", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    Object.values(engine).forEach((v) => typeof v === "function" && "mockClear" in v && v.mockClear());
    Object.values(api).forEach((f) => f.mockReset());
    api.player.mockResolvedValue("http://192.168.1.2:8080/join/K2M9P4");
    api.midi.mockResolvedValue(new ArrayBuffer(8));
    api.lyrics.mockResolvedValue(lyrics);
    api.finish.mockReturnValue(new Promise(() => {}));
    api.setPaused.mockReturnValue(new Promise(() => {}));
    live.value = { state: playing, connection: "live", notFound: false, apply: vi.fn() };
  });
  afterEach(() => {
    cleanup();
    vi.useRealTimers();
  });

  const rerenderWith = (rerender: (ui: React.ReactNode) => void, state: SessionState) => {
    live.value = { ...live.value, state };
    rerender(
      <MemoryRouter initialEntries={["/play/K2M9P4"]}>
        <Routes>
          <Route path="/play/:code" element={<Player />} />
        </Routes>
      </MemoryRouter>,
    );
  };

  // Phones pause the song through the session; the player follows it.
  it("pauses and resumes when the session says so", async () => {
    const { rerender } = await renderPlayer();
    await act(() => vi.advanceTimersByTimeAsync(5000));
    rerenderWith(rerender, { ...playing, version: 2, paused: true });
    expect(engine.setPaused).toHaveBeenLastCalledWith(true);
    expect(screen.getByText("Paused")).toBeInTheDocument();
    rerenderWith(rerender, { ...playing, version: 3, paused: false });
    expect(engine.setPaused).toHaveBeenLastCalledWith(false);
  });

  it("asks the session to pause, so every phone sees it", async () => {
    await renderPlayer();
    await act(() => vi.advanceTimersByTimeAsync(5000));
    act(() => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: " " }));
    });
    expect(api.setPaused).toHaveBeenCalledWith("K2M9P4", 7, true);
  });
});
