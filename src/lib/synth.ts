import { Sequencer, WorkletSynthesizer } from "spessasynth_lib";

export type EngineStatus = "idle" | "loading" | "ready" | "error";

export class EngineError extends Error {
  kind: "insecure" | "soundfont" | "audio";
  constructor(kind: EngineError["kind"], message: string) {
    super(message);
    this.kind = kind;
  }
}

/**
 * Plays MIDI files through SpessaSynth with the server's soundfont. There is
 * one engine per page: the synthesiser is expensive and the docs advise
 * against several instances.
 */
export class KaraokeEngine {
  private ctx: AudioContext | null = null;
  private seq: Sequencer | null = null;
  private endedListener: (() => void) | null = null;
  private loadToken = 0;

  /** Must run inside a user gesture (a click), because of autoplay rules. */
  async start(onProgress?: (msg: string) => void): Promise<void> {
    if (this.seq) {
      await this.ctx?.resume();
      return;
    }
    if (!window.isSecureContext || typeof AudioWorkletNode === "undefined") {
      throw new EngineError("insecure", "audio needs a secure page");
    }
    const ctx = new AudioContext();
    this.ctx = ctx;
    await ctx.resume();

    onProgress?.("worklet");
    await ctx.audioWorklet.addModule("/spessasynth_processor.min.js");
    const synth = new WorkletSynthesizer(ctx);
    synth.connect(ctx.destination);

    onProgress?.("soundfont");
    const res = await fetch("/api/soundfont");
    if (!res.ok) throw new EngineError("soundfont", "soundfont missing");
    await synth.soundBankManager.addSoundBank(await res.arrayBuffer(), "main");
    await synth.isReady;

    const seq = new Sequencer(synth);
    seq.autoNextSong = false;
    seq.loopCount = 0;
    seq.eventHandler.addEvent("songEnded", "kanta", () => this.endedListener?.());
    this.seq = seq;
  }

  get ready() {
    return this.seq !== null;
  }

  /** Loads and plays a song. A newer call cancels an older one still loading. */
  async play(midi: ArrayBuffer, name: string, onEnded: () => void): Promise<void> {
    if (!this.seq) throw new EngineError("audio", "engine not started");
    const token = ++this.loadToken;
    this.endedListener = null;
    this.seq.pause();
    this.seq.loadNewSongList([{ binary: midi, fileName: name }]);
    if (token !== this.loadToken) return;
    this.endedListener = onEnded;
    this.seq.play();
  }

  stop() {
    this.loadToken++;
    this.endedListener = null;
    this.seq?.pause();
  }

  /** Pauses or resumes the song playing now. */
  setPaused(paused: boolean) {
    if (!this.seq || this.seq.paused === paused) return;
    if (paused) this.seq.pause();
    else this.seq.play();
  }

  get paused() {
    return this.seq?.paused ?? true;
  }

  /** Playback position in milliseconds, smoothed for drawing lyrics. */
  get timeMs() {
    return (this.seq?.currentHighResolutionTime ?? 0) * 1000;
  }

  get durationMs() {
    return (this.seq?.duration ?? 0) * 1000;
  }
}
