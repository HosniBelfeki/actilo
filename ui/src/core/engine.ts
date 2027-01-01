// Engine client shared by the pill, the Lens layer and the HUD. Talks to the
// Actilo engine that served the page (same origin). Protocol: docs/PROTOCOL.md.

export type Mode = "drive" | "background" | "guide" | "dry-run";
export type Speed = "fast" | "balanced" | "deliberate";
export type RunState = "idle" | "running" | "awaiting_review" | "paused" | "completed" | "stopped" | "error";
export type LensState =
  | "idle" | "listening" | "thinking" | "working" | "approval"
  | "dry_run" | "guide" | "error" | "done" | "handoff";

export interface AgentEvent {
  ts?: string;
  type: string;
  state?: RunState;
  turn?: number;
  message?: string;
  command?: string;
  confirm_id?: string;
  x?: number;
  y?: number;
  latency_ms?: number;
  meta?: Record<string, unknown>;
}

export interface Snapshot {
  type: "snapshot";
  state: RunState;
  mode: string;
  speed: string;
  provider: string;
  model: string;
  image?: string;
  context?: {
    active_window: string;
    screen_width: number;
    screen_height: number;
    cursor_x: number;
    cursor_y: number;
    driver_name: string;
  };
  elements?: Array<{ id: number; role: string; label: string; value?: string; redacted?: boolean }>;
  overlays?: Array<{ id?: string; kind: string; x: number; y: number; x2?: number; y2?: number; radius?: number; color?: string; text?: string }>;
}

export const MODES: ReadonlyArray<{ id: Mode; label: string; hint: string }> = [
  { id: "drive", label: "Drive", hint: "Moves the pointer, clicks and types" },
  { id: "background", label: "Background", hint: "Acts, then gives your pointer back" },
  { id: "guide", label: "Guide", hint: "Points and explains, never acts" },
  { id: "dry-run", label: "Dry run", hint: "Shows what it would do, changes nothing" },
];

type Handler = (value: any) => void;

/** Reads the API token once: from ?token=, then from this tab's session storage. */
function readToken(): string {
  const params = new URLSearchParams(location.search);
  const fromUrl = params.get("token");
  if (fromUrl) {
    sessionStorage.setItem("actilo-token", fromUrl);
    params.delete("token");
    const rest = params.toString();
    history.replaceState(null, "", location.pathname + (rest ? `?${rest}` : ""));
    return fromUrl;
  }
  return sessionStorage.getItem("actilo-token") ?? "";
}

export class Engine {
  readonly token = readToken();
  private ws: WebSocket | undefined;
  private retry = 600;
  private readonly handlers = new Map<string, Set<Handler>>();
  private connected = false;
  private readonly frames: boolean;

  constructor(frames = false) {
    this.frames = frames;
  }

  get isConnected(): boolean {
    return this.connected;
  }

  /** Subscribe to an agent event type, "snapshot", "ui_trigger", "connection" or "*". */
  on(type: string, fn: Handler): () => void {
    let set = this.handlers.get(type);
    if (!set) this.handlers.set(type, (set = new Set()));
    set.add(fn);
    return () => set!.delete(fn);
  }

  private emit(type: string, value: unknown): void {
    for (const fn of this.handlers.get(type) ?? []) {
      try { fn(value); } catch (err) { console.error(err); }
    }
    if (type !== "snapshot" && type !== "connection" && type !== "ui_trigger" && type !== "overlays") {
      for (const fn of this.handlers.get("*") ?? []) {
        try { fn(value); } catch (err) { console.error(err); }
      }
    }
  }

  connect(): void {
    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    const url = new URL(`${proto}//${location.host}/ws`);
    if (!this.frames) url.searchParams.set("frames", "0");
    if (this.token) url.searchParams.set("token", this.token);
    const ws = new WebSocket(url);
    this.ws = ws;
    ws.addEventListener("open", () => {
      this.retry = 600;
      this.connected = true;
      this.emit("connection", true);
    });
    ws.addEventListener("message", (ev) => {
      let msg: any;
      try { msg = JSON.parse(String(ev.data)); } catch { return; }
      if (msg?.type === "snapshot") this.emit("snapshot", msg as Snapshot);
      else if (msg?.type === "overlays") this.emit("overlays", msg.overlays ?? []);
      else if (msg?.type === "agent_event" && msg.event) this.emit(msg.event.type, msg.event as AgentEvent);
      else if (msg?.type === "ui_trigger") this.emit("ui_trigger", msg.kind);
    });
    ws.addEventListener("close", () => {
      if (this.connected) this.emit("connection", false);
      this.connected = false;
      setTimeout(() => this.connect(), this.retry);
      this.retry = Math.min(this.retry * 1.7, 6000);
    });
  }

  send(msg: Record<string, unknown>): boolean {
    if (this.ws?.readyState !== WebSocket.OPEN) return false;
    this.ws.send(JSON.stringify(msg));
    return true;
  }

  async api<T = unknown>(path: string, body?: unknown): Promise<T> {
    const headers: Record<string, string> = { Accept: "application/json" };
    if (this.token) headers.Authorization = `Bearer ${this.token}`;
    const init: RequestInit = { headers };
    if (body !== undefined) {
      init.method = "POST";
      headers["Content-Type"] = "application/json";
      init.body = JSON.stringify(body);
    }
    const res = await fetch(path, init);
    if (!res.ok) throw new ApiError(path, res.status, await errorText(res));
    const text = await res.text();
    return (text ? JSON.parse(text) : undefined) as T;
  }

  run(goal: string): boolean { return this.send({ type: "run", goal }); }
  steer(note: string): boolean { return this.send({ type: "steer", note }); }
  stop(): boolean { return this.send({ type: "stop" }); }
  confirm(id: string, allow: boolean): boolean { return this.send({ type: "confirm", confirm_id: id, allow }); }
  setMode(mode: Mode): boolean { return this.send({ type: "prefs", mode }); }
  setSpeed(speed: Speed): boolean { return this.send({ type: "prefs", speed }); }
  runRoutine(name: string): boolean { return this.send({ type: "routine_run", name }); }
}

/** A refused request. detail is the engine's own sentence for the user, if any. */
export class ApiError extends Error {
  readonly status: number;
  readonly detail: string;
  constructor(path: string, status: number, detail: string) {
    super(`${path}: HTTP ${status}`);
    this.status = status;
    this.detail = detail;
  }
}

async function errorText(res: Response): Promise<string> {
  try {
    const body = JSON.parse(await res.text()) as { error?: unknown };
    return typeof body.error === "string" ? body.error : "";
  } catch {
    return "";
  }
}

/** Normalizes legacy mode names ("act") to the current ones. */
export function normalizeMode(m: string | undefined): Mode {
  if (m === "act" || !m) return "drive";
  return (MODES.some((x) => x.id === m) ? m : "drive") as Mode;
}
