// Spoken replies. The engine reads text aloud with the installed local voice
// (Phonon) or the speech server set in ACTILO_TTS_URL, at POST /api/speak;
// this plays it.
// A newer message cuts off an older one, so Actilo never talks over itself.

import type { Engine } from "./engine.ts";

export interface LocalVoice {
  supported: boolean;
  installed: boolean;
  installing: boolean;
  voice: string;
  done_bytes: number;
  total_bytes: number;
  error?: string;
}

export interface SpeechStatus {
  tts: { configured: boolean; ready: boolean; reason?: string; voice?: string };
  stt: { configured: boolean; by?: string };
  live?: { available: boolean; reason?: string; model?: string };
  local?: LocalVoice;
}

const PREF_KEY = "actilo-speak";

export class Speaker {
  private readonly engine: Engine;
  private audio: HTMLAudioElement | undefined;
  private url = "";
  private ctrl: AbortController | undefined;
  private last = "";
  private lastAt = 0;
  status: SpeechStatus | undefined;
  /** Set during a live conversation, whose voice says the news itself. */
  muted = false;
  /** Called with true while audio plays. */
  onSpeaking: (on: boolean) => void = () => undefined;

  private readonly defaultOn: boolean;

  constructor(engine: Engine, defaultOn: boolean) {
    this.engine = engine;
    this.defaultOn = defaultOn;
  }

  /** The user's choice, remembered per page kind. */
  get enabled(): boolean {
    const v = localStorage.getItem(`${PREF_KEY}-${location.pathname}`);
    return v === null ? this.defaultOn : v === "1";
  }

  set enabled(on: boolean) {
    localStorage.setItem(`${PREF_KEY}-${location.pathname}`, on ? "1" : "0");
    if (!on) this.stop();
  }

  /** True when a speech server is configured and answering. */
  get available(): boolean {
    return Boolean(this.status?.tts.configured && this.status.tts.ready);
  }

  async refresh(): Promise<SpeechStatus | undefined> {
    try {
      this.status = await this.engine.api<SpeechStatus>("/api/speech");
    } catch {
      this.status = undefined;
    }
    return this.status;
  }

  /** Installs the local voice in the background, or removes it. */
  async setLocal(action: "install" | "remove"): Promise<void> {
    await this.engine.api("/api/speech/local", { action });
    await this.refresh();
  }

  /**
   * Read text aloud if speech is on. Repeats within 4 s are ignored.
   * Long replies are spoken sentence by sentence: the first sentence plays
   * as soon as it is ready while the next one is synthesized, so a local
   * CPU voice starts talking almost at once.
   */
  async say(text: string): Promise<void> {
    const clean = text.trim();
    if (!clean || !this.enabled || this.muted) return;
    if (clean === this.last && Date.now() - this.lastAt < 4000) return;
    this.last = clean;
    this.lastAt = Date.now();
    this.stop();

    const ctrl = new AbortController();
    this.ctrl = ctrl;
    // The speech server may have started after Actilo: look again.
    if (!this.available) await this.refresh();
    if (!this.available || ctrl.signal.aborted) return;
    const parts = splitSentences(clean);
    let next = this.fetchAudio(parts[0] ?? clean, ctrl.signal);
    for (let i = 0; i < parts.length; i++) {
      const blob = await next;
      if (!blob || ctrl.signal.aborted) break;
      if (i + 1 < parts.length) next = this.fetchAudio(parts[i + 1] ?? "", ctrl.signal);
      if (!(await this.play(blob, ctrl.signal))) break;
    }
    if (this.ctrl === ctrl) this.stop();
  }

  private async fetchAudio(text: string, signal: AbortSignal): Promise<Blob | undefined> {
    const headers: Record<string, string> = { "Content-Type": "application/json" };
    if (this.engine.token) headers.Authorization = `Bearer ${this.engine.token}`;
    try {
      const res = await fetch("/api/speak", { method: "POST", headers, body: JSON.stringify({ text }), signal });
      if (!res.ok) {
        if (res.status === 502 || res.status === 503) void this.refresh();
        return undefined;
      }
      return await res.blob();
    } catch {
      return undefined;
    }
  }

  /** Plays one clip; resolves true when it ends, false on error or stop. */
  private play(blob: Blob, signal: AbortSignal): Promise<boolean> {
    return new Promise((resolve) => {
      if (signal.aborted) return resolve(false);
      if (this.url) URL.revokeObjectURL(this.url);
      this.url = URL.createObjectURL(blob);
      const audio = new Audio(this.url);
      this.audio = audio;
      const done = (ok: boolean) => {
        signal.removeEventListener("abort", onAbort);
        resolve(ok);
      };
      const onAbort = () => done(false);
      signal.addEventListener("abort", onAbort);
      audio.addEventListener("playing", () => this.onSpeaking(true));
      audio.addEventListener("ended", () => done(true));
      audio.addEventListener("error", () => done(false));
      audio.play().catch(() => done(false));
    });
  }

  stop(): void {
    this.ctrl?.abort();
    this.ctrl = undefined;
    if (this.audio) {
      this.audio.pause();
      this.audio = undefined;
      this.onSpeaking(false);
    }
    if (this.url) {
      URL.revokeObjectURL(this.url);
      this.url = "";
    }
  }
}

/**
 * Splits a reply into sentence-sized parts for streaming speech. Very short
 * sentences are joined to the next one, and there are at most six parts.
 */
export function splitSentences(text: string): string[] {
  const raw = text.match(/[^.!?…؟]+(?:[.!?…؟]+["')\]]*|$)\s*/g) ?? [text];
  const parts: string[] = [];
  let buf = "";
  for (const r of raw) {
    buf += r;
    if (buf.trim().length >= 40) {
      parts.push(buf.trim());
      buf = "";
    }
  }
  if (buf.trim()) {
    if (parts.length && buf.trim().length < 20) parts[parts.length - 1] += " " + buf.trim();
    else parts.push(buf.trim());
  }
  while (parts.length > 6) {
    const last = parts.pop() ?? "";
    parts[parts.length - 1] += " " + last;
  }
  return parts.length ? parts : [text];
}
