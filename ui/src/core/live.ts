// A live conversation: the microphone goes to the engine as 16 kHz PCM while
// the voice comes back as 24 kHz PCM, both at the same time over one socket
// (GET /api/live). When you speak over the voice, the engine says so and the
// audio that was waiting is dropped at once. The browser's echo cancellation
// keeps the voice from hearing itself.

import type { Engine } from "./engine.ts";

const INPUT_RATE = 16000;
const OUTPUT_RATE = 24000;
/** About ten seconds of microphone sound kept while connecting. */
const MAX_WAITING = 230;

export interface LiveCallbacks {
  onReady(): void;
  /** Input level, 0..1. */
  onLevel(level: number): void;
  /** What you said. */
  onYou(text: string): void;
  /** What the voice is saying, the whole sentence so far. */
  onActilo(text: string): void;
  /** The voice started or stopped talking. */
  onTalking(on: boolean): void;
  /** The conversation is over; reason is empty when you ended it. */
  onEnd(reason: string): void;
}

export class Live {
  private readonly engine: Engine;
  private stopFn: ((reason: string) => void) | undefined;

  constructor(engine: Engine) {
    this.engine = engine;
  }

  get active(): boolean {
    return this.stopFn !== undefined;
  }

  stop(): void {
    this.stopFn?.("");
  }

  async start(cb: LiveCallbacks): Promise<void> {
    if (this.active) return;
    let ended = false;
    let ready = false;
    let release = (): void => undefined;
    const end = (reason: string) => {
      if (ended) return;
      ended = true;
      this.stopFn = undefined;
      release();
      cb.onEnd(reason);
    };
    this.stopFn = end;

    let stream: MediaStream;
    try {
      stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true, autoGainControl: true } });
    } catch {
      end("Microphone access was refused");
      return;
    }
    if (ended) { stream.getTracks().forEach((t) => t.stop()); return; } // stopped while the permission was open

    const mic = new AudioContext();
    const out = new AudioContext({ sampleRate: OUTPUT_RATE });
    const player = new Player(out, cb.onTalking);
    const source = mic.createMediaStreamSource(stream);
    const processor = mic.createScriptProcessor(2048, 1, 1);
    const resample = resampler(mic.sampleRate, INPUT_RATE);
    const ws = new WebSocket(liveUrl(this.engine.token));
    ws.binaryType = "arraybuffer";
    release = () => {
      processor.disconnect();
      source.disconnect();
      stream.getTracks().forEach((t) => t.stop());
      player.clear();
      ws.close();
      void mic.close();
      void out.close();
    };

    let said = "";
    // What you say while it connects is kept and sent first, so the start of
    // the first sentence is never lost.
    let waiting: Array<Int16Array<ArrayBuffer>> = [];
    ws.addEventListener("message", (ev: MessageEvent<ArrayBuffer | string>) => {
      if (ended) return;
      if (typeof ev.data !== "string") { player.add(ev.data); return; }
      let msg: { type?: string; text?: string };
      try { msg = JSON.parse(ev.data); } catch { return; }
      const text = msg.text ?? "";
      switch (msg.type) {
        case "ready":
          if (ready) break; // the engine renewed its connection
          ready = true;
          for (const pcm of waiting) ws.send(pcm);
          waiting = [];
          cb.onReady();
          break;
        case "you": cb.onYou(text); break;
        case "actilo": said += text; cb.onActilo(said.trim()); break;
        case "turn_end": said = ""; break;
        case "interrupted": said = ""; player.clear(); break;
        case "ended": end(text || "The conversation ended"); break;
      }
    });
    ws.addEventListener("close", () => end("The connection to Actilo was lost"));
    ws.addEventListener("error", () => end("Live voice could not start"));

    processor.onaudioprocess = (e) => {
      if (ended) return;
      const data = e.inputBuffer.getChannelData(0);
      let sum = 0;
      for (const v of data) sum += v * v;
      cb.onLevel(Math.min(1, Math.sqrt(sum / data.length) * 9));
      const pcm = resample(data);
      if (!pcm.length) return;
      if (ready) { if (ws.readyState === WebSocket.OPEN) ws.send(pcm); return; }
      waiting.push(pcm);
      if (waiting.length > MAX_WAITING) waiting.shift();
    };
    source.connect(processor);
    processor.connect(mic.destination); // needed for the callback; it outputs silence
  }
}

function liveUrl(token: string): URL {
  const url = new URL(`${location.protocol === "https:" ? "wss:" : "ws:"}//${location.host}/api/live`);
  if (token) url.searchParams.set("token", token);
  return url;
}

/** Plays PCM pieces one after the other, without gaps. */
class Player {
  private readonly ctx: AudioContext;
  private readonly onTalking: (on: boolean) => void;
  private readonly playing = new Set<AudioBufferSourceNode>();
  private next = 0;

  constructor(ctx: AudioContext, onTalking: (on: boolean) => void) {
    this.ctx = ctx;
    this.onTalking = onTalking;
  }

  add(raw: ArrayBuffer): void {
    const pcm = new Int16Array(raw, 0, raw.byteLength >> 1);
    if (!pcm.length) return;
    const buffer = this.ctx.createBuffer(1, pcm.length, OUTPUT_RATE);
    const ch = buffer.getChannelData(0);
    for (let i = 0; i < pcm.length; i++) ch[i] = (pcm[i] ?? 0) / 0x8000;
    const node = this.ctx.createBufferSource();
    node.buffer = buffer;
    node.connect(this.ctx.destination);
    // A short lead hides network jitter when the voice starts.
    if (this.next < this.ctx.currentTime) this.next = this.ctx.currentTime + 0.06;
    node.start(this.next);
    this.next += buffer.duration;
    if (this.playing.size === 0) this.onTalking(true);
    this.playing.add(node);
    node.onended = () => {
      if (this.playing.delete(node) && this.playing.size === 0) this.onTalking(false);
    };
  }

  /** Stops now and forgets what was waiting. */
  clear(): void {
    if (this.playing.size === 0) return;
    for (const node of this.playing) { node.onended = null; node.stop(); }
    this.playing.clear();
    this.next = 0;
    this.onTalking(false);
  }
}

/**
 * Converts microphone samples to 16-bit PCM at another rate. Each output
 * sample is the average of the input it covers, which keeps high sounds from
 * folding into the speech. State carries over, so pieces join without clicks.
 */
export function resampler(from: number, to: number): (input: Float32Array) => Int16Array<ArrayBuffer> {
  const step = from / to;
  let sum = 0;
  let count = 0;
  let left = step;
  return (input) => {
    const out: number[] = [];
    for (const v of input) {
      sum += v;
      count += 1;
      left -= 1;
      if (left <= 0) {
        const s = Math.max(-1, Math.min(1, sum / count));
        out.push(s * 0x7fff);
        sum = 0;
        count = 0;
        left += step;
      }
    }
    return Int16Array.from(out);
  };
}
