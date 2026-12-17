// Voice input. The microphone stays on until you turn it off. Each sentence
// (speech followed by a short pause) is sent on its own, and listening
// continues. In a browser with the Web Speech API the browser transcribes;
// inside the desktop app (WebView2) audio is sent to the engine as 16 kHz
// mono WAV (POST /api/voice).

export interface VoiceCallbacks {
  /** Live input level, 0..1. */
  onLevel(level: number): void;
  /** Browser transcription: partial and final text. */
  onTranscript(text: string, final: boolean): void;
  /** One finished sentence as base64 WAV (desktop app). */
  onAudio(wavBase64: string): void;
  /** Speech started or stopped (for the UI). */
  onSpeaking?(speaking: boolean): void;
  /** Listening ended (you turned it off, or an error). */
  onEnd(error?: string): void;
}

type RecognitionCtor = new () => {
  continuous: boolean;
  interimResults: boolean;
  lang: string;
  onresult: ((ev: { resultIndex: number; results: ArrayLike<ArrayLike<{ transcript: string }> & { isFinal: boolean }> }) => void) | null;
  onerror: ((ev: { error: string }) => void) | null;
  onend: (() => void) | null;
  start(): void;
  stop(): void;
};

/** Pause that ends a sentence, and limits that keep coughs and clicks out. */
const END_OF_SENTENCE_MS = 1100;
const MIN_SPEECH_MS = 350;
const MAX_SENTENCE_MS = 20000;

export class Voice {
  private stopFn: (() => void) | undefined;

  get active(): boolean {
    return this.stopFn !== undefined;
  }

  async start(cb: VoiceCallbacks): Promise<void> {
    if (this.active) return;
    const w = window as unknown as { SpeechRecognition?: RecognitionCtor; webkitSpeechRecognition?: RecognitionCtor };
    const inDesktopApp = Boolean((window as unknown as { chrome?: { webview?: unknown } }).chrome?.webview);
    const Rec = w.SpeechRecognition ?? w.webkitSpeechRecognition;
    if (Rec && !inDesktopApp) {
      this.startRecognition(Rec, cb);
      return;
    }
    await this.startRecording(cb);
  }

  stop(): void {
    this.stopFn?.();
  }

  // Browser speech recognition, restarted after each result so it never stops
  // on its own.
  private startRecognition(Rec: RecognitionCtor, cb: VoiceCallbacks): void {
    let wanted = true;
    let rec = new Rec();
    const begin = () => {
      rec = new Rec();
      rec.continuous = true;
      rec.interimResults = true;
      rec.lang = navigator.language || "en-US";
      rec.onresult = (ev) => {
        const r = ev.results[ev.resultIndex];
        if (!r) return;
        const text = r[0].transcript.trim();
        cb.onLevel(0.4 + Math.random() * 0.6);
        cb.onTranscript(text, r.isFinal);
      };
      rec.onerror = (ev) => {
        if (ev.error === "not-allowed" || ev.error === "service-not-allowed") {
          wanted = false;
          this.stopFn = undefined;
          cb.onEnd("Microphone access was refused");
        }
      };
      rec.onend = () => {
        if (wanted) begin();
        else { this.stopFn = undefined; cb.onEnd(); }
      };
      rec.start();
    };
    this.stopFn = () => { wanted = false; rec.stop(); };
    begin();
  }

  // Microphone recording with sentence detection. Stays on until stop().
  private async startRecording(cb: VoiceCallbacks): Promise<void> {
    let stream: MediaStream;
    try {
      stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true, autoGainControl: true } });
    } catch {
      cb.onEnd("Microphone access was refused");
      return;
    }
    const ctx = new AudioContext();
    const rate = ctx.sampleRate;
    const source = ctx.createMediaStreamSource(stream);
    const processor = ctx.createScriptProcessor(2048, 1, 1);

    let chunks: Float32Array[] = [];
    let preroll: Float32Array[] = []; // keeps the start of a word that triggered detection
    let speaking = false;
    let speechMs = 0;
    let lastVoice = 0;
    let sentenceStart = 0;
    let noise = 0.01; // adaptive noise floor
    let stopped = false;

    const flush = () => {
      if (speechMs >= MIN_SPEECH_MS && chunks.length) {
        cb.onAudio(encodeWav(downsample(chunks, rate, 16000), 16000));
      }
      chunks = [];
      speechMs = 0;
      if (speaking) cb.onSpeaking?.(false);
      speaking = false;
    };

    processor.onaudioprocess = (e) => {
      if (stopped) return;
      const data = new Float32Array(e.inputBuffer.getChannelData(0));
      let sum = 0;
      for (const v of data) sum += v * v;
      const rms = Math.sqrt(sum / data.length);
      const now = performance.now();
      const frameMs = (data.length / rate) * 1000;
      const voiced = rms > Math.max(0.012, noise * 2.8);
      if (!voiced) noise = noise * 0.97 + rms * 0.03;
      cb.onLevel(Math.min(1, rms * 9));

      if (voiced) {
        if (!speaking) {
          speaking = true;
          sentenceStart = now;
          chunks = [...preroll];
          cb.onSpeaking?.(true);
        }
        speechMs += frameMs;
        lastVoice = now;
      }
      if (speaking) {
        chunks.push(data);
        if (now - lastVoice > END_OF_SENTENCE_MS || now - sentenceStart > MAX_SENTENCE_MS) flush();
      } else {
        preroll.push(data);
        if (preroll.length > 4) preroll.shift();
      }
    };
    source.connect(processor);
    processor.connect(ctx.destination);

    this.stopFn = () => {
      if (stopped) return;
      stopped = true;
      this.stopFn = undefined;
      flush();
      processor.disconnect();
      source.disconnect();
      stream.getTracks().forEach((t) => t.stop());
      void ctx.close();
      cb.onEnd();
    };
  }
}

function downsample(chunks: Float32Array[], from: number, to: number): Int16Array {
  const total = chunks.reduce((n, c) => n + c.length, 0);
  const input = new Float32Array(total);
  let off = 0;
  for (const c of chunks) { input.set(c, off); off += c.length; }
  const ratio = from / to;
  const out = new Int16Array(Math.floor(total / ratio));
  for (let i = 0; i < out.length; i++) {
    const s = input[Math.floor(i * ratio)] ?? 0;
    out[i] = Math.max(-1, Math.min(1, s)) * 0x7fff;
  }
  return out;
}

function encodeWav(pcm: Int16Array, rate: number): string {
  const buf = new ArrayBuffer(44 + pcm.length * 2);
  const v = new DataView(buf);
  const str = (o: number, s: string) => { for (let i = 0; i < s.length; i++) v.setUint8(o + i, s.charCodeAt(i)); };
  str(0, "RIFF"); v.setUint32(4, 36 + pcm.length * 2, true); str(8, "WAVE");
  str(12, "fmt "); v.setUint32(16, 16, true); v.setUint16(20, 1, true); v.setUint16(22, 1, true);
  v.setUint32(24, rate, true); v.setUint32(28, rate * 2, true); v.setUint16(32, 2, true); v.setUint16(34, 16, true);
  str(36, "data"); v.setUint32(40, pcm.length * 2, true);
  new Int16Array(buf, 44).set(pcm);
  let bin = "";
  const bytes = new Uint8Array(buf);
  for (let i = 0; i < bytes.length; i += 0x8000) bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(bin);
}
