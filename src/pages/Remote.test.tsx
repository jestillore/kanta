import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@/i18n";
import type { SessionState } from "@/lib/api";

const live = vi.hoisted(() => ({ value: { state: null as SessionState | null, connection: "live", notFound: false, apply: vi.fn() } }));
vi.mock("@/lib/live", () => ({ useLiveSession: () => live.value }));

const api = vi.hoisted(() => ({ skip: vi.fn(), setPaused: vi.fn(), search: vi.fn() }));
vi.mock("@/lib/api", async (importOriginal) => {
  const real = await importOriginal<typeof import("@/lib/api")>();
  return { ...real, api: { ...real.api, ...api } };
});

const { default: Remote } = await import("./Remote");

const playing: SessionState = {
  code: "K2M9P4",
  version: 1,
  nowPlaying: { id: 7, singer: "Ann", song: { id: 3, title: "Row", artist: "", durationMs: 1000 } },
  queue: [],
  paused: false,
};

const renderRemote = () =>
  render(
    <MemoryRouter initialEntries={["/join/K2M9P4"]}>
      <Routes>
        <Route path="/join/:code" element={<Remote />} />
      </Routes>
    </MemoryRouter>,
  );

describe("Remote controls", () => {
  beforeEach(() => {
    Object.values(api).forEach((f) => f.mockReset());
    api.search.mockResolvedValue({ songs: [], more: false });
    api.skip.mockResolvedValue({ ...playing, version: 2, nowPlaying: null });
    api.setPaused.mockResolvedValue({ ...playing, version: 2, paused: true });
    live.value = { state: playing, connection: "live", notFound: false, apply: vi.fn() };
  });
  afterEach(cleanup);

  // Anyone who joined can pause or skip the song playing now.
  it("pauses the song playing now", async () => {
    renderRemote();
    fireEvent.click(screen.getByRole("button", { name: "Pause" }));
    await waitFor(() => expect(live.value.apply).toHaveBeenCalled());
    expect(api.setPaused).toHaveBeenCalledWith("K2M9P4", 7, true);
  });

  it("offers to resume when the song is paused", () => {
    live.value = { ...live.value, state: { ...playing, paused: true } };
    renderRemote();
    fireEvent.click(screen.getByRole("button", { name: "Resume" }));
    expect(api.setPaused).toHaveBeenCalledWith("K2M9P4", 7, false);
  });

  it("skips the song playing now", async () => {
    renderRemote();
    fireEvent.click(screen.getByRole("button", { name: "Skip song" }));
    await waitFor(() => expect(live.value.apply).toHaveBeenCalled());
    expect(api.skip).toHaveBeenCalledWith("K2M9P4", 7);
  });

  it("has no controls when nothing is playing", () => {
    live.value = { ...live.value, state: { ...playing, nowPlaying: null } };
    renderRemote();
    expect(screen.queryByRole("button", { name: "Skip song" })).not.toBeInTheDocument();
  });
});
